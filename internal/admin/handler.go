package admin

import (
	"fmt"
	"net/http"
	"strings"

	"course-registration-system/internal/entity"
	"course-registration-system/internal/httpx"
	"course-registration-system/internal/middleware"

	"github.com/gin-gonic/gin"
)

// SetRoleRequest is the JSON request payload for PUT /api/v1/admin/users/:id/roles/:role.
type SetRoleRequest struct {
	Enabled *bool `json:"enabled"`
}

// Handler exposes administrative HTTP endpoints.
type Handler struct {
	svc *Service
}

// NewHandler constructs an admin HTTP handler backed by svc.
func NewHandler(svc *Service) *Handler {
	return &Handler{svc: svc}
}

// SetRole handles PUT /api/v1/admin/users/:id/roles/:role.
func (h *Handler) SetRole(c *gin.Context) {
	digest, ok := middleware.SessionDigestFromContext(c.Request.Context())
	if !ok {
		httpx.WriteError(c, httpx.ErrUnauthorized)
		return
	}

	id, err := httpx.ParsePositiveID(c.Param("id"))
	if err != nil {
		httpx.WriteError(c, err)
		return
	}

	role := strings.TrimSpace(c.Param("role"))
	if role == "" {
		httpx.WriteError(c, fmt.Errorf("role is required: %w", httpx.ErrInvalidRequest))
		return
	}

	var req SetRoleRequest
	if !httpx.DecodeStrictJSON(c, &req) {
		return
	}
	if req.Enabled == nil {
		httpx.WriteError(c, fmt.Errorf("enabled is required: %w", httpx.ErrInvalidRequest))
		return
	}

	if err := h.svc.SetRole(c.Request.Context(), digest, entity.UserID(id), entity.RoleCode(role), *req.Enabled); err != nil {
		httpx.WriteError(c, err)
		return
	}

	c.Status(http.StatusNoContent)
}

// RegisterRoutes attaches administrative endpoints onto an authenticated API route group.
func RegisterRoutes(authed *gin.RouterGroup, h *Handler) {
	authed.PUT("/admin/users/:id/roles/:role", h.SetRole)
}
