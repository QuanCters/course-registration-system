package admin

import (
	"context"
	"fmt"
	"strings"

	"course-registration-system/internal/entity"
	"course-registration-system/internal/httpx"
	"course-registration-system/internal/middleware"
)

const minPasswordLength = 8

// Store defines the persistence operations required by the admin service.
type Store interface {
	SetRole(ctx context.Context, digest middleware.SessionDigest, userID entity.UserID, role entity.RoleCode, enabled bool) error
	CreateUser(ctx context.Context, digest middleware.SessionDigest, input entity.CreateUserInput) (entity.CreatedUser, error)
	LinkStudent(ctx context.Context, digest middleware.SessionDigest, userID entity.UserID, studentID *entity.StudentID) error
}

// Service implements administrative account and role management workflows.
type Service struct {
	store        Store
	hashPassword func(string) (string, error)
}

// NewService constructs an admin Service backed by store and password hashing function.
func NewService(store Store, hashPassword func(string) (string, error)) *Service {
	return &Service{
		store:        store,
		hashPassword: hashPassword,
	}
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

// CreateUser validates input, computes an Argon2id password hash, and creates a new IAM user.
func (s *Service) CreateUser(ctx context.Context, digest middleware.SessionDigest, username, password string, studentID *entity.StudentID) (entity.CreatedUser, error) {
	trimmed := strings.TrimSpace(username)
	if trimmed == "" {
		return entity.CreatedUser{}, fmt.Errorf("username is required: %w", httpx.ErrInvalidRequest)
	}
	if len(password) < minPasswordLength {
		return entity.CreatedUser{}, fmt.Errorf("password must be at least %d characters: %w", minPasswordLength, httpx.ErrInvalidRequest)
	}
	if studentID != nil && *studentID <= 0 {
		return entity.CreatedUser{}, fmt.Errorf("student id must be positive: %w", httpx.ErrInvalidRequest)
	}
	if s.hashPassword == nil {
		return entity.CreatedUser{}, fmt.Errorf("password hasher is not configured")
	}

	hash, err := s.hashPassword(password)
	if err != nil {
		return entity.CreatedUser{}, fmt.Errorf("hash user password: %w", err)
	}

	return s.store.CreateUser(ctx, digest, entity.CreateUserInput{
		Username:     trimmed,
		PasswordHash: hash,
		StudentID:    studentID,
	})
}

// LinkStudent binds studentID to userID on behalf of the authenticated admin session.
func (s *Service) LinkStudent(ctx context.Context, digest middleware.SessionDigest, userID entity.UserID, studentID entity.StudentID) error {
	if userID <= 0 {
		return fmt.Errorf("user id must be positive: %w", httpx.ErrInvalidRequest)
	}
	if studentID <= 0 {
		return fmt.Errorf("student id must be positive: %w", httpx.ErrInvalidRequest)
	}
	return s.store.LinkStudent(ctx, digest, userID, &studentID)
}

// UnlinkStudent removes any student profile link from userID on behalf of the authenticated admin session.
func (s *Service) UnlinkStudent(ctx context.Context, digest middleware.SessionDigest, userID entity.UserID) error {
	if userID <= 0 {
		return fmt.Errorf("user id must be positive: %w", httpx.ErrInvalidRequest)
	}
	return s.store.LinkStudent(ctx, digest, userID, nil)
}
