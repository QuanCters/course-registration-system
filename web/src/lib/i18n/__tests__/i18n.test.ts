import { describe, expect, it } from "vitest";
import viCommon from "@/locales/vi/common.json";
import viAuth from "@/locales/vi/auth.json";
import viRegistration from "@/locales/vi/registration.json";
import viErrors from "@/locales/vi/errors.json";
import enCommon from "@/locales/en/common.json";
import enAuth from "@/locales/en/auth.json";
import enRegistration from "@/locales/en/registration.json";
import enErrors from "@/locales/en/errors.json";
import { createTranslator, translateErrorCode } from "../index";

function flattenKeys(obj: Record<string, unknown>, prefix = ""): string[] {
  const keys: string[] = [];
  for (const [k, v] of Object.entries(obj)) {
    const next = prefix ? `${prefix}.${k}` : k;
    if (v !== null && typeof v === "object" && !Array.isArray(v)) {
      keys.push(...flattenKeys(v as Record<string, unknown>, next));
    } else {
      keys.push(next);
    }
  }
  return keys.sort();
}

describe("i18n locales and translator", () => {
  it("keeps identical keys across vi and en for all namespaces", () => {
    expect(flattenKeys(viCommon)).toEqual(flattenKeys(enCommon));
    expect(flattenKeys(viAuth)).toEqual(flattenKeys(enAuth));
    expect(flattenKeys(viRegistration)).toEqual(flattenKeys(enRegistration));
    expect(flattenKeys(viErrors)).toEqual(flattenKeys(enErrors));
  });

  it("translates all P1001..P1023 and transport error codes", () => {
    for (let i = 1001; i <= 1023; i++) {
      const code = `P${i}`;
      expect(translateErrorCode("vi", code, "fallback")).not.toBe("fallback");
      expect(translateErrorCode("en", code, "fallback")).not.toBe("fallback");
    }
    for (const code of [
      "concurrency_conflict",
      "invalid_request",
      "unauthorized",
      "forbidden",
      "not_found",
      "rate_limited",
      "gateway_timeout",
      "bad_gateway",
      "csrf_forbidden",
      "network_uncertain",
    ]) {
      expect(translateErrorCode("vi", code, "fallback")).not.toBe("fallback");
      expect(translateErrorCode("en", code, "fallback")).not.toBe("fallback");
    }
    expect(translateErrorCode("vi", "UNKNOWN_CODE", "Chi tiết từ backend")).toBe("Chi tiết từ backend");
  });

  it("interpolates placeholders cleanly", () => {
    const tVi = createTranslator("vi");
    const tEn = createTranslator("en");
    expect(tVi("common.states.pageOf", { page: 2, totalPages: 5, total: 88 })).toBe("Trang 2 / 5 (88 mục)");
    expect(tEn("auth.rateLimitedWait", { seconds: 12 })).toBe("Too many login attempts. Please wait 12 seconds.");
  });
});
