"use client";

import React, { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { usePathname, useRouter, useSearchParams } from "next/navigation";
import { useQueryClient } from "@tanstack/react-query";
import { AppFooter } from "@/components/layout/app-footer";
import { AppHeader } from "@/components/layout/app-header";
import { Button } from "@/components/ui/button";
import { EnrollmentList } from "@/features/enrollments/enrollment-list";
import { OfferingList } from "@/features/offerings/offering-list";
import { SectionPicker } from "@/features/offerings/section-picker";
import { ReceiptBanner } from "@/features/registration/receipt-banner";
import { RegistrationPeriodCard } from "@/features/registration/registration-period-card";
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
const SEARCH_DEBOUNCE_MS = 300;

export function RegistrationWorkspace({
  client: clientOverride,
  searchDebounceMs = SEARCH_DEBOUNCE_MS,
  recoveryPollDelaysMs,
}: {
  client?: ApiClient;
  searchDebounceMs?: number;
  recoveryPollDelaysMs?: number[];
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
  const [debouncedSearchQuery, setDebouncedSearchQuery] = useState(initialQuery);
  const [page, setPage] = useState(initialPage);
  const searchMountRef = useRef(true);

  const selectedSemesterId = useRegistrationUIStore((s) => s.selectedSemesterId);
  const selectedOfferingId = useRegistrationUIStore((s) => s.selectedOfferingId);
  const lastReceipt = useRegistrationUIStore((s) => s.lastReceipt);
  const lastError = useRegistrationUIStore((s) => s.lastError);
  const syncRecoveryStatus = useRegistrationUIStore((s) => s.syncRecoveryStatus);
  const syncRecoveryMessage = useRegistrationUIStore((s) => s.syncRecoveryMessage);
  const lastUncertainRequestId = useRegistrationUIStore((s) => s.lastUncertainRequestId);
  const lastUncertainOfferingId = useRegistrationUIStore((s) => s.lastUncertainOfferingId);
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
    debouncedSearchQuery,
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
    recoveryPollDelaysMs,
  );
  const cancelMutation = useCancelEnrollmentMutation(
    effectiveSemesterId,
    selectedOfferingId,
    clientOverride,
    recoveryPollDelaysMs,
  );

  const activePeriod = activeSemester?.active_period ?? null;
  const enrollments = useMemo(
    () => enrollmentsQuery.data?.items ?? [],
    [enrollmentsQuery.data],
  );
  const selectedOfferingMeta = useMemo(() => {
    if (selectedOfferingId === null) {
      return null;
    }
    const fromOfferings = (offeringsQuery.data?.items ?? []).find(
      (item) => item.offering_id === selectedOfferingId,
    );
    if (fromOfferings) {
      return {
        courseCode: fromOfferings.course_code,
        courseName: fromOfferings.course_name,
      };
    }
    const fromEnrollments = enrollments.find(
      (item) => item.offering_id === selectedOfferingId,
    );
    if (fromEnrollments) {
      return {
        courseCode: fromEnrollments.course_code,
        courseName: fromEnrollments.course_name,
      };
    }
    return null;
  }, [selectedOfferingId, offeringsQuery.data, enrollments]);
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

  const syncUrlParams = useCallback(
    (nextQ: string, nextPage: number): void => {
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
    },
    [pathname, router, searchParams],
  );

  useEffect(() => {
    if (searchMountRef.current) {
      searchMountRef.current = false;
      return undefined;
    }
    if (searchDebounceMs <= 0) {
      setDebouncedSearchQuery(searchQuery);
      syncUrlParams(searchQuery, 1);
      return undefined;
    }
    const timer = window.setTimeout(() => {
      setDebouncedSearchQuery(searchQuery);
      syncUrlParams(searchQuery, 1);
    }, searchDebounceMs);
    return () => window.clearTimeout(timer);
  }, [searchQuery, searchDebounceMs, syncUrlParams]);

  function handleSearchChange(nextQ: string): void {
    setSearchQuery(nextQ);
    setPage(1);
    setSelectedOfferingId(null);
  }

  function handlePageChange(nextPage: number): void {
    const clamped = Math.max(1, Math.min(totalPages, nextPage));
    setPage(clamped);
    setSelectedOfferingId(null);
    syncUrlParams(debouncedSearchQuery, clamped);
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
    <div className="flex min-h-screen flex-col bg-[#f6f8fb]">
      <AppHeader me={meQuery.data ?? null} client={clientOverride} />

      <main className="mx-auto w-full max-w-7xl flex-1 space-y-5 px-4 py-6 sm:px-6">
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

        <RegistrationPeriodCard
          semesters={semestersQuery.data?.items ?? []}
          activeSemester={activeSemester}
          activePeriod={activePeriod}
          onSelectSemester={(semesterId) => setSelectedSemesterId(semesterId)}
        />

        <SyncRecoveryBanner
          status={syncRecoveryStatus}
          message={syncRecoveryMessage}
          onManualResync={() => {
            void resyncRegistrationState(
              queryClient,
              effectiveSemesterId,
              lastUncertainOfferingId ?? selectedOfferingId,
              {
                client: clientOverride,
                requestId: lastUncertainRequestId,
                requireConfirmation: false,
              },
            );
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
              selectedOffering={selectedOfferingMeta}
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
              onCancelEnrollment={({ enrollmentId, offeringId }) => {
                cancelMutation.mutate({ enrollmentId, offeringId });
              }}
            />
          </div>
        </div>
      </main>
      <AppFooter />
    </div>
  );
}
