package handler

import (
	"context"
	"log/slog"
	"net/http"
	"slices"
	"time"

	"github.com/gin-gonic/gin"
)

const healthCheckTimeout = 2 * time.Second

// DBPinger checks whether a database connection pool is alive.
type DBPinger interface {
	Ping(ctx context.Context) error
}

// HealthHandler serves service health and readiness endpoints across all configured database pools.
type HealthHandler struct {
	pingers []DBPinger
}

// NewHealthHandler constructs a HealthHandler that verifies readiness across all pingers.
func NewHealthHandler(pingers ...DBPinger) *HealthHandler {
	return &HealthHandler{pingers: slices.Clone(pingers)}
}

// Health reports HTTP and dual-pool database readiness.
func (h *HealthHandler) Health(c *gin.Context) {
	if h == nil || len(h.pingers) == 0 {
		writeUnavailable(c)
		return
	}

	reqCtx := c.Request.Context()
	ctx, cancel := context.WithTimeout(reqCtx, healthCheckTimeout)
	defer cancel()

	for _, pinger := range h.pingers {
		if pinger == nil {
			writeUnavailable(c)
			return
		}
		if err := pinger.Ping(ctx); err != nil {
			slog.ErrorContext(reqCtx, "health check failed", "error", err)
			writeUnavailable(c)
			return
		}
	}

	c.JSON(http.StatusOK, gin.H{
		"status":  "ok",
		"service": "course-registration-system",
	})
}

func writeUnavailable(c *gin.Context) {
	c.JSON(http.StatusServiceUnavailable, gin.H{
		"status":  "unavailable",
		"service": "course-registration-system",
	})
}
