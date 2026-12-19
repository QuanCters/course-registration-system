import { describe, expect, it, vi } from "vitest";
import {
  buildClearSessionCookieHeader,
  buildSetSessionCookieHeader,
  isValidSessionToken,
  readSessionTokenFromCookieHeader,
  resolveCookieConfig,
} from "../auth/cookie";
import { verifyMutationCsrf } from "../auth/csrf";
import { resolveUpstreamTarget } from "../api/bff-allowlist";
import { handleLogin, handleLogout, handleProxy } from "../api/bff-proxy";

const VALID_TOKEN = "A".repeat(43);

describe("BFF cookie config & token validation", () => {
  it("uses __Host-session with Secure in production or by default", () => {
    const prodCfg = resolveCookieConfig({ NODE_ENV: "production" });
    expect(prodCfg).toEqual({
      name: "__Host-session",
      httpOnly: true,
      secure: true,
      sameSite: "lax",
      path: "/",
    });
    expect("domain" in prodCfg).toBe(false);

    const header = buildSetSessionCookieHeader(VALID_TOKEN, "2026-12-19T12:00:00Z", {
      NODE_ENV: "production",
    });
    expect(header).toContain(`__Host-session=${VALID_TOKEN}`);
    expect(header).toContain("HttpOnly");
    expect(header).toContain("Secure");
    expect(header).toContain("SameSite=Lax");
    expect(header).toContain("Path=/");
    expect(header).not.toContain("Domain=");
  });

  it("uses cr_session with secure=false when AUTH_COOKIE_SECURE=false", () => {
    const devCfg = resolveCookieConfig({ NODE_ENV: "development", AUTH_COOKIE_SECURE: "false" });
    expect(devCfg).toEqual({
      name: "cr_session",
      httpOnly: true,
      secure: false,
      sameSite: "lax",
      path: "/",
    });
    const header = buildSetSessionCookieHeader(VALID_TOKEN, "2026-12-19T12:00:00Z", {
      AUTH_COOKIE_SECURE: "false",
    });
    expect(header).toContain(`cr_session=${VALID_TOKEN}`);
    expect(header).not.toContain("Secure");
  });

  it("validates 43-char base64url raw session tokens and reads cookies", () => {
    expect(isValidSessionToken(VALID_TOKEN)).toBe(true);
    expect(isValidSessionToken("short")).toBe(false);
    expect(isValidSessionToken("A".repeat(42) + "=")).toBe(false);

    const token = readSessionTokenFromCookieHeader(
      `foo=bar; __Host-session=${VALID_TOKEN}; other=1`,
      { NODE_ENV: "production" },
    );
    expect(token).toBe(VALID_TOKEN);
  });
});

describe("BFF CSRF protection", () => {
  it("rejects cross-site Sec-Fetch-Site", () => {
    const req = new Request("https://reg.example.edu/api/v1/registrations", {
      method: "POST",
      headers: {
        Origin: "https://reg.example.edu",
        "Sec-Fetch-Site": "cross-site",
        "X-CSRF-Protection": "1",
      },
    });
    expect(verifyMutationCsrf(req, { APP_ORIGIN: "https://reg.example.edu" })).toEqual({
      ok: false,
      reason: "cross_site_fetch",
    });
  });

  it("rejects mismatched Origin and missing X-CSRF-Protection", () => {
    const badOriginReq = new Request("https://reg.example.edu/api/v1/registrations", {
      method: "POST",
      headers: {
        Origin: "https://evil.example.com",
        "X-CSRF-Protection": "1",
      },
    });
    expect(verifyMutationCsrf(badOriginReq, { APP_ORIGIN: "https://reg.example.edu" }).ok).toBe(false);

    const missingHeaderReq = new Request("https://reg.example.edu/api/v1/registrations", {
      method: "POST",
      headers: {
        Origin: "https://reg.example.edu",
      },
    });
    expect(verifyMutationCsrf(missingHeaderReq, { APP_ORIGIN: "https://reg.example.edu" }).ok).toBe(false);
  });

  it("accepts matching APP_ORIGIN or trusted forwarded host with X-CSRF-Protection", () => {
    const okReq = new Request("http://127.0.0.1:3000/api/v1/registrations", {
      method: "POST",
      headers: {
        Origin: "https://reg.example.edu",
        "Sec-Fetch-Site": "same-origin",
        "X-CSRF-Protection": "1",
      },
    });
    expect(verifyMutationCsrf(okReq, { APP_ORIGIN: "https://reg.example.edu" })).toEqual({ ok: true });

    const proxyReq = new Request("http://web:3000/api/v1/registrations", {
      method: "POST",
      headers: {
        Origin: "https://portal.example.edu",
        "X-Forwarded-Proto": "https",
        "X-Forwarded-Host": "portal.example.edu",
        "X-CSRF-Protection": "1",
      },
    });
    expect(verifyMutationCsrf(proxyReq, { BFF_TRUST_PROXY: "true" })).toEqual({ ok: true });
  });

  it("pins comma-separated APP_ORIGIN even when BFF_TRUST_PROXY=true and X-Forwarded-Host is spoofed", () => {
    const spoofedReq = new Request("http://web:3000/api/v1/registrations", {
      method: "POST",
      headers: {
        Origin: "https://evil.example.com",
        "X-Forwarded-Proto": "https",
        "X-Forwarded-Host": "evil.example.com",
        "X-CSRF-Protection": "1",
      },
    });
    expect(
      verifyMutationCsrf(spoofedReq, {
        APP_ORIGIN: "https://reg.example.edu, https://alt.example.edu",
        BFF_TRUST_PROXY: "true",
      }),
    ).toMatchObject({ ok: false });

    const allowedSecondReq = new Request("http://web:3000/api/v1/registrations", {
      method: "POST",
      headers: {
        Origin: "https://alt.example.edu",
        "X-Forwarded-Proto": "https",
        "X-Forwarded-Host": "evil.example.com",
        "X-CSRF-Protection": "1",
      },
    });
    expect(
      verifyMutationCsrf(allowedSecondReq, {
        APP_ORIGIN: "https://reg.example.edu, https://alt.example.edu",
        BFF_TRUST_PROXY: "true",
      }),
    ).toEqual({ ok: true });
  });
});

describe("BFF allowlist and traversal protection", () => {
  it("allows all 8 student endpoints with positive integer ids and allowlisted query params", () => {
    expect(resolveUpstreamTarget("GET", ["me"], new URLSearchParams("ignored=1"))).toEqual({
      ok: true,
      upstreamPath: "/api/v1/me",
    });
    expect(
      resolveUpstreamTarget("GET", ["semesters", "12", "offerings"], new URLSearchParams("q=CS&page=1&page_size=20&evil=1")),
    ).toEqual({
      ok: true,
      upstreamPath: "/api/v1/semesters/12/offerings?q=CS&page=1&page_size=20",
    });
    expect(resolveUpstreamTarget("GET", ["offerings", "9", "sections"], new URLSearchParams())).toEqual({
      ok: true,
      upstreamPath: "/api/v1/offerings/9/sections",
    });
    expect(
      resolveUpstreamTarget("GET", ["enrollments", "details"], new URLSearchParams("semester_id=3")),
    ).toEqual({
      ok: true,
      upstreamPath: "/api/v1/enrollments/details?semester_id=3",
    });
    expect(resolveUpstreamTarget("POST", ["registrations"], new URLSearchParams())).toEqual({
      ok: true,
      upstreamPath: "/api/v1/registrations",
    });
    expect(resolveUpstreamTarget("POST", ["registrations", "cancel"], new URLSearchParams())).toEqual({
      ok: true,
      upstreamPath: "/api/v1/registrations/cancel",
    });
    expect(
      resolveUpstreamTarget(
        "GET",
        ["registrations", "requests", "AAAAAAAA-BBBB-4CCC-8DDD-EEEEEEEEEEEE"],
        new URLSearchParams("ignored=1"),
      ),
    ).toEqual({
      ok: true,
      upstreamPath: "/api/v1/registrations/requests/aaaaaaaa-bbbb-4ccc-8ddd-eeeeeeeeeeee",
    });
  });

  it("rejects non-positive ids, disallowed routes, traversal, and wrong methods", () => {
    expect(
      resolveUpstreamTarget("GET", ["registrations", "requests", "not-a-uuid"], new URLSearchParams()),
    ).toMatchObject({
      ok: false,
      status: 400,
      code: "invalid_request",
    });
    expect(
      resolveUpstreamTarget(
        "POST",
        ["registrations", "requests", "aaaaaaaa-bbbb-4ccc-8ddd-eeeeeeeeeeee"],
        new URLSearchParams(),
      ),
    ).toMatchObject({
      ok: false,
      status: 405,
      code: "method_not_allowed",
    });
    expect(resolveUpstreamTarget("GET", ["semesters", "0", "offerings"], new URLSearchParams())).toMatchObject({
      ok: false,
      status: 400,
      code: "invalid_request",
    });
    expect(resolveUpstreamTarget("GET", ["admin", "users"], new URLSearchParams())).toMatchObject({
      ok: false,
      status: 404,
      code: "route_not_found",
    });
    expect(
      resolveUpstreamTarget("GET", ["registrar", "underfilled-sections"], new URLSearchParams()),
    ).toMatchObject({
      ok: false,
      status: 404,
      code: "route_not_found",
    });
    expect(resolveUpstreamTarget("POST", ["..", "login"], new URLSearchParams())).toMatchObject({
      ok: false,
      status: 404,
      code: "route_not_found",
    });
    expect(resolveUpstreamTarget("GET", ["registrations"], new URLSearchParams())).toMatchObject({
      ok: false,
      status: 405,
      code: "method_not_allowed",
    });
  });
});

describe("BFF login, logout, and proxy handlers", () => {
  it("handles login without leaking access_token and passes through 429 Retry-After", async () => {
    const fetchMock = vi.fn().mockResolvedValueOnce(
      new Response(JSON.stringify({ access_token: VALID_TOKEN, expires_at: "2026-12-19T00:00:00Z" }), {
        status: 200,
        headers: { "Content-Type": "application/json" },
      }),
    );

    const makeLoginReq = () =>
      new Request("http://127.0.0.1:3000/api/auth/login", {
        method: "POST",
        headers: {
          Origin: "http://127.0.0.1:3000",
          "X-CSRF-Protection": "1",
          "Content-Type": "application/json",
        },
        body: JSON.stringify({ username: "sv01", password: "Student@12345" }),
      });

    const res = await handleLogin(makeLoginReq(), {
      fetchImpl: fetchMock,
      env: { APP_ORIGIN: "http://127.0.0.1:3000", AUTH_COOKIE_SECURE: "false", GO_API_BASE_URL: "http://go:8080" },
    });

    expect(res.status).toBe(200);
    expect(res.headers.get("Cache-Control")).toBe("no-store");
    expect(res.headers.get("Set-Cookie")).toContain(`cr_session=${VALID_TOKEN}`);
    const bodyText = await res.text();
    expect(bodyText).not.toContain(VALID_TOKEN);
    expect(JSON.parse(bodyText)).toEqual({ authenticated: true, expires_at: "2026-12-19T00:00:00Z" });

    const rateLimitedMock = vi.fn().mockResolvedValueOnce(
      new Response(JSON.stringify({ code: "rate_limited", error: "too many requests" }), {
        status: 429,
        headers: { "Content-Type": "application/json", "Retry-After": "42" },
      }),
    );
    const res429 = await handleLogin(makeLoginReq(), {
      fetchImpl: rateLimitedMock,
      env: { APP_ORIGIN: "http://127.0.0.1:3000", AUTH_COOKIE_SECURE: "false", GO_API_BASE_URL: "http://go:8080" },
    });
    expect(res429.status).toBe(429);
    expect(res429.headers.get("Retry-After")).toBe("42");
  });

  it("handles logout by clearing cookie and returning 204 even if Go returns 401", async () => {
    const fetchMock = vi.fn().mockResolvedValueOnce(new Response(null, { status: 401 }));
    const req = new Request("http://127.0.0.1:3000/api/auth/logout", {
      method: "POST",
      headers: {
        Origin: "http://127.0.0.1:3000",
        "X-CSRF-Protection": "1",
        Cookie: `cr_session=${VALID_TOKEN}`,
      },
    });
    const res = await handleLogout(req, {
      fetchImpl: fetchMock,
      env: { APP_ORIGIN: "http://127.0.0.1:3000", AUTH_COOKIE_SECURE: "false", GO_API_BASE_URL: "http://go:8080" },
    });
    expect(res.status).toBe(204);
    expect(res.headers.get("Set-Cookie")).toBe(buildClearSessionCookieHeader({ AUTH_COOKIE_SECURE: "false" }));
  });

  it("proxies registration preserving 409 ReceiptResponse, clears cookie on 401, maps 504/502, and controls X-Forwarded-For", async () => {
    const receipt = {
      turn_no: 7,
      accepted: false,
      result_code: "P1005",
      detail: "section full",
      enrollment_id: null,
      policy_code: null,
    };
    const fetchMock = vi.fn(async (_url: RequestInfo | URL, init?: RequestInit) => {
      const headers = new Headers(init?.headers);
      expect(headers.get("Authorization")).toBe(`Bearer ${VALID_TOKEN}`);
      expect(headers.get("X-Forwarded-For")).toBe("203.0.113.9");
      return new Response(JSON.stringify(receipt), {
        status: 409,
        headers: { "Content-Type": "application/json" },
      });
    });

    const makeProxyReq = () =>
      new Request("http://127.0.0.1:3000/api/v1/registrations", {
        method: "POST",
        headers: {
          Origin: "http://127.0.0.1:3000",
          "X-CSRF-Protection": "1",
          "X-Forwarded-For": "203.0.113.9",
          Cookie: `cr_session=${VALID_TOKEN}`,
          "Content-Type": "application/json",
        },
        body: JSON.stringify({ section_id: 1 }),
      });

    const res409 = await handleProxy(makeProxyReq(), ["registrations"], {
      fetchImpl: fetchMock,
      env: {
        APP_ORIGIN: "http://127.0.0.1:3000",
        AUTH_COOKIE_SECURE: "false",
        BFF_TRUST_PROXY: "true",
        GO_API_BASE_URL: "http://go:8080",
      },
    });
    expect(res409.status).toBe(409);
    expect(await res409.json()).toEqual(receipt);

    // Without BFF_TRUST_PROXY=true, X-Forwarded-For must NOT be forwarded
    const untrustedFetch = vi.fn(async (_url: RequestInfo | URL, init?: RequestInit) => {
      const headers = new Headers(init?.headers);
      expect(headers.get("X-Forwarded-For")).toBeNull();
      return new Response(JSON.stringify({ code: "unauthorized", error: "expired" }), {
        status: 401,
        headers: { "Content-Type": "application/json" },
      });
    });
    const res401 = await handleProxy(makeProxyReq(), ["registrations"], {
      fetchImpl: untrustedFetch,
      env: {
        APP_ORIGIN: "http://127.0.0.1:3000",
        AUTH_COOKIE_SECURE: "false",
        BFF_TRUST_PROXY: "false",
        GO_API_BASE_URL: "http://go:8080",
      },
    });
    expect(res401.status).toBe(401);
    expect(res401.headers.get("Set-Cookie")).toContain("Max-Age=0");

    // AbortError -> 504 gateway_timeout
    const timeoutFetch = vi.fn().mockRejectedValueOnce(new DOMException("aborted", "TimeoutError"));
    const res504 = await handleProxy(makeProxyReq(), ["registrations"], {
      fetchImpl: timeoutFetch,
      env: { APP_ORIGIN: "http://127.0.0.1:3000", AUTH_COOKIE_SECURE: "false" },
    });
    expect(res504.status).toBe(504);
    expect(await res504.json()).toMatchObject({ code: "gateway_timeout" });

    // Network failure -> 502 bad_gateway
    const networkFetch = vi.fn().mockRejectedValueOnce(new TypeError("ECONNREFUSED"));
    const res502 = await handleProxy(makeProxyReq(), ["registrations"], {
      fetchImpl: networkFetch,
      env: { APP_ORIGIN: "http://127.0.0.1:3000", AUTH_COOKIE_SECURE: "false" },
    });
    expect(res502.status).toBe(502);
    expect(await res502.json()).toMatchObject({ code: "bad_gateway" });

    // Mid-body read AbortError/TimeoutError -> 504 gateway_timeout, stream drop -> 502 bad_gateway
    const midBodyTimeout = vi.fn().mockResolvedValueOnce({
      status: 200,
      headers: new Headers({ "Content-Type": "application/json" }),
      text: async () => {
        throw new DOMException("aborted", "TimeoutError");
      },
    } as unknown as Response);
    const resMidTimeout = await handleProxy(makeProxyReq(), ["registrations"], {
      fetchImpl: midBodyTimeout,
      env: { APP_ORIGIN: "http://127.0.0.1:3000", AUTH_COOKIE_SECURE: "false" },
    });
    expect(resMidTimeout.status).toBe(504);
    expect(await resMidTimeout.json()).toMatchObject({ code: "gateway_timeout" });

    const midBodyDrop = vi.fn().mockResolvedValueOnce({
      status: 200,
      headers: new Headers({ "Content-Type": "application/json" }),
      text: async () => {
        throw new TypeError("stream terminated");
      },
    } as unknown as Response);
    const resMidDrop = await handleProxy(makeProxyReq(), ["registrations"], {
      fetchImpl: midBodyDrop,
      env: { APP_ORIGIN: "http://127.0.0.1:3000", AUTH_COOKIE_SECURE: "false" },
    });
    expect(resMidDrop.status).toBe(502);
    expect(await resMidDrop.json()).toMatchObject({ code: "bad_gateway" });
  });
});
