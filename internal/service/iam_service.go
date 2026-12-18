package service

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"strings"
	"time"

	"course-registration-system/internal/entity"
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
		panic(fmt.Sprintf("service: init dummy hash: %v", err))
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

// IAMStore defines the persistence operations required by IAMService.
type IAMStore interface {
	LoginMaterial(ctx context.Context, username string) (entity.LoginMaterial, error)
	OpenSession(ctx context.Context, userID entity.UserID, authVersion entity.AuthVersion, tokenDigest []byte) (time.Time, error)
	Logout(ctx context.Context, digest middleware.SessionDigest) error
	Me(ctx context.Context, digest middleware.SessionDigest) (entity.ActorProfile, error)
}

// IAMService implements IAM authentication and session lifecycle workflows.
type IAMService struct {
	repo           IAMStore
	hashSem        chan struct{}
	verifyPassword func(password, hash string) (bool, error)
}

// NewIAMService constructs an IAMService with a bounded Argon2id verification concurrency limit.
func NewIAMService(repo IAMStore, maxHashes int) *IAMService {
	if maxHashes <= 0 {
		maxHashes = defaultMaxHashes
	}
	return &IAMService{
		repo:           repo,
		hashSem:        make(chan struct{}, maxHashes),
		verifyPassword: argon2id.ComparePasswordAndHash,
	}
}

// Login authenticates username/password, equalizes unknown-user timing with a dummy Argon2id check,
// and opens a bearer session on success.
func (s *IAMService) Login(ctx context.Context, username, password string) (entity.SessionResult, error) {
	if strings.TrimSpace(username) == "" || password == "" {
		return entity.SessionResult{}, httpx.ErrUnauthorized
	}

	select {
	case s.hashSem <- struct{}{}:
		defer func() { <-s.hashSem }()
	default:
		return entity.SessionResult{}, httpx.ErrRateLimited
	}

	material, err := s.repo.LoginMaterial(ctx, username)
	if err != nil {
		if errors.Is(err, entity.ErrInvalidCredentials) {
			// Run a dummy verification so non-existent usernames do not short-circuit Argon2id timing.
			_, _ = s.verifyPassword(password, dummyHash)
			return entity.SessionResult{}, httpx.ErrUnauthorized
		}
		return entity.SessionResult{}, err
	}

	match, err := s.verifyPassword(password, material.PasswordHash)
	if err != nil {
		return entity.SessionResult{}, fmt.Errorf("verify password: %w", err)
	}
	if !match {
		return entity.SessionResult{}, httpx.ErrUnauthorized
	}

	var rawToken [sessionTokenBytes]byte
	if _, err := rand.Read(rawToken[:]); err != nil {
		return entity.SessionResult{}, fmt.Errorf("generate session token: %w", err)
	}
	digest := sha256.Sum256(rawToken[:])

	expiresAt, err := s.repo.OpenSession(ctx, material.UserID, material.AuthVersion, digest[:])
	if err != nil {
		return entity.SessionResult{}, err
	}

	return entity.SessionResult{
		AccessToken: base64.RawURLEncoding.EncodeToString(rawToken[:]),
		ExpiresAt:   expiresAt,
	}, nil
}

// Logout revokes the caller's active session.
func (s *IAMService) Logout(ctx context.Context, digest middleware.SessionDigest) error {
	return s.repo.Logout(ctx, digest)
}

// Me returns the authenticated actor's profile, student info, roles, and permissions.
func (s *IAMService) Me(ctx context.Context, digest middleware.SessionDigest) (entity.ActorProfile, error) {
	return s.repo.Me(ctx, digest)
}
