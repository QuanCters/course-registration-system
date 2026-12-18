"use client";

import React from "react";
import {
  AlertDialog,
  AlertDialogAction,
  AlertDialogCancel,
  AlertDialogContent,
  AlertDialogTrigger,
} from "@/components/ui/alert-dialog";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { useTranslation } from "@/lib/i18n";
import type { SyncRecoveryStatus } from "@/stores/registration-ui-store";
import type { EnrollmentDetailItem, SemesterPeriod } from "@/types/api";

export function EnrollmentList({
  enrollments,
  creditLimit,
  activePeriod,
  isBusy,
  isLoading = false,
  error,
  onRetry,
  syncRecoveryStatus,
  onSelectOffering,
  onCancelEnrollment,
}: {
  enrollments: EnrollmentDetailItem[];
  creditLimit: number;
  activePeriod: SemesterPeriod | null;
  isBusy: boolean;
  isLoading?: boolean;
  error?: string | null;
  onRetry?: () => void;
  syncRecoveryStatus: SyncRecoveryStatus;
  onSelectOffering: (offeringId: number) => void;
  onCancelEnrollment: (enrollmentId: number) => void;
}): React.JSX.Element {
  const { t } = useTranslation();

  const totalCredits = enrollments
    .filter((item) => item.status === "active")
    .reduce((acc, item) => acc + item.credits, 0);

  const syncLocked = syncRecoveryStatus === "syncing" || syncRecoveryStatus === "sync_failed";
  const canCancelByPeriod = activePeriod ? activePeriod.can_cancel : false;
  const canSwitchByPeriod = activePeriod ? activePeriod.can_switch : false;

  return (
    <section className="rounded-xl border border-slate-200 bg-white p-4 shadow-xs">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <h2 className="text-base font-semibold text-slate-900">
          {t("registration.enrollments.heading")}
        </h2>
        <Badge tone="info">
          {t("registration.enrollments.totalCredits", {
            credits: totalCredits,
            limit: creditLimit,
          })}
        </Badge>
      </div>

      {error ? (
        <div role="alert" className="mt-4 rounded-lg border border-rose-200 bg-rose-50 p-3 text-sm text-rose-900">
          <p>{error}</p>
          {onRetry && (
            <Button size="sm" variant="secondary" className="mt-2" onClick={onRetry}>
              {t("common.actions.retry")}
            </Button>
          )}
        </div>
      ) : isLoading ? (
        <p className="py-6 text-center text-sm text-slate-500">{t("common.states.loading")}</p>
      ) : enrollments.length === 0 ? (
        <p className="py-6 text-center text-sm text-slate-500">
          {t("registration.enrollments.empty")}
        </p>
      ) : (
        <div className="mt-4 space-y-2.5">
          {enrollments.map((item) => {
            const isActive = item.status === "active";
            const statusKey =
              item.status === "active" || item.status === "cancelled" || item.status === "closed"
                ? item.status
                : "active";

            return (
              <div
                key={item.enrollment_id}
                className="flex flex-wrap items-center justify-between gap-3 rounded-lg border border-slate-200 p-3"
              >
                <div>
                  <div className="flex flex-wrap items-center gap-2">
                    <span className="font-mono text-sm font-semibold text-slate-900">
                      {item.course_code}
                    </span>
                    <span className="text-sm font-medium text-slate-800">{item.course_name}</span>
                    <Badge tone={item.status === "active" ? "success" : "neutral"}>
                      {t(`registration.enrollments.status.${statusKey}`)}
                    </Badge>
                  </div>
                  <p className="mt-1 text-xs text-slate-600">
                    {t("registration.sections.lectureCode", { code: item.section_code })}
                    {item.lab_code
                      ? ` · ${t("registration.sections.labCode", { code: item.lab_code })}`
                      : ""}
                    {` · ${t("registration.offerings.credits", { credits: item.credits })}`}
                  </p>
                </div>

                <div className="flex items-center gap-2">
                  <Button
                    size="sm"
                    variant="secondary"
                    disabled={!isActive || !canSwitchByPeriod || isBusy || syncLocked}
                    onClick={() => onSelectOffering(item.offering_id)}
                  >
                    {t("registration.enrollments.switchFromHere")}
                  </Button>

                  <AlertDialog>
                    <AlertDialogTrigger asChild>
                      <Button
                        size="sm"
                        variant="danger"
                        disabled={!isActive || !canCancelByPeriod || isBusy || syncLocked}
                      >
                        {t("registration.enrollments.cancelAction")}
                      </Button>
                    </AlertDialogTrigger>
                    <AlertDialogContent
                      title={t("registration.enrollments.cancelTitle")}
                      description={t("registration.enrollments.cancelDescription", {
                        courseCode: item.course_code,
                        courseName: item.course_name,
                        sectionCode: item.section_code,
                      })}
                    >
                      <AlertDialogCancel asChild>
                        <Button size="sm" variant="secondary">
                          {t("common.actions.cancel")}
                        </Button>
                      </AlertDialogCancel>
                      <AlertDialogAction asChild>
                        <Button
                          size="sm"
                          variant="danger"
                          onClick={() => onCancelEnrollment(item.enrollment_id)}
                        >
                          {t("common.actions.confirm")}
                        </Button>
                      </AlertDialogAction>
                    </AlertDialogContent>
                  </AlertDialog>
                </div>
              </div>
            );
          })}
        </div>
      )}
    </section>
  );
}
