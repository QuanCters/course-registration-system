export type CsrfCheckResult = { ok: true } | { ok: false; reason: string };

function parseOrigin(raw: string | null): string | null {
  if (!raw) {
    return null;
  }
  try {
    const parsed = new URL(raw);
    if (parsed.protocol !== "http:" && parsed.protocol !== "https:") {
      return null;
    }
    return parsed.origin;
  } catch {
    return null;
  }
}

function resolveExpectedOrigins(
  req: Request,
  env: Record<string, string | undefined>,
): string[] {
  const configuredRaw = env.APP_ORIGIN?.trim();
  if (configuredRaw) {
    const allowed: string[] = [];
    for (const part of configuredRaw.split(",")) {
      const origin = parseOrigin(part.trim());
      if (origin) {
        allowed.push(origin);
      }
    }
    // Fail closed if APP_ORIGIN was explicitly set: never fall back to forwarded headers.
    return allowed;
  }

  if (env.BFF_TRUST_PROXY === "true") {
    const forwardedHost = req.headers.get("x-forwarded-host")?.split(",")[0]?.trim();
    if (forwardedHost) {
      const rawProto = req.headers.get("x-forwarded-proto")?.split(",")[0]?.trim().toLowerCase();
      const proto = rawProto === "http" || rawProto === "https" ? rawProto : "https";
      const fromProxy = parseOrigin(`${proto}://${forwardedHost}`);
      if (fromProxy) {
        return [fromProxy];
      }
    }
  }

  const reqOrigin = parseOrigin(req.url);
  return reqOrigin ? [reqOrigin] : [];
}

export function verifyMutationCsrf(
  req: Request,
  env: Record<string, string | undefined> = process.env,
): CsrfCheckResult {
  const secFetchSite = req.headers.get("sec-fetch-site");
  if (secFetchSite && secFetchSite.trim().toLowerCase() !== "same-origin") {
    return { ok: false, reason: "cross_site_fetch" };
  }

  if (req.headers.get("x-csrf-protection") !== "1") {
    return { ok: false, reason: "missing_csrf_header" };
  }

  const expectedOrigins = resolveExpectedOrigins(req, env);
  if (expectedOrigins.length === 0) {
    return { ok: false, reason: "invalid_expected_origin" };
  }

  const originHeader = req.headers.get("origin");
  const requestOrigin = originHeader
    ? parseOrigin(originHeader)
    : parseOrigin(req.headers.get("referer"));

  if (!requestOrigin || !expectedOrigins.includes(requestOrigin)) {
    return { ok: false, reason: "origin_mismatch" };
  }

  return { ok: true };
}
