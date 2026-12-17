package database

import (
	"context"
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
