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
import { handleLogin, handleProxy } from "../api/bff-proxy";
import { parsePositiveTimeoutMs } from "../api/timeout";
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

  it("enforces strict UUID validation and GET-only method pinning on request status allowlist", () => {
    const hexChar = fc.constantFrom(..."0123456789abcdefABCDEF".split(""));
    const uuidArb = fc
      .tuple(
        fc.array(hexChar, { minLength: 8, maxLength: 8 }),
        fc.array(hexChar, { minLength: 4, maxLength: 4 }),
        fc.array(hexChar, { minLength: 4, maxLength: 4 }),
        fc.array(hexChar, { minLength: 4, maxLength: 4 }),
        fc.array(hexChar, { minLength: 12, maxLength: 12 }),
      )
      .map((parts) => parts.map((p) => p.join("")).join("-"));

    fc.assert(
      fc.property(
        uuidArb,
        fc.constantFrom("GET", "POST", "DELETE", "PUT"),
        fc.string({ minLength: 1, maxLength: 10 }),
        (uuid, method, extra) => {
          const qs = new URLSearchParams({ student_id: extra, foo: "bar" });
          const res = resolveUpstreamTarget(method, ["registrations", "requests", uuid], qs);
          if (method === "GET") {
            expect(res).toEqual({
              ok: true,
              upstreamPath: `/api/v1/registrations/requests/${uuid.toLowerCase()}`,
            });
          } else {
            expect(res).toMatchObject({ ok: false, status: 405, code: "method_not_allowed" });
          }
        },
      ),
      { numRuns: 100 },
    );

    fc.assert(
      fc.property(
        fc.constantFrom(
          "not-a-uuid",
          "12345678-1234-1234-1234-1234567890a",
          "12345678-1234-1234-1234-1234567890ab1",
          "1234567g-1234-1234-1234-1234567890ab",
        ),
        (badUuid) => {
          const res = resolveUpstreamTarget("GET", ["registrations", "requests", badUuid], new URLSearchParams());
          expect(res).toMatchObject({ ok: false, status: 400, code: "invalid_request" });
        },
      ),
      { numRuns: 40 },
    );
  });

  it("parses positive timeouts accurately and rejects non-positive/invalid inputs to fallback", () => {
    fc.assert(
      fc.property(
        fc.integer({ min: 1, max: 300_000 }),
        fc.integer({ min: 100, max: 60_000 }),
        fc.constantFrom("", "   ", "0", "-1", "-500", "NaN", "Infinity", "abc", undefined),
        (validMs, fallbackMs, invalidRaw) => {
          expect(parsePositiveTimeoutMs(`  ${validMs}.9  `, fallbackMs)).toBe(validMs);
          expect(parsePositiveTimeoutMs(invalidRaw, fallbackMs)).toBe(fallbackMs);
        },
      ),
      { numRuns: 120 },
    );
  });

  it("maps mid-body upstream.text() timeouts and stream drops in BFF handleProxy without unhandled throws", async () => {
    await fc.assert(
      fc.asyncProperty(
        validTokenArb,
        fc.constantFrom("TimeoutError", "AbortError", "StreamError"),
        fc.boolean(),
        async (token, failureMode, isPost) => {
          const env = {
            APP_ORIGIN: "http://127.0.0.1:3000",
            AUTH_COOKIE_SECURE: "false",
            GO_API_BASE_URL: "http://go:8080",
          };
          const fetchMock = vi.fn(async () => ({
            status: 200,
            headers: new Headers({ "content-type": "application/json" }),
            text: async () => {
              if (failureMode === "StreamError") {
                throw new TypeError("terminated mid-stream");
              }
              throw new DOMException("timed out", failureMode);
            },
          }) as unknown as Response);

          const cookieHeader = `cr_session=${token}`;
          const req = isPost
            ? new Request("http://127.0.0.1:3000/api/v1/registrations", {
                method: "POST",
                headers: {
                  Origin: "http://127.0.0.1:3000",
                  "X-CSRF-Protection": "1",
                  Cookie: cookieHeader,
                  "Content-Type": "application/json",
                },
                body: JSON.stringify({ section_id: 1 }),
              })
            : new Request("http://127.0.0.1:3000/api/v1/me", {
                method: "GET",
                headers: { Cookie: cookieHeader },
              });

          const path = isPost ? ["registrations"] : ["me"];
          const res = await handleProxy(req, path, { fetchImpl: fetchMock, env });
          const body = (await res.json()) as { code: string };
          if (failureMode === "StreamError") {
            expect(res.status).toBe(502);
            expect(body.code).toBe("bad_gateway");
          } else {
            expect(res.status).toBe(504);
            expect(body.code).toBe("gateway_timeout");
          }
        },
      ),
      { numRuns: 30 },
    );
  });
});
