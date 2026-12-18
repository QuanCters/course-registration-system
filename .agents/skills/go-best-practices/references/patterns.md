# Go & Gin patterns

Code examples for each rule in [SKILL.md](../SKILL.md).

## Boundary isolation

Never pass `*gin.Context` below the HTTP handler layer. Extract `c.Request.Context()`, parse/validate request DTOs once at the handler, and pass typed domain inputs to services.

```go
// Don't. Couples domain logic to Gin and breaks reuse in workers/gRPC/CLI.
func (s *OrderService) Create(c *gin.Context, req CreateOrderReq) error {
	userID := c.GetString("user_id")
	// ...
}

// Do. Transport extracts values; domain receives stdlib context and typed args.
func (h *OrderHandler) Create(c *gin.Context) {
	userID, ok := UserIDFromContext(c.Request.Context())
	if !ok {
		c.AbortWithStatusJSON(http.StatusUnauthorized, ErrResponse{Code: "unauthorized"})
		return
	}

	var req CreateOrderRequest
	if !httpx.DecodeStrictJSON(c, &req) {
		return
	}

	order, err := h.svc.Create(c.Request.Context(), CreateOrderInput{
		UserID: userID,
		ItemID: req.ItemID,
		Qty:    req.Qty,
	})
	if err != nil {
		writeError(c, err)
		return
	}

	c.JSON(http.StatusCreated, toOrderResponse(order))
}
```

## Defined domain types

Define distinct types for IDs and units instead of bare primitives so arguments can't be swapped. Validate and construct them once at the boundary; downstream code trusts the type.

```go
type UserID uuid.UUID
type OrderID uuid.UUID
type Cents int64

func ParseUserID(raw string) (UserID, error) {
	id, err := uuid.Parse(raw)
	if err != nil {
		return UserID{}, fmt.Errorf("invalid user id: %w", err)
	}
	return UserID(id), nil
}

// Don't. Swapping userID and orderID compiles cleanly.
func CancelOrder(ctx context.Context, userID, orderID string) error

// Do. Compiler rejects swapped arguments.
func CancelOrder(ctx context.Context, userID UserID, orderID OrderID) error
```

## Typed DTOs over `gin.H`

Use explicit request/response structs with `json` tags. Keep HTTP DTOs separate from database entities to prevent mass assignment. Always decode JSON request bodies via `httpx.DecodeStrictJSON` (`DisallowUnknownFields`, 8192-byte cap, single object)—never `Bind*` or `ShouldBindJSON` (use `ShouldBindQuery`/`ShouldBindUri` only for non-JSON bindings).

```go
// Don't. Exposes DB tags, allows mass assignment, and uses BindJSON.
type User struct {
	ID      string `gorm:"primaryKey" json:"id"`
	Email   string `json:"email"`
	IsAdmin bool   `json:"is_admin"` // client can send "is_admin": true
}

func (h *UserHandler) Register(c *gin.Context) {
	var u User
	if err := c.BindJSON(&u); err != nil {
		return
	}
	c.JSON(http.StatusOK, gin.H{"user": u, "ok": true})
}

// Do. Dedicated request/response DTOs decoded strictly via httpx.DecodeStrictJSON.
type RegisterRequest struct {
	Email    string `json:"email"`
	Password string `json:"password"`
}

type RegisterResponse struct {
	ID    string `json:"id"`
	Email string `json:"email"`
}

func (h *UserHandler) Register(c *gin.Context) {
	var req RegisterRequest
	if !httpx.DecodeStrictJSON(c, &req) {
		return
	}
	// ...
	c.JSON(http.StatusCreated, RegisterResponse{ID: user.ID.String(), Email: user.Email})
}
```

Reserve `gin.H` / `map[string]any` for trivial healthchecks or dynamic error payloads only.

## Validated construction

Enforce invariants in constructors or make the zero value useful. Avoid structs with contradictory boolean/pointer bags.

```go
// Don't. A comment holds the invariant; callers can build invalid ranges.
type TimeRange struct {
	Start time.Time
	End   time.Time // must satisfy Start <= End
}

// Do. Unexported fields + constructor guarantee the invariant everywhere.
type TimeRange struct {
	start time.Time
	end   time.Time
}

func NewTimeRange(start, end time.Time) (TimeRange, error) {
	if end.Before(start) {
		return TimeRange{}, fmt.Errorf("invalid time range: end %v before start %v", end, start)
	}
	return TimeRange{start: start, end: end}, nil
}

func (r TimeRange) Start() time.Time        { return r.start }
func (r TimeRange) End() time.Time          { return r.end }
func (r TimeRange) Duration() time.Duration { return r.end.Sub(r.start) }
```

## Explicit DI

Inject dependencies via constructor structs/functions. Accept narrow interfaces on the consumer side, return concrete structs. No package-level `var db *sql.DB` singletons.

```go
// Don't. Global state makes testing and lifecycle management painful.
var db *sql.DB

func GetUser(c *gin.Context) {
	row := db.QueryRowContext(c.Request.Context(), "SELECT ...")
	// ...
}

// Do. Consumer defines the narrow interface it needs; concrete struct is returned.
type UserFinder interface {
	GetByID(ctx context.Context, id UserID) (User, error)
}

type UserHandler struct {
	users UserFinder
}

func NewUserHandler(users UserFinder) *UserHandler {
	return &UserHandler{users: users}
}
```

## Context propagation

Thread `ctx context.Context` as the first parameter through every I/O boundary (DB, Redis, HTTP). Never spawn `context.Background()` inside a request path unless intentionally detaching work.

```go
// Don't. Ignores client disconnects and request deadlines.
func (r *UserRepo) GetByID(id UserID) (User, error) {
	row := r.db.QueryRowContext(context.Background(), "SELECT id, email FROM users WHERE id = $1", id)
	// ...
}

// Do. Propagates cancellation and trace metadata end-to-end.
func (r *UserRepo) GetByID(ctx context.Context, id UserID) (User, error) {
	row := r.db.QueryRowContext(ctx, "SELECT id, email FROM users WHERE id = $1", id)
	// ...
}
```

## Error wrapping & mapping

Wrap errors with `fmt.Errorf("op: %w", err)` for context. Classify domain errors via sentinel values or typed errors (`errors.Is`/`errors.As`) and map them to HTTP status codes in one central place. Never leak raw DB or internal errors to clients.

```go
var (
	ErrNotFound     = errors.New("resource not found")
	ErrConflict     = errors.New("resource conflict")
	ErrUnauthorized = errors.New("unauthorized")
)

func (r *UserRepo) GetByID(ctx context.Context, id UserID) (User, error) {
	var u User
	err := r.db.QueryRowContext(ctx, "SELECT id, email FROM users WHERE id = $1", id).Scan(&u.ID, &u.Email)
	if errors.Is(err, sql.ErrNoRows) {
		return User{}, fmt.Errorf("get user %s: %w", id, ErrNotFound)
	}
	if err != nil {
		return User{}, fmt.Errorf("get user %s: %w", id, err)
	}
	return u, nil
}

func writeError(c *gin.Context, err error) {
	switch {
	case errors.Is(err, ErrNotFound):
		c.JSON(http.StatusNotFound, ErrResponse{Code: "not_found", Message: "Resource not found"})
	case errors.Is(err, ErrConflict):
		c.JSON(http.StatusConflict, ErrResponse{Code: "conflict", Message: "Resource already exists"})
	case errors.Is(err, ErrUnauthorized):
		c.JSON(http.StatusUnauthorized, ErrResponse{Code: "unauthorized", Message: "Unauthorized"})
	default:
		slog.ErrorContext(c.Request.Context(), "unhandled error", "err", err)
		c.JSON(http.StatusInternalServerError, ErrResponse{Code: "internal_error", Message: "Internal server error"})
	}
}
```

## Thin, safe middleware

Keep middleware single-purpose. Always `c.Abort()` (or `c.AbortWithStatusJSON`) followed by `return` on failure so downstream handlers don't run. Use unexported struct types as context keys—never bare strings in `context.WithValue`.

```go
type userIDKey struct{}

func WithUserID(ctx context.Context, id UserID) context.Context {
	return context.WithValue(ctx, userIDKey{}, id)
}

func UserIDFromContext(ctx context.Context) (UserID, bool) {
	id, ok := ctx.Value(userIDKey{}).(UserID)
	return id, ok
}

// Don't. Downstream handlers still run after writing 401.
func AuthMiddlewareBad(verifier TokenVerifier) gin.HandlerFunc {
	return func(c *gin.Context) {
		if extractBearer(c) == "" {
			c.JSON(http.StatusUnauthorized, gin.H{"error": "missing token"})
		}
		c.Next()
	}
}

// Do. Explicitly abort and return; attach typed value to stdlib context.
func AuthMiddleware(verifier TokenVerifier) gin.HandlerFunc {
	return func(c *gin.Context) {
		claims, err := verifier.Verify(c.Request.Context(), extractBearer(c))
		if err != nil {
			c.AbortWithStatusJSON(http.StatusUnauthorized, ErrResponse{Code: "unauthorized"})
			return
		}
		ctx := WithUserID(c.Request.Context(), claims.UserID)
		c.Request = c.Request.WithContext(ctx)
		c.Next()
	}
}
```

## Goroutine & context safety

Gin pools and reuses `*gin.Context` across requests. Never read or mutate `*gin.Context` inside a spawned goroutine. Extract values (or call `c.Copy()`), detach cancellation with `context.WithoutCancel`, apply a bounded timeout, and recover panics.

```go
// Don't. Data race: Gin recycles `c` as soon as the handler returns.
func (h *OrderHandler) PlaceOrder(c *gin.Context) {
	go func() {
		_ = h.notifier.SendReceipt(c.Request.Context(), c.Param("id"))
	}()
	c.Status(http.StatusAccepted)
}

// Do. Extract plain values, detach context with timeout, and recover panics.
func (h *OrderHandler) PlaceOrder(c *gin.Context) {
	orderID := c.Param("id")
	detached := context.WithoutCancel(c.Request.Context())

	go func() {
		defer func() {
			if r := recover(); r != nil {
				slog.ErrorContext(detached, "panic in receipt worker", "order_id", orderID, "panic", r)
			}
		}()

		ctx, cancel := context.WithTimeout(detached, 5*time.Second)
		defer cancel()

		if err := h.notifier.SendReceipt(ctx, orderID); err != nil {
			slog.ErrorContext(ctx, "failed to send receipt", "order_id", orderID, "err", err)
		}
	}()

	c.Status(http.StatusAccepted)
}
```

For critical work (emails, billing, webhooks), prefer a durable queue or transactional outbox over fire-and-forget goroutines.

## Server timeouts & limits

Never run `router.Run()` in production—it leaves timeouts unbounded. Construct an explicit `http.Server` with timeouts and cap request bodies via `http.MaxBytesReader`.

```go
func MaxBodySize(limit int64) gin.HandlerFunc {
	return func(c *gin.Context) {
		c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, limit)
		c.Next()
	}
}

// Do. Production-hardened server with explicit timeouts and body cap.
r := gin.New()
r.Use(gin.Recovery(), RequestLogger(logger), MaxBodySize(1<<20)) // 1 MiB cap
registerRoutes(r)

srv := &http.Server{
	Addr:              ":8080",
	Handler:           r,
	ReadHeaderTimeout: 5 * time.Second,
	ReadTimeout:       15 * time.Second,
	WriteTimeout:      15 * time.Second,
	IdleTimeout:       60 * time.Second,
}
```

## Graceful shutdown

Listen for `SIGINT`/`SIGTERM` via `signal.NotifyContext`, call `srv.Shutdown(ctx)` with a hard deadline, and close DB pools/workers in reverse startup order.

```go
ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
defer stop()

go func() {
	if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
		slog.Error("server listen failed", "err", err)
		stop()
	}
}()

<-ctx.Done()
slog.Info("shutting down server")

shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
defer cancel()

if err := srv.Shutdown(shutdownCtx); err != nil {
	slog.Error("forced server shutdown", "err", err)
}

// Close dependencies in reverse startup order.
_ = db.Close()
```

## Resource cleanup

Always `defer` cleanup (`rows.Close()`, `resp.Body.Close()`, `cancel()`). In transactions, defer a safe `Rollback` and explicitly check `Commit()` errors.

```go
func (r *OrderRepo) CreateWithItems(ctx context.Context, order Order) error {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin tx: %w", err)
	}
	defer func() {
		if err := tx.Rollback(); err != nil && !errors.Is(err, sql.ErrTxDone) {
			slog.ErrorContext(ctx, "tx rollback failed", "err", err)
		}
	}()

	if err := insertOrder(ctx, tx, order); err != nil {
		return err
	}
	if err := insertItems(ctx, tx, order.Items); err != nil {
		return err
	}

	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit tx: %w", err)
	}
	return nil
}
```

## Options / param structs

When a function or constructor takes more than 3 parameters—or multiple parameters of the same type—group them into a named struct or functional options instead of positional args.

```go
// Don't. Easy to swap adjacent strings or booleans.
func SearchOrders(ctx context.Context, userID, status, cursor string, limit int, includeArchived bool) ([]Order, error)

// Do. Self-documenting param struct.
type SearchOrdersParams struct {
	UserID          UserID
	Status          OrderStatus
	Cursor          string
	Limit           int
	IncludeArchived bool
}

func SearchOrders(ctx context.Context, p SearchOrdersParams) ([]Order, error)

// Do. Functional options for extensible constructors.
type ClientOption func(*PaymentClient)

func WithTimeout(d time.Duration) ClientOption {
	return func(c *PaymentClient) { c.httpClient.Timeout = d }
}

func NewPaymentClient(baseURL string, opts ...ClientOption) *PaymentClient {
	c := &PaymentClient{
		baseURL:    baseURL,
		httpClient: &http.Client{Timeout: 5 * time.Second},
	}
	for _, opt := range opts {
		opt(c)
	}
	return c
}
```

## Real tests

Test handlers end-to-end with `httptest.NewRecorder()` against the real Gin router and middleware stack. Prefer real DBs (`testcontainers-go` or ephemeral schemas) over brittle repository mocks; mock only external third-party APIs.

```go
func TestCreateOrder_Unauthorized(t *testing.T) {
	gin.SetMode(gin.TestMode)

	r := gin.New()
	r.Use(AuthMiddleware(realVerifier))
	r.POST("/orders", handler.Create)

	req := httptest.NewRequest(http.MethodPost, "/orders", strings.NewReader(`{"item_id":"abc","qty":1}`))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()

	r.ServeHTTP(rec, req)

	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401, got %d: %s", rec.Code, rec.Body.String())
	}
}
```

## Structured telemetry

Use `log/slog` (or the repo's structured logger) with `request_id`/`trace_id` pulled from `ctx`. Use `c.FullPath()` to avoid cardinality explosions from raw URLs. No `fmt.Println` or `log.Printf` in production paths.

```go
func RequestLogger(logger *slog.Logger) gin.HandlerFunc {
	return func(c *gin.Context) {
		start := time.Now()
		reqID := c.GetHeader("X-Request-ID")
		if reqID == "" {
			reqID = uuid.NewString()
		}
		c.Header("X-Request-ID", reqID)

		c.Next()

		logger.InfoContext(c.Request.Context(), "http_request",
			"request_id", reqID,
			"method", c.Request.Method,
			"path", c.FullPath(), // route template, not raw URL with IDs
			"status", c.Writer.Status(),
			"latency_ms", time.Since(start).Milliseconds(),
		)
	}
}
```
