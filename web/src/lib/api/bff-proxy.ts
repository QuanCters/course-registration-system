import {
  buildClearSessionCookieHeader,
  buildSetSessionCookieHeader,
  isValidSessionToken,
  readSessionTokenFromCookieHeader,
} from "../auth/cookie";
import { verifyMutationCsrf } from "../auth/csrf";
import { resolveUpstreamTarget } from "./bff-allowlist";
import { parsePositiveTimeoutMs } from "./timeout";

export interface BffDeps {
  fetchImpl?: typeof fetch;
  env?: Record<string, string | undefined>;
}

const LOGIN_TIMEOUT_MS = 10_000;
const READ_TIMEOUT_MS = 10_000;
const DEFAULT_MUTATION_TIMEOUT_MS = 28_000;
const MAX_JSON_BODY_BYTES = 8192;

function resolveMutationTimeoutMs(env: Record<string, string | undefined>): number {
  return parsePositiveTimeoutMs(env.BFF_MUTATION_TIMEOUT_MS, DEFAULT_MUTATION_TIMEOUT_MS);
}

function jsonResponse(
  status: number,
  payload: unknown,
  extraHeaders?: Record<string, string>,
): Response {
  const headers = new Headers({
    "Content-Type": "application/json",
    "Cache-Control": "no-store",
  });
  if (extraHeaders) {
    for (const [k, v] of Object.entries(extraHeaders)) {
      headers.set(k, v);
    }
  }
  return new Response(JSON.stringify(payload), { status, headers });
}

function getGoBaseUrl(env: Record<string, string | undefined>): string {
  const raw = env.GO_API_BASE_URL?.trim() || "http://127.0.0.1:8080";
  return raw.replace(/\/+$/, "");
}

function buildForwardHeaders(
  req: Request,
  env: Record<string, string | undefined>,
  options: { bearerToken?: string; hasJsonBody?: boolean },
): Headers {
  const headers = new Headers({
    Accept: "application/json",
  });
  if (options.hasJsonBody) {
    headers.set("Content-Type", "application/json");
  }
  if (options.bearerToken) {
    headers.set("Authorization", `Bearer ${options.bearerToken}`);
  }
  if (env.BFF_TRUST_PROXY === "true") {
    const xff = req.headers.get("x-forwarded-for")?.trim();
    if (xff) {
      headers.set("X-Forwarded-For", xff);
    } else {
      const realIp = req.headers.get("x-real-ip")?.trim();
      if (realIp) {
        headers.set("X-Forwarded-For", realIp);
      }
    }
  }
  return headers;
}

function mapFetchFailure(err: unknown): Response {
  const name =
    err instanceof Error
      ? err.name
      : typeof err === "object" && err !== null && "name" in err
        ? String((err as { name: unknown }).name)
        : "";
  if (name === "TimeoutError" || name === "AbortError") {
    return jsonResponse(504, {
      code: "gateway_timeout",
      error: "Upstream service timed out",
    });
  }
  return jsonResponse(502, {
    code: "bad_gateway",
    error: "Upstream service unavailable",
  });
}

async function readBoundedBody(
  req: Request,
): Promise<{ ok: true; text: string } | { ok: false; response: Response }> {
  const text = await req.text();
  if (new TextEncoder().encode(text).length > MAX_JSON_BODY_BYTES) {
    return {
      ok: false,
      response: jsonResponse(413, { code: "payload_too_large", error: "Request body too large" }),
    };
  }
  return { ok: true, text };
}

export async function handleLogin(req: Request, deps: BffDeps = {}): Promise<Response> {
  const env = deps.env ?? process.env;
  const fetchImpl = deps.fetchImpl ?? fetch;

  const csrf = verifyMutationCsrf(req, env);
  if (!csrf.ok) {
    return jsonResponse(403, { code: "csrf_forbidden", error: "CSRF verification failed" });
  }

  const bodyResult = await readBoundedBody(req);
  if (!bodyResult.ok) {
    return bodyResult.response;
  }

  let upstream: Response;
  let rawBody: string;
  try {
    upstream = await fetchImpl(`${getGoBaseUrl(env)}/api/v1/login`, {
      method: "POST",
      headers: buildForwardHeaders(req, env, { hasJsonBody: true }),
      body: bodyResult.text,
      signal: AbortSignal.timeout(LOGIN_TIMEOUT_MS),
    });
    rawBody = await upstream.text();
  } catch (err) {
    return mapFetchFailure(err);
  }

  if (upstream.status === 200) {
    let parsed: { access_token?: unknown; expires_at?: unknown };
    try {
      parsed = JSON.parse(rawBody) as { access_token?: unknown; expires_at?: unknown };
    } catch {
      return jsonResponse(502, { code: "bad_gateway", error: "Invalid upstream login response" });
    }
    if (
      typeof parsed.access_token !== "string" ||
      !isValidSessionToken(parsed.access_token) ||
      typeof parsed.expires_at !== "string"
    ) {
      return jsonResponse(502, { code: "bad_gateway", error: "Invalid upstream login payload" });
    }
    return jsonResponse(
      200,
      { authenticated: true, expires_at: parsed.expires_at },
      { "Set-Cookie": buildSetSessionCookieHeader(parsed.access_token, parsed.expires_at, env) },
    );
  }

  const extra: Record<string, string> = {};
  const retryAfter = upstream.headers.get("retry-after");
  if (retryAfter) {
    extra["Retry-After"] = retryAfter;
  }
  try {
    return jsonResponse(upstream.status, JSON.parse(rawBody), extra);
  } catch {
    return jsonResponse(upstream.status, { code: "invalid_request", error: "Login failed" }, extra);
  }
}

export async function handleLogout(req: Request, deps: BffDeps = {}): Promise<Response> {
  const env = deps.env ?? process.env;
  const fetchImpl = deps.fetchImpl ?? fetch;

  const csrf = verifyMutationCsrf(req, env);
  if (!csrf.ok) {
    return jsonResponse(403, { code: "csrf_forbidden", error: "CSRF verification failed" });
  }

  const token = readSessionTokenFromCookieHeader(req.headers.get("cookie"), env);
  if (token) {
    try {
      await fetchImpl(`${getGoBaseUrl(env)}/api/v1/logout`, {
        method: "POST",
        headers: buildForwardHeaders(req, env, { bearerToken: token }),
        signal: AbortSignal.timeout(READ_TIMEOUT_MS),
      });
    } catch {
      // Best-effort revocation; browser cookie is still cleared below.
    }
  }

  return new Response(null, {
    status: 204,
    headers: {
      "Cache-Control": "no-store",
      "Set-Cookie": buildClearSessionCookieHeader(env),
    },
  });
}

export async function handleProxy(
  req: Request,
  pathSegments: string[],
  deps: BffDeps = {},
): Promise<Response> {
  const env = deps.env ?? process.env;
  const fetchImpl = deps.fetchImpl ?? fetch;
  const url = new URL(req.url);

  const target = resolveUpstreamTarget(req.method, pathSegments, url.searchParams);
  if (!target.ok) {
    return jsonResponse(target.status, { code: target.code, error: target.error });
  }

  const upperMethod = req.method.toUpperCase();
  const isMutation = upperMethod !== "GET" && upperMethod !== "HEAD";
  if (isMutation) {
    const csrf = verifyMutationCsrf(req, env);
    if (!csrf.ok) {
      return jsonResponse(403, { code: "csrf_forbidden", error: "CSRF verification failed" });
    }
  }

  const token = readSessionTokenFromCookieHeader(req.headers.get("cookie"), env);
  if (!token) {
    return jsonResponse(401, { code: "unauthorized", error: "Authentication required" });
  }

  let bodyText: string | undefined;
  if (isMutation) {
    const bodyResult = await readBoundedBody(req);
    if (!bodyResult.ok) {
      return bodyResult.response;
    }
    bodyText = bodyResult.text;
  }

  const timeoutMs = isMutation ? resolveMutationTimeoutMs(env) : READ_TIMEOUT_MS;
  let upstream: Response;
  let responseText: string | null = null;
  try {
    upstream = await fetchImpl(`${getGoBaseUrl(env)}${target.upstreamPath}`, {
      method: upperMethod,
      headers: buildForwardHeaders(req, env, { bearerToken: token, hasJsonBody: isMutation }),
      body: isMutation ? bodyText : undefined,
      signal: AbortSignal.timeout(timeoutMs),
    });

    if (upstream.status !== 204 && upstream.status !== 205) {
      responseText = await upstream.text();
    }
  } catch (err) {
    return mapFetchFailure(err);
  }

  const headers = new Headers({
    "Cache-Control": "no-store",
  });
  const retryAfter = upstream.headers.get("retry-after");
  if (retryAfter) {
    headers.set("Retry-After", retryAfter);
  }
  if (upstream.status === 401) {
    headers.set("Set-Cookie", buildClearSessionCookieHeader(env));
  }

  if (upstream.status === 204 || upstream.status === 205) {
    return new Response(null, { status: upstream.status, headers });
  }

  const contentType = upstream.headers.get("content-type");
  if (contentType) {
    headers.set("Content-Type", contentType);
  } else {
    headers.set("Content-Type", "application/json");
  }

  return new Response(responseText ?? "", {
    status: upstream.status,
    headers,
  });
}
