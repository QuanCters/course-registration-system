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

const (
	loginMaterialQuery = `
SELECT user_id, password_hash, auth_version
FROM api.login_material($1::text)
`
	meQuery = `
SELECT user_id, username, student_id, student_code, full_name, major_code, major_name, roles, permissions
FROM api.me($1::bytea)
`
	iamReadMaxAttempts = 3
)

// IAMDeps groups the role-separated database interfaces required by IAMDAO.
type IAMDeps struct {
	AuthDB      database.DBTX
	AuthQuerier database.Querier
	AppQuerier  database.Querier
	AppDB       database.DBTX
}

// IAMDAO executes IAM persistence operations against PostgreSQL api.* functions.
type IAMDAO struct {
	authDB      database.DBTX
	authQuerier database.Querier
	appQuerier  database.Querier
	appDB       database.DBTX
}

// NewIAMDAO constructs an IAMDAO with separate auth and app database privileges.
func NewIAMDAO(deps IAMDeps) *IAMDAO {
	return &IAMDAO{
		authDB:      deps.AuthDB,
		authQuerier: deps.AuthQuerier,
		appQuerier:  deps.AppQuerier,
		appDB:       deps.AppDB,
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

// Me fetches the authenticated actor profile, linked student info, and roles/permissions via api.me,
// retrying serialization conflicts up to 3 attempts.
func (d *IAMDAO) Me(ctx context.Context, digest middleware.SessionDigest) (entity.ActorProfile, error) {
	var profile entity.ActorProfile
	err := httpx.RetryOnSerializationConflict(ctx, iamReadMaxAttempts, func() error {
		var (
			userID      int64
			username    string
			studentID   *int64
			studentCode *string
			fullName    *string
			majorCode   *string
			majorName   *string
			roles       []string
			permissions []string
		)
		err := d.appDB.QueryRow(ctx, meQuery, digest.Bytes()).Scan(
			&userID,
			&username,
			&studentID,
			&studentCode,
			&fullName,
			&majorCode,
			&majorName,
			&roles,
			&permissions,
		)
		if err != nil {
			return err
		}

		roleCodes := make([]entity.RoleCode, 0, len(roles))
		for _, r := range roles {
			roleCodes = append(roleCodes, entity.RoleCode(r))
		}
		perms := make([]string, 0, len(permissions))
		perms = append(perms, permissions...)

		profile = entity.ActorProfile{
			UserID:      entity.UserID(userID),
			Username:    username,
			StudentID:   convertPtr[int64, entity.StudentID](studentID),
			StudentCode: copyPtr(studentCode),
			FullName:    copyPtr(fullName),
			MajorCode:   copyPtr(majorCode),
			MajorName:   copyPtr(majorName),
			Roles:       roleCodes,
			Permissions: perms,
		}
		return nil
	})
	if err != nil {
		return entity.ActorProfile{}, fmt.Errorf("me: %w", err)
	}
	return profile, nil
}

// CreateUser persists a new user with an Argon2id hash via api.create_user without auto-retry.
func (d *IAMDAO) CreateUser(ctx context.Context, digest middleware.SessionDigest, input entity.CreateUserInput) (entity.CreatedUser, error) {
	userID, err := d.appQuerier.CreateUser(ctx, database.CreateUserParams{
		TokenDigest:  digest.Bytes(),
		Username:     input.Username,
		PasswordHash: input.PasswordHash,
		StudentID:    convertPtr[entity.StudentID, int64](input.StudentID),
	})
	if err != nil {
		return entity.CreatedUser{}, mapAdminWritePgError("create user", err)
	}
	return entity.CreatedUser{
		UserID:    entity.UserID(userID),
		Username:  input.Username,
		StudentID: copyPtr(input.StudentID),
	}, nil
}

// LinkStudent links or unlinks studentID on userID via api.link_user_student without auto-retry.
func (d *IAMDAO) LinkStudent(ctx context.Context, digest middleware.SessionDigest, userID entity.UserID, studentID *entity.StudentID) error {
	err := d.appQuerier.LinkUserStudent(ctx, database.LinkUserStudentParams{
		TokenDigest: digest.Bytes(),
		UserID:      int64(userID),
		StudentID:   convertPtr[entity.StudentID, int64](studentID),
	})
	if err != nil {
		return mapAdminWritePgError("link student", err)
	}
	return nil
}

func mapAdminWritePgError(op string, err error) error {
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) {
		switch pgErr.Code {
		case "23503", "P0002":
			return fmt.Errorf("%s: %w", op, httpx.ErrNotFound)
		case "23505":
			return fmt.Errorf("%s: %w", op, httpx.ErrConflict)
		case "22004":
			return fmt.Errorf("%s: %w", op, httpx.ErrInvalidRequest)
		}
	}
	return fmt.Errorf("%s: %w", op, err)
}
