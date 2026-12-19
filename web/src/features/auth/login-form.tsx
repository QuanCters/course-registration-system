"use client";

import React, { useState } from "react";
import { useRouter } from "next/navigation";
import { useQueryClient } from "@tanstack/react-query";
import { AppFooter } from "@/components/layout/app-footer";
import { AppHeader } from "@/components/layout/app-header";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { ApiClientError, useApiClient, type ApiClient } from "@/lib/api/client";
import { useTranslation } from "@/lib/i18n";
import { useRegistrationUIStore } from "@/stores/registration-ui-store";

export function LoginForm({ client: clientOverride }: { client?: ApiClient }): React.JSX.Element {
  const { t, translateError } = useTranslation();
  const client = useApiClient(clientOverride);
  const queryClient = useQueryClient();
  const router = useRouter();

  const [username, setUsername] = useState("");
  const [password, setPassword] = useState("");
  const [submitting, setSubmitting] = useState(false);
  const [errorMessage, setErrorMessage] = useState<string | null>(null);

  async function handleSubmit(e: React.FormEvent<HTMLFormElement>): Promise<void> {
    e.preventDefault();
    const trimmedUser = username.trim();
    if (!trimmedUser || !password) {
      setErrorMessage(t("auth.validationRequired"));
      return;
    }

    setSubmitting(true);
    setErrorMessage(null);
    try {
      await client.login({ username: trimmedUser, password });
      queryClient.clear();
      useRegistrationUIStore.getState().reset();
      router.replace("/registration");
      router.refresh();
    } catch (err) {
      if (err instanceof ApiClientError) {
        if (err.status === 429 && err.retryAfter !== undefined) {
          setErrorMessage(t("auth.rateLimitedWait", { seconds: err.retryAfter }));
        } else {
          setErrorMessage(translateError(err.code, err.detail));
        }
      } else {
        setErrorMessage(translateError("bad_gateway", "Login failed"));
      }
    } finally {
      setSubmitting(false);
    }
  }

  return (
    <div className="flex min-h-screen flex-col bg-[#f6f8fb] text-slate-900">
      <AppHeader client={clientOverride} />

      <main className="mx-auto flex w-full max-w-6xl flex-1 flex-col justify-center px-4 py-8 sm:px-6">
        <div className="grid gap-8 md:grid-cols-[1.35fr_1fr] md:items-center">
          <section className="rounded-xl border border-[#dbe6ff] bg-[#ecf2fb] p-6 shadow-xs sm:p-8">
            <div className="rounded-lg border border-[#e5e9f0] bg-white p-6">
              <h2 className="text-xl font-bold text-[#032b91]">{t("auth.title")}</h2>
              <p className="mt-1 text-sm text-slate-600">{t("auth.subtitle")}</p>

              <form onSubmit={handleSubmit} className="mt-6 space-y-4">
                <div>
                  <label htmlFor="username" className="mb-1.5 block text-sm font-semibold text-slate-700">
                    {t("auth.username")}
                  </label>
                  <Input
                    id="username"
                    name="username"
                    autoComplete="username"
                    placeholder={t("auth.usernamePlaceholder")}
                    value={username}
                    onChange={(e) => setUsername(e.target.value)}
                    disabled={submitting}
                  />
                </div>

                <div>
                  <label htmlFor="password" className="mb-1.5 block text-sm font-semibold text-slate-700">
                    {t("auth.password")}
                  </label>
                  <Input
                    id="password"
                    name="password"
                    type="password"
                    autoComplete="current-password"
                    placeholder={t("auth.passwordPlaceholder")}
                    value={password}
                    onChange={(e) => setPassword(e.target.value)}
                    disabled={submitting}
                  />
                </div>

                {errorMessage && (
                  <div
                    role="alert"
                    className="rounded-md border border-rose-200 bg-rose-50 px-3 py-2 text-sm text-rose-800"
                  >
                    {errorMessage}
                  </div>
                )}

                <Button type="submit" className="w-full" disabled={submitting}>
                  {submitting ? t("auth.submitting") : t("auth.submit")}
                </Button>
              </form>
            </div>
          </section>

          <aside className="space-y-3 rounded-xl border border-[#e5e9f0] bg-white p-6 shadow-xs">
            <h3 className="text-base font-bold text-[#032b91]">{t("auth.noticeTitle")}</h3>
            <p className="text-sm leading-relaxed text-slate-700">{t("auth.noticeParagraph1")}</p>
            <p className="text-sm leading-relaxed text-slate-700">{t("auth.noticeParagraph2")}</p>
            <p className="text-sm leading-relaxed text-slate-700">{t("auth.noticeParagraph3")}</p>
          </aside>
        </div>

        <p className="mt-6 text-xs text-slate-500">{t("auth.complianceNote")}</p>
      </main>

      <AppFooter />
    </div>
  );
}
