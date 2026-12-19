"use client";

import React from "react";
import { AlertTriangle, CheckCircle2, RefreshCw } from "lucide-react";
import {
  AlertDialog,
  AlertDialogAction,
  AlertDialogCancel,
  AlertDialogContent,
  AlertDialogTrigger,
} from "@/components/ui/alert-dialog";
import { Button } from "@/components/ui/button";
import { useTranslation } from "@/lib/i18n";
import type { SyncRecoveryStatus } from "@/stores/registration-ui-store";

export function SyncRecoveryBanner({
  status,
  message,
  canStopWaiting = false,
  unresolvedCount = 0,
  onManualResync,
  onStopWaiting,
  onRecheckUnresolved,
}: {
  status: SyncRecoveryStatus;
  message?: string | null;
  canStopWaiting?: boolean;
  unresolvedCount?: number;
  onManualResync: () => void;
  onStopWaiting?: () => void;
  onRecheckUnresolved?: () => void;
}): React.JSX.Element | null {
  const { t } = useTranslation();

  if (status === "idle") {
    return null;
  }

  if (status === "syncing") {
    return (
      <div
        role="status"
        className="flex items-start gap-3 rounded-lg border border-amber-300 bg-amber-50 px-4 py-3 text-sm text-amber-950"
      >
        <RefreshCw className="mt-0.5 h-4 w-4 shrink-0 animate-spin text-amber-700" aria-hidden="true" />
        <div>
          <p className="font-semibold">{t("registration.recovery.syncingTitle")}</p>
          <p className="mt-0.5 text-xs text-amber-900">{t("registration.recovery.syncingBody")}</p>
        </div>
      </div>
    );
  }

  if (status === "synced") {
    return (
      <div
        role="status"
        className="flex items-start gap-3 rounded-lg border border-blue-200 bg-blue-50 px-4 py-3 text-sm text-blue-950"
      >
        <CheckCircle2 className="mt-0.5 h-4 w-4 shrink-0 text-blue-600" aria-hidden="true" />
        <div>
          <p className="font-semibold">{t("registration.recovery.syncedTitle")}</p>
          <p className="mt-0.5 text-xs text-blue-900">{t("registration.recovery.syncedBody")}</p>
        </div>
      </div>
    );
  }

  if (status === "unresolved") {
    return (
      <div
        role="status"
        className="flex flex-wrap items-center justify-between gap-3 rounded-lg border border-amber-300 bg-amber-50 px-4 py-3 text-sm text-amber-950"
      >
        <div className="flex items-start gap-3">
          <AlertTriangle className="mt-0.5 h-4 w-4 shrink-0 text-amber-700" aria-hidden="true" />
          <div>
            <p className="font-semibold">
              {unresolvedCount > 1
                ? t("registration.recovery.unresolvedMultipleTitle", { count: unresolvedCount })
                : t("registration.recovery.unresolvedTitle")}
            </p>
            <p className="mt-0.5 text-xs text-amber-900">{t("registration.recovery.unresolvedBody")}</p>
          </div>
        </div>
        {onRecheckUnresolved && (
          <Button size="sm" variant="secondary" onClick={onRecheckUnresolved}>
            <RefreshCw className="h-3.5 w-3.5" aria-hidden="true" />
            {t("registration.recovery.recheckAction")}
          </Button>
        )}
      </div>
    );
  }

  const isNotRecorded = message === "request_not_recorded";

  return (
    <div
      role="alert"
      className="flex flex-wrap items-center justify-between gap-3 rounded-lg border border-rose-300 bg-rose-50 px-4 py-3 text-sm text-rose-950"
    >
      <div className="flex items-start gap-3">
        <AlertTriangle className="mt-0.5 h-4 w-4 shrink-0 text-rose-600" aria-hidden="true" />
        <div>
          <p className="font-semibold">
            {isNotRecorded
              ? t("registration.recovery.failedNotRecordedTitle")
              : t("registration.recovery.failedTitle")}
          </p>
          <p className="mt-0.5 text-xs text-rose-900">
            {isNotRecorded
              ? t("registration.recovery.failedNotRecordedBody")
              : t("registration.recovery.failedBody")}
          </p>
        </div>
      </div>
      <div className="flex flex-wrap items-center gap-2">
        <Button size="sm" variant="secondary" onClick={onManualResync}>
          <RefreshCw className="h-3.5 w-3.5" aria-hidden="true" />
          {t("registration.recovery.recheckAction")}
        </Button>

        {canStopWaiting && onStopWaiting && (
          <AlertDialog>
            <AlertDialogTrigger asChild>
              <Button size="sm" variant="ghost">
                {t("registration.recovery.stopWaitingAction")}
              </Button>
            </AlertDialogTrigger>
            <AlertDialogContent
              title={t("registration.recovery.stopWaitingTitle")}
              description={t("registration.recovery.stopWaitingDescription")}
            >
              <AlertDialogCancel asChild>
                <Button size="sm" variant="secondary">
                  {t("common.actions.cancel")}
                </Button>
              </AlertDialogCancel>
              <AlertDialogAction asChild>
                <Button size="sm" variant="primary" onClick={onStopWaiting}>
                  {t("common.actions.confirm")}
                </Button>
              </AlertDialogAction>
            </AlertDialogContent>
          </AlertDialog>
        )}
      </div>
    </div>
  );
}
