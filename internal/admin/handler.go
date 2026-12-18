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

type setRoleRequest struct {
	Enabled *bool `json:"enabled"`
}

type createUserRequest struct {
	Username  string `json:"username"`
	Password  string `json:"password"`
	StudentID *int64 `json:"student_id"`
}

type createUserResponse struct {
	UserID    int64  `json:"user_id"`
	Username  string `json:"username"`
	StudentID *int64 `json:"student_id"`
}

type linkStudentRequest struct {
	StudentID *int64 `json:"student_id"`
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

	var req setRoleRequest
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

// CreateUser handles POST /api/v1/admin/users.
func (h *Handler) CreateUser(c *gin.Context) {
	digest, ok := middleware.SessionDigestFromContext(c.Request.Context())
	if !ok {
		httpx.WriteError(c, httpx.ErrUnauthorized)
		return
	}

	var req createUserRequest
	if !httpx.DecodeStrictJSON(c, &req) {
		return
	}

	var studentID *entity.StudentID
	if req.StudentID != nil {
		id := entity.StudentID(*req.StudentID)
		studentID = &id
	}

	created, err := h.svc.CreateUser(c.Request.Context(), digest, req.Username, req.Password, studentID)
	if err != nil {
		httpx.WriteError(c, err)
		return
	}

	var respStudentID *int64
	if created.StudentID != nil {
		id := int64(*created.StudentID)
		respStudentID = &id
	}

	c.JSON(http.StatusCreated, createUserResponse{
		UserID:    int64(created.UserID),
		Username:  created.Username,
		StudentID: respStudentID,
	})
}

// LinkStudent handles PUT /api/v1/admin/users/:id/student.
func (h *Handler) LinkStudent(c *gin.Context) {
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

	var req linkStudentRequest
	if !httpx.DecodeStrictJSON(c, &req) {
		return
	}
	if req.StudentID == nil {
		httpx.WriteError(c, fmt.Errorf("student_id is required: %w", httpx.ErrInvalidRequest))
		return
	}

	if err := h.svc.LinkStudent(c.Request.Context(), digest, entity.UserID(id), entity.StudentID(*req.StudentID)); err != nil {
		httpx.WriteError(c, err)
		return
	}

	c.Status(http.StatusNoContent)
}

// UnlinkStudent handles DELETE /api/v1/admin/users/:id/student.
func (h *Handler) UnlinkStudent(c *gin.Context) {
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

	if err := h.svc.UnlinkStudent(c.Request.Context(), digest, entity.UserID(id)); err != nil {
		httpx.WriteError(c, err)
		return
	}

	c.Status(http.StatusNoContent)
}

// RegisterRoutes attaches administrative endpoints onto an authenticated API route group.
func RegisterRoutes(authed *gin.RouterGroup, h *Handler) {
	authed.POST("/admin/users", h.CreateUser)
	authed.PUT("/admin/users/:id/student", h.LinkStudent)
	authed.DELETE("/admin/users/:id/student", h.UnlinkStudent)
	authed.PUT("/admin/users/:id/roles/:role", h.SetRole)
}
