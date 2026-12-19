import "@testing-library/jest-dom/vitest";
import React from "react";
import * as fc from "fast-check";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { LocaleProvider } from "@/lib/i18n";
import { ApiClientError, createApiClient } from "@/lib/api/client";
import { EnrollmentList } from "@/features/enrollments/enrollment-list";
import { RegistrationWorkspace } from "@/features/registration/registration-workspace";
import { useRegistrationUIStore } from "@/stores/registration-ui-store";
import type { EnrollmentDetailItem, MeResponse, SemestersResponse } from "@/types/api";

vi.mock("next/navigation", () => ({
  useRouter: () => ({ replace: vi.fn(), push: vi.fn() }),
  usePathname: () => "/registration",
  useSearchParams: () => new URLSearchParams(),
}));

const testMe: MeResponse = {
  user_id: 2,
  username: "sv01",
  student_id: 1,
  student_code: "SV001",
  full_name: "Nguyễn Minh An",
  major_code: "CNTT",
  major_name: "CNTT",
  roles: ["student"],
  permissions: ["enrollment.write", "enrollment.read", "catalog.read"],
};

const testSemesters: SemestersResponse = {
  items: [
    {
      semester_id: 1,
      code: "DEV-251",
      default_max_credits: 21,
      min_credits: 12,
      academic_year_start: 2025,
      term_no: 1,
      term_type: "regular",
      week1_monday: "2025-09-01",
      teaching_weeks: 15,
      effective_credit_limit: 21,
      active_period: {
        period_id: 1,
        phase: "official",
        opens_at: "2026-12-01T00:00:00Z",
        closes_at: "2027-01-15T00:00:00Z",
        can_register: true,
        can_switch: true,
        can_cancel: true,
      },
      periods: [],
    },
  ],
};

describe("Property tests: ApiClient, enrollment state, and M1.5 recovery", () => {
  beforeEach(() => {
    useRegistrationUIStore.getState().reset();
  });

  afterEach(() => {
    cleanup();
    vi.restoreAllMocks();
  });

  it("never triggers onUnauthorized on 401 login, always triggers it on 401 protected calls, and classifies uncertainty cleanly", async () => {
    await fc.assert(
      fc.asyncProperty(
        fc.constantFrom("getMe", "getSemesters", "getSections", "getEnrollmentDetails"),
        async (method) => {
          const onUnauthorized = vi.fn();
          const client = createApiClient({
            fetchImpl: vi.fn(async () =>
              new Response(JSON.stringify({ code: "unauthorized", error: "expired" }), { status: 401 }),
            ),
            onUnauthorized,
          });

          await expect(client.login({ username: "sv01", password: "bad" })).rejects.toBeInstanceOf(
            ApiClientError,
          );
          expect(onUnauthorized).not.toHaveBeenCalled();

          if (method === "getMe") await expect(client.getMe()).rejects.toBeInstanceOf(ApiClientError);
          if (method === "getSemesters") await expect(client.getSemesters()).rejects.toBeInstanceOf(ApiClientError);
          if (method === "getSections") await expect(client.getSections(1)).rejects.toBeInstanceOf(ApiClientError);
          if (method === "getEnrollmentDetails") {
            await expect(client.getEnrollmentDetails(1)).rejects.toBeInstanceOf(ApiClientError);
          }
          expect(onUnauthorized).toHaveBeenCalledTimes(1);
        },
      ),
      { numRuns: 20 },
    );

    await fc.assert(
      fc.asyncProperty(
        fc.constantFrom("abort", "network", "502", "504", "409_concurrency", "409_receipt"),
        async (mode) => {
          const client = createApiClient({
            fetchImpl: vi.fn(async () => {
              if (mode === "abort") throw new DOMException("aborted", "AbortError");
              if (mode === "network") throw new TypeError("failed to fetch");
              if (mode === "502") return new Response(JSON.stringify({ code: "bad_gateway", error: "down" }), { status: 502 });
              if (mode === "504") return new Response(JSON.stringify({ code: "gateway_timeout", error: "timeout" }), { status: 504 });
              if (mode === "409_concurrency") {
                return new Response(JSON.stringify({ code: "concurrency_conflict", error: "40001" }), { status: 409 });
              }
              return new Response(
                JSON.stringify({
                  turn_no: 1,
                  accepted: false,
                  result_code: "P1006",
                  detail: "full",
                  enrollment_id: null,
                  policy_code: "v1",
                }),
                { status: 409 },
              );
            }),
          });

          let caught: unknown = null;
          try {
            await client.requestSection({ section_id: 1 });
          } catch (err) {
            caught = err;
          }
          expect(caught).toBeInstanceOf(ApiClientError);
          const apiErr = caught as ApiClientError;
          expect(apiErr.isUncertainNetwork).toBe(mode !== "409_receipt" && mode !== "409_concurrency");
          if (mode === "409_receipt") {
            expect(apiErr.receipt?.result_code).toBe("P1006");
          }
          if (mode === "409_concurrency") {
            expect(apiErr.code).toBe("concurrency_conflict");
          }
        },
      ),
      { numRuns: 24 },
    );
  });

  it("sums credits and enables Cancel/Switch strictly for status='active' rows regardless of cancelled history", () => {
    const rowArb: fc.Arbitrary<EnrollmentDetailItem> = fc
      .record({
        enrollment_id: fc.integer({ min: 1, max: 100000 }),
        credits: fc.integer({ min: 1, max: 6 }),
        status: fc.constantFrom("active", "cancelled", "closed"),
      })
      .map((base) => ({
        enrollment_id: base.enrollment_id,
        offering_id: 100 + (base.enrollment_id % 10),
        course_id: 10 + (base.enrollment_id % 10),
        course_code: `C${base.enrollment_id}`,
        course_name: `Course ${base.enrollment_id}`,
        section_id: 200,
        section_code: "L01",
        lab_id: null,
        lab_code: null,
        credits: base.credits,
        status: base.status,
      }));

    fc.assert(
      fc.property(fc.array(rowArb, { minLength: 0, maxLength: 6 }), (rawRows) => {
        // Deduplicate enrollment_ids to satisfy React key uniqueness
        const rows = rawRows.map((r, i) => ({ ...r, enrollment_id: i + 1 }));
        const activeCount = rows.filter((r) => r.status === "active").length;
        const expectedCredits = rows
          .filter((r) => r.status === "active")
          .reduce((acc, r) => acc + r.credits, 0);

        cleanup();
        render(
          <LocaleProvider initialLocale="vi">
            <EnrollmentList
              enrollments={rows}
              creditLimit={21}
              activePeriod={testSemesters.items[0].active_period}
              isBusy={false}
              syncRecoveryStatus="idle"
              onSelectOffering={() => {}}
              onCancelEnrollment={() => {}}
            />
          </LocaleProvider>,
        );

        expect(screen.getByText(`Tổng tín chỉ đang giữ: ${expectedCredits} / 21`)).toBeInTheDocument();
        const cancelButtons = screen.queryAllByRole("button", { name: "Hủy đăng ký" });
        const enabledCancelCount = cancelButtons.filter((btn) => !(btn as HTMLButtonElement).disabled).length;
        expect(enabledCancelCount).toBe(activeCount);
      }),
      { numRuns: 20 },
    );
  });

  it("clears stale receipt, never retries POST, distinguishes 40001 rollback, and lands on synced or sync_failed matching resync GET outcome", async () => {
    await fc.assert(
      fc.asyncProperty(
        fc.constantFrom("abort", "502", "504", "409_concurrency"),
        fc.boolean(),
        async (uncertainMode, resyncShouldFail) => {
          cleanup();
          useRegistrationUIStore.getState().reset();
          useRegistrationUIStore.getState().setLastReceipt({
            turn_no: 99,
            accepted: true,
            result_code: "00000",
            detail: "prior ok",
            enrollment_id: 500,
            policy_code: "v1",
          });

          let postCount = 0;
          let enrollmentCalls = 0;

          const fetchMock = vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
            const url = String(input);
            const method = init?.method ?? "GET";
            if (url === "/api/v1/me") return new Response(JSON.stringify(testMe), { status: 200 });
            if (url === "/api/v1/semesters") return new Response(JSON.stringify(testSemesters), { status: 200 });
            if (url.startsWith("/api/v1/semesters/1/offerings")) {
              return new Response(
                JSON.stringify({
                  items: [
                    {
                      offering_id: 100,
                      semester_id: 1,
                      course_id: 11,
                      course_code: "CS101",
                      course_name: "Intro",
                      credits: 4,
                      is_common: true,
                      section_count: 1,
                      available_seats: 2,
                    },
                  ],
                  page: 1,
                  page_size: 20,
                  total: 1,
                }),
                { status: 200 },
              );
            }
            if (url === "/api/v1/offerings/100/sections") {
              return new Response(
                JSON.stringify({
                  items: [
                    {
                      offering_id: 100,
                      section_id: 201,
                      section_code: "L01",
                      lab_id: null,
                      lab_code: null,
                      section_capacity: 2,
                      lab_capacity: null,
                      section_enrollment: 0,
                      lab_enrollment: null,
                      section_remaining: 2,
                      lab_remaining: null,
                      available_seats: 2,
                    },
                  ],
                }),
                { status: 200 },
              );
            }
            if (url.startsWith("/api/v1/enrollments/details")) {
              enrollmentCalls++;
              if (enrollmentCalls > 1 && resyncShouldFail && uncertainMode !== "409_concurrency") {
                return new Response(JSON.stringify({ code: "bad_gateway", error: "down" }), { status: 502 });
              }
              return new Response(JSON.stringify({ items: [] }), { status: 200 });
            }
            if (url.startsWith("/api/v1/registrations/requests/")) {
              const reqId = url.split("/").pop() ?? "";
              if (resyncShouldFail) {
                return new Response(JSON.stringify({ code: "bad_gateway", error: "down" }), { status: 502 });
              }
              return new Response(
                JSON.stringify({
                  request_id: reqId,
                  found: true,
                  operation: "register",
                  status: "completed",
                  http_status: 200,
                  receipt: {
                    turn_no: 100,
                    accepted: true,
                    result_code: "00000",
                    detail: "ok",
                    enrollment_id: 501,
                    policy_code: "v1",
                  },
                }),
                { status: 200 },
              );
            }
            if (url === "/api/v1/registrations" && method === "POST") {
              postCount++;
              if (uncertainMode === "abort") throw new DOMException("aborted", "AbortError");
              if (uncertainMode === "502") return new Response(JSON.stringify({ code: "bad_gateway", error: "down" }), { status: 502 });
              if (uncertainMode === "504") return new Response(JSON.stringify({ code: "gateway_timeout", error: "timeout" }), { status: 504 });
              return new Response(JSON.stringify({ code: "concurrency_conflict", error: "40001" }), { status: 409 });
            }
            throw new Error(`Unexpected ${method} ${url}`);
          });

          const client = createApiClient({ fetchImpl: fetchMock });
          const qc = new QueryClient({ defaultOptions: { queries: { retry: false }, mutations: { retry: false } } });

          render(
            <LocaleProvider initialLocale="vi">
              <QueryClientProvider client={qc}>
                <RegistrationWorkspace client={client} recoveryPollDelaysMs={[0, 10]} />
              </QueryClientProvider>
            </LocaleProvider>,
          );

          await waitFor(() => expect(screen.getByRole("button", { name: /CS101/ })).toBeInTheDocument());
          expect(screen.getByText(/Đăng ký thành công \(Lượt #99\)/)).toBeInTheDocument();

          fireEvent.click(screen.getByRole("button", { name: /CS101/ }));
          const submitBtn = await screen.findByTestId("submit-option-201-none");
          fireEvent.click(submitBtn);

          if (uncertainMode === "409_concurrency") {
            await waitFor(() => expect(screen.getByText("concurrency_conflict")).toBeInTheDocument());
            expect(screen.getByTestId("submit-option-201-none")).toBeEnabled();
            expect(screen.queryByText("Chưa thể đồng bộ lại trạng thái")).not.toBeInTheDocument();
          } else if (resyncShouldFail) {
            await waitFor(() => expect(screen.getByText("Chưa thể đồng bộ lại trạng thái")).toBeInTheDocument());
            expect(screen.getByTestId("submit-option-201-none")).toBeDisabled();
          } else {
            await waitFor(() => expect(useRegistrationUIStore.getState().syncRecoveryStatus).toBe("synced"));
            expect(screen.getByTestId("submit-option-201-none")).toBeEnabled();
          }
          expect(postCount).toBe(1);
          expect(screen.queryByText(/Đăng ký thành công \(Lượt #99\)/)).not.toBeInTheDocument();
        },
      ),
      { numRuns: 8 },
    );
  });
});
