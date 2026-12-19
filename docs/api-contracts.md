# API Contracts

All HTTP endpoints are wired in [internal/router/router.go](../internal/router/router.go). Operational setup and verification commands live in [docs/runbook.md](runbook.md); the browser-facing Next.js BFF proxy (`/api/auth/login`, `/api/auth/logout`, `/api/v1/[...path]` 9-route student allowlist) is documented in [docs/ui.md](ui.md).

## 1. Global HTTP Conventions

- **Strict JSON Decoding**: All JSON request bodies are capped at `8192` bytes (`middleware.MaxBodySize(httpx.MaxJSONBodyBytes)` + `httpx.DecodeStrictJSON` using `http.MaxBytesReader`, `DisallowUnknownFields()`, single JSON object only). Never use `Bind*` or `ShouldBindJSON`.
- **Proxy Policy**: Defaults to `r.SetTrustedProxies(nil)` when `TRUSTED_PROXY_CIDRS` is empty; when configured, validates explicit CIDR prefixes via `router.NewWithError` so `X-Forwarded-For` is trusted only from designated internal proxies/BFF.
- **Request Tracing**: `X-Request-ID` is validated (`[a-zA-Z0-9._-]`, max 128 chars) or generated (16-byte random hex), stored in context, and echoed in response headers.
- **Standard Error Payload** (`httpx.ErrorResponse` for `NoRoute`, `NoMethod`, middleware, and `httpx.WriteError`):
  ```json
  { "code": "invalid_request", "error": "invalid request" }
  ```
- **Error Mapping (`httpx.WriteError`)**:
  - `ErrInvalidRequest` / PostgreSQL `22004` / strict JSON failure / path-or-query ID `<= 0` → `400` (`code: "invalid_request"`)
  - `ErrUnauthorized` / missing or malformed Bearer token / PostgreSQL `28000` → `401` (`code: "unauthorized"`)
  - `ErrForbidden` / PostgreSQL `42501` → `403` (`code: "forbidden"`)
  - `ErrNotFound` / `api.set_role` PostgreSQL `23503` → `404` (`code: "not_found"`)
  - Unknown route (`NoRoute`) → `404` (`code: "route_not_found"`); wrong HTTP method (`NoMethod`) → `405` (`code: "method_not_allowed"`)
  - `ErrConflict` → `409` (`code: "conflict"`); PostgreSQL `40001` → `409` (`code: "concurrency_conflict"`); PostgreSQL `P1*` → `409` (`code: "<SQLSTATE>"`, `error: pgErr.Message`)
  - `ErrRateLimited` / IP rate limit → `429` (`code: "rate_limited"`)
  - `context.DeadlineExceeded` → `504` (`code: "gateway_timeout"`)
  - Unhandled error / panic → `500` (`code: "internal_error"`)

## 2. Endpoint Inventory

### Health Endpoints

- **`GET /health`** and **`GET /api/v1/health`** (Public)
  - Pings both `appStore` (`reg_app`) and `authStore` (`reg_auth`) with a `2s` timeout ([health.go](../internal/handler/health.go)).
  - `200 OK`: `{"status":"ok","service":"course-registration-system"}`
  - `503 Service Unavailable`: `{"status":"unavailable","service":"course-registration-system"}`

### Authentication & Role Administration

#### 1. `POST /api/v1/login`
- **Auth / Pool**: Public (`LoginRateLimit` per IP) → `authStore` (`reg_auth`).
- **Request**: `{"username": "<string>", "password": "<string>"}` (strict JSON; valid JSON with blank `username` or `password` yields `401 unauthorized`, whereas malformed/empty/unknown-field/oversized JSON yields `400 invalid_request`).
- **Response `200 OK`** (`Cache-Control: no-store`):
  ```json
  { "access_token": "<32-byte raw base64url>", "expires_at": "2026-12-18T15:00:00Z" }
  ```
- **Errors**: `400` (`invalid_request`), `401` (`unauthorized` for bad credentials or inactive user), `429` (`rate_limited`; includes `Retry-After` integer seconds when triggered by `LoginRateLimit`, omitted when triggered by `MAX_PASSWORD_HASHES` semaphore saturation).

#### 2. `POST /api/v1/logout`
- **Auth / Pool**: `BearerAuth` → `appStore` (`api.logout`).
- **Request**: empty body.
- **Response**: `204 No Content`.

#### 3. `GET /api/v1/me`
- **Auth / Pool**: `BearerAuth` (any active, non-expired session in `iam.user_sessions` joined with active `iam.users`) → `appStore` (`api.me`, retries `40001` ≤ 3).
- **Response `200 OK`**: `{"user_id", "username", "student_id", "student_code", "full_name", "major_code", "major_name", "roles": [...], "permissions": [...]}` (`student_*` / `major_*` are `null` when not linked to a student profile).

#### 4. `POST /api/v1/admin/users`
- **Auth / Pool**: `BearerAuth` (`users.manage`) → `appStore` (`api.create_user`).
- **Request**: `{"username": "<non-blank string>", "password": "<>= 8 bytes>", "student_id"?: <int64 > 0>}` (strict JSON; roles are assigned separately via `PUT /api/v1/admin/users/:id/roles/:role`).
- **Response `201 Created`**: `{"user_id", "username", "student_id"}`.
- **Errors**: `400` (`invalid_request`), `401`, `403`, `404` (`not_found`), `409` (`conflict` on duplicate normalized username or already-linked `student_id`).

#### 5. `PUT /api/v1/admin/users/:id/student` and `DELETE /api/v1/admin/users/:id/student`
- **Auth / Pool**: `BearerAuth` (`users.manage`) → `appStore` (`api.link_user_student`).
- **Request (`PUT`)**: `{"student_id": <int64 > 0>}`; **`DELETE`**: empty body unlinks (`p_student_id = NULL`). Both bump `auth_version` and invalidate prior sessions of the target user.
- **Response**: `204 No Content`.

#### 6. `PUT /api/v1/admin/users/:id/roles/:role`
- **Auth / Pool**: `BearerAuth` (`users.manage` permission / `admin`) → `appStore` (`api.set_role`).
- **Params**: `:id` positive `int64`; `:role` non-empty string after `strings.TrimSpace` (trimmed in both handler and service).
- **Request**: `{"enabled": true|false}` (`enabled` is `*bool`, required non-null).
- **Response**: `204 No Content`. Role changes take effect immediately on subsequent calls without invalidating the target user's session.
- **Errors**: `400` (`invalid_request`), `401`, `403`, `404` (`not_found` for unknown `user_id` or `role_code`, mapped from `23503`).

### Scheduling & Registration

#### 7. `GET /api/v1/semesters`
- **Auth / Pool**: `BearerAuth` (`catalog.read` permission) → `appStore` (`api.semesters`, retries `40001` ≤ 3).
- **Response `200 OK`**: `{"items": [...]}` ordered by `academic_year_start DESC NULLS LAST, term_no DESC NULLS LAST, id DESC`, with `effective_credit_limit`, `active_period`, and all 3 seeded `periods` (`official`, `supplementary`, `adjustment`) exposing `can_register`, `can_switch`, `can_cancel`.

#### 8. `GET /api/v1/semesters/:id/offerings`
- **Auth / Pool**: `BearerAuth` (`catalog.read` permission) → `appStore` (`api.offerings`, retries `40001` ≤ 3).
- **Query**: `q` (max 100 runes), `page` (default `1`, `(page-1)*page_size <= MaxInt32`), `page_size` (default `20`, max `100`).
- **Response `200 OK`**: `{"items": [...], "page", "page_size", "total"}` (non-cancelled sections count & minimum remaining seats per option).

#### 9. `GET /api/v1/offerings/:id/sections`
- **Auth / Pool**: `BearerAuth` (`enrollment.read` permission; does not require non-null `student_id` on `iam.users`) → `appStore` (`api.class_options`, retries `40001` ≤ 3).
- **Params**: `:id` positive `int64`.
- **Response `200 OK`**:
  ```json
  {
    "items": [
      {
        "offering_id": 1,
        "section_id": 10,
        "section_code": "IT-LT1",
        "lab_id": 20,
        "lab_code": "TH1",
        "section_capacity": 40,
        "lab_capacity": 20,
        "section_enrollment": 1,
        "lab_enrollment": 1,
        "section_remaining": 39,
        "lab_remaining": 19,
        "available_seats": 19
      }
    ]
  }
  ```
  (`lab_id`, `lab_code`, `lab_capacity`, `lab_enrollment`, `lab_remaining` are `null` when `has_lab = false`; cancelled sections are excluded; empty list returns `{"items":[]}`).

#### 10. `POST /api/v1/registrations`
- **Auth / Pool**: `BearerAuth` (`enrollment.create` or `enrollment.switch` + non-null `student_id`) → `appStore` (`api.request_section`, **NO retry on `40001`**).
- **Request**: `{"section_id": <int64 > 0>, "lab_id"?: <int64 > 0 | null>, "existing_id"?: <int64 > 0 | null>, "request_id"?: <uuid string | null>}` (omitted or `null` optional fields map to SQL `NULL`; unknown fields like `student_id` and malformed `request_id` fail with `400`). Providing `request_id` records the final outcome (including pre-receipt `P1018`/`P1020` rejections) in `audit.client_request_outcomes` so interrupted responses can be looked up; repeating the exact `(student_id, request_id, section_id, lab_id, existing_id)` replays the original outcome, while reusing `request_id` with a different operation or parameters (`IS DISTINCT FROM`) returns `409 P1024`.
- **Response**:
  - `200 OK` (`accepted: true`, `result_code: "00000"`) or `409 Conflict` (`accepted: false`, receipt-level business rejection `P1001`–`P1014`, `P1018`, `P1021`, `P1023`):
    ```json
    {
      "turn_no": 1,
      "accepted": true,
      "result_code": "00000",
      "detail": "Thành công",
      "enrollment_id": 101,
      "policy_code": "v1"
    }
    ```
    (`policy_code` serializes as `""` if PostgreSQL `policy_code` is `NULL`).
  - Pre-receipt / idempotency / concurrency errors return `ErrorResponse`: `401` (`28000`), `403` (`42501`), `409` (`P1018` missing `existing_id` when switching lab on same section, `P1020` section not found, `P1024` `request_id` reused for different parameters/operation, `40001` `concurrency_conflict`).

#### 11. `POST /api/v1/registrations/cancel`
- **Auth / Pool**: `BearerAuth` (`enrollment.cancel` permission; note `api.cancel_enrollment` rejects null `student_id` with `P1018` `409` rather than `42501` `403`) → `appStore` (`api.cancel_enrollment`, **NO retry**).
- **Request**: `{"enrollment_id": <int64 > 0>, "request_id"?: <uuid string | null>}` (providing `request_id` persists both `204` success and `P1xxx` rejections in `audit.client_request_outcomes` and enforces parameter parity on `enrollment_id` via `P1024`).
- **Response**: `204 No Content`.
- **Errors**: `400`, `401`, `403` (`42501` missing `enrollment.cancel` permission), `409` (`P1018` null `student_id` or missing/inactive/non-owned enrollment, `P1001` closed window, `P1014` disallowed phase, `P1012` corequisite violated by self-cancellation, `P1024` `request_id` reused with different operation or `enrollment_id`, `concurrency_conflict`).

#### 12. `GET /api/v1/registrations/requests/:requestId`
- **Auth / Pool**: `BearerAuth` (`enrollment.read` + non-null `student_id`) → `appStore` (`api.registration_request_status`, retries `40001` ≤ 3).
- **Params**: `:requestId` canonical UUID string (`400 invalid_request` if invalid).
- **Response `200 OK`**:
  - Absent or belonging to another student (including `40001` rolled-back attempts): `{"request_id": "...", "found": false}`
  - Recorded outcome: `{"request_id": "...", "found": true, "operation": "register"|"cancel", "status": "completed"|"rejected", "http_status": 200|204|409, "receipt"?: {...}, "error"?: {"code":"...","error":"..."}}` (`receipt` is present for receipted `register` requests; `error` is present for rejected non-receipt outcomes such as `cancel` rejections or pre-receipt `P1018`/`P1020` `register` rejections).

#### 13. `GET /api/v1/enrollments?semester_id=<id>`
- **Auth / Pool**: `BearerAuth` (`enrollment.read` + non-null `student_id`) → `appStore` (`api.my_enrollments`, retries `40001` ≤ 3).
- **Query**: `semester_id` required positive `int64`.
- **Response `200 OK`**:
  ```json
  {
    "items": [
      { "enrollment_id": 101, "offering_id": 1, "section_id": 10, "lab_id": 20, "credits": 3, "status": "active" }
    ]
  }
  ```

#### 14. `GET /api/v1/enrollments/details?semester_id=<id>`
- **Auth / Pool**: `BearerAuth` (`enrollment.read` + non-null `student_id`) → `appStore` (`api.my_enrollment_details`, retries `40001` ≤ 3).
- **Query**: `semester_id` required positive `int64`.
- **Response `200 OK`**: `{"items": [...]}` ordered by `e.id`, returning enriched labels (`offering_id`, `course_id`, `course_code`, `course_name`, `section_id`, `section_code`, `lab_id`, `lab_code`, `credits`, `status`) without duplicating label logic in the Next.js BFF.

### Registrar Workflows

#### 15. `GET /api/v1/registrar/underfilled-sections?semester_id=<id>`
- **Auth / Pool**: `BearerAuth` (`section.review`) → `appStore` (`api.underfilled`, retries `40001` ≤ 3).
- **Query**: `semester_id` required positive `int64`.
- **Response `200 OK`**: `{"items": [...]}` (only sections where `underfilled = true`, `cancelled_at IS NULL`, `has_results = false`) with fields `section_id`, `section_code`, `offering_id`, `semester_id`, `course_id`, `capacity`, `min_enrollment` (`*int16`), `active_count`, `remaining_seats`, `cancelled_at` (`*time.Time`), `has_results`, `underfilled`, `missing_count`.

#### 16. `GET /api/v1/registrar/corequisite-reviews?semester_id=<id>`
- **Auth / Pool**: `BearerAuth` (`section.review`) → `appStore` (`api.review_corequisites`, retries `40001` ≤ 3).
- **Query**: `semester_id` required positive `int64`.
- **Response `200 OK`**: `{"items": [...]}` with fields `enrollment_id`, `student_id`, `section_id`, `lab_id` (`*int64`), `semester_id`, `course_id`, `group_no`, `cancelled_section_ids` (`[]int64`, never `null`), `last_cancellation_at` (RFC3339), `missing_requirement`.

#### 17. `POST /api/v1/registrar/cancel-section`
- **Auth / Pool**: `BearerAuth` (`section.cancel`) → `appStore` (`api.cancel_underfilled`, retries `40001` ≤ 3).
- **Request**: `{"section_id": <int64 > 0>, "reason": "<non-blank string>"}` (`reason` is trimmed before persistence).
- **Response `200 OK`**: `{"affected": <int32>}`.
- **Errors**: `400`, `401`, `403`, `409` (`P1020`, `P1021`, `P1022`, `concurrency_conflict`).
