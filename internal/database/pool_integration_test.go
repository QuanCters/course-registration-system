//go:build integration

package database

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"course-registration-system/internal/config"

	"github.com/jackc/pgx/v5/pgconn"
)

const (
	defaultTestAPIDSN  = "postgres://reg_app:reg_app@localhost:5432/course_registration_test?sslmode=disable"
	defaultTestAuthDSN = "postgres://reg_auth:reg_auth@localhost:5432/course_registration_test?sslmode=disable"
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

func assertPgSQLState(t *testing.T, err error, wantCode string) {
	t.Helper()
	if err == nil {
		t.Fatalf("expected PostgreSQL error with SQLSTATE %s, got nil", wantCode)
	}
	var pgErr *pgconn.PgError
	if !errors.As(err, &pgErr) {
		t.Fatalf("expected *pgconn.PgError with SQLSTATE %s, got %T: %v", wantCode, err, err)
	}
	if pgErr.Code != wantCode {
		t.Fatalf("got SQLSTATE %s (%s), want %s", pgErr.Code, pgErr.Message, wantCode)
	}
}

func TestStoreIntegration(t *testing.T) {
	t.Setenv("DATABASE_URL", resolveTestDSN(t, "TEST_API_DSN", defaultTestAPIDSN))
	t.Setenv("AUTH_DATABASE_URL", resolveTestDSN(t, "TEST_AUTH_DSN", defaultTestAuthDSN))

	cfg, err := config.Load()
	if err != nil {
		t.Fatalf("load config: %v", err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	appPool, err := NewPool(ctx, PoolConfig{
		URL:      cfg.DatabaseURL,
		MaxConns: cfg.DBMaxConns,
	})
	if err != nil {
		t.Fatalf("connect app database: %v", err)
	}
	appStore := NewStore(appPool)
	defer appStore.Close()

	authPool, err := NewPool(ctx, PoolConfig{
		URL:      cfg.AuthDatabaseURL,
		MaxConns: cfg.AuthDBMaxConns,
	})
	if err != nil {
		t.Fatalf("connect auth database: %v", err)
	}
	authStore := NewStore(authPool)
	defer authStore.Close()

	if err := appStore.Ping(ctx); err != nil {
		t.Fatalf("app store ping failed: %v", err)
	}
	if err := authStore.Ping(ctx); err != nil {
		t.Fatalf("auth store ping failed: %v", err)
	}

	var ok int
	if err := appStore.DB().QueryRow(ctx, "SELECT 1::int").Scan(&ok); err != nil || ok != 1 {
		t.Fatalf("appStore.DB() query failed: ok=%d err=%v", ok, err)
	}

	if err := appStore.WithTx(ctx, func(q *Queries) error {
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
	if err := appStore.WithTx(ctx, func(q *Queries) error {
		return sentinel
	}); !errors.Is(err, sentinel) {
		t.Fatalf("err = %v, want %v", err, sentinel)
	}

	_, err = appPool.Exec(ctx, "SELECT 1 FROM iam.users LIMIT 1")
	assertPgSQLState(t, err, "42501")

	_, err = appPool.Exec(ctx, "SELECT * FROM api.login_material($1)", "nobody")
	assertPgSQLState(t, err, "42501")

	_, err = authPool.Exec(ctx, "SELECT api.logout($1)", []byte{0})
	assertPgSQLState(t, err, "42501")
}
