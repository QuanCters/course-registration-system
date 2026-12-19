# M2.1 Academic Management Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Deliver end-to-end management of faculties, majors, specializations, cohorts, students, and lecturers (`is_active` lifecycle, `audit.academic_changes` history, RBAC for `registrar`/`admin`, proactive `student_is_active` check on `/registration`, and PostgreSQL `P1025` enforcement on student registration/cancel).

**Architecture:** Extend PostgreSQL via a single new migration (`00011_academic_management.sql`) holding 19 new typed `SECURITY DEFINER` `api.*` functions, an updated `api.me(bytea)` returning `student_is_active`, an explicit `audit.record_academic_change(...)` helper (no triggers or `current_setting`), and deterministic top-down `FOR SHARE`/`FOR UPDATE` locking with separate lock-then-check statements under `READ COMMITTED`. Expose the 12 write functions via `sqlc` (`database.Querier`, 9 → 21) and the 7 read functions via `database.DBTX` (9 → 16) in `internal/dao/academic_dao.go`, wired into a new feature package `internal/academic` matching `internal/admin`. Extend the Next.js BFF allowlist with 13 path patterns / 19 `(method, path)` pairs (`22` path patterns / `28` pairs total) and build the `(admin)/admin/academic` workspace using Layout A (left sidebar + paginated table + right slide-over drawer with edit & audit diff tabs).

**Tech Stack:** PostgreSQL `19-alpine` (`goose`, `sqlc v1.31.1`), Go `1.26.12`, Gin `v1.12.0`, `pgx/v5`, Next.js `15.x` App Router, React `19`, TypeScript (`strict: true`), Tailwind CSS v4, Radix UI, TanStack Query v5, Vitest/RTL, Playwright.

**Spec:** [2026-12-19-m2-1-academic-management-design.md](../specs/2026-12-19-m2-1-academic-management-design.md)

## Global Constraints

- Previously applied migrations `00001`–`00010` are immutable; all DB changes go in `db/migrations/00011_academic_management.sql` created via `make migrate-create name=academic_management`, with `SET LOCAL search_path = pg_catalog, pg_temp;` / `RESET search_path;` and a clean `-- +goose Down` verified by `make db-test-roundtrip`.
- `db/sqlc/00_api_contract.sql` is for `sqlc` codegen only; never execute it against PostgreSQL.
- Every new `api.*` function and the replaced `api.me(bytea)` use `SECURITY DEFINER`, `SET search_path = pg_catalog, pg_temp`, and `REVOKE EXECUTE ... FROM PUBLIC` (same `REVOKE` for `audit.record_academic_change`); `GRANT EXECUTE ... TO reg_app` applies **only** to the **19 new academic functions + replaced `api.me`** (bringing `reg_app` to `35`, keeping `reg_auth` strictly at `login_material` + `open_session` = `2`, and `PUBLIC` = `0`). Total `api.*` count moves from `18` to `37` (`api.me` is replaced in place).
- Under `READ COMMITTED`, `VOLATILE` academic write functions MUST lock the parent row first (`SELECT ... INTO v_old FROM academic.<parent> AS f WHERE f.id = p_id FOR UPDATE OF f;`), then run a **separate** `IF EXISTS (...)` statement to check active children (`P1028`); never combine `EXISTS(...)` and `FOR UPDATE` in the same SQL statement or CTE.
- `httpx.RetryOnSerializationConflict` (`40001`, max 3 attempts) applies only to the 7 read functions; never retry the 12 academic writes, `request_section`, or `cancel_enrollment`.
- All JSON request bodies decode via `httpx.DecodeStrictJSON` (`8192` bytes, `DisallowUnknownFields`, single JSON object); never use `Bind*` / `ShouldBindJSON` or pass `*gin.Context` below handlers.
- Distinct domain IDs live in `internal/entity/`; `ctx context.Context` is first across I/O; use `log/slog` (never `fmt.Println`/`log.Printf`); keep Go DTOs unexported where callers are internal.
- Full `PUT` updates accept `last-write-wins` (no `version` column in M2.1), require explicit non-null `is_active` (`*bool`; default `true` on `POST`), and on `PUT /students/:id` require the `specialization_id` key to be **present** (`null` clears; omitted returns `400 invalid_request` without updating DB or writing audit; `POST /students` treats omitted `specialization_id` as `null`).
- `specializations.major_id` is immutable after creation (`PUT /api/v1/admin/academic/specializations/:id` rejects `major_id`).
- No hard-delete endpoints exist; `registrar` and `admin` both receive `academic.read` and `academic.manage` without merging roles or widening `users.manage` / `section.*`.
- BFF keeps `HttpOnly` cookies, CSRF checks (`X-CSRF-Protection: 1`, `Origin`/`Referer`, `Sec-Fetch-Site`), `8192`-byte limit, strips unallowlisted `GET` query params before forwarding (never forwards query params on mutations), returns `400` on unknown JSON body fields, and never performs client-side/BFF authorization caching; PostgreSQL `iam.require_actor` enforces RBAC. Total allowlist scope: `22` path patterns / `28` `(method, path)` pairs (`9`/`9` existing + `13`/`19` new).
- Frontend keeps the CSS `"Open Sans"` font stack (no `next/font/google`), `#032b91` / `#f6f8fb` / `#ecf2fb` design tokens, 1:1 `vi`/`en` i18n parity, and user-facing copy free of internal jargon (`PostgreSQL`, `BFF`, `SQLSTATE`, `JSONB`, `is_active`).
- Untracked `.superpowers/` brainstorm artifacts must never be staged or committed.

## Review Focus

1. **Concurrent parent deactivation vs. child create/reactivate/re-parent race:** Using two PostgreSQL connections synchronized via `pg_blocking_pids`, A locks parent `P` `FOR SHARE` and creates/reactivates/re-parents an active child while B attempts to deactivate `P`, and vice versa. Expected: separate lock-then-check statements ensure A-first → B returns `P1028`, B-first → A returns `P1027`, never both succeeding, with exact audit counts. *(Test: Task 5 `TestAcademicConcurrentDeactivateAndCreateChildIntegration`.)*
2. **Case-insensitive + whitespace-padded duplicate codes and `LIKE` wildcard search input:** Creating `" cntt "` when `"CNTT"` exists must return `409 P1026`; searching `q="100%_a\"` must match literally without wildcard expansion. *(Tests: Task 1 `$m2_1_academic$`, Task 5 `TestAcademicSearchWildcardsAndCaseInsensitiveUniqueIntegration`.)*
3. **Immutable `specializations.major_id`, omitted `specialization_id` on `PUT /students/:id`, and mismatched `specialization_id` vs. nonexistent FK IDs:** Sending `major_id` on `PUT /specializations/:id` returns `400 invalid_request`; omitting `specialization_id` on `PUT /students/:id` returns `400 invalid_request` without updating DB or writing audit (`null` clears); sending an existing `specialization_id` from a different `major_id` returns `409 P1029` (not `404`), while a nonexistent `cohort_id`/`major_id` returns `404`. *(Tests: Task 1 `$m2_1_academic$`, Task 4 `TestSpecializationUpdateRejectsMajorID` + `TestStudentUpdateRequiresSpecializationKey`, Task 5 `TestAcademicValidationAndErrorCodesIntegration`.)*
4. **Inactive student mid-flow with `request_id` recovery, stale open tabs, and locked `iam.users` badge semantics:** Deactivated student submitting valid `POST /registrations` (register/switch, gets `turn_no`) or `/registrations/cancel` (no `turn_no`) with distinct UUIDs gets `409 P1025` persisted (`GET /registrations/requests/:requestId` returns HTTP `200` with `http_status: 409`); pre-deactivate success UUID and post-reactivate `P1025` UUID replay verbatim; `P1020`/`P1018` precedence holds; `P1024` rejects reused UUID with changed payload; open `/registration` tab refreshes `queryKeys.me` on focus & on `P1025` and disables confirm inside an open cancel `AlertDialog`; school `cancel_underfilled` still releases the seat; linked-but-locked `iam.users` row returns `has_account: true, linked_user_is_active: false`. *(Tests: Task 1 `$m2_1_academic$`, Task 5 `TestInactiveStudentRegistrationBlockedIntegration`, Task 7 `registration-flow.test.tsx`, Task 8 `academic-workspace.test.tsx`, Task 9 `academic.spec.ts`.)*
5. **No-op `PUT`, out-of-range empty page, and BFF path/query smuggling on `/api/v1/admin/academic/*`:** Re-saving identical fields appends zero rows to `audit.academic_changes`; `?page=99` returns `{"items":[],"page":99,"page_size":20,"total":<actual>}` with nullable scan safety; BFF rejects `/admin/academic/students/0`, `DELETE /admin/academic/faculties/1`, missing CSRF on mutations, and strips unallowlisted `GET` query keys like `student_id`. *(Tests: Task 1 `$m2_1_academic$`, Task 3 `TestAcademicDAOReadEmptyPagesAllSevenTypes`, Task 5 `TestAcademicAuditNoOpAndEmptyPageIntegration`, Task 6 `bff.test.ts` + `properties.test.ts`.)*

---

## File Map

**Create:**
- `db/migrations/00011_academic_management.sql` — `is_active` columns, normalized unique indexes, `academic.read`/`academic.manage`, `audit.academic_changes` + `audit.record_academic_change`, updated `registration.decide_section`, `registration.cancel_enrollment`, `api.me`, and 19 new `api.*` functions + clean `Down`.
- `db/queries/academic.sql` — 12 `sqlc` queries wrapping the write `api.*` functions.
- `internal/entity/academic.go` — distinct IDs (`FacultyID`, `MajorID`, `SpecializationID`, `CohortID`, `LecturerID`), entity/filter/page structs, and `AcademicAuditEntry`.
- `internal/dao/academic_dao.go` + `internal/dao/academic_dao_test.go` — `AcademicDAO` (7 retried reads via `DBTX`, 12 non-retried writes via `Querier`, SQLSTATE mapping).
- `internal/academic/service.go` + `internal/academic/handler.go` + `internal/academic/academic_test.go` — validation, strict-JSON DTOs, `RegisterRoutes`.
- `internal/server/academic_integration_test.go` — `//go:build integration` CRUD, RBAC, audit, concurrency race, and `P1025` `request_id` tests.
- `web/src/types/academic.ts` — TypeScript interfaces for the 6 entities, filters, requests, and audit logs.
- `web/src/lib/api/academic-client.ts` — typed browser API client functions targeting `/api/v1/admin/academic/*`.
- `web/src/lib/query/academic-options.ts` — TanStack Query hooks (`useAcademic*`, mutations with targeted invalidation, no write retry).
- `web/src/locales/vi/academic.json` + `web/src/locales/en/academic.json` — full `vi`/`en` academic UI & audit field labels.
- `web/src/app/(admin)/admin/academic/page.tsx` — SSR-guarded admin page (`401` → `/login`, missing `academic.read` → `/registration`).
- `web/src/features/academic/` — `academic-workspace.tsx`, `academic-sidebar.tsx`, `academic-filters.tsx`, `academic-table.tsx`, `academic-drawer.tsx`, `academic-form.tsx`, `academic-audit-view.tsx`, `academic-audit-diff.tsx`.
- `web/src/features/__tests__/academic-workspace.test.tsx` — Vitest/RTL tests for Layout A, specialization lock, major change warning, `AlertDialog`, `P1026`–`P1029`, locked account badge, and audit diff labels.
- `web/e2e/academic.spec.ts` — Playwright E2E flow covering admin login redirect, 6-entity CRUD, audit log diff, and student deactivation blocking `/registration` + `409 P1025`.

**Modify:**
- `db/tests/03_kiem_thu.sql` — update `$domains$` (`18` → `37` functions, add `'audit.academic_changes'`, `37 bảng, 37 hàm API` notice), update `$m1_api$` `api.me` expectation, and add `$m2_1_academic$` before the final `ROLLBACK`.
- `db/sqlc/00_api_contract.sql` + generated `internal/database/*` (`make sqlc`).
- `internal/database/contract_integration_test.go` — update `pg_proc` (`18` → `37`), sqlc stub count (`9` → `21`), and `expectedAllProcs` (`+19` signatures, `api.me` 10 columns, bidirectional check).
- `internal/database/pool_integration_test.go` — assert exact signature privilege sets for `reg_auth` (`2`), `reg_app` (`35`), `PUBLIC` (`0`, incl. `audit.record_academic_change`).
- `internal/entity/iam.go`, `internal/dao/iam_dao.go` (`meQuery` SELECT + Scan), `internal/handler/iam.go`, `internal/handler/iam_test.go` — expose `student_is_active` on `GET /api/v1/me`.
- `internal/router/router.go`, `internal/router/router_test.go`, `internal/server/server.go`, `internal/server/api_integration_test.go` — wire `academic.Handler` and assert `student_is_active` (`true`, `false`, `null`).
- `web/src/types/api.ts`, `web/src/lib/api/bff-allowlist.ts`, `web/src/lib/query/keys.ts`, `web/src/lib/query/options.ts` (`useMeQuery` `refetchOnWindowFocus: true` + `P1025` invalidation), `web/src/lib/i18n/translator.ts`.
- `web/src/locales/{vi,en}/{errors,registration,common}.json`.
- `web/src/lib/auth/server-session.ts`, `web/src/app/page.tsx`, `web/src/app/(auth)/login/page.tsx`, `web/src/app/(student)/registration/page.tsx`, `web/src/features/auth/login-form.tsx`, `web/src/components/layout/app-header.tsx`.
- `web/src/features/registration/registration-workspace.tsx`, `web/src/features/offerings/section-picker.tsx`, `web/src/features/enrollments/enrollment-list.tsx` (disable `AlertDialog` confirm button when `studentInactive`).
- `web/src/lib/__tests__/bff.test.ts`, `web/src/lib/__tests__/properties.test.ts`, `web/src/lib/i18n/__tests__/i18n.test.ts`, `web/src/features/__tests__/registration-flow.test.tsx`, `web/src/features/__tests__/properties.test.tsx` (update `MeResponse` fixtures with `student_is_active`).
- `scripts/run_web_e2e.sh` — pass `GO_URL="http://127.0.0.1:${E2E_API_PORT}"` into the Playwright E2E branch (matching `--bench`) so test setup calls Go admin APIs directly without exposing Go tokens to browser pages.
- Docs: `AGENTS.md`, `docs/runbook.md`, `docs/database.md`, `docs/api-contracts.md`, `docs/business-rules.md`, `docs/architecture.md`, `docs/ui.md`, `docs/roadmap-dang-ky-hoc-phan.md`, `web/AGENTS.md`.

---

### Task 1: Database Migration `00011_academic_management.sql` & SQL Verification

**Files:**
- Create: `db/migrations/00011_academic_management.sql` (generated via `make migrate-create name=academic_management`)
- Modify: `db/tests/03_kiem_thu.sql`

**Interfaces:**
- Produces PostgreSQL objects in schemas `academic`, `iam`, `audit`, `registration`, `api`:
  - `is_active boolean NOT NULL DEFAULT true` on `academic.{faculties,majors,specializations,cohorts,students,lecturers}`
  - Unique indexes: `faculties_code_normalized`, `majors_code_normalized`, `specializations_major_code_normalized`, `cohorts_code_normalized`, `students_code_normalized`, `lecturers_code_normalized`
  - Permissions `'academic.read'`, `'academic.manage'` granted to `'registrar'` and `'admin'`
  - Table `audit.academic_changes (id, entity_type, entity_id, action, actor_user_id, old_data, new_data, changed_at)` and internal helper `audit.record_academic_change(text, bigint, bigint, jsonb, jsonb) RETURNS void`
  - Replaced `registration.decide_section(bigint, bigint, bigint, bigint)` and `registration.cancel_enrollment(bigint, bigint)` checking `academic.students.is_active` → `P1025`
  - Replaced `api.me(bytea)` appending 10th column `student_is_active boolean`
  - 7 `STABLE` `api.*` read functions (`academic.read`, `bigint` IDs/counts, `smallint` `admission_year`, `timestamptz` `changed_at`; deterministic sort with `id` tie-breaker; `LEFT JOIN paged p ON true` nullable row columns on empty page):
    - `api.academic_faculties(bytea, text, boolean, integer, integer)` → `(id, code, name, is_active, active_major_count, active_lecturer_count, total_count)` (`code ASC, id ASC`)
    - `api.academic_majors(bytea, bigint, text, boolean, integer, integer)` → `(id, faculty_id, faculty_code, faculty_name, code, name, is_active, active_specialization_count, active_student_count, total_count)` (`code ASC, id ASC`)
    - `api.academic_specializations(bytea, bigint, text, boolean, integer, integer)` → `(id, major_id, major_code, major_name, faculty_id, code, name, is_active, active_student_count, total_count)` (`code ASC, id ASC`)
    - `api.academic_cohorts(bytea, text, boolean, integer, integer)` → `(id, code, admission_year, is_active, active_student_count, total_count)` (`code ASC, id ASC`)
    - `api.academic_students(bytea, bigint, bigint, bigint, text, boolean, integer, integer)` → `(id, student_code, full_name, cohort_id, cohort_code, major_id, major_code, major_name, specialization_id, specialization_code, specialization_name, is_active, has_account, linked_username, linked_user_is_active, total_count)` (`student_code ASC, id ASC`)
    - `api.academic_lecturers(bytea, bigint, text, boolean, integer, integer)` → `(id, lecturer_code, full_name, faculty_id, faculty_code, faculty_name, is_active, has_account, linked_username, linked_user_is_active, total_count)` (`lecturer_code ASC, id ASC`)
    - `api.academic_audit_logs(bytea, text, bigint, text, integer, integer)` → `(id, entity_type, entity_id, entity_code, entity_name, action, actor_user_id, actor_username, old_data, new_data, old_labels, new_labels, changed_at, total_count)` (`id DESC`)
  - 12 `api.*` write functions (`academic.manage`):
    - `api.create_faculty(bytea, text, text) RETURNS bigint`
    - `api.update_faculty(bytea, bigint, text, text, boolean) RETURNS void`
    - `api.create_major(bytea, bigint, text, text) RETURNS bigint`
    - `api.update_major(bytea, bigint, bigint, text, text, boolean) RETURNS void`
    - `api.create_specialization(bytea, bigint, text, text) RETURNS bigint`
    - `api.update_specialization(bytea, bigint, text, text, boolean) RETURNS void` *(no `p_major_id`)*
    - `api.create_cohort(bytea, text, smallint) RETURNS bigint`
    - `api.update_cohort(bytea, bigint, text, smallint, boolean) RETURNS void`
    - `api.create_student(bytea, text, text, bigint, bigint, bigint) RETURNS bigint`
    - `api.update_student(bytea, bigint, text, text, bigint, bigint, bigint, boolean) RETURNS void`
    - `api.create_lecturer(bytea, text, text, bigint) RETURNS bigint`
    - `api.update_lecturer(bytea, bigint, text, text, bigint, boolean) RETURNS void`

- [ ] **Step 1: Scaffold migration file via `make migrate-create`**

Run: `make migrate-create name=academic_management`
Expected: creates `db/migrations/<timestamp>_academic_management.sql`; rename to `db/migrations/00011_academic_management.sql` to follow the repository's `00001`–`00010` numbering convention.

- [ ] **Step 2: Write failing SQL assertions in `db/tests/03_kiem_thu.sql`**

Update `$domains$` (`18` → `37` functions, add `'audit.academic_changes'` to table array, update notice to `37 bảng, 37 hàm API`), update `$m1_api$` `api.me` expectation if asserted, and append `DO $m2_1_academic$ ... END $m2_1_academic$;` **before** the final `ROLLBACK;` at the end of `03_kiem_thu.sql` asserting:
- `student` gets `42501` calling `api.academic_faculties` and `api.create_faculty`; both `registrar` and `admin` succeed; `student` retains no `academic.*` permission, `registrar` has no `users.manage`, `admin` has no `section.cancel`.
- Creating `" cntt "` when `"CNTT"` exists raises `P1026`; searching `q = '100%_a\'` matches only literal row.
- Creating a child under an inactive parent or reactivating (`false -> true`) under an inactive parent raises `P1027`; editing name/code of an already-active child sitting under a manually deactivated parent succeeds.
- Deactivating a parent (`faculty`, `major`, `specialization`, `cohort`) that has an active child raises `P1028`; after deactivating the child, deactivating the parent succeeds.
- `api.create_student`/`api.update_student` with an existing `specialization_id` from another `major_id` raises `P1029`; missing `major_id`/`cohort_id`/`id` raises `P0002`.
- `api.update_specialization` signature has 5 args (no `p_major_id`) and preserves original `major_id`.
- `audit.academic_changes` records `'create'`, `'update'`, `'deactivate'`, `'activate'` with `actor_user_id` and canonical IDs in `old_data`/`new_data`; no-op update adds 0 rows; `api.academic_audit_logs` returns resolved `entity_code`, `entity_name`, `old_labels`, `new_labels` (and reflects a parent's renamed label on subsequent read), ordered `id DESC`, empty page returns `id IS NULL` with accurate `total_count`; invalid `p_entity_type` or `p_action` raises `22004`.
- `api.academic_students` / `api.academic_lecturers` return `has_account = true, linked_user_is_active = false` when linked to a locked `iam.users` row.
- `api.me` returns `student_is_active = true` (active student), `false` (deactivated student), and `NULL` (unlinked staff).
- `students.is_active = false` causes `registration.request_section` receipt `accepted = false, result_code = 'P1025'` and `registration.cancel_enrollment` `P1025` (plus `api.request_section`/`api.cancel_enrollment` with `request_id` persist `P1025` in `audit.client_request_outcomes`), while `registration.cancel_underfilled_section` still cancels the inactive student's enrollment and releases seats.
- Verify pre-upgrade duplicate check query detects case/whitespace duplicates on `00010` data (`23505` on index creation until cleaned) and verify `api.me` `EXECUTE` privileges for `reg_app` (and revoked from `reg_auth`/`PUBLIC`) both after `Down` and after re-running `Up`.

- [ ] **Step 3: Run `make test-sql` to confirm failure**

Run: `make db-test-reset && make test-sql`
Expected: FAIL because `00011` objects do not exist yet.

- [ ] **Step 4: Implement `db/migrations/00011_academic_management.sql`**

Follow the exact schema, `P1025`–`P1029` error codes, `audit.record_academic_change`, top-down lock order (`faculties` → `majors` → `specializations` → `cohorts` → `students`/`lecturers`), **two-statement `READ COMMITTED` lock-then-check rule** (lock parent row `FOR UPDATE OF <alias>` into `v_old`, then run a separate `IF EXISTS (...)` statement for active children), `LEFT JOIN paged p ON true` post-pagination counts/labels (matching `00009`), and `REVOKE ... FROM PUBLIC` / `GRANT ... TO reg_app` strictly for the 19 new functions + replaced `api.me` (never granting `reg_auth` or `PUBLIC`). Wrap `CREATE FUNCTION` blocks in `-- +goose StatementBegin` / `-- +goose StatementEnd`. Implement `-- +goose Down` deleting `iam.role_permissions` rows before `iam.permissions` rows, dropping all 19 new functions, `audit.record_academic_change`, `audit.academic_changes`, new indexes/columns, and restoring `api.me` verbatim from `00007` (with `REVOKE ... FROM PUBLIC`, `GRANT ... TO reg_app`) plus `registration.decide_section` and `registration.cancel_enrollment` verbatim from `00004`.

- [ ] **Step 5: Run migration reset, roundtrip, and SQL suite**

Run: `make db-test-reset && make db-test-roundtrip && make test-sql`
Expected: PASS (0 errors; roundtrip cleanly migrates `up`, `down-to 0`, and `up`).

- [ ] **Step 6: Commit**

```bash
git add db/migrations/00011_academic_management.sql db/tests/03_kiem_thu.sql
git commit -m "feat(db): add M2.1 academic management schema, audit trail, and P1025 guard"
```

---

### Task 2: `sqlc` Contract, `internal/entity/academic.go`, and `api.me` `student_is_active`

**Files:**
- Modify: `db/sqlc/00_api_contract.sql`
- Create: `db/queries/academic.sql`
- Regenerate: `internal/database/*` (via `make sqlc`)
- Modify: `internal/database/contract_integration_test.go` (`pg_proc` `18` → `37`, sqlc stub `9` → `21`, `expectedAllProcs` `+19` & 10-col `api.me`)
- Modify: `internal/database/pool_integration_test.go` (exact privilege sets for `reg_auth`, `reg_app`, `PUBLIC`)
- Create: `internal/entity/academic.go`
- Modify: `internal/entity/iam.go`, `internal/dao/iam_dao.go`, `internal/handler/iam.go`, `internal/handler/iam_test.go`

**Interfaces:**
- Produces `entity` types: `FacultyID`, `MajorID`, `SpecializationID`, `CohortID`, `LecturerID`; `AcademicPage[T]`; `Faculty`, `Major`, `Specialization`, `Cohort`, `StudentRecord`, `LecturerRecord`, `AcademicAuditEntry`; filter structs (`FacultyFilter`, `MajorFilter`, `SpecializationFilter`, `CohortFilter`, `StudentFilter`, `LecturerFilter`, `AcademicAuditFilter`); write input structs (`CreateFacultyInput`, `UpdateFacultyInput`, `CreateMajorInput`, `UpdateMajorInput`, `CreateSpecializationInput`, `UpdateSpecializationInput`, `CreateCohortInput`, `UpdateCohortInput`, `CreateStudentInput`, `UpdateStudentInput`, `CreateLecturerInput`, `UpdateLecturerInput`).
- Updates `entity.ActorProfile` with `StudentIsActive *bool` and `GET /api/v1/me` response (`meResponse`) with `StudentIsActive *bool `json:"student_is_active"``.
- Produces `database.Querier` methods generated from `db/queries/academic.sql`: `CreateFaculty`, `UpdateFaculty`, `CreateMajor`, `UpdateMajor`, `CreateSpecialization`, `UpdateSpecialization`, `CreateCohort`, `UpdateCohort`, `CreateStudent`, `UpdateStudent`, `CreateLecturer`, `UpdateLecturer`.

- [ ] **Step 1: Update `internal/handler/iam_test.go` to assert `student_is_active` on `/api/v1/me`**

In `TestMe`, add the 10th scan column (`*bool`) in both subtests: active student returns `"student_is_active":true`, add a deactivated student subtest returning `"student_is_active":false`, and unlinked staff returns `"student_is_active":null`.

- [ ] **Step 2: Run `go test ./internal/handler/... -run TestMe` to confirm failure**

Run: `go test -v ./internal/handler/... -run TestMe`
Expected: FAIL (missing `student_is_active` / scan mismatch).

- [ ] **Step 3: Add 12 write functions to `db/sqlc/00_api_contract.sql`, write `db/queries/academic.sql`, run `make sqlc`, and update `contract_integration_test.go` + `pool_integration_test.go`**

Declare the 12 scalar/void `api.*` write stubs matching `00011` exactly in `db/sqlc/00_api_contract.sql`, add corresponding `-- name: ... :one` / `:exec` queries in `db/queries/academic.sql` (using `sqlc.narg(specialization_id)::bigint` for both `CreateStudent` and `UpdateStudent`, matching `db/queries/api.sql:87`), and run `make sqlc`. In `internal/database/contract_integration_test.go`: update `len(procs) != 37`, update `len(contract.functions) != 21`, add all 19 new signatures to `expectedAllProcs` (`api.*` DBTX count = `16`), update `me` returnType to 10 columns appending `student_is_active boolean`, and assert bidirectional key equality (`len(procs) == len(expectedAllProcs)`). In `internal/database/pool_integration_test.go`, assert `reg_auth` can only call `login_material` & `open_session` (`42501` on `api.me` and all 19 academic functions), `reg_app` can call all 35 (`42501` on the 2 login functions), and `PUBLIC` has `0` `EXECUTE` grants (including `audit.record_academic_change`).

- [ ] **Step 4: Create `internal/entity/academic.go` and update `iam.go`, `iam_dao.go`, `handler/iam.go`**

Define the distinct ID types and domain structs in `internal/entity/academic.go` (stdlib only, `json.RawMessage` for `OldData`, `NewData`, `OldLabels`, `NewLabels` on `AcademicAuditEntry`). Add `StudentIsActive *bool` to `entity.ActorProfile`, append `student_is_active` to `meQuery` `SELECT` list AND scan the 10th column in `IAMDAO.Me` (`internal/dao/iam_dao.go`), and copy it into `meResponse` (`internal/handler/iam.go`, verifying key exists for `true`, `false`, and `null`).

- [ ] **Step 5: Run unit & database contract/pool tests on `TEST_DB`**

Run:
```bash
go test -race ./internal/handler/... ./internal/service/... ./internal/dao/...
TEST_OWNER_DSN="postgres://reg_owner:reg_owner@localhost:5432/course_registration_test?sslmode=disable" \
TEST_API_DSN="postgres://reg_app:reg_app@localhost:5432/course_registration_test?sslmode=disable" \
TEST_AUTH_DSN="postgres://reg_auth:reg_auth@localhost:5432/course_registration_test?sslmode=disable" \
go test -tags integration -count=1 ./internal/database/...
```
Expected: PASS (`TestMe`, `TestAPIContractMatchesMigrations` with 37 `api.*` / 21 `sqlc` / 16 `DBTX`, and `TestStoreIntegration` privilege sets).

- [ ] **Step 6: Commit**

```bash
git add db/sqlc/00_api_contract.sql db/queries/academic.sql internal/database/ internal/entity/ internal/dao/iam_dao.go internal/handler/iam.go internal/handler/iam_test.go
git commit -m "feat(api): add academic sqlc contract, entities, and student_is_active on /me"
```

---

### Task 3: `internal/dao/academic_dao.go`

**Files:**
- Create: `internal/dao/academic_dao.go`
- Test: `internal/dao/academic_dao_test.go`

**Interfaces:**
- Consumes: `database.Querier`, `database.DBTX`, `entity.*` from Task 2, `httpx.RetryOnSerializationConflict`, `middleware.SessionDigest`.
- Produces:
  - `NewAcademicDAO(queries database.Querier, db database.DBTX) *AcademicDAO`
  - 7 read methods (retried on `40001` ≤ 3): `ListFaculties`, `ListMajors`, `ListSpecializations`, `ListCohorts`, `ListStudents`, `ListLecturers`, `ListAuditLogs`
  - 12 write methods (**no** retry on `40001`): `CreateFaculty`, `UpdateFaculty`, `CreateMajor`, `UpdateMajor`, `CreateSpecialization`, `UpdateSpecialization`, `CreateCohort`, `UpdateCohort`, `CreateStudent`, `UpdateStudent`, `CreateLecturer`, `UpdateLecturer`

- [ ] **Step 1: Write failing unit tests in `internal/dao/academic_dao_test.go`**

Using fake `database.DBTX` and `database.Querier`:
- `TestAcademicDAOReadRetries40001`: `ListFaculties` retries twice on `40001` and succeeds on attempt 3.
- `TestAcademicDAOReadEmptyPagesAllSevenTypes`: table-driven across all 7 read methods returning a `LEFT JOIN` sentinel row with `id == nil` and non-zero `total_count`; asserts nullable scan succeeds without error, `Items` is a non-nil empty slice (`[]`), `Total` matches `total_count`, and SQL query includes the deterministic `ORDER BY ..., id` tie-breaker.
- `TestAcademicDAOWriteDoesNotRetry40001`: `CreateFaculty`, `UpdateStudent`, and `UpdateSpecialization` invoke the querier exactly once when `40001` is returned.
- `TestAcademicDAOWriteErrorMapping`: `P0002` and `23503` map to `httpx.ErrNotFound`; `23505` maps to `httpx.ErrConflict`; `22004` and `23514` map to `httpx.ErrInvalidRequest`; `P1025`–`P1029`, `42501`, `28000`, and `40001` pass through preserving `*pgconn.PgError`.
- `TestAcademicDAOStudentLinkedAccountNullability`: verifies `linked_username` and `linked_user_is_active` scan accurately when linked-active, linked-locked (`has_account: true, linked_user_is_active: false`), and unlinked (`has_account: false, nil, nil`).

- [ ] **Step 2: Run tests to confirm failure**

Run: `go test -v ./internal/dao/... -run TestAcademicDAO`
Expected: FAIL (`NewAcademicDAO` undefined).

- [ ] **Step 3: Implement `internal/dao/academic_dao.go`**

Match `internal/dao/scheduling_dao.go` and `internal/dao/iam_dao.go`: `academicReadMaxAttempts = 3`, explicit column SQL queries for the 7 `RETURNS TABLE(...)` functions, `convertPtr`/`copyPtr` helpers, and `mapAcademicWritePgError` for write paths.

- [ ] **Step 4: Run DAO tests**

Run: `go test -race -v ./internal/dao/...`
Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add internal/dao/academic_dao.go internal/dao/academic_dao_test.go
git commit -m "feat(dao): implement AcademicDAO with retry-safe reads and strict error mapping"
```

---

### Task 4: `internal/academic` Package, Router & Server Wiring

**Files:**
- Create: `internal/academic/service.go`
- Create: `internal/academic/handler.go`
- Test: `internal/academic/academic_test.go`
- Modify: `internal/router/router.go`, `internal/router/router_test.go`, `internal/server/server.go`

**Interfaces:**
- Consumes: `dao.AcademicDAO` (via consumer-side `academic.Store` interface), `entity.*`, `httpx.{DecodeStrictJSON,ParsePositiveID,WriteError,ErrInvalidRequest}`, `middleware.SessionDigestFromContext`.
- Produces:
  - `academic.NewService(store Store) *Service`
  - `academic.NewHandler(svc *Service) *Handler`
  - `academic.RegisterRoutes(authed *gin.RouterGroup, h *Handler)` registering all 19 `/api/v1/admin/academic/*` routes from spec Section 5.2
  - `router.Deps.Academic *academic.Handler` wired in `server.NewHandler`

- [ ] **Step 1: Write failing unit tests in `internal/academic/academic_test.go` and route assertions in `internal/router/router_test.go`**

Cover:
- `TestSpecializationUpdateRejectsMajorID`: `PUT /api/v1/admin/academic/specializations/1` with `{"major_id":2,"code":"AI","name":"AI","is_active":true}` returns `400 invalid_request`.
- `TestStudentUpdateRequiresSpecializationKey`: `PUT /api/v1/admin/academic/students/1` omitting `specialization_id` (e.g., updating only `full_name`) returns `400 invalid_request` without calling `store.UpdateStudent`; sending `"specialization_id": null` succeeds with `nil`; sending positive ID succeeds; sending `<= 0` or invalid JSON type returns `400`.
- `TestAcademicWriteRequiresExplicitIsActive`: omitting `is_active` or sending `"is_active": null` on `PUT` returns `400 invalid_request`.
- `TestAcademicValidationBounds`: blank trimmed `code`/`name`, `admission_year <= 0` or `> 32767`, `q` > 100 runes, `page <= 0`, `page_size` outside `[1, 100]`, `(page-1)*page_size > math.MaxInt32`, invalid `is_active` query value, invalid `entity_type`/`action` on `/audit-logs`, and ID `<= 0` all return `400 invalid_request`.
- `TestAcademicCreateAndUpdateHappyPaths`: `POST` returns `201 {"id": <int64>}` (`POST /students` defaults omitted `specialization_id` to `null` and `is_active` to `true`); `PUT` returns `204`; `GET` returns `{"items":[...],"page":...,"page_size":...,"total":...}` with empty slices serialized as `[]`.
- `router_test.go`: asserts all 19 `/api/v1/admin/academic/*` routes require `BearerAuth` (`401` without token) and reject disallowed methods (`405`).

- [ ] **Step 2: Run tests to confirm failure**

Run: `go test -v ./internal/academic/... ./internal/router/...`
Expected: FAIL (`internal/academic` package missing).

- [ ] **Step 3: Implement `internal/academic/service.go`, `internal/academic/handler.go`, and wire `router.go` + `server.go`**

Keep DTO structs unexported, trim strings in service, cap search query at 100 runes (consistent with `scheduling_service.go`), validate `entity_type` ∈ `{faculty, major, specialization, cohort, student, lecturer}` and `action` ∈ `{create, update, activate, deactivate}`, guard nil `deps.Academic` safely in `router.go` only if existing router tests construct `Deps{}` without it (matching existing handler pattern). Wire `academicDAO := dao.NewAcademicDAO(appStore.Queries(), appStore.DB())` in `server.NewHandler`.

- [ ] **Step 4: Run Go unit tests & static check**

Run: `go test -race ./internal/academic/... ./internal/router/... && make check`
Expected: PASS (`fmt-check`, `vet`, `docs-check`, `test-race`, `test-compile-all`, `build`).

- [ ] **Step 5: Commit**

```bash
git add internal/academic/ internal/router/router.go internal/router/router_test.go internal/server/server.go
git commit -m "feat(api): expose /api/v1/admin/academic endpoints and wire router"
```

---

### Task 5: Go Integration & Concurrency Tests (`TEST_DB`)

**Files:**
- Create: `internal/server/academic_integration_test.go` (`//go:build integration`)
- Modify: `internal/server/api_integration_test.go` (assert `student_is_active` on `/api/v1/me`)

**Interfaces:**
- Consumes: `server.NewHandler` wired to isolated `TEST_API_DSN` / `TEST_AUTH_DSN` / `TEST_OWNER_DSN`.
- Verifies every DB/API invariant end-to-end over real HTTP + PostgreSQL 19.

- [ ] **Step 1: Update `api_integration_test.go` for `student_is_active` and write `internal/server/academic_integration_test.go`**

Include integration tests (all self-contained fixtures cleaned up or rolled back inside `TEST_DB`):
- `TestAcademicRBACEqualityAndIsolation`: `student` receives `403` on academic reads/writes; both `registrar` and `admin` succeed on full CRUD for all 6 entities and `/audit-logs`.
- `TestAcademicValidationAndErrorCodesIntegration`: duplicate normalized code (`" cntt "` vs `"CNTT"`) → `409 P1026`; inactive parent → `409 P1027`; active child blocking deactivate → `409 P1028`; mismatched `specialization_id`/`major_id` → `409 P1029`; missing parent/target ID → `404 not_found`; `PUT /specializations/:id` with `major_id` → `400 invalid_request`; `GET /students` and `GET /lecturers` with locked `iam.users` row return `has_account: true, linked_user_is_active: false`.
- `TestAcademicSearchWildcardsAndEmptyPageIntegration`: `q="100%_a\"` matches only literal row; `?page=99` returns `items: []`, `total: <actual>`.
- `TestAcademicAuditNoOpAndLabelsIntegration`: create → update → no-op update (0 extra rows) → `PUT /students/:id` omitting `specialization_id` (`400`, 0 extra rows) → deactivate → activate → rename parent faculty; verify `actor_username`, `old_data`/`new_data`, `entity_code`, `entity_name`, `old_labels`, `new_labels` (reflecting current parent name).
- `TestAcademicStudentMajorOrCohortChangeCreditLimitIntegration`: student holding `21/21` credits changes `major_id` (and test `cohort_id`) to a rule yielding `18` (`21/18`); verify existing enrollment stays active, new registration returns `P1009`, valid section/lab switch returns `00000` preserving original `is_free_elective`.
- `TestAcademicConcurrentDeactivateAndCreateChildIntegration`: two PostgreSQL connections + observer checking `pg_blocking_pids` (with bounded timeout): (a) A holds `FOR SHARE` creating/reactivating/re-parenting active child, B attempts deactivate parent → release A → B returns `P1028`; (b) B holds `FOR UPDATE` deactivating parent → release B → A returns `P1027`; (c) deactivate student racing with register/switch/cancel follows lock acquisition order with exact audit counts and zero active children under inactive parents.
- `TestInactiveStudentRegistrationBlockedIntegration`: using valid section/active enrollment and distinct UUIDs per action: verify `GET /api/v1/me` returns `student_is_active: false`; valid register and switch return HTTP `409` receipt `P1025` (each with unique `turn_no`); valid cancel returns HTTP `409` `P1025` (no `turn_no`); `GET /api/v1/registrations/requests/:requestId` returns HTTP `200` with `found=true, status=rejected, http_status=409` for all three; pre-deactivate success UUID replays old success + `turn_no`; post-reactivate replay of old `P1025` UUID still returns `P1025`; reused UUID with changed payload returns `P1024`; nonexistent section returns `P1020` and invalid cancel ID returns `P1018` even while inactive; re-activating allows register with a **new** UUID; `POST /api/v1/registrar/cancel-section` still cancels the inactive student's enrollment; `audit.enrollment_count_mismatches` = `0`.

- [ ] **Step 2: Run full integration gate against `TEST_DB`**

Run: `make test-integration`
Expected: PASS (all existing + new integration tests green, including `TestAPIContractMatchesMigrations`).

- [ ] **Step 3: Commit**

```bash
git add internal/server/academic_integration_test.go internal/server/api_integration_test.go
git commit -m "test(integration): verify M2.1 academic RBAC, audit, race safety, and P1025 recovery"
```

---

### Task 6: Web Types, BFF Allowlist, Academic API Client, Query Hooks & i18n

**Files:**
- Modify: `web/src/types/api.ts` (add `student_is_active: boolean | null` to `MeResponse`)
- Create: `web/src/types/academic.ts`
- Modify: `web/src/lib/api/bff-allowlist.ts`
- Create: `web/src/lib/api/academic-client.ts`
- Modify: `web/src/lib/query/keys.ts`
- Create: `web/src/lib/query/academic-options.ts`
- Create: `web/src/locales/vi/academic.json`, `web/src/locales/en/academic.json`
- Modify: `web/src/locales/{vi,en}/{errors,registration,common}.json`, `web/src/lib/i18n/translator.ts`
- Modify: `web/src/lib/__tests__/bff.test.ts`, `web/src/lib/__tests__/properties.test.ts`, `web/src/lib/i18n/__tests__/i18n.test.ts`
- Modify: `web/src/features/__tests__/registration-flow.test.tsx`, `web/src/features/__tests__/properties.test.tsx` (add `student_is_active: true` to `MeResponse` fixtures so `typecheck` passes in this task)

**Interfaces:**
- Produces:
  - `resolveUpstreamTarget` allowing the 9 student path patterns (`9` pairs) + 13 `/api/v1/admin/academic/*` path patterns (`19` pairs: `7 GET`, `6 POST`, `6 PUT`) = `22` path patterns / `28` `(method, path)` pairs:
    - `GET`/`POST` `admin/academic/faculties` (`GET` query: `q`, `is_active`, `page`, `page_size`) & `PUT` `admin/academic/faculties/:id`
    - `GET`/`POST` `admin/academic/majors` (`GET` query: `faculty_id`, `q`, `is_active`, `page`, `page_size`) & `PUT` `admin/academic/majors/:id`
    - `GET`/`POST` `admin/academic/specializations` (`GET` query: `major_id`, `q`, `is_active`, `page`, `page_size`) & `PUT` `admin/academic/specializations/:id`
    - `GET`/`POST` `admin/academic/cohorts` (`GET` query: `q`, `is_active`, `page`, `page_size`) & `PUT` `admin/academic/cohorts/:id`
    - `GET`/`POST` `admin/academic/students` (`GET` query: `cohort_id`, `major_id`, `specialization_id`, `q`, `is_active`, `page`, `page_size`) & `PUT` `admin/academic/students/:id`
    - `GET`/`POST` `admin/academic/lecturers` (`GET` query: `faculty_id`, `q`, `is_active`, `page`, `page_size`) & `PUT` `admin/academic/lecturers/:id`
    - `GET` `admin/academic/audit-logs` (`GET` query: `entity_type`, `entity_id`, `action`, `page`, `page_size`)
  - `academicClient` (`createAcademicClient` / `useAcademicClient`) sending `X-CSRF-Protection: 1` on `POST`/`PUT` and reusing `ApiClientError` / `onUnauthorized` semantics.
  - `academicKeys` in `keys.ts` and TanStack Query hooks in `academic-options.ts` (`retry: false` on all mutations, invalidating affected list + parent/child counts + audit queries on success).

- [ ] **Step 1: Update `bff.test.ts`, `properties.test.ts`, and `i18n.test.ts` with failing tests**

Table-driven test covering all **19 new academic operations** (`7 GET`, `6 POST`, `6 PUT`) with positive integer IDs and filtered `GET` query params; reject `DELETE`, wrong methods (`405`), ID `0`/`abc` (`400`), missing CSRF header on mutations (`403`), unauthenticated requests (`401`); strip unallowlisted `GET` query keys (e.g., `student_id`, `role`) and omit query forwarding on mutations; reject path traversal; assert `vi`/`en` parity for `academic` namespace + `P1025`–`P1029` + `registration.inactiveStudentProfile` (with no forbidden technical jargon).

- [ ] **Step 2: Run Vitest on those 3 files to confirm failure**

Run: `pnpm --dir web test -- src/lib/__tests__/bff.test.ts src/lib/__tests__/properties.test.ts src/lib/i18n/__tests__/i18n.test.ts`
Expected: FAIL.

- [ ] **Step 3: Implement types, BFF allowlist, `academic-client.ts`, `keys.ts`, `academic-options.ts`, `vi`/`en` locale files, and update `MeResponse` fixtures**

Register `academic` namespace in `web/src/lib/i18n/translator.ts`. Add `P1025`–`P1029` to `errors.json` (`vi` and `en`), `inactiveStudentProfile` notice to `registration.json`, nav switch labels to `common.json`, and all entity/filter/form/status/audit labels to `academic.json`. Update `baseMe` in `registration-flow.test.tsx` and `testMe` in `properties.test.tsx` with `student_is_active: true`. Keep `academic-client.ts` sending relative `/api/v1/admin/academic/*` calls with `X-CSRF-Protection: 1` on mutations, preserving `15s` read / `28s`-compatible mutation timeouts and clearing cache on `401`.

- [ ] **Step 4: Run Vitest + TypeScript check**

Run: `pnpm --dir web typecheck && pnpm --dir web test -- src/lib/__tests__/bff.test.ts src/lib/__tests__/properties.test.ts src/lib/i18n/__tests__/i18n.test.ts`
Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add web/src/types/ web/src/lib/api/ web/src/lib/query/ web/src/lib/i18n/ web/src/locales/ web/src/lib/__tests__/ web/src/features/__tests__/registration-flow.test.tsx web/src/features/__tests__/properties.test.tsx
git commit -m "feat(web): add academic BFF allowlist, typed client, query hooks, and i18n"
```

---

### Task 7: Role-Based Auth Redirects, `AppHeader` Navigation & `/registration` Inactive Guard

**Files:**
- Modify: `web/src/lib/auth/server-session.ts` (add `fetchServerMe` returning `{ status, me }`)
- Modify: `web/src/lib/query/options.ts` (`useMeQuery` sets `refetchOnWindowFocus: true`; invalidate `queryKeys.me` on `P1025` via receipt, cancel error, and `request_id` status recovery)
- Modify: `web/src/app/page.tsx`, `web/src/app/(auth)/login/page.tsx`, `web/src/app/(student)/registration/page.tsx`
- Modify: `web/src/features/auth/login-form.tsx`, `web/src/components/layout/app-header.tsx`
- Modify: `web/src/features/registration/registration-workspace.tsx`, `web/src/features/offerings/section-picker.tsx`, `web/src/features/enrollments/enrollment-list.tsx`
- Modify: `web/src/features/__tests__/registration-flow.test.tsx`

**Interfaces:**
- Consumes: `MeResponse.student_is_active` and `MeResponse.permissions` from Task 6; `client.getMe()`.
- Produces: `resolvePostLoginPath(me: MeResponse): "/admin/academic" | "/registration"` — returns `"/registration"` when `me.student_id !== null && me.permissions.includes("enrollment.read")`; otherwise returns `"/admin/academic"` when `me.permissions.includes("academic.read")`; otherwise `"/registration"`.
- Updates `SectionPicker` and `EnrollmentList` with optional prop `studentInactive?: boolean` (disables register/switch/cancel buttons AND the confirm button inside an already-open cancel `AlertDialog` when `true`).

- [ ] **Step 1: Add failing tests in `web/src/features/__tests__/registration-flow.test.tsx`**

Cover:
- When `me.student_is_active === false`, `RegistrationWorkspace` renders `registration.inactiveStudentProfile` alert banner (with manual refresh action) and disables `SectionPicker` submit buttons, `EnrollmentList` cancel/switch buttons, and the confirm button inside an already-open cancel `AlertDialog`.
- When receiving `P1025` directly (registration/switch receipt or cancel error) OR via `request_id` status recovery, `queryKeys.me` is invalidated and UI lock follows the refreshed `me.student_is_active` (not stuck locked if a replayed old UUID returns `P1025` after reactivation).
- `LoginForm` calls `client.getMe()`: staff (`academic.read`, `student_id: null`) → `/admin/academic`; account with `academic.read` + `student_id` but missing `enrollment.read` → `/admin/academic`; dual-role student+staff (`academic.read`, `student_id`, `enrollment.read`) → `/registration` with `AppHeader` link to `/admin/academic`; student → `/registration`.

- [ ] **Step 2: Run test to confirm failure**

Run: `pnpm --dir web test -- src/features/__tests__/registration-flow.test.tsx`
Expected: FAIL.

- [ ] **Step 3: Implement SSR `fetchServerMe`, `resolvePostLoginPath`, `useMeQuery` focus/P1025 refresh, `AppHeader` nav links, and `studentInactive` guard**

Keep `registration/page.tsx` resilient on transient network errors, redirecting to `/login` only on missing cookie or `401`/`403`. In `AppHeader`, show `/admin/academic` when `me.permissions.includes("academic.read")` and `/registration` when `me.student_id !== null && me.permissions.includes("enrollment.read")`. Pass `studentInactive={meQuery.data?.student_is_active === false}` to both `SectionPicker` and `EnrollmentList`.

- [ ] **Step 4: Run Vitest registration flow & property tests**

Run: `pnpm --dir web test -- src/features/__tests__/registration-flow.test.tsx src/features/__tests__/properties.test.tsx`
Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add web/src/lib/auth/server-session.ts web/src/lib/query/options.ts web/src/app/page.tsx "web/src/app/(auth)/login/page.tsx" "web/src/app/(student)/registration/page.tsx" web/src/features/auth/login-form.tsx web/src/components/layout/app-header.tsx web/src/features/registration/registration-workspace.tsx web/src/features/offerings/section-picker.tsx web/src/features/enrollments/enrollment-list.tsx web/src/features/__tests__/registration-flow.test.tsx
git commit -m "feat(web): route by permissions and keep student_is_active synced on /registration"
```

---

### Task 8: Admin Academic Workspace UI (`(admin)/admin/academic`, Layout A)

**Files:**
- Create: `web/src/app/(admin)/admin/academic/page.tsx`
- Create: `web/src/features/academic/academic-workspace.tsx`
- Create: `web/src/features/academic/academic-sidebar.tsx`
- Create: `web/src/features/academic/academic-filters.tsx`
- Create: `web/src/features/academic/academic-table.tsx`
- Create: `web/src/features/academic/academic-drawer.tsx`
- Create: `web/src/features/academic/academic-form.tsx`
- Create: `web/src/features/academic/academic-audit-view.tsx`
- Create: `web/src/features/academic/academic-audit-diff.tsx`
- Test: `web/src/features/__tests__/academic-workspace.test.tsx`

**Interfaces:**
- Consumes: `academic-client.ts`, `academic-options.ts`, `academic.ts`, `useMeQuery`, `AppHeader`, `AppFooter`, UI primitives (`Button`, `Input`, `Badge`, `Select`, `AlertDialog`).
- Produces: SSR-guarded `/admin/academic` route synced with URL query params (`?tab=faculties|majors|specializations|cohorts|students|lecturers|audit&q=&is_active=&faculty_id=&major_id=&specialization_id=&cohort_id=&entity_type=&action=&page=`).

- [ ] **Step 1: Write failing component/flow tests in `web/src/features/__tests__/academic-workspace.test.tsx`**

Verify:
- Switching sidebar items updates URL `?tab=` and loads the matching list (`page_size=20`).
- Debounced search (`300ms`) preserves `?page=2` on initial mount (same `searchParamsRef` pattern as `OfferingList`).
- Editing a `specialization` shows `Ngành` read-only and omits `major_id` from the `PUT` payload.
- Editing a `student` and changing `Ngành` clears incompatible `Chuyên ngành`; changing `Ngành` or `Khóa tuyển sinh` displays the amber warning noting credit-limit changes, new free-elective evaluation, and kept active enrollments.
- Clicking Deactivate opens Radix `AlertDialog` (mentioning blocked registration/switch/cancel for students); DB `P1028` error renders the translated conflict alert without closing the drawer; `P1026`, `P1027`, `P1029` display localized errors.
- Student/lecturer rows with `has_account: true, linked_user_is_active: false` render the locked account badge (`Đã liên kết (đã khóa): <username>`).
- Audit view & drawer Audit tab render `entity_code — entity_name`, `actor_username`, readable `old_labels`/`new_labels` diffs labeled as **current names** (no raw IDs or raw JSON), and successful mutations invalidate dependent parent/child list queries (child counts & renamed parent labels).

- [ ] **Step 2: Run Vitest to confirm failure**

Run: `pnpm --dir web test -- src/features/__tests__/academic-workspace.test.tsx`
Expected: FAIL (module not found).

- [ ] **Step 3: Implement `/admin/academic/page.tsx` and `web/src/features/academic/*`**

Follow Layout A from the approved mockup (`AppHeader` + `#ecf2fb` left sidebar + `#f6f8fb` table area + right slide-over drawer keeping table visible + `AppFooter`). In edit forms, preload parent selectors with `page_size=100` (`is_active=true`) while preserving the currently assigned parent option even if inactive, and include a load-more or server-search trigger (`q`, `page`) when `total > loaded.length` so items past 100 remain assignable. Use `AlertDialog` on deactivation (`true -> false`), support direct reactivation (`false -> true`), and keep every label inside `academic.json` (`vi`/`en`).

- [ ] **Step 4: Run `make web-check`**

Run: `make web-check`
Expected: PASS (`lint`, `typecheck`, all Vitest suites, `next build`).

- [ ] **Step 5: Commit**

```bash
git add "web/src/app/(admin)/admin/academic/page.tsx" web/src/features/academic/ web/src/features/__tests__/academic-workspace.test.tsx
git commit -m "feat(web): build M2.1 academic management sidebar/table/drawer UI"
```

---

### Task 9: Playwright E2E Spec & Full 4-Tier Verification

**Files:**
- Create: `web/e2e/academic.spec.ts`
- Modify: `scripts/run_web_e2e.sh` (pass `GO_URL="http://127.0.0.1:${E2E_API_PORT}"` to `pnpm --dir web test:e2e` alongside `--bench`)

**Interfaces:**
- Uses the isolated `E2E_DB` environment spun up by `scripts/run_web_e2e.sh` (which runs all specs in `web/e2e/`). Keeps browser pages strictly behind the Next.js BFF; only Playwright test setup (`APIRequestContext`) uses `GO_URL` to provision the test student's IAM login account.

- [ ] **Step 1: Update `scripts/run_web_e2e.sh` and write `web/e2e/academic.spec.ts`**

End-to-end self-contained flow (unique codes; never mutates `sv01` or `sv02` needed by `registration.spec.ts`):
1. Log in using the existing seeded `admin` account in `E2E_DB` (and verify a separate provisioned `registrar` account if included); confirm redirect to `/admin/academic`.
2. Create Faculty → Major → Specialization → Cohort → Student → Lecturer through the drawer UI; capture the new `student_id` from the `201` response; assert audit history and unlinked badge.
3. Edit the specialization and assert `Ngành` field is read-only.
4. Edit the student (`full_name`), open the drawer `Lịch sử` tab, and verify `actor_username` plus readable `old → new` diff labeled as current names.
5. Via Playwright `APIRequestContext` calling `GO_URL` directly (using an admin Go bearer token kept strictly inside test Node process, never exposed to browser): call `POST /api/v1/admin/users` with the captured `student_id`, then `PUT /api/v1/admin/users/:id/roles/student` with `{"enabled": true}`.
6. In a separate student browser context, log in, enroll in a section with spare capacity (never touching the M1 last-seat race section), and keep the tab open.
7. From the staff context, deactivate the student via `AlertDialog` and verify inactive badge; check the already-open student tab (focus refresh / submit `P1025`) AND after F5: verify alert banner + disabled buttons, verify register/switch/cancel return `409 P1025`, and verify `GET /api/v1/registrations/requests/:requestId` returns HTTP `200` with `http_status: 409`.
8. Reactivate the student, verify buttons re-enable, cancel the test enrollment, and clean up.

- [ ] **Step 2: Run Tier 1, Tier 2, Tier 3, Web E2E, and Tier 4 (manual `LOAD_DB`) gates**

Run:
```bash
# Tier 1
make check
# Tier 2
make db-test-reset && make db-test-roundtrip && make test-sql && make test-integration
# Web unit/build + E2E (registration.spec.ts + academic.spec.ts)
make web-check
make web-e2e
# Tier 3 (binary smoke check against isolated DB pools)
make build
# Start ./bin/api against isolated TEST_DB pools, assert /health & /api/v1/health == 200,
# unknown route == 404 JSON, and SIGTERM exits cleanly <= 10s
# Tier 4 (manual isolated LOAD_DB — required because M2.1 modifies decide_section/cancel_enrollment)
make db-load-reset && make db-load-seed && TEST_BURST=10000 make test-load
```
Expected: Tier 1, Tier 2, Tier 3, `web-check`, and `web-e2e` all pass; Tier 4 reports `drift=0`, `hot` `00000:120`, and records timeout/p95/p99 metrics (separate from M1.6 BFF+Nginx load benchmark).

- [ ] **Step 3: Commit**

```bash
git add scripts/run_web_e2e.sh web/e2e/academic.spec.ts
git commit -m "test(e2e): verify M2.1 academic CRUD, audit diff, and student deactivation flow"
```

---

### Task 10: Documentation & Roadmap Synchronization

**Files:**
- Modify: `AGENTS.md` — update `api.*` count/roles note (`37` `api.*`, `21` `sqlc` + `16` `DBTX`), `internal/academic` package list, and `00001`–`00011` immutable migration range.
- Modify: `docs/runbook.md` — add pre-`00011` normalized duplicate-code check query, `Down` backup/restore warning (`is_active` & `audit.academic_changes` loss), `GO_URL` E2E note, and updated `api.*`/test counts.
- Modify: `docs/database.md` — add `00011_academic_management.sql`, `audit.academic_changes`, updated `reg_app` grants (`35`), `reg_auth` (`2`), `PUBLIC` (`0`), `37` `api.*` functions, lock order & `READ COMMITTED` two-statement rule for `academic.*`.
- Modify: `docs/api-contracts.md` — add `student_is_active` to `GET /api/v1/me` and document all 19 `/api/v1/admin/academic/*` endpoints + `PUT /students/:id` required `specialization_id` + `P1025`–`P1029`.
- Modify: `docs/business-rules.md` — add `BR-ACAD-02` (case-insensitive unique codes), `BR-ACAD-03` (`is_active` parent–child integrity & `specializations.major_id` immutability), `BR-ACAD-04` (inactive student blocked from `register`/`switch`/`cancel` via `P1025`, school cancel unaffected, proactive `api.me` flag), `BR-ACAD-05` (`audit.academic_changes` atomic explicit actor logging & no-op skip), each marked `VERIFIED` only with linked regression tests that actually ran.
- Modify: `docs/architecture.md` — add `internal/academic` package row and update `api.*` count (`37`).
- Modify: `docs/ui.md` & `web/AGENTS.md` — document the `22` path patterns / `28` `(method, path)` pairs BFF allowlist (`9`/`9` student + `13`/`19` academic admin), `/admin/academic` Layout A, permission-based redirects, and proactive `student_is_active` focus/P1025 sync.
- Modify: `docs/roadmap-dang-ky-hoc-phan.md` — mark **M2.1** `[x]` only after Task 9 gates passed.

- [ ] **Step 1: Update the 9 documentation files accurately reflecting implemented tests and verified outputs**

- [ ] **Step 2: Run `make docs-check` (and confirm no broken links)**

Run: `make docs-check`
Expected: PASS (`0` broken links).

- [ ] **Step 3: Commit**

```bash
git add AGENTS.md docs/runbook.md docs/database.md docs/api-contracts.md docs/business-rules.md docs/architecture.md docs/ui.md docs/roadmap-dang-ky-hoc-phan.md web/AGENTS.md
git commit -m "docs: update database, API, BR, UI, runbook, AGENTS, and roadmap for M2.1"
```

---

## Self-Review Check

- **Spec coverage:** All 8 Goals, all Non-goals/Anti-goals, `00011` migration (`is_active`, normalized unique indexes + pre-upgrade duplicate check, RBAC `academic.read`/`academic.manage` for `registrar`+`admin`, `audit.academic_changes` + `audit.record_academic_change`, two-statement `READ COMMITTED` lock-then-check rule, `P1025`–`P1029`, `api.me` 10-col `student_is_active`, strict `reg_auth=2 / reg_app=35 / PUBLIC=0` grants, immutable `specializations.major_id`, `PUT /students/:id` required `specialization_id`, `has_account`/`linked_user_is_active`, resolved current-name `entity_code`/`entity_name`/`old_labels`/`new_labels`), 19 new `api.*` functions (`21` `sqlc` + `16` `DBTX` = `37` total), Go `internal/academic` + `dao.AcademicDAO`, BFF `22` path patterns / `28` `(method, path)` pairs, SSR permission-based redirects, `/registration` focus/`P1025`-synced guard + open `AlertDialog` disable, Layout A UI with major/cohort credit-limit warning, M1.6 `P1025` matrix, 4-tier gates (incl. Tier 3 smoke + Tier 4 manual `LOAD_DB`), and 9 doc files are all covered.
- **Note on `docs/superpowers/plans`:** All relative markdown links point only to existing files (`../specs/...`); newly created file paths are formatted in backticks so `make docs-check` passes cleanly before implementation begins.
- **Review Focus:** All 5 failure modes are explicitly pinned to tests across Tasks 1, 3, 4, 5, 6, 7, 8, and 9.
- **Type consistency:** `entity.FacultyID`/`MajorID`/`SpecializationID`/`CohortID`/`LecturerID`, `StudentIsActive *bool`, `MeResponse`, `client.getMe()`, `api.update_specialization(bytea, bigint, text, text, boolean)`, `sqlc.narg(specialization_id)::bigint`, `studentInactive?: boolean`, `academicKeys`, and `P1025`–`P1029` match identically across every task.
