---
name: api-extension
description: Use when adding or modifying HTTP endpoints, DTOs, DAO methods, services, middleware, or error mappings under cmd/api or internal/.
---

# API Extension Workflow

Pair this with `superpowers:test-driven-development` and `.agents/skills/go-best-practices/SKILL.md`. Reference [docs/api-contracts.md](../../../docs/api-contracts.md) and [docs/architecture.md](../../../docs/architecture.md) for current contracts.

## Layer Sequence

1. **Domain types (`internal/entity/`)**: Add distinct domain ID/unit types and pure domain structs; keep `entity` dependency-free.
2. **Persistence (`internal/dao/`)**:
   - Call `database.Querier` for `sqlc` functions or `database.DBTX` for `RETURNS TABLE` functions.
   - Map PostgreSQL constraint errors that carry domain meaning locally (e.g., `23503` -> `httpx.ErrNotFound` in `SetRole`).
   - Wrap read queries (and idempotent-checked `CancelUnderfilled`) in `httpx.RetryOnSerializationConflict(ctx, 3, ...)`. **Never** wrap `RequestSection`, `CancelEnrollment`, or non-idempotent writes in `40001` retry.
3. **Service (`internal/service/` or `internal/admin/`)**:
   - Define a narrow consumer-side `Store` interface; accept `ctx context.Context` and `middleware.SessionDigest` (never `*gin.Context` or raw tokens).
   - Validate positive IDs (`> 0`) and required strings (`strings.TrimSpace`) before calling `Store`.
4. **Handler (`internal/handler/` or `internal/admin/`)**:
   - Use explicit request/response DTO structs (unexported unless integration tests import them).
   - Decode JSON strictly with `httpx.DecodeStrictJSON` (never `Bind*` or `ShouldBindJSON`), parse IDs with `httpx.ParsePositiveID`, extract `middleware.SessionDigestFromContext`, and delegate errors to `httpx.WriteError`.
   - Ensure slice fields in JSON responses are allocated non-nil (`make([]T, 0, len(src))`) so empty lists serialize as `[]`, not `null`.
5. **Routing & DI (`internal/router/router.go`, `internal/server/server.go`)**:
   - Attach authenticated routes to `authed` (`middleware.BearerAuth()`) or via `RegisterRoutes` for feature packages; wire dependencies in `server.NewHandler`.
6. **Tests & Docs**:
   - Add unit tests in `internal/handler/*_test.go`, `internal/router/router_test.go`, and `internal/service/*_test.go` (covering strict JSON rejection of unknown fields like `student_id`, `400`/`401`/`403`/`409`, and `40001` retry/no-retry behavior).
   - Add E2E assertions in [api_integration_test.go](../../../internal/server/api_integration_test.go) or [rules_integration_test.go](../../../internal/server/rules_integration_test.go), and update [docs/api-contracts.md](../../../docs/api-contracts.md) and [docs/business-rules.md](../../../docs/business-rules.md).
