"use client";

import React, { createContext, useContext } from "react";
import type {
  AuthStatusResponse,
  CancelRegistrationRequest,
  EnrollmentDetailsResponse,
  LoginRequest,
  MeResponse,
  OfferingsResponse,
  ReceiptResponse,
  RegistrationRequest,
  SectionsResponse,
  SemestersResponse,
} from "@/types/api";

const DEFAULT_CLIENT_TIMEOUT_MS = 15_000;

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
}

function isReceiptShape(value: unknown): value is ReceiptResponse {
  if (!value || typeof value !== "object") {
    return false;
  }
  const obj = value as Record<string, unknown>;
  return typeof obj.turn_no === "number" && typeof obj.result_code === "string";
}

function isErrorShape(value: unknown): value is { code: string; error: string } {
  if (!value || typeof value !== "object") {
    return false;
  }
  const obj = value as Record<string, unknown>;
  return typeof obj.code === "string" && typeof obj.error === "string";
}

export function createApiClient(options: ApiClientOptions = {}): ApiClient {
  const fetchImpl = options.fetchImpl ?? ((...args: Parameters<typeof fetch>) => fetch(...args));
  const timeoutMs = options.timeoutMs ?? DEFAULT_CLIENT_TIMEOUT_MS;

  async function request<T>(path: string, init: RequestInit = {}): Promise<T> {
    const controller = new AbortController();
    const timer = setTimeout(() => controller.abort(), timeoutMs);

    const headers = new Headers(init.headers);
    headers.set("Accept", "application/json");
    headers.set("X-CSRF-Protection", "1");
    if (init.body !== undefined && !headers.has("Content-Type")) {
      headers.set("Content-Type", "application/json");
    }

    let res: Response;
    try {
      res = await fetchImpl(path, {
        ...init,
        headers,
        credentials: "same-origin",
        signal: controller.signal,
      });
    } catch {
      clearTimeout(timer);
      throw new ApiClientError(0, "network_uncertain", "Connection interrupted or timed out", {
        isUncertainNetwork: true,
      });
    }
    clearTimeout(timer);

    if (res.status === 204 || res.status === 205) {
      return undefined as T;
    }

    let parsed: unknown = null;
    try {
      const text = await res.text();
      parsed = text.length > 0 ? JSON.parse(text) : null;
    } catch {
      parsed = null;
    }

    if (res.ok) {
      return parsed as T;
    }

    if (res.status === 401 && path !== "/api/auth/login") {
      options.onUnauthorized?.();
    }

    if (res.status === 409 && isReceiptShape(parsed)) {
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
      errCode === "concurrency_conflict" ||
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
      request<void>("/api/auth/logout", {
        method: "POST",
      }),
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
      request<ReceiptResponse>("/api/v1/registrations", {
        method: "POST",
        body: JSON.stringify(body),
      }),
    cancelEnrollment: (body) =>
      request<void>("/api/v1/registrations/cancel", {
        method: "POST",
        body: JSON.stringify(body),
      }),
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
