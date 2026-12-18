import React from "react";
import { redirect } from "next/navigation";
import { LoginForm } from "@/features/auth/login-form";
import { getServerSessionToken } from "@/lib/auth/server-session";

export const dynamic = "force-dynamic";

async function hasActiveBackendSession(token: string): Promise<boolean> {
  const baseUrl = (process.env.GO_API_BASE_URL?.trim() || "http://127.0.0.1:8080").replace(/\/+$/, "");
  try {
    const res = await fetch(`${baseUrl}/api/v1/me`, {
      method: "GET",
      headers: {
        Authorization: `Bearer ${token}`,
        Accept: "application/json",
      },
      cache: "no-store",
      signal: AbortSignal.timeout(5000),
    });
    return res.ok;
  } catch {
    return false;
  }
}

export default async function LoginPage(): Promise<React.JSX.Element> {
  const token = await getServerSessionToken();
  if (token && (await hasActiveBackendSession(token))) {
    redirect("/registration");
  }
  return <LoginForm />;
}
