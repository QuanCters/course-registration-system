"use client";

import React, { useState } from "react";
import { useRouter } from "next/navigation";
import { useQueryClient } from "@tanstack/react-query";
import { LogOut, Globe } from "lucide-react";
import { Button } from "@/components/ui/button";
import { useApiClient, type ApiClient } from "@/lib/api/client";
import { useTranslation } from "@/lib/i18n";
import { useRegistrationUIStore } from "@/stores/registration-ui-store";
import type { MeResponse } from "@/types/api";

export function AppHeader({
  me,
  client: clientOverride,
}: {
  me?: MeResponse | null;
  client?: ApiClient;
}): React.JSX.Element {
  const { locale, setLocale, t } = useTranslation();
  const client = useApiClient(clientOverride);
  const queryClient = useQueryClient();
  const router = useRouter();
  const [loggingOut, setLoggingOut] = useState(false);

  async function handleLogout(): Promise<void> {
    setLoggingOut(true);
    try {
      await client.logout();
    } catch {
      // Logout clears server cookie best-effort; clear client state either way.
    } finally {
      queryClient.clear();
      useRegistrationUIStore.getState().reset();
      setLoggingOut(false);
      router.replace("/login");
      router.refresh();
    }
  }

  return (
    <header className="border-b border-slate-200 bg-white">
      <div className="mx-auto flex max-w-7xl flex-wrap items-center justify-between gap-4 px-4 py-3 sm:px-6">
        <div>
          <h1 className="text-lg font-semibold text-slate-900">{t("common.appTitle")}</h1>
          {me && (
            <p className="text-xs text-slate-600">
              {me.student_code && me.full_name
                ? t("registration.studentInfo", { name: me.full_name, code: me.student_code })
                : me.username}
              {me.major_name ? ` · ${t("registration.majorInfo", { major: me.major_name })}` : ""}
            </p>
          )}
        </div>

        <div className="flex items-center gap-2">
          <div className="inline-flex items-center gap-1 rounded-md border border-slate-200 bg-slate-50 p-0.5">
            <Globe className="ml-1.5 h-3.5 w-3.5 text-slate-500" aria-hidden="true" />
            <Button
              size="sm"
              variant={locale === "vi" ? "primary" : "ghost"}
              onClick={() => setLocale("vi")}
              aria-pressed={locale === "vi"}
            >
              {t("common.languages.vi")}
            </Button>
            <Button
              size="sm"
              variant={locale === "en" ? "primary" : "ghost"}
              onClick={() => setLocale("en")}
              aria-pressed={locale === "en"}
            >
              {t("common.languages.en")}
            </Button>
          </div>

          {me && (
            <Button
              size="sm"
              variant="secondary"
              onClick={handleLogout}
              disabled={loggingOut}
            >
              <LogOut className="h-3.5 w-3.5" aria-hidden="true" />
              {loggingOut ? t("auth.loggingOut") : t("auth.logout")}
            </Button>
          )}
        </div>
      </div>
    </header>
  );
}
