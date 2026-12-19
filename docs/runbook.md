# Operations & Verification Runbook

## 1. Environment Variables

Runtime code reads environment variables **only** in [internal/config/config.go](../internal/config/config.go) and never auto-loads `.env`. See [.env.example](../.env.example) for local defaults.

- **Runtime (`internal/config`)**: `PORT` (`8080`), `GIN_MODE` (`debug`), `DATABASE_URL` (`reg_app`), `AUTH_DATABASE_URL` (`reg_auth`), `DB_MAX_CONNS` (`16`), `AUTH_DB_MAX_CONNS` (`2`), `MAX_PASSWORD_HASHES` (`4`), `LOGIN_RATE_LIMIT_RPS` (`20`), `LOGIN_RATE_LIMIT_BURST` (`40`), `TRUSTED_PROXY_CIDRS` (`""` -> `SetTrustedProxies(nil)`).
- **Web BFF (`web/`)**: `GO_API_BASE_URL` (`http://127.0.0.1:8080`), `APP_ORIGIN`, `BFF_TRUST_PROXY` (`"true"` behind nginx), `AUTH_COOKIE_SECURE` (`"true"` in HTTPS prod; `"false"` only on local HTTP).
- **Operational & isolated test vars (never read in `internal/config`)**:
  - `MIGRATION_DATABASE_URL` (`reg_owner`): `goose` migrations and `cmd/manage` (`bootstrap-admin`, `seed-dev`) on the primary DB only.
  - `POSTGRES_HOST`, `POSTGRES_PORT`, `POSTGRES_USER`, `POSTGRES_PASSWORD`, `POSTGRES_DB`, `POSTGRES_SSLMODE`, `BOOTSTRAP_DATABASE_URL`, `BOOTSTRAP_ADMIN_URL`: Docker and `Makefile` admin tasks.
  - `TEST_DB` (`course_registration_test`), `TEST_OWNER_DSN`, `TEST_API_DSN`, `TEST_AUTH_DSN`: isolated integration DB.
  - `E2E_DB` (`course_registration_e2e`): isolated Playwright & BFF benchmark DB.
  - `LOAD_DB` (`course_registration_load`), `LOAD_OWNER_DSN`, `LOAD_API_DSN`, `LOAD_AUTH_DSN`, `TEST_POOL` (`16`), `TEST_BURST` (`10000` or `15000`): isolated benchmark DB (completely decoupled from `TEST_*`).

## 2. Local Bootstrap & Run

```bash
make db-up          # Start postgres:19-alpine via docker/compose.local.yaml
make db-bootstrap   # Idempotently create reg_owner, reg_app, reg_auth
make migrate-up     # Apply goose migrations as reg_owner
make db-dev-seed    # Idempotently seed DEV-251, admin, sv01, sv02 on local DB
go run ./cmd/manage bootstrap-admin --username admin --password '<secret>' # Optional out-of-band admin
make run            # Or: make build && ./bin/api
pnpm --dir web dev  # Start Next.js frontend + BFF at http://localhost:3000
```

Production stack template: [docker/compose.prod.yaml](../docker/compose.prod.yaml) (`nginx:1.27-alpine` proxy + [nginx.conf](../docker/nginx.conf) -> `web` [web/Dockerfile](../web/Dockerfile) -> `api` [docker/Dockerfile](../docker/Dockerfile) -> `postgres:19-alpine`).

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
  - `TestAPIContractMatchesMigrations`: `pg_proc` / `pg_attribute` parity against [db/sqlc/00_api_contract.sql](../db/sqlc/00_api_contract.sql) and all 18 `api.*` signatures.
  - `TestAPIEndToEndIntegration`, `TestMilestone1AdminDiscoveryAndTrustedProxyIntegration`, & `Test*RulesIntegration`: 18-endpoint Gin + PostgreSQL 19 E2E, trusted-proxy rate-limit isolation, and business-rule regression coverage.
  - `TestConcurrent*Integration`: concurrent hot-section race, bidirectional switch deadlock check, and login semaphore behavior.
  *(Safety guard: integration tests refuse to truncate a benchmark-seeded database containing `sv%` fixture users.)*

### Frontend Unit, Full-Stack Playwright E2E & BFF Benchmark (`web/`)

Full frontend architecture and recovery details live in [docs/ui.md](ui.md). Note that `web/public/` (`hcmut.png`, `Lock.svg`) must be present in `.next/standalone/public` for standalone runs (automated in [web/Dockerfile](../web/Dockerfile) and [scripts/run_web_e2e.sh](../scripts/run_web_e2e.sh)).

```bash
make web-install    # Install Next.js + Playwright dependencies via pnpm
make web-check      # eslint, tsc --noEmit, Vitest/RTL (5 files, 30 tests), and standalone next build
make web-e2e        # Isolated course_registration_e2e DB -> Go :18080 -> Next.js :13000 -> Playwright (7 specs)
make bench-bff      # Measure Go direct vs Next.js BFF latency (scripts/bench_bff.mjs)
```

Baseline `make bench-bff` measurement (`2026-12-19`, local loopback after M1.6 + new UI port, isolated `course_registration_e2e`, `CONCURRENCY=10`, `READ_ITERATIONS=100` 3-route read bundles, `WRITE_ITERATIONS=20` serial `register + cancel` roundtrips):

| Workload | Go Direct (`:18080`) | Next.js BFF (`:13000 -> :18080`) |
|---|---|---|
| Read bundle (3 GETs/iter, 100x @ 10 conc) | `363.2 RPS` · P50 `19.76ms` · P95 `89.47ms` · P99 `95.52ms` | `93.7 RPS` · P50 `100.08ms` · P95 `148.11ms` · P99 `178.05ms` |
| Write roundtrip (`register` + `cancel`, 20x serial) | `71.1 RPS` · P50 `10.34ms` · P95 `17.78ms` · P99 `52.61ms` | `57.3 RPS` · P50 `17.27ms` · P95 `18.82ms` · P99 `20.74ms` |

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
make migrate-create name=<change_name>   # Never edit applied migrations 00001..00009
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
| `No packages found` in IDE for `*_integration_test.go` / `load_test.go` | `gopls` missing `-tags=integration,load` | Configure `.zed/settings.json` (gitignored) or your editor's `gopls` settings with `"gopls": {"buildFlags": ["-tags=integration,load"]}` |
| `make test-integration` fails with `refusing to run destructive...` | `TEST_OWNER_DSN` points to a `seed.sql` benchmark DB | Reset `TEST_DB` (`course_registration_test`) via `make db-test-reset` |
| Host `psql` `\l` fails against PostgreSQL 19 | Older local `psql` (< 17) queries removed `daticulocale` column in `\l` | Use standard SQL (`SELECT datname FROM pg_database;`) or container `psql` inside `postgres:19-alpine` |
