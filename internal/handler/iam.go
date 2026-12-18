package handler

import (
	"net/http"
	"time"

	"course-registration-system/internal/httpx"
	"course-registration-system/internal/service"

	"github.com/gin-gonic/gin"
)

// LoginRequest is the JSON request payload for POST /api/v1/login.
type LoginRequest struct {
	Username string `json:"username"`
	Password string `json:"password"`
}

// LoginResponse is the JSON response payload returned on successful authentication.
type LoginResponse struct {
	AccessToken string    `json:"access_token"`
	ExpiresAt   time.Time `json:"expires_at"`
}

// IAMHandler exposes HTTP endpoints for authentication and session logout.
type IAMHandler struct {
	svc *service.IAMService
}

// NewIAMHandler constructs an IAM HTTP handler backed by svc.
func NewIAMHandler(svc *service.IAMService) *IAMHandler {
	return &IAMHandler{svc: svc}
}

// Login handles POST /api/v1/login.
func (h *IAMHandler) Login(c *gin.Context) {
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
func (h *IAMHandler) Logout(c *gin.Context) {
	digest, ok := requireSessionDigest(c)
	if !ok {
		return
	}

	if err := h.svc.Logout(c.Request.Context(), digest); err != nil {
		httpx.WriteError(c, err)
		return
	}

	c.Status(http.StatusNoContent)
}
