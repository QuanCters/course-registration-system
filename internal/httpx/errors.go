package httpx

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5/pgconn"
)

// ErrorResponse is the standard JSON error payload returned by HTTP handlers and middleware.
type ErrorResponse struct {
	Code  string `json:"code"`
	Error string `json:"error"`
}

var (
	// ErrInvalidRequest indicates malformed input, unknown JSON fields, or invalid parameters.
	ErrInvalidRequest = errors.New("invalid request")
	// ErrUnauthorized indicates missing or invalid authentication credentials.
	ErrUnauthorized = errors.New("unauthorized")
	// ErrForbidden indicates an authenticated caller lacks permission for the operation.
	ErrForbidden = errors.New("forbidden")
	// ErrNotFound indicates the requested resource does not exist.
	ErrNotFound = errors.New("not found")
	// ErrConflict indicates a state or concurrency conflict.
	ErrConflict = errors.New("conflict")
	// ErrRateLimited indicates the caller exceeded a rate or concurrency limit.
	ErrRateLimited = errors.New("rate limited")
)

// WriteError maps domain, context, and PostgreSQL errors into a standardized ErrorResponse.
// Unmapped errors are logged with slog.ErrorContext and returned as an opaque 500 response.
func WriteError(c *gin.Context, err error) {
	if err == nil {
		return
	}

	if status, resp, ok := classifyError(err); ok {
		c.AbortWithStatusJSON(status, resp)
		return
	}

	ctx := context.Background()
	if c.Request != nil {
		ctx = c.Request.Context()
	}
	slog.ErrorContext(ctx, "unhandled request error", "path", c.FullPath(), "error", err)
	c.AbortWithStatusJSON(http.StatusInternalServerError, ErrorResponse{
		Code:  "internal_error",
		Error: "internal server error",
	})
}

func classifyError(err error) (int, ErrorResponse, bool) {
	switch {
	case errors.Is(err, ErrInvalidRequest):
		return http.StatusBadRequest, ErrorResponse{Code: "invalid_request", Error: "invalid request"}, true
	case errors.Is(err, ErrUnauthorized):
		return http.StatusUnauthorized, ErrorResponse{Code: "unauthorized", Error: "unauthorized"}, true
	case errors.Is(err, ErrForbidden):
		return http.StatusForbidden, ErrorResponse{Code: "forbidden", Error: "forbidden"}, true
	case errors.Is(err, ErrNotFound):
		return http.StatusNotFound, ErrorResponse{Code: "not_found", Error: "not found"}, true
	case errors.Is(err, ErrConflict):
		return http.StatusConflict, ErrorResponse{Code: "conflict", Error: "conflict"}, true
	case errors.Is(err, ErrRateLimited):
		return http.StatusTooManyRequests, ErrorResponse{Code: "rate_limited", Error: "rate limited"}, true
	case errors.Is(err, context.DeadlineExceeded):
		return http.StatusGatewayTimeout, ErrorResponse{Code: "gateway_timeout", Error: "gateway timeout"}, true
	}

	var pgErr *pgconn.PgError
	if !errors.As(err, &pgErr) {
		return 0, ErrorResponse{}, false
	}

	switch {
	case pgErr.Code == "22004":
		return http.StatusBadRequest, ErrorResponse{Code: "invalid_request", Error: "invalid request"}, true
	case pgErr.Code == "28000":
		return http.StatusUnauthorized, ErrorResponse{Code: "unauthorized", Error: "unauthorized"}, true
	case pgErr.Code == "42501":
		return http.StatusForbidden, ErrorResponse{Code: "forbidden", Error: "forbidden"}, true
	case pgErr.Code == "40001":
		return http.StatusConflict, ErrorResponse{Code: "concurrency_conflict", Error: "concurrency conflict"}, true
	case strings.HasPrefix(pgErr.Code, "P1"):
		msg := pgErr.Message
		if msg == "" {
			msg = "conflict"
		}
		return http.StatusConflict, ErrorResponse{Code: pgErr.Code, Error: msg}, true
	default:
		return 0, ErrorResponse{}, false
	}
}
