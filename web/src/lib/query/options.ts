"use client";

import { QueryClient, useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { ApiClientError, useApiClient, type ApiClient } from "@/lib/api/client";
import { useRegistrationUIStore } from "@/stores/registration-ui-store";
import type { CancelRegistrationRequest, RegistrationRequest } from "@/types/api";
import { queryKeys } from "./keys";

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

export async function resyncRegistrationState(
  queryClient: QueryClient,
  semesterId: number | null,
  offeringId: number | null,
): Promise<boolean> {
  const store = useRegistrationUIStore.getState();
  store.setSyncRecovery("syncing", "network_uncertain");

  try {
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
    if (offeringId !== null) {
      tasks.push(
        queryClient.refetchQueries(
          { queryKey: queryKeys.sections(offeringId), exact: true },
          { throwOnError: true },
        ),
      );
    }
    await Promise.all(tasks);
    useRegistrationUIStore.getState().setSyncRecovery("synced", null);
    return true;
  } catch (err) {
    const msg = err instanceof ApiClientError ? err.code : "network_uncertain";
    useRegistrationUIStore.getState().setSyncRecovery("sync_failed", msg);
    return false;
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
  return useQuery({
    queryKey: queryKeys.semesters,
    queryFn: () => client.getSemesters(),
  });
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
) {
  const client = useApiClient(clientOverride);
  const queryClient = useQueryClient();

  return useMutation({
    retry: false,
    mutationFn: (body: RegistrationRequest) => client.requestSection(body),
    onMutate: () => {
      const store = useRegistrationUIStore.getState();
      store.setLastReceipt(null);
      store.setLastError(null);
    },
    onSuccess: async (receipt) => {
      const store = useRegistrationUIStore.getState();
      store.setLastReceipt(receipt);
      store.setLastError(null);
      store.setSyncRecovery("idle", null);
      if (semesterId !== null) {
        await queryClient.invalidateQueries({ queryKey: queryKeys.enrollmentDetails(semesterId) });
        await queryClient.invalidateQueries({ queryKey: queryKeys.offeringsBySemester(semesterId) });
      }
      if (offeringId !== null) {
        await queryClient.invalidateQueries({ queryKey: queryKeys.sections(offeringId) });
      }
    },
    onError: async (error) => {
      const store = useRegistrationUIStore.getState();
      if (error instanceof ApiClientError) {
        if (error.receipt) {
          store.setLastReceipt(error.receipt);
          store.setLastError(null);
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
          await resyncRegistrationState(queryClient, semesterId, offeringId);
          return;
        }
        store.setLastError({ code: error.code, detail: error.detail });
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
      await resyncRegistrationState(queryClient, semesterId, offeringId);
    },
  });
}

export function useCancelEnrollmentMutation(
  semesterId: number | null,
  offeringId: number | null,
  clientOverride?: ApiClient,
) {
  const client = useApiClient(clientOverride);
  const queryClient = useQueryClient();

  return useMutation({
    retry: false,
    mutationFn: (body: CancelRegistrationRequest) => client.cancelEnrollment(body),
    onMutate: () => {
      const store = useRegistrationUIStore.getState();
      store.setLastReceipt(null);
      store.setLastError(null);
    },
    onSuccess: async () => {
      const store = useRegistrationUIStore.getState();
      store.setLastReceipt(null);
      store.setLastError(null);
      store.setSyncRecovery("idle", null);
      if (semesterId !== null) {
        await queryClient.invalidateQueries({ queryKey: queryKeys.enrollmentDetails(semesterId) });
        await queryClient.invalidateQueries({ queryKey: queryKeys.offeringsBySemester(semesterId) });
      }
      if (offeringId !== null) {
        await queryClient.invalidateQueries({ queryKey: queryKeys.sections(offeringId) });
      }
    },
    onError: async (error) => {
      const store = useRegistrationUIStore.getState();
      if (error instanceof ApiClientError) {
        if (error.isUncertainNetwork) {
          await resyncRegistrationState(queryClient, semesterId, offeringId);
          return;
        }
        store.setLastError({ code: error.code, detail: error.detail });
        return;
      }
      await resyncRegistrationState(queryClient, semesterId, offeringId);
    },
  });
}
