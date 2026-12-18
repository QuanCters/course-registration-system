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
    <section className="rounded-xl border border-slate-200 bg-white p-4 shadow-xs">
      <div className="flex flex-col gap-3">
        <h2 className="text-base font-semibold text-slate-900">{t("registration.offerings.heading")}</h2>
        <Input
          type="search"
          value={searchQuery}
          onChange={(e) => onSearchChange(e.target.value)}
          placeholder={t("registration.offerings.searchPlaceholder")}
          aria-label={t("registration.offerings.searchPlaceholder")}
        />
      </div>

      <div className="mt-4 space-y-2">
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
                    ? "border-blue-600 bg-blue-50/70"
                    : "border-slate-200 bg-white hover:border-slate-300 hover:bg-slate-50"
                }`}
              >
                <div className="flex items-start justify-between gap-2">
                  <div>
                    <div className="flex items-center gap-2">
                      <span className="font-mono text-sm font-semibold text-slate-900">
                        {item.course_code}
                      </span>
                      {item.is_common && (
                        <Badge tone="info">{t("registration.offerings.commonCourse")}</Badge>
                      )}
                    </div>
                    <p className="mt-0.5 text-sm text-slate-700">{item.course_name}</p>
                  </div>
                  <Badge tone="neutral">
                    {t("registration.offerings.credits", { credits: item.credits })}
                  </Badge>
                </div>
                <p className="mt-2 text-xs text-slate-500">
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
        <div className="mt-4 flex items-center justify-between border-t border-slate-100 pt-3">
          <span className="text-xs text-slate-500">
            {t("common.states.pageOf", { page, totalPages, total })}
          </span>
          <div className="flex gap-2">
            <Button
              size="sm"
              variant="secondary"
              disabled={page <= 1}
              onClick={() => onPageChange(page - 1)}
            >
              {t("common.actions.previous")}
            </Button>
            <Button
              size="sm"
              variant="secondary"
              disabled={page >= totalPages}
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
