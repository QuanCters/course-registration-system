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
import { resyncRegistrationState } from "@/lib/query/options";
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

    // Now backend is healthy again -> manual recheck unlocks after successful GET resync + confirmation
    failResync = false;
    fireEvent.click(screen.getByRole("button", { name: "Kiểm tra lại kết quả" }));
    await waitFor(() => {
      expect(screen.getByText("Đã cập nhật danh sách đăng ký")).toBeInTheDocument();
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

    await waitFor(() => expect(screen.getByText("Đã cập nhật danh sách đăng ký")).toBeInTheDocument());
    expect(statusLookupCalls).toBe(2);
    expect(screen.getByText(/Đăng ký thành công \(Lượt #42\)/)).toBeInTheDocument();
  });

  it("keeps request_id on manual recheck when unrecorded, supports stop-waiting AlertDialog -> unresolved -> late confirm, and validates P2 guards", async () => {
    // 1) Incomplete receipt shape (missing boolean accepted) is rejected as network_uncertain
    const badReceiptClient = createApiClient({
      fetchImpl: vi.fn(async () => new Response(JSON.stringify({ turn_no: 1, result_code: "00000", detail: "ok" }), { status: 200 })),
    });
    await expect(badReceiptClient.requestSection({ section_id: 1 })).rejects.toMatchObject({
      code: "network_uncertain",
      isUncertainNetwork: true,
    });

    // 2) Full recovery manual recheck + stop-waiting -> unresolved -> late confirmation + P2 page=2 / debounce / pending-enrollments guards
    replaceMock.mockClear();
    let statusFound = false;
    let statusLookupCalls = 0;
    let postCalls = 0;
    let enrollmentFetchResolved = false;
    let resolveEnrollments!: (res: Response) => void;
    const delayedEnrollmentsPromise = new Promise<Response>((resolve) => {
      resolveEnrollments = resolve;
    });

    const multiPageOfferings: OfferingsResponse = {
      items: Array.from({ length: 20 }, (_, i) => ({
        offering_id: 100 + i,
        semester_id: 1,
        course_id: 10 + i,
        course_code: i === 0 ? "CS101" : `C${100 + i}`,
        course_name: i === 0 ? "Nhập môn Lập trình" : `Học phần ${i}`,
        credits: 4,
        is_common: true,
        section_count: 1,
        available_seats: 2,
      })),
      page: 1,
      page_size: 20,
      total: 40,
    };

    const serverClockDate = new Date(Date.now() - 120_000).toUTCString(); // simulates client clock 2 minutes fast
    const opensInRealTime = new Date(Date.now() - 120_000 + 120).toISOString();
    let semesterCalls = 0;

    const fetchMock = vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
      const url = String(input);
      const method = init?.method ?? "GET";
      if (url === "/api/v1/me") {
        return new Response(JSON.stringify(baseMe), { status: 200, headers: { Date: serverClockDate } });
      }
      if (url === "/api/v1/semesters") {
        semesterCalls++;
        return new Response(
          JSON.stringify(
            semesterCalls === 1
              ? {
                  items: [
                    {
                      ...makeSemesters().items[0],
                      active_period: null,
                      periods: [
                        {
                          period_id: 10,
                          phase: "official",
                          opens_at: opensInRealTime,
                          closes_at: new Date(Date.now() + 3_600_000).toISOString(),
                          can_register: true,
                          can_switch: true,
                          can_cancel: true,
                        },
                      ],
                    },
                  ],
                }
              : makeSemesters(),
          ),
          { status: 200, headers: { Date: serverClockDate } },
        );
      }
      if (url.startsWith("/api/v1/semesters/1/offerings")) {
        const parsed = new URL(url, "http://localhost");
        const p = Number(parsed.searchParams.get("page") ?? "1");
        return new Response(JSON.stringify({ ...multiPageOfferings, page: p }), { status: 200 });
      }
      if (url === "/api/v1/offerings/100/sections") {
        return new Response(JSON.stringify(cs101Sections), { status: 200 });
      }
      if (url.startsWith("/api/v1/enrollments/details")) {
        if (!enrollmentFetchResolved) {
          return delayedEnrollmentsPromise;
        }
        return new Response(JSON.stringify({ items: [] }), { status: 200 });
      }
      if (url === "/api/v1/registrations" && method === "POST") {
        postCalls++;
        throw new DOMException("Timed out", "AbortError");
      }
      if (url.startsWith("/api/v1/registrations/requests/")) {
        statusLookupCalls++;
        const reqId = url.split("/").pop() ?? "";
        if (!statusFound) {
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
              turn_no: 77,
              accepted: true,
              result_code: "00000",
              detail: "Thành công",
              enrollment_id: 955,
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
      <RegistrationWorkspace client={client} searchDebounceMs={40} recoveryPollDelaysMs={[0, 10]} />,
      qc,
      "vi",
    );

    // Client clock 2 minutes ahead syncs via HTTP Date header and unlocks after real server time passes
    await waitFor(() => expect(screen.getByRole("button", { name: /CS101/ })).toBeInTheDocument());
    fireEvent.click(screen.getByRole("button", { name: /CS101/ }));
    // While enrollments/details is still pending, submit button stays disabled
    expect(await screen.findByTestId("submit-option-201-302")).toBeDisabled();

    enrollmentFetchResolved = true;
    resolveEnrollments(new Response(JSON.stringify({ items: [] }), { status: 200 }));

    await waitFor(() => expect(screen.getByTestId("submit-option-201-302")).toBeEnabled(), {
      timeout: 2000,
    });

    // Trigger page 2 change and verify search debounce effect does NOT overwrite page=2 back to page=1
    fireEvent.click(screen.getByRole("button", { name: "Sau" }));
    await waitFor(() => expect(replaceMock).toHaveBeenCalledWith("/registration?page=2"));
    await new Promise((r) => setTimeout(r, 80));
    expect(replaceMock).not.toHaveBeenCalledWith("/registration");

    // Re-select CS101 on page list & test debounce locks stale view briefly before resolving
    fireEvent.change(screen.getByLabelText("Tìm theo mã môn hoặc tên môn..."), { target: { value: "CS" } });
    expect(screen.queryByTestId("selected-offering-heading")).not.toBeInTheDocument();
    await waitFor(() => expect(screen.getByRole("button", { name: /CS101/ })).toBeInTheDocument());
    fireEvent.click(screen.getByRole("button", { name: /CS101/ }));
    await waitFor(() => expect(screen.getByTestId("submit-option-201-302")).toBeEnabled());

    // Trigger timeout -> sync_failed with listsRefreshedAfterPoll=true -> shows BOTH Recheck and Stop-waiting
    fireEvent.click(screen.getByTestId("submit-option-201-302"));
    await waitFor(() =>
      expect(screen.getByText("Chưa xác nhận được kết quả xử lý của yêu cầu vừa gửi")).toBeInTheDocument(),
    );
    const savedReqId = useRegistrationUIStore.getState().lastUncertainRequestId;
    expect(savedReqId).toBeTruthy();

    // Manual recheck with found=false MUST NOT mark synced and MUST keep lastUncertainRequestId
    const beforeRecheckLookups = statusLookupCalls;
    fireEvent.click(screen.getByRole("button", { name: "Kiểm tra lại kết quả" }));
    await waitFor(() => {
      expect(statusLookupCalls).toBeGreaterThanOrEqual(beforeRecheckLookups + 2);
      expect(useRegistrationUIStore.getState().syncRecoveryStatus).toBe("sync_failed");
    });
    expect(screen.queryByText("Đã cập nhật danh sách đăng ký")).not.toBeInTheDocument();
    expect(useRegistrationUIStore.getState().lastUncertainRequestId).toBe(savedReqId);

    // Secondary button: Stop waiting opens AlertDialog with exact confirmation wording
    fireEvent.click(screen.getByRole("button", { name: "Dừng chờ xác nhận" }));
    expect(
      await screen.findByText(
        "Hệ thống chưa xác định được kết quả của yêu cầu trước. Yêu cầu này vẫn có thể được xử lý. Bạn có muốn dừng chờ và tiếp tục sử dụng hệ thống không?",
      ),
    ).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "Xác nhận" }));

    await waitFor(() =>
      expect(screen.getByText("Đang có yêu cầu trước chưa xác định kết quả")).toBeInTheDocument(),
    );
    expect(useRegistrationUIStore.getState().syncRecoveryStatus).toBe("unresolved");
    expect(useRegistrationUIStore.getState().unresolvedRequests.map((entry) => entry.requestId)).toEqual([
      savedReqId,
    ]);
    expect(screen.getByTestId("submit-option-201-302")).toBeEnabled();
    expect(postCalls).toBe(1);

    // Later resolution: clicking recheck when backend now has outcome transitions unresolved -> synced cleanly
    statusFound = true;
    fireEvent.click(screen.getByRole("button", { name: "Kiểm tra lại kết quả" }));
    await waitFor(() => expect(screen.getByText("Đã cập nhật danh sách đăng ký")).toBeInTheDocument());
    expect(screen.getByText(/Đăng ký thành công \(Lượt #77\)/)).toBeInTheDocument();
    expect(useRegistrationUIStore.getState().unresolvedRequests).toEqual([]);
    expect(postCalls).toBe(1);
  });

  it("tracks multiple consecutive unresolved requests without dropping earlier entries until all settle", async () => {
    const confirmedIds = new Set<string>();
    const postedIds: string[] = [];
    let failSecondPost = true;

    const fetchMock = vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
      const url = String(input);
      const method = init?.method ?? "GET";
      if (url === "/api/v1/me") return new Response(JSON.stringify(baseMe), { status: 200 });
      if (url === "/api/v1/semesters") return new Response(JSON.stringify(makeSemesters()), { status: 200 });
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
        const body = JSON.parse(String(init?.body ?? "{}")) as { request_id: string };
        postedIds.push(body.request_id);
        if (postedIds.length <= 2 && failSecondPost) {
          throw new DOMException("Timed out", "AbortError");
        }
        return new Response(
          JSON.stringify({
            turn_no: 90,
            accepted: true,
            result_code: "00000",
            detail: "OK",
            enrollment_id: 901,
            policy_code: "P-V1",
          }),
          { status: 200 },
        );
      }
      if (url.startsWith("/api/v1/registrations/requests/")) {
        const reqId = url.split("/").pop() ?? "";
        if (confirmedIds.has(reqId)) {
          return new Response(
            JSON.stringify({
              request_id: reqId,
              found: true,
              operation: "register",
              status: "completed",
              http_status: 200,
              receipt: {
                turn_no: reqId === postedIds[0] ? 71 : 72,
                accepted: true,
                result_code: "00000",
                detail: "Thành công",
                enrollment_id: reqId === postedIds[0] ? 701 : 702,
                policy_code: "P-V1",
              },
            }),
            { status: 200 },
          );
        }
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

    // 1st interrupted POST -> Stop waiting -> unresolved #1
    fireEvent.click(await screen.findByTestId("submit-option-201-302"));
    await waitFor(() =>
      expect(screen.getByText("Chưa xác nhận được kết quả xử lý của yêu cầu vừa gửi")).toBeInTheDocument(),
    );
    fireEvent.click(screen.getByRole("button", { name: "Dừng chờ xác nhận" }));
    fireEvent.click(await screen.findByRole("button", { name: "Xác nhận" }));
    await waitFor(() =>
      expect(screen.getByText("Đang có yêu cầu trước chưa xác định kết quả")).toBeInTheDocument(),
    );

    // 2nd interrupted POST while 1st is unresolved -> Stop waiting -> 2 unresolved requests kept
    fireEvent.click(screen.getByTestId("submit-option-201-302"));
    await waitFor(() =>
      expect(screen.getByText("Chưa xác nhận được kết quả xử lý của yêu cầu vừa gửi")).toBeInTheDocument(),
    );
    fireEvent.click(screen.getByRole("button", { name: "Dừng chờ xác nhận" }));
    fireEvent.click(await screen.findByRole("button", { name: "Xác nhận" }));
    await waitFor(() =>
      expect(screen.getByText("Đang có 2 yêu cầu trước chưa xác định kết quả")).toBeInTheDocument(),
    );
    expect(postedIds).toHaveLength(2);
    expect(useRegistrationUIStore.getState().unresolvedRequests.map((entry) => entry.requestId)).toEqual([
      postedIds[0],
      postedIds[1],
    ]);

    // 3rd POST succeeds while 2 prior requests remain unresolved -> still keeps banner & both IDs!
    failSecondPost = false;
    fireEvent.click(screen.getByTestId("submit-option-201-302"));
    await waitFor(() => expect(screen.getByText(/Đăng ký thành công \(Lượt #90\)/)).toBeInTheDocument());
    expect(screen.getByText("Đang có 2 yêu cầu trước chưa xác định kết quả")).toBeInTheDocument();

    // Only req1 settles on first recheck -> removes req1, stays unresolved with 1 item remaining (never fake synced!)
    confirmedIds.add(postedIds[0]);
    fireEvent.click(screen.getByRole("button", { name: "Kiểm tra lại kết quả" }));
    await waitFor(() =>
      expect(screen.getByText("Đang có yêu cầu trước chưa xác định kết quả")).toBeInTheDocument(),
    );
    expect(screen.queryByText("Đã cập nhật danh sách đăng ký")).not.toBeInTheDocument();
    expect(useRegistrationUIStore.getState().unresolvedRequests.map((entry) => entry.requestId)).toEqual([
      postedIds[1],
    ]);

    // Remaining req2 settles on next focus check -> clears all unresolved requests and shows synced
    confirmedIds.add(postedIds[1]);
    fireEvent(window, new Event("focus"));
    await waitFor(() => expect(screen.getByText("Đã cập nhật danh sách đăng ký")).toBeInTheDocument());
    expect(useRegistrationUIStore.getState().unresolvedRequests).toEqual([]);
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
    expect(screen.queryByText("Đã cập nhật danh sách đăng ký")).not.toBeInTheDocument();
    expect(screen.getByTestId("submit-option-201-302")).toBeDisabled();
  });

  it("prevents late unresolved recheck A from clearing active lock B and drops stale session responses", async () => {
    const reqA = "00000000-0000-4000-8000-0000000000aa";
    const reqB = "00000000-0000-4000-8000-0000000000bb";

    for (const aFound of [true, false]) {
      useRegistrationUIStore.getState().reset();
      useRegistrationUIStore.getState().setSyncRecovery("unresolved", null, {
        requestId: reqA,
        semesterId: 1,
        offeringId: 100,
      });

      let resolveA!: (res: Response) => void;
      const promiseA = new Promise<Response>((resolve) => {
        resolveA = resolve;
      });

      const client = createApiClient({
        fetchImpl: vi.fn(async (input: RequestInfo | URL) => {
          const url = String(input);
          if (url.endsWith(reqA)) return promiseA;
          if (url.endsWith(reqB)) {
            return new Response(JSON.stringify({ request_id: reqB, found: false }), { status: 200 });
          }
          return new Response(JSON.stringify({ items: [] }), { status: 200 });
        }),
      });
      const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } });

      // Start rechecking unresolved request A (in flight)
      const checkAPromise = resyncRegistrationState(qc, 1, 100, {
        client,
        fromUnresolvedBanner: true,
        pollDelaysMs: [0],
      });

      // Meanwhile request B times out and enters sync_failed locking the UI
      await resyncRegistrationState(qc, 1, 100, {
        client,
        requestId: reqB,
        requireConfirmation: true,
        pollDelaysMs: [0],
      });
      expect(useRegistrationUIStore.getState().syncRecoveryStatus).toBe("sync_failed");
      expect(useRegistrationUIStore.getState().lastUncertainRequestId).toBe(reqB);

      // Now late response for A arrives
      resolveA(
        new Response(
          JSON.stringify(
            aFound
              ? {
                  request_id: reqA,
                  found: true,
                  operation: "register",
                  status: "completed",
                  http_status: 200,
                  receipt: {
                    turn_no: 11,
                    accepted: true,
                    result_code: "00000",
                    detail: "OK",
                    enrollment_id: 211,
                    policy_code: "v1",
                  },
                }
              : { request_id: reqA, found: false },
          ),
          { status: 200 },
        ),
      );
      await checkAPromise;

      const state = useRegistrationUIStore.getState();
      // B MUST stay locked in sync_failed and MUST NOT be moved into unresolvedRequests!
      expect(state.syncRecoveryStatus).toBe("sync_failed");
      expect(state.lastUncertainRequestId).toBe(reqB);
      expect(state.unresolvedRequests.map((x) => x.requestId)).toEqual(aFound ? [] : [reqA]);
    }

    // Session reset drops in-flight recovery response completely
    useRegistrationUIStore.getState().reset();
    let resolveStale!: (res: Response) => void;
    const stalePromise = new Promise<Response>((resolve) => {
      resolveStale = resolve;
    });
    const staleClient = createApiClient({
      fetchImpl: vi.fn(async () => stalePromise),
    });
    const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } });
    const oldCheck = resyncRegistrationState(qc, 1, 100, {
      client: staleClient,
      requestId: reqA,
      requireConfirmation: true,
      pollDelaysMs: [0],
    });
    // Logout / reset happens before old response arrives
    useRegistrationUIStore.getState().reset();
    resolveStale(
      new Response(
        JSON.stringify({
          request_id: reqA,
          found: true,
          operation: "register",
          status: "completed",
          http_status: 200,
          receipt: {
            turn_no: 99,
            accepted: true,
            result_code: "00000",
            detail: "STALE",
            enrollment_id: 999,
            policy_code: "v1",
          },
        }),
        { status: 200 },
      ),
    );
    await expect(oldCheck).resolves.toBe(false);
    expect(useRegistrationUIStore.getState().syncRecoveryStatus).toBe("idle");
    expect(useRegistrationUIStore.getState().lastReceipt).toBeNull();
  });

  it("keeps confirmed unresolved request recoverable when list refresh fails and refreshes its original semesterId", async () => {
    const reqA = "00000000-0000-4000-8000-0000000000cc";
    useRegistrationUIStore.getState().reset();
    useRegistrationUIStore.getState().setSelectedSemesterId(2);
    useRegistrationUIStore.getState().setSyncRecovery("unresolved", null, {
      requestId: reqA,
      semesterId: 1,
      offeringId: 100,
    });

    let statusCalls = 0;
    const refreshedSemesters: number[] = [];
    let failRefresh = true;

    const client = createApiClient({
      fetchImpl: vi.fn(async (input: RequestInfo | URL) => {
        const url = String(input);
        if (url.endsWith(reqA)) {
          statusCalls += 1;
          return new Response(
            JSON.stringify({
              request_id: reqA,
              found: true,
              operation: "register",
              status: "completed",
              http_status: 200,
              receipt: {
                turn_no: 55,
                accepted: true,
                result_code: "00000",
                detail: "OK",
                enrollment_id: 555,
                policy_code: "v1",
              },
            }),
            { status: 200 },
          );
        }
        return new Response(JSON.stringify({ items: [] }), { status: 200 });
      }),
    });

    const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } });
    qc.setQueryData(["enrollments", "details", 1], { items: [] });
    // Spy on refetchQueries to verify semester 1 refresh and simulate transient refresh failure.
    vi.spyOn(qc, "refetchQueries").mockImplementation(async (filters) => {
      const key = filters?.queryKey as unknown[] | undefined;
      if (key?.[0] === "enrollments" && key?.[1] === "details" && typeof key?.[2] === "number") {
        refreshedSemesters.push(key[2]);
      }
      if (failRefresh) {
        throw new Error("refresh network down");
      }
    });

    // 1st recheck: UUID confirms, but list refresh fails -> MUST NOT drop reqA or report synced
    const first = await resyncRegistrationState(qc, 2, null, {
      client,
      fromUnresolvedBanner: true,
      pollDelaysMs: [0],
    });
    expect(first).toBe(false);
    expect(statusCalls).toBe(1);
    expect(refreshedSemesters).toContain(1);
    expect(useRegistrationUIStore.getState().syncRecoveryStatus).toBe("unresolved");
    expect(useRegistrationUIStore.getState().unresolvedRequests).toEqual([
      { requestId: reqA, semesterId: 1, offeringId: 100, outcomeConfirmed: true },
    ]);

    // 2nd recheck: skips re-polling already-confirmed UUID, retries list refresh -> succeeds & marks synced!
    failRefresh = false;
    const second = await resyncRegistrationState(qc, 2, null, {
      client,
      fromUnresolvedBanner: true,
      pollDelaysMs: [0],
    });
    expect(second).toBe(true);
    expect(statusCalls).toBe(1);
    expect(useRegistrationUIStore.getState().unresolvedRequests).toEqual([]);
    expect(useRegistrationUIStore.getState().syncRecoveryStatus).toBe("synced");
  });

  it("enforces HTTP 200 and strict UUID/status contracts on client endpoints", async () => {
    const reqId = "12345678-1234-4234-8234-1234567890ab";
    const otherId = "87654321-1234-4234-8234-1234567890ab";

    // POST /registrations receiving 204/205 must be treated as uncertain network error, never success.
    for (const badStatus of [204, 205]) {
      const client = createApiClient({
        fetchImpl: vi.fn(async () => new Response(null, { status: badStatus })),
      });
      await expect(client.requestSection({ section_id: 1, request_id: reqId })).rejects.toMatchObject({
        code: "network_uncertain",
        isUncertainNetwork: true,
      });
    }

    // GET /registrations/requests/:id rejects mismatched UUID and contradictory found=true payloads
    const badStatusPayloads = [
      { request_id: otherId, found: false },
      { request_id: reqId, found: true, operation: "register", status: "completed", http_status: 200 },
      { request_id: reqId, found: true, operation: "cancel", status: "completed", http_status: 200 },
      { request_id: reqId, found: true, operation: "cancel", status: "rejected", http_status: 409 },
    ];
    for (const payload of badStatusPayloads) {
      const client = createApiClient({
        fetchImpl: vi.fn(async () => new Response(JSON.stringify(payload), { status: 200 })),
      });
      await expect(client.getRegistrationRequestStatus(reqId)).rejects.toMatchObject({
        code: "invalid_response",
      });
    }
  });
});
