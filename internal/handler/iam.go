package handler

import (
	"net/http"
	"time"

	"course-registration-system/internal/entity"
	"course-registration-system/internal/httpx"
	"course-registration-system/internal/service"

	"github.com/gin-gonic/gin"
)

type loginRequest struct {
	Username string `json:"username"`
	Password string `json:"password"`
}

// LoginResponse is the JSON response payload returned on successful authentication.
type LoginResponse struct {
	AccessToken string    `json:"access_token"`
	ExpiresAt   time.Time `json:"expires_at"`
}

type meResponse struct {
	UserID      int64    `json:"user_id"`
	Username    string   `json:"username"`
	StudentID   *int64   `json:"student_id"`
	StudentCode *string  `json:"student_code"`
	FullName    *string  `json:"full_name"`
	MajorCode   *string  `json:"major_code"`
	MajorName   *string  `json:"major_name"`
	Roles       []string `json:"roles"`
	Permissions []string `json:"permissions"`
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
	var req loginRequest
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

// Me handles GET /api/v1/me.
func (h *IAMHandler) Me(c *gin.Context) {
	digest, ok := requireSessionDigest(c)
	if !ok {
		return
	}

	profile, err := h.svc.Me(c.Request.Context(), digest)
	if err != nil {
		httpx.WriteError(c, err)
		return
	}

	roles := make([]string, 0, len(profile.Roles))
	for _, r := range profile.Roles {
		roles = append(roles, string(r))
	}
	permissions := make([]string, 0, len(profile.Permissions))
	permissions = append(permissions, profile.Permissions...)

	c.JSON(http.StatusOK, meResponse{
		UserID:      int64(profile.UserID),
		Username:    profile.Username,
		StudentID:   convertPtr[entity.StudentID, int64](profile.StudentID),
		StudentCode: copyPtr(profile.StudentCode),
		FullName:    copyPtr(profile.FullName),
		MajorCode:   copyPtr(profile.MajorCode),
		MajorName:   copyPtr(profile.MajorName),
		Roles:       roles,
		Permissions: permissions,
	})
}
