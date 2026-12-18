"use client";

import React, { useMemo, useState } from "react";
import { usePathname, useRouter, useSearchParams } from "next/navigation";
import { useQueryClient } from "@tanstack/react-query";
import { AppHeader } from "@/components/layout/app-header";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Select } from "@/components/ui/select";
import { EnrollmentList } from "@/features/enrollments/enrollment-list";
import { OfferingList } from "@/features/offerings/offering-list";
import { SectionPicker } from "@/features/offerings/section-picker";
import { ReceiptBanner } from "@/features/registration/receipt-banner";
import { SyncRecoveryBanner } from "@/features/registration/sync-recovery-banner";
import { ApiClientError, type ApiClient } from "@/lib/api/client";
import { useTranslation } from "@/lib/i18n";
import {
  resyncRegistrationState,
  useCancelEnrollmentMutation,
  useEnrollmentDetailsQuery,
  useMeQuery,
  useOfferingsQuery,
  useRequestSectionMutation,
  useSectionsQuery,
  useSemestersQuery,
} from "@/lib/query/options";
import { useRegistrationUIStore } from "@/stores/registration-ui-store";

const OFFERINGS_PAGE_SIZE = 20;

export function RegistrationWorkspace({
  client: clientOverride,
}: {
  client?: ApiClient;
}): React.JSX.Element {
  const { t, translateError } = useTranslation();
  const router = useRouter();
  const pathname = usePathname();
  const searchParams = useSearchParams();
  const queryClient = useQueryClient();

  const initialQuery = searchParams.get("q") ?? "";
  const rawPage = Number(searchParams.get("page") ?? "1");
  const initialPage = Number.isInteger(rawPage) && rawPage > 0 ? rawPage : 1;

  const [searchQuery, setSearchQuery] = useState(initialQuery);
  const [page, setPage] = useState(initialPage);

  const selectedSemesterId = useRegistrationUIStore((s) => s.selectedSemesterId);
  const selectedOfferingId = useRegistrationUIStore((s) => s.selectedOfferingId);
  const lastReceipt = useRegistrationUIStore((s) => s.lastReceipt);
  const lastError = useRegistrationUIStore((s) => s.lastError);
  const syncRecoveryStatus = useRegistrationUIStore((s) => s.syncRecoveryStatus);
  const setSelectedSemesterId = useRegistrationUIStore((s) => s.setSelectedSemesterId);
  const setSelectedOfferingId = useRegistrationUIStore((s) => s.setSelectedOfferingId);

  const meQuery = useMeQuery(clientOverride);
  const semestersQuery = useSemestersQuery(clientOverride);
  const hasStudentProfile = Boolean(meQuery.data?.student_id);

  const activeSemester = useMemo(() => {
    const items = semestersQuery.data?.items ?? [];
    if (items.length === 0) {
      return null;
    }
    return items.find((item) => item.semester_id === selectedSemesterId) ?? items[0];
  }, [semestersQuery.data, selectedSemesterId]);

  const effectiveSemesterId = activeSemester?.semester_id ?? null;

  const offeringsQuery = useOfferingsQuery(
    effectiveSemesterId,
    searchQuery,
    page,
    OFFERINGS_PAGE_SIZE,
    clientOverride,
  );
  const sectionsQuery = useSectionsQuery(selectedOfferingId, clientOverride);
  const enrollmentsQuery = useEnrollmentDetailsQuery(
    effectiveSemesterId,
    hasStudentProfile,
    clientOverride,
  );

  const requestMutation = useRequestSectionMutation(
    effectiveSemesterId,
    selectedOfferingId,
    clientOverride,
  );
  const cancelMutation = useCancelEnrollmentMutation(
    effectiveSemesterId,
    selectedOfferingId,
    clientOverride,
  );

  const activePeriod = activeSemester?.active_period ?? null;
  const enrollments = useMemo(
    () => enrollmentsQuery.data?.items ?? [],
    [enrollmentsQuery.data],
  );
  const activeEnrollmentForSelectedOffering = useMemo(() => {
    if (selectedOfferingId === null) {
      return null;
    }
    return (
      enrollments.find(
        (item) => item.offering_id === selectedOfferingId && item.status === "active",
      ) ?? null
    );
  }, [enrollments, selectedOfferingId]);

  const totalOfferings = offeringsQuery.data?.total ?? 0;
  const totalPages = totalOfferings > 0 ? Math.ceil(totalOfferings / OFFERINGS_PAGE_SIZE) : 1;

  function syncUrlParams(nextQ: string, nextPage: number): void {
    const params = new URLSearchParams(searchParams.toString());
    if (nextQ.trim()) {
      params.set("q", nextQ.trim());
    } else {
      params.delete("q");
    }
    if (nextPage > 1) {
      params.set("page", String(nextPage));
    } else {
      params.delete("page");
    }
    const qs = params.toString();
    router.replace(qs ? `${pathname}?${qs}` : pathname);
  }

  function handleSearchChange(nextQ: string): void {
    setSearchQuery(nextQ);
    setPage(1);
    syncUrlParams(nextQ, 1);
  }

  function handlePageChange(nextPage: number): void {
    const clamped = Math.max(1, Math.min(totalPages, nextPage));
    setPage(clamped);
    syncUrlParams(searchQuery, clamped);
  }

  const isBusy = requestMutation.isPending || cancelMutation.isPending;

  function formatQueryError(err: unknown): string | null {
    if (!err) return null;
    if (err instanceof ApiClientError) {
      return translateError(err.code, err.detail);
    }
    return translateError("bad_gateway", "Request failed");
  }

  const bootstrapError = meQuery.isError
    ? formatQueryError(meQuery.error)
    : semestersQuery.isError
      ? formatQueryError(semestersQuery.error)
      : null;

  return (
    <div className="min-h-screen bg-slate-50">
      <AppHeader me={meQuery.data ?? null} client={clientOverride} />

      <main className="mx-auto max-w-7xl space-y-5 px-4 py-6 sm:px-6">
        {bootstrapError && (
          <div
            role="alert"
            className="flex flex-wrap items-center justify-between gap-3 rounded-lg border border-rose-200 bg-rose-50 px-4 py-3 text-sm text-rose-900"
          >
            <span>{bootstrapError}</span>
            <Button
              size="sm"
              variant="secondary"
              onClick={() => {
                void meQuery.refetch();
                void semestersQuery.refetch();
              }}
            >
              {t("common.actions.retry")}
            </Button>
          </div>
        )}

        {meQuery.data && !meQuery.data.student_id && (
          <div
            role="alert"
            className="rounded-lg border border-amber-300 bg-amber-50 px-4 py-3 text-sm text-amber-950"
          >
            {t("registration.missingStudentProfile")}
          </div>
        )}

        <section className="flex flex-wrap items-center justify-between gap-4 rounded-xl border border-slate-200 bg-white p-4 shadow-xs">
          <div className="flex flex-wrap items-center gap-3">
            <span className="text-sm font-medium text-slate-700">
              {t("registration.semesterLabel")}:
            </span>
            {activeSemester && (
              <Select
                ariaLabel={t("registration.semesterLabel")}
                value={String(activeSemester.semester_id)}
                onValueChange={(next) => setSelectedSemesterId(Number(next))}
                options={(semestersQuery.data?.items ?? []).map((sem) => ({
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
        </section>

        <SyncRecoveryBanner
          status={syncRecoveryStatus}
          onManualResync={() => {
            void resyncRegistrationState(queryClient, effectiveSemesterId, selectedOfferingId);
          }}
        />

        <ReceiptBanner receipt={lastReceipt} error={lastError} />

        <div className="grid gap-5 lg:grid-cols-12">
          <div className="lg:col-span-5">
            <OfferingList
              offerings={offeringsQuery.data?.items ?? []}
              selectedOfferingId={selectedOfferingId}
              onSelectOffering={(id) => setSelectedOfferingId(id)}
              searchQuery={searchQuery}
              onSearchChange={handleSearchChange}
              page={page}
              totalPages={totalPages}
              total={totalOfferings}
              onPageChange={handlePageChange}
              isLoading={offeringsQuery.isLoading || semestersQuery.isLoading}
              error={offeringsQuery.isError ? formatQueryError(offeringsQuery.error) : null}
              onRetry={() => {
                void offeringsQuery.refetch();
              }}
            />
          </div>

          <div className="space-y-5 lg:col-span-7">
            <SectionPicker
              selectedOfferingId={selectedOfferingId}
              sections={sectionsQuery.data?.items ?? []}
              activeEnrollment={activeEnrollmentForSelectedOffering}
              activePeriod={activePeriod}
              hasStudentProfile={hasStudentProfile}
              enrollmentsUnavailable={enrollmentsQuery.isError}
              isLoading={sectionsQuery.isLoading}
              error={sectionsQuery.isError ? formatQueryError(sectionsQuery.error) : null}
              onRetry={() => {
                void sectionsQuery.refetch();
              }}
              isSubmitting={isBusy}
              syncRecoveryStatus={syncRecoveryStatus}
              onSubmitOption={({ sectionId, labId, existingId }) => {
                requestMutation.mutate({
                  section_id: sectionId,
                  lab_id: labId,
                  existing_id: existingId,
                });
              }}
            />

            <EnrollmentList
              enrollments={enrollments}
              creditLimit={activeSemester?.effective_credit_limit ?? 0}
              activePeriod={activePeriod}
              isBusy={isBusy}
              isLoading={enrollmentsQuery.isLoading}
              error={enrollmentsQuery.isError ? formatQueryError(enrollmentsQuery.error) : null}
              onRetry={() => {
                void enrollmentsQuery.refetch();
              }}
              syncRecoveryStatus={syncRecoveryStatus}
              onSelectOffering={(offeringId) => setSelectedOfferingId(offeringId)}
              onCancelEnrollment={(enrollmentId) => {
                cancelMutation.mutate({ enrollment_id: enrollmentId });
              }}
            />
          </div>
        </div>
      </main>
    </div>
  );
}
