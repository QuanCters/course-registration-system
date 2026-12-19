# M2.1 Academic Management Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Deliver end-to-end management of faculties, majors, specializations, cohorts, students, and lecturers (`is_active` lifecycle, `audit.academic_changes` history, RBAC for `registrar`/`admin`, proactive `student_is_active` check on `/registration`, and PostgreSQL `P1025` enforcement on student registration/cancel).

**Architecture:** Extend PostgreSQL via a single new migration (`00011_academic_management.sql`) holding 19 new typed `SECURITY DEFINER` `api.*` functions, an updated `api.me(bytea)` returning `student_is_active`, an explicit `audit.record_academic_change(...)` helper (no triggers or `current_setting`), and deterministic top-down `FOR SHARE`/`FOR UPDATE` locking. Expose the 12 write functions via `sqlc` (`database.Querier`) and the 7 read functions via `database.DBTX` in `internal/dao/academic_dao.go`, wired into a new feature package `internal/academic` matching `internal/admin`. Extend the Next.js BFF allowlist with 13 explicit `(method, path)` rules and build the `(admin)/admin/academic` workspace using Layout A (left sidebar + paginated table + right slide-over drawer with edit & audit diff tabs).

**Tech Stack:** PostgreSQL `19-alpine` (`goose`, `sqlc v1.31.1`), Go `1.26.12`, Gin `v1.12.0`, `pgx/v5`, Next.js `15.x` App Router, React `19`, TypeScript (`strict: true`), Tailwind CSS v4, Radix UI, TanStack Query v5, Vitest/RTL, Playwright.

**Spec:** [2026-12-19-m2-1-academic-management-design.md](../specs/2026-12-19-m2-1-academic-management-design.md)

## Global Constraints

- Previously applied migrations `00001`–`00010` are immutable; all DB changes go in `db/migrations/00011_academic_management.sql` created via `make migrate-create name=academic_management`, with `SET LOCAL search_path = pg_catalog, pg_temp;` / `RESET search_path;` and a clean `-- +goose Down` verified by `make db-test-roundtrip`.
- `db/sqlc/00_api_contract.sql` is for `sqlc` codegen only; never execute it against PostgreSQL.
- Every `api.*` function uses `SECURITY DEFINER`, `SET search_path = pg_catalog, pg_temp`, `REVOKE EXECUTE ... FROM PUBLIC`, and `GRANT EXECUTE ... TO reg_app`; total `api.*` count moves from `18` to `37` (`api.me` is replaced in place).
- `httpx.RetryOnSerializationConflict` (`40001`, max 3 attempts) applies only to the 7 read functions; never retry the 12 academic writes, `request_section`, or `cancel_enrollment`.
- All JSON request bodies decode via `httpx.DecodeStrictJSON` (`8192` bytes, `DisallowUnknownFields`, single JSON object); never use `Bind*` / `ShouldBindJSON` or pass `*gin.Context` below handlers.
- Distinct domain IDs live in `internal/entity/`; `ctx context.Context` is first across I/O; use `log/slog` (never `fmt.Println`/`log.Printf`); keep Go DTOs unexported where callers are internal.
- Full `PUT` updates accept `last-write-wins` (no `version` column in M2.1) and require explicit non-null `is_active` (`*bool`).
- `specializations.major_id` is immutable after creation (`PUT /api/v1/admin/academic/specializations/:id` rejects `major_id`).
- No hard-delete endpoints exist; `registrar` and `admin` both receive `academic.read` and `academic.manage` without merging roles or widening `users.manage` / `section.*`.
- BFF keeps `HttpOnly` cookies, CSRF checks (`X-CSRF-Protection: 1`, `Origin`/`Referer`, `Sec-Fetch-Site`), `8192`-byte limit, and never performs client-side/BFF authorization caching; PostgreSQL `iam.require_actor` enforces RBAC.
- Frontend keeps the CSS `"Open Sans"` font stack (no `next/font/google`), `#032b91` / `#f6f8fb` / `#ecf2fb` design tokens, 1:1 `vi`/`en` i18n parity, and user-facing copy free of internal jargon (`PostgreSQL`, `BFF`, `SQLSTATE`, `JSONB`, `is_active`).
- Untracked `.superpowers/` brainstorm artifacts must never be staged or committed.

## Review Focus

1. **Concurrent parent deactivation vs. child create/reactivate race:** Admin A creates/reactivates a child referencing parent `P` while Admin B sets `P.is_active = false`. Expected: `FOR SHARE` vs `FOR UPDATE` serializes them so no active child is committed under an inactive parent (`P1027` or `P1028`, never both succeeding). *(Test: Task 5 `TestAcademicConcurrentDeactivateAndCreateChildIntegration`.)*
2. **Case-insensitive + whitespace-padded duplicate codes and `LIKE` wildcard search input:** Creating `" cntt "` when `"CNTT"` exists must return `409 P1026`; searching `q="100%_a\"` must match literally without wildcard expansion. *(Tests: Task 1 `$m2_1_academic$`, Task 5 `TestAcademicSearchWildcardsAndCaseInsensitiveUniqueIntegration`.)*
3. **Immutable `specializations.major_id` and mismatched `students.specialization_id` vs. nonexistent FK IDs:** Sending `major_id` on `PUT /specializations/:id` must return `400 invalid_request`; sending an existing `specialization_id` from a different `major_id` on `POST`/`PUT /students` must return `409 P1029` (not `404`), while a nonexistent `cohort_id`/`major_id` returns `404`. *(Tests: Task 1 `$m2_1_academic$`, Task 4 `TestSpecializationUpdateRejectsMajorID`, Task 5 `TestAcademicValidationAndErrorCodesIntegration`.)*
4. **Inactive student mid-flow with `request_id` recovery and locked `iam.users` badge semantics:** Deactivated student submitting `POST /registrations` or `/registrations/cancel` with `request_id` gets `409 P1025` persisted for `GET /registrations/requests/:requestId`, sees proactive warning + disabled buttons on `/registration`, while school `cancel_underfilled` still releases their seat; a student/lecturer linked to a locked `iam.users` row returns `has_account: true, linked_user_is_active: false`. *(Tests: Task 1 `$m2_1_academic$`, Task 5 `TestInactiveStudentRegistrationBlockedIntegration`, Task 7 `registration-flow.test.tsx`, Task 8 `academic-workspace.test.tsx`, Task 9 `academic.spec.ts`.)*
5. **No-op `PUT`, out-of-range empty page, and BFF path/query smuggling on `/api/v1/admin/academic/*`:** Re-saving identical fields appends zero rows to `audit.academic_changes`; `?page=99` returns `{"items":[],"page":99,"page_size":20,"total":<actual>}`; BFF rejects `/admin/academic/students/0`, `DELETE /admin/academic/faculties/1`, and strips unallowlisted query keys like `student_id`. *(Tests: Task 1 `$m2_1_academic$`, Task 5 `TestAcademicAuditNoOpAndEmptyPageIntegration`, Task 6 `bff.test.ts` + `properties.test.ts`.)*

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
- `db/tests/03_kiem_thu.sql` — add `$m2_1_academic$` block and update `$m1_api$` `api.me` column expectation.
- `db/sqlc/00_api_contract.sql` + generated `internal/database/*` (`make sqlc`).
- `internal/database/contract_integration_test.go` — update expected `api.*` count `18` → `37`.
- `internal/entity/iam.go`, `internal/dao/iam_dao.go`, `internal/handler/iam.go`, `internal/handler/iam_test.go` — expose `student_is_active` on `GET /api/v1/me`.
- `internal/router/router.go`, `internal/router/router_test.go`, `internal/server/server.go`, `internal/server/api_integration_test.go` — wire `academic.Handler` and assert `student_is_active`.
- `web/src/types/api.ts`, `web/src/lib/api/bff-allowlist.ts`, `web/src/lib/query/keys.ts`, `web/src/lib/i18n/translator.ts`.
- `web/src/locales/{vi,en}/{errors,registration,common}.json`.
- `web/src/lib/auth/server-session.ts`, `web/src/app/page.tsx`, `web/src/app/(auth)/login/page.tsx`, `web/src/app/(student)/registration/page.tsx`, `web/src/features/auth/login-form.tsx`, `web/src/components/layout/app-header.tsx`.
- `web/src/features/registration/registration-workspace.tsx`, `web/src/features/offerings/section-picker.tsx`, `web/src/features/enrollments/enrollment-list.tsx`.
- `web/src/lib/__tests__/bff.test.ts`, `web/src/lib/__tests__/properties.test.ts`, `web/src/lib/i18n/__tests__/i18n.test.ts`, `web/src/features/__tests__/registration-flow.test.tsx`.
- Docs: `docs/database.md`, `docs/api-contracts.md`, `docs/business-rules.md`, `docs/architecture.md`, `docs/ui.md`, `docs/roadmap-dang-ky-hoc-phan.md`, `web/AGENTS.md`.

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
  - 7 `STABLE` `api.*` read functions (`academic.read`):
    - `api.academic_faculties(bytea, text, boolean, integer, integer)` → `(id, code, name, is_active, active_major_count, active_lecturer_count, total_count)`
    - `api.academic_majors(bytea, bigint, text, boolean, integer, integer)` → `(id, faculty_id, faculty_code, faculty_name, code, name, is_active, active_specialization_count, active_student_count, total_count)`
    - `api.academic_specializations(bytea, bigint, text, boolean, integer, integer)` → `(id, major_id, major_code, major_name, faculty_id, code, name, is_active, active_student_count, total_count)`
    - `api.academic_cohorts(bytea, text, boolean, integer, integer)` → `(id, code, admission_year, is_active, active_student_count, total_count)`
    - `api.academic_students(bytea, bigint, bigint, bigint, text, boolean, integer, integer)` → `(id, student_code, full_name, cohort_id, cohort_code, major_id, major_code, major_name, specialization_id, specialization_code, specialization_name, is_active, has_account, linked_username, linked_user_is_active, total_count)`
    - `api.academic_lecturers(bytea, bigint, text, boolean, integer, integer)` → `(id, lecturer_code, full_name, faculty_id, faculty_code, faculty_name, is_active, has_account, linked_username, linked_user_is_active, total_count)`
    - `api.academic_audit_logs(bytea, text, bigint, text, integer, integer)` → `(id, entity_type, entity_id, entity_code, entity_name, action, actor_user_id, actor_username, old_data, new_data, old_labels, new_labels, changed_at, total_count)`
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

Update the `$m1_api$` `api.me` column list if asserted, and append a `DO $m2_1_academic$ ... END $m2_1_academic$;` block asserting:
- `student` gets `42501` calling `api.academic_faculties` and `api.create_faculty`; both `registrar` and `admin` succeed; `student` retains no `academic.*` permission, `registrar` has no `users.manage`, `admin` has no `section.cancel`.
- Creating `" cntt "` when `"CNTT"` exists raises `P1026`; searching `q = '100%_a\'` matches only literal row.
- Creating a child under an inactive parent or reactivating (`false -> true`) under an inactive parent raises `P1027`; editing name/code of an already-active child sitting under a manually deactivated parent succeeds.
- Deactivating a parent (`faculty`, `major`, `specialization`, `cohort`) that has an active child raises `P1028`; after deactivating the child, deactivating the parent succeeds.
- `api.create_student`/`api.update_student` with an existing `specialization_id` from another `major_id` raises `P1029`; missing `major_id`/`cohort_id`/`id` raises `P0002`.
- `api.update_specialization` signature has 5 args (no `p_major_id`) and preserves original `major_id`.
- `audit.academic_changes` records `'create'`, `'update'`, `'deactivate'`, `'activate'` with `actor_user_id` and canonical IDs in `old_data`/`new_data`; no-op update adds 0 rows; `api.academic_audit_logs` returns resolved `entity_code`, `entity_name`, `old_labels`, `new_labels`, ordered `id DESC`, empty page returns `id IS NULL` with accurate `total_count`; invalid `p_entity_type` or `p_action` raises `22004`.
- `api.academic_students` / `api.academic_lecturers` return `has_account = true, linked_user_is_active = false` when linked to a locked `iam.users` row.
- `api.me` returns `student_is_active = true` (active student), `false` (deactivated student), and `NULL` (unlinked staff).
- `students.is_active = false` causes `registration.request_section` receipt `accepted = false, result_code = 'P1025'` and `registration.cancel_enrollment` `P1025` (plus `api.request_section`/`api.cancel_enrollment` with `request_id` persist `P1025` in `audit.client_request_outcomes`), while `registration.cancel_underfilled_section` still cancels the inactive student's enrollment and releases seats.

- [ ] **Step 3: Run `make test-sql` to confirm failure**

Run: `make db-test-reset && make test-sql`
Expected: FAIL because `00011` objects do not exist yet.

- [ ] **Step 4: Implement `db/migrations/00011_academic_management.sql`**

Follow the exact schema, `P1025`–`P1029` error codes, `audit.record_academic_change`, top-down lock order (`faculties` → `majors` → `specializations` → `cohorts` → `students`/`lecturers`), `LEFT JOIN paged p ON true` post-pagination counts/labels (matching `00009`), and `REVOKE ... FROM PUBLIC` / `GRANT ... TO reg_app` specified in Section 5.1 of the spec. Wrap `CREATE FUNCTION` blocks in `-- +goose StatementBegin` / `-- +goose StatementEnd`. Implement `-- +goose Down` dropping all 19 new functions, `audit.record_academic_change`, `audit.academic_changes`, new indexes/columns/permissions, and restoring `api.me` verbatim from `00007` plus `registration.decide_section` and `registration.cancel_enrollment` verbatim from `00004`.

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
- Modify: `internal/database/contract_integration_test.go` (update count `18` → `37`)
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

- [ ] **Step 3: Add `12` write functions to `db/sqlc/00_api_contract.sql`, write `db/queries/academic.sql`, run `make sqlc`, and update `contract_integration_test.go`**

Declare the 12 scalar/void `api.*` write stubs matching `00011` exactly in `db/sqlc/00_api_contract.sql`, add corresponding `-- name: ... :one` / `:exec` queries in `db/queries/academic.sql`, run `make sqlc`, and change `if len(procs) != 18` → `if len(procs) != 37` in `internal/database/contract_integration_test.go`.

- [ ] **Step 4: Create `internal/entity/academic.go` and update `iam.go`, `iam_dao.go`, `handler/iam.go`**

Define the distinct ID types and domain structs in `internal/entity/academic.go` (stdlib only, `json.RawMessage` for `OldData`, `NewData`, `OldLabels`, `NewLabels` on `AcademicAuditEntry`). Add `StudentIsActive *bool` to `entity.ActorProfile`, scan the 10th column in `IAMDAO.Me` (`internal/dao/iam_dao.go`), and copy it into `meResponse` (`internal/handler/iam.go`).

- [ ] **Step 5: Run unit & contract tests**

Run: `go test -race ./internal/handler/... ./internal/service/... ./internal/dao/... && make test-integration` *(focusing on `TestAPIContractMatchesMigrations` via `go test -tags integration ./internal/database/...` first if Task 5 isn't ready — note `api_integration_test.go` will be updated in Task 5, so run `go test -tags integration -run TestAPIContractMatchesMigrations ./internal/database/...` here!)*
Expected: PASS (`TestMe` and `TestAPIContractMatchesMigrations` with 37 `api.*` functions).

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
- `TestAcademicDAOReadRetries40001`: `ListFaculties` retries twice on `40001` and succeeds on attempt 3; empty page (`id == nil` sentinel row) returns `Items: []entity.Faculty{}` (non-nil slice) and preserves `Total`.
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
- `TestAcademicWriteRequiresExplicitIsActive`: omitting `is_active` or sending `"is_active": null` on `PUT` returns `400 invalid_request`.
- `TestAcademicValidationBounds`: blank trimmed `code`/`name`, `admission_year <= 0` or `> 32767`, `q` > 100 runes, `page <= 0`, `page_size` outside `[1, 100]`, `(page-1)*page_size > math.MaxInt32`, invalid `is_active` query value, invalid `entity_type`/`action` on `/audit-logs`, and ID `<= 0` all return `400 invalid_request`.
- `TestAcademicCreateAndUpdateHappyPaths`: `POST` returns `201 {"id": <int64>}`; `PUT` returns `204` (including `PUT /students/:id` with `"specialization_id": null` explicitly clearing specialization); `GET` returns `{"items":[...],"page":...,"page_size":...,"total":...}` with empty slices serialized as `[]`.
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
- `TestAcademicAuditNoOpAndLabelsIntegration`: create → update → no-op update (0 extra rows) → deactivate → activate; verify `actor_username`, `old_data`/`new_data`, `entity_code`, `entity_name`, `old_labels`, `new_labels`.
- `TestAcademicConcurrentDeactivateAndCreateChildIntegration`: run concurrent `POST /majors` vs `PUT /faculties/:id (is_active:false)` across iterations and assert DB never commits an active `major` under an inactive `faculty`.
- `TestInactiveStudentRegistrationBlockedIntegration`: deactivate a student, verify `GET /api/v1/me` returns `student_is_active: false`, `POST /api/v1/registrations` and `POST /api/v1/registrations/cancel` with `request_id` return `409 P1025`, `GET /api/v1/registrations/requests/:requestId` replays the `P1025` rejection, `POST /api/v1/registrar/cancel-section` still cancels the inactive student's existing enrollment, and `audit.enrollment_count_mismatches` has `0` rows.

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

**Interfaces:**
- Produces:
  - `resolveUpstreamTarget` allowing the 9 student routes + 13 `/api/v1/admin/academic/*` rules (22 total):
    - `GET`/`POST` `admin/academic/faculties` (`q`, `is_active`, `page`, `page_size`) & `PUT` `admin/academic/faculties/:id`
    - `GET`/`POST` `admin/academic/majors` (`faculty_id`, `q`, `is_active`, `page`, `page_size`) & `PUT` `admin/academic/majors/:id`
    - `GET`/`POST` `admin/academic/specializations` (`major_id`, `q`, `is_active`, `page`, `page_size`) & `PUT` `admin/academic/specializations/:id`
    - `GET`/`POST` `admin/academic/cohorts` (`q`, `is_active`, `page`, `page_size`) & `PUT` `admin/academic/cohorts/:id`
    - `GET`/`POST` `admin/academic/students` (`cohort_id`, `major_id`, `specialization_id`, `q`, `is_active`, `page`, `page_size`) & `PUT` `admin/academic/students/:id`
    - `GET`/`POST` `admin/academic/lecturers` (`faculty_id`, `q`, `is_active`, `page`, `page_size`) & `PUT` `admin/academic/lecturers/:id`
    - `GET` `admin/academic/audit-logs` (`entity_type`, `entity_id`, `action`, `page`, `page_size`)
  - `academicClient` (`createAcademicClient` / `useAcademicClient`) sending `X-CSRF-Protection: 1` on `POST`/`PUT` and reusing `ApiClientError` / `onUnauthorized` semantics.
  - `academicKeys` in `keys.ts` and TanStack Query hooks in `academic-options.ts` (`retry: false` on all mutations, invalidating affected list + audit queries on success).

- [ ] **Step 1: Update `bff.test.ts`, `properties.test.ts`, and `i18n.test.ts` with failing tests**

Assert all 13 new academic allowlist patterns pass with positive integer IDs and filtered query params, reject `DELETE`, reject ID `0`/`abc`, strip unallowlisted query keys (e.g., `student_id`, `role`), reject path traversal, and assert `vi`/`en` parity for `academic` namespace + `P1025`–`P1029` + `registration.inactiveStudentProfile` (with no forbidden technical jargon).

- [ ] **Step 2: Run Vitest on those 3 files to confirm failure**

Run: `pnpm --dir web test -- src/lib/__tests__/bff.test.ts src/lib/__tests__/properties.test.ts src/lib/i18n/__tests__/i18n.test.ts`
Expected: FAIL.

- [ ] **Step 3: Implement types, BFF allowlist, `academic-client.ts`, `keys.ts`, `academic-options.ts`, and `vi`/`en` locale files**

Register `academic` namespace in `web/src/lib/i18n/translator.ts`. Add `P1025`–`P1029` to `errors.json` (`vi` and `en`), `inactiveStudentProfile` notice to `registration.json`, nav switch labels to `common.json`, and all entity/filter/form/status/audit labels to `academic.json`. Keep `academic-client.ts` sending relative `/api/v1/admin/academic/*` calls with `X-CSRF-Protection: 1` on mutations, preserving `15s` read / `28s`-compatible mutation timeouts and clearing cache on `401`.

- [ ] **Step 4: Run Vitest tests**

Run: `pnpm --dir web test -- src/lib/__tests__/bff.test.ts src/lib/__tests__/properties.test.ts src/lib/i18n/__tests__/i18n.test.ts`
Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add web/src/types/ web/src/lib/api/ web/src/lib/query/ web/src/lib/i18n/ web/src/locales/ web/src/lib/__tests__/
git commit -m "feat(web): add academic BFF allowlist, typed client, query hooks, and i18n"
```

---

### Task 7: Role-Based Auth Redirects, `AppHeader` Navigation & `/registration` Inactive Guard

**Files:**
- Modify: `web/src/lib/auth/server-session.ts` (add `fetchServerMe` returning `{ status, me }`)
- Modify: `web/src/app/page.tsx`, `web/src/app/(auth)/login/page.tsx`, `web/src/app/(student)/registration/page.tsx`
- Modify: `web/src/features/auth/login-form.tsx`, `web/src/components/layout/app-header.tsx`
- Modify: `web/src/features/registration/registration-workspace.tsx`, `web/src/features/offerings/section-picker.tsx`, `web/src/features/enrollments/enrollment-list.tsx`
- Modify: `web/src/features/__tests__/registration-flow.test.tsx`

**Interfaces:**
- Consumes: `MeResponse.student_is_active` and `MeResponse.permissions` from Task 6.
- Produces: `resolvePostLoginPath(me: MeResponse): "/admin/academic" | "/registration"` (returns `"/admin/academic"` iff `me.permissions.includes("academic.read") && me.student_id === null`).
- Updates `SectionPicker` and `EnrollmentList` with optional prop `studentInactive?: boolean` (disables register/switch/cancel buttons when `true`).

- [ ] **Step 1: Add failing tests in `web/src/features/__tests__/registration-flow.test.tsx`**

Cover:
- When `me.student_is_active === false`, `RegistrationWorkspace` renders the `registration.inactiveStudentProfile` alert banner and disables both `SectionPicker` submit buttons and `EnrollmentList` cancel/switch buttons.
- When `LoginForm` logs in as a staff user (`academic.read`, `student_id: null`), it calls `client.me()` and redirects to `/admin/academic`; when logging in as a student, it redirects to `/registration`.

- [ ] **Step 2: Run test to confirm failure**

Run: `pnpm --dir web test -- src/features/__tests__/registration-flow.test.tsx`
Expected: FAIL.

- [ ] **Step 3: Implement SSR `fetchServerMe`, `resolvePostLoginPath`, `AppHeader` nav link, and `studentInactive` guard**

Keep `registration/page.tsx` resilient on transient network errors (same behavior as before), redirecting to `/login` only on missing cookie or `401`/`403`. In `AppHeader`, show a compact link to `/admin/academic` when `me.permissions.includes("academic.read")` and a link to `/registration` when `me.student_id !== null` (or when viewing `/admin/academic` and user also has a student profile). Pass `studentInactive={meQuery.data?.student_is_active === false}` to both `SectionPicker` and `EnrollmentList`.

- [ ] **Step 4: Run Vitest registration flow & property tests**

Run: `pnpm --dir web test -- src/features/__tests__/registration-flow.test.tsx src/features/__tests__/properties.test.tsx`
Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add web/src/lib/auth/server-session.ts web/src/app/page.tsx "web/src/app/(auth)/login/page.tsx" "web/src/app/(student)/registration/page.tsx" web/src/features/auth/login-form.tsx web/src/components/layout/app-header.tsx web/src/features/registration/registration-workspace.tsx web/src/features/offerings/section-picker.tsx web/src/features/enrollments/enrollment-list.tsx web/src/features/__tests__/registration-flow.test.tsx
git commit -m "feat(web): route staff to /admin/academic and disable /registration when student inactive"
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
- Editing a `student` and changing `Ngành` clears incompatible `Chuyên ngành` and displays the amber non-retroactive free-elective warning.
- Clicking Deactivate opens Radix `AlertDialog` (mentioning blocked registration/switch/cancel for students); DB `P1028` error renders the translated conflict alert without closing the drawer; `P1026`, `P1027`, `P1029` display localized errors.
- Student/lecturer rows with `has_account: true, linked_user_is_active: false` render the locked account badge (`Đã liên kết (đã khóa): <username>`).
- Audit view & drawer Audit tab render `entity_code — entity_name`, `actor_username`, and readable `old_labels`/`new_labels` diffs (no raw IDs or raw JSON dumped to the user).

- [ ] **Step 2: Run Vitest to confirm failure**

Run: `pnpm --dir web test -- src/features/__tests__/academic-workspace.test.tsx`
Expected: FAIL (module not found).

- [ ] **Step 3: Implement `/admin/academic/page.tsx` and `web/src/features/academic/*`**

Follow Layout A from the approved mockup (`AppHeader` + `#ecf2fb` left sidebar + `#f6f8fb` table area + right slide-over drawer keeping table visible + `AppFooter`). In edit forms, preload parent selectors with `page_size=100` (`is_active=true`) while preserving the currently assigned parent option even if inactive. Use `AlertDialog` on deactivation (`true -> false`), support direct reactivation (`false -> true`), and keep every label inside `academic.json` (`vi`/`en`).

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

**Interfaces:**
- Uses the isolated `E2E_DB` environment spun up by `scripts/run_web_e2e.sh` (which runs all specs in `web/e2e/`).

- [ ] **Step 1: Write `web/e2e/academic.spec.ts`**

End-to-end assertions (creating uniquely coded test records so it stays isolated from `registration.spec.ts`):
- Admin/registrar logs in and lands directly on `/admin/academic`.
- Creates Faculty → Major → Specialization → Cohort → Student → Lecturer through the drawer UI; verifies each appears in its table.
- Edits the specialization and asserts `Ngành` field is read-only.
- Edits the student (changes `full_name`), opens the drawer `Lịch sử` tab, and verifies `actor_username` plus readable `old → new` diff.
- Deactivates the student via `AlertDialog`, confirms badge changes to inactive, then checks an authenticated student session for that student sees the inactive notice + disabled action buttons on `/registration` and receives `409 P1025` on direct `POST /api/v1/registrations`.

- [ ] **Step 2: Run Tier 1, Tier 2, and Web E2E gates**

Run:
```bash
make check
make db-test-reset && make db-test-roundtrip && make test-sql && make test-integration
make web-check
make web-e2e
```
Expected: ALL pass cleanly with zero failures (note: `make web-e2e` runs both `registration.spec.ts` and `academic.spec.ts`).

- [ ] **Step 3: Commit**

```bash
git add web/e2e/academic.spec.ts
git commit -m "test(e2e): verify M2.1 academic CRUD, audit diff, and student deactivation flow"
```

---

### Task 10: Documentation & Roadmap Synchronization

**Files:**
- Modify: `docs/database.md` — add `00011_academic_management.sql`, `audit.academic_changes`, updated `reg_app` grants, `37` `api.*` functions, lock order note for `academic.*`.
- Modify: `docs/api-contracts.md` — add `student_is_active` to `GET /api/v1/me` and document all 19 `/api/v1/admin/academic/*` endpoints + `P1025`–`P1029`.
- Modify: `docs/business-rules.md` — add `BR-ACAD-02` (case-insensitive unique codes), `BR-ACAD-03` (`is_active` parent–child integrity & `specializations.major_id` immutability), `BR-ACAD-04` (inactive student blocked from `register`/`switch`/`cancel` via `P1025`, school cancel unaffected, proactive `api.me` flag), `BR-ACAD-05` (`audit.academic_changes` atomic explicit actor logging & no-op skip), each marked `VERIFIED` with exact linked regression tests.
- Modify: `docs/architecture.md` — add `internal/academic` package row and update `api.*` count (`37`).
- Modify: `docs/ui.md` & `web/AGENTS.md` — document the 22-route BFF allowlist (9 student + 13 academic admin), `/admin/academic` Layout A, role-based redirects, and proactive `student_is_active` warning.
- Modify: `docs/roadmap-dang-ky-hoc-phan.md` — mark **M2.1** `[x]` only after Task 9 gates passed.

- [ ] **Step 1: Update the 7 documentation files accurately reflecting implemented tests and verified outputs**

- [ ] **Step 2: Run `make docs-check` (and confirm no broken links)**

Run: `make docs-check`
Expected: PASS (`0` broken links).

- [ ] **Step 3: Commit**

```bash
git add docs/database.md docs/api-contracts.md docs/business-rules.md docs/architecture.md docs/ui.md docs/roadmap-dang-ky-hoc-phan.md web/AGENTS.md
git commit -m "docs: update database, API, BR, UI, architecture, and roadmap for M2.1"
```

---

## Self-Review Check

- **Spec coverage:** All 8 Goals, all Non-goals/Anti-goals, `00011` migration (`is_active`, normalized unique indexes, RBAC `academic.read`/`academic.manage` for `registrar`+`admin`, `audit.academic_changes` + `audit.record_academic_change`, `P1025`–`P1029`, `api.me` `student_is_active`, immutable `specializations.major_id`, `has_account`/`linked_user_is_active`, resolved `entity_code`/`entity_name`/`old_labels`/`new_labels`), 19 `api.*` functions (`12` `sqlc` + `7` `DBTX`), Go `internal/academic` + `dao.AcademicDAO`, BFF 13-rule allowlist, SSR role-based redirects, `/registration` proactive guard, Layout A UI, tests, and docs are all covered.
- **Note on `docs/superpowers/plans`:** All relative markdown links point only to existing files (`../specs/...`); newly created file paths are formatted in backticks so `make docs-check` passes cleanly before implementation begins.
- **Review Focus:** All 5 failure modes are explicitly pinned to tests across Tasks 1, 4, 5, 6, 7, 8, and 9.
- **Type consistency:** `entity.FacultyID`/`MajorID`/`SpecializationID`/`CohortID`/`LecturerID`, `StudentIsActive *bool`, `api.update_specialization(bytea, bigint, text, text, boolean)`, `studentInactive?: boolean`, `academicKeys`, and `P1025`–`P1029` match identically across every task.
