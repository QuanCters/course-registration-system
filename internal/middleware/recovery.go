package middleware

import (
	"context"
	"log/slog"
	"net/http"
	"runtime/debug"

	"course-registration-system/internal/httpx"

	"github.com/gin-gonic/gin"
)

// Recovery recovers from handler panics, logs them via slog.ErrorContext without
// dumping raw HTTP headers, and aborts with a standardized 500 JSON error payload.
func Recovery() gin.HandlerFunc {
	return gin.CustomRecoveryWithWriter(nil, func(c *gin.Context, recovered any) {
		ctx := context.Background()
		method := ""
		if c.Request != nil {
			ctx = c.Request.Context()
			method = c.Request.Method
		}

		slog.ErrorContext(ctx, "panic recovered",
			"request_id", RequestIDFromContext(ctx),
			"method", method,
			"path", c.FullPath(),
			"panic", recovered,
			"stack", string(debug.Stack()),
		)

		c.AbortWithStatusJSON(http.StatusInternalServerError, httpx.ErrorResponse{
			Code:  "internal_error",
			Error: "internal server error",
		})
	})
}
