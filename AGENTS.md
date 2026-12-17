# AGENTS.md

Use this file as the local operating guide for `course-registration-system` (Go `1.26.12`, Gin `v1.12.0`). Prefer the checked-in code and this guide over older conventions, and update this file whenever the repository layout, commands, or rules change.

## Core stance

- Converge to one implementation path instead of keeping parallel wrappers, shims, or compatibility layers.
- Remove dead code, unused exports, commented-out blocks, and stale docs or comments instead of leaving them behind.
- Keep types and helpers inside `internal/` and unexported by default; export symbols only when callers outside the package need them.
- Fix bugs and refactors at the owning abstraction rather than layering downstream workarounds.

## Repository layout

- `cmd/api/main.go`: process entrypoint, `config.Load()`, `database.NewPool`/`NewStore` lifecycle, explicit `http.Server` timeouts, `signal.NotifyContext`, and `10s` graceful shutdown.
- `internal/config/`: process environment loading (`PORT`, `GIN_MODE`, `DATABASE_URL`) and unit tests. Never auto-loads `.env`.
- `internal/database/`: `pgxpool` connection setup, transaction helper (`Store.WithTx`), and `sqlc`-generated queries from `db/queries/` and `db/migrations/`.
- `internal/server/`: Gin router setup (`gin.New()`, `gin.Logger()`, `gin.Recovery()`, `SetTrustedProxies(nil)`, `HandleMethodNotAllowed = true`, JSON `NoRoute`/`NoMethod`, `/health`, and `/api/v1` route group).
- `internal/handler/`: HTTP handlers (currently `health.go` with `HealthHandler`). Register new `/api/v1` routes in `internal/server/router.go`.
- `db/migrations/` and `db/queries/`: `goose` SQL migrations and `sqlc` SQL queries configured via `sqlc.yaml`; `compose.yaml` provides local PostgreSQL 19.
- Place upcoming domain layers under `internal/` (such as `internal/service/`, `internal/repository/`, `internal/model/`) rather than creating `pkg/` or `dao/`.

## Go and Gin conventions

Follow `.agents/skills/go-best-practices/SKILL.md` for Go and Gin edits. Keep these project-wide defaults consistent:

- **Packages and files**: lowercase singular packages without underscores (`config`, `handler`, `server`; avoid `util`, `common`, `base`). Use lowercase `snake_case.go` filenames (`health.go`, `router.go`, `config_test.go`), omitting redundant layer suffixes unless disambiguating multiple files in one package.
- **Types and interfaces**: CamelCase exported types (`Config`, `EnrollmentService`). Name single-method interfaces with `-er` (`CourseFinder`, `TokenVerifier`), define narrow interfaces at the consumer, and return concrete structs from constructors. Define distinct domain ID and unit types instead of bare `string` or `uint` primitives.
- **Functions, constants, errors**: CamelCase functions starting with a verb (`Load`, `NewRouter`), with `Is`/`Has`/`Can` prefixes for booleans. Use typed CamelCase constants (`StatusActive`, never `STATUS_ACTIVE`) and `Err...` sentinel errors (`ErrNotFound`, `ErrConflict`) wrapped with `fmt.Errorf("op: %w", err)`. Keep acronym casing consistent (`HTTP`, `ID`, `URL`, `JSON`).
- **Boundaries and logging**: never pass `*gin.Context` below HTTP handlers. Pass `ctx context.Context` as the first parameter across I/O boundaries. Use explicit request and response DTO structs; reserve `gin.H` for healthchecks or simple error payloads. Use `log/slog` instead of `fmt.Println` or `log.Printf`.

## Runtime, concurrency, and domain traps

- **Always `ShouldBind*`, never `Bind*`**: `Bind*` silently writes `400` and aborts outside centralized JSON error mapping.
- **Never share `*gin.Context` with goroutines**: Gin pools and recycles `*gin.Context` once a handler returns. Extract plain values (or call `c.Copy()`), detach cancellation with `context.WithoutCancel`, set a bounded timeout, and recover panics.
- **Single config and proxy boundary**: read environment variables only inside `internal/config/`, never via scattered `os.Getenv` calls. Keep `SetTrustedProxies(nil)` until explicit proxy CIDRs are configured, and cap request bodies via `http.MaxBytesReader` on mutating endpoints.
- **Atomic enrollment invariants**: seat-capacity checks, prerequisite checks, schedule-conflict checks, and duplicate-enrollment checks must execute atomically inside the database transaction boundary, never as check-then-act sequences in Go memory across concurrent requests.

## Test tiers, commands, and validation preference

Classify Go tests by build tag placed before the `package` clause:

| Tier | Build tag | Runs by default | Requirements |
|---|---|---|---|
| Unit | `(none)` | Yes (`make test`) | No external services; uses `httptest.NewRecorder()` and pure logic |
| Integration | `//go:build integration` | No (`go test -tags integration ./...`) | Real database or external services for transactions, locks, and migrations |

- Keep default `make test` free of external services; never use `t.Skip` plus env vars to soft-isolate database or external tests inside untagged unit tests.

Run from the repository root (`/home/quan/workspace/personal/projects/course-registration-system`):

- `make run` (`go run ./cmd/api`)
- `make build` (`go build -o bin/api ./cmd/api`)
- `make test` (`go test ./...`)
- `make test-integration` (`go test -tags integration ./...`)
- `go test -race ./...` (required when modifying concurrent code or goroutines)
- `make vet` (`go vet ./...`)
- `make fmt` (`gofmt -w cmd internal`)
- `make tidy` (`go mod tidy`)
- `make db-up` / `make db-down` (start/stop local PostgreSQL 19 via `compose.yaml`)
- `make sqlc` (`sqlc generate` into `internal/database/`)
- `make migrate-create name=<name>`, `make migrate-up`, `make migrate-down`, `make migrate-status` (`goose` CLI against `db/migrations/`)

Validation order:

1. Run the narrowest affected package tests while iterating (for example `go test ./internal/server/...`).
2. Before reporting completion on Go changes, run `make test` and `make vet`, plus `go test -race ./...` for concurrent code.
3. When modifying `cmd/api/main.go`, `internal/config/`, or server startup wiring, verify the built server actually starts and serves `/health` rather than relying on compilation alone.

## Working rules and review checklist

- Inspect the nearest code path that actually owns the behavior before editing.
- Keep changes small and local unless the task explicitly asks for a broader refactor.
- During code or doc reviews, inspect the full affected path in one pass and verify every substantive claim against current code or tests before acting on it.

Default review checklist:

- Dead, commented-out, deprecated, or compatibility-only code and stale docs are removed.
- Duplicate implementations are collapsed into one path.
- Exported symbols and package surfaces are kept minimal.
- `AGENTS.md` stays aligned with the checked-in tree and verified commands.
