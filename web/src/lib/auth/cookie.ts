export interface SessionCookieConfig {
  name: "__Host-session" | "cr_session";
  httpOnly: true;
  secure: boolean;
  sameSite: "lax";
  path: "/";
}

const RAW_TOKEN_PATTERN = /^[A-Za-z0-9_-]{43}$/;

export function isValidSessionToken(token: string | null | undefined): token is string {
  return typeof token === "string" && RAW_TOKEN_PATTERN.test(token);
}

export function resolveCookieConfig(
  env: Record<string, string | undefined> = process.env,
): SessionCookieConfig {
  const secure = env.AUTH_COOKIE_SECURE !== "false";
  return {
    name: secure ? "__Host-session" : "cr_session",
    httpOnly: true,
    secure,
    sameSite: "lax",
    path: "/",
  };
}

export function buildSetSessionCookieHeader(
  token: string,
  expiresAtIso: string,
  env: Record<string, string | undefined> = process.env,
): string {
  const cfg = resolveCookieConfig(env);
  const parts = [`${cfg.name}=${token}`, "Path=/", "HttpOnly", "SameSite=Lax"];
  if (cfg.secure) {
    parts.push("Secure");
  }
  const expiresMs = Date.parse(expiresAtIso);
  if (!Number.isNaN(expiresMs)) {
    const maxAge = Math.max(0, Math.floor((expiresMs - Date.now()) / 1000));
    parts.push(`Max-Age=${maxAge}`);
    parts.push(`Expires=${new Date(expiresMs).toUTCString()}`);
  }
  return parts.join("; ");
}

export function buildClearSessionCookieHeader(
  env: Record<string, string | undefined> = process.env,
): string {
  const cfg = resolveCookieConfig(env);
  const parts = [
    `${cfg.name}=`,
    "Path=/",
    "HttpOnly",
    "SameSite=Lax",
    "Max-Age=0",
    "Expires=Thu, 01 Jan 1970 00:00:00 GMT",
  ];
  if (cfg.secure) {
    parts.push("Secure");
  }
  return parts.join("; ");
}

export function readSessionTokenFromCookieHeader(
  cookieHeader: string | null,
  env: Record<string, string | undefined> = process.env,
): string | null {
  if (!cookieHeader) {
    return null;
  }
  const cfg = resolveCookieConfig(env);
  for (const chunk of cookieHeader.split(";")) {
    const eqIdx = chunk.indexOf("=");
    if (eqIdx <= 0) {
      continue;
    }
    const name = chunk.slice(0, eqIdx).trim();
    if (name !== cfg.name) {
      continue;
    }
    const rawValue = chunk.slice(eqIdx + 1).trim();
    return isValidSessionToken(rawValue) ? rawValue : null;
  }
  return null;
}
