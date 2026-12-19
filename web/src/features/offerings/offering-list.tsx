"use client";

import React from "react";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { useTranslation } from "@/lib/i18n";
import type { OfferingItem } from "@/types/api";

export function OfferingList({
  offerings,
  selectedOfferingId,
  onSelectOffering,
  searchQuery,
  onSearchChange,
  page,
  totalPages,
  total,
  onPageChange,
  isLoading,
  error,
  onRetry,
}: {
  offerings: OfferingItem[];
  selectedOfferingId: number | null;
  onSelectOffering: (offeringId: number) => void;
  searchQuery: string;
  onSearchChange: (q: string) => void;
  page: number;
  totalPages: number;
  total: number;
  onPageChange: (nextPage: number) => void;
  isLoading: boolean;
  error?: string | null;
  onRetry?: () => void;
}): React.JSX.Element {
  const { t } = useTranslation();

  return (
    <section className="rounded-xl border border-[#e5e9f0] bg-white p-4 shadow-xs">
      <div className="flex flex-col gap-3 border-b border-[#e5e9f0] pb-3">
        <h2 className="text-base font-bold text-[#032b91]">
          {t("registration.offerings.heading")}
        </h2>
        <Input
          type="search"
          value={searchQuery}
          onChange={(e) => onSearchChange(e.target.value)}
          placeholder={t("registration.offerings.searchPlaceholder")}
          aria-label={t("registration.offerings.searchPlaceholder")}
        />
      </div>

      <div className="mt-4 space-y-2.5">
        {error ? (
          <div role="alert" className="rounded-lg border border-rose-200 bg-rose-50 p-3 text-sm text-rose-900">
            <p>{error}</p>
            {onRetry && (
              <Button size="sm" variant="secondary" className="mt-2" onClick={onRetry}>
                {t("common.actions.retry")}
              </Button>
            )}
          </div>
        ) : isLoading ? (
          <p className="py-6 text-center text-sm text-slate-500">{t("common.states.loading")}</p>
        ) : offerings.length === 0 ? (
          <p className="py-6 text-center text-sm text-slate-500">{t("registration.offerings.empty")}</p>
        ) : (
          offerings.map((item) => {
            const isSelected = item.offering_id === selectedOfferingId;
            return (
              <button
                key={item.offering_id}
                type="button"
                onClick={() => onSelectOffering(item.offering_id)}
                className={`w-full rounded-lg border p-3 text-left transition-colors ${
                  isSelected
                    ? "border-[#032b91] bg-[#ecf2fb]"
                    : "border-[#e5e9f0] bg-white hover:border-[#8db5ef] hover:bg-[#f6f8fb]"
                }`}
              >
                <div className="flex items-start justify-between gap-2">
                  <div>
                    <div className="flex flex-wrap items-center gap-2">
                      <span className="inline-flex items-center rounded-md border border-[#8db5ef] bg-[#e7f0fb] px-2 py-0.5 font-mono text-xs font-bold text-[#032b91]">
                        {item.course_code}
                      </span>
                      {item.is_common && (
                        <Badge tone="info">{t("registration.offerings.commonCourse")}</Badge>
                      )}
                    </div>
                    <p className="mt-1 text-sm font-semibold text-slate-900">{item.course_name}</p>
                  </div>
                  <span className="inline-flex shrink-0 items-center rounded-full bg-[#032b91] px-2.5 py-0.5 text-xs font-bold text-white">
                    {t("registration.offerings.credits", { credits: item.credits })}
                  </span>
                </div>
                <p
                  className={`mt-2 text-xs font-medium ${
                    item.available_seats > 0 ? "text-emerald-700" : "text-rose-700"
                  }`}
                >
                  {t("registration.offerings.sectionsSummary", {
                    sections: item.section_count,
                    seats: item.available_seats,
                  })}
                </p>
              </button>
            );
          })
        )}
      </div>

      {totalPages > 0 && (
        <div className="mt-4 flex items-center justify-between border-t border-[#e5e9f0] pt-3">
          <span className="text-xs text-slate-500">
            {t("common.states.pageOf", { page, totalPages, total })}
          </span>
          <div className="flex gap-2">
            <Button
              size="sm"
              variant="secondary"
              disabled={page <= 1 || isLoading}
              onClick={() => onPageChange(page - 1)}
            >
              {t("common.actions.previous")}
            </Button>
            <Button
              size="sm"
              variant="secondary"
              disabled={page >= totalPages || isLoading}
              onClick={() => onPageChange(page + 1)}
            >
              {t("common.actions.next")}
            </Button>
          </div>
        </div>
      )}
    </section>
  );
}
