package config

import (
	"os"
	"testing"
)

func TestLoadDefaults(t *testing.T) {
	for _, key := range []string{"PORT", "GIN_MODE", "DATABASE_URL"} {
		t.Setenv(key, "")
		if err := os.Unsetenv(key); err != nil {
			t.Fatal(err)
		}
	}

	cfg, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Address != ":8080" || cfg.GinMode != "debug" || cfg.DatabaseURL != defaultDatabaseURL {
		t.Fatalf("unexpected defaults: %+v", cfg)
	}
}

func TestLoadEnvironment(t *testing.T) {
	wantDB := "postgresql://app:secret@db.internal:5432/courses?sslmode=require"
	t.Setenv("PORT", "9090")
	t.Setenv("GIN_MODE", "release")
	t.Setenv("DATABASE_URL", wantDB)

	cfg, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Address != ":9090" || cfg.GinMode != "release" || cfg.DatabaseURL != wantDB {
		t.Fatalf("unexpected configuration: %+v", cfg)
	}
}

func TestLoadRejectsInvalidEnvironment(t *testing.T) {
	for _, port := range []string{"", "abc", "0", "-1", "65536"} {
		t.Run("port="+port, func(t *testing.T) {
			t.Setenv("PORT", port)
			t.Setenv("GIN_MODE", "debug")
			if _, err := Load(); err == nil {
				t.Fatal("expected invalid PORT to fail")
			}
		})
	}
	for _, mode := range []string{"", "production"} {
		t.Run("mode="+mode, func(t *testing.T) {
			t.Setenv("PORT", "8080")
			t.Setenv("GIN_MODE", mode)
			if _, err := Load(); err == nil {
				t.Fatal("expected invalid GIN_MODE to fail")
			}
		})
	}
	for _, dbURL := range []string{"", "   ", "mysql://user:pass@localhost:3306/db", "postgres://[::1"} {
		t.Run("database_url="+dbURL, func(t *testing.T) {
			t.Setenv("PORT", "8080")
			t.Setenv("GIN_MODE", "debug")
			t.Setenv("DATABASE_URL", dbURL)
			if _, err := Load(); err == nil {
				t.Fatal("expected invalid DATABASE_URL to fail")
			}
		})
	}
}
