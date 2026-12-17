package iam

import "time"

// LoginRequest is the JSON request payload for POST /api/v1/login.
type LoginRequest struct {
	Username string `json:"username"`
	Password string `json:"password"`
}

// LoginResponse is the JSON response payload returned on successful authentication.
type LoginResponse struct {
	AccessToken string    `json:"access_token"`
	ExpiresAt   time.Time `json:"expires_at"`
}

// SetRoleRequest is the JSON request payload for PUT /api/v1/admin/users/:id/roles/:role.
type SetRoleRequest struct {
	Enabled *bool `json:"enabled"`
}
