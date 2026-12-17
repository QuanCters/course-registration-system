//go:build integration

package database

import (
	"context"
	"errors"
	"testing"
	"time"

	"course-registration-system/internal/config"
)

func TestStoreIntegration(t *testing.T) {
	cfg, err := config.Load()
	if err != nil {
		t.Fatalf("load config: %v", err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	pool, err := NewPool(ctx, cfg.DatabaseURL)
	if err != nil {
		t.Fatalf("connect database: %v", err)
	}
	store := NewStore(pool)
	defer store.Close()

	if err := store.Ping(ctx); err != nil {
		t.Fatalf("ping failed: %v", err)
	}

	if err := store.WithTx(ctx, func(q *Queries) error {
		ok, err := q.Ping(ctx)
		if err != nil {
			return err
		}
		if ok != 1 {
			t.Fatalf("ping = %d, want 1", ok)
		}
		return nil
	}); err != nil {
		t.Fatalf("commit tx failed: %v", err)
	}

	sentinel := errors.New("force rollback")
	if err := store.WithTx(ctx, func(q *Queries) error {
		return sentinel
	}); !errors.Is(err, sentinel) {
		t.Fatalf("err = %v, want %v", err, sentinel)
	}
}
