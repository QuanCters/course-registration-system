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
    <header className="bg-[#032b91] text-white shadow-xs">
      <div className="mx-auto flex max-w-7xl flex-wrap items-center justify-between gap-4 px-4 py-2.5 sm:px-6">
        <div className="flex items-center gap-3">
          {/* eslint-disable-next-line @next/next/no-img-element */}
          <img
            src="/hcmut.png"
            alt={t("common.appTitle")}
            width={36}
            height={36}
            className="h-9 w-9 shrink-0 rounded-md object-contain drop-shadow-[0_0_2px_rgba(255,255,255,0.85)]"
          />
          <div>
            <h1 className="text-base font-bold uppercase tracking-wide text-white sm:text-lg">
              {t("common.appTitle")}
            </h1>
            {me && (
              <p className="text-xs text-blue-100">
                {me.student_code && me.full_name
                  ? t("registration.studentInfo", { name: me.full_name, code: me.student_code })
                  : me.username}
                {me.major_name ? ` · ${t("registration.majorInfo", { major: me.major_name })}` : ""}
              </p>
            )}
          </div>
        </div>

        <div className="flex items-center gap-2">
          <div className="inline-flex items-center gap-1 rounded-md border border-white/25 bg-white/10 p-0.5">
            <Globe className="ml-1.5 h-3.5 w-3.5 text-blue-100" aria-hidden="true" />
            <Button
              size="sm"
              variant={locale === "vi" ? "secondary" : "ghost"}
              className={
                locale === "vi"
                  ? "border-transparent bg-white text-[#032b91] hover:bg-blue-50"
                  : "text-white hover:bg-white/15"
              }
              onClick={() => setLocale("vi")}
              aria-pressed={locale === "vi"}
            >
              {t("common.languages.vi")}
            </Button>
            <Button
              size="sm"
              variant={locale === "en" ? "secondary" : "ghost"}
              className={
                locale === "en"
                  ? "border-transparent bg-white text-[#032b91] hover:bg-blue-50"
                  : "text-white hover:bg-white/15"
              }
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
              className="border-white/30 bg-white/10 text-white hover:bg-white/20"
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
