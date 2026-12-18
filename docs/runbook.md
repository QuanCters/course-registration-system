# Operations & Verification Runbook

## 1. Environment Variables

Runtime code reads environment variables **only** in [internal/config/config.go](../internal/config/config.go) and never auto-loads `.env`. See [.env.example](../.env.example) for local defaults.

- **Runtime (`internal/config`)**: `PORT` (`8080`), `GIN_MODE` (`debug`), `DATABASE_URL` (`reg_app`), `AUTH_DATABASE_URL` (`reg_auth`), `DB_MAX_CONNS` (`16`), `AUTH_DB_MAX_CONNS` (`2`), `MAX_PASSWORD_HASHES` (`4`), `LOGIN_RATE_LIMIT_RPS` (`20`), `LOGIN_RATE_LIMIT_BURST` (`40`).
- **Operational & isolated test vars (never read in `internal/config`)**:
  - `MIGRATION_DATABASE_URL` (`reg_owner`): `goose` migrations on the primary DB only.
  - `POSTGRES_HOST`, `POSTGRES_PORT`, `POSTGRES_USER`, `POSTGRES_PASSWORD`, `POSTGRES_DB`, `POSTGRES_SSLMODE`, `BOOTSTRAP_DATABASE_URL`, `BOOTSTRAP_ADMIN_URL`: Docker and `Makefile` admin tasks.
  - `TEST_DB` (`course_registration_test`), `TEST_OWNER_DSN`, `TEST_API_DSN`, `TEST_AUTH_DSN`: isolated integration DB.
  - `LOAD_DB` (`course_registration_load`), `LOAD_OWNER_DSN`, `LOAD_API_DSN`, `LOAD_AUTH_DSN`, `TEST_POOL` (`16`), `TEST_BURST` (`10000` or `15000`): isolated benchmark DB (completely decoupled from `TEST_*`).

## 2. Local Bootstrap & Run

```bash
make db-up          # Start postgres:19-alpine via docker/compose.local.yaml
make db-bootstrap   # Idempotently create reg_owner, reg_app, reg_auth
make migrate-up     # Apply goose migrations as reg_owner
make run            # Or: make build && ./bin/api
```

Production stack template: [docker/compose.prod.yaml](../docker/compose.prod.yaml) + [docker/Dockerfile](../docker/Dockerfile) (`CGO_ENABLED=0` static binary running as non-root `appuser`).

## 3. Standardized 4 Verification Tiers

All targets targeting `TEST_DB` or `LOAD_DB` enforce guards in [Makefile](../Makefile) blocking `POSTGRES_DB` and the sibling isolated DB, and checking that DSN database names match the expected target.

### Tier 1 — Fast Static & Unit Gate (no DB required, PR CI)

```bash
make check          # Runs fmt-check, vet, docs-check, test-race, test-compile-all, build
```
Individual commands: `make fmt`, `make fmt-check`, `make vet`, `make docs-check`, `make test`, `make test-race`, `make test-compile-all`, `make build`.

### Tier 2 — Database & API Integration Gate (isolated `TEST_DB`, PR CI)

```bash
make db-test-reset
make db-test-roundtrip
make test-sql
make test-integration
```

Verifies:
- `make db-test-reset` & `make db-test-roundtrip`: clean database recreation, role bootstrap, `goose` `up -> down-to 0 -> up` round-trip.
- `make test-sql`: runs the self-contained PostgreSQL regression suite [db/tests/03_kiem_thu.sql](../db/tests/03_kiem_thu.sql) (`BEGIN ... ROLLBACK`).
- `make test-integration`:
  - `TestStoreIntegration`: `appStore` (`reg_app`) and `authStore` (`reg_auth`) privilege boundaries (`42501` on cross-calls/direct tables) and `WithTx` commit/rollback.
  - `TestAPIContractMatchesMigrations`: `pg_proc` / `pg_attribute` parity against [db/sqlc/00_api_contract.sql](../db/sqlc/00_api_contract.sql) and all 11 `api.*` signatures.
  - `TestAPIEndToEndIntegration` & `Test*RulesIntegration`: 10-endpoint Gin + PostgreSQL 19 E2E and business-rule regression coverage.
  - `TestConcurrent*Integration`: concurrent hot-section race, bidirectional switch deadlock check, and login semaphore behavior.
  *(Safety guard: integration tests refuse to truncate a benchmark-seeded database containing `sv%` fixture users.)*

### Tier 3 — Runtime Binary Smoke Gate

```bash
make build
./bin/api &
PID=$!
curl -sf http://localhost:8080/health
curl -sf http://localhost:8080/api/v1/health
curl -s -o /dev/null -w "%{http_code}\n" http://localhost:8080/api/v1/nonexistent
kill -TERM "$PID"
wait "$PID"
```

Expected: `/health` and `/api/v1/health` return `200` (`{"service":"course-registration-system","status":"ok"}`), unknown routes return `404` (`{"code":"route_not_found","error":"route not found"}`), and `SIGTERM` triggers a clean shutdown within `10s`, closing `authStore` then `appStore`.

### Tier 4 — Concurrency & Load Benchmark Gate (isolated `LOAD_DB`, manual only)

Excluded from normal PR CI (triggered manually via [benchmark.yml](../.github/workflows/benchmark.yml) or locally):

```bash
make db-load-reset
make db-load-seed
TEST_BURST=10000 make test-load
```

[db/fixtures/seed.sql](../db/fixtures/seed.sql) populates 50,000 students and 50,000 initial enrollments (`audit.registration_receipts` empty). Always run `make db-load-reset && make db-load-seed` before re-running or switching to `TEST_BURST=15000`.

## 4. Schema & Codegen Workflow

```bash
make migrate-create name=<change_name>   # Never edit applied migrations 00001..00006
make migrate-up
make sqlc                                # Regenerates internal/database/*.go from db/sqlc/ & db/queries/
make check
make db-test-reset && make db-test-roundtrip && make test-sql && make test-integration
```

Never run [db/sqlc/00_api_contract.sql](../db/sqlc/00_api_contract.sql) against PostgreSQL.

## 5. Common Failures & Triage

| Symptom / Code | Likely Cause | Fix |
|---|---|---|
| `00006_api_grants.sql` fails on `migrate-up` | `reg_app` or `reg_auth` missing | Run `make db-bootstrap` before `make migrate-up` |
| SQLSTATE `42501` from app or auth pool | Missing grant migration, wrong DSN (`reg_auth` vs `reg_app`), or staff account lacks `student_id` | Check `DATABASE_URL` vs `AUTH_DATABASE_URL`, add a new grant migration, or verify user role/student profile |
| `409 P1001` / `P1014` during testing | `registration.registration_periods` window closed or `adjustment` phase blocks `register` | Set `opens_at`/`closes_at` on the desired phase in `registration.registration_periods` |
| `No packages found` in IDE for `*_integration_test.go` / `load_test.go` | `gopls` missing `-tags=integration,load` | Configured in [.zed/settings.json](../.zed/settings.json) for Zed; add `"gopls": {"buildFlags": ["-tags=integration,load"]}` in your editor |
| `make test-integration` fails with `refusing to run destructive...` | `TEST_OWNER_DSN` points to a `seed.sql` benchmark DB | Reset `TEST_DB` (`course_registration_test`) via `make db-test-reset` |
| Host `psql` `\l` fails against PostgreSQL 19 | Older local `psql` (< 17) queries removed `daticulocale` column in `\l` | Use standard SQL (`SELECT datname FROM pg_database;`) or container `psql` inside `postgres:19-alpine` |
