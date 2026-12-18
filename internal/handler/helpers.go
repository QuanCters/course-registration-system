package handler

import (
	"course-registration-system/internal/httpx"
	"course-registration-system/internal/middleware"

	"github.com/gin-gonic/gin"
)

func requireSessionDigest(c *gin.Context) (middleware.SessionDigest, bool) {
	digest, ok := middleware.SessionDigestFromContext(c.Request.Context())
	if !ok {
		httpx.WriteError(c, httpx.ErrUnauthorized)
		return middleware.SessionDigest{}, false
	}
	return digest, true
}

func copyPtr[T any](src *T) *T {
	if src == nil {
		return nil
	}
	v := *src
	return &v
}

func convertPtr[From ~int64, To ~int64](src *From) *To {
	if src == nil {
		return nil
	}
	v := To(*src)
	return &v
}

func convertSlice[From ~int64, To ~int64](src []From) []To {
	// Always allocate a non-nil slice so JSON arrays serialize as [] rather than null.
	out := make([]To, 0, len(src))
	for _, v := range src {
		out = append(out, To(v))
	}
	return out
}
