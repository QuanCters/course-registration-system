export type Locale = "vi" | "en";

export type TranslationParams = Record<string, string | number>;

export interface TranslationContextValue {
  locale: Locale;
  setLocale: (locale: Locale) => void;
  t: (key: string, params?: TranslationParams) => string;
  translateError: (code: string | undefined, fallback: string) => string;
}
