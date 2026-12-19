---
name: database-change
description: Use when modifying PostgreSQL migrations, roles, api.* functions, sqlc queries, or db/sqlc/00_api_contract.sql in this repository.
---

# Database Change Workflow

Follow [docs/database.md](../../../docs/database.md) and [docs/business-rules.md](../../../docs/business-rules.md) as authoritative references.

## Workflow

1. **Preserve applied migrations & author a new migration (`db/migrations/`)**
   - **Never** edit previously applied migrations (`00001`–`00010`); introduce all subsequent schema, function, view, and role-grant changes via `make migrate-create name=<name>`.
   - Keep `SET LOCAL search_path = pg_catalog, pg_temp;` at the top of `-- +goose Up` (and `RESET search_path;` at the end); never add `BEGIN`/`COMMIT`, `CREATE ROLE`, or hardcoded passwords.
   - Wrap every `CREATE FUNCTION` or `DO $$ ... $$` block containing `;` in `-- +goose StatementBegin` / `-- +goose StatementEnd`.
   - Write a symmetric `-- +goose Down` and verify round-trip (`make db-test-roundtrip`) on disposable `TEST_DB`.

2. **Preserve least-privilege & lock ordering invariants**
   - Mark every `api.*` function `SECURITY DEFINER SET search_path = pg_catalog, pg_temp` and revoke `EXECUTE ... FROM PUBLIC`.
   - Grant `EXECUTE` in a new migration only to `reg_auth` (pre-session auth) or `reg_app` (post-login endpoints). Never grant direct table access to runtime roles.
   - Preserve lock ordering (`pg_advisory_xact_lock(student_id, request_id)` when `request_id` is supplied -> `course_offerings` `FOR NO KEY UPDATE` -> `students` `FOR UPDATE` -> `sections` `ORDER BY id FOR UPDATE`) and keep business errors in `P1xxx` (using `P1024` for `request_id` operation/parameter conflicts).

3. **Keep `sqlc` vs direct `pgx` (`DBTX`) synchronized**
   - If the `api.*` function does **not** use `RETURNS TABLE(...)` (or returns a single scalar/void/view rowset), update [db/sqlc/00_api_contract.sql](../../../db/sqlc/00_api_contract.sql) (and view tables if columns changed) and [db/queries/api.sql](../../../db/queries/api.sql), then run `make sqlc`.
   - If the function uses `RETURNS TABLE(...)`, do **not** alter SQL signatures to appease `sqlc`; query it via `database.DBTX` in `internal/dao/` and update [TestAPIContractMatchesMigrations](../../../internal/database/contract_integration_test.go).
   - **Never** execute `db/sqlc/00_api_contract.sql` against PostgreSQL.

4. **Verify**
   - Run Tier 1 (`make check`) and Tier 2 (`make db-test-reset && make db-test-roundtrip && make test-sql && make test-integration`).
