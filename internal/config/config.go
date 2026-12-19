package config

import (
	"fmt"
	"math"
	"net/netip"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

const (
	defaultDatabaseURL              = "postgres://reg_app:reg_app@localhost:5432/course_registration?sslmode=disable"
	defaultAuthDatabaseURL          = "postgres://reg_auth:reg_auth@localhost:5432/course_registration?sslmode=disable"
	defaultDBMaxConns               = "16"
	defaultAuthDBMaxConns           = "2"
	defaultMaxPasswordHashes        = "4"
	defaultLoginRateLimitRPS        = "20"
	defaultLoginRateLimitBurst      = "40"
	defaultRegistrationWriteTimeout = "23s"
	defaultHTTPWriteTimeout         = "25s"
)

type Config struct {
	Address                  string
	GinMode                  string
	DatabaseURL              string
	AuthDatabaseURL          string
	DBMaxConns               int32
	AuthDBMaxConns           int32
	MaxPasswordHashes        int
	LoginRateLimitRPS        float64
	LoginRateLimitBurst      int
	RegistrationWriteTimeout time.Duration
	HTTPWriteTimeout         time.Duration
	TrustedProxyCIDRs        []string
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
	if err := validateDatabaseURL("DATABASE_URL", databaseURL); err != nil {
		return Config{}, err
	}

	authDatabaseURL := envOrDefault("AUTH_DATABASE_URL", defaultAuthDatabaseURL)
	if err := validateDatabaseURL("AUTH_DATABASE_URL", authDatabaseURL); err != nil {
		return Config{}, err
	}

	dbMaxConns, err := parsePositiveInt32("DB_MAX_CONNS", defaultDBMaxConns)
	if err != nil {
		return Config{}, err
	}

	authDBMaxConns, err := parsePositiveInt32("AUTH_DB_MAX_CONNS", defaultAuthDBMaxConns)
	if err != nil {
		return Config{}, err
	}

	maxPasswordHashes, err := parseMinInt("MAX_PASSWORD_HASHES", defaultMaxPasswordHashes, 1)
	if err != nil {
		return Config{}, err
	}

	loginRateLimitRPS, err := parseNonNegativeFloat("LOGIN_RATE_LIMIT_RPS", defaultLoginRateLimitRPS)
	if err != nil {
		return Config{}, err
	}

	minBurst := 0
	if loginRateLimitRPS > 0 {
		minBurst = 1
	}
	loginRateLimitBurst, err := parseMinInt("LOGIN_RATE_LIMIT_BURST", defaultLoginRateLimitBurst, minBurst)
	if err != nil {
		return Config{}, err
	}

	registrationWriteTimeout, err := parsePositiveDuration("REGISTRATION_WRITE_TIMEOUT", defaultRegistrationWriteTimeout)
	if err != nil {
		return Config{}, err
	}

	httpWriteTimeout, err := parsePositiveDuration("HTTP_WRITE_TIMEOUT", defaultHTTPWriteTimeout)
	if err != nil {
		return Config{}, err
	}

	trustedProxyCIDRs, err := parseTrustedProxyCIDRs(envOrDefault("TRUSTED_PROXY_CIDRS", ""))
	if err != nil {
		return Config{}, err
	}

	return Config{
		Address:                  ":" + strconv.Itoa(port),
		GinMode:                  mode,
		DatabaseURL:              databaseURL,
		AuthDatabaseURL:          authDatabaseURL,
		DBMaxConns:               dbMaxConns,
		AuthDBMaxConns:           authDBMaxConns,
		MaxPasswordHashes:        maxPasswordHashes,
		LoginRateLimitRPS:        loginRateLimitRPS,
		LoginRateLimitBurst:      loginRateLimitBurst,
		RegistrationWriteTimeout: registrationWriteTimeout,
		HTTPWriteTimeout:         httpWriteTimeout,
		TrustedProxyCIDRs:        trustedProxyCIDRs,
	}, nil
}

func validateDatabaseURL(key, raw string) error {
	if strings.TrimSpace(raw) == "" {
		return fmt.Errorf("%s must not be empty", key)
	}
	parsed, err := url.Parse(raw)
	if err != nil || (parsed.Scheme != "postgres" && parsed.Scheme != "postgresql") {
		return fmt.Errorf("%s must be a postgres:// or postgresql:// URL", key)
	}
	if _, err := pgxpool.ParseConfig(raw); err != nil {
		return fmt.Errorf("%s is not a valid PostgreSQL connection string", key)
	}
	return nil
}

func parsePositiveInt32(key, fallback string) (int32, error) {
	v, err := strconv.ParseInt(envOrDefault(key, fallback), 10, 32)
	if err != nil || v < 1 {
		return 0, fmt.Errorf("%s must be an int32 >= 1", key)
	}
	return int32(v), nil
}

func parseMinInt(key, fallback string, min int) (int, error) {
	v, err := strconv.Atoi(envOrDefault(key, fallback))
	if err != nil || v < min {
		return 0, fmt.Errorf("%s must be an integer >= %d", key, min)
	}
	return v, nil
}

func parseNonNegativeFloat(key, fallback string) (float64, error) {
	v, err := strconv.ParseFloat(envOrDefault(key, fallback), 64)
	if err != nil || math.IsNaN(v) || math.IsInf(v, 0) || v < 0 {
		return 0, fmt.Errorf("%s must be a finite number >= 0", key)
	}
	return v, nil
}

func envOrDefault(key, fallback string) string {
	if value, ok := os.LookupEnv(key); ok {
		return value
	}
	return fallback
}

func parsePositiveDuration(key, fallback string) (time.Duration, error) {
	d, err := time.ParseDuration(strings.TrimSpace(envOrDefault(key, fallback)))
	if err != nil || d <= 0 {
		return 0, fmt.Errorf("%s must be a positive duration", key)
	}
	return d, nil
}

func parseTrustedProxyCIDRs(raw string) ([]string, error) {
	if strings.TrimSpace(raw) == "" {
		return nil, nil
	}
	parts := strings.Split(raw, ",")
	cidrs := make([]string, 0, len(parts))
	for _, part := range parts {
		item := strings.TrimSpace(part)
		if item == "" {
			return nil, fmt.Errorf("TRUSTED_PROXY_CIDRS must not contain empty entries")
		}
		if _, err := netip.ParsePrefix(item); err != nil {
			if _, addrErr := netip.ParseAddr(item); addrErr != nil {
				return nil, fmt.Errorf("TRUSTED_PROXY_CIDRS entry %q must be a valid IP or CIDR", item)
			}
		}
		cidrs = append(cidrs, item)
	}
	return cidrs, nil
}
