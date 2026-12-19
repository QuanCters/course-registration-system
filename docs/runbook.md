# Operations & Verification Runbook

## 1. Environment Variables

Runtime code reads environment variables **only** in [internal/config/config.go](../internal/config/config.go) and never auto-loads `.env`. See [.env.example](../.env.example) for local defaults.

- **Runtime (`internal/config`)**: `PORT` (`8080`), `GIN_MODE` (`debug`), `DATABASE_URL` (`reg_app`), `AUTH_DATABASE_URL` (`reg_auth`), `DB_MAX_CONNS` (`16`), `AUTH_DB_MAX_CONNS` (`2`), `MAX_PASSWORD_HASHES` (`4`), `LOGIN_RATE_LIMIT_RPS` (`20`), `LOGIN_RATE_LIMIT_BURST` (`40`), `REGISTRATION_WRITE_TIMEOUT` (`23s`), `HTTP_WRITE_TIMEOUT` (`25s`), `TRUSTED_PROXY_CIDRS` (`""` -> `SetTrustedProxies(nil)`).
- **Web BFF & Client (`web/`)**: `GO_API_BASE_URL` (`http://127.0.0.1:8080`), `APP_ORIGIN`, `BFF_TRUST_PROXY` (`"true"` behind nginx), `AUTH_COOKIE_SECURE` (`"true"` in HTTPS prod; `"false"` only on local HTTP), `BFF_MUTATION_TIMEOUT_MS` (`28000`), `CLIENT_MUTATION_TIMEOUT_MS` / `NEXT_PUBLIC_MUTATION_TIMEOUT_MS` (`35000`; paired with `32s` `proxy_read_timeout` in [nginx.conf](../docker/nginx.conf)).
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
make web-check      # eslint, tsc --noEmit, Vitest/RTL (5 files, 42 tests), and standalone next build
make web-e2e        # Isolated course_registration_e2e DB -> Go :18080 -> Next.js :13000 -> Playwright (8 specs)
make bench-bff      # Measure Go direct vs Next.js BFF latency with request_id (scripts/bench_bff.mjs)
```

Baseline `make bench-bff` measurement (`2026-12-19`, with `request_id` + migration `00010` on isolated `course_registration_e2e`, `CONCURRENCY=10`, `READ_ITERATIONS=100` 3-route read bundles, `WRITE_ITERATIONS=20` serial `register + cancel` roundtrips — reporting both **iterations/s** and equivalent **HTTP req/s**):

| Workload | Go Direct (`:18080`) | Next.js BFF (`:13000 -> :18080`) |
|---|---|---|
| Read bundle (3 GETs/iter, 100x @ 10 conc) | `329.5 iter/s` (`988.5 HTTP req/s`) · P50 `23.01ms` · P95 `87.67ms` · P99 `97.14ms` | `85.5 iter/s` (`256.5 HTTP req/s`) · P50 `110.18ms` · P95 `172.40ms` · P99 `176.27ms` |
| Write roundtrip (`register` + `cancel` w/ `request_id`, 20x serial) | `66.7 iter/s` (`133.4 HTTP req/s`) · P50 `11.33ms` · P95 `20.60ms` · P99 `47.12ms` | `54.3 iter/s` (`108.6 HTTP req/s`) · P50 `17.88ms` · P95 `20.39ms` · P99 `20.92ms` |

*(Note: `scripts/bench_bff.mjs` now explicitly consumes every read GET response body via `arrayBuffer()` and outputs both `iterPerSec` and `httpRps`.)*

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

Baseline `TEST_BURST=10000 make test-load` (`2026-12-19`, `pool=16`, `timeout=23s`, with per-request `request_id` + migration `00010`):
- `spread` (distributed sections): `p50=5.258s`, `p95=9.749s`, `p99=10.207s`, `last=10.308s`, `counts=00000:10000`, `drift=0`.
- `hot` (10,000 concurrent calls to one offering lock): `p50=10.451s`, `p95=19.734s`, `p99=20.562s`, `last=20.780s`, `counts=00000:120, P1005:9870, P1006:10`, `drift=0`.

**Benchmark interpretation & timeout budget notes:**
- `make test-load` exercises the Go `httptest` router + `pgxpool` directly (`pool=16`, enforcing `REGISTRATION_WRITE_TIMEOUT=23s` via `config.Load()`) without browser/BFF HTTP sockets; `make bench-bff` compares loopback HTTP overhead (100 concurrent 3-GET bundles + 20 serial single-student writes) and does **not** simulate 10,000+ concurrent multi-student writes through Next.js.
- Under extreme single-section contention (`hot`, `10,000` concurrent writes), tail latency (`20.780s`) stays inside the default `23s` Go write context timeout (`REGISTRATION_WRITE_TIMEOUT`) / `25s` Go `HTTP_WRITE_TIMEOUT` / `28s` BFF / `32s` Nginx / `35s` Browser ladder, whereas a `15,000` single-section burst would trigger `504 gateway_timeout` (`request_id` recovery) unless timeouts or DB pool/contention tuning are adjusted after deployment-target load testing.

## 4. Schema & Codegen Workflow

```bash
make migrate-create name=<change_name>   # Never edit applied migrations 00001..00010
make migrate-up
make sqlc                                # Regenerates internal/database/*.go from db/sqlc/ & db/queries/
make check
make db-test-reset && make db-test-roundtrip && make test-sql && make test-integration
```

Never run [db/sqlc/00_api_contract.sql](../db/sqlc/00_api_contract.sql) against PostgreSQL.

### Controlled Upgrade Procedure (`00009` -> `00010` and breaking SQL function signature changes)

Migration `00010` changes `api.cancel_enrollment` from `RETURNS void` to `RETURNS TABLE(accepted boolean, result_code text, detail text)`. Running a **pre-`00010`** Go binary against a `00010` database causes the old `Exec()` call to ignore `accepted = false` and return HTTP `204` even when the cancellation was rejected (`P1001`/`P1018`). Always deploy breaking migrations using a controlled stop-the-world window:

1. Pause incoming write traffic (maintenance mode at Nginx/ingress).
2. Wait for in-flight HTTP requests to finish draining.
3. Stop all old API instances completely.
4. Run `make migrate-up` (`goose` applies `00010`, including backfill of legacy `00008` outcomes from `audit.registration_receipts`/`enrollment_id`).
5. Start the new API binary matching the migrated schema.
6. Smoke-test `register`, accepted `cancel` (`204`), and rejected `cancel` (`409`).
7. Re-open write traffic.

*(Note: running `goose down` on `00010` drops the captured parameter columns `section_id`, `lab_id`, `existing_id`, `target_enrollment_id`; pre-receipt rejected rows cannot be re-backfilled on a subsequent `Up` and fall back to `has_request_params = false` compatibility.)*

## 5. Common Failures & Triage

| Symptom / Code | Likely Cause | Fix |
|---|---|---|
| `00006_api_grants.sql` fails on `migrate-up` | `reg_app` or `reg_auth` missing | Run `make db-bootstrap` before `make migrate-up` |
| SQLSTATE `42501` from app or auth pool | Missing grant migration, wrong DSN (`reg_auth` vs `reg_app`), or staff account lacks `student_id` | Check `DATABASE_URL` vs `AUTH_DATABASE_URL`, add a new grant migration, or verify user role/student profile |
| `409 P1001` / `P1014` during testing | `registration.registration_periods` window closed or `adjustment` phase blocks `register` | Set `opens_at`/`closes_at` on the desired phase in `registration.registration_periods` |
| `No packages found` in IDE for `*_integration_test.go` / `load_test.go` | `gopls` missing `-tags=integration,load` | Configure `.zed/settings.json` (gitignored) or your editor's `gopls` settings with `"gopls": {"buildFlags": ["-tags=integration,load"]}` |
| `make test-integration` fails with `refusing to run destructive...` | `TEST_OWNER_DSN` points to a `seed.sql` benchmark DB | Reset `TEST_DB` (`course_registration_test`) via `make db-test-reset` |
| Host `psql` `\l` fails against PostgreSQL 19 | Older local `psql` (< 17) queries removed `daticulocale` column in `\l` | Use standard SQL (`SELECT datname FROM pg_database;`) or container `psql` inside `postgres:19-alpine` |
