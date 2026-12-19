import React, { Suspense } from "react";
import { redirect } from "next/navigation";
import { RegistrationWorkspace } from "@/features/registration/registration-workspace";
import { DEFAULT_BROWSER_MUTATION_TIMEOUT_MS, parsePositiveTimeoutMs } from "@/lib/api/timeout";
import { getServerSessionToken } from "@/lib/auth/server-session";

export const dynamic = "force-dynamic";

async function verifyServerSession(token: string): Promise<boolean> {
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
    if (res.status === 401 || res.status === 403) {
      return false;
    }
    return true;
  } catch {
    // Allow client workspace to render and surface recovery/error banner if backend is transiently unreachable.
    return true;
  }
}

export default async function RegistrationPage(): Promise<React.JSX.Element> {
  const token = await getServerSessionToken();
  if (!token || !(await verifyServerSession(token))) {
    redirect("/login");
  }

  const mutationTimeoutMs = parsePositiveTimeoutMs(
    process.env.CLIENT_MUTATION_TIMEOUT_MS ?? process.env.NEXT_PUBLIC_MUTATION_TIMEOUT_MS,
    DEFAULT_BROWSER_MUTATION_TIMEOUT_MS,
  );

  return (
    <Suspense fallback={<div className="p-6 text-sm text-slate-600">Đang tải dữ liệu...</div>}>
      <RegistrationWorkspace mutationTimeoutMs={mutationTimeoutMs} />
    </Suspense>
  );
}
