# AGENTS.md

Operating guide for `course-registration-system` (Go `1.26.12`, Gin `v1.12.0`, `pgx/v5`, PostgreSQL `19-alpine`). Keep this file concise; deep references live in `docs/`.

## Documentation & Harness Map

- [docs/architecture.md](docs/architecture.md): layered package map, dependency boundaries, dual-pool isolation, retry policy, and spec deviations.
- [docs/database.md](docs/database.md): 8 PostgreSQL schemas, immutable `00001`–`00010` migrations, role grants, per-operation lock order, and `sqlc` vs `DBTX` contract.
- [docs/business-rules.md](docs/business-rules.md): stable rule IDs (`BR-*`), verification status (`VERIFIED`/`PARTIAL`/`UNTESTED`/`PLANNED`), SQLSTATE/`P1xxx` codes, and linked regression tests.
- [docs/api-contracts.md](docs/api-contracts.md): `/health` + 17 `/api/v1/*` HTTP contracts, strict JSON rules, and error mapping.
- [docs/ui.md](docs/ui.md): Next.js frontend UI architecture, visual design tokens, workspace flows, BFF security boundary, and `request_id` recovery (see also [web/AGENTS.md](web/AGENTS.md)).
- [docs/runbook.md](docs/runbook.md): environment variables, bootstrap/migrations, 4-tier verification, self-contained fixtures, and triage.
- [docs/superpowers/](docs/superpowers/specs/2026-12-17-postgres-registration-integration-design.md): historical design spec & implementation plan (`2026-12-17`); treat `docs/*.md` and checked-in code as current truth.
- Repo skills in `.agents/skills/`: [go-best-practices](.agents/skills/go-best-practices/SKILL.md), [database-change](.agents/skills/database-change/SKILL.md), [api-extension](.agents/skills/api-extension/SKILL.md), and [registration-verification](.agents/skills/registration-verification/SKILL.md).

## Core Stance & Conventions

- Converge to one implementation path; remove dead code, unused exports, commented-out blocks, and stale docs.
- Keep types and helpers inside `internal/` and unexported by default; export only when callers outside the package need them.
- Follow `.agents/skills/go-best-practices/SKILL.md`: lowercase singular packages without underscores (`admin`, `config`, `dao`, `database`, `entity`, `handler`, `httpx`, `middleware`, `router`, `service`), `snake_case.go` filenames, consumer-side narrow interfaces (`-er` for single-method interfaces), distinct domain IDs in `internal/entity/`, `ctx context.Context` first across I/O boundaries, and `log/slog` (never `fmt.Println`/`log.Printf`).
- Response payloads: use `httpx.ErrorResponse` (`{"code","error"}`) across `NoRoute`, `NoMethod`, middleware, and `httpx.WriteError`; use `receiptResponse` on `POST /api/v1/registrations`; reserve `gin.H` for `HealthHandler`.

## Non-Negotiable Invariants

- **Handler & strict JSON safety**: always decode JSON request bodies via `httpx.DecodeStrictJSON` (`8192` bytes, `DisallowUnknownFields`, single JSON object); never use `Bind*` or `ShouldBindJSON` for JSON bodies (use `ShouldBindQuery`/`ShouldBindUri` only if non-JSON binding is added). Never pass `*gin.Context` below handlers or into goroutines.
- **Single config & proxy boundary**: read runtime env vars only in `internal/config/` (`REGISTRATION_WRITE_TIMEOUT=23s`, `HTTP_WRITE_TIMEOUT=25s` defaults); never auto-load `.env` and never read `MIGRATION_DATABASE_URL`, `BOOTSTRAP_*`, `TEST_*`, or `LOAD_*` in `internal/config/`. Keep `SetTrustedProxies(nil)` when `TRUSTED_PROXY_CIDRS` is empty (explicit proxy CIDRs must be configured explicitly) and keep `middleware.MaxBodySize(httpx.MaxJSONBodyBytes)` on `/api/v1`.
- **Dual pools & least privilege**: `DATABASE_URL` (`reg_app`, `DB_MAX_CONNS=16`) backs `appStore`; `AUTH_DATABASE_URL` (`reg_auth`, `AUTH_DB_MAX_CONNS=2`) backs `authStore` solely for `api.login_material` and `api.open_session`; `MIGRATION_DATABASE_URL` (`reg_owner`) is `goose`/test-only.
- **Zero-DB `BearerAuth` & DB RBAC**: `middleware.BearerAuth()` parses 32-byte raw base64url tokens and stores SHA-256 `SessionDigest` in context without querying DB; `iam.require_actor` enforces session, `auth_version`, expiry, and permissions inside PostgreSQL.
- **Immutable applied migrations & hybrid `sqlc`/`pgx`**: never edit already-applied migrations (`00001`–`00010`); introduce new numbered migrations via `make migrate-create`. Call the 9 supported `api.*` functions via `database.Querier` (`db/queries/` + `db/sqlc/`) and the 9 `RETURNS TABLE` functions (`login_material`, `me`, `semesters`, `offerings`, `request_section`, `cancel_enrollment`, `registration_request_status`, `my_enrollments`, `my_enrollment_details`) via `database.DBTX`. Never execute `db/sqlc/00_api_contract.sql` against PostgreSQL.
- **No retry on `request_section`**: `httpx.RetryOnSerializationConflict` (`40001`) is allowed only on read queries and `cancel_underfilled`; **never** retry `POST /api/v1/registrations` or `POST /api/v1/registrations/cancel`.
- **Atomic invariants & bounded auth**: capacity, prerequisites, schedule conflicts, and duplicate checks run atomically inside PostgreSQL (`api.request_section`), never as Go check-then-act. `IAMService.Login` bounds Argon2id with `MAX_PASSWORD_HASHES` and runs a dummy check on unknown users.
- **Test tier isolation**: untagged `make test` must remain DB-free (never use `t.Skip` env hacks); isolate integration (`TEST_DB`) and load (`LOAD_DB`) via `//go:build integration` and `//go:build load`.

## 4-Tier Validation Commands

- **Tier 1 — Fast Static & Unit Gate (no DB, PR CI)**: `make check` (`fmt-check`, `vet`, `docs-check`, `test-race`, `test-compile-all`, `build`). While iterating: `go test ./internal/<pkg>/...`.
- **Tier 2 — Database & API Integration Gate (isolated `TEST_DB`, PR CI)**: `make db-test-reset && make db-test-roundtrip && make test-sql && make test-integration`.
- **Tier 3 — Runtime Binary Smoke Gate**: build `bin/api`, start against isolated DB pools, verify `GET /health` + `GET /api/v1/health` (`200`), `404` JSON payload, and clean `SIGTERM` shutdown (`<= 10s`).
- **Tier 4 — Concurrency & Load Benchmark Gate (isolated `LOAD_DB`, manual only)**: `make db-load-reset && make db-load-seed && TEST_BURST=10000 make test-load`.
- **Schema / query changes**: `make migrate-create name=<name>`, apply to `TEST_DB`, `make sqlc`, then run Tier 1 + Tier 2.
