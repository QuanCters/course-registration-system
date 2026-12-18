# AGENTS.md

Use this file as the local operating guide for `course-registration-system` (Go `1.26.12`, Gin `v1.12.0`). Prefer the checked-in code and this guide over older conventions, and update this file whenever the repository layout, commands, or rules change.

## Core stance

- Converge to one implementation path instead of keeping parallel wrappers, shims, or compatibility layers.
- Remove dead code, unused exports, commented-out blocks, and stale docs or comments instead of leaving them behind.
- Keep types and helpers inside `internal/` and unexported by default; export symbols only when callers outside the package need them.
- Fix bugs and refactors at the owning abstraction rather than layering downstream workarounds.

## Repository layout

- `cmd/api/main.go`: Go CLI entrypoint delegating process startup and shutdown to `server.Run()`.
- `internal/config/`: process environment loading (`PORT`, `GIN_MODE`, `DATABASE_URL`, `AUTH_DATABASE_URL`, `DB_MAX_CONNS`, `AUTH_DB_MAX_CONNS`, `MAX_PASSWORD_HASHES`, `LOGIN_RATE_LIMIT_RPS`, `LOGIN_RATE_LIMIT_BURST`) and unit tests. Never auto-loads `.env`. `MIGRATION_DATABASE_URL`, `BOOTSTRAP_*`, and `TEST_*` must stay strictly outside `internal/config/`.
- `internal/database/`: `pgxpool` connection setup (`NewPool`), `Store` wrapper (`Queries()`, `DB()`, `Ping`, `WithTx`), `sqlc`-generated queries (`api.sql.go`, `health.sql.go`, `models.go`, `querier.go`), and pool/contract integration tests.
- `internal/entity/`: shared Go domain entities, sentinel errors (`ErrInvalidCredentials`), and distinct domain ID/unit types (`UserID`, `AuthVersion`, `RoleCode`, `OfferingID`, `SectionID`, `LabID`, `SemesterID`, `EnrollmentID`, `StudentID`, `CourseID`).
- `internal/dao/`: Go data-access layer (`IAMDAO`, `SchedulingDAO`, `RegistrationDAO`) and persistence-facing helpers invoking PostgreSQL `api.*` functions via `database.Querier` and `database.DBTX`.
- `internal/httpx/`: shared HTTP and PostgreSQL boundary helpers — `ErrorResponse` (`{"code","error"}`), `WriteError` (sentinel errors + SQLSTATE `22004`, `28000`, `42501`, `40001`, `P1*`), `DecodeStrictJSON` (`MaxJSONBodyBytes = 8192`, `DisallowUnknownFields`), `ParsePositiveID`, and `RetryOnSerializationConflict` (`40001`).
- `internal/middleware/`: Gin HTTP middleware — `RequestID`, `Logger` (`slog`), `Recovery` (JSON 500 `ErrorResponse`), `MaxBodySize`, `LoginRateLimit` (per-IP token bucket with lazy eviction), and `BearerAuth` (strict 32-byte raw base64url parsing + SHA-256 `SessionDigest` stored on request context without DB queries).
- `internal/service/`: business services (`IAMService`, `SchedulingService`, `RegistrationService`), consumer-side store interfaces (`IAMStore`, `SchedulingStore`, `RegistrationStore`), Argon2id password hashing/verification, and unit tests.
- `internal/admin/`: admin route registration (`RegisterRoutes`), HTTP handler (`Handler.SetRole`), role-management service (`Service`, `Store`), and unit tests.
- `internal/handler/`: HTTP handlers (`HealthHandler`, `IAMHandler`, `SchedulingHandler`, `RegistrationHandler`), request/response DTOs, and handler unit tests.
- `internal/router/`: HTTP route registration (`New(deps Deps) *gin.Engine`), `SetTrustedProxies(nil)`, `HandleMethodNotAllowed = true`, JSON `ErrorResponse` for `NoRoute`/`NoMethod`, `/health`, `/api/v1/health`, `/api/v1` route group with `MaxBodySize`, and router unit tests.
- `internal/server/`: server bootstrap and config wiring (`NewHandler`, `Run`), dual `database.NewPool`/`NewStore` lifecycle (`appStore` + `authStore`), explicit `http.Server` timeouts (`ReadHeaderTimeout: 5s`, `ReadTimeout: 10s`, `WriteTimeout: 15s`, `IdleTimeout: 60s`), `signal.NotifyContext`, `10s` graceful shutdown, plus E2E integration (`api_integration_test.go`) and burst load (`load_test.go`) tests.
- `web/`: minimal static frontend placeholder (`index.html`, `README.md`).
- `docker/`: local (`compose.local.yaml`) and production (`compose.prod.yaml`, `Dockerfile`) container definitions; `compose.local.yaml` mounts `../db/init/` on fresh PostgreSQL 19 initialization.
- `db/init/`: `01_create_roles.sql` idempotent bootstrap creating `reg_owner`, `reg_app`, and `reg_auth` roles and revoking `CREATE ON SCHEMA public FROM PUBLIC`.
- `db/migrations/`: `goose` SQL migrations `00001_academic.sql`–`00006_api_grants.sql` defining the authoritative PostgreSQL schema (8 schemas: `academic`, `catalog`, `scheduling`, `policy`, `registration`, `iam`, `audit`, `api`, and 11 `api.*` functions).
- `db/queries/` and `db/sqlc/`: `api.sql`, `health.sql`, and `00_api_contract.sql` configured via `sqlc.yaml`. `db/sqlc/00_api_contract.sql` is **codegen-only for `sqlc generate`** and must NEVER be executed against live PostgreSQL (`internal/database/contract_integration_test.go` verifies it stays aligned with live DB signatures).

## Go and Gin conventions

Follow `.agents/skills/go-best-practices/SKILL.md` for Go and Gin edits. Keep these project-wide defaults consistent:

- **Packages and files**: lowercase singular packages without underscores (`admin`, `config`, `dao`, `database`, `entity`, `handler`, `httpx`, `middleware`, `router`, `server`, `service`; avoid `util`, `common`, `base`). Use lowercase `snake_case.go` filenames (`health.go`, `router.go`, `request_id.go`, `config_test.go`), omitting redundant layer suffixes unless disambiguating multiple files in one package.
- **Types and interfaces**: CamelCase exported types (`Config`, `SessionDigest`, `HealthHandler`). Name single-method interfaces with `-er` (`DBPinger`), define narrow interfaces at the consumer (`IAMStore`, `SchedulingStore`, `RegistrationStore`, `admin.Store`), and return concrete structs from constructors. Define distinct domain ID and unit types (`UserID`, `OfferingID`, `SectionID`, `EnrollmentID`, etc.) in `internal/entity/` instead of bare `int64` or `string` primitives.
- **Functions, constants, errors**: CamelCase functions starting with a verb (`Load`, `New`, `DecodeStrictJSON`), with `Is`/`Has`/`Can` prefixes for booleans. Use typed CamelCase constants and `Err...` sentinel errors (`ErrInvalidRequest`, `ErrUnauthorized`, `ErrForbidden`, `ErrNotFound`, `ErrConflict`, `ErrRateLimited`) wrapped with `fmt.Errorf("op: %w", err)`. Keep acronym casing consistent (`HTTP`, `ID`, `URL`, `JSON`, `IAM`, `RPS`).
- **Response payloads**: use `httpx.ErrorResponse` (`{"code","error"}`) across `NoRoute`, `NoMethod`, middleware, and `httpx.WriteError`; return `receiptResponse` (`turn_no`, `accepted`, `result_code`, `detail`, `enrollment_id`, `policy_code`) on `POST /api/v1/registrations`; reserve `gin.H` for `HealthHandler` (`{"status", "service"}`).
- **Boundaries and logging**: never pass `*gin.Context` below HTTP handlers. Pass `ctx context.Context` as the first parameter across I/O boundaries. Use explicit request and response DTO structs. Use `log/slog` instead of `fmt.Println` or `log.Printf`.

## Runtime, concurrency, database, and domain traps

- **Always `httpx.DecodeStrictJSON` or `ShouldBind*`, never `Bind*`**: `Bind*` silently writes `400` and aborts outside centralized JSON error mapping.
- **Never share `*gin.Context` with goroutines**: Gin pools and recycles `*gin.Context` once a handler returns. Extract plain values (or call `c.Copy()`), detach cancellation with `context.WithoutCancel`, set a bounded timeout, and recover panics.
- **Single config and proxy boundary**: read runtime environment variables only inside `internal/config/`, never via scattered `os.Getenv` calls. Keep `MIGRATION_DATABASE_URL`, `BOOTSTRAP_*`, and `TEST_*` outside `internal/config/`. Keep `SetTrustedProxies(nil)` until explicit proxy CIDRs are configured, and enforce `middleware.MaxBodySize(httpx.MaxJSONBodyBytes)` on `/api/v1`.
- **Dual pools & least privilege**:
  - `DATABASE_URL` (`reg_app`, sized by `DB_MAX_CONNS`, default `16`) backs `appStore` for all standard authenticated `api.*` workflows.
  - `AUTH_DATABASE_URL` (`reg_auth`, sized by `AUTH_DB_MAX_CONNS`, default `2`) backs `authStore` exclusively for `api.login_material` and `api.open_session` during login.
  - `MIGRATION_DATABASE_URL` (`reg_owner`) is used strictly by `goose` migrations and never opened by the API binary.
- **Hybrid `sqlc` + `pgx` DB access**:
  - Call the 8 supported `api.*` functions (`open_session`, `logout`, `cancel_enrollment`, `class_options`, `underfilled`, `review_corequisites`, `cancel_underfilled`, `set_role`) and `Ping` through `sqlc`-generated `database.Querier` (`db/queries/` + `db/sqlc/`).
  - Call the 3 `RETURNS TABLE` functions (`api.login_material`, `api.request_section`, `api.my_enrollments`) directly via `database.DBTX` (`pgx`).
- **Zero-DB `BearerAuth` & PostgreSQL-enforced RBAC**: `middleware.BearerAuth()` only parses/validates 32-byte raw base64url bearer tokens and places their SHA-256 `middleware.SessionDigest` in context. `iam.require_actor` enforces session validity, `auth_version`, expiry, and permissions inside PostgreSQL on every `api.*` call.
- **Serialization conflict retry (`40001`) rules**:
  - Use `httpx.RetryOnSerializationConflict` only for read queries (`class_options`, `my_enrollments`, `underfilled`, `review_corequisites`) and `cancel_underfilled`.
  - **NEVER retry `POST /api/v1/registrations` (`api.request_section`)**: it assigns turn numbers and writes `audit.registration_receipts`; retrying on `40001` risks duplicate receipts/turns.
- **Atomic enrollment invariants**: seat-capacity checks, prerequisite checks, schedule-conflict checks, and duplicate-enrollment checks execute atomically inside PostgreSQL (`api.request_section`), never as check-then-act sequences in Go memory.
- **Bounded Argon2id concurrency**: `service.IAMService` gates password hashing/verification with `MAX_PASSWORD_HASHES` (default `4`, returning `ErrRateLimited` when saturated) and runs a dummy Argon2id check on unknown usernames to avoid timing leaks.

## Test tiers, commands, and validation preference

Classify Go tests by build tag placed before the `package` clause:

| Tier | Build tag | Runs by default | Requirements |
|---|---|---|---|
| Unit | `(none)` | Yes (`make test`) | No external services; uses `httptest.NewRecorder()` and pure logic |
| Integration | `//go:build integration` | No (`make test-integration`) | Isolated test PostgreSQL (`TEST_DB`, default `course_registration_test`) for pools, RBAC, `sqlc` contract, and API workflows |
| Load | `//go:build load` | No (`make test-load`) | Isolated benchmark PostgreSQL (`LOAD_DB`, default `course_registration_load`) freshly populated with `seed.sql` (`TEST_BURST=10000` or `15000`) |

- Keep default `make test` free of external services; never use `t.Skip` plus env vars to soft-isolate database or external tests inside untagged unit tests.

Run from the repository root (`/home/quan/workspace/personal/projects/course-registration-system`):

- `make run` (`go run ./cmd/api`)
- `make build` (`go build -o bin/api ./cmd/api`)
- `make test` (`go test ./...`)
- `make test-integration` (`go test -tags integration -count=1 ./...` against isolated `TEST_DB` via `TEST_*_DSN`)
- `make test-load` (`go test -tags load -count=1 -v ./internal/server/...` against isolated `LOAD_DB`, default `course_registration_load`)
- `go test -race -count=1 ./...` (required when modifying concurrent code or goroutines)
- `make vet` (`go vet ./...`)
- `make fmt` (`gofmt -w cmd internal`)
- `make tidy` (`go mod tidy`)
- `make db-up` / `make db-down` (start/stop local PostgreSQL 19 via `docker/compose.local.yaml`)
- `make db-bootstrap` (apply `db/init/01_create_roles.sql` idempotently to `BOOTSTRAP_DATABASE_URL`)
- `make db-test-reset` (drop/recreate `TEST_DB`, bootstrap roles, and run `goose` migrations)
- `make sqlc` (`sqlc generate` into `internal/database/`)
- `make migrate-create name=<name>`, `make migrate-up`, `make migrate-down`, `make migrate-status` (`goose` CLI against `MIGRATION_DATABASE_URL`)

Validation order:

1. Run the narrowest affected package tests while iterating (for example `go test ./internal/router/... ./internal/handler/...`).
2. Before reporting completion on Go changes, run `make test`, `make vet`, and `go test -race -count=1 ./...` for concurrent code.
3. When modifying `cmd/api/main.go`, `internal/config/`, `internal/database/`, or server/DB wiring, run `make test-integration` and verify the built `./bin/api` starts, serves `/health` and `/api/v1/health`, and shuts down cleanly on `SIGTERM`.

## Working rules and review checklist

- Inspect the nearest code path that actually owns the behavior before editing.
- Keep changes small and local unless the task explicitly asks for a broader refactor.
- During code or doc reviews, inspect the full affected path in one pass and verify every substantive claim against current code or tests before acting on it.

Default review checklist:

- Dead, commented-out, deprecated, or compatibility-only code and stale docs are removed.
- Duplicate implementations are collapsed into one path.
- Exported symbols and package surfaces are kept minimal.
- `AGENTS.md` stays aligned with the checked-in tree and verified commands.
