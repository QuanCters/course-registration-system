package iam

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"strings"
	"time"

	"course-registration-system/internal/httpx"
	"course-registration-system/internal/middleware"

	"github.com/alexedwards/argon2id"
)

const (
	sessionTokenBytes = 32
	defaultMaxHashes  = 4
)

var argon2Params = &argon2id.Params{
	Memory:      19456,
	Iterations:  2,
	Parallelism: 1,
	SaltLength:  16,
	KeyLength:   32,
}

var dummyHash = mustDummyHash()

func mustDummyHash() string {
	hash, err := PasswordHash("timing-equalization-dummy-password")
	if err != nil {
		panic(fmt.Sprintf("iam: init dummy hash: %v", err))
	}
	return hash
}

// PasswordHash computes an Argon2id password hash using the service's standard cost parameters.
func PasswordHash(password string) (string, error) {
	hash, err := argon2id.CreateHash(password, argon2Params)
	if err != nil {
		return "", fmt.Errorf("hash password: %w", err)
	}
	return hash, nil
}

// Store defines the persistence operations required by Service.
type Store interface {
	LoginMaterial(ctx context.Context, username string) (LoginMaterial, error)
	OpenSession(ctx context.Context, userID UserID, authVersion AuthVersion, tokenDigest []byte) (time.Time, error)
	Logout(ctx context.Context, digest middleware.SessionDigest) error
	SetRole(ctx context.Context, digest middleware.SessionDigest, userID UserID, role RoleCode, enabled bool) error
}

// Service implements IAM authentication, session lifecycle, and role assignment workflows.
type Service struct {
	repo           Store
	hashSem        chan struct{}
	verifyPassword func(password, hash string) (bool, error)
}

// NewService constructs a Service with a bounded Argon2id verification concurrency limit.
func NewService(repo Store, maxHashes int) *Service {
	if maxHashes <= 0 {
		maxHashes = defaultMaxHashes
	}
	return &Service{
		repo:           repo,
		hashSem:        make(chan struct{}, maxHashes),
		verifyPassword: argon2id.ComparePasswordAndHash,
	}
}

// Login authenticates username/password, equalizes unknown-user timing with a dummy Argon2id check,
// and opens a bearer session on success.
func (s *Service) Login(ctx context.Context, username, password string) (SessionResult, error) {
	if strings.TrimSpace(username) == "" || password == "" {
		return SessionResult{}, httpx.ErrUnauthorized
	}

	select {
	case s.hashSem <- struct{}{}:
		defer func() { <-s.hashSem }()
	default:
		return SessionResult{}, httpx.ErrRateLimited
	}

	material, err := s.repo.LoginMaterial(ctx, username)
	if err != nil {
		if errors.Is(err, ErrInvalidCredentials) {
			// Run a dummy verification so non-existent usernames do not short-circuit Argon2id timing.
			_, _ = s.verifyPassword(password, dummyHash)
			return SessionResult{}, httpx.ErrUnauthorized
		}
		return SessionResult{}, err
	}

	match, err := s.verifyPassword(password, material.PasswordHash)
	if err != nil {
		return SessionResult{}, fmt.Errorf("verify password: %w", err)
	}
	if !match {
		return SessionResult{}, httpx.ErrUnauthorized
	}

	var rawToken [sessionTokenBytes]byte
	if _, err := rand.Read(rawToken[:]); err != nil {
		return SessionResult{}, fmt.Errorf("generate session token: %w", err)
	}
	digest := sha256.Sum256(rawToken[:])

	expiresAt, err := s.repo.OpenSession(ctx, material.UserID, material.AuthVersion, digest[:])
	if err != nil {
		return SessionResult{}, err
	}

	return SessionResult{
		AccessToken: base64.RawURLEncoding.EncodeToString(rawToken[:]),
		ExpiresAt:   expiresAt,
	}, nil
}

// Logout revokes the caller's active session.
func (s *Service) Logout(ctx context.Context, digest middleware.SessionDigest) error {
	return s.repo.Logout(ctx, digest)
}

// SetRole grants or revokes role for userID on behalf of the authenticated admin session.
func (s *Service) SetRole(ctx context.Context, digest middleware.SessionDigest, userID UserID, role RoleCode, enabled bool) error {
	if userID <= 0 {
		return fmt.Errorf("user id must be positive: %w", httpx.ErrInvalidRequest)
	}
	trimmedRole := RoleCode(strings.TrimSpace(string(role)))
	if trimmedRole == "" {
		return fmt.Errorf("role is required: %w", httpx.ErrInvalidRequest)
	}
	return s.repo.SetRole(ctx, digest, userID, trimmedRole, enabled)
}
