import { create } from "zustand";
import type { ReceiptResponse } from "@/types/api";

export type SyncRecoveryStatus = "idle" | "syncing" | "synced" | "sync_failed";

export interface UIErrorState {
  code: string;
  detail: string;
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
  setSelectedSemesterId: (semesterId: number | null) => void;
  setSelectedOfferingId: (offeringId: number | null) => void;
  setSelection: (sectionId: number | null, labId: number | null) => void;
  setLastReceipt: (receipt: ReceiptResponse | null) => void;
  setLastError: (error: UIErrorState | null) => void;
  setSyncRecovery: (
    status: SyncRecoveryStatus,
    message?: string | null,
    uncertain?: { requestId?: string | null; offeringId?: number | null },
  ) => void;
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
};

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
    set((state) => ({
      syncRecoveryStatus,
      syncRecoveryMessage: message,
      lastUncertainRequestId:
        syncRecoveryStatus === "idle" || syncRecoveryStatus === "synced"
          ? null
          : uncertain && "requestId" in uncertain
            ? (uncertain.requestId ?? null)
            : state.lastUncertainRequestId,
      lastUncertainOfferingId:
        syncRecoveryStatus === "idle" || syncRecoveryStatus === "synced"
          ? null
          : uncertain && "offeringId" in uncertain
            ? (uncertain.offeringId ?? null)
            : state.lastUncertainOfferingId,
    })),
  reset: () => set({ ...initialState }),
}));
