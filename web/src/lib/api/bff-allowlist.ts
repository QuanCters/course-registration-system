export type AllowlistResult =
  | { ok: true; upstreamPath: string }
  | { ok: false; status: 400 | 404 | 405; code: string; error: string };

const POSITIVE_INT_PATTERN = /^[1-9][0-9]{0,17}$/;
const UUID_PATTERN = /^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/i;

function hasUnsafeSegment(segment: string): boolean {
  if (!segment || segment === "." || segment === "..") {
    return true;
  }
  if (segment.includes("/") || segment.includes("\\") || segment.includes("%")) {
    return true;
  }
  return false;
}

function buildFilteredQuery(searchParams: URLSearchParams, allowedKeys: string[]): string {
  if (allowedKeys.length === 0) {
    return "";
  }
  const filtered = new URLSearchParams();
  for (const key of allowedKeys) {
    const val = searchParams.get(key);
    if (val !== null) {
      filtered.set(key, val);
    }
  }
  const qs = filtered.toString();
  return qs ? `?${qs}` : "";
}

function methodNotAllowed(): AllowlistResult {
  return {
    ok: false,
    status: 405,
    code: "method_not_allowed",
    error: "Method not allowed for this route",
  };
}

function invalidId(): AllowlistResult {
  return {
    ok: false,
    status: 400,
    code: "invalid_request",
    error: "Invalid positive integer identifier",
  };
}

export function resolveUpstreamTarget(
  method: string,
  pathSegments: string[],
  searchParams: URLSearchParams,
): AllowlistResult {
  const upperMethod = method.toUpperCase();
  for (const segment of pathSegments) {
    if (hasUnsafeSegment(segment)) {
      return { ok: false, status: 404, code: "route_not_found", error: "Route not found" };
    }
  }

  const key = pathSegments.join("/");

  if (key === "me") {
    if (upperMethod !== "GET") return methodNotAllowed();
    return { ok: true, upstreamPath: "/api/v1/me" };
  }

  if (key === "semesters") {
    if (upperMethod !== "GET") return methodNotAllowed();
    return { ok: true, upstreamPath: "/api/v1/semesters" };
  }

  if (pathSegments.length === 3 && pathSegments[0] === "semesters" && pathSegments[2] === "offerings") {
    if (upperMethod !== "GET") return methodNotAllowed();
    const id = pathSegments[1];
    if (!POSITIVE_INT_PATTERN.test(id)) return invalidId();
    const qs = buildFilteredQuery(searchParams, ["q", "page", "page_size"]);
    return { ok: true, upstreamPath: `/api/v1/semesters/${id}/offerings${qs}` };
  }

  if (pathSegments.length === 3 && pathSegments[0] === "offerings" && pathSegments[2] === "sections") {
    if (upperMethod !== "GET") return methodNotAllowed();
    const id = pathSegments[1];
    if (!POSITIVE_INT_PATTERN.test(id)) return invalidId();
    return { ok: true, upstreamPath: `/api/v1/offerings/${id}/sections` };
  }

  if (key === "enrollments") {
    if (upperMethod !== "GET") return methodNotAllowed();
    const qs = buildFilteredQuery(searchParams, ["semester_id"]);
    return { ok: true, upstreamPath: `/api/v1/enrollments${qs}` };
  }

  if (key === "enrollments/details") {
    if (upperMethod !== "GET") return methodNotAllowed();
    const qs = buildFilteredQuery(searchParams, ["semester_id"]);
    return { ok: true, upstreamPath: `/api/v1/enrollments/details${qs}` };
  }

  if (key === "registrations") {
    if (upperMethod !== "POST") return methodNotAllowed();
    return { ok: true, upstreamPath: "/api/v1/registrations" };
  }

  if (key === "registrations/cancel") {
    if (upperMethod !== "POST") return methodNotAllowed();
    return { ok: true, upstreamPath: "/api/v1/registrations/cancel" };
  }

  if (
    pathSegments.length === 3 &&
    pathSegments[0] === "registrations" &&
    pathSegments[1] === "requests"
  ) {
    if (upperMethod !== "GET") return methodNotAllowed();
    const requestId = pathSegments[2];
    if (!UUID_PATTERN.test(requestId)) {
      return {
        ok: false,
        status: 400,
        code: "invalid_request",
        error: "Invalid request_id identifier",
      };
    }
    return {
      ok: true,
      upstreamPath: `/api/v1/registrations/requests/${requestId.toLowerCase()}`,
    };
  }

  return { ok: false, status: 404, code: "route_not_found", error: "Route not found" };
}
