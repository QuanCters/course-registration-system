# Database Architecture & Contracts

PostgreSQL `19-alpine` is the source of truth for schema, concurrency control, RBAC, and auditability.

## 1. Schemas & Migrations (`db/migrations/`)

All 8 schemas revoke default `PUBLIC` privileges (`REVOKE ALL ON SCHEMA ... FROM PUBLIC`) and execute inside `SET LOCAL search_path = pg_catalog, pg_temp;`.

| Migration | Primary Objects Created |
|---|---|
| [00001_academic.sql](../db/migrations/00001_academic.sql) | Schema `academic`: `faculties`, `majors`, `specializations`, `cohorts`, `students` (with `(major_id, specialization_id)` FK), `lecturers` |
| [00002_catalog_scheduling_base.sql](../db/migrations/00002_catalog_scheduling_base.sql) | Schemas `catalog`, `scheduling`, `policy`, `registration`, `iam`, `audit`, `api`; `scheduling.semesters`, `academic_years`, `course_offerings`, `sections`, `lab_sections`; `registration.registration_phase` enum, `registration_periods` + `seed_registration_periods`/`guard_registration_periods`, `active_period()`; `policy.phase_permissions`, `student_term_groups`, `credit_limit_rules`, `credit_limit()`; `catalog.courses`, `course_majors`, `course_requirements`; `academic.student_completed_courses` |
| [00003_scheduling_calendars_and_enrollments.sql](../db/migrations/00003_scheduling_calendars_and_enrollments.sql) | `registration.section_cancellations`, `enrollments` + `sync_enrollment_count`/`reset_enrollment_counts`; `scheduling.meetings`, `class_periods` + `validate_class_period`, `section_schedules` + `validate_weekly_schedule`, `schedule_skips` + `validate_week_skip`, `guard_semester_weeks`; views `scheduling.registration_options`, `scheduling.actual_meetings`, `scheduling.section_overview`, `scheduling.underfilled_sections`, `registration.affected_enrollments`, `audit.enrollment_count_mismatches`; table `audit.enrollment_history` |
| [00004_policy_and_registration_engine.sql](../db/migrations/00004_policy_and_registration_engine.sql) | `academic.imported_course_attempts`; `policy.unmet_requirement_groups`, `unmet_recommendations`, `elective_usage`, `semester_usage`, `below_minimum`, `policy_versions` (`v1`: `elective_limit=9`, `reserve_pending=true`), `evaluate_registration_policy`; `registration.enforce_corequisites` (`CONSTRAINT TRIGGER enrollment_corequisites`), view `registration.corequisite_reviews`, `decide_section`, `request_section`, `apply_section`, `register_section`, `switch_section`, `cancel_enrollment`, `close_enrollment`, `cancel_underfilled_section`; `audit.registration_turn_seq`, `audit.registration_receipts` |
| [00005_iam_and_api.sql](../db/migrations/00005_iam_and_api.sql) | `iam.users`, `roles` (`student`, `registrar`, `admin`), `permissions`, `user_roles`, `role_permissions`, `user_sessions`, `bump_auth_version`, `require_actor`; all 11 `api.*` `SECURITY DEFINER` functions; `section_cancellations.confirmed_by_user_id`; `REVOKE EXECUTE ... FROM PUBLIC` on all 38 functions |
| [00006_api_grants.sql](../db/migrations/00006_api_grants.sql) | Verifies `reg_app` and `reg_auth` exist; grants `USAGE ON SCHEMA api` + `EXECUTE` on 2 functions to `reg_auth` and 9 functions to `reg_app` (Down only revokes, never drops roles) |
| [00007_milestone1_iam_and_discovery.sql](../db/migrations/00007_milestone1_iam_and_discovery.sql) | Adds `catalog.read` permission (granted to `student`, `registrar`, `admin`) and 6 `api.*` functions (`create_user`, `link_user_student`, `me`, `semesters`, `offerings`, `my_enrollment_details`) granted to `reg_app` |
| [00008_request_id_recovery.sql](../db/migrations/00008_request_id_recovery.sql) | Adds `audit.client_request_outcomes`, optional `p_request_id uuid` on `api.request_section` and `api.cancel_enrollment`, and `api.registration_request_status(bytea, uuid)` granted to `reg_app` |
| [00009_enrollment_index_and_offerings_pagination.sql](../db/migrations/00009_enrollment_index_and_offerings_pagination.sql) | Adds non-partial `enrollments_student_offering_all` index on `registration.enrollments (student_id, offering_id)` and moves `api.offerings` seat aggregation after `LIMIT`/`OFFSET` |
| [00010_idempotency_payload_and_rejected_outcomes.sql](../db/migrations/00010_idempotency_payload_and_rejected_outcomes.sql) | Stores `has_request_params` + original request params (`section_id`, `lab_id`, `existing_id`, `target_enrollment_id`) in `audit.client_request_outcomes`, backfills legacy `00008` outcomes deterministically from `audit.registration_receipts` / `enrollment_id`, enforces `IS DISTINCT FROM` payload mismatch rejection (`P1024`), persists pre-receipt `P1018`/`P1020` & rejected `api.cancel_enrollment` (`P1xxx`) outcomes cleanly, and preserves fallback replay compatibility for un-backfillable legacy rows |

**Migration conventions & immutability:**
- **Preserve previously applied migrations**: `00001`–`00010` are immutable once applied. Introduce every subsequent schema, function, view, or grant change as a new numbered migration via `make migrate-create name=<name>`.
- Never embed `CREATE ROLE`, passwords, `BEGIN`/`COMMIT`, or `psql` meta-commands inside `db/migrations/`.
- Keep `SET LOCAL search_path = pg_catalog, pg_temp;` at the start of `-- +goose Up` (and `RESET search_path;` at the end), and wrap every `CREATE FUNCTION` or `DO $$ ... $$` containing `;` in `-- +goose StatementBegin` / `-- +goose StatementEnd`.
- Every `-- +goose Down` must cleanly invert its `-- +goose Up` in reverse dependency order (`... -> 00001`), verified via `make db-test-roundtrip` on disposable `TEST_DB`.

## 2. Role Bootstrap & Privilege Matrix

[db/init/01_create_roles.sql](../db/init/01_create_roles.sql) idempotently creates three `LOGIN NOSUPERUSER NOCREATEDB NOCREATEROLE` roles:

| Role | Schema / Function Privileges | Intended Caller |
|---|---|---|
| `reg_owner` | Owns all objects created by `goose`; `CREATE` on DB & `public` schema | `MIGRATION_DATABASE_URL` (`goose`, `TEST_OWNER_DSN`, `LOAD_OWNER_DSN`) |
| `reg_auth` | `USAGE` on `api`; `EXECUTE` on `api.login_material`, `api.open_session` | `AUTH_DATABASE_URL` (`authStore`) |
| `reg_app` | `USAGE` on `api`; `EXECUTE` on `logout`, `request_section`, `cancel_enrollment`, `registration_request_status`, `my_enrollments`, `class_options`, `underfilled`, `review_corequisites`, `cancel_underfilled`, `set_role`, `create_user`, `link_user_student`, `me`, `semesters`, `offerings`, `my_enrollment_details` | `DATABASE_URL` (`appStore`) |

Note: `registration.close_enrollment(p_enrollment, p_passed)` and `policy.below_minimum(p_semester)` are internal Phase 2 database functions without `api.*` wrappers or runtime grants in Phase 1.

## 3. Transaction Boundaries & Lock Ordering

Every HTTP endpoint executes inside a single PostgreSQL auto-committed statement/transaction (`READ COMMITTED`).

| Operation | Transaction & Savepoint Boundary | Deterministic Lock Order |
|---|---|---|
| `api.request_section` -> `registration.request_section` -> `decide_section` | Single statement; when `p_request_id IS NOT NULL`, `api.request_section` serializes concurrent calls per `(student_id, request_id)` via transaction advisory lock (`hashtext(student_id::text), hashtext(request_id::text)`), checks `audit.client_request_outcomes` parameter parity (`IS DISTINCT FROM` -> `P1024` conflict), and catches `P1___` (`P1018`, `P1020`, `decide_section` errors) in an inner subtransaction so rejected `request_id` outcomes commit cleanly. System errors (including `40001`) abort the outer transaction without recording an outcome; **never** retried by Go. | 0. `pg_advisory_xact_lock(student_id, request_id)` *(when `p_request_id IS NOT NULL`)*<br>1. `scheduling.course_offerings` (`FOR NO KEY UPDATE OF o`)<br>2. `scheduling.semesters` (`FOR SHARE OF t`)<br>3. `academic.students` (`FOR UPDATE`)<br>4. `registration.enrollments` (`FOR UPDATE` active row for `(student_id, offering_id)`)<br>5. `scheduling.sections` (`ORDER BY id FOR UPDATE` across `{p_section, v_old.section_id}`)<br>6. `sync_enrollment_count` trigger updates `sections`/`lab_sections` counters<br>7. `enrollment_corequisites` constraint trigger (`DEFERRABLE INITIALLY IMMEDIATE`) |
| `api.cancel_enrollment` -> `registration.cancel_enrollment` | Single statement; when `p_request_id IS NOT NULL`, acquires `pg_advisory_xact_lock(student_id, request_id)`, validates payload parity (`target_enrollment_id` -> `P1024`), catches `P1___` (`P1018`/`P1001`/`P1014`/`P1012`) cleanly to commit `rejected` in `audit.client_request_outcomes` and returns `(accepted, result_code, detail)` for Go `409` mapping (or raises when `p_request_id IS NULL`). `40001` aborts transaction; **never** retried by Go. | 0. `pg_advisory_xact_lock(student_id, request_id)` *(when `p_request_id IS NOT NULL`)*<br>1. `academic.students` (`FOR UPDATE`)<br>2. `registration.enrollments` (`FOR UPDATE`)<br>3. `scheduling.sections` (`FOR UPDATE`)<br>4. `sync_enrollment_count` decrements counters; `enrollment_corequisites` validates remaining active courses |
| `api.cancel_underfilled` -> `registration.cancel_underfilled_section` | Single statement; `RegistrationDAO.CancelUnderfilled` retries `40001` up to 3 attempts (re-checks `underfilled` & `cancelled_at` on each attempt). | 1. `scheduling.course_offerings` (`FOR NO KEY UPDATE OF o`)<br>2. `academic.students` (`ORDER BY st.id FOR UPDATE OF st` for active enrollments in `p_section`)<br>3. `scheduling.sections` (`FOR UPDATE`)<br>4. `section_cancellations` insert -> `enrollments` update (`school_cancel`, `sync_enrollment_count` decrements, `enrollment_corequisites` bypassed) -> `confirmed_by_user_id` update |
| `registration.close_enrollment` *(Phase 2 DB function)* | Single statement (caller-managed transaction). | 1. `academic.students` (`FOR UPDATE`)<br>2. `registration.enrollments` (`FOR UPDATE`)<br>3. `scheduling.sections` (`FOR UPDATE`) |
| Period / schedule triggers (`guard_registration_periods`, `validate_class_period`, `validate_weekly_schedule`, `validate_week_skip`) | Execute inside caller's DML transaction. | `scheduling.semesters` (`FOR NO KEY UPDATE` for period/class_period edits, `FOR SHARE` for weekly schedules); `scheduling.section_schedules` (`FOR SHARE` for `schedule_skips`) |

- **Atomic seat counters**: `registration.sync_enrollment_count()` (`AFTER INSERT OR DELETE OR UPDATE`) updates `scheduling.sections.current_enrollment` and `scheduling.lab_sections.current_enrollment` with `current_enrollment < capacity` guards (`P1005`/`P1006`). `audit.enrollment_count_mismatches` detects any drift.

## 4. `sqlc` Contract vs Direct `pgx` (`DBTX`)

`sqlc` (`v1.31.1`, configured in [sqlc.yaml](../sqlc.yaml)) reads schema declarations from [db/sqlc/00_api_contract.sql](../db/sqlc/00_api_contract.sql) and queries from [db/queries/](../db/queries/) to generate [internal/database/](../internal/database/).

> [!CAUTION]
> `db/sqlc/00_api_contract.sql` is a **codegen-only stub** modeling the 3 returned views and 9 `sqlc`-compatible `api.*` functions. **NEVER** execute it against a live PostgreSQL database.

- **9 `sqlc`-generated functions** (`database.Querier`): `OpenSession`, `Logout`, `ClassOptions`, `UnderfilledSections`, `ReviewCorequisites`, `CancelUnderfilled`, `SetRole`, `CreateUser`, `LinkUserStudent` (plus `Ping` in [health.sql](../db/queries/health.sql)).
- **9 `RETURNS TABLE(...)` / multi-column functions invoked directly via `database.DBTX`** (`pgx`):
  - `api.login_material(text)` and `api.me(bytea)` in [iam_dao.go](../internal/dao/iam_dao.go)
  - `api.semesters(bytea)` and `api.offerings(bytea, bigint, text, int, int)` in [scheduling_dao.go](../internal/dao/scheduling_dao.go)
  - `api.request_section(bytea, bigint, bigint, bigint, uuid)`, `api.cancel_enrollment(bytea, bigint, uuid)`, `api.registration_request_status(bytea, uuid)`, `api.my_enrollments(bytea, bigint)`, and `api.my_enrollment_details(bytea, bigint)` in [registration_dao.go](../internal/dao/registration_dao.go)

**Self-contained SQL fixtures & drift protection**:
- [db/tests/03_kiem_thu.sql](../db/tests/03_kiem_thu.sql) (`make test-sql`) runs inside `BEGIN ... ROLLBACK` on `TEST_DB` to verify schema/trigger/policy/RBAC invariants.
- [db/fixtures/seed.sql](../db/fixtures/seed.sql) (`make db-load-seed`) populates isolated `LOAD_DB` with 50,000 students/enrollments for `make test-load`.
- [TestAPIContractMatchesMigrations](../internal/database/contract_integration_test.go) (`//go:build integration`) inspects `pg_catalog.pg_proc` and `pg_catalog.pg_attribute` on a migrated database to verify all 18 `api.*` functions (`SECURITY DEFINER`, `search_path=pg_catalog, pg_temp`, `PUBLIC` revoked, exact arguments & return types) and all 3 view column layouts/nullability match `00_api_contract.sql` and Go expectations.
