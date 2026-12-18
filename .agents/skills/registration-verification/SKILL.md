---
name: registration-verification
description: Use when verifying changes before completion, debugging failing tests, or running unit, integration, load, or binary smoke checks in this repository.
---

# Registration Verification Ladder

Use alongside `superpowers:verification-before-completion`. Reference [docs/runbook.md](../../../docs/runbook.md) for environment variables and failure triage.

## Guardrails

- **Never** run `db-test-*`, `test-sql`, `test-integration`, `db-load-*`, or `test-load` against the development DB (`POSTGRES_DB`) or the sibling isolated DB (`Makefile` enforces target guards).
- **Never** run `make test-load` against a dirty database; `TestBurst` requires `LOAD_DB` freshly reset and seeded via `make db-load-reset && make db-load-seed`.
- **Never** add `t.Skip` env checks inside untagged unit tests; use `//go:build integration` or `//go:build load`.
- **Never** claim runtime or DB behavior as verified using only documentation checks or `test-compile-all`.

## Standardized 4 Verification Tiers

1. **Tier 1 — Fast Static & Unit Gate (no DB required, PR CI)**:
   ```bash
   make check
   ```
   Runs `fmt-check`, `vet`, `docs-check`, `test-race`, `test-compile-all`, and `build`.

2. **Tier 2 — Database & API Integration Gate (isolated `TEST_DB`, PR CI)**:
   ```bash
   make db-test-reset
   make db-test-roundtrip
   make test-sql
   make test-integration
   ```
   Verifies clean migration `up -> down-to 0 -> up`, the self-contained PostgreSQL regression suite ([db/tests/03_kiem_thu.sql](../../../db/tests/03_kiem_thu.sql)), dual-pool privileges (`TestStoreIntegration`), `db/sqlc/` parity (`TestAPIContractMatchesMigrations`), full HTTP/DB rule coverage (`TestAPIEndToEndIntegration`, `Test*RulesIntegration`), and concurrent race/deadlock checks (`TestConcurrent*Integration`).

3. **Tier 3 — Runtime Binary Smoke Gate**:
   Build `./bin/api`, start it against `DATABASE_URL` (`reg_app`) and `AUTH_DATABASE_URL` (`reg_auth`), verify HTTP `200` on `/health` and `/api/v1/health`, verify `404` `{"code":"route_not_found","error":"route not found"}`, and verify clean exit (`<= 10s`) on `SIGTERM`.

4. **Tier 4 — Concurrency & Load Benchmark Gate (isolated `LOAD_DB`, manual only)**:
   ```bash
   make db-load-reset
   make db-load-seed
   TEST_BURST=10000 make test-load
   ```
   Uses [db/fixtures/seed.sql](../../../db/fixtures/seed.sql) (`50,000` students/enrollments). Reset and re-seed via `make db-load-reset && make db-load-seed` before re-running or switching to `TEST_BURST=15000`. Assert `drift=0` and exact seat counts (`120` in `hot`).
