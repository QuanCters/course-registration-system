"use client";

import React from "react";
import { ChevronDown } from "lucide-react";
import { Badge } from "@/components/ui/badge";
import { Select } from "@/components/ui/select";
import { useTranslation } from "@/lib/i18n";
import type { SemesterItem, SemesterPeriod } from "@/types/api";

function formatPeriodDateTime(raw: string, locale: string): string {
  const ts = Date.parse(raw);
  if (!Number.isFinite(ts)) {
    return raw;
  }
  return new Intl.DateTimeFormat(locale === "en" ? "en-GB" : "vi-VN", {
    day: "2-digit",
    month: "2-digit",
    year: "numeric",
    hour: "2-digit",
    minute: "2-digit",
  }).format(ts);
}

function getPeriodStatus(
  period: SemesterPeriod,
  activePeriodId: number | null,
  nowMs: number,
): "open" | "upcoming" | "closed" {
  if (activePeriodId !== null && period.period_id === activePeriodId) {
    return "open";
  }
  const opens = Date.parse(period.opens_at);
  const closes = Date.parse(period.closes_at);
  if (Number.isFinite(opens) && opens > nowMs) {
    return "upcoming";
  }
  if (Number.isFinite(opens) && Number.isFinite(closes) && opens <= nowMs && nowMs < closes) {
    return "open";
  }
  return "closed";
}

export function RegistrationPeriodCard({
  semesters,
  activeSemester,
  activePeriod,
  nowMs,
  onSelectSemester,
}: {
  semesters: SemesterItem[];
  activeSemester: SemesterItem | null;
  activePeriod: SemesterPeriod | null;
  nowMs?: number;
  onSelectSemester: (semesterId: number) => void;
}): React.JSX.Element {
  const { locale, t } = useTranslation();
  const periods = activeSemester?.periods ?? [];
  const effectiveNowMs = nowMs ?? Date.now();

  return (
    <section className="rounded-xl border border-[#e5e9f0] bg-white shadow-xs">
      <div className="flex flex-wrap items-center justify-between gap-4 px-4 py-3.5">
        <div className="flex flex-wrap items-center gap-3">
          <span className="text-sm font-semibold text-slate-700">
            {t("registration.semesterLabel")}:
          </span>
          {activeSemester && (
            <Select
              ariaLabel={t("registration.semesterLabel")}
              value={String(activeSemester.semester_id)}
              onValueChange={(next) => onSelectSemester(Number(next))}
              options={semesters.map((sem) => ({
                value: String(sem.semester_id),
                label: sem.code,
              }))}
            />
          )}
        </div>

        <div className="flex flex-wrap items-center gap-2">
          {activePeriod ? (
            <>
              <Badge tone="info">{t(`registration.periodPhase.${activePeriod.phase}`)}</Badge>
              <Badge tone={activePeriod.can_register ? "success" : "neutral"}>
                {t("registration.permissions.register")}:{" "}
                {activePeriod.can_register
                  ? t("registration.permissions.allowed")
                  : t("registration.permissions.blocked")}
              </Badge>
              <Badge tone={activePeriod.can_switch ? "success" : "neutral"}>
                {t("registration.permissions.switch")}:{" "}
                {activePeriod.can_switch
                  ? t("registration.permissions.allowed")
                  : t("registration.permissions.blocked")}
              </Badge>
              <Badge tone={activePeriod.can_cancel ? "success" : "neutral"}>
                {t("registration.permissions.cancel")}:{" "}
                {activePeriod.can_cancel
                  ? t("registration.permissions.allowed")
                  : t("registration.permissions.blocked")}
              </Badge>
            </>
          ) : (
            <Badge tone="warning">{t("registration.noActivePeriod")}</Badge>
          )}
        </div>
      </div>

      {periods.length > 0 && (
        <details className="group border-t border-[#e5e9f0]">
          <summary className="flex cursor-pointer list-none items-center justify-between px-4 py-2.5 text-xs font-semibold text-[#032b91] hover:bg-[#f6f8fb]">
            <span>{t("registration.periods.heading")}</span>
            <ChevronDown
              className="h-4 w-4 transition-transform group-open:rotate-180"
              aria-hidden="true"
            />
          </summary>
          <div className="overflow-x-auto border-t border-[#e5e9f0]">
            <table className="w-full text-left text-xs">
              <thead className="bg-[#f6f8fb] text-slate-600">
                <tr>
                  <th className="px-4 py-2 font-semibold">
                    {t("registration.periods.phaseColumn")}
                  </th>
                  <th className="px-4 py-2 font-semibold">
                    {t("registration.periods.opensColumn")}
                  </th>
                  <th className="px-4 py-2 font-semibold">
                    {t("registration.periods.closesColumn")}
                  </th>
                  <th className="px-4 py-2 font-semibold">
                    {t("registration.periods.statusColumn")}
                  </th>
                </tr>
              </thead>
              <tbody className="divide-y divide-[#e5e9f0]">
                {periods.map((period) => {
                  const status = getPeriodStatus(
                    period,
                    activePeriod?.period_id ?? null,
                    effectiveNowMs,
                  );
                  const tone =
                    status === "open"
                      ? "success"
                      : status === "upcoming"
                        ? "warning"
                        : "neutral";
                  const statusLabel =
                    status === "open"
                      ? t("registration.periods.statusOpen")
                      : status === "upcoming"
                        ? t("registration.periods.statusUpcoming")
                        : t("registration.periods.statusClosed");

                  return (
                    <tr
                      key={period.period_id}
                      className={status === "open" ? "bg-[#ecf2fb]/50" : "bg-white"}
                    >
                      <td className="px-4 py-2 font-semibold text-[#032b91]">
                        {t(`registration.periodPhase.${period.phase}`)}
                      </td>
                      <td className="px-4 py-2 text-slate-700">
                        {period.opens_at
                          ? formatPeriodDateTime(period.opens_at, locale)
                          : t("registration.periods.unscheduled")}
                      </td>
                      <td className="px-4 py-2 text-slate-700">
                        {period.closes_at
                          ? formatPeriodDateTime(period.closes_at, locale)
                          : t("registration.periods.unscheduled")}
                      </td>
                      <td className="px-4 py-2">
                        <Badge tone={tone}>{statusLabel}</Badge>
                      </td>
                    </tr>
                  );
                })}
              </tbody>
            </table>
          </div>
        </details>
      )}
    </section>
  );
}
