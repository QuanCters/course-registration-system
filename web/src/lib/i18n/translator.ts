import viAuth from "@/locales/vi/auth.json";
import viCommon from "@/locales/vi/common.json";
import viErrors from "@/locales/vi/errors.json";
import viRegistration from "@/locales/vi/registration.json";
import enAuth from "@/locales/en/auth.json";
import enCommon from "@/locales/en/common.json";
import enErrors from "@/locales/en/errors.json";
import enRegistration from "@/locales/en/registration.json";
import type { Locale, TranslationParams } from "./types";

type Dict = Record<string, unknown>;

const dictionaries: Record<Locale, Record<string, Dict>> = {
  vi: {
    common: viCommon,
    auth: viAuth,
    registration: viRegistration,
    errors: viErrors,
  },
  en: {
    common: enCommon,
    auth: enAuth,
    registration: enRegistration,
    errors: enErrors,
  },
};

function lookupNested(root: Dict, pathParts: string[]): string | undefined {
  let current: unknown = root;
  for (const part of pathParts) {
    if (current === null || typeof current !== "object" || Array.isArray(current)) {
      return undefined;
    }
    current = (current as Dict)[part];
  }
  return typeof current === "string" ? current : undefined;
}

export function createTranslator(locale: Locale): (key: string, params?: TranslationParams) => string {
  const dict = dictionaries[locale] ?? dictionaries.vi;
  return (key: string, params?: TranslationParams): string => {
    const parts = key.split(".");
    const template = lookupNested(dict, parts);
    if (template === undefined) {
      return key;
    }
    if (!params) {
      return template;
    }
    return template.replace(/\{([a-zA-Z0-9_]+)\}/g, (full, token: string) => {
      if (Object.prototype.hasOwnProperty.call(params, token)) {
        return String(params[token]);
      }
      return full;
    });
  };
}

export function translateErrorCode(
  locale: Locale,
  code: string | undefined,
  fallback: string,
): string {
  if (!code) {
    return fallback;
  }
  const errorMap = (dictionaries[locale] ?? dictionaries.vi).errors as Record<string, unknown>;
  const msg = errorMap[code];
  if (typeof msg === "string" && msg.length > 0) {
    return msg;
  }
  return fallback;
}
