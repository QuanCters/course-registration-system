"use client";

import React from "react";
import { CheckCircle2, XCircle } from "lucide-react";
import { useTranslation } from "@/lib/i18n";
import type { UIErrorState } from "@/stores/registration-ui-store";
import type { ReceiptResponse } from "@/types/api";

export function ReceiptBanner({
  receipt,
  error,
}: {
  receipt: ReceiptResponse | null;
  error: UIErrorState | null;
}): React.JSX.Element | null {
  const { t, translateError } = useTranslation();

  if (error) {
    return (
      <div
        role="alert"
        className="rounded-lg border border-rose-200 bg-rose-50 px-4 py-3 text-sm text-rose-900"
      >
        <div className="flex items-start gap-2">
          <XCircle className="mt-0.5 h-4 w-4 shrink-0 text-rose-600" aria-hidden="true" />
          <div>
            <p className="font-medium">{translateError(error.code, error.detail)}</p>
            <p className="mt-0.5 text-xs text-rose-700">{error.code}</p>
          </div>
        </div>
      </div>
    );
  }

  if (!receipt) {
    return null;
  }

  if (receipt.accepted) {
    return (
      <div
        role="status"
        className="rounded-lg border border-emerald-200 bg-emerald-50 px-4 py-3 text-sm text-emerald-900"
      >
        <div className="flex items-start gap-2">
          <CheckCircle2 className="mt-0.5 h-4 w-4 shrink-0 text-emerald-600" aria-hidden="true" />
          <div>
            <p className="font-semibold">
              {t("registration.receipt.acceptedTitle", { turnNo: receipt.turn_no })}
            </p>
            {receipt.enrollment_id !== null && (
              <p className="mt-0.5 text-xs text-emerald-800">
                {t("registration.receipt.enrollmentId", { id: receipt.enrollment_id })}
              </p>
            )}
          </div>
        </div>
      </div>
    );
  }

  return (
    <div
      role="alert"
      className="rounded-lg border border-rose-200 bg-rose-50 px-4 py-3 text-sm text-rose-900"
    >
      <div className="flex items-start gap-2">
        <XCircle className="mt-0.5 h-4 w-4 shrink-0 text-rose-600" aria-hidden="true" />
        <div>
          <p className="font-semibold">
            {t("registration.receipt.rejectedTitle", { turnNo: receipt.turn_no })}
          </p>
          <p className="mt-0.5">{translateError(receipt.result_code, receipt.detail)}</p>
          <p className="mt-1 text-xs text-rose-700">
            {receipt.result_code}
            {receipt.policy_code
              ? ` · ${t("registration.receipt.policyCode", { code: receipt.policy_code })}`
              : ""}
          </p>
        </div>
      </div>
    </div>
  );
}
