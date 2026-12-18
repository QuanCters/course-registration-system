package entity

import (
	"errors"
	"time"
)

// UserID identifies an IAM user record.
type UserID int64

// AuthVersion tracks credential-revocation epoch for a user.
type AuthVersion int64

// RoleCode identifies an IAM role name.
type RoleCode string

// ErrInvalidCredentials indicates an unknown username or mismatched password.
var ErrInvalidCredentials = errors.New("invalid credentials")

// LoginMaterial holds the credential verification state fetched for an active user.
type LoginMaterial struct {
	UserID       UserID
	PasswordHash string
	AuthVersion  AuthVersion
}

// SessionResult holds the newly issued bearer access token and its expiration timestamp.
type SessionResult struct {
	AccessToken string
	ExpiresAt   time.Time
}

// CreateUserInput holds validated inputs and Argon2id hash for creating a new user account.
type CreateUserInput struct {
	Username     string
	PasswordHash string
	StudentID    *StudentID
}

// CreatedUser represents the newly created user account returned by api.create_user.
type CreatedUser struct {
	UserID    UserID
	Username  string
	StudentID *StudentID
}
