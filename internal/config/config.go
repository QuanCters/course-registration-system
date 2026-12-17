package config

import (
	"fmt"
	"net/url"
	"os"
	"strconv"
	"strings"

	"github.com/jackc/pgx/v5/pgxpool"
)

const defaultDatabaseURL = "postgres://postgres:postgres@localhost:5432/course_registration?sslmode=disable"

type Config struct {
	Address     string
	GinMode     string
	DatabaseURL string
}

// Load reads process environment variables. It does not read a .env file.
func Load() (Config, error) {
	port, err := strconv.Atoi(envOrDefault("PORT", "8080"))
	if err != nil || port < 1 || port > 65535 {
		return Config{}, fmt.Errorf("PORT must be an integer between 1 and 65535")
	}

	mode := envOrDefault("GIN_MODE", "debug")
	switch mode {
	case "debug", "release", "test":
	default:
		return Config{}, fmt.Errorf("GIN_MODE must be debug, release, or test")
	}

	databaseURL := envOrDefault("DATABASE_URL", defaultDatabaseURL)
	if err := validateDatabaseURL(databaseURL); err != nil {
		return Config{}, err
	}

	return Config{
		Address:     ":" + strconv.Itoa(port),
		GinMode:     mode,
		DatabaseURL: databaseURL,
	}, nil
}

func validateDatabaseURL(raw string) error {
	if strings.TrimSpace(raw) == "" {
		return fmt.Errorf("DATABASE_URL must not be empty")
	}
	parsed, err := url.Parse(raw)
	if err != nil || (parsed.Scheme != "postgres" && parsed.Scheme != "postgresql") {
		return fmt.Errorf("DATABASE_URL must be a postgres:// or postgresql:// URL")
	}
	if _, err := pgxpool.ParseConfig(raw); err != nil {
		return fmt.Errorf("DATABASE_URL is invalid: %w", err)
	}
	return nil
}

func envOrDefault(key, fallback string) string {
	if value, ok := os.LookupEnv(key); ok {
		return value
	}
	return fallback
}
