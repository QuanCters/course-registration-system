---
name: go-best-practices
description: Use when reading, writing, or reviewing Go (.go) files, Gin handlers, middleware, server setup, or Go tests in this backend.
---

# Go & Gin best practices

| Rule | Summary |
|---|---|
| Boundary isolation | Never pass `*gin.Context` below the HTTP handler layer. Extract `c.Request.Context()`, parse and validate request DTOs once at the handler, and pass typed domain inputs to services. |
| Defined domain types | Define distinct types for IDs and units (`type CourseID string`, `type Credits int`) instead of bare primitives so arguments cannot be swapped. Validate and construct them at the boundary. |
| Typed DTOs over `gin.H` | Use explicit request and response structs with `json` tags and decode JSON via `httpx.DecodeStrictJSON` (`8192` bytes, `DisallowUnknownFields`, single JSON object)—never `Bind*` or `ShouldBindJSON`. Reserve `gin.H` or `map[string]any` for trivial healthchecks or dynamic error payloads only. |
| Validated construction | Enforce invariants in constructors (`NewTimeRange`, `ParseEmail`) or make the zero value useful. Avoid structs with contradictory boolean or pointer bags. |
| Explicit DI | Inject dependencies via constructor structs or functions. Accept narrow interfaces on the consumer side, return concrete structs. No package-level `var db *sql.DB` singletons. |
| Context propagation | Thread `ctx context.Context` as the first parameter through every I/O boundary (database, cache, HTTP). Never spawn `context.Background()` inside a request path unless intentionally detaching work. |
| Error wrapping & mapping | Wrap errors with `fmt.Errorf("op: %w", err)` for context. Classify domain errors via sentinel values or typed errors (`errors.Is`/`errors.As`) and map them to HTTP status codes in one central handler or middleware. Never leak raw database or internal errors to clients. |
| Thin, safe middleware | Keep middleware single-purpose. Always call `c.Abort()` or `c.AbortWithStatusJSON()` followed by `return` on failure so downstream handlers do not run. Use unexported struct types as context keys instead of bare strings in `context.WithValue`. |
| Goroutine & context safety | Never read or mutate `*gin.Context` inside a spawned goroutine. Extract plain values (or call `c.Copy()`), detach cancellation with `context.WithoutCancel`, apply a bounded timeout, and recover panics in background workers. |
| Server timeouts & limits | Never run `router.Run()` in production. Construct an explicit `http.Server` with `ReadHeaderTimeout`, `ReadTimeout`, `WriteTimeout`, `IdleTimeout`, and cap request bodies via `http.MaxBytesReader`. |
| Graceful shutdown | Listen for `SIGINT`/`SIGTERM` via `signal.NotifyContext`, call `srv.Shutdown(ctx)` with a hard deadline, and close database pools and workers in reverse startup order. |
| Resource cleanup | Always `defer` cleanup (`rows.Close()`, `resp.Body.Close()`, `cancel()`). In transactions, defer a safe `Rollback` and explicitly check `Commit()` errors. |
| Options / param structs | When a function or constructor takes more than 3 parameters or multiple parameters of the same type, group them into a named struct or functional options instead of positional arguments. |
| Real tests | Test handlers end-to-end with `httptest.NewRecorder()` against the real Gin router and middleware stack. Prefer real databases over brittle repository mocks; mock only external third-party APIs. |
| Structured telemetry | Use `log/slog` with `request_id`/`trace_id` from `ctx`. Use `c.FullPath()` to avoid cardinality explosions. No `fmt.Println` or `log.Printf` in production paths. |

Examples: [patterns.md](references/patterns.md).
