"use client";

import React, { createContext, useContext } from "react";
import { DEFAULT_BROWSER_MUTATION_TIMEOUT_MS, parsePositiveTimeoutMs } from "./timeout";
import type {
  AuthStatusResponse,
  CancelRegistrationRequest,
  EnrollmentDetailsResponse,
  ErrorResponse,
  LoginRequest,
  MeResponse,
  OfferingsResponse,
  ReceiptResponse,
  RegistrationRequest,
  RegistrationRequestStatusResponse,
  SectionsResponse,
  SemestersResponse,
} from "@/types/api";

const DEFAULT_READ_TIMEOUT_MS = 15_000;
const DEFAULT_MUTATION_TIMEOUT_MS = DEFAULT_BROWSER_MUTATION_TIMEOUT_MS;

export class ApiClientError extends Error {
  readonly status: number;
  readonly code: string;
  readonly detail: string;
  readonly receipt?: ReceiptResponse;
  readonly retryAfter?: number;
  readonly isUncertainNetwork: boolean;

  constructor(
    status: number,
    code: string,
    detail: string,
    options?: {
      receipt?: ReceiptResponse;
      retryAfter?: number;
      isUncertainNetwork?: boolean;
    },
  ) {
    super(detail || code);
    this.name = "ApiClientError";
    this.status = status;
    this.code = code;
    this.detail = detail;
    this.receipt = options?.receipt;
    this.retryAfter = options?.retryAfter;
    this.isUncertainNetwork = options?.isUncertainNetwork ?? false;
  }
}

export interface ApiClientOptions {
  fetchImpl?: typeof fetch;
  timeoutMs?: number;
  mutationTimeoutMs?: number;
  onUnauthorized?: () => void;
}

export interface ApiClient {
  login: (body: LoginRequest) => Promise<AuthStatusResponse>;
  logout: () => Promise<void>;
  getMe: () => Promise<MeResponse>;
  getSemesters: () => Promise<SemestersResponse>;
  getOfferings: (
    semesterId: number,
    params: { q?: string; page?: number; pageSize?: number },
  ) => Promise<OfferingsResponse>;
  getSections: (offeringId: number) => Promise<SectionsResponse>;
  getEnrollmentDetails: (semesterId: number) => Promise<EnrollmentDetailsResponse>;
  requestSection: (body: RegistrationRequest) => Promise<ReceiptResponse>;
  cancelEnrollment: (body: CancelRegistrationRequest) => Promise<void>;
  getRegistrationRequestStatus: (requestId: string) => Promise<RegistrationRequestStatusResponse>;
  getServerNowMs?: () => number;
  setMutationTimeoutMs?: (ms: number) => void;
}

const UUID_PATTERN = /^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/i;

function isReceiptShape(value: unknown): value is ReceiptResponse {
  if (!value || typeof value !== "object") {
    return false;
  }
  const obj = value as Record<string, unknown>;
  if (
    typeof obj.turn_no !== "number" ||
    !Number.isFinite(obj.turn_no) ||
    typeof obj.accepted !== "boolean" ||
    typeof obj.result_code !== "string" ||
    typeof obj.detail !== "string" ||
    !(
      obj.enrollment_id === null ||
      (typeof obj.enrollment_id === "number" && Number.isFinite(obj.enrollment_id))
    ) ||
    !(
      obj.policy_code === null ||
      obj.policy_code === undefined ||
      typeof obj.policy_code === "string"
    )
  ) {
    return false;
  }
  if (obj.accepted) {
    return obj.result_code === "00000" && obj.enrollment_id !== null;
  }
  return obj.result_code !== "00000" && obj.enrollment_id === null;
}

function isErrorShape(value: unknown): value is ErrorResponse {
  if (!value || typeof value !== "object") {
    return false;
  }
  const obj = value as Record<string, unknown>;
  return typeof obj.code === "string" && typeof obj.error === "string";
}

function isRequestStatusShape(value: unknown, expectedRequestId?: string): value is RegistrationRequestStatusResponse {
  if (!value || typeof value !== "object") {
    return false;
  }
  const obj = value as Record<string, unknown>;
  if (typeof obj.request_id !== "string" || !UUID_PATTERN.test(obj.request_id) || typeof obj.found !== "boolean") {
    return false;
  }
  if (expectedRequestId && obj.request_id.toLowerCase() !== expectedRequestId.toLowerCase()) {
    return false;
  }
  if (!obj.found) {
    return obj.receipt === undefined && obj.error === undefined;
  }
  if (obj.operation !== "register" && obj.operation !== "cancel") {
    return false;
  }
  if (obj.status !== "completed" && obj.status !== "rejected") {
    return false;
  }
  if (obj.operation === "register" && obj.status === "completed") {
    return (
      obj.http_status === 200 &&
      isReceiptShape(obj.receipt) &&
      obj.receipt.accepted === true &&
      obj.error === undefined
    );
  }
  if (obj.operation === "register" && obj.status === "rejected") {
    if (obj.http_status !== 409) {
      return false;
    }
    const hasReceipt = obj.receipt !== undefined;
    const hasError = obj.error !== undefined;
    if (hasReceipt === hasError) {
      return false;
    }
    return hasReceipt
      ? isReceiptShape(obj.receipt) && obj.receipt.accepted === false
      : isErrorShape(obj.error);
  }
  if (obj.operation === "cancel" && obj.status === "completed") {
    return obj.http_status === 204 && obj.receipt === undefined && obj.error === undefined;
  }
  // cancel + rejected
  return (
    obj.http_status === 409 &&
    obj.receipt === undefined &&
    isErrorShape(obj.error)
  );
}

export function createApiClient(options: ApiClientOptions = {}): ApiClient {
  const fetchImpl = options.fetchImpl ?? ((...args: Parameters<typeof fetch>) => fetch(...args));
  const readTimeoutMs = options.timeoutMs ?? DEFAULT_READ_TIMEOUT_MS;
  let mutationTimeoutMs =
    options.mutationTimeoutMs ??
    options.timeoutMs ??
    parsePositiveTimeoutMs(process.env.NEXT_PUBLIC_MUTATION_TIMEOUT_MS, DEFAULT_MUTATION_TIMEOUT_MS);
  let serverClockOffsetMs = 0;

  function syncServerClock(headers: Headers): void {
    const dateHeader = headers.get("date");
    if (!dateHeader) {
      return;
    }
    const serverMs = Date.parse(dateHeader);
    if (Number.isFinite(serverMs)) {
      serverClockOffsetMs = serverMs - Date.now();
    }
  }

  async function request<T>(
    path: string,
    init: RequestInit = {},
    requestOptions?: {
      validateOk?: (value: unknown) => boolean;
      timeoutMs?: number;
      expectedStatus?: number;
      allowNoContent?: boolean;
    },
  ): Promise<T> {
    const controller = new AbortController();
    const effectiveTimeoutMs = requestOptions?.timeoutMs ?? readTimeoutMs;
    const timer = setTimeout(() => controller.abort(), effectiveTimeoutMs);
    const method = (init.method ?? "GET").toUpperCase();
    const isMutation = method !== "GET" && method !== "HEAD";

    const headers = new Headers(init.headers);
    headers.set("Accept", "application/json");
    headers.set("X-CSRF-Protection", "1");
    if (init.body !== undefined && !headers.has("Content-Type")) {
      headers.set("Content-Type", "application/json");
    }

    let res: Response;
    let rawText = "";
    try {
      res = await fetchImpl(path, {
        ...init,
        headers,
        credentials: "same-origin",
        signal: controller.signal,
      });

      syncServerClock(res.headers);

      if (res.status === 204 || res.status === 205) {
        if (requestOptions?.allowNoContent && res.status === 204) {
          return undefined as T;
        }
        throw new ApiClientError(
          res.status,
          isMutation ? "network_uncertain" : "invalid_response",
          `Unexpected HTTP ${res.status} response`,
          { isUncertainNetwork: isMutation },
        );
      }

      rawText = await res.text();
    } catch (err) {
      if (err instanceof ApiClientError) {
        throw err;
      }
      throw new ApiClientError(0, "network_uncertain", "Connection interrupted or timed out", {
        isUncertainNetwork: true,
      });
    } finally {
      clearTimeout(timer);
    }

    let parsed: unknown = null;
    let parseFailed = false;
    if (rawText.length === 0) {
      parseFailed = true;
    } else {
      try {
        parsed = JSON.parse(rawText);
      } catch {
        parseFailed = true;
      }
    }

    if (res.ok) {
      if (
        (requestOptions?.expectedStatus !== undefined && res.status !== requestOptions.expectedStatus) ||
        requestOptions?.allowNoContent ||
        parseFailed ||
        (requestOptions?.validateOk && !requestOptions.validateOk(parsed))
      ) {
        throw new ApiClientError(
          res.status,
          isMutation ? "network_uncertain" : "invalid_response",
          "Invalid or incomplete JSON response",
          { isUncertainNetwork: isMutation },
        );
      }
      return parsed as T;
    }

    if (res.status === 401 && path !== "/api/auth/login") {
      options.onUnauthorized?.();
    }

    if (res.status === 409 && isReceiptShape(parsed) && parsed.accepted === false) {
      throw new ApiClientError(409, parsed.result_code, parsed.detail || parsed.result_code, {
        receipt: parsed,
        isUncertainNetwork: false,
      });
    }

    const retryHeader = res.headers.get("retry-after");
    const retryAfter = retryHeader && /^\d+$/.test(retryHeader) ? Number(retryHeader) : undefined;
    const errCode = isErrorShape(parsed)
      ? parsed.code
      : res.status === 504
        ? "gateway_timeout"
        : res.status === 502
          ? "bad_gateway"
          : "invalid_request";
    const errDetail = isErrorShape(parsed) ? parsed.error : `HTTP ${res.status}`;
    const isUncertainNetwork =
      res.status === 502 ||
      res.status === 504 ||
      errCode === "gateway_timeout" ||
      errCode === "bad_gateway";

    throw new ApiClientError(res.status, errCode, errDetail, {
      retryAfter,
      isUncertainNetwork,
    });
  }

  return {
    login: (body) =>
      request<AuthStatusResponse>("/api/auth/login", {
        method: "POST",
        body: JSON.stringify(body),
      }),
    logout: () =>
      request<void>(
        "/api/auth/logout",
        {
          method: "POST",
        },
        { allowNoContent: true },
      ),
    getMe: () => request<MeResponse>("/api/v1/me"),
    getSemesters: () => request<SemestersResponse>("/api/v1/semesters"),
    getOfferings: (semesterId, params) => {
      const qs = new URLSearchParams();
      if (params.q && params.q.trim().length > 0) {
        qs.set("q", params.q.trim());
      }
      if (params.page && params.page > 0) {
        qs.set("page", String(params.page));
      }
      if (params.pageSize && params.pageSize > 0) {
        qs.set("page_size", String(params.pageSize));
      }
      const suffix = qs.toString() ? `?${qs.toString()}` : "";
      return request<OfferingsResponse>(`/api/v1/semesters/${semesterId}/offerings${suffix}`);
    },
    getSections: (offeringId) => request<SectionsResponse>(`/api/v1/offerings/${offeringId}/sections`),
    getEnrollmentDetails: (semesterId) =>
      request<EnrollmentDetailsResponse>(`/api/v1/enrollments/details?semester_id=${semesterId}`),
    requestSection: (body) =>
      request<ReceiptResponse>(
        "/api/v1/registrations",
        {
          method: "POST",
          body: JSON.stringify(body),
        },
        {
          timeoutMs: mutationTimeoutMs,
          expectedStatus: 200,
          validateOk: (val) => isReceiptShape(val) && val.accepted === true,
        },
      ),
    cancelEnrollment: (body) =>
      request<void>(
        "/api/v1/registrations/cancel",
        {
          method: "POST",
          body: JSON.stringify(body),
        },
        {
          timeoutMs: mutationTimeoutMs,
          allowNoContent: true,
        },
      ),
    getRegistrationRequestStatus: (requestId) =>
      request<RegistrationRequestStatusResponse>(
        `/api/v1/registrations/requests/${encodeURIComponent(requestId)}`,
        {},
        {
          expectedStatus: 200,
          validateOk: (val) => isRequestStatusShape(val, requestId),
        },
      ),
    getServerNowMs: () => Date.now() + serverClockOffsetMs,
    setMutationTimeoutMs: (ms) => {
      if (Number.isFinite(ms) && ms > 0) {
        mutationTimeoutMs = Math.floor(ms);
      }
    },
  };
}

export const defaultApiClient = createApiClient();

const ApiClientContext = createContext<ApiClient | null>(null);

export function ApiClientProvider({
  client,
  children,
}: {
  client: ApiClient;
  children: React.ReactNode;
}): React.JSX.Element {
  return React.createElement(ApiClientContext.Provider, { value: client }, children);
}

export function useApiClient(overrideClient?: ApiClient): ApiClient {
  const fromContext = useContext(ApiClientContext);
  return overrideClient ?? fromContext ?? defaultApiClient;
}
