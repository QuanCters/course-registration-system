import { cookies } from "next/headers";
import { isValidSessionToken, resolveCookieConfig } from "./cookie";

export async function getServerSessionToken(
  env: Record<string, string | undefined> = process.env,
): Promise<string | null> {
  const cfg = resolveCookieConfig(env);
  const cookieStore = await cookies();
  const value = cookieStore.get(cfg.name)?.value;
  return isValidSessionToken(value) ? value : null;
}
