"use client";

import React from "react";
import { AlertTriangle, CheckCircle2, RefreshCw } from "lucide-react";
import { Button } from "@/components/ui/button";
import { useTranslation } from "@/lib/i18n";
import type { SyncRecoveryStatus } from "@/stores/registration-ui-store";

export function SyncRecoveryBanner({
  status,
  message,
  onManualResync,
}: {
  status: SyncRecoveryStatus;
  message?: string | null;
  onManualResync: () => void;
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
      <Button size="sm" variant="secondary" onClick={onManualResync}>
        <RefreshCw className="h-3.5 w-3.5" aria-hidden="true" />
        {t("common.actions.reloadState")}
      </Button>
    </div>
  );
}
