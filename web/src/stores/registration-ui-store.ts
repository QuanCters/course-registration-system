import { create } from "zustand";
import type { ReceiptResponse } from "@/types/api";

export type SyncRecoveryStatus = "idle" | "syncing" | "synced" | "sync_failed" | "unresolved";

export interface UIErrorState {
  code: string;
  detail: string;
}

export interface UnresolvedRequestState {
  requestId: string;
  semesterId: number | null;
  offeringId: number | null;
  outcomeConfirmed?: boolean;
}

export interface ActiveUncertainRequestState {
  requestId: string | null;
  semesterId: number | null;
  offeringId: number | null;
  phase: "syncing" | "sync_failed";
  outcomeConfirmed: boolean;
  listsRefreshedAfterPoll: boolean;
  message: string | null;
}

export interface RegistrationUIState {
  sessionEpoch: number;
  selectedSemesterId: number | null;
  selectedOfferingId: number | null;
  selectedSectionId: number | null;
  selectedLabId: number | null;
  lastReceipt: ReceiptResponse | null;
  lastError: UIErrorState | null;
  syncRecoveryStatus: SyncRecoveryStatus;
  syncRecoveryMessage: string | null;
  lastUncertainRequestId: string | null;
  lastUncertainOfferingId: number | null;
  listsRefreshedAfterPoll: boolean;
  activeUncertainRequest: ActiveUncertainRequestState | null;
  unresolvedRequests: UnresolvedRequestState[];
  setSelectedSemesterId: (semesterId: number | null) => void;
  setSelectedOfferingId: (offeringId: number | null) => void;
  setSelection: (sectionId: number | null, labId: number | null) => void;
  setLastReceipt: (receipt: ReceiptResponse | null) => void;
  setLastError: (error: UIErrorState | null) => void;
  setSyncRecovery: (
    status: SyncRecoveryStatus,
    message?: string | null,
    uncertain?: {
      requestId?: string | null;
      semesterId?: number | null;
      offeringId?: number | null;
      listsRefreshedAfterPoll?: boolean;
      outcomeConfirmed?: boolean;
    },
  ) => void;
  startActiveRecovery: (params: {
    requestId: string | null;
    semesterId: number | null;
    offeringId: number | null;
  }) => void;
  markActiveOutcomeConfirmed: (requestId: string) => void;
  finishActiveRecovery: (params: {
    requestId: string | null;
    confirmed: boolean;
    listsRefreshed: boolean;
    errorMessage?: string | null;
  }) => void;
  markUnresolvedOutcomeConfirmed: (requestId: string) => void;
  finishUnresolvedCheck: (params: {
    confirmedIds: string[];
    listsRefreshed: boolean;
    errorMessage?: string | null;
  }) => void;
  stopWaitingForConfirmation: () => void;
  markMutationSettled: () => void;
  removeUnresolvedRequest: (requestId: string) => void;
  clearUnresolvedRequests: () => void;
  reset: () => void;
}

const baseState = {
  selectedSemesterId: null as number | null,
  selectedOfferingId: null as number | null,
  selectedSectionId: null as number | null,
  selectedLabId: null as number | null,
  lastReceipt: null as ReceiptResponse | null,
  lastError: null as UIErrorState | null,
  syncRecoveryStatus: "idle" as SyncRecoveryStatus,
  syncRecoveryMessage: null as string | null,
  lastUncertainRequestId: null as string | null,
  lastUncertainOfferingId: null as number | null,
  listsRefreshedAfterPoll: false,
  activeUncertainRequest: null as ActiveUncertainRequestState | null,
  unresolvedRequests: [] as UnresolvedRequestState[],
};

function appendUnresolvedRequest(
  current: UnresolvedRequestState[],
  item: UnresolvedRequestState,
): UnresolvedRequestState[] {
  const existingIdx = current.findIndex((entry) => entry.requestId === item.requestId);
  if (existingIdx === -1) {
    return [...current, item];
  }
  const existing = current[existingIdx];
  const nextSemesterId = item.semesterId ?? existing.semesterId;
  const nextOfferingId = item.offeringId ?? existing.offeringId;
  const nextConfirmed = Boolean(existing.outcomeConfirmed || item.outcomeConfirmed);
  if (
    existing.semesterId === nextSemesterId &&
    existing.offeringId === nextOfferingId &&
    Boolean(existing.outcomeConfirmed) === nextConfirmed
  ) {
    return current;
  }
  return current.map((entry, idx) =>
    idx === existingIdx
      ? {
          ...entry,
          semesterId: nextSemesterId,
          offeringId: nextOfferingId,
          outcomeConfirmed: nextConfirmed,
        }
      : entry,
  );
}

function deriveRecoveryFields(
  active: ActiveUncertainRequestState | null,
  unresolved: UnresolvedRequestState[],
  fallbackStatus: "idle" | "synced",
  unresolvedMessage: string | null,
) {
  if (active) {
    return {
      syncRecoveryStatus: active.phase,
      syncRecoveryMessage: active.message,
      lastUncertainRequestId: active.requestId,
      lastUncertainOfferingId: active.offeringId,
      listsRefreshedAfterPoll: active.phase === "sync_failed" && active.listsRefreshedAfterPoll,
      activeUncertainRequest: active,
      unresolvedRequests: unresolved,
    };
  }
  if (unresolved.length > 0) {
    return {
      syncRecoveryStatus: "unresolved" as SyncRecoveryStatus,
      syncRecoveryMessage: unresolvedMessage,
      lastUncertainRequestId: null,
      lastUncertainOfferingId: null,
      listsRefreshedAfterPoll: false,
      activeUncertainRequest: null,
      unresolvedRequests: unresolved,
    };
  }
  return {
    syncRecoveryStatus: fallbackStatus as SyncRecoveryStatus,
    syncRecoveryMessage: null,
    lastUncertainRequestId: null,
    lastUncertainOfferingId: null,
    listsRefreshedAfterPoll: false,
    activeUncertainRequest: null,
    unresolvedRequests: unresolved,
  };
}

export const useRegistrationUIStore = create<RegistrationUIState>((set) => ({
  sessionEpoch: 0,
  ...baseState,
  setSelectedSemesterId: (selectedSemesterId) =>
    set({
      selectedSemesterId,
      selectedOfferingId: null,
      selectedSectionId: null,
      selectedLabId: null,
    }),
  setSelectedOfferingId: (selectedOfferingId) =>
    set({
      selectedOfferingId,
      selectedSectionId: null,
      selectedLabId: null,
    }),
  setSelection: (selectedSectionId, selectedLabId) => set({ selectedSectionId, selectedLabId }),
  setLastReceipt: (lastReceipt) => set({ lastReceipt }),
  setLastError: (lastError) => set({ lastError }),
  setSyncRecovery: (syncRecoveryStatus, message = null, uncertain) =>
    set((state) => {
      if (syncRecoveryStatus === "syncing" || syncRecoveryStatus === "sync_failed") {
        const nextRequestId =
          uncertain && "requestId" in uncertain
            ? (uncertain.requestId ?? null)
            : state.lastUncertainRequestId;
        const nextSemesterId =
          uncertain && "semesterId" in uncertain
            ? (uncertain.semesterId ?? null)
            : (state.activeUncertainRequest?.semesterId ?? state.selectedSemesterId);
        const nextOfferingId =
          uncertain && "offeringId" in uncertain
            ? (uncertain.offeringId ?? null)
            : state.lastUncertainOfferingId;
        const nextActive: ActiveUncertainRequestState = {
          requestId: nextRequestId,
          semesterId: nextSemesterId,
          offeringId: nextOfferingId,
          phase: syncRecoveryStatus,
          outcomeConfirmed:
            uncertain?.outcomeConfirmed ??
            (state.activeUncertainRequest?.requestId === nextRequestId
              ? state.activeUncertainRequest.outcomeConfirmed
              : false),
          listsRefreshedAfterPoll:
            syncRecoveryStatus === "sync_failed"
              ? (uncertain?.listsRefreshedAfterPoll ?? false)
              : false,
          message,
        };
        return deriveRecoveryFields(nextActive, state.unresolvedRequests, "idle", null);
      }

      if (syncRecoveryStatus === "unresolved") {
        const reqId = uncertain && "requestId" in uncertain ? (uncertain.requestId ?? null) : null;
        const nextUnresolved = reqId
          ? appendUnresolvedRequest(state.unresolvedRequests, {
              requestId: reqId,
              semesterId: uncertain?.semesterId ?? state.selectedSemesterId,
              offeringId: uncertain?.offeringId ?? null,
            })
          : state.unresolvedRequests;
        return deriveRecoveryFields(state.activeUncertainRequest, nextUnresolved, "idle", message);
      }

      // idle / synced
      if (state.activeUncertainRequest) {
        return state;
      }
      return deriveRecoveryFields(
        null,
        state.unresolvedRequests,
        syncRecoveryStatus,
        message,
      );
    }),
  startActiveRecovery: ({ requestId, semesterId, offeringId }) =>
    set((state) => {
      const sameRequest =
        requestId !== null && state.activeUncertainRequest?.requestId === requestId;
      const nextActive: ActiveUncertainRequestState = {
        requestId,
        semesterId,
        offeringId,
        phase: "syncing",
        outcomeConfirmed: sameRequest ? state.activeUncertainRequest!.outcomeConfirmed : false,
        listsRefreshedAfterPoll: false,
        message: "network_uncertain",
      };
      return deriveRecoveryFields(nextActive, state.unresolvedRequests, "idle", null);
    }),
  markActiveOutcomeConfirmed: (requestId) =>
    set((state) => {
      const nextUnresolved = state.unresolvedRequests.map((entry) =>
        entry.requestId === requestId ? { ...entry, outcomeConfirmed: true } : entry,
      );
      if (state.activeUncertainRequest?.requestId !== requestId) {
        return deriveRecoveryFields(
          state.activeUncertainRequest,
          nextUnresolved,
          "idle",
          state.syncRecoveryMessage,
        );
      }
      const nextActive: ActiveUncertainRequestState = {
        ...state.activeUncertainRequest,
        outcomeConfirmed: true,
      };
      return deriveRecoveryFields(nextActive, nextUnresolved, "idle", null);
    }),
  finishActiveRecovery: ({ requestId, confirmed, listsRefreshed, errorMessage = null }) =>
    set((state) => {
      const active = state.activeUncertainRequest;
      // Ignore stale completion if a newer uncertain request now owns activeUncertainRequest.
      if (!active || active.requestId !== requestId) {
        if (confirmed && listsRefreshed && requestId) {
          const filtered = state.unresolvedRequests.filter((entry) => entry.requestId !== requestId);
          return deriveRecoveryFields(
            active,
            filtered,
            "idle",
            state.syncRecoveryMessage,
          );
        }
        return state;
      }

      const effectiveConfirmed = confirmed || active.outcomeConfirmed;
      if (effectiveConfirmed && listsRefreshed) {
        const filtered = requestId
          ? state.unresolvedRequests.filter((entry) => entry.requestId !== requestId)
          : state.unresolvedRequests;
        return deriveRecoveryFields(null, filtered, "synced", null);
      }

      const nextActive: ActiveUncertainRequestState = {
        ...active,
        phase: "sync_failed",
        outcomeConfirmed: effectiveConfirmed,
        listsRefreshedAfterPoll: listsRefreshed && !effectiveConfirmed,
        message: effectiveConfirmed
          ? (errorMessage ?? "refresh_failed")
          : (errorMessage ?? (listsRefreshed ? "request_not_recorded" : "network_uncertain")),
      };
      return deriveRecoveryFields(nextActive, state.unresolvedRequests, "idle", null);
    }),
  markUnresolvedOutcomeConfirmed: (requestId) =>
    set((state) => {
      const nextUnresolved = state.unresolvedRequests.map((entry) =>
        entry.requestId === requestId ? { ...entry, outcomeConfirmed: true } : entry,
      );
      return deriveRecoveryFields(
        state.activeUncertainRequest,
        nextUnresolved,
        "idle",
        state.syncRecoveryMessage,
      );
    }),
  finishUnresolvedCheck: ({ confirmedIds, listsRefreshed, errorMessage = null }) =>
    set((state) => {
      const confirmedSet = new Set(confirmedIds);
      const nextUnresolved = listsRefreshed
        ? state.unresolvedRequests.filter(
            (entry) => !entry.outcomeConfirmed && !confirmedSet.has(entry.requestId),
          )
        : state.unresolvedRequests.map((entry) =>
            confirmedSet.has(entry.requestId) ? { ...entry, outcomeConfirmed: true } : entry,
          );

      // NEVER modify or clear activeUncertainRequest from an unresolved-banner check!
      if (state.activeUncertainRequest) {
        return deriveRecoveryFields(
          state.activeUncertainRequest,
          nextUnresolved,
          "idle",
          state.syncRecoveryMessage,
        );
      }

      if (nextUnresolved.length > 0) {
        const msg =
          errorMessage ??
          (listsRefreshed ? "request_not_recorded" : "refresh_failed");
        return deriveRecoveryFields(null, nextUnresolved, "idle", msg);
      }

      return deriveRecoveryFields(null, [], "synced", null);
    }),
  stopWaitingForConfirmation: () =>
    set((state) => {
      const active = state.activeUncertainRequest;
      if (!active || !active.requestId || active.outcomeConfirmed) {
        return state;
      }
      const nextUnresolved = appendUnresolvedRequest(state.unresolvedRequests, {
        requestId: active.requestId,
        semesterId: active.semesterId,
        offeringId: active.offeringId,
        outcomeConfirmed: false,
      });
      return deriveRecoveryFields(null, nextUnresolved, "idle", null);
    }),
  markMutationSettled: () =>
    set((state) => {
      if (state.activeUncertainRequest) {
        return state;
      }
      if (state.unresolvedRequests.length > 0) {
        return deriveRecoveryFields(null, state.unresolvedRequests, "idle", null);
      }
      return deriveRecoveryFields(null, [], "idle", null);
    }),
  removeUnresolvedRequest: (requestId) =>
    set((state) => {
      const filtered = state.unresolvedRequests.filter((entry) => entry.requestId !== requestId);
      return deriveRecoveryFields(
        state.activeUncertainRequest,
        filtered,
        state.syncRecoveryStatus === "synced" ? "synced" : "idle",
        state.syncRecoveryMessage,
      );
    }),
  clearUnresolvedRequests: () =>
    set((state) => deriveRecoveryFields(state.activeUncertainRequest, [], "idle", null)),
  reset: () => set((state) => ({ sessionEpoch: state.sessionEpoch + 1, ...baseState })),
}));
