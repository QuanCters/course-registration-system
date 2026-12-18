import { redirect } from "next/navigation";
import { getServerSessionToken } from "@/lib/auth/server-session";

export const dynamic = "force-dynamic";

export default async function HomePage(): Promise<never> {
  const token = await getServerSessionToken();
  if (token) {
    redirect("/registration");
  }
  redirect("/login");
}
