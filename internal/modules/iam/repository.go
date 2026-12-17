package iam

import (
	"context"
	"errors"
	"fmt"
	"time"

	"course-registration-system/internal/database"
	"course-registration-system/internal/httpx"
	"course-registration-system/internal/middleware"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

const loginMaterialQuery = `
SELECT user_id, password_hash, auth_version
FROM api.login_material($1::text)
`

// RepositoryDeps groups the role-separated database interfaces required by Repository.
type RepositoryDeps struct {
	AuthDB      database.DBTX
	AuthQuerier database.Querier
	AppQuerier  database.Querier
}

// Repository executes IAM persistence operations against PostgreSQL api.* functions.
type Repository struct {
	authDB      database.DBTX
	authQuerier database.Querier
	appQuerier  database.Querier
}

var _ Store = (*Repository)(nil)

// NewRepository constructs a Repository with separate auth and app database privileges.
func NewRepository(deps RepositoryDeps) *Repository {
	return &Repository{
		authDB:      deps.AuthDB,
		authQuerier: deps.AuthQuerier,
		appQuerier:  deps.AppQuerier,
	}
}

// LoginMaterial fetches credential verification material for username, returning ErrInvalidCredentials if absent.
func (r *Repository) LoginMaterial(ctx context.Context, username string) (LoginMaterial, error) {
	var userID int64
	var passwordHash string
	var authVersion int64

	err := r.authDB.QueryRow(ctx, loginMaterialQuery, username).Scan(&userID, &passwordHash, &authVersion)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return LoginMaterial{}, ErrInvalidCredentials
		}
		return LoginMaterial{}, fmt.Errorf("login material: %w", err)
	}

	return LoginMaterial{
		UserID:       UserID(userID),
		PasswordHash: passwordHash,
		AuthVersion:  AuthVersion(authVersion),
	}, nil
}

// OpenSession persists a hashed session token digest for an authenticated user and returns its expiry.
func (r *Repository) OpenSession(ctx context.Context, userID UserID, authVersion AuthVersion, tokenDigest []byte) (time.Time, error) {
	expires, err := r.authQuerier.OpenSession(ctx, database.OpenSessionParams{
		UserID:      int64(userID),
		AuthVersion: int64(authVersion),
		TokenDigest: tokenDigest,
	})
	if err != nil {
		return time.Time{}, fmt.Errorf("open session: %w", err)
	}
	if !expires.Valid {
		return time.Time{}, errors.New("open session: missing expiry timestamp")
	}
	return expires.Time.UTC(), nil
}

// Logout revokes the session associated with digest.
func (r *Repository) Logout(ctx context.Context, digest middleware.SessionDigest) error {
	if err := r.appQuerier.Logout(ctx, digest.Bytes()); err != nil {
		return fmt.Errorf("logout: %w", err)
	}
	return nil
}

// SetRole grants or revokes role for userID on behalf of the session identified by digest.
func (r *Repository) SetRole(ctx context.Context, digest middleware.SessionDigest, userID UserID, role RoleCode, enabled bool) error {
	err := r.appQuerier.SetRole(ctx, database.SetRoleParams{
		TokenDigest: digest.Bytes(),
		UserID:      int64(userID),
		RoleCode:    string(role),
		Enabled:     enabled,
	})
	if err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23503" {
			return fmt.Errorf("set role: %w", httpx.ErrNotFound)
		}
		return fmt.Errorf("set role: %w", err)
	}
	return nil
}
