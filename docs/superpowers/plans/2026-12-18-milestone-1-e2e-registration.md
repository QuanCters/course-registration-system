# Mốc 1: End-to-End Course Registration (Next.js BFF + Go Gin + PostgreSQL) Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Hoàn thành Mốc 1 (`M1.1`–`M1.5`) để quản trị viên khởi tạo được hệ thống, sinh viên đăng nhập qua Next.js BFF (`HttpOnly` cookie), tra cứu học kỳ/đợt/môn mở theo kỳ, và thực hiện trọn vẹn luồng đăng ký–đổi–hủy trên trình duyệt với xử lý mất phản hồi an toàn khớp 100% PostgreSQL.

**Architecture:** Kiến trúc ba dịch vụ độc lập (`web/` Next.js App Router `:3000` -> `cmd/api/` Go Gin `:8080` -> PostgreSQL 19 `:5432`) đứng sau reverse proxy trong production. Next.js BFF giữ Bearer token trong `HttpOnly` cookie, thực thi CSRF check (`Origin` + `Sec-Fetch-Site` + `X-CSRF-Protection`) và allowlist endpoint; Go Gin bổ sung `TRUSTED_PROXY_CIDRS` để giữ nguyên `LoginRateLimit` theo IP client thật và thêm API M1.1/M1.3 sau PostgreSQL `SECURITY DEFINER` (`00007`).

**Tech Stack:** Go `1.26.12`, Gin `v1.12.0`, `pgx/v5 v5.13.0`, `argon2id v1.0.0`, PostgreSQL `19-alpine`, `goose v3.27.0`, `sqlc v1.31.1`, Node `24.x` (`pnpm`), Next.js App Router, TypeScript, Radix UI, Tailwind CSS, Zustand, TanStack Query, Vitest + Testing Library, Playwright.

**Spec:** [2026-12-18-milestone-1-e2e-registration-design.md](../specs/2026-12-18-milestone-1-e2e-registration-design.md)

## Global Constraints

- Bảo toàn bất biến các migration `00001`–`00006`; mọi thay đổi SQL/grant đi qua `00007_milestone1_iam_and_discovery.sql` với `SET LOCAL search_path = pg_catalog, pg_temp;`, `SECURITY DEFINER`, `REVOKE EXECUTE ... FROM PUBLIC`, và chỉ cấp quyền `reg_app` (`reg_auth` không nhận thêm hàm).
- Không chạy `db/sqlc/00_api_contract.sql` lên PostgreSQL thật; hàm đơn giản (`create_user`, `link_user_student`) dùng `sqlc`, hàm `RETURNS TABLE` (`me`, `semesters`, `offerings`, `my_enrollment_details`) dùng `database.DBTX` và giữ nguyên `api.my_enrollments` cũ.
- `internal/config/config.go` chỉ đọc biến runtime (gồm `TRUSTED_PROXY_CIDRS`), tuyệt đối không đọc `.env`, `MIGRATION_DATABASE_URL`, `BOOTSTRAP_*`, `TEST_*`, hay `LOAD_*`.
- Toàn bộ JSON request body trong Go đọc qua `httpx.DecodeStrictJSON` (8192 bytes, `DisallowUnknownFields`, không dùng `Bind*`/`ShouldBindJSON`), lỗi chuẩn dùng `httpx.ErrorResponse`, không pass `*gin.Context` xuống dưới handler.
- Tuyệt đối không auto-retry `POST /api/v1/registrations` và `POST /api/v1/registrations/cancel` ở cả Go DAO lẫn TanStack Query (`retry: false`), không optimistic update cho đăng ký.
- Tuyệt đối không trả `access_token` về JS trình duyệt, không lưu token trong Zustand, `localStorage`, hoặc `sessionStorage`; không ghi token/password/cookie/Authorization vào log.
- Giữ `make check` thuần Go (không cần DB/Node); tách riêng `make web-check` và `make web-e2e`; giữ `make test-integration` cô lập trên `TEST_DB` và `make db-dev-seed` chỉ nhắm dev DB.

## Review Focus

- **IP spoofing, TLS & Rate-limit isolation across BFF:** Trusted proxy (`TRUSTED_PROXY_CIDRS`) phải tách bucket `LoginRateLimit` cho 2 client IP khác nhau đi qua BFF, nhưng peer không tin cậy vẫn bị bỏ qua `X-Forwarded-For`; prod dùng Nginx terminate TLS gửi `X-Forwarded-Proto`/`X-Forwarded-For $remote_addr` + `__Host-session` (`Secure=true`) và `APP_ORIGIN`, local HTTP dùng `cr_session` (`AUTH_COOKIE_SECURE=false`); BFF CSRF check chặn `Sec-Fetch-Site: cross-site` và thiếu `X-CSRF-Protection: 1` (Tasks 1, 4, 7, 9).
- **Mất phản hồi & Timeout `POST /api/v1/registrations` (M1.5):** Chuỗi timeout `12s` client / `10s` BFF (`504`) / `15s` Go `WriteTimeout`; lỗi mạng, `502`/`504`, hoặc `409 concurrency_conflict` tuyệt đối không tự gửi lại POST, chuyển sang `syncing` khóa thao tác, tự refetch `enrollments/details` + `sections`, và nếu refetch thất bại giữ khóa ở `sync_failed` kèm nút tải lại (Tasks 8, 9).
- **Tranh chấp chỗ cuối & các trường hợp đổi lớp:** 2 browser context độc lập tranh `CS101 TH1` (`capacity=1`) cho đúng 1 người `accepted` và 1 người `P1006`; đổi `TH2 -> TH1` đầy giữ nguyên `TH2` sau `F5`; đổi thiếu `existing_id` trả `P1018`; đổi trùng trả `P1004`; đổi lớp LT-only `MATH101 L02 -> L01` (đầy) giữ `L02`; đợt `adjustment` vẫn cho đổi và chặn đăng ký mới (Tasks 4, 5, 8, 9).
- **Hủy phiên đồng bộ (`logout`, hết hạn, `bump_auth_version`):** Khi `api.link_user_student` đổi `student_id`, `auth_version` tăng khiến token cũ nhận `401`; BFF xóa cookie và frontend xóa TanStack Query cache rồi về `/login` (Tasks 3, 4, 7, 8).
- **SQL LIKE injection, pagination & double-count sĩ số:** Tìm `q` chứa `%`/`_` không được match bừa, `page` vượt trang cuối vẫn trả `total` đúng, `available_seats` của offering LT–TH không cộng trùng chỗ LT qua từng nhóm TH (Tasks 2, 4).

---

## File Structure

- **Backend Config, Proxy & Docker (`Tasks 1, 9`):**
  - `internal/config/config.go`, `internal/config/config_test.go`, `internal/router/router.go`, `internal/router/router_test.go`, `internal/server/server.go`, `.env.example`, `docker/nginx.conf`, `docker/compose.prod.yaml`
- **Database Migration, `sqlc`, Contract Test & SQL Regression (`Task 2`):**
  - `db/migrations/00007_milestone1_iam_and_discovery.sql`, `db/sqlc/00_api_contract.sql`, `db/queries/api.sql`, `internal/database/{api.sql.go,querier.go,contract_integration_test.go}`, `db/tests/03_kiem_thu.sql`
- **Backend Layers (`Tasks 3, 4`):**
  - `internal/entity/{iam,scheduling,registration}.go`, `internal/dao/{iam,scheduling,registration}_dao.go`, `internal/admin/{service,handler,admin_test}.go`, `internal/service/{iam,scheduling,registration}_service.go`, `internal/handler/{iam,scheduling,registration}.go`, `internal/handler/{iam_test,scheduling_test,registration_test,test_helpers_test}.go`, `internal/server/api_integration_test.go`
- **Operational CLI & Dev Seed (`Task 5`):**
  - `cmd/manage/main.go`, `cmd/manage/main_test.go`, `Makefile`
- **Next.js App, BFF, UI, i18n, Unit/E2E Tests & Docs (`Tasks 6, 7, 8, 9`):**
  - `web/AGENTS.md`, `web/README.md`, `web/package.json`, `web/next.config.ts`, `web/tsconfig.json`, `web/vitest.config.ts`, `web/playwright.config.ts`, `web/Dockerfile`, `web/src/locales/{vi,en}/{common,auth,registration,errors}.json`, `web/src/lib/**`, `web/src/stores/**`, `web/src/types/**`, `web/src/components/**`, `web/src/features/**`, `web/src/app/**`, `web/e2e/registration.spec.ts`, `scripts/bench_bff.mjs`, `.github/workflows/ci.yml`, `README.md`, `docs/{architecture,database,api-contracts,business-rules,runbook,roadmap-dang-ky-hoc-phan}.md`

---

### Task 1: `TRUSTED_PROXY_CIDRS` Config & Router Proxy Boundary

**Files:**
- Modify: `internal/config/config.go`
- Modify: `internal/config/config_test.go`
- Modify: `internal/router/router.go`
- Modify: `internal/router/router_test.go`
- Modify: `internal/server/server.go`
- Modify: `.env.example`

**Interfaces:**
- Produces:
  - `config.Config.TrustedProxyCIDRs []string` (parsed from env `TRUSTED_PROXY_CIDRS`, comma-separated IP/CIDR validated with `netip.ParsePrefix`/`netip.ParseAddr`, default `nil`).
  - `router.Deps.TrustedProxyCIDRs []string`.
  - `router.NewWithError(deps Deps) (*gin.Engine, error)` (used by `server.Run()` / `server.NewHandler` or callers checking error) and `router.New(deps Deps) *gin.Engine` (preserving existing test call sites).

- [ ] **Step 1: Write failing config & router tests for `TRUSTED_PROXY_CIDRS` and proxy rate-limit isolation**

  Add tests in `internal/config/config_test.go`:
  - `TestLoadTrustedProxyCIDRs`: sets `TRUSTED_PROXY_CIDRS="127.0.0.1/32, 172.18.0.10"`, asserts `cfg.TrustedProxyCIDRs` equals `[]string{"127.0.0.1/32", "172.18.0.10"}`; unset/empty gives `nil`.
  - `TestLoadRejectsInvalidTrustedProxyCIDRs`: tests `"not-an-ip"`, `"127.0.0.1/33"`, `"10.0.0.1,,10.0.0.2"`, asserts `Load()` returns non-nil error.
  - Update `unsetEnv` lists in `config_test.go` to also unset `TRUSTED_PROXY_CIDRS`.

  Add tests in `internal/router/router_test.go`:
  - `TestRouterTrustedProxyRateLimitIsolation`: configure `Deps{LoginRateLimitRPS: 0.001, LoginRateLimitBurst: 1, TrustedProxyCIDRs: []string{"127.0.0.1/32"}}`:
    1. Send 2 requests to `POST /api/v1/login` from `RemoteAddr = "127.0.0.1:41000"` with `X-Forwarded-For: 198.51.100.10`: 1st is not `429`, 2nd returns `429`.
    2. Send 1 request from `RemoteAddr = "127.0.0.1:41001"` with `X-Forwarded-For: 198.51.100.20`: must NOT be `429` (proves separate rate-limit bucket behind BFF proxy).
    3. Send 2 requests from untrusted `RemoteAddr = "192.0.2.55:41000"` with different `X-Forwarded-For` (`203.0.113.1`, `203.0.113.2`): 2nd request MUST return `429` (untrusted peer cannot bypass bucket via spoofed header).
  - `TestRouterNewWithErrorRejectsInvalidProxyCIDR`: calls `NewWithError` with `TrustedProxyCIDRs: []string{"invalid-cidr"}`, expects error.

- [ ] **Step 2: Run tests to verify they fail**

  Run: `go test -race ./internal/config/... ./internal/router/...`
  Expected: FAIL compiling due to undefined `TrustedProxyCIDRs` and `NewWithError`.

- [ ] **Step 3: Implement `TRUSTED_PROXY_CIDRS` parsing & router wiring**

  - In `internal/config/config.go`:
    - Add `TrustedProxyCIDRs []string` field to `Config`.
    - Add `parseTrustedProxyCIDRs(raw string) ([]string, error)`: splits by `,`, returns `nil, nil` when trimmed string is empty; rejects empty segments; validates each trimmed item with `netip.ParsePrefix(item)` or `netip.ParseAddr(item)`.
  - In `internal/router/router.go`:
    - Add `TrustedProxyCIDRs []string` to `Deps`.
    - Implement `NewWithError(deps Deps) (*gin.Engine, error)` calling `r.SetTrustedProxies(nil)` when `len(deps.TrustedProxyCIDRs) == 0`, else `r.SetTrustedProxies(deps.TrustedProxyCIDRs)`.
    - Implement `New(deps Deps) *gin.Engine` calling `NewWithError` and panicking only on impossible invalid proxy configuration (or returning engine when valid).
  - In `internal/server/server.go`:
    - Add `TrustedProxyCIDRs []string` to `Options`, pass into `router.Deps` in `NewHandler`, and populate from `cfg.TrustedProxyCIDRs` in `Run()`.
  - In `.env.example`: append `TRUSTED_PROXY_CIDRS=`.

- [ ] **Step 4: Run Go tests to verify pass**

  Run: `go test -race ./internal/config/... ./internal/router/... ./internal/server/...`
  Expected: PASS.

- [ ] **Step 5: Commit**

  ```bash
  git add internal/config/config.go internal/config/config_test.go internal/router/router.go internal/router/router_test.go internal/server/server.go .env.example
  git commit -m "feat(config,router): add TRUSTED_PROXY_CIDRS for BFF client IP rate limiting"
  ```

---

### Task 2: Migration `00007`, `sqlc` Codegen & Contract Integration Test

**Files:**
- Create: `db/migrations/00007_milestone1_iam_and_discovery.sql`
- Modify: `db/sqlc/00_api_contract.sql`
- Modify: `db/queries/api.sql`
- Modify (generated): `internal/database/api.sql.go`, `internal/database/querier.go`
- Modify: `internal/database/contract_integration_test.go`
- Modify: `db/tests/03_kiem_thu.sql`

**Interfaces:**
- Produces PostgreSQL `api.*` (`SECURITY DEFINER SET search_path = pg_catalog, pg_temp`, `PUBLIC` revoked, `EXECUTE` granted only to `reg_app`):
  1. `api.create_user(p_digest bytea, p_username text, p_password_hash text, p_student_id bigint DEFAULT NULL) RETURNS bigint` (`sqlc`: `CreateUser`)
  2. `api.link_user_student(p_digest bytea, p_user_id bigint, p_student_id bigint) RETURNS void` (`sqlc`: `LinkUserStudent`)
  3. `api.me(p_digest bytea) RETURNS TABLE (user_id bigint, username text, student_id bigint, student_code text, full_name text, major_code text, major_name text, roles text[], permissions text[])` (`DBTX`)
  4. `api.semesters(p_digest bytea) RETURNS TABLE (semester_id bigint, code text, default_max_credits smallint, min_credits smallint, academic_year_start smallint, term_no smallint, term_type text, week1_monday date, teaching_weeks smallint, effective_credit_limit smallint, active_period_id bigint, active_phase text, active_opens_at timestamptz, active_closes_at timestamptz, can_register boolean, can_switch boolean, can_cancel boolean, periods_json jsonb)` (`DBTX`)
  5. `api.offerings(p_digest bytea, p_semester bigint, p_query text, p_limit integer, p_offset integer) RETURNS TABLE (offering_id bigint, semester_id bigint, course_id bigint, course_code text, course_name text, credits smallint, is_common boolean, section_count integer, available_seats integer, total_count bigint)` (`DBTX`)
  6. `api.my_enrollment_details(p_digest bytea, p_semester bigint) RETURNS TABLE (enrollment_id bigint, offering_id bigint, course_id bigint, course_code text, course_name text, section_id bigint, section_code text, lab_id bigint, lab_code text, credits smallint, status text)` (`DBTX`)

- [ ] **Step 1: Update `internal/database/contract_integration_test.go` and `db/tests/03_kiem_thu.sql` with expected 17-function contract & SQL assertions (RED)**

  - In `internal/database/contract_integration_test.go`:
    - Update `len(procs) != 17` and `len(contract.functions) != 10`.
    - Add `"create_user"`, `"link_user_student"`, `"me"`, `"semesters"`, `"offerings"`, `"my_enrollment_details"` to `expectedAllProcs` with exact argument and return types matching PostgreSQL `pg_get_function_identity_arguments` and `pg_get_function_result`.
  - In `db/tests/03_kiem_thu.sql`:
    - Add `DO $m1_api$` regression block (running inside the script's `BEGIN ... ROLLBACK`) testing:
      - `api.create_user` + `api.link_user_student` (`users.manage` enforcement -> `42501`, blank username / invalid hash -> `22004`, `auth_version` bump invalidating prior token -> `28000`, `P0002` missing user, `23503` missing student, `23505` case-insensitive duplicate username or duplicate student, `NULL` unlink)
      - `api.me` (unlinked admin vs linked student, expired/revoked session -> `28000`)
      - `api.semesters` (open period flags + `periods_json` ordering + `effective_credit_limit`)
      - `api.offerings` (wildcard `%`, `_`, `\` escaped in `p_query`, LT–TH `available_seats` not double-counting lecture seats, `total_count` accurate when `p_offset` is past end, `P0002` on missing semester)
      - `api.my_enrollment_details` (returns `course_code`, `course_name`, `section_code`, `lab_code`, including school-cancelled section rows, and `42501` when `student_id` is null).

- [ ] **Step 2: Run current SQL & contract integration tests to confirm RED**

  Run: `make db-test-reset && make test-sql && go test -tags integration ./internal/database/...`
  Expected: FAIL (`api.* function count = 11, want 17` and missing `00007` functions in `03_kiem_thu.sql`).

- [ ] **Step 3: Author `db/migrations/00007_milestone1_iam_and_discovery.sql` via `make migrate-create` (or direct numbered file `00007_milestone1_iam_and_discovery.sql`)**

  Ensure:
  - Starts with `-- +goose Up` and `SET LOCAL search_path = pg_catalog, pg_temp;`, ends with `RESET search_path;`.
  - Inserts `'catalog.read'` into `iam.permissions` and assigns it to `'student'`, `'registrar'`, `'admin'` in `iam.role_permissions` (`ON CONFLICT DO NOTHING`).
  - Implements all 6 `api.*` functions with `SECURITY DEFINER SET search_path = pg_catalog, pg_temp`:
    - `api.create_user`: checks `iam.require_actor(p_digest, 'users.manage')`, validates non-blank trimmed username and `$argon2id$%` prefix (`22004` otherwise), inserts into `iam.users(username, password_hash, student_id)` returning `id`.
    - `api.link_user_student`: checks `iam.require_actor(p_digest, 'users.manage')`, `UPDATE iam.users SET student_id = p_student_id WHERE id = p_user_id`, raises `P0002` if `NOT FOUND`.
    - `api.me`: authenticates active session (`u.is_active`, `u.auth_version = x.auth_version`, `x.expires_at > statement_timestamp()`, else `28000`), LEFT JOINs `academic.students` + `academic.majors`, returns sorted non-null `roles` and `permissions` arrays.
    - `api.semesters`: checks `iam.require_actor(p_digest, 'catalog.read')`, computes `effective_credit_limit` via `policy.credit_limit(actor.profile_id, t.id)` when `actor.profile_id IS NOT NULL`, active period at `clock_timestamp()`, and `periods_json` ordered by `w.phase`.
    - `api.offerings`: checks `iam.require_actor(p_digest, 'catalog.read')`, verifies semester existence (`P0002` if absent), clamps `GREATEST(1, LEAST(coalesce(p_limit, 20), 100))` and `GREATEST(0, coalesce(p_offset, 0))`, escapes `\`, `%`, `_` via `replace(..., '\', '\\')`, `replace(..., '%', '\%')`, `replace(..., '_', '\_')` with `ILIKE ... ESCAPE '\'`, computes non-double-counted `available_seats` across uncancelled valid sections, uses `WITH filtered AS (...), paged AS (...) SELECT p.*, cnt.total_count FROM (SELECT count(*)::bigint AS total_count FROM filtered) cnt LEFT JOIN paged p ON true` so `total_count` is always populated even when `paged` is empty.
    - `api.my_enrollment_details`: checks `iam.require_actor(p_digest, 'enrollment.read')` and non-null `actor.profile_id` (`42501` if null), joins `enrollments`, `course_offerings`, `courses`, `sections`, left joins `lab_sections` ordered by `e.id`.
  - `REVOKE EXECUTE ON FUNCTION ... FROM PUBLIC;` on all 6 functions and `GRANT EXECUTE ON FUNCTION ... TO reg_app;`.
  - `-- +goose Down`: revokes grants from `reg_app`, drops the 6 functions in reverse order, deletes `'catalog.read'` from `iam.role_permissions` and `iam.permissions`.

- [ ] **Step 4: Update `db/sqlc/00_api_contract.sql`, `db/queries/api.sql`, and regenerate `sqlc`**

  - Add `api.create_user(p_digest bytea, p_username text, p_password_hash text, p_student_id bigint)` (`RETURNS bigint`) and `api.link_user_student(p_digest bytea, p_user_id bigint, p_student_id bigint)` (`RETURNS void`) to `db/sqlc/00_api_contract.sql`.
  - Add `-- name: CreateUser :one` (`SELECT api.create_user(...) AS user_id`) and `-- name: LinkUserStudent :exec` (`SELECT api.link_user_student(...)`) to `db/queries/api.sql`.
  - Run: `make sqlc`

- [ ] **Step 5: Verify migration roundtrip, SQL suite, and contract tests**

  Run: `make db-test-reset && make db-test-roundtrip && make test-sql && go test -tags integration ./internal/database/...`
  Expected: PASS (all roundtrips, `03_kiem_thu.sql`, `TestStoreIntegration`, and `TestAPIContractMatchesMigrations` pass).

- [ ] **Step 6: Commit**

  ```bash
  git add db/migrations/00007_milestone1_iam_and_discovery.sql db/sqlc/00_api_contract.sql db/queries/api.sql internal/database/api.sql.go internal/database/querier.go internal/database/contract_integration_test.go db/tests/03_kiem_thu.sql
  git commit -m "feat(db): add migration 00007 for M1 user provisioning and discovery APIs"
  ```

---

### Task 3: M1.1 Admin Provisioning & Student Linking HTTP APIs

**Files:**
- Modify: `internal/entity/iam.go`
- Modify: `internal/dao/iam_dao.go`
- Modify: `internal/admin/service.go`
- Modify: `internal/admin/handler.go`
- Modify: `internal/admin/admin_test.go`
- Modify: `internal/router/router_test.go`

**Interfaces:**
- Consumes: `database.Querier.CreateUser`, `database.Querier.LinkUserStudent`, `service.PasswordHash`.
- Produces:
  - `entity.CreateUserInput`, `entity.CreatedUser`.
  - `IAMDAO.CreateUser(ctx, digest, inputWithHashedPassword) (entity.CreatedUser, error)` and `IAMDAO.LinkStudent(ctx, digest, entity.UserID, *entity.StudentID) error`.
  - `admin.Service.CreateUser`, `admin.Service.LinkStudent`, `admin.Service.UnlinkStudent`.
  - `POST /api/v1/admin/users` (`201`), `PUT /api/v1/admin/users/:id/student` (`204`), `DELETE /api/v1/admin/users/:id/student` (`204`).

- [ ] **Step 1: Write failing unit tests in `internal/admin/admin_test.go` and `internal/router/router_test.go` (RED)**

  - In `internal/admin/admin_test.go`:
    - `TestCreateUser`: validates non-blank trimmed username, password length `>= 8`, optional positive `student_id`, unknown field rejection (`400`), Argon2id hash generated (never plain password passed to `CreateUser`), `201` JSON `{"user_id","username","student_id"}`, `23503` -> `404`, `23505` -> `409 conflict`, `42501` -> `403`, missing digest -> `401`.
    - `TestLinkAndUnlinkStudent`: `PUT /api/v1/admin/users/:id/student` rejects `{}` or `{"student_id":null}` or `student_id <= 0` or `:id <= 0` (`400`), calls `LinkUserStudent` with non-nil `StudentID` (`204`), maps `23503`/`P0002` -> `404` and `23505` -> `409`; `DELETE /api/v1/admin/users/:id/student` passes `nil` `StudentID` (`204`).
  - In `internal/router/router_test.go`:
    - Add `CreateUser`, `LinkStudent`, `UnlinkStudent` stubs to `stubIAMStore` and add the 3 new routes to `protectedRoutes` in `TestRouterAPIV1RoutesAndAuth` asserting `401 unauthorized` without Bearer token.

- [ ] **Step 2: Run unit tests to verify failure**

  Run: `go test -race ./internal/admin/... ./internal/router/...`
  Expected: FAIL compiling because new methods and endpoints do not exist.

- [ ] **Step 3: Implement entity, DAO, admin service, and admin handler/routes**

  - `internal/entity/iam.go`: add `CreateUserInput { Username string; PasswordHash string; StudentID *StudentID }` and `CreatedUser { UserID UserID; Username string; StudentID *StudentID }`.
  - `internal/dao/iam_dao.go`:
    - `CreateUser`: calls `d.appQuerier.CreateUser(...)` (**NO** retry); maps `23503` -> `httpx.ErrNotFound`, `23505` -> `httpx.ErrConflict`, `22004` -> `httpx.ErrInvalidRequest`.
    - `LinkStudent`: calls `d.appQuerier.LinkUserStudent(...)` (**NO** retry); maps `23503` and `P0002` -> `httpx.ErrNotFound`, `23505` -> `httpx.ErrConflict`.
  - `internal/admin/service.go`:
    - Extend `admin.Store` interface with `CreateUser` and `LinkStudent`.
    - Change `admin.NewService(store Store, hashPassword func(string) (string, error))` so `internal/admin` receives the Argon2id hasher without importing `internal/service`; update all call sites in `internal/server/server.go`, `internal/router/router_test.go`, and `internal/admin/admin_test.go`.
    - Validate `strings.TrimSpace(username) != ""`, `len(password) >= 8` (never trim password), `studentID == nil || *studentID > 0`; hash password; call `s.store.CreateUser`.
    - Validate `userID > 0` and `studentID > 0` in `LinkStudent`; validate `userID > 0` in `UnlinkStudent`.
  - `internal/admin/handler.go`:
    - `CreateUser` (`POST /admin/users`), `LinkStudent` (`PUT /admin/users/:id/student`), `UnlinkStudent` (`DELETE /admin/users/:id/student`), registered in `RegisterRoutes`.
  - `internal/server/server.go`: update `admin.NewService(iamDAO, service.PasswordHash)`.

- [ ] **Step 4: Run unit tests to verify pass**

  Run: `go test -race ./internal/admin/... ./internal/router/... ./internal/service/... ./internal/dao/...`
  Expected: PASS.

- [ ] **Step 5: Commit**

  ```bash
  git add internal/entity/iam.go internal/dao/iam_dao.go internal/admin/service.go internal/admin/handler.go internal/admin/admin_test.go internal/router/router_test.go internal/server/server.go
  git commit -m "feat(admin): add user creation and student profile linking endpoints"
  ```

---

### Task 4: M1.3 Discovery & Detailed Enrollments HTTP APIs + Integration Tests

**Files:**
- Modify: `internal/entity/iam.go`
- Modify: `internal/entity/scheduling.go`
- Modify: `internal/entity/registration.go`
- Modify: `internal/dao/iam_dao.go`
- Modify: `internal/dao/scheduling_dao.go`
- Modify: `internal/dao/registration_dao.go`
- Modify: `internal/service/iam_service.go`
- Modify: `internal/service/scheduling_service.go`
- Modify: `internal/service/registration_service.go`
- Modify: `internal/handler/iam.go`
- Modify: `internal/handler/scheduling.go`
- Modify: `internal/handler/registration.go`
- Modify: `internal/router/router.go`
- Modify: `internal/handler/test_helpers_test.go`
- Modify: `internal/handler/iam_test.go`
- Modify: `internal/handler/scheduling_test.go`
- Modify: `internal/handler/registration_test.go`
- Modify: `internal/router/router_test.go`
- Modify: `internal/server/api_integration_test.go`

**Interfaces:**
- Consumes: `database.DBTX` queries to `api.me`, `api.semesters`, `api.offerings`, `api.my_enrollment_details`, `httpx.RetryOnSerializationConflict(ctx, 3, ...)`.
- Produces:
  - `GET /api/v1/me` -> `handler.IAMHandler.Me`
  - `GET /api/v1/semesters` -> `handler.SchedulingHandler.ListSemesters`
  - `GET /api/v1/semesters/:id/offerings?q=&page=&page_size=` -> `handler.SchedulingHandler.ListSemesterOfferings`
  - `GET /api/v1/enrollments/details?semester_id=` -> `handler.RegistrationHandler.ListMyEnrollmentDetails`

- [ ] **Step 1: Write failing unit tests across `iam_test.go`, `scheduling_test.go`, `registration_test.go`, `router_test.go` (RED)**

  - `iam_test.go` (`TestMe`): tests `GET /api/v1/me` for linked student (non-null student fields + sorted roles/permissions), unlinked staff (null student fields, non-null empty arrays `[]`), `40001` retry up to 3 attempts, and `28000` -> `401` without retry.
  - `scheduling_test.go` (`TestListSemesters`, `TestListSemesterOfferings`):
    - `ListSemesters`: maps active period + `periods` list + nullable `week1_monday`/`effective_credit_limit`, empty `{"items":[]}`, `40001` retry <= 3, `42501` -> `403`.
    - `ListSemesterOfferings`: validates `:id > 0`, `page >= 1` (default 1), `page_size` `1..100` (default 20), `q` max 100 runes (`> 100` or invalid `page`/`page_size` -> `400`), handles empty page with non-zero `total` (DAO skips null `offering_id` row from CTE), maps `P0002` -> `404 not_found`, `40001` retry <= 3.
  - `registration_test.go` (`TestListMyEnrollmentDetails`): validates `semester_id > 0`, serializes `items` with `course_code`, `course_name`, `section_code`, `lab_code` (`null` when no lab), empty `{"items":[]}`, `40001` retry <= 3, `42501` -> `403`.
  - `router_test.go`: add the 4 new GET endpoints to `protectedRoutes` in `TestRouterAPIV1RoutesAndAuth` and stubs in `router_test.go`.

- [ ] **Step 2: Run unit tests to verify failure**

  Run: `go test -race ./internal/handler/... ./internal/router/...`
  Expected: FAIL compiling due to missing methods/types.

- [ ] **Step 3: Implement entity types, `DBTX` DAO queries (with `40001` retry), services, handlers, and router wiring**

  - `internal/entity/`:
    - `iam.go`: `ActorProfile { UserID, Username, StudentID *StudentID, StudentCode *string, FullName *string, MajorCode *string, MajorName *string, Roles []RoleCode, Permissions []string }`.
    - `scheduling.go`: `SemesterPeriod { PeriodID int64, Phase string, OpensAt *time.Time, ClosesAt *time.Time, CanRegister bool, CanSwitch bool, CanCancel bool }`, `SemesterSummary { SemesterID entity.SemesterID, Code string, DefaultMaxCredits int16, MinCredits *int16, AcademicYearStart *int16, TermNo *int16, TermType *string, Week1Monday *string, TeachingWeeks *int16, EffectiveCreditLimit *int16, ActivePeriod *SemesterPeriod, Periods []SemesterPeriod }`, `CourseOfferingSummary`, `OfferingPage { Items []CourseOfferingSummary, Page int32, PageSize int32, Total int64 }`, `OfferingSearchInput { SemesterID SemesterID, Query string, Page int32, PageSize int32 }`.
    - `registration.go`: `EnrollmentDetail { EnrollmentID, OfferingID, CourseID, CourseCode, CourseName, SectionID, SectionCode, LabID *LabID, LabCode *string, Credits int16, Status string }`.
  - `internal/dao/`:
    - `iam_dao.go`: `IAMDeps.AppDB database.DBTX` (wire `appStore.DB()` in `server.NewHandler`!), `Me(ctx, digest)` querying `api.me($1)` inside `RetryOnSerializationConflict(ctx, 3, ...)` scanning `roles` & `permissions` (`[]string`), returning `28000` cleanly.
    - `scheduling_dao.go`: `NewSchedulingDAO(q database.Querier, db database.DBTX)` (update all existing call sites in `internal/server/server.go` and `internal/handler/scheduling_test.go`), `ListSemesters` querying `api.semesters($1)` (unmarshaling `periods_json` into `[]entity.SemesterPeriod`), `ListSemesterOfferings` querying `api.offerings($1,$2,$3,$4,$5)` mapping `P0002` -> `httpx.ErrNotFound`, both wrapped in `RetryOnSerializationConflict(ctx, 3, ...)`.
    - `registration_dao.go`: `ListMyEnrollmentDetails` querying `api.my_enrollment_details($1,$2)` inside `RetryOnSerializationConflict(ctx, 3, ...)`.
  - `internal/service/`, `internal/handler/`, `internal/router/router.go`:
    - Expose `GET /api/v1/me`, `GET /api/v1/semesters`, `GET /api/v1/semesters/:id/offerings`, `GET /api/v1/enrollments/details` on `authed`.
    - Enforce `page >= 1`, `1 <= page_size <= 100`, `utf8.RuneCountInString(trimmedQuery) <= 100` in handler/service returning `httpx.ErrInvalidRequest` (`400`) on invalid query params.

- [ ] **Step 4: Write integration tests in `internal/server/api_integration_test.go` covering M1.1, M1.3, `auth_version` invalidation, and `TRUSTED_PROXY_CIDRS` rate-limit split**

  Add integration test `TestMilestone1AdminDiscoveryAndTrustedProxyIntegration`:
  - Admin creates student user (`POST /api/v1/admin/users` -> `201`), attempts duplicate username/student (`409`), links & switches student (`PUT /api/v1/admin/users/:id/student` -> `204`) verifying prior session returns `401` (`auth_version` bumped!), unlinks (`DELETE /api/v1/admin/users/:id/student` -> `204`) and re-links.
  - Student calls `GET /api/v1/me`, `GET /api/v1/semesters` (verifies `active_period` flags and `periods`), `GET /api/v1/semesters/:id/offerings` (tests search by code/name, literal `%` and `_` query safety, pagination page 2 empty still returns accurate `total`, LT–TH `available_seats` non-double-count, unknown semester -> `404`).
  - Student calls `GET /api/v1/enrollments/details?semester_id=...` after registering, verifying `course_code`, `course_name`, `section_code`, `lab_code`, and section/lab switch edge cases (`TH2 -> TH1` without `existing_id` -> `409 P1018`, switching to full `TH1` -> `409 P1006` preserving `TH2`, identical switch -> `409 P1004`, LT-only switch to full section -> `409 P1005`, `adjustment` phase allows switch and rejects new register with `P1014`).
  - Trusted proxy test on `NewHandler` with `TrustedProxyCIDRs: []string{"127.0.0.1/32"}` and `LoginRateLimitBurst: 1`: 2nd login from `127.0.0.1` with `X-Forwarded-For: 198.51.100.10` gets `429`, while login from `127.0.0.1` with `X-Forwarded-For: 198.51.100.20` succeeds (`200`).

- [ ] **Step 5: Run Tier 1 & Tier 2 verification**

  Run: `make check && make db-test-reset && make test-integration`
  Expected: PASS (all unit tests, race checks, and live PostgreSQL integration tests pass).

- [ ] **Step 6: Commit**

  ```bash
  git add internal/entity internal/dao internal/service internal/handler internal/router internal/server Makefile
  git commit -m "feat(api): add M1.3 discovery endpoints and detailed enrollments"
  ```

---

### Task 5: Operational CLI (`cmd/manage`: `bootstrap-admin` & `seed-dev`) & `make db-dev-seed`

**Files:**
- Create: `cmd/manage/main.go`
- Create: `cmd/manage/main_test.go`
- Modify: `Makefile`

**Interfaces:**
- Produces:
  - `go run ./cmd/manage bootstrap-admin [--username ... --password ...]`
  - `go run ./cmd/manage seed-dev [--admin-password ... --student-password ...]`
  - `make db-dev-seed` (targets `MIGRATION_DATABASE_URL`, guarded against `TEST_DB` and `LOAD_DB`).

- [ ] **Step 1: Write failing unit tests in `cmd/manage/main_test.go` (RED)**

  - `TestValidateTargetDatabaseGuards`: verifies `validateTargetDSN` rejects `course_registration_test`, `course_registration_load`, empty DSN, or invalid scheme; accepts `course_registration`.
  - `TestParseBootstrapFlags`: rejects password `< 8` chars, missing `--password`/`BOOTSTRAP_ADMIN_PASSWORD` in `bootstrap-admin` (no silent hardcoded password), or blank username; verifies `--reset-password` flag and env parsing without touching `internal/config`.

- [ ] **Step 2: Run unit test to verify failure**

  Run: `go test -race ./cmd/manage/...`
  Expected: FAIL (`no Go files in .../cmd/manage`).

- [ ] **Step 3: Implement `cmd/manage/main.go` and `Makefile` target `db-dev-seed`**

  - `cmd/manage/main.go`:
    - Reads `--dsn` or `MIGRATION_DATABASE_URL` (default `postgres://reg_owner:reg_owner@localhost:5432/course_registration?sslmode=disable`).
    - Rejects targeting `course_registration_test` / `course_registration_load` (unless `--allow-non-dev` passed for dedicated E2E CI DB) AND aborts if `iam.users` contains benchmark `sv%` with `$argon2id$disabled-fixture`.
    - `bootstrap-admin`: requires explicit `--password` or `BOOTSTRAP_ADMIN_PASSWORD` (`>= 8` chars, never hardcoded in `bootstrap-admin`), hashes password with `service.PasswordHash`, executes idempotent `INSERT ... ON CONFLICT ((lower(username))) DO UPDATE` (updating `password_hash`/`is_active` only when `--reset-password` is passed or on first insert) + `INSERT INTO iam.user_roles ... ON CONFLICT DO NOTHING`.
    - `seed-dev`: runs inside `pgx` transaction idempotently (`ON CONFLICT DO NOTHING` / `SELECT` lookup):
      - `admin` (`Admin@12345` dev default overridable via `--admin-password` / `DEV_ADMIN_PASSWORD`)
      - Faculty `CNTT`, Major `KTPM`, Cohort `K25` (`2025`)
      - Students `SV001` (`Nguyễn Minh An`), `SV002` (`Trần Thảo Vy`) linked to `sv01`, `sv02` (`Student@12345` dev default overridable via `--student-password` / `DEV_STUDENT_PASSWORD`, role `student`)
      - Semester `DEV-251` (`2025`, `term_no=1`, `week1_monday='2025-09-01'`, `teaching_weeks=15`, `default_max_credits=21`), periods `1..10`, `official` window open `now() - interval '1 day'` to `now() + interval '30 days'`
      - Course `CS101` (`4` credits, `is_common=true`): section `L01` (`capacity=2`, `has_lab=true`, Mon P1–P2) with `TH1` (`capacity=1`, Wed P1–P2) and `TH2` (`capacity=2`, Thu P1–P2)
      - Course `MATH101` (`3` credits, `is_common=true`): sections `L01` (`capacity=1`, `has_lab=false`, Tue P1–P3) and `L02` (`capacity=5`, `has_lab=false`, Fri P1–P3).
  - `Makefile`: add `db-dev-seed` target (after `migrate-up` check/guard blocking `TEST_DB` and `LOAD_DB`).

- [ ] **Step 4: Run tests and verify `cmd/manage` against disposable E2E/dev DB**

  Run: `go test -race ./cmd/manage/... && make check`
  Expected: PASS (and smoke-testing `go run ./cmd/manage --allow-non-dev seed-dev` on a disposable DB runs twice idempotently with zero errors!).

- [ ] **Step 5: Commit**

  ```bash
  git add cmd/manage/main.go cmd/manage/main_test.go Makefile
  git commit -m "feat(cli): add cmd/manage for admin bootstrap and M1.2 reusable dev seed"
  ```

---

### Task 6: Next.js Workspace Scaffold, `web/AGENTS.md`, Tailwind, Radix Setup & i18n (`web/src/locales`)

**Files:**
- Create: `web/AGENTS.md`
- Modify: `web/README.md`
- Remove: `web/index.html` (after updating references in `docs/` in Task 9, or keep redirect note until Task 9; wait: check `make docs-check`! Neither `docs/architecture.md` nor `README.md` has broken relative links to `web/index.html` if we update `docs/architecture.md` and `README.md` right alongside removing `web/index.html` or in Task 9. To keep `make check` green at EVERY commit, remove `web/index.html` in Task 9 or update the link in `docs/architecture.md` right in this commit!)
- Create: `web/package.json`, `web/tsconfig.json`, `web/next.config.ts`, `web/postcss.config.mjs`, `web/vitest.config.ts`, `web/.gitignore`
- Create: `web/src/app/globals.css`, `web/src/app/layout.tsx`
- Create: `web/src/locales/vi/{common,auth,registration,errors}.json`
- Create: `web/src/locales/en/{common,auth,registration,errors}.json`
- Create: `web/src/lib/i18n/{types.ts,index.tsx}`
- Create: `web/src/lib/i18n/__tests__/i18n.test.ts`

**Interfaces:**
- Produces:
  - `web/AGENTS.md`: Next.js frontend conventions (BFF-only auth boundary, no tokens in client storage/Zustand, TanStack Query vs Zustand ownership, `retry: false` on registration mutations, Radix UI accessibility, `web/src/locales` i18n parity).
  - `useTranslation()` hook returning `{ locale, setLocale, t, translateError(code, fallback) }`.
  - Complete `vi` and `en` error maps covering `P1001`–`P1023`, `concurrency_conflict`, `invalid_request`, `unauthorized`, `forbidden`, `not_found`, `rate_limited`, `gateway_timeout`, `bad_gateway`, `csrf_forbidden`, `network_uncertain`.

- [ ] **Step 1: Initialize `web/package.json` & configs (`next`, `react`, `typescript`, `@tanstack/react-query`, `zustand`, `@radix-ui/*`, `tailwindcss`, `lucide-react`, `vitest`, `@testing-library/react`, `@playwright/test`), `web/AGENTS.md`, and `web/src/locales/{vi,en}/*.json`**

  - Configure `next.config.ts` with `output: "standalone"`.
  - Add scripts in `web/package.json`: `dev`, `build`, `start`, `lint`, `typecheck` (`tsc --noEmit`), `test` (`vitest run`), `test:e2e` (`playwright test`).
  - Write `web/src/locales/vi/*.json` (default language, Vietnamese academic terminology matching DB errors) and matching `web/src/locales/en/*.json`.

- [ ] **Step 2: Write failing i18n parity & error translation test in `web/src/lib/i18n/__tests__/i18n.test.ts` (RED)**

  - Verify every namespace (`common`, `auth`, `registration`, `errors`) has identical recursive key sets in `vi` and `en`.
  - Verify `translateError("P1006", "fallback")` returns localized message for both `vi` and `en`, and unknown codes fall back cleanly to server detail.
  - Verify placeholder interpolation (`{count}`, `{max}`) works and leaves no raw `{...}` tokens.

- [ ] **Step 3: Run vitest to confirm RED**

  Run: `pnpm --dir web install && pnpm --dir web test`
  Expected: FAIL (`Cannot find module '../index'`).

- [ ] **Step 4: Implement `web/src/lib/i18n/{types.ts,index.tsx}`, `globals.css`, `layout.tsx`, and update `docs/architecture.md` if removing `web/index.html`**

  - Ensure `LocaleProvider` reads initial locale safely (default `"vi"`, optional UI-only cookie/localStorage `"cr_locale"` with no auth meaning), sets `<html lang={locale}>`, and exports typed `t` + `translateError`.
  - Update `web/README.md` with local run/test instructions and remove placeholder `web/index.html` (updating link in `docs/architecture.md` so `make docs-check` stays green!).

- [ ] **Step 5: Run `pnpm --dir web typecheck && pnpm --dir web test && make check`**

  Expected: PASS.

- [ ] **Step 6: Commit**

  ```bash
  git add web docs/architecture.md
  git commit -m "feat(web): scaffold Next.js workspace, AGENTS.md, and vi/en i18n locales"
  ```

---

### Task 7: Next.js BFF Route Handlers (`HttpOnly` Cookie, CSRF Protection, Allowlisted Proxy)

**Files:**
- Create: `web/src/types/api.ts`
- Create: `web/src/lib/auth/cookie.ts`
- Create: `web/src/lib/auth/csrf.ts`
- Create: `web/src/lib/api/bff-allowlist.ts`
- Create: `web/src/lib/api/bff-proxy.ts`
- Create: `web/src/app/api/auth/login/route.ts`
- Create: `web/src/app/api/auth/logout/route.ts`
- Create: `web/src/app/api/v1/[...path]/route.ts`
- Create: `web/src/lib/__tests__/bff.test.ts`

**Interfaces:**
- Produces:
  - `POST /api/auth/login` -> Go `POST /api/v1/login` -> sets `HttpOnly` cookie (`__Host-session` on HTTPS/prod, `cr_session` when `AUTH_COOKIE_SECURE=false`), returns `200 {"authenticated":true,"expires_at":...}` with `Cache-Control: no-store` (NEVER leaks `access_token`).
  - `POST /api/auth/logout` -> Go `POST /api/v1/logout` (best-effort) -> clears cookie -> returns `204`.
  - `/api/v1/[...path]` -> allowlist of 8 student routes (`GET /me`, `GET /semesters`, `GET /semesters/:id/offerings`, `GET /offerings/:id/sections`, `GET /enrollments`, `GET /enrollments/details`, `POST /registrations`, `POST /registrations/cancel`).
  - `getServerSessionToken()` helper for SSR pages/redirects.

- [ ] **Step 1: Write failing unit tests in `web/src/lib/__tests__/bff.test.ts` (RED)**

  Cover:
  1. **Cookie config:** `NODE_ENV=production` & default `AUTH_COOKIE_SECURE` produces `__Host-session` (`httpOnly: true, secure: true, sameSite: "lax", path: "/"` with no `domain`); `AUTH_COOKIE_SECURE="false"` produces `cr_session` (`secure: false`). Token format check rejects non-43-char base64url.
  2. **CSRF protection:** Rejects `403 csrf_forbidden` when `Sec-Fetch-Site: cross-site`, when `Origin` mismatches `APP_ORIGIN` (or `X-Forwarded-Proto`/`X-Forwarded-Host` with `BFF_TRUST_PROXY=true`), or when `X-CSRF-Protection: 1` is missing; accepts matching `APP_ORIGIN` + `X-CSRF-Protection: 1`.
  3. **Allowlist & traversal:** Allows the 8 student routes with valid positive integer `:id` and allowlisted query params (`q`, `page`, `page_size`, `semester_id`); returns `400 invalid_request` for non-positive/non-numeric `:id` (`/api/v1/semesters/0/offerings`), `404 route_not_found` for `/api/v1/admin/users`, `/api/v1/registrar/underfilled-sections`, and `../login`, and `405 method_not_allowed` for disallowed HTTP methods.
  4. **Login / Logout / Proxy behavior (mocked `fetch`):**
     - `POST /api/auth/login` never includes `access_token` in JSON response body, sets `Set-Cookie`, passes through `429` + `Retry-After` and `401`.
     - `POST /api/auth/logout` clears cookie and returns `204` even if Go returns `401`.
     - Proxy `/api/v1/registrations` preserves `409` `ReceiptResponse`, forwards `X-Forwarded-For` ONLY when `BFF_TRUST_PROXY=true`, clears cookie on Go `401`, returns `504 gateway_timeout` on `AbortError`/`TimeoutError`, returns `502 bad_gateway` on network failure.

- [ ] **Step 2: Run vitest to confirm RED**

  Run: `pnpm --dir web test`
  Expected: FAIL (`Cannot find module ...`).

- [ ] **Step 3: Implement `types/api.ts`, `auth/cookie.ts`, `auth/csrf.ts`, `api/bff-allowlist.ts`, `api/bff-proxy.ts`, and Route Handlers**

  - Enforce `export const runtime = "nodejs";` and `export const dynamic = "force-dynamic";` on BFF route handlers.
  - Ensure no error log or response ever logs `Cookie`, `Authorization`, or `access_token`.

- [ ] **Step 4: Run `pnpm --dir web typecheck && pnpm --dir web test`**

  Expected: PASS.

- [ ] **Step 5: Commit**

  ```bash
  git add web/src/types web/src/lib web/src/app/api
  git commit -m "feat(web): implement BFF route handlers with HttpOnly cookie, CSRF check, and allowlist"
  ```

---

### Task 8: Student Frontend State, Radix UI Components & Registration/Recovery Screens (`M1.4`, `M1.5`)

**Files:**
- Create: `web/src/lib/api/client.ts`
- Create: `web/src/lib/query/{keys.ts,options.ts}`
- Create: `web/src/stores/registration-ui-store.ts`
- Create: `web/src/app/providers.tsx`
- Create: `web/src/app/page.tsx`
- Create: `web/src/app/(auth)/login/page.tsx`
- Create: `web/src/app/(student)/registration/page.tsx`
- Create: `web/src/components/ui/{button.tsx,input.tsx,badge.tsx,select.tsx,alert-dialog.tsx}`
- Create: `web/src/components/layout/app-header.tsx`
- Create: `web/src/features/auth/login-form.tsx`
- Create: `web/src/features/offerings/{offering-list.tsx,section-picker.tsx}`
- Create: `web/src/features/registration/{receipt-banner.tsx,sync-recovery-banner.tsx}`
- Create: `web/src/features/enrollments/enrollment-list.tsx`
- Create: `web/src/features/__tests__/registration-flow.test.tsx`

**Interfaces:**
- Consumes: BFF endpoints (`/api/auth/login`, `/api/auth/logout`, `/api/v1/me`, `/api/v1/semesters`, `/api/v1/semesters/:id/offerings`, `/api/v1/offerings/:id/sections`, `/api/v1/enrollments/details`, `/api/v1/registrations`, `/api/v1/registrations/cancel`) + `useTranslation()`.
- Produces:
  - `apiClient` sending `X-CSRF-Protection: 1`, handling `401` by clearing query cache + Zustand store and navigating to `/login`, throwing structured `ApiClientError` preserving `status`, `code`, `detail`, `receipt`, `isUncertainNetwork`.
  - `useRegistrationUIStore` (Zustand) holding ONLY client UI state (`selectedSemesterId`, `selectedOfferingId`, `selectedSectionId`, `selectedLabId`, `lastReceipt`, `syncRecoveryStatus`: `'idle' | 'syncing' | 'synced' | 'sync_failed'`, `syncRecoveryMessage`).
  - `apiClient` enforces a `12_000ms` abort timeout (`network_uncertain`) above BFF's `10_000ms` timeout (`504`).
  - `useRequestSectionMutation` and `useCancelEnrollmentMutation` configured with `retry: false` and zero optimistic updates.

- [ ] **Step 1: Write failing React Testing Library + Zustand/TanStack tests in `web/src/features/__tests__/registration-flow.test.tsx` (RED)**

  Cover:
  1. **Login & Locale switching:** Submits credentials with `X-CSRF-Protection: 1`, renders translated `401` / `429` error messages, switches `vi` <-> `en`.
  2. **Offerings search & Section selection (`M1.4`):** Renders offerings with search input + pagination, picks offering -> loads LT/TH options showing `section_remaining`/`lab_remaining`/`available_seats`, pre-fills `existing_id` when student already holds an enrollment in that offering, switches lab cleanly, confirms cancellation via Radix `AlertDialog`.
  3. **Rejection, Switch & M1.5 Loss-of-Response Recovery:**
     - `409 ReceiptResponse` (`P1006`) renders translated reason without modifying existing held enrollment; currently active option is disabled so user cannot submit identical `P1004`; `adjustment` period (`can_register: false`, `can_switch: true`) disables new register while keeping switch/cancel active.
     - Network error / `12s` abort / `504 gateway_timeout` during `POST /api/v1/registrations` fires **exactly 1 POST** (`retry: false`), locks submit buttons (`syncRecoveryStatus = 'syncing'`), renders `SyncRecoveryBanner`, and automatically triggers refetch of `enrollments/details` + `offerings/:id/sections` before unlocking (`'synced'`); when refetch also fails, stays locked in `'sync_failed'` with manual retry-sync button (GET only).
  4. **Zero token leakage & 401 cleanup:** Verifies Zustand store and `localStorage`/`sessionStorage` contain zero tokens, and a `401` clears `queryClient` cache and triggers redirect to `/login`.

- [ ] **Step 2: Run vitest to confirm RED**

  Run: `pnpm --dir web test`
  Expected: FAIL (`Cannot find module ...`).

- [ ] **Step 3: Implement `apiClient`, Query config, Zustand store, Radix UI primitives, and feature components/pages**

  - Implement SSR session check in `web/src/app/page.tsx` and `(student)/registration/page.tsx` (if session cookie missing or `/me` returns `401`, server-redirect to `/login` so F5 after expiry doesn't flash stale data!).
  - Ensure `offering-list.tsx` syncs `q` and `page` to URL search params (`useRouter` + `useSearchParams` wrapped in `Suspense` where Next.js requires it for static/dynamic build).
  - Ensure `section-picker.tsx` and `enrollment-list.tsx` disable actions when `active_period` forbids `register`/`switch`/`cancel`, when `isPending`, or when `syncRecoveryStatus === 'syncing' || syncRecoveryStatus === 'sync_failed'`, and pre-fill `existing_id` while disabling the currently held `(section_id, lab_id)` option.

- [ ] **Step 4: Run `pnpm --dir web typecheck && pnpm --dir web lint && pnpm --dir web test && pnpm --dir web build`**

  Expected: PASS (production Next.js build succeeds cleanly).

- [ ] **Step 5: Commit**

  ```bash
  git add web/src
  git commit -m "feat(web): build student login, offerings, section picker, enrollments, and M1.5 recovery UI"
  ```

---

### Task 9: Prod Topology (`nginx` + `compose.prod.yaml` + `web/Dockerfile`), Playwright E2E, BFF Benchmark, CI & Docs Sync

**Files:**
- Create: `web/Dockerfile`
- Create: `web/playwright.config.ts`
- Create: `web/e2e/registration.spec.ts`
- Create: `docker/nginx.conf`
- Modify: `docker/compose.prod.yaml`
- Create: `scripts/bench_bff.mjs`
- Modify: `Makefile`
- Modify: `.github/workflows/ci.yml`
- Modify: `README.md`, `docs/architecture.md`, `docs/database.md`, `docs/api-contracts.md`, `docs/business-rules.md`, `docs/runbook.md`, `docs/roadmap-dang-ky-hoc-phan.md`

**Interfaces:**
- Produces:
  - `make web-check`: `pnpm --dir web lint && pnpm --dir web typecheck && pnpm --dir web test && pnpm --dir web build`
  - `make web-e2e`: runs `web/e2e/registration.spec.ts` against isolated DB + Go `:8080` + Next.js `:3000`
  - `make bench-bff`: executes `scripts/bench_bff.mjs` comparing direct Go `:8080` vs `Next.js BFF (:3000) -> Go (:8080) -> PostgreSQL`
  - Updated `ci.yml` jobs: `check`, `integration`, `web`, `e2e`.

- [ ] **Step 1: Create `web/Dockerfile`, `docker/nginx.conf`, and update `docker/compose.prod.yaml`**

  - `web/Dockerfile`: multi-stage Node 24 alpine builder building `output: "standalone"` Next.js server as non-root `nextjs` user (`EXPOSE 3000`).
  - `docker/nginx.conf`: reverse proxy listening on `:80` (with documented HTTPS/TLS `443 ssl` server block + cert mount comments for prod TLS termination), sets `proxy_set_header X-Forwarded-For $remote_addr;`, `proxy_set_header X-Forwarded-Proto $scheme;`, `proxy_set_header Host $http_host;`, forwards `/*` to `http://web:3000`.
  - `docker/compose.prod.yaml`: removes public `ports` from `api` (`expose: ["8080"]`), adds `TRUSTED_PROXY_CIDRS=${TRUSTED_PROXY_CIDRS:-172.16.0.0/12,10.0.0.0/8,192.168.0.0/16}`, adds `web` (`expose: ["3000"]`, `API_BASE_URL=http://api:8080`, `BFF_TRUST_PROXY=true`, `APP_ORIGIN=${APP_ORIGIN:?APP_ORIGIN is required}`, `AUTH_COOKIE_SECURE=${AUTH_COOKIE_SECURE:-true}`), adds `proxy` (`nginx:1.27-alpine`, public `ports`).

- [ ] **Step 2: Write Playwright E2E suite `web/playwright.config.ts` and `web/e2e/registration.spec.ts` (RED before full stack run)**

  Implement 5 real-browser tests against `cmd/manage seed-dev`:
  1. `login, reload (F5), and logout preserve DB state and revoke session` (verifies `HttpOnly` cookie exists, `localStorage`/`sessionStorage` have no token, `F5` preserves session & enrollments, logout revokes session so revisiting `/registration` redirects to `/login`).
  2. `two concurrent student browsers race for last seat of CS101 TH1` (`browser.newContext()` for `sv01` and another for `sv02`; both click Register on `TH1` simultaneously: 1 succeeds with receipt `00000`, 1 receives `P1006` error banner, and after `F5` DB state matches exactly 1 enrollment).
  3. `switching from TH2 to full TH1 fails cleanly and keeps TH2 after reload` (student in `TH2` attempts switch to full `TH1` -> sees `P1006`, `F5` shows `TH2` still active).
  4. `cancel active enrollment updates seats and survives reload`.
  5. `network timeout/abort during registration locks UI without retry and resyncs DB state` (Playwright `page.route("**/api/v1/registrations", ...)` intercepts 1st POST by letting backend commit OR aborting response after tracking call count = 1; verifies UI sends **only 1 POST**, shows recovery banner, fetches fresh DB state, and unlocks).

- [ ] **Step 3: Write `scripts/bench_bff.mjs`, add `Makefile` targets (`web-check`, `web-e2e`, `bench-bff`), and update `.github/workflows/ci.yml`**

  - `scripts/bench_bff.mjs`: logs in a dev student via both `:8080` and `:3000/api/auth/login`, measures P50/P95/P99 latency & RPS for N concurrent requests across read routes (`GET /api/v1/semesters`, `GET /api/v1/semesters/:id/offerings`, `GET /api/v1/enrollments/details`) and write roundtrip (`POST /api/v1/registrations` + `POST /api/v1/registrations/cancel`) comparing Go direct vs Next.js BFF overhead.
  - `Makefile`: add `web-install`, `web-check`, `web-e2e`, `bench-bff` (keeping `make check` Go-only!).
  - `.github/workflows/ci.yml`: add `web` job (`setup-node` 24 + `pnpm` -> `make web-check`) and `e2e` job (PostgreSQL 19 service, isolated `course_registration_e2e` DB, `goose up`, `cmd/manage --allow-non-dev seed-dev`, start `./bin/api` + Next.js server, run `make web-e2e`).

- [ ] **Step 4: Update project documentation & mark Mốc 1 items in `docs/roadmap-dang-ky-hoc-phan.md`**

  - Update `README.md`, `docs/architecture.md`, `docs/database.md`, `docs/api-contracts.md`, `docs/business-rules.md` (add `BR-*` rules for `TRUSTED_PROXY_CIDRS`, BFF CSRF/cookie boundary, `create_user`/`link_user_student`, discovery APIs citing exact Go test names!), `docs/runbook.md` (document `cmd/manage`, `make db-dev-seed`, `make web-check`, `make web-e2e`, `make bench-bff` results), and check off `M1.1`–`M1.5` in `docs/roadmap-dang-ky-hoc-phan.md` once all verification gates pass.

- [ ] **Step 5: Run full 4-part verification suite + BFF benchmark**

  Run:
  1. `make check`
  2. `make db-test-reset && make db-test-roundtrip && make test-sql && make test-integration`
  3. `make web-check`
  4. `make web-e2e` (against isolated E2E DB + running `cmd/api` + `web`)
  5. `make bench-bff` (record observed P50/P95/P99 latency comparison in `docs/runbook.md`)
  Expected: ALL PASS with zero failures or skipped assertions.

- [ ] **Step 6: Commit**

  ```bash
  git add web/Dockerfile web/playwright.config.ts web/e2e docker/nginx.conf docker/compose.prod.yaml scripts/bench_bff.mjs Makefile .github/workflows/ci.yml README.md docs
  git commit -m "feat(e2e,infra,docs): add Playwright E2E, BFF benchmark, prod proxy compose, CI, and M1 docs"
  ```
