package middleware

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"course-registration-system/internal/httpx"

	"github.com/gin-gonic/gin"
)

func init() {
	gin.SetMode(gin.TestMode)
}

func decodeErrorResponse(t *testing.T, body []byte) httpx.ErrorResponse {
	t.Helper()
	var resp httpx.ErrorResponse
	if err := json.Unmarshal(body, &resp); err != nil {
		t.Fatalf("unmarshal error response %q: %v", string(body), err)
	}
	return resp
}

func TestBearerAuth(t *testing.T) {
	rawToken := make([]byte, 32)
	for i := range rawToken {
		rawToken[i] = byte(i + 1)
	}
	validToken := base64.RawURLEncoding.EncodeToString(rawToken)
	expectedDigest := sha256.Sum256(rawToken)

	shortToken := base64.RawURLEncoding.EncodeToString(rawToken[:16])
	longToken := base64.RawURLEncoding.EncodeToString(append(append([]byte(nil), rawToken...), 0x99))
	paddedToken := base64.URLEncoding.EncodeToString(rawToken) // includes '=' padding

	invalidCases := []struct {
		name       string
		authHeader string
	}{
		{name: "missing header", authHeader: ""},
		{name: "wrong scheme basic", authHeader: "Basic dXNlcjpwYXNz"},
		{name: "scheme only", authHeader: "Bearer"},
		{name: "empty token after space", authHeader: "Bearer "},
		{name: "extra leading space before token", authHeader: "Bearer  " + validToken},
		{name: "invalid base64url", authHeader: "Bearer not!valid@base64"},
		{name: "padded base64url rejected by strict", authHeader: "Bearer " + paddedToken},
		{name: "too short decoded length", authHeader: "Bearer " + shortToken},
		{name: "too long decoded length", authHeader: "Bearer " + longToken},
	}

	for _, tc := range invalidCases {
		t.Run(tc.name, func(t *testing.T) {
			called := false
			r := gin.New()
			r.Use(BearerAuth())
			r.GET("/protected", func(c *gin.Context) {
				called = true
				c.Status(http.StatusOK)
			})

			req := httptest.NewRequest(http.MethodGet, "/protected", nil)
			if tc.authHeader != "" {
				req.Header.Set("Authorization", tc.authHeader)
			}
			rec := httptest.NewRecorder()
			r.ServeHTTP(rec, req)

			if called {
				t.Fatal("downstream handler should not run on invalid auth")
			}
			if rec.Code != http.StatusUnauthorized {
				t.Fatalf("status = %d, want %d (body=%s)", rec.Code, http.StatusUnauthorized, rec.Body.String())
			}
			resp := decodeErrorResponse(t, rec.Body.Bytes())
			if resp.Code != "unauthorized" || resp.Error != "unauthorized" {
				t.Fatalf("unexpected error response: %+v", resp)
			}
		})
	}

	for _, scheme := range []string{"Bearer", "bearer", "BeArEr"} {
		t.Run("valid_"+scheme, func(t *testing.T) {
			var gotDigest SessionDigest
			var gotOK bool

			r := gin.New()
			r.Use(BearerAuth())
			r.GET("/protected", func(c *gin.Context) {
				gotDigest, gotOK = SessionDigestFromContext(c.Request.Context())
				c.Status(http.StatusOK)
			})

			req := httptest.NewRequest(http.MethodGet, "/protected", nil)
			req.Header.Set("Authorization", scheme+" "+validToken)
			rec := httptest.NewRecorder()
			r.ServeHTTP(rec, req)

			if rec.Code != http.StatusOK {
				t.Fatalf("status = %d, want %d", rec.Code, http.StatusOK)
			}
			if !gotOK {
				t.Fatal("expected SessionDigest in request context")
			}
			if gotDigest != SessionDigest(expectedDigest) {
				t.Fatalf("digest mismatch: got %x, want %x", gotDigest, expectedDigest)
			}
			if !bytes.Equal(gotDigest.Bytes(), expectedDigest[:]) {
				t.Fatalf("digest.Bytes() mismatch: got %x, want %x", gotDigest.Bytes(), expectedDigest[:])
			}
		})
	}

	t.Run("absent from empty or nil context", func(t *testing.T) {
		if _, ok := SessionDigestFromContext(context.Background()); ok {
			t.Fatal("expected ok=false for empty context")
		}
		if _, ok := SessionDigestFromContext(nil); ok {
			t.Fatal("expected ok=false for nil context")
		}
	})
}

func TestRequestID(t *testing.T) {
	t.Run("generates random hex id when missing", func(t *testing.T) {
		var ctxID string
		r := gin.New()
		r.Use(RequestID())
		r.GET("/ping", func(c *gin.Context) {
			ctxID = RequestIDFromContext(c.Request.Context())
			c.Status(http.StatusOK)
		})

		req := httptest.NewRequest(http.MethodGet, "/ping", nil)
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)

		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200", rec.Code)
		}
		hdrID := rec.Header().Get("X-Request-ID")
		if hdrID == "" || hdrID != ctxID {
			t.Fatalf("header=%q ctx=%q, want non-empty equal IDs", hdrID, ctxID)
		}
		decoded, err := hex.DecodeString(hdrID)
		if err != nil || len(decoded) != 16 {
			t.Fatalf("expected 16-byte hex request id, got %q (err=%v)", hdrID, err)
		}
	})

	t.Run("reuses valid incoming X-Request-ID", func(t *testing.T) {
		const incoming = "trace-req_123.abc"
		var ctxID string
		r := gin.New()
		r.Use(RequestID())
		r.GET("/ping", func(c *gin.Context) {
			ctxID = RequestIDFromContext(c.Request.Context())
			c.Status(http.StatusOK)
		})

		req := httptest.NewRequest(http.MethodGet, "/ping", nil)
		req.Header.Set("X-Request-ID", incoming)
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)

		if rec.Header().Get("X-Request-ID") != incoming || ctxID != incoming {
			t.Fatalf("header=%q ctx=%q, want %q", rec.Header().Get("X-Request-ID"), ctxID, incoming)
		}
	})

	t.Run("replaces unsafe or oversized incoming X-Request-ID", func(t *testing.T) {
		for _, bad := range []string{"bad\nheader", "has space", strings.Repeat("a", 129)} {
			var ctxID string
			r := gin.New()
			r.Use(RequestID())
			r.GET("/ping", func(c *gin.Context) {
				ctxID = RequestIDFromContext(c.Request.Context())
				c.Status(http.StatusOK)
			})

			req := httptest.NewRequest(http.MethodGet, "/ping", nil)
			req.Header.Set("X-Request-ID", bad)
			rec := httptest.NewRecorder()
			r.ServeHTTP(rec, req)

			hdrID := rec.Header().Get("X-Request-ID")
			if hdrID == "" || hdrID == bad || hdrID != ctxID {
				t.Fatalf("expected sanitized generated ID for %q, got hdr=%q ctx=%q", bad, hdrID, ctxID)
			}
		}
	})

	t.Run("empty or nil context returns empty string", func(t *testing.T) {
		if got := RequestIDFromContext(context.Background()); got != "" {
			t.Fatalf("got %q, want empty", got)
		}
		if got := RequestIDFromContext(nil); got != "" {
			t.Fatalf("got %q, want empty", got)
		}
	})
}

func TestLogger(t *testing.T) {
	t.Run("logs structured metadata without leaking auth or body", func(t *testing.T) {
		var buf bytes.Buffer
		logger := slog.New(slog.NewJSONHandler(&buf, nil))

		rawToken := bytes.Repeat([]byte{0xab}, 32)
		encodedToken := base64.RawURLEncoding.EncodeToString(rawToken)
		digest := sha256.Sum256(rawToken)
		digestHex := hex.EncodeToString(digest[:])
		secretBody := `{"password":"super-secret-password"}`

		r := gin.New()
		r.Use(RequestID(), Logger(logger), BearerAuth())
		r.POST("/api/v1/sections/:id/enroll", func(c *gin.Context) {
			_, _ = io.ReadAll(c.Request.Body)
			c.Status(http.StatusCreated)
		})

		req := httptest.NewRequest(http.MethodPost, "/api/v1/sections/42/enroll?secret=xyz", strings.NewReader(secretBody))
		req.Header.Set("X-Request-ID", "req-log-test-1")
		req.Header.Set("Authorization", "Bearer "+encodedToken)
		req.RemoteAddr = "198.51.100.10:54321"
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)

		if rec.Code != http.StatusCreated {
			t.Fatalf("status = %d, want 201", rec.Code)
		}

		var entry map[string]any
		if err := json.Unmarshal(buf.Bytes(), &entry); err != nil {
			t.Fatalf("unmarshal log %q: %v", buf.String(), err)
		}
		if entry["request_id"] != "req-log-test-1" {
			t.Fatalf("request_id = %v, want req-log-test-1", entry["request_id"])
		}
		if entry["method"] != http.MethodPost {
			t.Fatalf("method = %v, want POST", entry["method"])
		}
		if entry["path"] != "/api/v1/sections/:id/enroll" {
			t.Fatalf("path = %v, want route template /api/v1/sections/:id/enroll", entry["path"])
		}
		if entry["status"] != float64(http.StatusCreated) {
			t.Fatalf("status = %v, want 201", entry["status"])
		}
		if _, ok := entry["latency_ms"]; !ok {
			t.Fatal("expected latency_ms field in log entry")
		}
		if entry["client_ip"] != "198.51.100.10" {
			t.Fatalf("client_ip = %v, want 198.51.100.10", entry["client_ip"])
		}

		logged := buf.String()
		for _, forbidden := range []string{"Authorization", encodedToken, digestHex, "super-secret-password", "secret=xyz"} {
			if strings.Contains(logged, forbidden) {
				t.Fatalf("log output leaked sensitive value %q: %s", forbidden, logged)
			}
		}
	})

	t.Run("nil logger falls back to slog.Default safely", func(t *testing.T) {
		var buf bytes.Buffer
		orig := slog.Default()
		slog.SetDefault(slog.New(slog.NewJSONHandler(&buf, nil)))
		t.Cleanup(func() { slog.SetDefault(orig) })

		r := gin.New()
		r.Use(Logger(nil))
		r.GET("/health", func(c *gin.Context) {
			c.Status(http.StatusOK)
		})

		req := httptest.NewRequest(http.MethodGet, "/health", nil)
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)

		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200", rec.Code)
		}
		if !strings.Contains(buf.String(), "/health") {
			t.Fatalf("expected default logger to record /health, got %q", buf.String())
		}
	})
}

func TestRecovery(t *testing.T) {
	var slogBuf bytes.Buffer
	origLogger := slog.Default()
	slog.SetDefault(slog.New(slog.NewJSONHandler(&slogBuf, nil)))
	t.Cleanup(func() { slog.SetDefault(origLogger) })

	var ginErrBuf bytes.Buffer
	origErrWriter := gin.DefaultErrorWriter
	gin.DefaultErrorWriter = &ginErrBuf
	t.Cleanup(func() { gin.DefaultErrorWriter = origErrWriter })

	r := gin.New()
	r.Use(RequestID(), Recovery())
	r.GET("/boom", func(c *gin.Context) {
		panic(errors.New("unexpected failure"))
	})
	r.GET("/ok", func(c *gin.Context) {
		c.Status(http.StatusNoContent)
	})

	t.Run("recovers panic with 500 JSON and safe slog", func(t *testing.T) {
		slogBuf.Reset()
		ginErrBuf.Reset()

		req := httptest.NewRequest(http.MethodGet, "/boom", nil)
		req.Header.Set("X-Request-ID", "req-panic-1")
		req.Header.Set("Authorization", "Bearer top-secret-token-value")
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)

		if rec.Code != http.StatusInternalServerError {
			t.Fatalf("status = %d, want 500", rec.Code)
		}
		resp := decodeErrorResponse(t, rec.Body.Bytes())
		if resp.Code != "internal_error" || resp.Error != "internal server error" {
			t.Fatalf("unexpected error response: %+v", resp)
		}
		if ginErrBuf.Len() != 0 {
			t.Fatalf("expected no raw Gin error writer dump, got %q", ginErrBuf.String())
		}
		logOut := slogBuf.String()
		if !strings.Contains(logOut, "req-panic-1") || !strings.Contains(logOut, "unexpected failure") {
			t.Fatalf("expected slog error entry with request_id and panic error, got %q", logOut)
		}
		if strings.Contains(logOut, "Authorization") || strings.Contains(logOut, "top-secret-token-value") {
			t.Fatalf("panic log leaked Authorization header/token: %q", logOut)
		}
	})

	t.Run("passes through normal requests", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/ok", nil)
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)

		if rec.Code != http.StatusNoContent {
			t.Fatalf("status = %d, want 204", rec.Code)
		}
	})
}

func TestMaxBodySize(t *testing.T) {
	r := gin.New()
	r.Use(MaxBodySize(16))
	r.POST("/data", func(c *gin.Context) {
		data, err := io.ReadAll(c.Request.Body)
		if err != nil {
			var maxBytesErr *http.MaxBytesError
			if errors.As(err, &maxBytesErr) {
				c.AbortWithStatus(http.StatusRequestEntityTooLarge)
				return
			}
			c.AbortWithStatus(http.StatusBadRequest)
			return
		}
		c.Data(http.StatusOK, "text/plain", data)
	})

	t.Run("within limit succeeds", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodPost, "/data", strings.NewReader("0123456789abcdef"))
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)

		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200", rec.Code)
		}
		if rec.Body.String() != "0123456789abcdef" {
			t.Fatalf("body = %q, want 0123456789abcdef", rec.Body.String())
		}
	})

	t.Run("exceeding limit triggers MaxBytesError", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodPost, "/data", strings.NewReader("0123456789abcdefg"))
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)

		if rec.Code != http.StatusRequestEntityTooLarge {
			t.Fatalf("status = %d, want 413", rec.Code)
		}
	})

	t.Run("non-positive limit is pass-through", func(t *testing.T) {
		rNoLimit := gin.New()
		rNoLimit.Use(MaxBodySize(0))
		rNoLimit.POST("/data", func(c *gin.Context) {
			data, err := io.ReadAll(c.Request.Body)
			if err != nil {
				c.AbortWithStatus(http.StatusBadRequest)
				return
			}
			c.Data(http.StatusOK, "text/plain", data)
		})

		req := httptest.NewRequest(http.MethodPost, "/data", strings.NewReader(strings.Repeat("x", 64)))
		rec := httptest.NewRecorder()
		rNoLimit.ServeHTTP(rec, req)

		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200", rec.Code)
		}
	})
}

func TestLoginRateLimit(t *testing.T) {
	t.Run("allows burst then returns 429 with Retry-After and isolates per IP", func(t *testing.T) {
		r := gin.New()
		r.Use(LoginRateLimit(0.5, 3))
		var handled int
		r.POST("/login", func(c *gin.Context) {
			handled++
			c.Status(http.StatusOK)
		})

		for i := range 3 {
			req := httptest.NewRequest(http.MethodPost, "/login", nil)
			req.RemoteAddr = "203.0.113.10:1234"
			rec := httptest.NewRecorder()
			r.ServeHTTP(rec, req)
			if rec.Code != http.StatusOK {
				t.Fatalf("request %d status = %d, want 200", i, rec.Code)
			}
		}

		// 4th request from same IP should be rate-limited.
		req := httptest.NewRequest(http.MethodPost, "/login", nil)
		req.RemoteAddr = "203.0.113.10:5678"
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)

		if rec.Code != http.StatusTooManyRequests {
			t.Fatalf("status = %d, want 429 (body=%s)", rec.Code, rec.Body.String())
		}
		resp := decodeErrorResponse(t, rec.Body.Bytes())
		if resp.Code != "rate_limited" || resp.Error != "too many requests" {
			t.Fatalf("unexpected error response: %+v", resp)
		}
		retryAfter, err := strconv.Atoi(rec.Header().Get("Retry-After"))
		if err != nil || retryAfter < 1 {
			t.Fatalf("Retry-After = %q (err=%v), want integer >= 1", rec.Header().Get("Retry-After"), err)
		}
		if handled != 3 {
			t.Fatalf("handler executed %d times, want 3", handled)
		}

		// Different IP still has full burst.
		reqOther := httptest.NewRequest(http.MethodPost, "/login", nil)
		reqOther.RemoteAddr = "203.0.113.11:1234"
		recOther := httptest.NewRecorder()
		r.ServeHTTP(recOther, reqOther)
		if recOther.Code != http.StatusOK {
			t.Fatalf("other IP status = %d, want 200", recOther.Code)
		}
	})

	t.Run("rps <= 0 is pass-through", func(t *testing.T) {
		for _, rps := range []float64{0, -1} {
			r := gin.New()
			r.Use(LoginRateLimit(rps, 1))
			r.POST("/login", func(c *gin.Context) {
				c.Status(http.StatusOK)
			})

			for i := range 5 {
				req := httptest.NewRequest(http.MethodPost, "/login", nil)
				req.RemoteAddr = "203.0.113.20:1000"
				rec := httptest.NewRecorder()
				r.ServeHTTP(rec, req)
				if rec.Code != http.StatusOK {
					t.Fatalf("rps=%v request %d status=%d, want 200", rps, i, rec.Code)
				}
			}
		}
	})

	t.Run("concurrent requests safe under -race", func(t *testing.T) {
		r := gin.New()
		r.Use(LoginRateLimit(1, 5))
		r.POST("/login", func(c *gin.Context) {
			c.Status(http.StatusOK)
		})

		const workers = 20
		var okCount atomic.Int32
		var limitedCount atomic.Int32
		var wg sync.WaitGroup
		wg.Add(workers)
		for range workers {
			go func() {
				defer wg.Done()
				req := httptest.NewRequest(http.MethodPost, "/login", nil)
				req.RemoteAddr = "192.0.2.50:9999"
				rec := httptest.NewRecorder()
				r.ServeHTTP(rec, req)
				switch rec.Code {
				case http.StatusOK:
					okCount.Add(1)
				case http.StatusTooManyRequests:
					limitedCount.Add(1)
				default:
					t.Errorf("unexpected status %d", rec.Code)
				}
			}()
		}
		wg.Wait()

		if okCount.Load() != 5 {
			t.Fatalf("okCount = %d, want 5", okCount.Load())
		}
		if limitedCount.Load() != workers-5 {
			t.Fatalf("limitedCount = %d, want %d", limitedCount.Load(), workers-5)
		}
	})

	t.Run("refill and lazy eviction work deterministically", func(t *testing.T) {
		now := time.Unix(1_700_000_000, 0)
		lim := newIPRateLimiter(2, 2, func() time.Time { return now })

		if ok, _ := lim.allow("10.0.0.1"); !ok {
			t.Fatal("1st request should succeed")
		}
		if ok, _ := lim.allow("10.0.0.1"); !ok {
			t.Fatal("2nd request should succeed")
		}
		if ok, retry := lim.allow("10.0.0.1"); ok || retry != 1 {
			t.Fatalf("3rd request got ok=%v retry=%d, want false, 1", ok, retry)
		}

		// Advance 500ms at 2 rps -> +1 token -> allowed again.
		now = now.Add(500 * time.Millisecond)
		if ok, _ := lim.allow("10.0.0.1"); !ok {
			t.Fatal("request after 500ms refill should succeed")
		}

		// Add another IP, then advance past idleTTL + sweepInterval to trigger lazy eviction.
		if ok, _ := lim.allow("10.0.0.2"); !ok {
			t.Fatal("other IP should succeed")
		}
		now = now.Add(lim.idleTTL + lim.sweepInterval + time.Second)
		if ok, _ := lim.allow("10.0.0.3"); !ok {
			t.Fatal("new IP after sweep should succeed")
		}

		lim.mu.Lock()
		_, hasIP1 := lim.buckets["10.0.0.1"]
		_, hasIP2 := lim.buckets["10.0.0.2"]
		_, hasIP3 := lim.buckets["10.0.0.3"]
		lim.mu.Unlock()

		if hasIP1 || hasIP2 {
			t.Fatalf("expected stale buckets to be lazily evicted: hasIP1=%v hasIP2=%v", hasIP1, hasIP2)
		}
		if !hasIP3 {
			t.Fatal("expected active bucket 10.0.0.3 to remain")
		}
	})

	t.Run("caps bucket map at maxRateLimitBuckets by evicting oldest", func(t *testing.T) {
		now := time.Unix(1_700_000_000, 0)
		lim := newIPRateLimiter(1, 2, func() time.Time { return now })

		for i := range maxRateLimitBuckets {
			now = now.Add(time.Millisecond)
			if ok, _ := lim.allow("ip-" + strconv.Itoa(i)); !ok {
				t.Fatalf("expected ip-%d to be allowed", i)
			}
		}

		now = now.Add(time.Millisecond)
		if ok, _ := lim.allow("ip-overflow"); !ok {
			t.Fatal("expected overflow IP to be allowed")
		}

		lim.mu.Lock()
		count := len(lim.buckets)
		_, hasOldest := lim.buckets["ip-0"]
		_, hasOverflow := lim.buckets["ip-overflow"]
		lim.mu.Unlock()

		if count != maxRateLimitBuckets {
			t.Fatalf("bucket count = %d, want %d", count, maxRateLimitBuckets)
		}
		if hasOldest {
			t.Fatal("expected oldest bucket ip-0 to be evicted")
		}
		if !hasOverflow {
			t.Fatal("expected ip-overflow bucket to be present")
		}
	})
}
