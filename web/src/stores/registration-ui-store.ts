import { create } from "zustand";
import type { ReceiptResponse } from "@/types/api";

export type SyncRecoveryStatus = "idle" | "syncing" | "synced" | "sync_failed" | "unresolved";

export interface UIErrorState {
  code: string;
  detail: string;
}

export interface UnresolvedRequestState {
  requestId: string;
  offeringId: number | null;
}

export interface RegistrationUIState {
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
      offeringId?: number | null;
      listsRefreshedAfterPoll?: boolean;
    },
  ) => void;
  stopWaitingForConfirmation: () => void;
  markMutationSettled: () => void;
  removeUnresolvedRequest: (requestId: string) => void;
  clearUnresolvedRequests: () => void;
  reset: () => void;
}

const initialState = {
  selectedSemesterId: null,
  selectedOfferingId: null,
  selectedSectionId: null,
  selectedLabId: null,
  lastReceipt: null,
  lastError: null,
  syncRecoveryStatus: "idle" as SyncRecoveryStatus,
  syncRecoveryMessage: null,
  lastUncertainRequestId: null,
  lastUncertainOfferingId: null,
  listsRefreshedAfterPoll: false,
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
  if (existing.offeringId === item.offeringId || item.offeringId === null) {
    return current;
  }
  return current.map((entry, idx) =>
    idx === existingIdx ? { ...entry, offeringId: item.offeringId } : entry,
  );
}

export const useRegistrationUIStore = create<RegistrationUIState>((set) => ({
  ...initialState,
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
      const nextRequestId =
        uncertain && "requestId" in uncertain
          ? (uncertain.requestId ?? null)
          : state.lastUncertainRequestId;
      const nextOfferingId =
        uncertain && "offeringId" in uncertain
          ? (uncertain.offeringId ?? null)
          : state.lastUncertainOfferingId;
      const isTerminalSynced =
        syncRecoveryStatus === "idle" ||
        syncRecoveryStatus === "synced" ||
        syncRecoveryStatus === "unresolved";
      const nextUnresolvedRequests =
        syncRecoveryStatus === "unresolved" && nextRequestId
          ? appendUnresolvedRequest(state.unresolvedRequests, {
              requestId: nextRequestId,
              offeringId: nextOfferingId,
            })
          : state.unresolvedRequests;

      return {
        syncRecoveryStatus,
        syncRecoveryMessage: message,
        lastUncertainRequestId: isTerminalSynced ? null : nextRequestId,
        lastUncertainOfferingId: isTerminalSynced ? null : nextOfferingId,
        listsRefreshedAfterPoll:
          syncRecoveryStatus === "sync_failed"
            ? (uncertain?.listsRefreshedAfterPoll ?? false)
            : false,
        unresolvedRequests: nextUnresolvedRequests,
      };
    }),
  stopWaitingForConfirmation: () =>
    set((state) => {
      const reqId = state.lastUncertainRequestId;
      const offId = state.lastUncertainOfferingId;
      if (!reqId && state.unresolvedRequests.length === 0) {
        return state;
      }
      const nextUnresolvedRequests = reqId
        ? appendUnresolvedRequest(state.unresolvedRequests, {
            requestId: reqId,
            offeringId: offId,
          })
        : state.unresolvedRequests;
      return {
        syncRecoveryStatus: "unresolved",
        syncRecoveryMessage: null,
        lastUncertainRequestId: null,
        lastUncertainOfferingId: null,
        listsRefreshedAfterPoll: false,
        unresolvedRequests: nextUnresolvedRequests,
      };
    }),
  markMutationSettled: () =>
    set((state) => {
      if (state.unresolvedRequests.length > 0) {
        return {
          syncRecoveryStatus: "unresolved",
          syncRecoveryMessage: null,
          lastUncertainRequestId: null,
          lastUncertainOfferingId: null,
          listsRefreshedAfterPoll: false,
        };
      }
      return {
        syncRecoveryStatus: "idle",
        syncRecoveryMessage: null,
        lastUncertainRequestId: null,
        lastUncertainOfferingId: null,
        listsRefreshedAfterPoll: false,
      };
    }),
  removeUnresolvedRequest: (requestId) =>
    set((state) => ({
      unresolvedRequests: state.unresolvedRequests.filter((entry) => entry.requestId !== requestId),
    })),
  clearUnresolvedRequests: () =>
    set({
      unresolvedRequests: [],
      lastUncertainRequestId: null,
      lastUncertainOfferingId: null,
      listsRefreshedAfterPoll: false,
    }),
  reset: () => set({ ...initialState }),
}));
