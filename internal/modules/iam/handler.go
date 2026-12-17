package iam

import (
	"fmt"
	"net/http"
	"strings"

	"course-registration-system/internal/httpx"
	"course-registration-system/internal/middleware"

	"github.com/gin-gonic/gin"
)

// Handler exposes HTTP endpoints for authentication, logout, and role management.
type Handler struct {
	svc *Service
}

// NewHandler constructs an IAM HTTP handler backed by svc.
func NewHandler(svc *Service) *Handler {
	return &Handler{svc: svc}
}

// Login handles POST /api/v1/login.
func (h *Handler) Login(c *gin.Context) {
	var req LoginRequest
	if !httpx.DecodeStrictJSON(c, &req) {
		return
	}

	session, err := h.svc.Login(c.Request.Context(), req.Username, req.Password)
	if err != nil {
		httpx.WriteError(c, err)
		return
	}

	c.Header("Cache-Control", "no-store")
	c.JSON(http.StatusOK, LoginResponse{
		AccessToken: session.AccessToken,
		ExpiresAt:   session.ExpiresAt,
	})
}

// Logout handles POST /api/v1/logout.
func (h *Handler) Logout(c *gin.Context) {
	digest, ok := middleware.SessionDigestFromContext(c.Request.Context())
	if !ok {
		httpx.WriteError(c, httpx.ErrUnauthorized)
		return
	}

	if err := h.svc.Logout(c.Request.Context(), digest); err != nil {
		httpx.WriteError(c, err)
		return
	}

	c.Status(http.StatusNoContent)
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

	if err := h.svc.SetRole(c.Request.Context(), digest, UserID(id), RoleCode(role), *req.Enabled); err != nil {
		httpx.WriteError(c, err)
		return
	}

	c.Status(http.StatusNoContent)
}
