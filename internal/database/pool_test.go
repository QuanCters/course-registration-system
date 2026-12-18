package database

import (
	"context"
	"strings"
	"testing"
)

func TestNewPoolRejectsInvalidMaxConns(t *testing.T) {
	for _, maxConns := range []int32{0, -1} {
		_, err := NewPool(context.Background(), PoolConfig{
			URL:      "postgres://reg_app:reg_app@localhost:5432/course_registration?sslmode=disable",
			MaxConns: maxConns,
		})
		if err == nil {
			t.Fatalf("expected NewPool with MaxConns=%d to fail", maxConns)
		}
	}
}

func TestNewPoolDoesNotLeakPasswordOnInvalidURL(t *testing.T) {
	const secret = "supersecret-pool-password"
	_, err := NewPool(context.Background(), PoolConfig{
		URL:      "postgres://reg_app:" + secret + "@localhost:notaport/course_registration",
		MaxConns: 2,
	})
	if err == nil {
		t.Fatal("expected NewPool with invalid URL to fail")
	}
	if strings.Contains(err.Error(), secret) {
		t.Fatalf("NewPool error leaked password: %v", err)
	}
}
