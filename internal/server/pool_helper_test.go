//go:build integration || load

package server

import (
	"context"
	"os"
	"strings"
	"testing"

	"course-registration-system/internal/database"

	"github.com/jackc/pgx/v5/pgxpool"
)

func resolveTestDSN(t *testing.T, envName, defaultDSN string) string {
	t.Helper()
	if val, ok := os.LookupEnv(envName); ok {
		if strings.TrimSpace(val) == "" {
			t.Fatalf("%s is set to empty", envName)
		}
		return val
	}
	return defaultDSN
}

func openTestPool(ctx context.Context, t *testing.T, dsn string, maxConns int32) *pgxpool.Pool {
	t.Helper()
	pool, err := database.NewPool(ctx, database.PoolConfig{
		URL:      dsn,
		MaxConns: maxConns,
	})
	if err != nil {
		t.Fatalf("connect test database (%s): %v", dsnHostHint(dsn), err)
	}
	t.Cleanup(pool.Close)
	return pool
}

func dsnHostHint(dsn string) string {
	if idx := strings.Index(dsn, "@"); idx >= 0 {
		return dsn[idx+1:]
	}
	return dsn
}
