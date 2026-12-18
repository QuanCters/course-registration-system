package dao

import (
	"context"
	"errors"
	"fmt"
	"time"

	"course-registration-system/internal/database"
	"course-registration-system/internal/entity"
	"course-registration-system/internal/httpx"
	"course-registration-system/internal/middleware"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

const loginMaterialQuery = `
SELECT user_id, password_hash, auth_version
FROM api.login_material($1::text)
`

// IAMDeps groups the role-separated database interfaces required by IAMDAO.
type IAMDeps struct {
	AuthDB      database.DBTX
	AuthQuerier database.Querier
	AppQuerier  database.Querier
}

// IAMDAO executes IAM persistence operations against PostgreSQL api.* functions.
type IAMDAO struct {
	authDB      database.DBTX
	authQuerier database.Querier
	appQuerier  database.Querier
}

// NewIAMDAO constructs an IAMDAO with separate auth and app database privileges.
func NewIAMDAO(deps IAMDeps) *IAMDAO {
	return &IAMDAO{
		authDB:      deps.AuthDB,
		authQuerier: deps.AuthQuerier,
		appQuerier:  deps.AppQuerier,
	}
}

// LoginMaterial fetches credential verification material for username, returning entity.ErrInvalidCredentials if absent.
func (d *IAMDAO) LoginMaterial(ctx context.Context, username string) (entity.LoginMaterial, error) {
	var userID int64
	var passwordHash string
	var authVersion int64

	err := d.authDB.QueryRow(ctx, loginMaterialQuery, username).Scan(&userID, &passwordHash, &authVersion)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return entity.LoginMaterial{}, entity.ErrInvalidCredentials
		}
		return entity.LoginMaterial{}, fmt.Errorf("login material: %w", err)
	}

	return entity.LoginMaterial{
		UserID:       entity.UserID(userID),
		PasswordHash: passwordHash,
		AuthVersion:  entity.AuthVersion(authVersion),
	}, nil
}

// OpenSession persists a hashed session token digest for an authenticated user and returns its expiry.
func (d *IAMDAO) OpenSession(ctx context.Context, userID entity.UserID, authVersion entity.AuthVersion, tokenDigest []byte) (time.Time, error) {
	expires, err := d.authQuerier.OpenSession(ctx, database.OpenSessionParams{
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
func (d *IAMDAO) Logout(ctx context.Context, digest middleware.SessionDigest) error {
	if err := d.appQuerier.Logout(ctx, digest.Bytes()); err != nil {
		return fmt.Errorf("logout: %w", err)
	}
	return nil
}

// SetRole grants or revokes role for userID on behalf of the session identified by digest.
func (d *IAMDAO) SetRole(ctx context.Context, digest middleware.SessionDigest, userID entity.UserID, role entity.RoleCode, enabled bool) error {
	err := d.appQuerier.SetRole(ctx, database.SetRoleParams{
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
