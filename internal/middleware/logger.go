package middleware

import (
	"context"
	"log/slog"
	"time"

	"github.com/gin-gonic/gin"
)

// Logger emits a structured slog entry for each completed HTTP request without
// recording Authorization headers, tokens, digests, query parameters, or bodies.
func Logger(logger *slog.Logger) gin.HandlerFunc {
	return func(c *gin.Context) {
		start := time.Now()
		c.Next()

		activeLogger := logger
		if activeLogger == nil {
			activeLogger = slog.Default()
		}

		ctx := context.Background()
		method := ""
		if c.Request != nil {
			ctx = c.Request.Context()
			method = c.Request.Method
		}

		activeLogger.InfoContext(ctx, "http_request",
			"request_id", RequestIDFromContext(ctx),
			"method", method,
			"path", c.FullPath(),
			"status", c.Writer.Status(),
			"latency_ms", time.Since(start).Milliseconds(),
			"client_ip", c.ClientIP(),
		)
	}
}
