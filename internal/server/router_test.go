package server

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
)

type stubDBPinger struct {
	err error
}

func (s stubDBPinger) Ping(context.Context) error {
	return s.err
}

func TestRouterResponses(t *testing.T) {
	router := NewRouter(stubDBPinger{})
	for _, tc := range []struct {
		name   string
		method string
		path   string
		status int
		body   map[string]string
	}{
		{"health", http.MethodGet, "/health", http.StatusOK, map[string]string{"status": "ok", "service": "course-registration-system"}},
		{"versioned health", http.MethodGet, "/api/v1/health", http.StatusOK, map[string]string{"status": "ok", "service": "course-registration-system"}},
		{"unknown route", http.MethodGet, "/api/v1/missing", http.StatusNotFound, map[string]string{"error": "route not found"}},
		{"wrong method", http.MethodPost, "/health", http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			response := httptest.NewRecorder()
			router.ServeHTTP(response, httptest.NewRequest(tc.method, tc.path, nil))
			if response.Code != tc.status {
				t.Fatalf("status = %d, want %d", response.Code, tc.status)
			}
			if !strings.HasPrefix(response.Header().Get("Content-Type"), "application/json") {
				t.Fatalf("expected JSON response, got %q", response.Header().Get("Content-Type"))
			}
			var body map[string]string
			if err := json.Unmarshal(response.Body.Bytes(), &body); err != nil {
				t.Fatal(err)
			}
			if len(body) != len(tc.body) {
				t.Fatalf("body = %v, want %v", body, tc.body)
			}
			for key, want := range tc.body {
				if body[key] != want {
					t.Fatalf("body[%q] = %q, want %q", key, body[key], want)
				}
			}
		})
	}
}

func TestRouterHealthUnavailableWhenDatabaseFails(t *testing.T) {
	router := NewRouter(stubDBPinger{err: errors.New("connection refused")})
	response := httptest.NewRecorder()
	router.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/health", nil))

	if response.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want %d", response.Code, http.StatusServiceUnavailable)
	}
	var body map[string]string
	if err := json.Unmarshal(response.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if body["status"] != "unavailable" || body["service"] != "course-registration-system" {
		t.Fatalf("unexpected body: %v", body)
	}
}

func TestRouterIgnoresUntrustedForwardedHeaders(t *testing.T) {
	router := NewRouter(stubDBPinger{})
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
