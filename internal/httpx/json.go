package httpx

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"

	"github.com/gin-gonic/gin"
)

// MaxJSONBodyBytes is the maximum allowed JSON request body size (8 KiB).
const MaxJSONBodyBytes int64 = 8192

// DecodeStrictJSON decodes a single JSON value from c.Request.Body into dst,
// capping the body at MaxJSONBodyBytes, rejecting unknown fields, and rejecting trailing data.
// On failure it aborts the request with HTTP 400 and returns false.
func DecodeStrictJSON(c *gin.Context, dst any) bool {
	if c.Request == nil || c.Request.Body == nil {
		abortInvalidRequest(c, "request body is required")
		return false
	}

	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, MaxJSONBodyBytes)

	dec := json.NewDecoder(c.Request.Body)
	dec.DisallowUnknownFields()

	if err := dec.Decode(dst); err != nil {
		abortInvalidRequest(c, decodeErrorMessage(err))
		return false
	}

	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		if isMaxBytesError(err) {
			abortInvalidRequest(c, "request body exceeds maximum size")
			return false
		}
		abortInvalidRequest(c, "request body must contain a single JSON object")
		return false
	}

	return true
}

// ParsePositiveID parses a base-10 positive int64 identifier, returning a wrapped ErrInvalidRequest on failure.
func ParsePositiveID(raw string) (int64, error) {
	id, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || id <= 0 {
		return 0, fmt.Errorf("id must be a positive integer: %w", ErrInvalidRequest)
	}
	return id, nil
}

func abortInvalidRequest(c *gin.Context, msg string) {
	c.AbortWithStatusJSON(http.StatusBadRequest, ErrorResponse{
		Code:  "invalid_request",
		Error: msg,
	})
}

func decodeErrorMessage(err error) string {
	switch {
	case isMaxBytesError(err):
		return "request body exceeds maximum size"
	case errors.Is(err, io.EOF):
		return "request body must not be empty"
	default:
		return "invalid JSON request body"
	}
}

func isMaxBytesError(err error) bool {
	var maxBytesErr *http.MaxBytesError
	return errors.As(err, &maxBytesErr)
}
