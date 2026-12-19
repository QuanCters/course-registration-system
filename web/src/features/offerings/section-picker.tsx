"use client";

import React from "react";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { useTranslation } from "@/lib/i18n";
import type { SyncRecoveryStatus } from "@/stores/registration-ui-store";
import type {
  EnrollmentDetailItem,
  SectionAvailabilityItem,
  SemesterPeriod,
} from "@/types/api";

export function SectionPicker({
  selectedOfferingId,
  selectedOffering,
  sections,
  activeEnrollment,
  activePeriod,
  hasStudentProfile,
  enrollmentsUnavailable = false,
  isLoading,
  error,
  onRetry,
  isSubmitting,
  syncRecoveryStatus,
  onSubmitOption,
}: {
  selectedOfferingId: number | null;
  selectedOffering?: { courseCode: string; courseName: string } | null;
  sections: SectionAvailabilityItem[];
  activeEnrollment: EnrollmentDetailItem | null;
  activePeriod: SemesterPeriod | null;
  hasStudentProfile: boolean;
  enrollmentsUnavailable?: boolean;
  isLoading: boolean;
  error?: string | null;
  onRetry?: () => void;
  isSubmitting: boolean;
  syncRecoveryStatus: SyncRecoveryStatus;
  onSubmitOption: (params: {
    sectionId: number;
    labId: number | null;
    existingId: number | null;
  }) => void;
}): React.JSX.Element {
  const { t } = useTranslation();

  const existingId = activeEnrollment ? activeEnrollment.enrollment_id : null;
  const isSwitch = existingId !== null;
  const syncLocked = syncRecoveryStatus === "syncing" || syncRecoveryStatus === "sync_failed";
  const periodAllowed = activePeriod
    ? isSwitch
      ? activePeriod.can_switch
      : activePeriod.can_register
    : false;

  return (
    <section className="rounded-xl border border-[#e5e9f0] bg-white p-4 shadow-xs">
      <div className="flex flex-wrap items-baseline justify-between gap-2 border-b border-[#e5e9f0] pb-3">
        <h2 className="text-base font-bold text-[#032b91]">
          {t("registration.sections.heading")}
        </h2>
        {selectedOfferingId && selectedOffering && (
          <p className="text-sm font-semibold text-slate-800" data-testid="selected-offering-heading">
            <span className="mr-1.5 inline-flex items-center rounded-md border border-[#8db5ef] bg-[#e7f0fb] px-2 py-0.5 font-mono text-xs font-bold text-[#032b91]">
              {selectedOffering.courseCode}
            </span>{" "}
            — {selectedOffering.courseName}
          </p>
        )}
      </div>

      {!selectedOfferingId ? (
        <p className="py-8 text-center text-sm text-slate-500">
          {t("registration.sections.selectPrompt")}
        </p>
      ) : error ? (
        <div role="alert" className="mt-4 rounded-lg border border-rose-200 bg-rose-50 p-3 text-sm text-rose-900">
          <p>{error}</p>
          {onRetry && (
            <Button size="sm" variant="secondary" className="mt-2" onClick={onRetry}>
              {t("common.actions.retry")}
            </Button>
          )}
        </div>
      ) : isLoading ? (
        <p className="py-8 text-center text-sm text-slate-500">{t("common.states.loading")}</p>
      ) : sections.length === 0 ? (
        <p className="py-8 text-center text-sm text-slate-500">{t("common.states.empty")}</p>
      ) : (
        <div className="mt-4 space-y-3">
          {sections.map((opt) => {
            const isCurrent =
              activeEnrollment !== null &&
              opt.section_id === activeEnrollment.section_id &&
              (opt.lab_id ?? null) === (activeEnrollment.lab_id ?? null);
            const disabled =
              isCurrent ||
              !hasStudentProfile ||
              enrollmentsUnavailable ||
              !periodAllowed ||
              isSubmitting ||
              syncLocked;

            return (
              <div
                key={`${opt.section_id}-${opt.lab_id ?? "none"}`}
                className={`rounded-lg border p-3.5 transition-colors ${
                  isCurrent
                    ? "border-emerald-300 bg-emerald-50/45"
                    : "border-[#e5e9f0] bg-white hover:border-[#8db5ef]"
                }`}
              >
                <div className="flex flex-wrap items-center justify-between gap-3">
                  <div>
                    <div className="flex flex-wrap items-center gap-2">
                      <span className="inline-flex items-center rounded-md border border-[#8db5ef] bg-[#e7f0fb] px-2 py-0.5 text-xs font-bold text-[#032b91]">
                        {t("registration.sections.lectureCode", { code: opt.section_code })}
                      </span>
                      <span className="rounded-md border border-[#e5e9f0] bg-[#f6f8fb] px-2 py-0.5 text-xs font-semibold text-slate-700">
                        {opt.lab_code
                          ? t("registration.sections.labCode", { code: opt.lab_code })
                          : t("registration.sections.noLab")}
                      </span>
                      {isCurrent && (
                        <Badge tone="success">{t("registration.sections.currentChoice")}</Badge>
                      )}
                    </div>
                    <div className="mt-2 flex flex-wrap items-center gap-2.5 text-xs text-slate-600">
                      <span>
                        {t("registration.sections.lectureSeats", {
                          remaining: opt.section_remaining,
                          capacity: opt.section_capacity,
                        })}
                      </span>
                      {opt.lab_capacity !== null && opt.lab_remaining !== null && (
                        <span>
                          {t("registration.sections.labSeats", {
                            remaining: opt.lab_remaining,
                            capacity: opt.lab_capacity,
                          })}
                        </span>
                      )}
                      <span
                        className={`inline-flex items-center rounded-full border border-[#e5e9f0] bg-slate-100 px-2 py-0.5 font-semibold ${
                          opt.available_seats > 0 ? "text-emerald-700" : "text-rose-700"
                        }`}
                      >
                        {t("registration.sections.availableSeats", { seats: opt.available_seats })}
                      </span>
                    </div>
                  </div>

                  <Button
                    size="sm"
                    variant={isSwitch ? "secondary" : "primary"}
                    data-testid={`submit-option-${opt.section_id}-${opt.lab_id ?? "none"}`}
                    disabled={disabled}
                    onClick={() =>
                      onSubmitOption({
                        sectionId: opt.section_id,
                        labId: opt.lab_id,
                        existingId,
                      })
                    }
                  >
                    {isSubmitting
                      ? t("registration.sections.submitting")
                      : isSwitch
                        ? t("registration.sections.switchAction")
                        : t("registration.sections.registerAction")}
                  </Button>
                </div>
              </div>
            );
          })}
        </div>
      )}
    </section>
  );
}
