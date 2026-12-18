import { handleProxy } from "@/lib/api/bff-proxy";

export const runtime = "nodejs";
export const dynamic = "force-dynamic";

type RouteContext = {
  params: Promise<{ path?: string[] }>;
};

async function dispatch(req: Request, context: RouteContext): Promise<Response> {
  const { path = [] } = await context.params;
  return handleProxy(req, path);
}

export async function GET(req: Request, context: RouteContext): Promise<Response> {
  return dispatch(req, context);
}

export async function POST(req: Request, context: RouteContext): Promise<Response> {
  return dispatch(req, context);
}

export async function PUT(req: Request, context: RouteContext): Promise<Response> {
  return dispatch(req, context);
}

export async function PATCH(req: Request, context: RouteContext): Promise<Response> {
  return dispatch(req, context);
}

export async function DELETE(req: Request, context: RouteContext): Promise<Response> {
  return dispatch(req, context);
}
