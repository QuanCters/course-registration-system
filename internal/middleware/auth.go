package middleware

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"net/http"
	"strings"

	"course-registration-system/internal/httpx"

	"github.com/gin-gonic/gin"
)

const bearerTokenBytes = 32

// SessionDigest holds the SHA-256 digest of a validated 32-byte bearer token.
type SessionDigest [32]byte

// Bytes returns a copy of the 32-byte SHA-256 digest as a slice.
func (d SessionDigest) Bytes() []byte {
	out := make([]byte, len(d))
	copy(out, d[:])
	return out
}

type sessionDigestKey struct{}

// SessionDigestFromContext retrieves the SessionDigest stored by BearerAuth.
func SessionDigestFromContext(ctx context.Context) (SessionDigest, bool) {
	if ctx == nil {
		return SessionDigest{}, false
	}
	digest, ok := ctx.Value(sessionDigestKey{}).(SessionDigest)
	return digest, ok
}

// BearerAuth strictly parses an Authorization: Bearer <token> header without querying
// the database, verifies the decoded token is 32 bytes of strict raw base64url, and
// stores its SHA-256 digest on the request context.
func BearerAuth() gin.HandlerFunc {
	return func(c *gin.Context) {
		scheme, encodedToken, ok := strings.Cut(c.GetHeader("Authorization"), " ")
		if !ok || !strings.EqualFold(scheme, "Bearer") || encodedToken == "" {
			abortUnauthorized(c)
			return
		}

		rawToken, err := base64.RawURLEncoding.Strict().DecodeString(encodedToken)
		if err != nil || len(rawToken) != bearerTokenBytes {
			abortUnauthorized(c)
			return
		}

		digest := SessionDigest(sha256.Sum256(rawToken))
		ctx := context.WithValue(c.Request.Context(), sessionDigestKey{}, digest)
		c.Request = c.Request.WithContext(ctx)

		c.Next()
	}
}

func abortUnauthorized(c *gin.Context) {
	c.AbortWithStatusJSON(http.StatusUnauthorized, httpx.ErrorResponse{
		Code:  "unauthorized",
		Error: "unauthorized",
	})
}
