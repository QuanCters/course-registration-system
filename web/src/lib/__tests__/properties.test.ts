import * as fc from "fast-check";
import { describe, expect, it, vi } from "vitest";
import {
  buildClearSessionCookieHeader,
  buildSetSessionCookieHeader,
  isValidSessionToken,
  readSessionTokenFromCookieHeader,
} from "../auth/cookie";
import { verifyMutationCsrf } from "../auth/csrf";
import { resolveUpstreamTarget } from "../api/bff-allowlist";
import { handleLogin } from "../api/bff-proxy";
import { translateErrorCode } from "../i18n/translator";

const BASE64URL_CHAR = fc.constantFrom(
  ..."ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789-_".split(""),
);
const validTokenArb = fc
  .array(BASE64URL_CHAR, { minLength: 43, maxLength: 43 })
  .map((chars) => chars.join(""));

const originArb = fc
  .tuple(
    fc.constantFrom("http", "https"),
    fc.constantFrom("reg.example.edu", "portal.example.edu", "localhost", "127.0.0.1"),
    fc.option(fc.integer({ min: 3000, max: 9999 }), { nil: undefined }),
  )
  .map(([proto, host, port]) => (port ? `${proto}://${host}:${port}` : `${proto}://${host}`));

describe("Property tests: BFF security, allowlist, cookies, and i18n", () => {
  it("pins comma-separated APP_ORIGIN regardless of BFF_TRUST_PROXY and X-Forwarded-* headers", () => {
    fc.assert(
      fc.property(
        fc.array(originArb, { minLength: 1, maxLength: 3 }),
        originArb,
        originArb,
        fc.boolean(),
        fc.constantFrom("1", "0", ""),
        fc.constantFrom(undefined, "same-origin", "cross-site", "same-site"),
        (allowedList, reqOrigin, spoofedHostOrigin, trustProxy, csrfHeader, secFetchSite) => {
          const appOriginEnv = allowedList.join(" , ");
          const spoofHost = new URL(spoofedHostOrigin).host;
          const req = new Request("http://127.0.0.1:3000/api/v1/registrations", {
            method: "POST",
            headers: {
              Origin: reqOrigin,
              "X-Forwarded-Host": spoofHost,
              "X-Forwarded-Proto": "https",
              ...(csrfHeader ? { "X-CSRF-Protection": csrfHeader } : {}),
              ...(secFetchSite ? { "Sec-Fetch-Site": secFetchSite } : {}),
            },
          });

          const res = verifyMutationCsrf(req, {
            APP_ORIGIN: appOriginEnv,
            BFF_TRUST_PROXY: trustProxy ? "true" : "false",
          });

          const expectedOk =
            (!secFetchSite || secFetchSite === "same-origin") &&
            csrfHeader === "1" &&
            allowedList.includes(reqOrigin);

          expect(res.ok).toBe(expectedOk);
        },
      ),
      { numRuns: 150 },
    );
  });

  it("fails closed when APP_ORIGIN is explicitly malformed even if BFF_TRUST_PROXY=true", () => {
    fc.assert(
      fc.property(
        fc.constantFrom("javascript:alert(1)", "not-a-url", "ftp://example.com", "null"),
        originArb,
        (badAppOrigin, attackerOrigin) => {
          const host = new URL(attackerOrigin).host;
          const req = new Request("http://127.0.0.1:3000/api/v1/registrations", {
            method: "POST",
            headers: {
              Origin: attackerOrigin,
              "X-Forwarded-Host": host,
              "X-Forwarded-Proto": "https",
              "Sec-Fetch-Site": "same-origin",
              "X-CSRF-Protection": "1",
            },
          });
          expect(
            verifyMutationCsrf(req, {
              APP_ORIGIN: badAppOrigin,
              BFF_TRUST_PROXY: "true",
            }).ok,
          ).toBe(false);
        },
      ),
      { numRuns: 50 },
    );
  });

  it("enforces strict BFF allowlist, traversal rejection, positive IDs, and query filtering", () => {
    fc.assert(
      fc.property(
        fc.constantFrom("..", ".", "foo%2fbar", "a\\b", "admin", "registrar", "login", "health"),
        fc.constantFrom("GET", "POST", "PUT", "DELETE", "PATCH"),
        (badSeg, method) => {
          const res = resolveUpstreamTarget(method, [badSeg, "users"], new URLSearchParams("x=1"));
          expect(res.ok).toBe(false);
          if (!res.ok) {
            expect(res.status).toBe(404);
          }
        },
      ),
      { numRuns: 80 },
    );

    fc.assert(
      fc.property(
        fc.oneof(
          fc.integer({ min: -1000, max: 0 }).map(String),
          fc.constantFrom("01", "1.5", "abc", "9999999999999999999"),
        ),
        (badId) => {
          const r1 = resolveUpstreamTarget("GET", ["semesters", badId, "offerings"], new URLSearchParams());
          const r2 = resolveUpstreamTarget("GET", ["offerings", badId, "sections"], new URLSearchParams());
          expect(r1).toMatchObject({ ok: false, status: 400, code: "invalid_request" });
          expect(r2).toMatchObject({ ok: false, status: 400, code: "invalid_request" });
        },
      ),
      { numRuns: 80 },
    );

    fc.assert(
      fc.property(
        fc.integer({ min: 1, max: 999999 }),
        fc.string({ minLength: 1, maxLength: 12 }),
        fc.string({ minLength: 1, maxLength: 12 }),
        (id, queryVal, evilVal) => {
          const qs = new URLSearchParams({ q: queryVal, student_id: evilVal, role: "admin" });
          const res = resolveUpstreamTarget("GET", ["semesters", String(id), "offerings"], qs);
          expect(res.ok).toBe(true);
          if (res.ok) {
            expect(res.upstreamPath.startsWith(`/api/v1/semesters/${id}/offerings`)).toBe(true);
            expect(res.upstreamPath).not.toContain("student_id=");
            expect(res.upstreamPath).not.toContain("role=");
          }
        },
      ),
      { numRuns: 100 },
    );
  });

  it("never exposes access_token in login responses or sets Domain= in session cookies", async () => {
    await fc.assert(
      fc.asyncProperty(validTokenArb, fc.boolean(), async (token, secureFlag) => {
        const authCookieSecure = secureFlag ? "true" : "false";
        const env = {
          APP_ORIGIN: "http://127.0.0.1:3000",
          AUTH_COOKIE_SECURE: authCookieSecure,
          GO_API_BASE_URL: "http://go:8080",
        };
        const expires = "2026-12-20T00:00:00Z";
        const setHdr = buildSetSessionCookieHeader(token, expires, env);
        const clearHdr = buildClearSessionCookieHeader(env);
        expect(setHdr).not.toContain("Domain=");
        expect(clearHdr).not.toContain("Domain=");
        expect(setHdr).toContain("HttpOnly");
        expect(setHdr).toContain("SameSite=Lax");
        if (secureFlag) {
          expect(setHdr).toContain("__Host-session=");
          expect(setHdr).toContain("Secure");
        } else {
          expect(setHdr).toContain("cr_session=");
          expect(setHdr).not.toContain("Secure");
        }

        expect(readSessionTokenFromCookieHeader(setHdr.split(";")[0], env)).toBe(token);
        expect(isValidSessionToken(token)).toBe(true);
        expect(isValidSessionToken(token.slice(0, 42))).toBe(false);

        const fetchMock = vi.fn(async () =>
          new Response(JSON.stringify({ access_token: token, expires_at: expires }), { status: 200 }),
        );
        const req = new Request("http://127.0.0.1:3000/api/auth/login", {
          method: "POST",
          headers: {
            Origin: "http://127.0.0.1:3000",
            "X-CSRF-Protection": "1",
            "Content-Type": "application/json",
          },
          body: JSON.stringify({ username: "sv01", password: "Student@12345" }),
        });
        const res = await handleLogin(req, { fetchImpl: fetchMock, env });
        expect(res.status).toBe(200);
        const text = await res.text();
        expect(text).not.toContain(token);
      }),
      { numRuns: 30 },
    );
  });

  it("translates every P1xxx/transport code in vi/en and preserves unknown fallback", () => {
    const knownCodes = [
      ...Array.from({ length: 24 }, (_, idx) => `P${1001 + idx}`),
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
    ];

    fc.assert(
      fc.property(
        fc.constantFrom("vi" as const, "en" as const),
        fc.constantFrom(...knownCodes),
        fc.string({ minLength: 1, maxLength: 30 }),
        (locale, code, fallback) => {
          const translated = translateErrorCode(locale, code, fallback);
          expect(translated.length).toBeGreaterThan(0);
          expect(translated).not.toBe(fallback);
          expect(translateErrorCode(locale, `UNMAPPED_${code}`, fallback)).toBe(fallback);
        },
      ),
      { numRuns: 100 },
    );
  });
});
