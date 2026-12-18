"use client";

import React, { createContext, useCallback, useContext, useEffect, useMemo, useState } from "react";
import { createTranslator, translateErrorCode } from "./translator";
import type { Locale, TranslationContextValue, TranslationParams } from "./types";

export type { Locale, TranslationContextValue, TranslationParams } from "./types";
export { createTranslator, translateErrorCode } from "./translator";

const LOCALE_STORAGE_KEY = "cr_locale";

const TranslationContext = createContext<TranslationContextValue | null>(null);

function isSupportedLocale(value: string | null | undefined): value is Locale {
  return value === "vi" || value === "en";
}

export function LocaleProvider({
  children,
  initialLocale = "vi",
}: {
  children: React.ReactNode;
  initialLocale?: Locale;
}): React.JSX.Element {
  const [locale, setLocaleState] = useState<Locale>(initialLocale);

  useEffect(() => {
    try {
      const saved = window.localStorage.getItem(LOCALE_STORAGE_KEY);
      if (isSupportedLocale(saved) && saved !== locale) {
        setLocaleState(saved);
      }
    } catch {
      // Ignore storage access errors when running in restricted environments.
    }
    // Intentionally run once on mount to keep SSR hydration deterministic on "vi".
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);

  useEffect(() => {
    document.documentElement.lang = locale;
  }, [locale]);

  const setLocale = useCallback((next: Locale) => {
    setLocaleState(next);
    try {
      window.localStorage.setItem(LOCALE_STORAGE_KEY, next);
      document.cookie = `${LOCALE_STORAGE_KEY}=${next}; Path=/; SameSite=Lax; Max-Age=31536000`;
    } catch {
      // Ignore storage errors; in-memory locale remains updated.
    }
  }, []);

  const value = useMemo<TranslationContextValue>(() => {
    const t = createTranslator(locale);
    const translateError = (code: string | undefined, fallback: string) =>
      translateErrorCode(locale, code, fallback);
    return { locale, setLocale, t, translateError };
  }, [locale, setLocale]);

  return <TranslationContext.Provider value={value}>{children}</TranslationContext.Provider>;
}

export function useTranslation(): TranslationContextValue {
  const ctx = useContext(TranslationContext);
  if (!ctx) {
    throw new Error("useTranslation must be used within LocaleProvider");
  }
  return ctx;
}
