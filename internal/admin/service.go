package admin

import (
	"context"
	"fmt"
	"strings"

	"course-registration-system/internal/entity"
	"course-registration-system/internal/httpx"
	"course-registration-system/internal/middleware"
)

// Store defines the persistence operations required by the admin service.
type Store interface {
	SetRole(ctx context.Context, digest middleware.SessionDigest, userID entity.UserID, role entity.RoleCode, enabled bool) error
}

// Service implements administrative role management workflows.
type Service struct {
	store Store
}

// NewService constructs an admin Service backed by store.
func NewService(store Store) *Service {
	return &Service{store: store}
}

// SetRole grants or revokes role for userID on behalf of the authenticated admin session.
func (s *Service) SetRole(ctx context.Context, digest middleware.SessionDigest, userID entity.UserID, role entity.RoleCode, enabled bool) error {
	if userID <= 0 {
		return fmt.Errorf("user id must be positive: %w", httpx.ErrInvalidRequest)
	}
	trimmedRole := entity.RoleCode(strings.TrimSpace(string(role)))
	if trimmedRole == "" {
		return fmt.Errorf("role is required: %w", httpx.ErrInvalidRequest)
	}
	return s.store.SetRole(ctx, digest, userID, trimmedRole, enabled)
}
