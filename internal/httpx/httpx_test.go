package httpx_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"course-registration-system/internal/httpx"

	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5/pgconn"
)

func init() {
	gin.SetMode(gin.TestMode)
}

type sampleRequest struct {
	SectionID int64  `json:"section_id"`
	Note      string `json:"note,omitempty"`
}

func decodeErrorResponse(t *testing.T, body []byte) httpx.ErrorResponse {
	t.Helper()
	var resp httpx.ErrorResponse
	if err := json.Unmarshal(body, &resp); err != nil {
		t.Fatalf("unmarshal error response %q: %v", string(body), err)
	}
	return resp
}

func TestDecodeStrictJSON(t *testing.T) {
	t.Run("valid single json object", func(t *testing.T) {
		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		c.Request = httptest.NewRequest(http.MethodPost, "/test", strings.NewReader(`{"section_id":42}  `))

		var req sampleRequest
		if ok := httpx.DecodeStrictJSON(c, &req); !ok {
			t.Fatalf("expected DecodeStrictJSON to succeed, got status=%d body=%s", rec.Code, rec.Body.String())
		}
		if req.SectionID != 42 {
			t.Fatalf("SectionID = %d, want 42", req.SectionID)
		}
		if c.IsAborted() {
			t.Fatal("expected context not to be aborted on success")
		}
	})

	t.Run("accepts body up to 8192 bytes", func(t *testing.T) {
		prefix := `{"section_id":7,"note":"`
		suffix := `"}`
		noteLen := int(httpx.MaxJSONBodyBytes) - len(prefix) - len(suffix)
		payload := prefix + strings.Repeat("a", noteLen) + suffix
		if len(payload) != int(httpx.MaxJSONBodyBytes) {
			t.Fatalf("payload len = %d, want %d", len(payload), httpx.MaxJSONBodyBytes)
		}

		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		c.Request = httptest.NewRequest(http.MethodPost, "/test", strings.NewReader(payload))

		var req sampleRequest
		if ok := httpx.DecodeStrictJSON(c, &req); !ok {
			t.Fatalf("expected DecodeStrictJSON to succeed at max size, got status=%d body=%s", rec.Code, rec.Body.String())
		}
		if req.SectionID != 7 || len(req.Note) != noteLen {
			t.Fatalf("unexpected decoded request: section_id=%d note_len=%d", req.SectionID, len(req.Note))
		}
	})

	for _, tc := range []struct {
		name string
		body []byte
	}{
		{
			name: "unknown field",
			body: []byte(`{"section_id":1,"student_id":2}`),
		},
		{
			name: "two concatenated json objects",
			body: []byte(`{"section_id":1}{"section_id":2}`),
		},
		{
			name: "trailing non-whitespace tokens",
			body: []byte(`{"section_id":1} trailing`),
		},
		{
			name: "body larger than 8192 bytes",
			body: bytes.Join([][]byte{
				[]byte(`{"section_id":1,"note":"`),
				bytes.Repeat([]byte("x"), int(httpx.MaxJSONBodyBytes)),
				[]byte(`"}`),
			}, nil),
		},
		{
			name: "empty body",
			body: []byte(``),
		},
		{
			name: "whitespace only body",
			body: []byte("   \n\t "),
		},
		{
			name: "malformed json",
			body: []byte(`{"section_id":`),
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rec := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(rec)
			c.Request = httptest.NewRequest(http.MethodPost, "/test", bytes.NewReader(tc.body))

			var req sampleRequest
			if ok := httpx.DecodeStrictJSON(c, &req); ok {
				t.Fatal("expected DecodeStrictJSON to fail")
			}
			if !c.IsAborted() {
				t.Fatal("expected gin context to be aborted on failure")
			}
			if rec.Code != http.StatusBadRequest {
				t.Fatalf("status = %d, want %d", rec.Code, http.StatusBadRequest)
			}
			resp := decodeErrorResponse(t, rec.Body.Bytes())
			if resp.Code != "invalid_request" {
				t.Fatalf("code = %q, want %q", resp.Code, "invalid_request")
			}
			if resp.Error == "" {
				t.Fatal("expected non-empty error message")
			}
		})
	}
}

func TestWriteError(t *testing.T) {
	const leakedSecret = "postgres://reg_app:supersecret@localhost:5432/db"

	for _, tc := range []struct {
		name       string
		err        error
		wantStatus int
		wantCode   string
		wantError  string
		noLeak     string
	}{
		{
			name:       "ErrInvalidRequest",
			err:        fmt.Errorf("bad input: %w", httpx.ErrInvalidRequest),
			wantStatus: http.StatusBadRequest,
			wantCode:   "invalid_request",
		},
		{
			name:       "PgError 22004",
			err:        fmt.Errorf("set role: %w", &pgconn.PgError{Code: "22004", Message: "null value in column role"}),
			wantStatus: http.StatusBadRequest,
			wantCode:   "invalid_request",
			noLeak:     "null value in column role",
		},
		{
			name:       "ErrUnauthorized",
			err:        httpx.ErrUnauthorized,
			wantStatus: http.StatusUnauthorized,
			wantCode:   "unauthorized",
		},
		{
			name:       "PgError 28000",
			err:        &pgconn.PgError{Code: "28000", Message: "invalid session token"},
			wantStatus: http.StatusUnauthorized,
			wantCode:   "unauthorized",
			noLeak:     "invalid session token",
		},
		{
			name:       "ErrForbidden",
			err:        httpx.ErrForbidden,
			wantStatus: http.StatusForbidden,
			wantCode:   "forbidden",
		},
		{
			name:       "PgError 42501",
			err:        &pgconn.PgError{Code: "42501", Message: "insufficient privilege for table users"},
			wantStatus: http.StatusForbidden,
			wantCode:   "forbidden",
			noLeak:     "insufficient privilege",
		},
		{
			name:       "ErrNotFound",
			err:        fmt.Errorf("set role: %w", httpx.ErrNotFound),
			wantStatus: http.StatusNotFound,
			wantCode:   "not_found",
		},
		{
			name:       "PgError P1018 business rule",
			err:        fmt.Errorf("cancel: %w", &pgconn.PgError{Code: "P1018", Message: "section is not underfilled"}),
			wantStatus: http.StatusConflict,
			wantCode:   "P1018",
			wantError:  "section is not underfilled",
		},
		{
			name:       "PgError 40001 serialization conflict",
			err:        fmt.Errorf("tx: %w", &pgconn.PgError{Code: "40001", Message: "could not serialize access"}),
			wantStatus: http.StatusConflict,
			wantCode:   "concurrency_conflict",
			noLeak:     "could not serialize access",
		},
		{
			name:       "ErrConflict",
			err:        httpx.ErrConflict,
			wantStatus: http.StatusConflict,
			wantCode:   "conflict",
		},
		{
			name:       "ErrRateLimited",
			err:        httpx.ErrRateLimited,
			wantStatus: http.StatusTooManyRequests,
			wantCode:   "rate_limited",
		},
		{
			name:       "context.DeadlineExceeded",
			err:        fmt.Errorf("db query: %w", context.DeadlineExceeded),
			wantStatus: http.StatusGatewayTimeout,
			wantCode:   "gateway_timeout",
		},
		{
			name:       "plain internal error never leaks raw message",
			err:        errors.New(leakedSecret),
			wantStatus: http.StatusInternalServerError,
			wantCode:   "internal_error",
			wantError:  "internal server error",
			noLeak:     leakedSecret,
		},
		{
			name:       "unmapped PgError never leaks raw DB message",
			err:        &pgconn.PgError{Code: "42P01", Message: "relation internal_audit_log does not exist"},
			wantStatus: http.StatusInternalServerError,
			wantCode:   "internal_error",
			wantError:  "internal server error",
			noLeak:     "internal_audit_log",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rec := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(rec)
			c.Request = httptest.NewRequest(http.MethodGet, "/test", nil)

			httpx.WriteError(c, tc.err)

			if !c.IsAborted() {
				t.Fatal("expected gin context to be aborted")
			}
			if rec.Code != tc.wantStatus {
				t.Fatalf("status = %d, want %d (body=%s)", rec.Code, tc.wantStatus, rec.Body.String())
			}
			resp := decodeErrorResponse(t, rec.Body.Bytes())
			if resp.Code != tc.wantCode {
				t.Fatalf("code = %q, want %q", resp.Code, tc.wantCode)
			}
			if resp.Error == "" {
				t.Fatal("expected non-empty error field")
			}
			if tc.wantError != "" && resp.Error != tc.wantError {
				t.Fatalf("error = %q, want %q", resp.Error, tc.wantError)
			}
			if tc.noLeak != "" && strings.Contains(rec.Body.String(), tc.noLeak) {
				t.Fatalf("response body %q leaked sensitive detail %q", rec.Body.String(), tc.noLeak)
			}
		})
	}
}

func TestParsePositiveID(t *testing.T) {
	for _, tc := range []struct {
		raw  string
		want int64
	}{
		{"1", 1},
		{"42", 42},
		{"9223372036854775807", math.MaxInt64},
	} {
		got, err := httpx.ParsePositiveID(tc.raw)
		if err != nil {
			t.Fatalf("ParsePositiveID(%q) unexpected error: %v", tc.raw, err)
		}
		if got != tc.want {
			t.Fatalf("ParsePositiveID(%q) = %d, want %d", tc.raw, got, tc.want)
		}
	}

	for _, raw := range []string{"", "0", "-1", "-42", "abc", "1.5", "9223372036854775808"} {
		got, err := httpx.ParsePositiveID(raw)
		if err == nil {
			t.Fatalf("ParsePositiveID(%q) = %d, want error", raw, got)
		}
		if !errors.Is(err, httpx.ErrInvalidRequest) {
			t.Fatalf("ParsePositiveID(%q) error = %v, want errors.Is(_, ErrInvalidRequest)", raw, err)
		}
	}
}

func TestRetryOnSerializationConflict(t *testing.T) {
	t.Run("retries up to maxAttempts on 40001 and succeeds", func(t *testing.T) {
		attempts := 0
		err := httpx.RetryOnSerializationConflict(context.Background(), 3, func() error {
			attempts++
			if attempts < 3 {
				return fmt.Errorf("attempt %d: %w", attempts, &pgconn.PgError{Code: "40001", Message: "serialization failure"})
			}
			return nil
		})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if attempts != 3 {
			t.Fatalf("attempts = %d, want 3", attempts)
		}
	})

	t.Run("exhausts maxAttempts on persistent 40001", func(t *testing.T) {
		attempts := 0
		err := httpx.RetryOnSerializationConflict(context.Background(), 3, func() error {
			attempts++
			return &pgconn.PgError{Code: "40001", Message: "serialization failure"}
		})
		var pgErr *pgconn.PgError
		if !errors.As(err, &pgErr) || pgErr.Code != "40001" {
			t.Fatalf("err = %v, want PgError 40001", err)
		}
		if attempts != 3 {
			t.Fatalf("attempts = %d, want 3", attempts)
		}
	})

	t.Run("does not retry non-40001 PgError", func(t *testing.T) {
		attempts := 0
		wantErr := &pgconn.PgError{Code: "P1005", Message: "prerequisite missing"}
		err := httpx.RetryOnSerializationConflict(context.Background(), 3, func() error {
			attempts++
			return wantErr
		})
		if !errors.Is(err, wantErr) {
			t.Fatalf("err = %v, want %v", err, wantErr)
		}
		if attempts != 1 {
			t.Fatalf("attempts = %d, want 1", attempts)
		}
	})

	t.Run("does not retry io.EOF", func(t *testing.T) {
		attempts := 0
		err := httpx.RetryOnSerializationConflict(context.Background(), 3, func() error {
			attempts++
			return io.EOF
		})
		if !errors.Is(err, io.EOF) {
			t.Fatalf("err = %v, want io.EOF", err)
		}
		if attempts != 1 {
			t.Fatalf("attempts = %d, want 1", attempts)
		}
	})

	t.Run("respects ctx.Done before first attempt", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		cancel()

		attempts := 0
		err := httpx.RetryOnSerializationConflict(ctx, 3, func() error {
			attempts++
			return nil
		})
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("err = %v, want context.Canceled", err)
		}
		if attempts != 0 {
			t.Fatalf("attempts = %d, want 0", attempts)
		}
	})

	t.Run("respects ctx.Done during retry backoff", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()

		attempts := 0
		start := time.Now()
		err := httpx.RetryOnSerializationConflict(ctx, 5, func() error {
			attempts++
			cancel()
			return &pgconn.PgError{Code: "40001", Message: "serialization failure"}
		})
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("err = %v, want context.Canceled", err)
		}
		if attempts != 1 {
			t.Fatalf("attempts = %d, want 1", attempts)
		}
		if elapsed := time.Since(start); elapsed > 100*time.Millisecond {
			t.Fatalf("canceled retry took too long: %v", elapsed)
		}
	})
}
