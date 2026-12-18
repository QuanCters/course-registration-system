package database

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"testing/quick"
)

func TestPropertyNewPoolInvalidURLNeverLeaksPassword(t *testing.T) {
	prop := func(seed uint64, variant uint8, maxConns int32) bool {
		secret := fmt.Sprintf("pool_secret_%016x", seed)
		if maxConns <= 0 {
			maxConns = 1
		}
		var badURL string
		switch variant % 3 {
		case 0:
			badURL = fmt.Sprintf("postgres://reg_app:%s@localhost:badport/course_registration", secret)
		case 1:
			badURL = fmt.Sprintf("postgresql://reg_auth:%s@[::1/course_registration", secret)
		default:
			badURL = fmt.Sprintf("postgres://user:%s@localhost:5432/db?sslmode=bogus_mode", secret)
		}

		_, err := NewPool(context.Background(), PoolConfig{
			URL:      badURL,
			MaxConns: maxConns,
		})
		if err == nil {
			t.Logf("expected NewPool(%q) error", badURL)
			return false
		}
		if strings.Contains(err.Error(), secret) {
			t.Logf("NewPool leaked secret in error: %v", err)
			return false
		}
		return true
	}

	if err := quick.Check(prop, &quick.Config{MaxCount: 100}); err != nil {
		t.Fatalf("property failed: %v", err)
	}
}
