import { handleLogout } from "@/lib/api/bff-proxy";

export const runtime = "nodejs";
export const dynamic = "force-dynamic";

export async function POST(req: Request): Promise<Response> {
  return handleLogout(req);
}
