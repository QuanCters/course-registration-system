package router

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

	"course-registration-system/internal/admin"
	"course-registration-system/internal/entity"
	"course-registration-system/internal/handler"
	"course-registration-system/internal/httpx"
	"course-registration-system/internal/middleware"
	"course-registration-system/internal/service"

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
	material entity.LoginMaterial
	loginErr error
}

func (s stubIAMStore) LoginMaterial(context.Context, string) (entity.LoginMaterial, error) {
	if s.loginErr != nil {
		return entity.LoginMaterial{}, s.loginErr
	}
	return s.material, nil
}

func (s stubIAMStore) OpenSession(context.Context, entity.UserID, entity.AuthVersion, []byte) (time.Time, error) {
	return time.Now().Add(time.Hour).UTC(), nil
}

func (s stubIAMStore) Logout(context.Context, middleware.SessionDigest) error {
	return nil
}

func (s stubIAMStore) SetRole(context.Context, middleware.SessionDigest, entity.UserID, entity.RoleCode, bool) error {
	return nil
}

func (s stubIAMStore) CreateUser(context.Context, middleware.SessionDigest, entity.CreateUserInput) (entity.CreatedUser, error) {
	return entity.CreatedUser{}, nil
}

func (s stubIAMStore) LinkStudent(context.Context, middleware.SessionDigest, entity.UserID, *entity.StudentID) error {
	return nil
}

func (s stubIAMStore) Me(context.Context, middleware.SessionDigest) (entity.ActorProfile, error) {
	return entity.ActorProfile{}, nil
}

type stubSchedulingStore struct{}

func (stubSchedulingStore) ListClassOptions(context.Context, middleware.SessionDigest, entity.OfferingID) ([]entity.ClassOption, error) {
	return nil, nil
}

func (stubSchedulingStore) ListSemesters(context.Context, middleware.SessionDigest) ([]entity.SemesterSummary, error) {
	return nil, nil
}

func (stubSchedulingStore) ListSemesterOfferings(context.Context, middleware.SessionDigest, entity.OfferingSearchInput) (entity.OfferingPage, error) {
	return entity.OfferingPage{}, nil
}

type stubRegistrationStore struct{}

func (stubRegistrationStore) RequestSection(context.Context, middleware.SessionDigest, entity.RequestSectionInput) (entity.Receipt, error) {
	return entity.Receipt{Accepted: true, ResultCode: "enrolled"}, nil
}

func (stubRegistrationStore) CancelEnrollment(context.Context, middleware.SessionDigest, entity.CancelEnrollmentInput) error {
	return nil
}

func (stubRegistrationStore) GetRegistrationRequestStatus(context.Context, middleware.SessionDigest, string) (entity.RegistrationRequestStatus, error) {
	return entity.RegistrationRequestStatus{}, nil
}

func (stubRegistrationStore) ListMyEnrollments(context.Context, middleware.SessionDigest, entity.SemesterID) ([]entity.Enrollment, error) {
	return nil, nil
}

func (stubRegistrationStore) ListMyEnrollmentDetails(context.Context, middleware.SessionDigest, entity.SemesterID) ([]entity.EnrollmentDetail, error) {
	return nil, nil
}

func (stubRegistrationStore) ListUnderfilledSections(context.Context, middleware.SessionDigest, entity.SemesterID) ([]entity.UnderfilledSection, error) {
	return nil, nil
}

func (stubRegistrationStore) ListCorequisiteReviews(context.Context, middleware.SessionDigest, entity.SemesterID) ([]entity.CorequisiteReview, error) {
	return nil, nil
}

func (stubRegistrationStore) CancelUnderfilled(context.Context, middleware.SessionDigest, entity.CancelUnderfilledInput) (int32, error) {
	return 0, nil
}

func newTestRouterDeps(pingers ...handler.DBPinger) Deps {
	iamStore := stubIAMStore{loginErr: entity.ErrInvalidCredentials}
	return Deps{
		Logger:              slog.New(slog.NewJSONHandler(&bytes.Buffer{}, nil)),
		LoginRateLimitRPS:   20,
		LoginRateLimitBurst: 40,
		Health:              handler.NewHealthHandler(pingers...),
		IAM:                 handler.NewIAMHandler(service.NewIAMService(iamStore, 1)),
		Admin:               admin.NewHandler(admin.NewService(iamStore, service.PasswordHash)),
		Scheduling:          handler.NewSchedulingHandler(service.NewSchedulingService(stubSchedulingStore{})),
		Registration:        handler.NewRegistrationHandler(service.NewRegistrationService(stubRegistrationStore{})),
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
	r := New(newTestRouterDeps(stubDBPinger{}, stubDBPinger{}))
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
			r.ServeHTTP(response, httptest.NewRequest(tc.method, tc.path, nil))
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
			r := New(newTestRouterDeps(tc.pingers...))
			for _, path := range []string{"/health", "/api/v1/health"} {
				response := httptest.NewRecorder()
				r.ServeHTTP(response, httptest.NewRequest(http.MethodGet, path, nil))
				assertJSONBody(t, response, tc.status, tc.body)
			}
		})
	}
}

func TestRouterAPIV1RoutesAndAuth(t *testing.T) {
	hash, err := service.PasswordHash("secret-pass")
	if err != nil {
		t.Fatal(err)
	}
	deps := newTestRouterDeps(stubDBPinger{}, stubDBPinger{})
	deps.IAM = handler.NewIAMHandler(service.NewIAMService(stubIAMStore{
		material: entity.LoginMaterial{
			UserID:       1,
			PasswordHash: hash,
			AuthVersion:  1,
		},
	}, 2))
	r := New(deps)

	// Public login route is NOT blocked by BearerAuth.
	t.Run("public login succeeds without bearer token", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodPost, "/api/v1/login", strings.NewReader(`{"username":"student1","password":"secret-pass"}`))
		req.Header.Set("Content-Type", "application/json")
		response := httptest.NewRecorder()
		r.ServeHTTP(response, req)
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
		{"me", http.MethodGet, "/api/v1/me"},
		{"semesters", http.MethodGet, "/api/v1/semesters"},
		{"semester offerings", http.MethodGet, "/api/v1/semesters/1/offerings"},
		{"admin create user", http.MethodPost, "/api/v1/admin/users"},
		{"admin link student", http.MethodPut, "/api/v1/admin/users/1/student"},
		{"admin unlink student", http.MethodDelete, "/api/v1/admin/users/1/student"},
		{"admin set role", http.MethodPut, "/api/v1/admin/users/1/roles/registrar"},
		{"list offering sections", http.MethodGet, "/api/v1/offerings/1/sections"},
		{"request section", http.MethodPost, "/api/v1/registrations"},
		{"cancel enrollment", http.MethodPost, "/api/v1/registrations/cancel"},
		{"list my enrollments", http.MethodGet, "/api/v1/enrollments?semester_id=1"},
		{"list my enrollment details", http.MethodGet, "/api/v1/enrollments/details?semester_id=1"},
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
			r.ServeHTTP(response, httptest.NewRequest(tc.method, tc.path, nil))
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
		r.ServeHTTP(response, req)
		if response.Code != http.StatusNoContent {
			t.Fatalf("status = %d, want %d", response.Code, http.StatusNoContent)
		}
	})

	t.Run("authenticated offering sections reaches handler", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/api/v1/offerings/1/sections", nil)
		req.Header.Set("Authorization", bearer)
		response := httptest.NewRecorder()
		r.ServeHTTP(response, req)
		if response.Code != http.StatusOK {
			t.Fatalf("status = %d, want %d", response.Code, http.StatusOK)
		}
	})

	t.Run("oversized JSON body is capped", func(t *testing.T) {
		oversized := `{"username":"` + strings.Repeat("a", int(httpx.MaxJSONBodyBytes)) + `","password":"p"}`
		req := httptest.NewRequest(http.MethodPost, "/api/v1/login", strings.NewReader(oversized))
		req.Header.Set("Content-Type", "application/json")
		response := httptest.NewRecorder()
		r.ServeHTTP(response, req)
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

	r := New(deps)
	r.GET("/test-panic", func(c *gin.Context) {
		panic("boom")
	})

	t.Run("panic carries request_id in header and log", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/test-panic", nil)
		req.Header.Set("X-Request-ID", "req-panic-123")
		response := httptest.NewRecorder()
		r.ServeHTTP(response, req)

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
			r.ServeHTTP(response, req)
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
	r := New(newTestRouterDeps(stubDBPinger{}, stubDBPinger{}))
	r.GET("/test-client-ip", func(c *gin.Context) {
		c.String(http.StatusOK, c.ClientIP())
	})

	request := httptest.NewRequest(http.MethodGet, "/test-client-ip", nil)
	request.RemoteAddr = "192.0.2.1:1234"
	request.Header.Set("X-Forwarded-For", "198.51.100.2")
	request.Header.Set("X-Real-IP", "198.51.100.3")
	response := httptest.NewRecorder()
	r.ServeHTTP(response, request)
	if got := response.Body.String(); got != "192.0.2.1" {
		t.Fatalf("client IP = %q, want direct peer 192.0.2.1", got)
	}
}

func TestRouterTrustedProxyRateLimitIsolation(t *testing.T) {
	deps := newTestRouterDeps(stubDBPinger{}, stubDBPinger{})
	deps.LoginRateLimitRPS = 0.001
	deps.LoginRateLimitBurst = 1
	deps.TrustedProxyCIDRs = []string{"127.0.0.1/32"}
	r := New(deps)

	// 1. First client IP behind trusted proxy consumes its burst=1 bucket, 2nd triggers 429.
	req1 := httptest.NewRequest(http.MethodPost, "/api/v1/login", strings.NewReader(`{}`))
	req1.RemoteAddr = "127.0.0.1:41000"
	req1.Header.Set("X-Forwarded-For", "198.51.100.10")
	rec1 := httptest.NewRecorder()
	r.ServeHTTP(rec1, req1)
	if rec1.Code == http.StatusTooManyRequests {
		t.Fatalf("first request for client 1 should not be rate limited")
	}

	req2 := httptest.NewRequest(http.MethodPost, "/api/v1/login", strings.NewReader(`{}`))
	req2.RemoteAddr = "127.0.0.1:41000"
	req2.Header.Set("X-Forwarded-For", "198.51.100.10")
	rec2 := httptest.NewRecorder()
	r.ServeHTTP(rec2, req2)
	if rec2.Code != http.StatusTooManyRequests {
		t.Fatalf("second request for client 1 status = %d, want 429", rec2.Code)
	}

	// 2. Second client IP behind the same trusted proxy has an independent bucket.
	req3 := httptest.NewRequest(http.MethodPost, "/api/v1/login", strings.NewReader(`{}`))
	req3.RemoteAddr = "127.0.0.1:41001"
	req3.Header.Set("X-Forwarded-For", "198.51.100.20")
	rec3 := httptest.NewRecorder()
	r.ServeHTTP(rec3, req3)
	if rec3.Code == http.StatusTooManyRequests {
		t.Fatalf("first request for client 2 behind proxy should not be rate limited")
	}

	// 3. Untrusted direct peer cannot spoof X-Forwarded-For to bypass its bucket.
	req4 := httptest.NewRequest(http.MethodPost, "/api/v1/login", strings.NewReader(`{}`))
	req4.RemoteAddr = "192.0.2.55:41000"
	req4.Header.Set("X-Forwarded-For", "203.0.113.1")
	rec4 := httptest.NewRecorder()
	r.ServeHTTP(rec4, req4)
	if rec4.Code == http.StatusTooManyRequests {
		t.Fatalf("first request from untrusted peer should not be rate limited")
	}

	req5 := httptest.NewRequest(http.MethodPost, "/api/v1/login", strings.NewReader(`{}`))
	req5.RemoteAddr = "192.0.2.55:41000"
	req5.Header.Set("X-Forwarded-For", "203.0.113.2")
	rec5 := httptest.NewRecorder()
	r.ServeHTTP(rec5, req5)
	if rec5.Code != http.StatusTooManyRequests {
		t.Fatalf("second request from untrusted peer with spoofed XFF status = %d, want 429", rec5.Code)
	}
}

func TestRouterNewWithErrorRejectsInvalidProxyCIDR(t *testing.T) {
	deps := newTestRouterDeps(stubDBPinger{}, stubDBPinger{})
	deps.TrustedProxyCIDRs = []string{"invalid-cidr"}
	if _, err := NewWithError(deps); err == nil {
		t.Fatal("expected NewWithError to fail on invalid TrustedProxyCIDRs")
	}
}
