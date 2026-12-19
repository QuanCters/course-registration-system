import "@testing-library/jest-dom/vitest";
import React from "react";
import * as fc from "fast-check";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { LocaleProvider } from "@/lib/i18n";
import { ApiClientError, createApiClient } from "@/lib/api/client";
import {
  checkUnresolvedRequestsOnce,
  getNextSemesterTransitionDelayMs,
  resyncRegistrationState,
} from "@/lib/query/options";
import { EnrollmentList } from "@/features/enrollments/enrollment-list";
import { RegistrationWorkspace } from "@/features/registration/registration-workspace";
import { useRegistrationUIStore } from "@/stores/registration-ui-store";
import type {
  EnrollmentDetailItem,
  MeResponse,
  OfferingsResponse,
  SectionsResponse,
  SemesterItem,
  SemestersResponse,
} from "@/types/api";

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

  it("rejects empty/truncated/schema-invalid HTTP 200 mutation JSON as uncertain and syncs HTTP Date offset", async () => {
    await fc.assert(
      fc.asyncProperty(
        fc.constantFrom(
          "",
          "{",
          '{"turn_no":1}',
          '{"turn_no":1,"accepted":"yes","result_code":"00000","detail":"ok","enrollment_id":1,"policy_code":"v1"}',
          "null",
        ),
        fc.integer({ min: -120_000, max: 120_000 }),
        async (badBody, serverSkewMs) => {
          const fakeServerDate = new Date(Date.now() + serverSkewMs).toUTCString();
          const client = createApiClient({
            fetchImpl: vi.fn(async () =>
              new Response(badBody, {
                status: 200,
                headers: { Date: fakeServerDate },
              }),
            ),
          });

          const beforeClientNow = Date.now();
          let caughtMut: unknown = null;
          try {
            await client.requestSection({ section_id: 1 });
          } catch (err) {
            caughtMut = err;
          }
          expect(caughtMut).toBeInstanceOf(ApiClientError);
          expect((caughtMut as ApiClientError).isUncertainNetwork).toBe(true);

          const measuredServerNow = client.getServerNowMs ? client.getServerNowMs() : Date.now();
          const driftDelta = Math.abs(measuredServerNow - (beforeClientNow + serverSkewMs));
          expect(driftDelta).toBeLessThan(3000);

          let caughtRead: unknown = null;
          try {
            await client.getRegistrationRequestStatus("12345678-1234-4234-8234-1234567890ab");
          } catch (err) {
            caughtRead = err;
          }
          expect(caughtRead).toBeInstanceOf(ApiClientError);
          expect((caughtRead as ApiClientError).code).toBe("invalid_response");
          expect((caughtRead as ApiClientError).isUncertainNetwork).toBe(false);

          if (badBody === "" || badBody === "{") {
            await expect(client.getMe()).rejects.toMatchObject({
              code: "invalid_response",
              isUncertainNetwork: false,
            });
          }
        },
      ),
      { numRuns: 30 },
    );
  });

  it("computes window transition delay accurately under past/future/clock-skew bounds without F5", () => {
    const baseNow = Date.UTC(2026, 11, 20, 8, 0, 0);
    fc.assert(
      fc.property(
        fc.integer({ min: 100, max: 120_000 }),
        fc.constantFrom("future_open", "skew_open", "skew_close", "stale_past"),
        (offsetMs, scenario) => {
          const semester: SemesterItem = {
            ...testSemesters.items[0],
            active_period: null,
            periods: [],
          };

          if (scenario === "future_open") {
            semester.periods = [
              {
                period_id: 10,
                phase: "official",
                opens_at: new Date(baseNow + offsetMs).toISOString(),
                closes_at: new Date(baseNow + offsetMs + 3_600_000).toISOString(),
                can_register: true,
                can_switch: true,
                can_cancel: true,
              },
            ];
            expect(getNextSemesterTransitionDelayMs([semester], baseNow)).toBe(offsetMs + 150);
          } else if (scenario === "skew_open") {
            const skew = (offsetMs % 4900) + 1; // strictly inside <= 5000ms skew window
            semester.periods = [
              {
                period_id: 11,
                phase: "official",
                opens_at: new Date(baseNow - skew).toISOString(),
                closes_at: new Date(baseNow + 3_600_000).toISOString(),
                can_register: true,
                can_switch: true,
                can_cancel: true,
              },
            ];
            expect(getNextSemesterTransitionDelayMs([semester], baseNow)).toBe(1000);
          } else if (scenario === "skew_close") {
            const skew = (offsetMs % 4900) + 1;
            const p = {
              period_id: 12,
              phase: "official" as const,
              opens_at: new Date(baseNow - 3_600_000).toISOString(),
              closes_at: new Date(baseNow - skew).toISOString(),
              can_register: true,
              can_switch: true,
              can_cancel: true,
            };
            semester.active_period = p;
            semester.periods = [p];
            expect(getNextSemesterTransitionDelayMs([semester], baseNow)).toBe(1000);
          } else {
            const old = offsetMs + 6000; // older than 5000ms skew grace
            semester.periods = [
              {
                period_id: 13,
                phase: "official",
                opens_at: new Date(baseNow - old - 3_600_000).toISOString(),
                closes_at: new Date(baseNow - old).toISOString(),
                can_register: true,
                can_switch: true,
                can_cancel: true,
              },
            ];
            expect(getNextSemesterTransitionDelayMs([semester], baseNow)).toBeNull();
          }
        },
      ),
      { numRuns: 100 },
    );
  });

  it("preserves every request_id across manual recheck, multiple stop-waiting actions, follow-up mutations, and partial confirmations", async () => {
    await fc.assert(
      fc.asyncProperty(
        fc.array(fc.integer({ min: 1, max: 3 }), { minLength: 2, maxLength: 4 }),
        fc.boolean(),
        async (offeringOffsets, interleaveSettledWrite) => {
          useRegistrationUIStore.getState().reset();
          const confirmed = new Set<string>();
          const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } });

          const client = createApiClient({
            fetchImpl: vi.fn(async (input: RequestInfo | URL) => {
              const url = String(input);
              if (url.startsWith("/api/v1/registrations/requests/")) {
                const reqId = url.split("/").pop() ?? "";
                if (confirmed.has(reqId)) {
                  return new Response(
                    JSON.stringify({
                      request_id: reqId,
                      found: true,
                      operation: "register",
                      status: "completed",
                      http_status: 200,
                      receipt: {
                        turn_no: 10,
                        accepted: true,
                        result_code: "00000",
                        detail: "ok",
                        enrollment_id: 90,
                        policy_code: "v1",
                      },
                    }),
                    { status: 200 },
                  );
                }
                return new Response(JSON.stringify({ request_id: reqId, found: false }), { status: 200 });
              }
              return new Response(JSON.stringify({ items: [] }), { status: 200 });
            }),
          });

          const queuedIds = offeringOffsets.map(
            (off, idx) => ({ reqId: `00000000-0000-4000-8000-${String(idx + 1).padStart(12, "0")}`, offeringId: 100 + off }),
          );

          for (const item of queuedIds) {
            await resyncRegistrationState(qc, 1, item.offeringId, {
              client,
              requestId: item.reqId,
              requireConfirmation: true,
              pollDelaysMs: [0],
            });
            const midState = useRegistrationUIStore.getState();
            expect(midState.syncRecoveryStatus).toBe("sync_failed");
            expect(midState.lastUncertainRequestId).toBe(item.reqId);
            expect(midState.listsRefreshedAfterPoll).toBe(true);

            // Manual recheck with found=false MUST NOT mark synced and MUST preserve requestId.
            await resyncRegistrationState(qc, 1, item.offeringId, {
              client,
              requestId: item.reqId,
              requireConfirmation: true,
              pollDelaysMs: [0],
            });
            expect(useRegistrationUIStore.getState().syncRecoveryStatus).toBe("sync_failed");
            expect(useRegistrationUIStore.getState().lastUncertainRequestId).toBe(item.reqId);

            useRegistrationUIStore.getState().stopWaitingForConfirmation();
            expect(useRegistrationUIStore.getState().syncRecoveryStatus).toBe("unresolved");
          }

          expect(useRegistrationUIStore.getState().unresolvedRequests).toHaveLength(queuedIds.length);

          if (interleaveSettledWrite) {
            useRegistrationUIStore.getState().markMutationSettled();
            expect(useRegistrationUIStore.getState().syncRecoveryStatus).toBe("unresolved");
            expect(useRegistrationUIStore.getState().unresolvedRequests).toHaveLength(queuedIds.length);
          }

          // Confirm all except last one -> banner MUST stay "unresolved", NEVER "synced".
          for (let i = 0; i < queuedIds.length - 1; i++) {
            confirmed.add(queuedIds[i].reqId);
          }
          const partialOk = await resyncRegistrationState(qc, 1, null, {
            client,
            pollDelaysMs: [0],
            fromUnresolvedBanner: true,
          });
          expect(partialOk).toBe(false);
          expect(useRegistrationUIStore.getState().syncRecoveryStatus).toBe("unresolved");
          expect(useRegistrationUIStore.getState().unresolvedRequests.map((x) => x.requestId)).toEqual([
            queuedIds[queuedIds.length - 1].reqId,
          ]);

          // Confirm the final pending item via checkUnresolvedRequestsOnce -> now clears & becomes synced.
          confirmed.add(queuedIds[queuedIds.length - 1].reqId);
          const finalOk = await checkUnresolvedRequestsOnce(qc, 1, null, client);
          expect(finalOk).toBe(true);
          expect(useRegistrationUIStore.getState().unresolvedRequests).toEqual([]);
          expect(useRegistrationUIStore.getState().syncRecoveryStatus).toBe("synced");
        },
      ),
      { numRuns: 20 },
    );
  });

  it("cancelling enrollment invalidates that row's offering sections regardless of currently viewed offering", async () => {
    await fc.assert(
      fc.asyncProperty(fc.constantFrom(100, 101), fc.constantFrom(100, 101), async (viewedOffering, cancelledOffering) => {
        cleanup();
        useRegistrationUIStore.getState().reset();
        const invalidatedSections = new Set<number>();
        let cancelPostBody: Record<string, unknown> | null = null;

        const twoOfferings: OfferingsResponse = {
          items: [
            {
              offering_id: 100,
              semester_id: 1,
              course_id: 11,
              course_code: "CS101",
              course_name: "CS Intro",
              credits: 4,
              is_common: true,
              section_count: 1,
              available_seats: 2,
            },
            {
              offering_id: 101,
              semester_id: 1,
              course_id: 12,
              course_code: "MATH101",
              course_name: "Linear Algebra",
              credits: 3,
              is_common: true,
              section_count: 1,
              available_seats: 3,
            },
          ],
          page: 1,
          page_size: 20,
          total: 2,
        };
        const makeSecs = (offeringId: number): SectionsResponse => ({
          items: [
            {
              offering_id: offeringId,
              section_id: 200 + offeringId,
              section_code: "L01",
              lab_id: null,
              lab_code: null,
              section_capacity: 5,
              lab_capacity: null,
              section_enrollment: 1,
              lab_enrollment: null,
              section_remaining: 4,
              lab_remaining: null,
              available_seats: 4,
            },
          ],
        });

        let cancelled = false;
        const fetchMock = vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
          const url = String(input);
          const method = init?.method ?? "GET";
          if (url === "/api/v1/me") return new Response(JSON.stringify(testMe), { status: 200 });
          if (url === "/api/v1/semesters") return new Response(JSON.stringify(testSemesters), { status: 200 });
          if (url.startsWith("/api/v1/semesters/1/offerings")) return new Response(JSON.stringify(twoOfferings), { status: 200 });
          if (url === "/api/v1/offerings/100/sections") {
            if (cancelled) invalidatedSections.add(100);
            return new Response(JSON.stringify(makeSecs(100)), { status: 200 });
          }
          if (url === "/api/v1/offerings/101/sections") {
            if (cancelled) invalidatedSections.add(101);
            return new Response(JSON.stringify(makeSecs(101)), { status: 200 });
          }
          if (url.startsWith("/api/v1/enrollments/details")) {
            return new Response(
              JSON.stringify({
                items: cancelled
                  ? []
                  : [
                      {
                        enrollment_id: 777,
                        offering_id: cancelledOffering,
                        course_id: cancelledOffering === 100 ? 11 : 12,
                        course_code: cancelledOffering === 100 ? "CS101" : "MATH101",
                        course_name: cancelledOffering === 100 ? "CS Intro" : "Linear Algebra",
                        section_id: 200 + cancelledOffering,
                        section_code: "L01",
                        lab_id: null,
                        lab_code: null,
                        credits: cancelledOffering === 100 ? 4 : 3,
                        status: "active",
                      },
                    ],
              }),
              { status: 200 },
            );
          }
          if (url === "/api/v1/registrations/cancel" && method === "POST") {
            cancelled = true;
            cancelPostBody = JSON.parse(String(init?.body ?? "{}")) as Record<string, unknown>;
            return new Response(null, { status: 204 });
          }
          throw new Error(`Unexpected ${method} ${url}`);
        });

        const client = createApiClient({ fetchImpl: fetchMock });
        const qc = new QueryClient({
          defaultOptions: { queries: { retry: false, staleTime: 10_000 }, mutations: { retry: false } },
        });
        render(
          <LocaleProvider initialLocale="vi">
            <QueryClientProvider client={qc}>
              <RegistrationWorkspace client={client} searchDebounceMs={0} recoveryPollDelaysMs={[0]} />
            </QueryClientProvider>
          </LocaleProvider>,
        );

        const cancelledCode = cancelledOffering === 100 ? /CS101/ : /MATH101/;
        const viewedCode = viewedOffering === 100 ? /CS101/ : /MATH101/;

        // Visit cancelledOffering first so its sections query exists in cache (staleTime=10s), then switch to viewedOffering.
        await waitFor(() => expect(screen.getByRole("button", { name: cancelledCode })).toBeInTheDocument());
        fireEvent.click(screen.getByRole("button", { name: cancelledCode }));
        await waitFor(() => expect(screen.getByTestId(`submit-option-${200 + cancelledOffering}-none`)).toBeInTheDocument());
        if (viewedOffering !== cancelledOffering) {
          fireEvent.click(screen.getByRole("button", { name: viewedCode }));
          await waitFor(() => expect(screen.getByTestId(`submit-option-${200 + viewedOffering}-none`)).toBeInTheDocument());
        }

        const cancelBtn = await screen.findByRole("button", { name: "Hủy đăng ký" });
        fireEvent.click(cancelBtn);
        fireEvent.click(await screen.findByRole("button", { name: "Xác nhận" }));

        await waitFor(() => expect(screen.queryByRole("button", { name: "Hủy đăng ký" })).not.toBeInTheDocument());
        expect(cancelPostBody).not.toBeNull();
        expect(Object.keys(cancelPostBody!).sort()).toEqual(["enrollment_id", "request_id"]);
        expect(cancelPostBody!.enrollment_id).toBe(777);

        // Switching back to cancelledOffering MUST refetch despite staleTime=10s because its cache was invalidated.
        if (viewedOffering !== cancelledOffering) {
          fireEvent.click(screen.getByRole("button", { name: cancelledCode }));
        }
        await waitFor(() => expect(invalidatedSections.has(cancelledOffering)).toBe(true));
      }),
      { numRuns: 4 },
    );
  });
});
