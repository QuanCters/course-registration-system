package server

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"course-registration-system/internal/handler"
	"course-registration-system/internal/httpx"
	"course-registration-system/internal/middleware"
	"course-registration-system/internal/modules/iam"
	"course-registration-system/internal/modules/registration"
	"course-registration-system/internal/modules/scheduling"

	"github.com/gin-gonic/gin"
)

func init() {
	gin.SetMode(gin.TestMode)
}

type stubDBPinger struct {
	err error
}

func (s stubDBPinger) Ping(context.Context) error {
	return s.err
}

type stubIAMStore struct {
	material iam.LoginMaterial
	loginErr error
}

func (s stubIAMStore) LoginMaterial(context.Context, string) (iam.LoginMaterial, error) {
	if s.loginErr != nil {
		return iam.LoginMaterial{}, s.loginErr
	}
	return s.material, nil
}

func (s stubIAMStore) OpenSession(context.Context, iam.UserID, iam.AuthVersion, []byte) (time.Time, error) {
	return time.Now().Add(time.Hour).UTC(), nil
}

func (s stubIAMStore) Logout(context.Context, middleware.SessionDigest) error {
	return nil
}

func (s stubIAMStore) SetRole(context.Context, middleware.SessionDigest, iam.UserID, iam.RoleCode, bool) error {
	return nil
}

type stubSchedulingStore struct{}

func (stubSchedulingStore) ListClassOptions(context.Context, middleware.SessionDigest, scheduling.OfferingID) ([]scheduling.ClassOption, error) {
	return nil, nil
}

type stubRegistrationStore struct{}

func (stubRegistrationStore) RequestSection(context.Context, middleware.SessionDigest, registration.RequestSectionInput) (registration.Receipt, error) {
	return registration.Receipt{Accepted: true, ResultCode: "enrolled"}, nil
}

func (stubRegistrationStore) CancelEnrollment(context.Context, middleware.SessionDigest, registration.EnrollmentID) error {
	return nil
}

func (stubRegistrationStore) ListMyEnrollments(context.Context, middleware.SessionDigest, registration.SemesterID) ([]registration.Enrollment, error) {
	return nil, nil
}

func (stubRegistrationStore) ListUnderfilledSections(context.Context, middleware.SessionDigest, registration.SemesterID) ([]registration.UnderfilledSection, error) {
	return nil, nil
}

func (stubRegistrationStore) ListCorequisiteReviews(context.Context, middleware.SessionDigest, registration.SemesterID) ([]registration.CorequisiteReview, error) {
	return nil, nil
}

func (stubRegistrationStore) CancelUnderfilled(context.Context, middleware.SessionDigest, registration.CancelUnderfilledInput) (int32, error) {
	return 0, nil
}

func newTestRouterDeps(pingers ...handler.DBPinger) RouterDeps {
	return RouterDeps{
		Logger:              slog.New(slog.NewJSONHandler(&bytes.Buffer{}, nil)),
		LoginRateLimitRPS:   20,
		LoginRateLimitBurst: 40,
		Health:              handler.NewHealthHandler(pingers...),
		IAM:                 iam.NewHandler(iam.NewService(stubIAMStore{loginErr: iam.ErrInvalidCredentials}, 1)),
		Scheduling:          scheduling.NewHandler(scheduling.NewService(stubSchedulingStore{})),
		Registration:        registration.NewHandler(registration.NewService(stubRegistrationStore{})),
	}
}

func assertJSONBody(t *testing.T, response *httptest.ResponseRecorder, wantStatus int, wantBody map[string]string) {
	t.Helper()
	if response.Code != wantStatus {
		t.Fatalf("status = %d, want %d (body: %s)", response.Code, wantStatus, response.Body.String())
	}
	if !strings.HasPrefix(response.Header().Get("Content-Type"), "application/json") {
		t.Fatalf("expected JSON response, got %q", response.Header().Get("Content-Type"))
	}
	var body map[string]string
	if err := json.Unmarshal(response.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if len(body) != len(wantBody) {
		t.Fatalf("body = %v, want %v", body, wantBody)
	}
	for key, want := range wantBody {
		if body[key] != want {
			t.Fatalf("body[%q] = %q, want %q", key, body[key], want)
		}
	}
}

func TestRouterResponses(t *testing.T) {
	router := NewRouter(newTestRouterDeps(stubDBPinger{}, stubDBPinger{}))
	for _, tc := range []struct {
		name   string
		method string
		path   string
		status int
		body   map[string]string
	}{
		{"health", http.MethodGet, "/health", http.StatusOK, map[string]string{"status": "ok", "service": "course-registration-system"}},
		{"versioned health", http.MethodGet, "/api/v1/health", http.StatusOK, map[string]string{"status": "ok", "service": "course-registration-system"}},
		{"unknown route", http.MethodGet, "/api/v1/missing", http.StatusNotFound, map[string]string{"code": "route_not_found", "error": "route not found"}},
		{"wrong method", http.MethodPost, "/health", http.StatusMethodNotAllowed, map[string]string{"code": "method_not_allowed", "error": "method not allowed"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			response := httptest.NewRecorder()
			router.ServeHTTP(response, httptest.NewRequest(tc.method, tc.path, nil))
			assertJSONBody(t, response, tc.status, tc.body)
		})
	}
}

func TestRouterHealthDualPools(t *testing.T) {
	unavailable := map[string]string{"status": "unavailable", "service": "course-registration-system"}
	okBody := map[string]string{"status": "ok", "service": "course-registration-system"}

	for _, tc := range []struct {
		name    string
		pingers []handler.DBPinger
		status  int
		body    map[string]string
	}{
		{
			name:    "both pools healthy",
			pingers: []handler.DBPinger{stubDBPinger{}, stubDBPinger{}},
			status:  http.StatusOK,
			body:    okBody,
		},
		{
			name:    "app pool fails",
			pingers: []handler.DBPinger{stubDBPinger{err: errors.New("app db down")}, stubDBPinger{}},
			status:  http.StatusServiceUnavailable,
			body:    unavailable,
		},
		{
			name:    "auth pool fails",
			pingers: []handler.DBPinger{stubDBPinger{}, stubDBPinger{err: errors.New("auth db down")}},
			status:  http.StatusServiceUnavailable,
			body:    unavailable,
		},
		{
			name:    "zero pingers",
			pingers: nil,
			status:  http.StatusServiceUnavailable,
			body:    unavailable,
		},
		{
			name:    "nil pinger",
			pingers: []handler.DBPinger{stubDBPinger{}, nil},
			status:  http.StatusServiceUnavailable,
			body:    unavailable,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			router := NewRouter(newTestRouterDeps(tc.pingers...))
			for _, path := range []string{"/health", "/api/v1/health"} {
				response := httptest.NewRecorder()
				router.ServeHTTP(response, httptest.NewRequest(http.MethodGet, path, nil))
				assertJSONBody(t, response, tc.status, tc.body)
			}
		})
	}
}

func TestRouterAPIV1RoutesAndAuth(t *testing.T) {
	hash, err := iam.PasswordHash("secret-pass")
	if err != nil {
		t.Fatal(err)
	}
	deps := newTestRouterDeps(stubDBPinger{}, stubDBPinger{})
	deps.IAM = iam.NewHandler(iam.NewService(stubIAMStore{
		material: iam.LoginMaterial{
			UserID:       1,
			PasswordHash: hash,
			AuthVersion:  1,
		},
	}, 2))
	router := NewRouter(deps)

	// Public login route is NOT blocked by BearerAuth.
	t.Run("public login succeeds without bearer token", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodPost, "/api/v1/login", strings.NewReader(`{"username":"student1","password":"secret-pass"}`))
		req.Header.Set("Content-Type", "application/json")
		response := httptest.NewRecorder()
		router.ServeHTTP(response, req)
		if response.Code != http.StatusOK {
			t.Fatalf("status = %d, want %d (body: %s)", response.Code, http.StatusOK, response.Body.String())
		}
	})

	// All 9 authenticated routes reject missing Authorization header with 401 unauthorized.
	protectedRoutes := []struct {
		name   string
		method string
		path   string
	}{
		{"logout", http.MethodPost, "/api/v1/logout"},
		{"admin set role", http.MethodPut, "/api/v1/admin/users/1/roles/registrar"},
		{"list offering sections", http.MethodGet, "/api/v1/offerings/1/sections"},
		{"request section", http.MethodPost, "/api/v1/registrations"},
		{"cancel enrollment", http.MethodPost, "/api/v1/registrations/cancel"},
		{"list my enrollments", http.MethodGet, "/api/v1/enrollments?semester_id=1"},
		{"underfilled sections", http.MethodGet, "/api/v1/registrar/underfilled-sections?semester_id=1"},
		{"corequisite reviews", http.MethodGet, "/api/v1/registrar/corequisite-reviews?semester_id=1"},
		{"cancel underfilled section", http.MethodPost, "/api/v1/registrar/cancel-section"},
	}

	wantUnauthorized := map[string]string{
		"code":  "unauthorized",
		"error": "unauthorized",
	}

	for _, tc := range protectedRoutes {
		t.Run("unauthenticated "+tc.name, func(t *testing.T) {
			response := httptest.NewRecorder()
			router.ServeHTTP(response, httptest.NewRequest(tc.method, tc.path, nil))
			assertJSONBody(t, response, http.StatusUnauthorized, wantUnauthorized)
		})
	}

	// Valid bearer token passes BearerAuth and reaches downstream handlers.
	var tokenBytes [32]byte
	if _, err := rand.Read(tokenBytes[:]); err != nil {
		t.Fatal(err)
	}
	bearer := "Bearer " + base64.RawURLEncoding.EncodeToString(tokenBytes[:])

	t.Run("authenticated logout reaches handler", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodPost, "/api/v1/logout", nil)
		req.Header.Set("Authorization", bearer)
		response := httptest.NewRecorder()
		router.ServeHTTP(response, req)
		if response.Code != http.StatusNoContent {
			t.Fatalf("status = %d, want %d", response.Code, http.StatusNoContent)
		}
	})

	t.Run("authenticated offering sections reaches handler", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/api/v1/offerings/1/sections", nil)
		req.Header.Set("Authorization", bearer)
		response := httptest.NewRecorder()
		router.ServeHTTP(response, req)
		if response.Code != http.StatusOK {
			t.Fatalf("status = %d, want %d", response.Code, http.StatusOK)
		}
	})

	t.Run("oversized JSON body is capped", func(t *testing.T) {
		oversized := `{"username":"` + strings.Repeat("a", int(httpx.MaxJSONBodyBytes)) + `","password":"p"}`
		req := httptest.NewRequest(http.MethodPost, "/api/v1/login", strings.NewReader(oversized))
		req.Header.Set("Content-Type", "application/json")
		response := httptest.NewRecorder()
		router.ServeHTTP(response, req)
		assertJSONBody(t, response, http.StatusBadRequest, map[string]string{
			"code":  "invalid_request",
			"error": "request body exceeds maximum size",
		})
	})
}

func TestRouterMiddlewareOrderAndRateLimit(t *testing.T) {
	var logBuf bytes.Buffer
	deps := newTestRouterDeps(stubDBPinger{}, stubDBPinger{})
	deps.Logger = slog.New(slog.NewJSONHandler(&logBuf, nil))
	deps.LoginRateLimitRPS = 1
	deps.LoginRateLimitBurst = 1

	router := NewRouter(deps)
	router.GET("/test-panic", func(c *gin.Context) {
		panic("boom")
	})

	t.Run("panic carries request_id in header and log", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/test-panic", nil)
		req.Header.Set("X-Request-ID", "req-panic-123")
		response := httptest.NewRecorder()
		router.ServeHTTP(response, req)

		assertJSONBody(t, response, http.StatusInternalServerError, map[string]string{
			"code":  "internal_error",
			"error": "internal server error",
		})
		if got := response.Header().Get("X-Request-ID"); got != "req-panic-123" {
			t.Fatalf("X-Request-ID = %q, want req-panic-123", got)
		}
		if !strings.Contains(logBuf.String(), `"request_id":"req-panic-123"`) {
			t.Fatalf("expected request_id in log output, got: %s", logBuf.String())
		}
	})

	t.Run("login rate limit triggers 429 after burst", func(t *testing.T) {
		for i := range 2 {
			req := httptest.NewRequest(http.MethodPost, "/api/v1/login", strings.NewReader(`{}`))
			req.RemoteAddr = "198.51.100.10:1234"
			response := httptest.NewRecorder()
			router.ServeHTTP(response, req)
			if i == 0 && response.Code == http.StatusTooManyRequests {
				t.Fatalf("first request should not be rate limited")
			}
			if i == 1 {
				assertJSONBody(t, response, http.StatusTooManyRequests, map[string]string{
					"code":  "rate_limited",
					"error": "too many requests",
				})
			}
		}
	})
}

func TestRouterIgnoresUntrustedForwardedHeaders(t *testing.T) {
	router := NewRouter(newTestRouterDeps(stubDBPinger{}, stubDBPinger{}))
	router.GET("/test-client-ip", func(c *gin.Context) {
		c.String(http.StatusOK, c.ClientIP())
	})

	request := httptest.NewRequest(http.MethodGet, "/test-client-ip", nil)
	request.RemoteAddr = "192.0.2.1:1234"
	request.Header.Set("X-Forwarded-For", "198.51.100.2")
	request.Header.Set("X-Real-IP", "198.51.100.3")
	response := httptest.NewRecorder()
	router.ServeHTTP(response, request)
	if got := response.Body.String(); got != "192.0.2.1" {
		t.Fatalf("client IP = %q, want direct peer 192.0.2.1", got)
	}
}
