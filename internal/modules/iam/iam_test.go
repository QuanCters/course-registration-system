package iam

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"course-registration-system/internal/database"
	"course-registration-system/internal/httpx"
	"course-registration-system/internal/middleware"

	"github.com/alexedwards/argon2id"
	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"
)

func init() {
	gin.SetMode(gin.TestMode)
}

type fakeRow struct {
	scanFn func(dest ...any) error
}

func (r fakeRow) Scan(dest ...any) error {
	return r.scanFn(dest...)
}

type fakeDBTX struct {
	queryRowFn func(ctx context.Context, sql string, args ...any) pgx.Row
}

func (db *fakeDBTX) Exec(context.Context, string, ...any) (pgconn.CommandTag, error) {
	return pgconn.CommandTag{}, errors.New("unexpected Exec call")
}

func (db *fakeDBTX) Query(context.Context, string, ...any) (pgx.Rows, error) {
	return nil, errors.New("unexpected Query call")
}

func (db *fakeDBTX) QueryRow(ctx context.Context, sql string, args ...any) pgx.Row {
	if db.queryRowFn == nil {
		return fakeRow{scanFn: func(...any) error { return pgx.ErrNoRows }}
	}
	return db.queryRowFn(ctx, sql, args...)
}

type fakeQuerier struct {
	database.Querier
	openSessionFn func(ctx context.Context, arg database.OpenSessionParams) (pgtype.Timestamptz, error)
	logoutFn      func(ctx context.Context, tokenDigest []byte) error
	setRoleFn     func(ctx context.Context, arg database.SetRoleParams) error
}

func (q *fakeQuerier) OpenSession(ctx context.Context, arg database.OpenSessionParams) (pgtype.Timestamptz, error) {
	if q.openSessionFn == nil {
		return pgtype.Timestamptz{}, errors.New("unexpected OpenSession call")
	}
	return q.openSessionFn(ctx, arg)
}

func (q *fakeQuerier) Logout(ctx context.Context, tokenDigest []byte) error {
	if q.logoutFn == nil {
		return errors.New("unexpected Logout call")
	}
	return q.logoutFn(ctx, tokenDigest)
}

func (q *fakeQuerier) SetRole(ctx context.Context, arg database.SetRoleParams) error {
	if q.setRoleFn == nil {
		return errors.New("unexpected SetRole call")
	}
	return q.setRoleFn(ctx, arg)
}

func newTestRouter(h *Handler) *gin.Engine {
	r := gin.New()
	v1 := r.Group("/api/v1")
	v1.POST("/login", h.Login)

	authed := v1.Group("")
	authed.Use(middleware.BearerAuth())
	authed.POST("/logout", h.Logout)
	authed.PUT("/admin/users/:id/roles/:role", h.SetRole)
	authed.PUT("/admin/users/:id/roles/", h.SetRole)
	return r
}

func decodeErrorBody(t *testing.T, body []byte) httpx.ErrorResponse {
	t.Helper()
	var resp httpx.ErrorResponse
	if err := json.Unmarshal(body, &resp); err != nil {
		t.Fatalf("unmarshal error response %q: %v", string(body), err)
	}
	return resp
}

func makeBearerToken(seed byte) (string, middleware.SessionDigest) {
	raw := make([]byte, 32)
	for i := range raw {
		raw[i] = seed + byte(i)
	}
	token := base64.RawURLEncoding.EncodeToString(raw)
	digest := middleware.SessionDigest(sha256.Sum256(raw))
	return token, digest
}

func TestPasswordHash(t *testing.T) {
	hash, err := PasswordHash("s3cret-pass!")
	if err != nil {
		t.Fatalf("PasswordHash() error = %v", err)
	}

	params, salt, key, err := argon2id.DecodeHash(hash)
	if err != nil {
		t.Fatalf("DecodeHash() error = %v", err)
	}
	if params.Memory != 19456 || params.Iterations != 2 || params.Parallelism != 1 || len(salt) != 16 || len(key) != 32 {
		t.Fatalf("unexpected argon2id params: %+v salt=%d key=%d", params, len(salt), len(key))
	}

	ok, err := argon2id.ComparePasswordAndHash("s3cret-pass!", hash)
	if err != nil || !ok {
		t.Fatalf("ComparePasswordAndHash(match) = (%v, %v), want (true, nil)", ok, err)
	}
	ok, err = argon2id.ComparePasswordAndHash("wrong-pass", hash)
	if err != nil || ok {
		t.Fatalf("ComparePasswordAndHash(mismatch) = (%v, %v), want (false, nil)", ok, err)
	}
}

func TestLoginSuccessAndRoundTripLogout(t *testing.T) {
	password := "correct-horse-battery-staple"
	hash, err := PasswordHash(password)
	if err != nil {
		t.Fatalf("PasswordHash() error = %v", err)
	}

	expectedExpiry := time.Date(2026, 12, 17, 23, 0, 0, 0, time.UTC)
	var openParams database.OpenSessionParams
	var loggedOutDigest []byte

	authDB := &fakeDBTX{
		queryRowFn: func(_ context.Context, _ string, args ...any) pgx.Row {
			if len(args) != 1 || args[0] != "alice" {
				t.Fatalf("unexpected login_material args: %#v", args)
			}
			return fakeRow{scanFn: func(dest ...any) error {
				*dest[0].(*int64) = 42
				*dest[1].(*string) = hash
				*dest[2].(*int64) = 7
				return nil
			}}
		},
	}
	authQ := &fakeQuerier{
		openSessionFn: func(_ context.Context, arg database.OpenSessionParams) (pgtype.Timestamptz, error) {
			openParams = arg
			return pgtype.Timestamptz{Time: expectedExpiry, Valid: true}, nil
		},
	}
	appQ := &fakeQuerier{
		logoutFn: func(_ context.Context, tokenDigest []byte) error {
			loggedOutDigest = append([]byte(nil), tokenDigest...)
			return nil
		},
	}

	repo := NewRepository(RepositoryDeps{
		AuthDB:      authDB,
		AuthQuerier: authQ,
		AppQuerier:  appQ,
	})
	svc := NewService(repo, 4)
	r := newTestRouter(NewHandler(svc))

	req := httptest.NewRequest(http.MethodPost, "/api/v1/login", strings.NewReader(`{"username":"alice","password":"`+password+`"}`))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("login status = %d, want %d (body=%s)", rec.Code, http.StatusOK, rec.Body.String())
	}
	if gotCC := rec.Header().Get("Cache-Control"); gotCC != "no-store" {
		t.Fatalf("Cache-Control = %q, want %q", gotCC, "no-store")
	}

	var resp LoginResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("unmarshal login response: %v", err)
	}
	if resp.AccessToken == "" {
		t.Fatal("expected non-empty access_token")
	}
	if !resp.ExpiresAt.Equal(expectedExpiry) {
		t.Fatalf("expires_at = %v, want %v", resp.ExpiresAt, expectedExpiry)
	}

	rawToken, err := base64.RawURLEncoding.Strict().DecodeString(resp.AccessToken)
	if err != nil || len(rawToken) != 32 {
		t.Fatalf("access_token is not 32-byte raw base64url: err=%v len=%d", err, len(rawToken))
	}
	expectedDigest := sha256.Sum256(rawToken)
	if openParams.UserID != 42 || openParams.AuthVersion != 7 || !bytes.Equal(openParams.TokenDigest, expectedDigest[:]) {
		t.Fatalf("unexpected OpenSession params: %+v", openParams)
	}

	// Verify returned access_token works with BearerAuth -> Logout.
	logoutReq := httptest.NewRequest(http.MethodPost, "/api/v1/logout", nil)
	logoutReq.Header.Set("Authorization", "Bearer "+resp.AccessToken)
	logoutRec := httptest.NewRecorder()
	r.ServeHTTP(logoutRec, logoutReq)

	if logoutRec.Code != http.StatusNoContent {
		t.Fatalf("logout status = %d, want %d (body=%s)", logoutRec.Code, http.StatusNoContent, logoutRec.Body.String())
	}
	if !bytes.Equal(loggedOutDigest, expectedDigest[:]) {
		t.Fatalf("logout digest mismatch")
	}
}

func TestLoginUnknownUserRunsDummyHashAndReturns401(t *testing.T) {
	openCalled := false
	authDB := &fakeDBTX{
		queryRowFn: func(context.Context, string, ...any) pgx.Row {
			return fakeRow{scanFn: func(...any) error {
				return pgx.ErrNoRows
			}}
		},
	}
	authQ := &fakeQuerier{
		openSessionFn: func(context.Context, database.OpenSessionParams) (pgtype.Timestamptz, error) {
			openCalled = true
			return pgtype.Timestamptz{}, nil
		},
	}

	repo := NewRepository(RepositoryDeps{
		AuthDB:      authDB,
		AuthQuerier: authQ,
		AppQuerier:  &fakeQuerier{},
	})
	svc := NewService(repo, 4)

	var dummyCalls int
	var gotDummyHash string
	origVerify := svc.verifyPassword
	svc.verifyPassword = func(password, hash string) (bool, error) {
		dummyCalls++
		gotDummyHash = hash
		return origVerify(password, hash)
	}

	r := newTestRouter(NewHandler(svc))
	req := httptest.NewRequest(http.MethodPost, "/api/v1/login", strings.NewReader(`{"username":"missing","password":"any-password"}`))
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)

	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want %d (body=%s)", rec.Code, http.StatusUnauthorized, rec.Body.String())
	}
	if dummyCalls != 1 {
		t.Fatalf("dummy hash verify calls = %d, want 1", dummyCalls)
	}
	if gotDummyHash == "" {
		t.Fatal("expected non-empty dummy hash")
	}
	if openCalled {
		t.Fatal("OpenSession must not be called for unknown user")
	}
	errResp := decodeErrorBody(t, rec.Body.Bytes())
	if errResp.Code != "unauthorized" {
		t.Fatalf("error code = %q, want unauthorized", errResp.Code)
	}
}

func TestLoginWrongPasswordAndInvalidInputs(t *testing.T) {
	hash, err := PasswordHash("real-password")
	if err != nil {
		t.Fatalf("PasswordHash() error = %v", err)
	}

	var dbCalls int
	authDB := &fakeDBTX{
		queryRowFn: func(context.Context, string, ...any) pgx.Row {
			dbCalls++
			return fakeRow{scanFn: func(dest ...any) error {
				*dest[0].(*int64) = 10
				*dest[1].(*string) = hash
				*dest[2].(*int64) = 1
				return nil
			}}
		},
	}

	repo := NewRepository(RepositoryDeps{
		AuthDB:      authDB,
		AuthQuerier: &fakeQuerier{},
		AppQuerier:  &fakeQuerier{},
	})
	svc := NewService(repo, 4)
	r := newTestRouter(NewHandler(svc))

	cases := []struct {
		name       string
		body       string
		wantStatus int
		wantCode   string
	}{
		{
			name:       "wrong password",
			body:       `{"username":"alice","password":"wrong"}`,
			wantStatus: http.StatusUnauthorized,
			wantCode:   "unauthorized",
		},
		{
			name:       "empty body",
			body:       ``,
			wantStatus: http.StatusBadRequest,
			wantCode:   "invalid_request",
		},
		{
			name:       "malformed json",
			body:       `{"username":`,
			wantStatus: http.StatusBadRequest,
			wantCode:   "invalid_request",
		},
		{
			name:       "unknown field",
			body:       `{"username":"alice","password":"pw","role":"admin"}`,
			wantStatus: http.StatusBadRequest,
			wantCode:   "invalid_request",
		},
		{
			name:       "trailing json",
			body:       `{"username":"alice","password":"pw"}{}`,
			wantStatus: http.StatusBadRequest,
			wantCode:   "invalid_request",
		},
		{
			name:       "empty username",
			body:       `{"username":"","password":"pw"}`,
			wantStatus: http.StatusUnauthorized,
			wantCode:   "unauthorized",
		},
		{
			name:       "empty password",
			body:       `{"username":"alice","password":""}`,
			wantStatus: http.StatusUnauthorized,
			wantCode:   "unauthorized",
		},
		{
			name:       "missing username and password fields",
			body:       `{}`,
			wantStatus: http.StatusUnauthorized,
			wantCode:   "unauthorized",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodPost, "/api/v1/login", strings.NewReader(tc.body))
			rec := httptest.NewRecorder()
			r.ServeHTTP(rec, req)

			if rec.Code != tc.wantStatus {
				t.Fatalf("status = %d, want %d (body=%s)", rec.Code, tc.wantStatus, rec.Body.String())
			}
			errResp := decodeErrorBody(t, rec.Body.Bytes())
			if errResp.Code != tc.wantCode {
				t.Fatalf("error code = %q, want %q", errResp.Code, tc.wantCode)
			}
		})
	}

	if dbCalls != 1 {
		t.Fatalf("expected DB lookup only for wrong-password case, got %d", dbCalls)
	}
}

func TestLoginHashSemaphoreExhaustedReturns429(t *testing.T) {
	hash, err := PasswordHash("pw")
	if err != nil {
		t.Fatalf("PasswordHash() error = %v", err)
	}

	entered := make(chan struct{})
	release := make(chan struct{})
	var once sync.Once

	authDB := &fakeDBTX{
		queryRowFn: func(context.Context, string, ...any) pgx.Row {
			once.Do(func() {
				close(entered)
				<-release
			})
			return fakeRow{scanFn: func(dest ...any) error {
				*dest[0].(*int64) = 1
				*dest[1].(*string) = hash
				*dest[2].(*int64) = 1
				return nil
			}}
		},
	}
	authQ := &fakeQuerier{
		openSessionFn: func(context.Context, database.OpenSessionParams) (pgtype.Timestamptz, error) {
			return pgtype.Timestamptz{Time: time.Now().Add(time.Hour), Valid: true}, nil
		},
	}

	repo := NewRepository(RepositoryDeps{
		AuthDB:      authDB,
		AuthQuerier: authQ,
		AppQuerier:  &fakeQuerier{},
	})
	svc := NewService(repo, 1)
	r := newTestRouter(NewHandler(svc))

	var wg sync.WaitGroup
	wg.Add(1)
	rec1 := httptest.NewRecorder()
	go func() {
		defer wg.Done()
		req := httptest.NewRequest(http.MethodPost, "/api/v1/login", strings.NewReader(`{"username":"alice","password":"pw"}`))
		r.ServeHTTP(rec1, req)
	}()

	<-entered

	req2 := httptest.NewRequest(http.MethodPost, "/api/v1/login", strings.NewReader(`{"username":"bob","password":"pw"}`))
	rec2 := httptest.NewRecorder()
	r.ServeHTTP(rec2, req2)

	if rec2.Code != http.StatusTooManyRequests {
		close(release)
		wg.Wait()
		t.Fatalf("second request status = %d, want %d (body=%s)", rec2.Code, http.StatusTooManyRequests, rec2.Body.String())
	}
	if errResp := decodeErrorBody(t, rec2.Body.Bytes()); errResp.Code != "rate_limited" {
		close(release)
		wg.Wait()
		t.Fatalf("error code = %q, want rate_limited", errResp.Code)
	}

	close(release)
	wg.Wait()

	if rec1.Code != http.StatusOK {
		t.Fatalf("first request status = %d, want %d", rec1.Code, http.StatusOK)
	}

	// Semaphore slot must be released after first request completes.
	req3 := httptest.NewRequest(http.MethodPost, "/api/v1/login", strings.NewReader(`{"username":"alice","password":"pw"}`))
	rec3 := httptest.NewRecorder()
	r.ServeHTTP(rec3, req3)
	if rec3.Code != http.StatusOK {
		t.Fatalf("third request after release status = %d, want %d", rec3.Code, http.StatusOK)
	}
}

func TestLogout(t *testing.T) {
	token, expectedDigest := makeBearerToken(1)

	t.Run("success", func(t *testing.T) {
		var gotDigest []byte
		appQ := &fakeQuerier{
			logoutFn: func(_ context.Context, tokenDigest []byte) error {
				gotDigest = append([]byte(nil), tokenDigest...)
				return nil
			},
		}
		repo := NewRepository(RepositoryDeps{
			AuthDB:      &fakeDBTX{},
			AuthQuerier: &fakeQuerier{},
			AppQuerier:  appQ,
		})
		r := newTestRouter(NewHandler(NewService(repo, 4)))

		req := httptest.NewRequest(http.MethodPost, "/api/v1/logout", nil)
		req.Header.Set("Authorization", "Bearer "+token)
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)

		if rec.Code != http.StatusNoContent {
			t.Fatalf("status = %d, want %d", rec.Code, http.StatusNoContent)
		}
		if rec.Body.Len() != 0 {
			t.Fatalf("expected empty 204 body, got %q", rec.Body.String())
		}
		if !bytes.Equal(gotDigest, expectedDigest.Bytes()) {
			t.Fatalf("logout digest mismatch")
		}
	})

	t.Run("missing bearer header returns 401", func(t *testing.T) {
		repo := NewRepository(RepositoryDeps{
			AuthDB:      &fakeDBTX{},
			AuthQuerier: &fakeQuerier{},
			AppQuerier:  &fakeQuerier{},
		})
		r := newTestRouter(NewHandler(NewService(repo, 4)))

		req := httptest.NewRequest(http.MethodPost, "/api/v1/logout", nil)
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)

		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("status = %d, want %d", rec.Code, http.StatusUnauthorized)
		}
	})

	t.Run("missing digest in context returns 401", func(t *testing.T) {
		repo := NewRepository(RepositoryDeps{
			AuthDB:      &fakeDBTX{},
			AuthQuerier: &fakeQuerier{},
			AppQuerier:  &fakeQuerier{},
		})
		h := NewHandler(NewService(repo, 4))
		r := gin.New()
		r.POST("/api/v1/logout", h.Logout)

		req := httptest.NewRequest(http.MethodPost, "/api/v1/logout", nil)
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)

		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("status = %d, want %d", rec.Code, http.StatusUnauthorized)
		}
	})
}

func TestSetRole(t *testing.T) {
	token, expectedDigest := makeBearerToken(9)

	t.Run("validation errors return 400", func(t *testing.T) {
		repo := NewRepository(RepositoryDeps{
			AuthDB:      &fakeDBTX{},
			AuthQuerier: &fakeQuerier{},
			AppQuerier:  &fakeQuerier{},
		})
		r := newTestRouter(NewHandler(NewService(repo, 4)))

		cases := []struct {
			name string
			path string
			body string
		}{
			{name: "id zero", path: "/api/v1/admin/users/0/roles/admin", body: `{"enabled":true}`},
			{name: "id negative", path: "/api/v1/admin/users/-3/roles/admin", body: `{"enabled":true}`},
			{name: "id non-numeric", path: "/api/v1/admin/users/abc/roles/admin", body: `{"enabled":true}`},
			{name: "empty role", path: "/api/v1/admin/users/5/roles/", body: `{"enabled":true}`},
			{name: "whitespace role", path: "/api/v1/admin/users/5/roles/%20%20", body: `{"enabled":true}`},
			{name: "missing enabled", path: "/api/v1/admin/users/5/roles/admin", body: `{}`},
			{name: "null enabled", path: "/api/v1/admin/users/5/roles/admin", body: `{"enabled":null}`},
			{name: "unknown field", path: "/api/v1/admin/users/5/roles/admin", body: `{"enabled":true,"extra":1}`},
			{name: "invalid json", path: "/api/v1/admin/users/5/roles/admin", body: `{`},
		}

		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				req := httptest.NewRequest(http.MethodPut, tc.path, strings.NewReader(tc.body))
				req.Header.Set("Authorization", "Bearer "+token)
				rec := httptest.NewRecorder()
				r.ServeHTTP(rec, req)

				if rec.Code != http.StatusBadRequest {
					t.Fatalf("status = %d, want %d (body=%s)", rec.Code, http.StatusBadRequest, rec.Body.String())
				}
				if errResp := decodeErrorBody(t, rec.Body.Bytes()); errResp.Code != "invalid_request" {
					t.Fatalf("error code = %q, want invalid_request", errResp.Code)
				}
			})
		}
	})

	for _, enabled := range []bool{true, false} {
		name := "enable role"
		body := `{"enabled":true}`
		if !enabled {
			name = "disable role"
			body = `{"enabled":false}`
		}
		t.Run(name, func(t *testing.T) {
			var gotParams database.SetRoleParams
			appQ := &fakeQuerier{
				setRoleFn: func(_ context.Context, arg database.SetRoleParams) error {
					gotParams = arg
					return nil
				},
			}
			repo := NewRepository(RepositoryDeps{
				AuthDB:      &fakeDBTX{},
				AuthQuerier: &fakeQuerier{},
				AppQuerier:  appQ,
			})
			r := newTestRouter(NewHandler(NewService(repo, 4)))

			req := httptest.NewRequest(http.MethodPut, "/api/v1/admin/users/15/roles/registrar", strings.NewReader(body))
			req.Header.Set("Authorization", "Bearer "+token)
			rec := httptest.NewRecorder()
			r.ServeHTTP(rec, req)

			if rec.Code != http.StatusNoContent {
				t.Fatalf("status = %d, want %d (body=%s)", rec.Code, http.StatusNoContent, rec.Body.String())
			}
			if !bytes.Equal(gotParams.TokenDigest, expectedDigest.Bytes()) ||
				gotParams.UserID != 15 ||
				gotParams.RoleCode != "registrar" ||
				gotParams.Enabled != enabled {
				t.Fatalf("unexpected SetRole params: %+v", gotParams)
			}
		})
	}

	t.Run("pg 23503 maps to 404", func(t *testing.T) {
		appQ := &fakeQuerier{
			setRoleFn: func(context.Context, database.SetRoleParams) error {
				return &pgconn.PgError{Code: "23503", Message: "fk violation"}
			},
		}
		repo := NewRepository(RepositoryDeps{
			AuthDB:      &fakeDBTX{},
			AuthQuerier: &fakeQuerier{},
			AppQuerier:  appQ,
		})
		r := newTestRouter(NewHandler(NewService(repo, 4)))

		req := httptest.NewRequest(http.MethodPut, "/api/v1/admin/users/999/roles/registrar", strings.NewReader(`{"enabled":true}`))
		req.Header.Set("Authorization", "Bearer "+token)
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)

		if rec.Code != http.StatusNotFound {
			t.Fatalf("status = %d, want %d (body=%s)", rec.Code, http.StatusNotFound, rec.Body.String())
		}
		if errResp := decodeErrorBody(t, rec.Body.Bytes()); errResp.Code != "not_found" {
			t.Fatalf("error code = %q, want not_found", errResp.Code)
		}
	})

	t.Run("pg 42501 maps to 403", func(t *testing.T) {
		appQ := &fakeQuerier{
			setRoleFn: func(context.Context, database.SetRoleParams) error {
				return &pgconn.PgError{Code: "42501", Message: "permission denied"}
			},
		}
		repo := NewRepository(RepositoryDeps{
			AuthDB:      &fakeDBTX{},
			AuthQuerier: &fakeQuerier{},
			AppQuerier:  appQ,
		})
		r := newTestRouter(NewHandler(NewService(repo, 4)))

		req := httptest.NewRequest(http.MethodPut, "/api/v1/admin/users/15/roles/registrar", strings.NewReader(`{"enabled":true}`))
		req.Header.Set("Authorization", "Bearer "+token)
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)

		if rec.Code != http.StatusForbidden {
			t.Fatalf("status = %d, want %d (body=%s)", rec.Code, http.StatusForbidden, rec.Body.String())
		}
		if errResp := decodeErrorBody(t, rec.Body.Bytes()); errResp.Code != "forbidden" {
			t.Fatalf("error code = %q, want forbidden", errResp.Code)
		}
	})

	t.Run("missing digest in context returns 401", func(t *testing.T) {
		repo := NewRepository(RepositoryDeps{
			AuthDB:      &fakeDBTX{},
			AuthQuerier: &fakeQuerier{},
			AppQuerier:  &fakeQuerier{},
		})
		h := NewHandler(NewService(repo, 4))
		r := gin.New()
		r.PUT("/api/v1/admin/users/:id/roles/:role", h.SetRole)

		req := httptest.NewRequest(http.MethodPut, "/api/v1/admin/users/15/roles/registrar", strings.NewReader(`{"enabled":true}`))
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)

		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("status = %d, want %d", rec.Code, http.StatusUnauthorized)
		}
	})
}

func TestLoginRepositoryEdgeCases(t *testing.T) {
	hash, err := PasswordHash("pw")
	if err != nil {
		t.Fatalf("PasswordHash() error = %v", err)
	}

	t.Run("invalid expiry timestamp returns 500", func(t *testing.T) {
		authDB := &fakeDBTX{
			queryRowFn: func(context.Context, string, ...any) pgx.Row {
				return fakeRow{scanFn: func(dest ...any) error {
					*dest[0].(*int64) = 1
					*dest[1].(*string) = hash
					*dest[2].(*int64) = 1
					return nil
				}}
			},
		}
		authQ := &fakeQuerier{
			openSessionFn: func(context.Context, database.OpenSessionParams) (pgtype.Timestamptz, error) {
				return pgtype.Timestamptz{Valid: false}, nil
			},
		}
		repo := NewRepository(RepositoryDeps{
			AuthDB:      authDB,
			AuthQuerier: authQ,
			AppQuerier:  &fakeQuerier{},
		})
		r := newTestRouter(NewHandler(NewService(repo, 4)))

		req := httptest.NewRequest(http.MethodPost, "/api/v1/login", strings.NewReader(`{"username":"alice","password":"pw"}`))
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)

		if rec.Code != http.StatusInternalServerError {
			t.Fatalf("status = %d, want %d", rec.Code, http.StatusInternalServerError)
		}
	})

	t.Run("open session 28000 maps to 401", func(t *testing.T) {
		authDB := &fakeDBTX{
			queryRowFn: func(context.Context, string, ...any) pgx.Row {
				return fakeRow{scanFn: func(dest ...any) error {
					*dest[0].(*int64) = 1
					*dest[1].(*string) = hash
					*dest[2].(*int64) = 1
					return nil
				}}
			},
		}
		authQ := &fakeQuerier{
			openSessionFn: func(context.Context, database.OpenSessionParams) (pgtype.Timestamptz, error) {
				return pgtype.Timestamptz{}, &pgconn.PgError{Code: "28000", Message: "auth changed"}
			},
		}
		repo := NewRepository(RepositoryDeps{
			AuthDB:      authDB,
			AuthQuerier: authQ,
			AppQuerier:  &fakeQuerier{},
		})
		r := newTestRouter(NewHandler(NewService(repo, 4)))

		req := httptest.NewRequest(http.MethodPost, "/api/v1/login", strings.NewReader(`{"username":"alice","password":"pw"}`))
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)

		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("status = %d, want %d", rec.Code, http.StatusUnauthorized)
		}
	})
}
