"use client";

import { useEffect, useRef } from "react";
import { QueryClient, useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { ApiClientError, defaultApiClient, useApiClient, type ApiClient } from "@/lib/api/client";
import { useRegistrationUIStore } from "@/stores/registration-ui-store";
import type {
  RegistrationRequest,
  RegistrationRequestStatusResponse,
  SemesterItem,
} from "@/types/api";
import { queryKeys } from "./keys";

const MAX_SETTIMEOUT_MS = 2_147_483_647;
const PERIOD_BOUNDARY_BUFFER_MS = 150;
const CLOCK_SKEW_GRACE_MS = 5_000;
const CLOCK_SKEW_RETRY_MS = 1_000;
const PERIOD_ERROR_CODES = new Set(["P1001", "P1014"]);
const DEFAULT_RECOVERY_POLL_DELAYS_MS = [0, 200, 400, 800, 1500, 2000];

export function createRequestId(): string {
  if (typeof globalThis.crypto?.randomUUID === "function") {
    return globalThis.crypto.randomUUID();
  }
  const bytes = new Uint8Array(16);
  if (typeof globalThis.crypto?.getRandomValues === "function") {
    globalThis.crypto.getRandomValues(bytes);
  } else {
    for (let i = 0; i < bytes.length; i++) {
      bytes[i] = Math.floor(Math.random() * 256);
    }
  }
  bytes[6] = (bytes[6] & 0x0f) | 0x40;
  bytes[8] = (bytes[8] & 0x3f) | 0x80;
  const hex = Array.from(bytes, (b) => b.toString(16).padStart(2, "0")).join("");
  return `${hex.slice(0, 8)}-${hex.slice(8, 12)}-${hex.slice(12, 16)}-${hex.slice(16, 20)}-${hex.slice(20)}`;
}

function sleep(ms: number): Promise<void> {
  return new Promise((resolve) => setTimeout(resolve, ms));
}

export function getNextSemesterTransitionDelayMs(
  semesters: SemesterItem[] | undefined,
  nowMs: number = Date.now(),
): number | null {
  if (!semesters || semesters.length === 0) {
    return null;
  }

  let nearestMs: number | null = null;
  let needsSkewRetry = false;

  for (const semester of semesters) {
    const activeClosesMs = semester.active_period
      ? Date.parse(semester.active_period.closes_at)
      : NaN;
    if (
      semester.active_period &&
      Number.isFinite(activeClosesMs) &&
      activeClosesMs <= nowMs &&
      nowMs - activeClosesMs <= CLOCK_SKEW_GRACE_MS
    ) {
      needsSkewRetry = true;
    }

    const periods = semester.active_period
      ? [...semester.periods, semester.active_period]
      : semester.periods;
    for (const period of periods) {
      const opensMs = Date.parse(period.opens_at);
      if (
        !semester.active_period &&
        Number.isFinite(opensMs) &&
        opensMs <= nowMs &&
        nowMs - opensMs <= CLOCK_SKEW_GRACE_MS
      ) {
        needsSkewRetry = true;
      }

      for (const ts of [opensMs, Date.parse(period.closes_at)]) {
        if (!Number.isFinite(ts) || ts <= nowMs) {
          continue;
        }
        if (nearestMs === null || ts < nearestMs) {
          nearestMs = ts;
        }
      }
    }
  }

  if (needsSkewRetry) {
    return CLOCK_SKEW_RETRY_MS;
  }

  if (nearestMs === null) {
    return null;
  }

  return Math.min(nearestMs - nowMs + PERIOD_BOUNDARY_BUFFER_MS, MAX_SETTIMEOUT_MS);
}

export function createAppQueryClient(): QueryClient {
  return new QueryClient({
    defaultOptions: {
      queries: {
        staleTime: 10_000,
        refetchOnWindowFocus: false,
        retry: (failureCount, error) => {
          if (error instanceof ApiClientError) {
            if (error.status === 401 || error.status === 403 || error.status === 404 || error.status === 409) {
              return false;
            }
          }
          return failureCount < 1;
        },
      },
      mutations: {
        retry: false,
      },
    },
  });
}

async function applyConfirmedOutcome(
  queryClient: QueryClient,
  status: RegistrationRequestStatusResponse,
): Promise<void> {
  const store = useRegistrationUIStore.getState();
  if (status.operation === "register" && status.receipt) {
    store.setLastReceipt(status.receipt);
    store.setLastError(null);
    if (PERIOD_ERROR_CODES.has(status.receipt.result_code)) {
      await queryClient.invalidateQueries({ queryKey: queryKeys.semesters });
    }
    return;
  }
  if (status.status === "rejected" && status.error) {
    store.setLastReceipt(null);
    store.setLastError({ code: status.error.code, detail: status.error.error });
    if (PERIOD_ERROR_CODES.has(status.error.code)) {
      await queryClient.invalidateQueries({ queryKey: queryKeys.semesters });
    }
    return;
  }
  if (status.operation === "cancel" && status.status === "completed") {
    store.setLastReceipt(null);
    store.setLastError(null);
  }
}

async function refetchRegistrationLists(
  queryClient: QueryClient,
  semesterId: number | null,
  offeringIds: number | null | Array<number | null>,
): Promise<void> {
  const tasks: Array<Promise<unknown>> = [];
  if (semesterId !== null) {
    tasks.push(
      queryClient.refetchQueries(
        { queryKey: queryKeys.enrollmentDetails(semesterId), exact: true },
        { throwOnError: true },
      ),
    );
    tasks.push(
      queryClient.refetchQueries(
        { queryKey: queryKeys.offeringsBySemester(semesterId) },
        { throwOnError: true },
      ),
    );
  }
  const uniqueOfferingIds = new Set<number>();
  const rawList = Array.isArray(offeringIds) ? offeringIds : [offeringIds];
  for (const id of rawList) {
    if (id !== null && id > 0) {
      uniqueOfferingIds.add(id);
    }
  }
  for (const offeringId of uniqueOfferingIds) {
    tasks.push(
      queryClient.refetchQueries(
        { queryKey: queryKeys.sections(offeringId), exact: true },
        { throwOnError: true },
      ),
    );
  }
  await Promise.all(tasks);
}

export interface ResyncOptions {
  client?: ApiClient;
  requestId?: string | null;
  requireConfirmation?: boolean;
  pollDelaysMs?: number[];
  fromUnresolvedBanner?: boolean;
}

export async function resyncRegistrationState(
  queryClient: QueryClient,
  semesterId: number | null,
  offeringId: number | null,
  options: ResyncOptions = {},
): Promise<boolean> {
  const store = useRegistrationUIStore.getState();
  const client = options.client ?? defaultApiClient;
  const requestId = options.requestId ?? null;
  const requireConfirmation = options.requireConfirmation ?? Boolean(requestId);
  const pollDelaysMs = options.pollDelaysMs ?? DEFAULT_RECOVERY_POLL_DELAYS_MS;
  const fromUnresolvedBanner = options.fromUnresolvedBanner ?? false;

  if (!fromUnresolvedBanner) {
    store.setSyncRecovery("syncing", "network_uncertain", { requestId, offeringId });
  }

  try {
    if (fromUnresolvedBanner) {
      const pending =
        store.unresolvedRequests.length > 0
          ? [...store.unresolvedRequests]
          : requestId
            ? [{ requestId, offeringId }]
            : [];
      const affectedOfferings: Array<number | null> = [offeringId];
      for (const item of pending) {
        affectedOfferings.push(item.offeringId);
        const status = await client.getRegistrationRequestStatus(item.requestId);
        if (status.found) {
          await applyConfirmedOutcome(queryClient, status);
          useRegistrationUIStore.getState().removeUnresolvedRequest(item.requestId);
        }
      }

      await refetchRegistrationLists(queryClient, semesterId, affectedOfferings);

      const latestStore = useRegistrationUIStore.getState();
      if (latestStore.unresolvedRequests.length > 0) {
        latestStore.setSyncRecovery("unresolved", "request_not_recorded");
        return false;
      }
      latestStore.setSyncRecovery("synced", null);
      return true;
    }

    let requestConfirmed = !requireConfirmation || !requestId;

    if (requestId) {
      const delays = requireConfirmation ? pollDelaysMs : [0];
      for (const delayMs of delays) {
        if (delayMs > 0) {
          await sleep(delayMs);
        }
        const status = await client.getRegistrationRequestStatus(requestId);
        if (status.found) {
          requestConfirmed = true;
          await applyConfirmedOutcome(queryClient, status);
          useRegistrationUIStore.getState().removeUnresolvedRequest(requestId);
          break;
        }
      }
    }

    await refetchRegistrationLists(queryClient, semesterId, offeringId);

    const latestStore = useRegistrationUIStore.getState();
    if (!requestConfirmed) {
      latestStore.setSyncRecovery("sync_failed", "request_not_recorded", {
        requestId,
        offeringId,
        listsRefreshedAfterPoll: true,
      });
      return false;
    }

    if (latestStore.unresolvedRequests.length > 0) {
      latestStore.setSyncRecovery("unresolved", null);
    } else {
      latestStore.setSyncRecovery("synced", null);
    }
    return true;
  } catch (err) {
    const msg = err instanceof ApiClientError ? err.code : "network_uncertain";
    const latestStore = useRegistrationUIStore.getState();
    if (fromUnresolvedBanner) {
      latestStore.setSyncRecovery("unresolved", msg);
    } else {
      latestStore.setSyncRecovery("sync_failed", msg, {
        requestId,
        offeringId,
        listsRefreshedAfterPoll: false,
      });
    }
    return false;
  }
}

export async function checkUnresolvedRequestsOnce(
  queryClient: QueryClient,
  semesterId: number | null,
  fallbackOfferingId: number | null,
  clientOverride?: ApiClient,
): Promise<boolean> {
  const client = clientOverride ?? defaultApiClient;
  const snapshot = [...useRegistrationUIStore.getState().unresolvedRequests];
  if (snapshot.length === 0) {
    return false;
  }

  let confirmedAny = false;
  const affectedOfferings: Array<number | null> = [fallbackOfferingId];
  try {
    for (const item of snapshot) {
      affectedOfferings.push(item.offeringId);
      const status = await client.getRegistrationRequestStatus(item.requestId);
      if (status.found) {
        confirmedAny = true;
        await applyConfirmedOutcome(queryClient, status);
        useRegistrationUIStore.getState().removeUnresolvedRequest(item.requestId);
      }
    }
    if (confirmedAny) {
      await refetchRegistrationLists(queryClient, semesterId, affectedOfferings);
    }
    const store = useRegistrationUIStore.getState();
    if (store.unresolvedRequests.length === 0 && store.syncRecoveryStatus === "unresolved") {
      store.setSyncRecovery("synced", null);
    }
    return confirmedAny;
  } catch {
    return confirmedAny;
  }
}

export function useMeQuery(clientOverride?: ApiClient) {
  const client = useApiClient(clientOverride);
  return useQuery({
    queryKey: queryKeys.me,
    queryFn: () => client.getMe(),
  });
}

export function useSemestersQuery(clientOverride?: ApiClient) {
  const client = useApiClient(clientOverride);
  const queryClient = useQueryClient();
  const query = useQuery({
    queryKey: queryKeys.semesters,
    queryFn: () => client.getSemesters(),
    refetchOnWindowFocus: true,
  });

  useEffect(() => {
    const serverNowMs = client.getServerNowMs ? client.getServerNowMs() : Date.now();
    const delayMs = getNextSemesterTransitionDelayMs(query.data?.items, serverNowMs);
    if (delayMs === null) {
      return undefined;
    }
    const timer = window.setTimeout(() => {
      void queryClient.invalidateQueries({ queryKey: queryKeys.semesters });
    }, delayMs);
    return () => window.clearTimeout(timer);
  }, [client, query.data, query.dataUpdatedAt, queryClient]);

  return query;
}

export function useOfferingsQuery(
  semesterId: number | null,
  q: string,
  page: number,
  pageSize: number,
  clientOverride?: ApiClient,
) {
  const client = useApiClient(clientOverride);
  return useQuery({
    queryKey: queryKeys.offerings(semesterId ?? 0, q, page, pageSize),
    queryFn: () => client.getOfferings(semesterId as number, { q, page, pageSize }),
    enabled: semesterId !== null && semesterId > 0,
  });
}

export function useSectionsQuery(offeringId: number | null, clientOverride?: ApiClient) {
  const client = useApiClient(clientOverride);
  return useQuery({
    queryKey: queryKeys.sections(offeringId ?? 0),
    queryFn: () => client.getSections(offeringId as number),
    enabled: offeringId !== null && offeringId > 0,
  });
}

export function useEnrollmentDetailsQuery(
  semesterId: number | null,
  enabled = true,
  clientOverride?: ApiClient,
) {
  const client = useApiClient(clientOverride);
  return useQuery({
    queryKey: queryKeys.enrollmentDetails(semesterId ?? 0),
    queryFn: () => client.getEnrollmentDetails(semesterId as number),
    enabled: enabled && semesterId !== null && semesterId > 0,
  });
}

export function useRequestSectionMutation(
  semesterId: number | null,
  offeringId: number | null,
  clientOverride?: ApiClient,
  pollDelaysMs?: number[],
) {
  const client = useApiClient(clientOverride);
  const queryClient = useQueryClient();
  const activeRequestIdRef = useRef<string | null>(null);

  return useMutation({
    retry: false,
    mutationFn: (body: RegistrationRequest) => {
      const requestId = body.request_id ?? createRequestId();
      activeRequestIdRef.current = requestId;
      return client.requestSection({ ...body, request_id: requestId });
    },
    onMutate: () => {
      const store = useRegistrationUIStore.getState();
      store.setLastReceipt(null);
      store.setLastError(null);
    },
    onSuccess: async (receipt) => {
      activeRequestIdRef.current = null;
      const store = useRegistrationUIStore.getState();
      store.setLastReceipt(receipt);
      store.setLastError(null);
      store.markMutationSettled();
      if (semesterId !== null) {
        await queryClient.invalidateQueries({ queryKey: queryKeys.enrollmentDetails(semesterId) });
        await queryClient.invalidateQueries({ queryKey: queryKeys.offeringsBySemester(semesterId) });
      }
      if (offeringId !== null) {
        await queryClient.invalidateQueries({ queryKey: queryKeys.sections(offeringId) });
      }
    },
    onError: async (error, variables) => {
      const requestId = variables.request_id ?? activeRequestIdRef.current;
      activeRequestIdRef.current = null;
      const store = useRegistrationUIStore.getState();
      if (error instanceof ApiClientError) {
        if (error.receipt) {
          store.setLastReceipt(error.receipt);
          store.setLastError(null);
          store.markMutationSettled();
          if (PERIOD_ERROR_CODES.has(error.receipt.result_code)) {
            await queryClient.invalidateQueries({ queryKey: queryKeys.semesters });
          }
          if (semesterId !== null) {
            await queryClient.invalidateQueries({ queryKey: queryKeys.enrollmentDetails(semesterId) });
            await queryClient.invalidateQueries({ queryKey: queryKeys.offeringsBySemester(semesterId) });
          }
          if (offeringId !== null) {
            await queryClient.invalidateQueries({ queryKey: queryKeys.sections(offeringId) });
          }
          return;
        }
        if (error.isUncertainNetwork) {
          await resyncRegistrationState(queryClient, semesterId, offeringId, {
            client,
            requestId,
            requireConfirmation: true,
            pollDelaysMs,
          });
          return;
        }
        store.setLastError({ code: error.code, detail: error.detail });
        store.markMutationSettled();
        if (PERIOD_ERROR_CODES.has(error.code)) {
          await queryClient.invalidateQueries({ queryKey: queryKeys.semesters });
        }
        if (error.status === 409) {
          if (semesterId !== null) {
            await queryClient.invalidateQueries({ queryKey: queryKeys.enrollmentDetails(semesterId) });
            await queryClient.invalidateQueries({ queryKey: queryKeys.offeringsBySemester(semesterId) });
          }
          if (offeringId !== null) {
            await queryClient.invalidateQueries({ queryKey: queryKeys.sections(offeringId) });
          }
        }
        return;
      }
      await resyncRegistrationState(queryClient, semesterId, offeringId, {
        client,
        requestId,
        requireConfirmation: true,
        pollDelaysMs,
      });
    },
  });
}

export interface CancelEnrollmentMutationVariables {
  enrollmentId: number;
  offeringId: number | null;
  requestId?: string;
}

export function useCancelEnrollmentMutation(
  semesterId: number | null,
  fallbackOfferingId: number | null,
  clientOverride?: ApiClient,
  pollDelaysMs?: number[],
) {
  const client = useApiClient(clientOverride);
  const queryClient = useQueryClient();
  const activeRequestIdRef = useRef<string | null>(null);

  return useMutation({
    retry: false,
    mutationFn: (vars: CancelEnrollmentMutationVariables) => {
      const requestId = vars.requestId ?? createRequestId();
      activeRequestIdRef.current = requestId;
      return client.cancelEnrollment({
        enrollment_id: vars.enrollmentId,
        request_id: requestId,
      });
    },
    onMutate: () => {
      const store = useRegistrationUIStore.getState();
      store.setLastReceipt(null);
      store.setLastError(null);
    },
    onSuccess: async (_, vars) => {
      activeRequestIdRef.current = null;
      const targetOfferingId = vars.offeringId ?? fallbackOfferingId;
      const store = useRegistrationUIStore.getState();
      store.setLastReceipt(null);
      store.setLastError(null);
      store.markMutationSettled();
      if (semesterId !== null) {
        await queryClient.invalidateQueries({ queryKey: queryKeys.enrollmentDetails(semesterId) });
        await queryClient.invalidateQueries({ queryKey: queryKeys.offeringsBySemester(semesterId) });
      }
      if (targetOfferingId !== null) {
        await queryClient.invalidateQueries({ queryKey: queryKeys.sections(targetOfferingId) });
      }
    },
    onError: async (error, vars) => {
      const requestId = vars.requestId ?? activeRequestIdRef.current;
      activeRequestIdRef.current = null;
      const targetOfferingId = vars.offeringId ?? fallbackOfferingId;
      const store = useRegistrationUIStore.getState();
      if (error instanceof ApiClientError) {
        if (error.isUncertainNetwork) {
          await resyncRegistrationState(queryClient, semesterId, targetOfferingId, {
            client,
            requestId,
            requireConfirmation: true,
            pollDelaysMs,
          });
          return;
        }
        store.setLastError({ code: error.code, detail: error.detail });
        store.markMutationSettled();
        if (PERIOD_ERROR_CODES.has(error.code)) {
          await queryClient.invalidateQueries({ queryKey: queryKeys.semesters });
        }
        if (error.status === 409) {
          if (semesterId !== null) {
            await queryClient.invalidateQueries({ queryKey: queryKeys.enrollmentDetails(semesterId) });
            await queryClient.invalidateQueries({ queryKey: queryKeys.offeringsBySemester(semesterId) });
          }
          if (targetOfferingId !== null) {
            await queryClient.invalidateQueries({ queryKey: queryKeys.sections(targetOfferingId) });
          }
        }
        return;
      }
      await resyncRegistrationState(queryClient, semesterId, targetOfferingId, {
        client,
        requestId,
        requireConfirmation: true,
        pollDelaysMs,
      });
    },
  });
}
