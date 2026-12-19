import "@testing-library/jest-dom/vitest";
import React from "react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { LocaleProvider } from "@/lib/i18n";
import { createApiClient, ApiClientError } from "@/lib/api/client";
import { getNextSemesterTransitionDelayMs } from "@/lib/query/options";
import { queryKeys } from "@/lib/query/keys";
import { useRegistrationUIStore } from "@/stores/registration-ui-store";
import { LoginForm } from "@/features/auth/login-form";
import { RegistrationWorkspace } from "@/features/registration/registration-workspace";
import type {
  EnrollmentDetailsResponse,
  MeResponse,
  OfferingsResponse,
  SectionsResponse,
  SemestersResponse,
} from "@/types/api";

const replaceMock = vi.fn();

vi.mock("next/navigation", () => ({
  useRouter: () => ({ replace: replaceMock, push: vi.fn() }),
  usePathname: () => "/registration",
  useSearchParams: () => new URLSearchParams(),
}));

const baseMe: MeResponse = {
  user_id: 2,
  username: "sv01",
  student_id: 1,
  student_code: "SV001",
  full_name: "Nguyễn Minh An",
  major_code: "CNTT",
  major_name: "Công nghệ thông tin",
  roles: ["student"],
  permissions: ["enrollment.write", "enrollment.read", "catalog.read"],
};

function makeSemesters(overrides?: { can_register?: boolean; can_switch?: boolean; can_cancel?: boolean; phase?: "official" | "adjustment" }): SemestersResponse {
  const canRegister = overrides?.can_register ?? true;
  const canSwitch = overrides?.can_switch ?? true;
  const canCancel = overrides?.can_cancel ?? true;
  const phase = overrides?.phase ?? "official";
  const period = {
    period_id: 10,
    phase,
    opens_at: "2026-12-01T00:00:00Z",
    closes_at: "2027-01-15T00:00:00Z",
    can_register: canRegister,
    can_switch: canSwitch,
    can_cancel: canCancel,
  };
  return {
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
        active_period: period,
        periods: [period],
      },
    ],
  };
}

const baseOfferings: OfferingsResponse = {
  items: [
    {
      offering_id: 100,
      semester_id: 1,
      course_id: 11,
      course_code: "CS101",
      course_name: "Nhập môn Lập trình",
      credits: 4,
      is_common: false,
      section_count: 1,
      available_seats: 2,
    },
    {
      offering_id: 101,
      semester_id: 1,
      course_id: 12,
      course_code: "MATH101",
      course_name: "Giải tích 1",
      credits: 3,
      is_common: true,
      section_count: 1,
      available_seats: 5,
    },
  ],
  page: 1,
  page_size: 20,
  total: 2,
};

const cs101Sections: SectionsResponse = {
  items: [
    {
      offering_id: 100,
      section_id: 201,
      section_code: "L01",
      lab_id: 301,
      lab_code: "TH1",
      section_capacity: 2,
      lab_capacity: 1,
      section_enrollment: 1,
      lab_enrollment: 1,
      section_remaining: 1,
      lab_remaining: 0,
      available_seats: 0,
    },
    {
      offering_id: 100,
      section_id: 201,
      section_code: "L01",
      lab_id: 302,
      lab_code: "TH2",
      section_capacity: 2,
      lab_capacity: 2,
      section_enrollment: 1,
      lab_enrollment: 0,
      section_remaining: 1,
      lab_remaining: 2,
      available_seats: 1,
    },
  ],
};

function renderWithProviders(
  ui: React.ReactElement,
  queryClient: QueryClient,
  initialLocale: "vi" | "en" = "vi",
) {
  return render(
    <LocaleProvider initialLocale={initialLocale}>
      <QueryClientProvider client={queryClient}>{ui}</QueryClientProvider>
    </LocaleProvider>,
  );
}

describe("Student login, registration flow, and M1.5 recovery", () => {
  beforeEach(() => {
    window.localStorage.clear();
    window.sessionStorage.clear();
    useRegistrationUIStore.getState().reset();
    replaceMock.mockReset();
  });

  afterEach(() => {
    cleanup();
    vi.restoreAllMocks();
  });

  it("submits login with X-CSRF-Protection, renders translated 429 error, and supports i18n", async () => {
    const fetchMock = vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
      const headers = new Headers(init?.headers);
      expect(headers.get("X-CSRF-Protection")).toBe("1");
      expect(String(input)).toBe("/api/auth/login");
      return new Response(JSON.stringify({ code: "rate_limited", error: "slow down" }), {
        status: 429,
        headers: { "Content-Type": "application/json", "Retry-After": "15" },
      });
    });

    const client = createApiClient({ fetchImpl: fetchMock });
    const qc = new QueryClient({ defaultOptions: { queries: { retry: false }, mutations: { retry: false } } });

    renderWithProviders(<LoginForm client={client} />, qc, "vi");

    fireEvent.change(screen.getByLabelText("Tên đăng nhập"), { target: { value: "sv01" } });
    fireEvent.change(screen.getByLabelText("Mật khẩu"), { target: { value: "Student@12345" } });
    fireEvent.click(screen.getByRole("button", { name: "Đăng nhập" }));

    await waitFor(() => {
      expect(screen.getByRole("alert")).toHaveTextContent("15 giây");
    });

    // Switch language to English
    fireEvent.click(screen.getByRole("button", { name: "English" }));
    expect(screen.getByRole("heading", { name: "Student Sign In" })).toBeInTheDocument();
  });

  it("loads offerings/sections, handles 409 P1006 receipt without fake success, switches lab, and cancels via AlertDialog", async () => {
    let currentEnrollments: EnrollmentDetailsResponse = {
      items: [
        {
          enrollment_id: 900,
          offering_id: 100,
          course_id: 11,
          course_code: "CS101",
          course_name: "Nhập môn Lập trình",
          section_id: 201,
          section_code: "L01",
          lab_id: 302,
          lab_code: "TH2",
          credits: 4,
          status: "active",
        },
      ],
    };

    const postBodies: Array<Record<string, unknown>> = [];
    const fetchMock = vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
      const url = String(input);
      const method = init?.method ?? "GET";
      if (url === "/api/v1/me") {
        return new Response(JSON.stringify(baseMe), { status: 200 });
      }
      if (url === "/api/v1/semesters") {
        return new Response(JSON.stringify(makeSemesters({ phase: "adjustment", can_register: false, can_switch: true, can_cancel: true })), { status: 200 });
      }
      if (url.startsWith("/api/v1/semesters/1/offerings")) {
        return new Response(JSON.stringify(baseOfferings), { status: 200 });
      }
      if (url === "/api/v1/offerings/100/sections") {
        return new Response(JSON.stringify(cs101Sections), { status: 200 });
      }
      if (url === "/api/v1/offerings/101/sections") {
        return new Response(
          JSON.stringify({
            items: [
              {
                offering_id: 101,
                section_id: 202,
                section_code: "L01",
                lab_id: null,
                lab_code: null,
                section_capacity: 5,
                lab_capacity: null,
                section_enrollment: 0,
                lab_enrollment: null,
                section_remaining: 5,
                lab_remaining: null,
                available_seats: 5,
              },
            ],
          } satisfies SectionsResponse),
          { status: 200 },
        );
      }
      if (url.startsWith("/api/v1/enrollments/details")) {
        return new Response(JSON.stringify(currentEnrollments), { status: 200 });
      }
      if (url === "/api/v1/registrations" && method === "POST") {
        const body = JSON.parse(String(init?.body)) as Record<string, unknown>;
        postBodies.push(body);
        if (body.lab_id === 301) {
          return new Response(
            JSON.stringify({
              turn_no: 4,
              accepted: false,
              result_code: "P1006",
              detail: "lab full",
              enrollment_id: null,
              policy_code: "CREDIT-CHECK",
            }),
            { status: 409 },
          );
        }
        return new Response(
          JSON.stringify({
            turn_no: 5,
            accepted: true,
            result_code: "accepted",
            detail: "ok",
            enrollment_id: 901,
            policy_code: null,
          }),
          { status: 200 },
        );
      }
      if (url === "/api/v1/registrations/cancel" && method === "POST") {
        const body = JSON.parse(String(init?.body)) as Record<string, unknown>;
        expect(body.enrollment_id).toBe(900);
        currentEnrollments = { items: [] };
        return new Response(null, { status: 204 });
      }
      throw new Error(`Unexpected request: ${method} ${url}`);
    });

    const client = createApiClient({ fetchImpl: fetchMock });
    const qc = new QueryClient({ defaultOptions: { queries: { retry: false }, mutations: { retry: false } } });

    renderWithProviders(
      <RegistrationWorkspace client={client} recoveryPollDelaysMs={[0, 10]} />,
      qc,
      "vi",
    );

    await waitFor(() => {
      expect(screen.getByRole("button", { name: /CS101/ })).toBeInTheDocument();
      expect(screen.getByText("Tổng tín chỉ đang giữ: 4 / 21")).toBeInTheDocument();
    });

    // Click offering CS101
    fireEvent.click(screen.getByRole("button", { name: /CS101/ }));

    await waitFor(() => {
      expect(screen.getByText(/Nhóm TH TH1/)).toBeInTheDocument();
      expect(screen.getByTestId("submit-option-201-302")).toBeInTheDocument();
    });

    // Currently active option (L01/TH2) has Đang giữ badge and its submit action is disabled
    expect(screen.getByText("Đang giữ")).toBeInTheDocument();
    const currentButton = screen.getByTestId("submit-option-201-302");
    expect(currentButton).toBeDisabled();

    // Try switching to TH1 -> returns 409 P1006 -> renders translated error and preserves existing enrollment
    fireEvent.click(screen.getByTestId("submit-option-201-301"));
    await waitFor(() => {
      expect(screen.getByText(/Nhóm thực hành đã đầy/)).toBeInTheDocument();
    });
    expect(postBodies[0]).toMatchObject({ section_id: 201, lab_id: 301, existing_id: 900 });
    expect(typeof postBodies[0].request_id).toBe("string");
    expect(screen.getByText("Tổng tín chỉ đang giữ: 4 / 21")).toBeInTheDocument();

    // Adjustment period blocks register on MATH101 (no existing enrollment)
    fireEvent.click(screen.getByRole("button", { name: /MATH101/ }));
    await waitFor(() => {
      expect(screen.getByTestId("submit-option-202-none")).toBeDisabled();
    });

    // Cancel held enrollment via Radix AlertDialog
    fireEvent.click(screen.getByRole("button", { name: "Hủy đăng ký" }));
    const confirmCancel = await screen.findByRole("button", { name: "Xác nhận" });
    fireEvent.click(confirmCancel);

    await waitFor(() => {
      expect(screen.getByText("Chưa có đăng ký nào trong học kỳ này.")).toBeInTheDocument();
    });
  });

  it("recovers automatically after timeout/network uncertainty without retrying POST, and clears cache on 401", async () => {
    let enrollmentsRefetchCount = 0;
    let registrationPostCount = 0;
    let failResync = true;

    const fetchMock = vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
      const url = String(input);
      const method = init?.method ?? "GET";
      if (url === "/api/v1/me") {
        return new Response(JSON.stringify(baseMe), { status: 200 });
      }
      if (url === "/api/v1/semesters") {
        return new Response(JSON.stringify(makeSemesters()), { status: 200 });
      }
      if (url.startsWith("/api/v1/semesters/1/offerings")) {
        return new Response(JSON.stringify(baseOfferings), { status: 200 });
      }
      if (url === "/api/v1/offerings/100/sections") {
        return new Response(JSON.stringify(cs101Sections), { status: 200 });
      }
      if (url === "/api/v1/offerings/101/sections") {
        return new Response(
          JSON.stringify({
            items: [
              {
                offering_id: 101,
                section_id: 202,
                section_code: "L01",
                lab_id: null,
                lab_code: null,
                section_capacity: 5,
                lab_capacity: null,
                section_enrollment: 0,
                lab_enrollment: null,
                section_remaining: 5,
                lab_remaining: null,
                available_seats: 5,
              },
            ],
          } satisfies SectionsResponse),
          { status: 200 },
        );
      }
      if (url.startsWith("/api/v1/enrollments/details")) {
        enrollmentsRefetchCount++;
        if (enrollmentsRefetchCount === 2 && failResync) {
          return new Response(JSON.stringify({ code: "bad_gateway", error: "down" }), { status: 502 });
        }
        return new Response(JSON.stringify({ items: [] }), { status: 200 });
      }
      if (url.startsWith("/api/v1/registrations/requests/")) {
        const reqId = url.split("/").pop() ?? "";
        if (failResync) {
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
              turn_no: 11,
              accepted: true,
              result_code: "00000",
              detail: "Thành công",
              enrollment_id: 901,
              policy_code: "v1",
            },
          }),
          { status: 200 },
        );
      }
      if (url === "/api/v1/registrations" && method === "POST") {
        registrationPostCount++;
        throw new DOMException("Timed out", "AbortError");
      }
      throw new Error(`Unexpected ${method} ${url}`);
    });

    const onUnauthorized = vi.fn();
    const client = createApiClient({ fetchImpl: fetchMock, onUnauthorized });
    const qc = new QueryClient({ defaultOptions: { queries: { retry: false }, mutations: { retry: false } } });

    renderWithProviders(
      <RegistrationWorkspace client={client} recoveryPollDelaysMs={[0, 10]} />,
      qc,
      "vi",
    );

    await waitFor(() => {
      expect(screen.getByText("CS101")).toBeInTheDocument();
    });
    fireEvent.click(screen.getByRole("button", { name: /CS101/ }));
    await waitFor(() => {
      expect(screen.getByTestId("submit-option-201-302")).toBeEnabled();
    });

    fireEvent.click(screen.getByTestId("submit-option-201-302"));

    // Must fire POST only ONCE and enter sync_failed when first auto-resync fails
    await waitFor(() => {
      expect(screen.getByText("Chưa thể đồng bộ lại trạng thái")).toBeInTheDocument();
    });
    expect(registrationPostCount).toBe(1);
    expect(screen.getByTestId("submit-option-201-302")).toBeDisabled();

    // Now backend is healthy again -> manual reload-state unlocks after successful GET resync
    failResync = false;
    fireEvent.click(screen.getByRole("button", { name: "Tải lại trạng thái" }));
    await waitFor(() => {
      expect(screen.getByText("Đã đồng bộ trạng thái mới nhất từ database")).toBeInTheDocument();
    });
    expect(screen.getByTestId("submit-option-201-302")).toBeEnabled();
    expect(registrationPostCount).toBe(1);

    // Verify no tokens exist in Zustand or Web Storage
    expect(JSON.stringify(useRegistrationUIStore.getState())).not.toContain("access_token");
    expect(window.localStorage.length).toBe(0);
    expect(window.sessionStorage.length).toBe(0);

    // Verify 401 triggers onUnauthorized callback for non-login requests, but NOT for POST /api/auth/login
    const unauthClient = createApiClient({
      fetchImpl: vi.fn(async () => new Response(JSON.stringify({ code: "unauthorized", error: "expired" }), { status: 401 })),
      onUnauthorized,
    });
    await expect(unauthClient.login({ username: "sv01", password: "wrong" })).rejects.toBeInstanceOf(ApiClientError);
    expect(onUnauthorized).not.toHaveBeenCalled();

    await expect(unauthClient.getMe()).rejects.toBeInstanceOf(ApiClientError);
    expect(onUnauthorized).toHaveBeenCalledTimes(1);
  });

  it("clears stale receipt on next mutation, refreshes enrollments on 409 receipt, and locks section submit on query failure", async () => {
    let failEnrollments = false;
    let enrollmentFetchCount = 0;

    const fetchMock = vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
      const url = String(input);
      const method = init?.method ?? "GET";
      if (url === "/api/v1/me") {
        return new Response(JSON.stringify(baseMe), { status: 200 });
      }
      if (url === "/api/v1/semesters") {
        return new Response(JSON.stringify(makeSemesters()), { status: 200 });
      }
      if (url.startsWith("/api/v1/semesters/1/offerings")) {
        return new Response(JSON.stringify(baseOfferings), { status: 200 });
      }
      if (url === "/api/v1/offerings/100/sections") {
        return new Response(JSON.stringify(cs101Sections), { status: 200 });
      }
      if (url.startsWith("/api/v1/enrollments/details")) {
        enrollmentFetchCount++;
        if (failEnrollments) {
          return new Response(JSON.stringify({ code: "bad_gateway", error: "down" }), { status: 502 });
        }
        return new Response(JSON.stringify({ items: [] }), { status: 200 });
      }
      if (url === "/api/v1/registrations" && method === "POST") {
        const body = JSON.parse(String(init?.body)) as Record<string, unknown>;
        if (body.lab_id === 302) {
          return new Response(
            JSON.stringify({
              turn_no: 1,
              accepted: true,
              result_code: "00000",
              detail: "ok",
              enrollment_id: 901,
              policy_code: "v1",
            }),
            { status: 200 },
          );
        }
        return new Response(
          JSON.stringify({
            turn_no: 2,
            accepted: false,
            result_code: "P1006",
            detail: "lab full",
            enrollment_id: null,
            policy_code: "v1",
          }),
          { status: 409 },
        );
      }
      throw new Error(`Unexpected ${method} ${url}`);
    });

    const client = createApiClient({ fetchImpl: fetchMock });
    const qc = new QueryClient({ defaultOptions: { queries: { retry: false }, mutations: { retry: false } } });

    renderWithProviders(
      <RegistrationWorkspace client={client} recoveryPollDelaysMs={[0, 10]} />,
      qc,
      "vi",
    );

    await waitFor(() => {
      expect(screen.getByRole("button", { name: /CS101/ })).toBeInTheDocument();
    });
    fireEvent.click(screen.getByRole("button", { name: /CS101/ }));
    await waitFor(() => {
      expect(screen.getByTestId("submit-option-201-302")).toBeEnabled();
    });

    // 1) Accepted receipt shows, then starting next mutation must clear stale accepted receipt and 409 must refetch enrollments
    fireEvent.click(screen.getByTestId("submit-option-201-302"));
    await waitFor(() => {
      expect(screen.getByText(/Đăng ký thành công/)).toBeInTheDocument();
    });
    const before409Count = enrollmentFetchCount;
    fireEvent.click(screen.getByTestId("submit-option-201-301"));
    await waitFor(() => {
      expect(screen.getByText(/Nhóm thực hành đã đầy/)).toBeInTheDocument();
    });
    expect(screen.queryByText(/Đăng ký thành công/)).not.toBeInTheDocument();
    await waitFor(() => {
      expect(enrollmentFetchCount).toBeGreaterThan(before409Count);
    });

    // 2) When enrollments query fails, show explicit error alert and lock section submits
    failEnrollments = true;
    await qc.refetchQueries({ queryKey: ["enrollments", "details", 1] });
    await waitFor(() => {
      expect(screen.getByText(/Không thể kết nối tới máy chủ nghiệp vụ/)).toBeInTheDocument();
    });
    expect(screen.getByTestId("submit-option-201-302")).toBeDisabled();
  });

  it("auto-unlocks when registration window opens without reload and refreshes on P1001/P1014", async () => {
    const now = Date.now();
    const opensAt = new Date(now + 120).toISOString();
    const closesAt = new Date(now + 60_000).toISOString();
    expect(
      getNextSemesterTransitionDelayMs(
        [
          {
            ...makeSemesters().items[0],
            active_period: null,
            periods: [
              {
                period_id: 10,
                phase: "official",
                opens_at: opensAt,
                closes_at: closesAt,
                can_register: true,
                can_switch: true,
                can_cancel: true,
              },
            ],
          },
        ],
        now,
      ),
    ).toBe(120 + 150);

    let semesterCalls = 0;
    const fetchMock = vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
      const url = String(input);
      const method = init?.method ?? "GET";
      if (url === "/api/v1/me") return new Response(JSON.stringify(baseMe), { status: 200 });
      if (url === "/api/v1/semesters") {
        semesterCalls++;
        if (semesterCalls === 1) {
          return new Response(
            JSON.stringify({
              items: [
                {
                  ...makeSemesters().items[0],
                  active_period: null,
                  periods: [
                    {
                      period_id: 10,
                      phase: "official",
                      opens_at: opensAt,
                      closes_at: closesAt,
                      can_register: true,
                      can_switch: true,
                      can_cancel: true,
                    },
                  ],
                },
              ],
            }),
            { status: 200 },
          );
        }
        return new Response(JSON.stringify(makeSemesters({ can_register: true })), { status: 200 });
      }
      if (url.startsWith("/api/v1/semesters/1/offerings")) {
        return new Response(JSON.stringify(baseOfferings), { status: 200 });
      }
      if (url === "/api/v1/offerings/100/sections") {
        return new Response(JSON.stringify(cs101Sections), { status: 200 });
      }
      if (url.startsWith("/api/v1/enrollments/details")) {
        return new Response(JSON.stringify({ items: [] }), { status: 200 });
      }
      if (url === "/api/v1/registrations" && method === "POST") {
        return new Response(
          JSON.stringify({
            turn_no: 2,
            accepted: false,
            result_code: "P1001",
            detail: "closed",
            enrollment_id: null,
            policy_code: "v1",
          }),
          { status: 409 },
        );
      }
      throw new Error(`Unexpected ${method} ${url}`);
    });

    const client = createApiClient({ fetchImpl: fetchMock });
    const qc = new QueryClient({ defaultOptions: { queries: { retry: false }, mutations: { retry: false } } });
    renderWithProviders(<RegistrationWorkspace client={client} searchDebounceMs={0} />, qc, "vi");

    await waitFor(() => expect(screen.getByRole("button", { name: /CS101/ })).toBeInTheDocument());
    fireEvent.click(screen.getByRole("button", { name: /CS101/ }));
    await waitFor(() => expect(screen.getByTestId("submit-option-201-302")).toBeDisabled());

    // Without reload, boundary timer fires and unlocks registration button
    await waitFor(() => expect(screen.getByTestId("submit-option-201-302")).toBeEnabled(), {
      timeout: 2000,
    });
    expect(semesterCalls).toBeGreaterThanOrEqual(2);

    // Receiving P1001 also invalidates semesters
    const beforeP1001Calls = semesterCalls;
    fireEvent.click(screen.getByTestId("submit-option-201-302"));
    await waitFor(() => expect(semesterCalls).toBeGreaterThan(beforeP1001Calls));
  });

  it("handles truncated JSON, mid-body timeouts, delayed recovery, cancel cache invalidation, and search reset", async () => {
    // 1) Client rejects truncated JSON and mid-body stream errors on 200 OK instead of resolving null
    const truncatedClient = createApiClient({
      fetchImpl: vi.fn(async () => new Response('{"turn_no":1,"accepted":', { status: 200 })),
    });
    await expect(truncatedClient.requestSection({ section_id: 1 })).rejects.toMatchObject({
      isUncertainNetwork: true,
    });

    const brokenBodyClient = createApiClient({
      fetchImpl: vi.fn(async () => ({
        ok: true,
        status: 200,
        headers: new Headers(),
        text: async () => {
          throw new TypeError("body stream lost");
        },
      } as unknown as Response)),
    });
    await expect(brokenBodyClient.requestSection({ section_id: 1 })).rejects.toMatchObject({
      isUncertainNetwork: true,
    });

    const slowBodyClient = createApiClient({
      timeoutMs: 30,
      fetchImpl: vi.fn(async (_input, init) => ({
        ok: true,
        status: 200,
        headers: new Headers(),
        text: () =>
          new Promise<string>((_resolve, reject) => {
            init?.signal?.addEventListener("abort", () => {
              reject(new DOMException("aborted", "AbortError"));
            });
          }),
      } as unknown as Response)),
    });
    await expect(slowBodyClient.requestSection({ section_id: 1 })).rejects.toMatchObject({
      code: "network_uncertain",
      isUncertainNetwork: true,
    });

    // 2) Delayed commit recovery stays syncing while found=false and only marks synced once request_id is found,
    //    plus cancelling A while viewing B invalidates A's sections cache, and search clears offering selection.
    let statusLookupCalls = 0;
    let cs101SectionFetches = 0;
    let mathSectionFetches = 0;
    let currentEnrollments: EnrollmentDetailsResponse = {
      items: [
        {
          enrollment_id: 900,
          offering_id: 100,
          course_id: 11,
          course_code: "CS101",
          course_name: "Nhập môn Lập trình",
          section_id: 201,
          section_code: "L01",
          lab_id: 302,
          lab_code: "TH2",
          credits: 4,
          status: "active",
        },
      ],
    };

    const fetchMock = vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
      const url = String(input);
      const method = init?.method ?? "GET";
      if (url === "/api/v1/me") return new Response(JSON.stringify(baseMe), { status: 200 });
      if (url === "/api/v1/semesters") return new Response(JSON.stringify(makeSemesters()), { status: 200 });
      if (url.startsWith("/api/v1/semesters/1/offerings")) {
        return new Response(JSON.stringify(baseOfferings), { status: 200 });
      }
      if (url === "/api/v1/offerings/100/sections") {
        cs101SectionFetches++;
        return new Response(JSON.stringify(cs101Sections), { status: 200 });
      }
      if (url === "/api/v1/offerings/101/sections") {
        mathSectionFetches++;
        return new Response(
          JSON.stringify({
            items: [
              {
                offering_id: 101,
                section_id: 202,
                section_code: "L01",
                lab_id: null,
                lab_code: null,
                section_capacity: 5,
                lab_capacity: null,
                section_enrollment: 0,
                lab_enrollment: null,
                section_remaining: 5,
                lab_remaining: null,
                available_seats: 5,
              },
            ],
          } satisfies SectionsResponse),
          { status: 200 },
        );
      }
      if (url.startsWith("/api/v1/enrollments/details")) {
        return new Response(JSON.stringify(currentEnrollments), { status: 200 });
      }
      if (url === "/api/v1/registrations/cancel" && method === "POST") {
        const body = JSON.parse(String(init?.body)) as Record<string, unknown>;
        expect(body.offering_id).toBeUndefined();
        currentEnrollments = { items: [] };
        return new Response(null, { status: 204 });
      }
      if (url === "/api/v1/registrations" && method === "POST") {
        throw new DOMException("Timed out", "AbortError");
      }
      if (url.startsWith("/api/v1/registrations/requests/")) {
        statusLookupCalls++;
        const reqId = url.split("/").pop() ?? "";
        if (statusLookupCalls === 1) {
          return new Response(JSON.stringify({ request_id: reqId, found: false }), { status: 200 });
        }
        return new Response(
          JSON.stringify({
            request_id: reqId,
            found: true,
            operation: "register",
            status: "completed",
            http_status: 200,
            receipt: {
              turn_no: 42,
              accepted: true,
              result_code: "00000",
              detail: "ok",
              enrollment_id: 902,
              policy_code: "v1",
            },
          }),
          { status: 200 },
        );
      }
      throw new Error(`Unexpected ${method} ${url}`);
    });

    const client = createApiClient({ fetchImpl: fetchMock });
    const qc = new QueryClient({ defaultOptions: { queries: { retry: false }, mutations: { retry: false } } });
    renderWithProviders(
      <RegistrationWorkspace client={client} searchDebounceMs={0} recoveryPollDelaysMs={[0, 20]} />,
      qc,
      "vi",
    );

    await waitFor(() => expect(screen.getByRole("button", { name: /CS101/ })).toBeInTheDocument());
    fireEvent.click(screen.getByRole("button", { name: /CS101/ }));
    await waitFor(() => expect(screen.getByTestId("selected-offering-heading")).toHaveTextContent("CS101 — Nhập môn Lập trình"));

    // Select MATH101 (B) while CS101 (A) is enrolled, then cancel CS101 -> CS101 sections cache must refetch
    fireEvent.click(screen.getByRole("button", { name: /MATH101/ }));
    await waitFor(() => expect(screen.getByTestId("selected-offering-heading")).toHaveTextContent("MATH101 — Giải tích 1"));
    const csBeforeCancel = cs101SectionFetches;
    const mathBeforeCancel = mathSectionFetches;

    fireEvent.click(screen.getByRole("button", { name: "Hủy đăng ký" }));
    fireEvent.click(await screen.findByRole("button", { name: "Xác nhận" }));
    await waitFor(() => expect(screen.getByText("Chưa có đăng ký nào trong học kỳ này.")).toBeInTheDocument());
    expect(qc.getQueryState(queryKeys.sections(100))?.isInvalidated).toBe(true);
    expect(qc.getQueryState(queryKeys.sections(101))?.isInvalidated).toBe(false);
    expect(mathSectionFetches).toBe(mathBeforeCancel);

    // Switching back to CS101 immediately refetches because its sections cache was invalidated
    fireEvent.click(screen.getByRole("button", { name: /CS101/ }));
    await waitFor(() => expect(cs101SectionFetches).toBeGreaterThan(csBeforeCancel));

    // Search clears selected offering so user cannot act on stale section panel
    fireEvent.change(screen.getByLabelText("Tìm theo mã môn hoặc tên môn..."), { target: { value: "MATH" } });
    await waitFor(() => expect(screen.queryByTestId("selected-offering-heading")).not.toBeInTheDocument());

    // Re-select MATH101 and trigger delayed-commit recovery
    fireEvent.click(await screen.findByRole("button", { name: /MATH101/ }));
    const submitMath = await screen.findByTestId("submit-option-202-none");
    fireEvent.click(submitMath);

    await waitFor(() => expect(screen.getByText("Đã đồng bộ trạng thái mới nhất từ database")).toBeInTheDocument());
    expect(statusLookupCalls).toBe(2);
    expect(screen.getByText(/Đăng ký thành công \(Lượt #42\)/)).toBeInTheDocument();
  });

  it("enters sync_failed without false synced message when request_id remains unrecorded", async () => {
    const fetchMock = vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
      const url = String(input);
      const method = init?.method ?? "GET";
      if (url === "/api/v1/me") return new Response(JSON.stringify(baseMe), { status: 200 });
      if (url === "/api/v1/semesters") return new Response(JSON.stringify(makeSemesters()), { status: 200 });
      if (url.startsWith("/api/v1/semesters/1/offerings")) return new Response(JSON.stringify(baseOfferings), { status: 200 });
      if (url === "/api/v1/offerings/100/sections") return new Response(JSON.stringify(cs101Sections), { status: 200 });
      if (url.startsWith("/api/v1/enrollments/details")) return new Response(JSON.stringify({ items: [] }), { status: 200 });
      if (url === "/api/v1/registrations" && method === "POST") throw new DOMException("Timed out", "AbortError");
      if (url.startsWith("/api/v1/registrations/requests/")) {
        const reqId = url.split("/").pop() ?? "";
        return new Response(JSON.stringify({ request_id: reqId, found: false }), { status: 200 });
      }
      throw new Error(`Unexpected ${method} ${url}`);
    });

    const client = createApiClient({ fetchImpl: fetchMock });
    const qc = new QueryClient({ defaultOptions: { queries: { retry: false }, mutations: { retry: false } } });
    renderWithProviders(
      <RegistrationWorkspace client={client} searchDebounceMs={0} recoveryPollDelaysMs={[0, 10]} />,
      qc,
      "vi",
    );

    await waitFor(() => expect(screen.getByRole("button", { name: /CS101/ })).toBeInTheDocument());
    fireEvent.click(screen.getByRole("button", { name: /CS101/ }));
    fireEvent.click(await screen.findByTestId("submit-option-201-302"));

    await waitFor(() =>
      expect(screen.getByText("Chưa xác nhận được kết quả xử lý của yêu cầu vừa gửi")).toBeInTheDocument(),
    );
    expect(screen.queryByText("Đã đồng bộ trạng thái mới nhất từ database")).not.toBeInTheDocument();
    expect(screen.getByTestId("submit-option-201-302")).toBeDisabled();
  });
});
