package config

import (
	"fmt"
	"net/netip"
	"strings"
	"testing"
	"testing/quick"
	"time"
)

func sanitizeSecretToken(seed uint64) string {
	return fmt.Sprintf("sec_%016x_secret", seed)
}

func TestPropertyInvalidDSNNeverLeaksPassword(t *testing.T) {
	t.Setenv("PORT", "8080")
	t.Setenv("GIN_MODE", "test")

	prop := func(seed uint64, badAuth bool, schemeIdx uint8) bool {
		secret := sanitizeSecretToken(seed)
		scheme := "postgres://"
		if schemeIdx%2 == 1 {
			scheme = "postgresql://"
		}
		badDSN := fmt.Sprintf("%sreg_app:%s@localhost:notaport/course_registration?sslmode=disable", scheme, secret)
		goodDSN := "postgres://reg_app:safe@localhost:5432/course_registration?sslmode=disable"

		if badAuth {
			t.Setenv("DATABASE_URL", goodDSN)
			t.Setenv("AUTH_DATABASE_URL", badDSN)
		} else {
			t.Setenv("DATABASE_URL", badDSN)
			t.Setenv("AUTH_DATABASE_URL", goodDSN)
		}

		_, err := Load()
		if err == nil {
			t.Logf("Load() unexpectedly succeeded for invalid DSN")
			return false
		}
		if strings.Contains(err.Error(), secret) {
			t.Logf("Load() leaked secret in error: %v", err)
			return false
		}
		return true
	}

	if err := quick.Check(prop, &quick.Config{MaxCount: 100}); err != nil {
		t.Fatalf("property failed: %v", err)
	}
}

func TestPropertyTrustedProxyCIDRsParsing(t *testing.T) {
	prop := func(a, b, c, d, mask uint8, includeInvalid, includeEmpty bool) bool {
		prefix := mask % 33
		entry1 := fmt.Sprintf("%d.%d.%d.%d/%d", a, b, c, d, prefix)
		entry2 := fmt.Sprintf("%d.%d.%d.%d", d, c, b, a)
		parts := []string{entry1, " " + entry2 + " "}
		wantErr := false
		if includeEmpty {
			parts = append(parts, "   ")
			wantErr = true
		}
		if includeInvalid {
			parts = append(parts, "not-an-ip-or-cidr")
			wantErr = true
		}

		got, err := parseTrustedProxyCIDRs(strings.Join(parts, ","))
		if wantErr {
			return err != nil
		}
		if err != nil {
			t.Logf("unexpected parse error for %v: %v", parts, err)
			return false
		}
		if len(got) != len(parts) {
			return false
		}
		for _, item := range got {
			if _, pErr := netip.ParsePrefix(item); pErr != nil {
				if _, aErr := netip.ParseAddr(item); aErr != nil {
					return false
				}
			}
		}
		return true
	}

	if err := quick.Check(prop, &quick.Config{MaxCount: 100}); err != nil {
		t.Fatalf("property failed: %v", err)
	}
}

func TestPropertyWriteTimeoutParsingRejectsNonPositiveAndAcceptsPositive(t *testing.T) {
	prop := func(regMsRaw, httpMsRaw uint16, invalidReg, invalidHTTP bool, invalidKind uint8) bool {
		t.Setenv("PORT", "8080")
		t.Setenv("GIN_MODE", "test")
		t.Setenv("DATABASE_URL", "postgres://reg_app:safe@localhost:5432/course_registration?sslmode=disable")
		t.Setenv("AUTH_DATABASE_URL", "postgres://reg_auth:safe@localhost:5432/course_registration?sslmode=disable")

		invalidSamples := []string{"", "   ", "0s", "0", "-1ms", "-5s", "not-a-duration"}
		badVal := invalidSamples[int(invalidKind)%len(invalidSamples)]

		regDur := time.Duration(int(regMsRaw%5000)+1) * time.Millisecond
		httpDur := time.Duration(int(httpMsRaw%5000)+1) * time.Millisecond

		regRaw := regDur.String()
		if invalidReg {
			regRaw = badVal
		}
		httpRaw := httpDur.String()
		if invalidHTTP {
			httpRaw = badVal
		}
		t.Setenv("REGISTRATION_WRITE_TIMEOUT", regRaw)
		t.Setenv("HTTP_WRITE_TIMEOUT", httpRaw)

		cfg, err := Load()
		if invalidReg || invalidHTTP {
			if err == nil {
				t.Logf("expected error for reg=%q http=%q", regRaw, httpRaw)
				return false
			}
			return true
		}
		if err != nil {
			t.Logf("unexpected Load() error for reg=%q http=%q: %v", regRaw, httpRaw, err)
			return false
		}
		return cfg.RegistrationWriteTimeout == regDur && cfg.HTTPWriteTimeout == httpDur
	}

	if err := quick.Check(prop, &quick.Config{MaxCount: 150}); err != nil {
		t.Fatalf("property failed: %v", err)
	}
}
