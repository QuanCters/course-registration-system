package handler

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"course-registration-system/internal/dao"
	"course-registration-system/internal/database"
	"course-registration-system/internal/middleware"
	"course-registration-system/internal/service"

	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"
)

func newIAMTestRouter(h *IAMHandler) *gin.Engine {
	r := gin.New()
	v1 := r.Group("/api/v1")
	v1.POST("/login", h.Login)

	authed := v1.Group("")
	authed.Use(middleware.BearerAuth())
	authed.POST("/logout", h.Logout)
	authed.GET("/me", h.Me)
	return r
}

func TestLoginSuccessAndRoundTripLogout(t *testing.T) {
	password := "correct-horse-battery-staple"
	hash, err := service.PasswordHash(password)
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

	iamDAO := dao.NewIAMDAO(dao.IAMDeps{
		AuthDB:      authDB,
		AuthQuerier: authQ,
		AppQuerier:  appQ,
	})
	svc := service.NewIAMService(iamDAO, 4)
	r := newIAMTestRouter(NewIAMHandler(svc))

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

func TestLoginWrongPasswordAndInvalidInputs(t *testing.T) {
	hash, err := service.PasswordHash("real-password")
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

	iamDAO := dao.NewIAMDAO(dao.IAMDeps{
		AuthDB:      authDB,
		AuthQuerier: &fakeQuerier{},
		AppQuerier:  &fakeQuerier{},
	})
	svc := service.NewIAMService(iamDAO, 4)
	r := newIAMTestRouter(NewIAMHandler(svc))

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
	hash, err := service.PasswordHash("pw")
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

	iamDAO := dao.NewIAMDAO(dao.IAMDeps{
		AuthDB:      authDB,
		AuthQuerier: authQ,
		AppQuerier:  &fakeQuerier{},
	})
	svc := service.NewIAMService(iamDAO, 1)
	r := newIAMTestRouter(NewIAMHandler(svc))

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
		iamDAO := dao.NewIAMDAO(dao.IAMDeps{
			AuthDB:      &fakeDBTX{},
			AuthQuerier: &fakeQuerier{},
			AppQuerier:  appQ,
		})
		r := newIAMTestRouter(NewIAMHandler(service.NewIAMService(iamDAO, 4)))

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
		iamDAO := dao.NewIAMDAO(dao.IAMDeps{
			AuthDB:      &fakeDBTX{},
			AuthQuerier: &fakeQuerier{},
			AppQuerier:  &fakeQuerier{},
		})
		r := newIAMTestRouter(NewIAMHandler(service.NewIAMService(iamDAO, 4)))

		req := httptest.NewRequest(http.MethodPost, "/api/v1/logout", nil)
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)

		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("status = %d, want %d", rec.Code, http.StatusUnauthorized)
		}
	})

	t.Run("missing digest in context returns 401", func(t *testing.T) {
		iamDAO := dao.NewIAMDAO(dao.IAMDeps{
			AuthDB:      &fakeDBTX{},
			AuthQuerier: &fakeQuerier{},
			AppQuerier:  &fakeQuerier{},
		})
		h := NewIAMHandler(service.NewIAMService(iamDAO, 4))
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

func TestLoginDAOEdgeCases(t *testing.T) {
	hash, err := service.PasswordHash("pw")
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
		iamDAO := dao.NewIAMDAO(dao.IAMDeps{
			AuthDB:      authDB,
			AuthQuerier: authQ,
			AppQuerier:  &fakeQuerier{},
		})
		r := newIAMTestRouter(NewIAMHandler(service.NewIAMService(iamDAO, 4)))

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
		iamDAO := dao.NewIAMDAO(dao.IAMDeps{
			AuthDB:      authDB,
			AuthQuerier: authQ,
			AppQuerier:  &fakeQuerier{},
		})
		r := newIAMTestRouter(NewIAMHandler(service.NewIAMService(iamDAO, 4)))

		req := httptest.NewRequest(http.MethodPost, "/api/v1/login", strings.NewReader(`{"username":"alice","password":"pw"}`))
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)

		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("status = %d, want %d", rec.Code, http.StatusUnauthorized)
		}
	})
}

func TestMe(t *testing.T) {
	token, expectedDigest := makeBearerToken(31)

	t.Run("linked student succeeds and retries 40001", func(t *testing.T) {
		var attempts int
		stuID := int64(7)
		stuCode := "SV001"
		fullName := "Nguyễn Minh An"
		majorCode := "KTPM"
		majorName := "Kỹ thuật phần mềm"

		appDB := &fakeDBTX{
			queryRowFn: func(_ context.Context, _ string, args ...any) pgx.Row {
				attempts++
				if len(args) != 1 || !bytes.Equal(args[0].([]byte), expectedDigest.Bytes()) {
					t.Fatalf("unexpected api.me args: %#v", args)
				}
				if attempts == 1 {
					return fakeRow{scanFn: func(...any) error {
						return &pgconn.PgError{Code: "40001", Message: "serialization"}
					}}
				}
				return fakeRow{scanFn: func(dest ...any) error {
					*dest[0].(*int64) = 2
					*dest[1].(*string) = "sv01"
					*dest[2].(**int64) = &stuID
					*dest[3].(**string) = &stuCode
					*dest[4].(**string) = &fullName
					*dest[5].(**string) = &majorCode
					*dest[6].(**string) = &majorName
					*dest[7].(*[]string) = []string{"student"}
					*dest[8].(*[]string) = []string{"catalog.read", "enrollment.read"}
					return nil
				}}
			},
		}
		iamDAO := dao.NewIAMDAO(dao.IAMDeps{AuthDB: &fakeDBTX{}, AuthQuerier: &fakeQuerier{}, AppQuerier: &fakeQuerier{}, AppDB: appDB})
		r := newIAMTestRouter(NewIAMHandler(service.NewIAMService(iamDAO, 4)))

		req := httptest.NewRequest(http.MethodGet, "/api/v1/me", nil)
		req.Header.Set("Authorization", "Bearer "+token)
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)

		if rec.Code != http.StatusOK || attempts != 2 {
			t.Fatalf("status=%d attempts=%d body=%s", rec.Code, attempts, rec.Body.String())
		}
		var resp meResponse
		if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
			t.Fatal(err)
		}
		if resp.UserID != 2 || resp.Username != "sv01" || resp.StudentID == nil || *resp.StudentID != 7 ||
			resp.StudentCode == nil || *resp.StudentCode != "SV001" || len(resp.Roles) != 1 || len(resp.Permissions) != 2 {
			t.Fatalf("unexpected me response: %+v", resp)
		}
	})

	t.Run("unlinked staff returns null student fields and empty slices", func(t *testing.T) {
		appDB := &fakeDBTX{
			queryRowFn: func(context.Context, string, ...any) pgx.Row {
				return fakeRow{scanFn: func(dest ...any) error {
					*dest[0].(*int64) = 1
					*dest[1].(*string) = "admin"
					*dest[2].(**int64) = nil
					*dest[3].(**string) = nil
					*dest[4].(**string) = nil
					*dest[5].(**string) = nil
					*dest[6].(**string) = nil
					*dest[7].(*[]string) = nil
					*dest[8].(*[]string) = nil
					return nil
				}}
			},
		}
		iamDAO := dao.NewIAMDAO(dao.IAMDeps{AuthDB: &fakeDBTX{}, AuthQuerier: &fakeQuerier{}, AppQuerier: &fakeQuerier{}, AppDB: appDB})
		r := newIAMTestRouter(NewIAMHandler(service.NewIAMService(iamDAO, 4)))

		req := httptest.NewRequest(http.MethodGet, "/api/v1/me", nil)
		req.Header.Set("Authorization", "Bearer "+token)
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)

		if rec.Code != http.StatusOK {
			t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
		}
		if !strings.Contains(rec.Body.String(), `"roles":[]`) || !strings.Contains(rec.Body.String(), `"permissions":[]`) {
			t.Fatalf("expected non-null empty arrays, got %s", rec.Body.String())
		}
	})

	t.Run("28000 maps to 401 without retry", func(t *testing.T) {
		var attempts int
		appDB := &fakeDBTX{
			queryRowFn: func(context.Context, string, ...any) pgx.Row {
				attempts++
				return fakeRow{scanFn: func(...any) error {
					return &pgconn.PgError{Code: "28000", Message: "invalid session"}
				}}
			},
		}
		iamDAO := dao.NewIAMDAO(dao.IAMDeps{AuthDB: &fakeDBTX{}, AuthQuerier: &fakeQuerier{}, AppQuerier: &fakeQuerier{}, AppDB: appDB})
		r := newIAMTestRouter(NewIAMHandler(service.NewIAMService(iamDAO, 4)))

		req := httptest.NewRequest(http.MethodGet, "/api/v1/me", nil)
		req.Header.Set("Authorization", "Bearer "+token)
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)

		if rec.Code != http.StatusUnauthorized || attempts != 1 {
			t.Fatalf("status=%d attempts=%d", rec.Code, attempts)
		}
	})
}
