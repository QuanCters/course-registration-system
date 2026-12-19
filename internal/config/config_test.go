package config

import (
	"os"
	"reflect"
	"strings"
	"testing"
)

func unsetEnv(t *testing.T, keys ...string) {
	t.Helper()
	for _, key := range keys {
		t.Setenv(key, "")
		if err := os.Unsetenv(key); err != nil {
			t.Fatal(err)
		}
	}
}

func TestLoadDefaults(t *testing.T) {
	unsetEnv(t,
		"PORT",
		"GIN_MODE",
		"DATABASE_URL",
		"AUTH_DATABASE_URL",
		"DB_MAX_CONNS",
		"AUTH_DB_MAX_CONNS",
		"MAX_PASSWORD_HASHES",
		"LOGIN_RATE_LIMIT_RPS",
		"LOGIN_RATE_LIMIT_BURST",
		"REGISTRATION_WRITE_TIMEOUT",
		"HTTP_WRITE_TIMEOUT",
		"TRUSTED_PROXY_CIDRS",
		"MIGRATION_DATABASE_URL",
	)

	cfg, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Address != ":8080" ||
		cfg.GinMode != "debug" ||
		cfg.DatabaseURL != defaultDatabaseURL ||
		cfg.AuthDatabaseURL != defaultAuthDatabaseURL ||
		cfg.DBMaxConns != 16 ||
		cfg.AuthDBMaxConns != 2 ||
		cfg.MaxPasswordHashes != 4 ||
		cfg.LoginRateLimitRPS != 20 ||
		cfg.LoginRateLimitBurst != 40 ||
		cfg.RegistrationWriteTimeout.Seconds() != 23 ||
		cfg.HTTPWriteTimeout.Seconds() != 25 ||
		len(cfg.TrustedProxyCIDRs) != 0 {
		t.Fatalf("unexpected defaults: %+v", cfg)
	}
}

func TestLoadEnvironment(t *testing.T) {
	wantDB := "postgresql://app:secret@db.internal:5432/courses?sslmode=require"
	wantAuthDB := "postgresql://auth:secret@db.internal:5432/courses?sslmode=require"
	t.Setenv("PORT", "9090")
	t.Setenv("GIN_MODE", "release")
	t.Setenv("DATABASE_URL", wantDB)
	t.Setenv("AUTH_DATABASE_URL", wantAuthDB)
	t.Setenv("DB_MAX_CONNS", "32")
	t.Setenv("AUTH_DB_MAX_CONNS", "4")
	t.Setenv("MAX_PASSWORD_HASHES", "8")
	t.Setenv("LOGIN_RATE_LIMIT_RPS", "12.5")
	t.Setenv("LOGIN_RATE_LIMIT_BURST", "25")
	t.Setenv("REGISTRATION_WRITE_TIMEOUT", "30s")
	t.Setenv("HTTP_WRITE_TIMEOUT", "35s")

	cfg, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Address != ":9090" ||
		cfg.GinMode != "release" ||
		cfg.DatabaseURL != wantDB ||
		cfg.AuthDatabaseURL != wantAuthDB ||
		cfg.DBMaxConns != 32 ||
		cfg.AuthDBMaxConns != 4 ||
		cfg.MaxPasswordHashes != 8 ||
		cfg.LoginRateLimitRPS != 12.5 ||
		cfg.LoginRateLimitBurst != 25 ||
		cfg.RegistrationWriteTimeout.Seconds() != 30 ||
		cfg.HTTPWriteTimeout.Seconds() != 35 {
		t.Fatalf("unexpected configuration: %+v", cfg)
	}
}

func TestLoadIgnoresMigrationDatabaseURL(t *testing.T) {
	unsetEnv(t,
		"PORT",
		"GIN_MODE",
		"DATABASE_URL",
		"AUTH_DATABASE_URL",
		"DB_MAX_CONNS",
		"AUTH_DB_MAX_CONNS",
		"MAX_PASSWORD_HASHES",
		"LOGIN_RATE_LIMIT_RPS",
		"LOGIN_RATE_LIMIT_BURST",
		"TRUSTED_PROXY_CIDRS",
	)

	cfgType := reflect.TypeOf(Config{})
	for i := range cfgType.NumField() {
		name := cfgType.Field(i).Name
		if name == "MigrationDatabaseURL" || name == "MigrationURL" {
			t.Fatalf("Config must not expose migration DSN field %q", name)
		}
	}

	for _, val := range []string{"not-a-valid-url", "postgres://reg_owner:reg_owner@localhost:5432/course_registration?sslmode=disable"} {
		t.Run("migration_url="+val, func(t *testing.T) {
			t.Setenv("MIGRATION_DATABASE_URL", val)
			if _, err := Load(); err != nil {
				t.Fatalf("Load() should ignore MIGRATION_DATABASE_URL, got error: %v", err)
			}
		})
	}
}

func TestLoadAllowsZeroRateLimitBurstWhenRPSZero(t *testing.T) {
	unsetEnv(t, "PORT", "GIN_MODE", "DATABASE_URL", "AUTH_DATABASE_URL", "DB_MAX_CONNS", "AUTH_DB_MAX_CONNS", "MAX_PASSWORD_HASHES")
	t.Setenv("LOGIN_RATE_LIMIT_RPS", "0")
	t.Setenv("LOGIN_RATE_LIMIT_BURST", "0")

	cfg, err := Load()
	if err != nil {
		t.Fatalf("expected RPS=0 and BURST=0 to succeed, got %v", err)
	}
	if cfg.LoginRateLimitRPS != 0 || cfg.LoginRateLimitBurst != 0 {
		t.Fatalf("unexpected rate limit config: %+v", cfg)
	}
}

func TestLoadRejectsInvalidEnvironment(t *testing.T) {
	unsetEnv(t,
		"PORT",
		"GIN_MODE",
		"DATABASE_URL",
		"AUTH_DATABASE_URL",
		"DB_MAX_CONNS",
		"AUTH_DB_MAX_CONNS",
		"MAX_PASSWORD_HASHES",
		"LOGIN_RATE_LIMIT_RPS",
		"LOGIN_RATE_LIMIT_BURST",
		"TRUSTED_PROXY_CIDRS",
		"MIGRATION_DATABASE_URL",
	)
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
		t.Run("auth_database_url="+dbURL, func(t *testing.T) {
			t.Setenv("PORT", "8080")
			t.Setenv("GIN_MODE", "debug")
			t.Setenv("AUTH_DATABASE_URL", dbURL)
			if _, err := Load(); err == nil {
				t.Fatal("expected invalid AUTH_DATABASE_URL to fail")
			}
		})
	}
	for _, val := range []string{"", "abc", "0", "-1", "2147483648"} {
		t.Run("db_max_conns="+val, func(t *testing.T) {
			t.Setenv("DB_MAX_CONNS", val)
			if _, err := Load(); err == nil {
				t.Fatal("expected invalid DB_MAX_CONNS to fail")
			}
		})
		t.Run("auth_db_max_conns="+val, func(t *testing.T) {
			t.Setenv("AUTH_DB_MAX_CONNS", val)
			if _, err := Load(); err == nil {
				t.Fatal("expected invalid AUTH_DB_MAX_CONNS to fail")
			}
		})
	}
	for _, val := range []string{"", "abc", "0", "-1"} {
		t.Run("max_password_hashes="+val, func(t *testing.T) {
			t.Setenv("MAX_PASSWORD_HASHES", val)
			if _, err := Load(); err == nil {
				t.Fatal("expected invalid MAX_PASSWORD_HASHES to fail")
			}
		})
	}
	for _, val := range []string{"", "abc", "-0.1", "NaN", "nan", "Inf", "+Inf", "-Inf"} {
		t.Run("login_rate_limit_rps="+val, func(t *testing.T) {
			t.Setenv("LOGIN_RATE_LIMIT_RPS", val)
			if _, err := Load(); err == nil {
				t.Fatal("expected invalid LOGIN_RATE_LIMIT_RPS to fail")
			}
		})
	}
	for _, val := range []string{"", "abc", "0", "-1"} {
		t.Run("login_rate_limit_burst_with_positive_rps="+val, func(t *testing.T) {
			t.Setenv("LOGIN_RATE_LIMIT_RPS", "20")
			t.Setenv("LOGIN_RATE_LIMIT_BURST", val)
			if _, err := Load(); err == nil {
				t.Fatal("expected invalid LOGIN_RATE_LIMIT_BURST to fail")
			}
		})
	}
	t.Run("login_rate_limit_burst_negative_with_zero_rps", func(t *testing.T) {
		t.Setenv("LOGIN_RATE_LIMIT_RPS", "0")
		t.Setenv("LOGIN_RATE_LIMIT_BURST", "-1")
		if _, err := Load(); err == nil {
			t.Fatal("expected negative LOGIN_RATE_LIMIT_BURST to fail")
		}
	})
	t.Run("invalid_dsn_does_not_leak_password", func(t *testing.T) {
		const secret = "supersecret-dsn-password"
		t.Setenv("PORT", "8080")
		t.Setenv("GIN_MODE", "debug")
		t.Setenv("DATABASE_URL", "postgres://reg_app:"+secret+"@localhost:notaport/course_registration")
		_, err := Load()
		if err == nil {
			t.Fatal("expected malformed port in DATABASE_URL to fail")
		}
		if strings.Contains(err.Error(), secret) {
			t.Fatalf("Load() error leaked DSN password: %v", err)
		}
	})
}

func TestLoadTrustedProxyCIDRs(t *testing.T) {
	unsetEnv(t, "PORT", "GIN_MODE", "DATABASE_URL", "AUTH_DATABASE_URL", "DB_MAX_CONNS", "AUTH_DB_MAX_CONNS", "MAX_PASSWORD_HASHES", "LOGIN_RATE_LIMIT_RPS", "LOGIN_RATE_LIMIT_BURST", "TRUSTED_PROXY_CIDRS")

	t.Setenv("TRUSTED_PROXY_CIDRS", "127.0.0.1/32, 172.18.0.10")
	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load() failed: %v", err)
	}
	want := []string{"127.0.0.1/32", "172.18.0.10"}
	if !reflect.DeepEqual(cfg.TrustedProxyCIDRs, want) {
		t.Fatalf("TrustedProxyCIDRs = %#v, want %#v", cfg.TrustedProxyCIDRs, want)
	}

	t.Setenv("TRUSTED_PROXY_CIDRS", "   ")
	cfg, err = Load()
	if err != nil {
		t.Fatalf("Load() empty TRUSTED_PROXY_CIDRS failed: %v", err)
	}
	if cfg.TrustedProxyCIDRs != nil {
		t.Fatalf("TrustedProxyCIDRs = %#v, want nil", cfg.TrustedProxyCIDRs)
	}
}

func TestLoadRejectsInvalidTrustedProxyCIDRs(t *testing.T) {
	unsetEnv(t, "PORT", "GIN_MODE", "DATABASE_URL", "AUTH_DATABASE_URL", "DB_MAX_CONNS", "AUTH_DB_MAX_CONNS", "MAX_PASSWORD_HASHES", "LOGIN_RATE_LIMIT_RPS", "LOGIN_RATE_LIMIT_BURST", "TRUSTED_PROXY_CIDRS")

	for _, raw := range []string{"not-an-ip", "127.0.0.1/33", "10.0.0.1,,10.0.0.2"} {
		t.Run(raw, func(t *testing.T) {
			t.Setenv("TRUSTED_PROXY_CIDRS", raw)
			if _, err := Load(); err == nil {
				t.Fatalf("expected error for TRUSTED_PROXY_CIDRS=%q", raw)
			}
		})
	}
}

func TestLoadRejectsInvalidWriteTimeouts(t *testing.T) {
	for _, raw := range []string{"", "0s", "-5s", "not-a-duration"} {
		t.Run("REGISTRATION_WRITE_TIMEOUT="+raw, func(t *testing.T) {
			t.Setenv("REGISTRATION_WRITE_TIMEOUT", raw)
			if _, err := Load(); err == nil {
				t.Fatalf("expected error for REGISTRATION_WRITE_TIMEOUT=%q", raw)
			}
		})
		t.Run("HTTP_WRITE_TIMEOUT="+raw, func(t *testing.T) {
			t.Setenv("HTTP_WRITE_TIMEOUT", raw)
			if _, err := Load(); err == nil {
				t.Fatalf("expected error for HTTP_WRITE_TIMEOUT=%q", raw)
			}
		})
	}
}
