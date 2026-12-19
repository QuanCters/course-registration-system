# System Architecture

This document describes the current production architecture of `course-registration-system` (Go `1.26.12`, Gin `v1.12.0`, `pgx/v5`, PostgreSQL `19-alpine`) and records verified changes from the original [2026-12-17 design spec](superpowers/specs/2026-12-17-postgres-registration-integration-design.md).

## 1. Architectural Thesis

- **PostgreSQL owns domain invariants and concurrency**: all 8 schemas, 18 `api.*` entrypoints, RBAC/session validation (`iam.require_actor`), atomic seat accounting, prerequisite/credit/schedule checks, and audit receipts execute inside PostgreSQL `SECURITY DEFINER` functions.
- **Go owns HTTP transport, auth hashing, and boundary safety**: Gin handles routing, strict JSON decoding, IP rate limiting, bounded Argon2id verification, structured logging (`slog`), dual-pool lifecycle, and SQLSTATE-to-HTTP error mapping.
- **Single-path horizontal layers**: after the `2026-12-18` refactor, the codebase converges on layered `internal/` packages (`entity`, `dao`, `service`, `handler`, `router`, `server`) plus the self-contained `internal/admin/` feature package.

```mermaid
flowchart LR
  Client -->|"HTTP via nginx -> web BFF"| Router["internal/router (RequestID, Logger, Recovery, MaxBodySize)"]
  Router -->|"POST /login (LoginRateLimit)"| IAMH["handler.IAMHandler"]
  Router -->|"Authenticated routes (BearerAuth -> SessionDigest)"| AuthGroup["Authenticated Handlers / admin.Handler"]
  IAMH --> IAMS["service.IAMService (Argon2id + maxHashes semaphore)"]
  AuthGroup --> Services["service.{Scheduling,Registration}Service / admin.Service"]
  IAMS -->|"login_material, open_session"| AuthPool["authStore (reg_auth, AUTH_DB_MAX_CONNS=2)"]
  IAMS -->|"logout"| AppPool["appStore (reg_app, DB_MAX_CONNS=16)"]
  Services --> DAO["internal/dao (sqlc Querier + pgx DBTX)"]
  DAO --> AppPool
  AuthPool --> PG["PostgreSQL 19 (api.* SECURITY DEFINER)"]
  AppPool --> PG
```

## 2. Package Map & Dependency Direction

| Package | Responsibility | Allowed Dependencies |
|---|---|---|
| `cmd/api` | Minimal CLI entrypoint calling `server.Run()` | `internal/server` |
| `cmd/manage` | Out-of-band CLI for `bootstrap-admin` and `seed-dev` (`MIGRATION_DATABASE_URL`) | `entity` |
| `internal/server` | Config loading, dual `database.Store` lifecycle, `http.Server` timeouts, graceful `SIGINT`/`SIGTERM` shutdown, DI wiring (`NewHandler`), E2E & load tests | `config`, `database`, `dao`, `service`, `admin`, `handler`, `router` |
| `internal/router` | Gin engine setup (`New` / `NewWithError`), `TRUSTED_PROXY_CIDRS` (`nil` when empty), `HandleMethodNotAllowed`, `NoRoute`/`NoMethod`, middleware attachment, route registration | `admin`, `handler`, `httpx`, `middleware` |
| `internal/handler` | HTTP DTOs, `DecodeStrictJSON`, `ParsePositiveID`, `HealthHandler`, `IAMHandler`, `SchedulingHandler`, `RegistrationHandler` | `entity`, `httpx`, `middleware`, `service` |
| `internal/admin` | Self-contained admin endpoints (`POST /admin/users`, `PUT/DELETE /admin/users/:id/student`, `PUT /admin/users/:id/roles/:role`) | `entity`, `httpx`, `middleware` |
| `internal/service` | Business validation (`> 0` IDs, non-blank reason), consumer-side `Store` interfaces, Argon2id hashing/verification with `MAX_PASSWORD_HASHES` semaphore + dummy hash | `entity`, `httpx`, `middleware` |
| `internal/dao` | `IAMDAO`, `SchedulingDAO`, `RegistrationDAO`; calls 9 `sqlc` methods on `database.Querier` and 9 table-returning functions on `database.DBTX`; `40001` retry on safe reads & `cancel_underfilled` | `database`, `entity`, `httpx`, `middleware` |
| `internal/entity` | Distinct domain IDs (`UserID`, `AuthVersion`, `RoleCode`, `OfferingID`, `SectionID`, `LabID`, `SemesterID`, `EnrollmentID`, `StudentID`, `CourseID`), `ErrInvalidCredentials`, domain structs | stdlib only |
| `internal/database` | `NewPool`, `Store` (`Queries()`, `DB()`, `Ping`, `WithTx`, `Close`), `sqlc`-generated `Queries` & models, contract/pool integration tests | `config` (in integration test) |
| `internal/httpx` | `ErrorResponse`, sentinel errors (`ErrInvalidRequest`..`ErrRateLimited`), `WriteError`, `DecodeStrictJSON` (`8192` bytes), `ParsePositiveID`, `RetryOnSerializationConflict` | `gin`, `pgconn` |
| `internal/middleware` | `RequestID`, `Logger` (`slog`), `Recovery`, `MaxBodySize`, `LoginRateLimit` (lazy-evicting token bucket), `BearerAuth` (zero-DB base64url + SHA-256 `SessionDigest`) | `httpx` |
| `internal/config` | Process env loading & validation (`Load`); never reads `.env`, `MIGRATION_DATABASE_URL`, `BOOTSTRAP_*`, or `TEST_*` | `pgxpool` |

Supporting top-level directories:
- `db/`: role bootstrap ([db/init/01_create_roles.sql](../db/init/01_create_roles.sql)), authoritative `goose` migrations ([db/migrations/](../db/migrations/)), and `sqlc` codegen inputs ([db/queries/](../db/queries/), [db/sqlc/](../db/sqlc/)).
- `docker/`: local PostgreSQL 19 Compose ([compose.local.yaml](../docker/compose.local.yaml)), production Compose ([compose.prod.yaml](../docker/compose.prod.yaml)), and multi-stage Go builder ([Dockerfile](../docker/Dockerfile)).
- `web/`: Next.js App Router + thin BFF proxy ([docs/ui.md](ui.md), [web/README.md](../web/README.md), [web/AGENTS.md](../web/AGENTS.md)); deployed independently and never embedded or served by `cmd/api`.

## 3. Trust Boundaries & Runtime Isolation

1. **Three PostgreSQL role tiers**:
   - `reg_owner` (`MIGRATION_DATABASE_URL`): owns all schemas/tables/functions, used strictly by `goose` migrations and test setup; never opened by `cmd/api`.
   - `reg_auth` (`AUTH_DATABASE_URL`, `AUTH_DB_MAX_CONNS=2`): `USAGE ON SCHEMA api` + `EXECUTE` on `api.login_material` and `api.open_session` only. Isolates login spikes from registration traffic.
   - `reg_app` (`DATABASE_URL`, `DB_MAX_CONNS=16`): `USAGE ON SCHEMA api` + `EXECUTE` on the remaining 16 `api.*` functions. Direct table access returns `42501`.
2. **Zero-DB `BearerAuth` + DB-enforced RBAC**:
   - `middleware.BearerAuth()` rejects missing/malformed headers or non-32-byte raw base64url tokens in memory, hashes the token with SHA-256 into `middleware.SessionDigest`, and stores it via an unexported context key.
   - Every authenticated `api.*` call invokes `iam.require_actor(p_digest, p_permission)` inside PostgreSQL, avoiding a second DB round-trip in middleware.
3. **Bounded CPU & rate limiting**:
   - `LoginRateLimit` applies a per-IP token bucket (`c.ClientIP()`, defaulting to `SetTrustedProxies(nil)` unless `TRUSTED_PROXY_CIDRS` explicitly trusts internal proxy CIDRs) on `POST /api/v1/login` only, using mutex-guarded lazy eviction and a `4096`-bucket cap (no background goroutine).
   - `IAMService.Login` bounds concurrent Argon2id checks with `MAX_PASSWORD_HASHES` (default `4`), returning `httpx.ErrRateLimited` (`429`) when full, and verifies against a precomputed `dummyHash` for unknown users.
4. **No secret leakage & strict inputs**:
   - `Logger` logs `request_id`, `method`, `c.FullPath()`, `status`, `latency_ms`, and `client_ip`—never `Authorization`, bearer tokens, passwords, query strings, or request bodies.
   - `DecodeStrictJSON` enforces `8192` bytes, `DisallowUnknownFields()`, and rejects trailing JSON values (blocking mass-assignment attempts like `student_id`).

## 4. Database Access & Retry Policy

- **Hybrid `sqlc` + `pgx` (`DBTX`)**: `sqlc v1.31.1` generates typed code for the 9 supported `api.*` functions from [db/sqlc/00_api_contract.sql](../db/sqlc/00_api_contract.sql) and [db/queries/api.sql](../db/queries/api.sql). The 9 `RETURNS TABLE(...)` / multi-row set-returning functions (`api.login_material`, `api.me`, `api.semesters`, `api.offerings`, `api.request_section`, `api.cancel_enrollment`, `api.registration_request_status`, `api.my_enrollments`, `api.my_enrollment_details`) are queried directly via `database.DBTX` in `internal/dao/`.
- **Retry on `40001` (`httpx.RetryOnSerializationConflict`)**:
  - Enabled (up to 3 attempts, 5–15ms jittered backoff) only for read queries (`IAMDAO.Me`, `SchedulingDAO.ListSemesters`, `SchedulingDAO.ListOfferings`, `SchedulingDAO.ListClassOptions`, `RegistrationDAO.GetRegistrationRequestStatus`, `RegistrationDAO.ListMyEnrollments`, `RegistrationDAO.ListMyEnrollmentDetails`, `RegistrationDAO.ListUnderfilledSections`, `RegistrationDAO.ListCorequisiteReviews`) and `RegistrationDAO.CancelUnderfilled`.
  - **Forbidden** on `RegistrationDAO.RequestSection` (`POST /api/v1/registrations`), `CancelEnrollment`, and `IAMDAO` auth calls to prevent duplicate turn numbers/receipts or ambiguous commits.

## 5. Deviations from the 2026-12-17 Design Spec

The PostgreSQL schema, 11 initial `api.*` contracts (extended to 18 in `00007`–`00008` and hardened for idempotency/outcomes in `00010`), dual pools, and HTTP behavior match the approved design. The following structural/naming changes occurred during implementation and the `2026-12-18` refactor:

| Area | Approved Design (`2026-12-17`) | Actual Implementation |
|---|---|---|
| Go package layout | Vertical `internal/modules/{iam,scheduling,registration}` + `internal/server/router.go` | Layered `internal/{entity,dao,service,handler,router,server}` + `internal/admin/` |
| Entrypoint & server wiring | `cmd/api/main.go` opens pools and wires router directly; `server.NewRouter(RouterDeps)` | `cmd/api/main.go` delegates to `server.Run()`; `server.NewHandler` wires stores into `router.New(router.Deps)` |
| Token & error symbols | `iam.SessionDigest`, `ErrTooManyAuthAttempts`, exported `ReceiptResponse` | `middleware.SessionDigest`, `httpx.ErrRateLimited` (`429`), unexported registration DTOs (`receiptResponse`) |
| Docker & web BFF | Root `compose.yaml`; no `web/` | `docker/{compose.local.yaml,compose.prod.yaml,Dockerfile,nginx.conf}` + Next.js App Router + BFF in `web/` ([docs/ui.md](ui.md)) |
| Test isolation & fixtures | `TEST_*_DSN` env vars; references external `03_kiem_thu.sql` & `seed.sql` | `Makefile` isolates `TEST_DB` (`course_registration_test`), `LOAD_DB` (`course_registration_load`), and `E2E_DB` (`course_registration_e2e`); `db/tests/03_kiem_thu.sql` and `db/fixtures/seed.sql` live in-repo alongside `cmd/manage seed-dev` |
| Admin cancellation audit | `confirmed_by` text column on `section_cancellations` | `00005_iam_and_api.sql` also adds `confirmed_by_user_id bigint REFERENCES iam.users(id)` populated by `api.cancel_underfilled` |
| CI integration | Assumed existing CI | [.github/workflows/ci.yml](../.github/workflows/ci.yml) runs `check`, `integration`, `web`, and `e2e` jobs |
