package main

import (
	"strings"
	"testing"
)

func TestValidateTargetDatabaseGuards(t *testing.T) {
	for _, bad := range []string{
		"",
		"   ",
		"mysql://user:pass@localhost:3306/course_registration",
		"postgres://reg_owner:reg_owner@localhost:5432/",
		"postgres://reg_owner:reg_owner@localhost:5432/course_registration_test?sslmode=disable",
		"postgres://reg_owner:reg_owner@localhost:5432/course_registration_load?sslmode=disable",
	} {
		if err := validateTargetDSN(bad, false); err == nil {
			t.Fatalf("validateTargetDSN(%q, false) succeeded, want error", bad)
		}
	}

	if err := validateTargetDSN("postgres://reg_owner:reg_owner@localhost:5432/course_registration?sslmode=disable", false); err != nil {
		t.Fatalf("validateTargetDSN(dev) unexpected error: %v", err)
	}
	if err := validateTargetDSN("postgres://reg_owner:reg_owner@localhost:5432/course_registration_e2e?sslmode=disable", false); err != nil {
		t.Fatalf("validateTargetDSN(e2e) unexpected error: %v", err)
	}
	if err := validateTargetDSN("postgres://reg_owner:reg_owner@localhost:5432/course_registration_test?sslmode=disable", true); err != nil {
		t.Fatalf("validateTargetDSN(test, allowNonDev=true) unexpected error: %v", err)
	}
}

func TestParseBootstrapFlags(t *testing.T) {
	emptyEnv := func(string) string { return "" }

	if _, err := parseBootstrapArgs([]string{"--username", "admin"}, emptyEnv); err == nil {
		t.Fatal("expected missing password to fail")
	}
	if _, err := parseBootstrapArgs([]string{"--username", "   ", "--password", "Admin@12345"}, emptyEnv); err == nil {
		t.Fatal("expected blank username to fail")
	}
	if _, err := parseBootstrapArgs([]string{"--username", "admin", "--password", "short"}, emptyEnv); err == nil {
		t.Fatal("expected short password (<8) to fail")
	}

	opts, err := parseBootstrapArgs([]string{"--reset-password"}, func(k string) string {
		switch k {
		case "BOOTSTRAP_ADMIN_USERNAME":
			return "root_admin"
		case "BOOTSTRAP_ADMIN_PASSWORD":
			return "StrongPass#2026"
		default:
			return ""
		}
	})
	if err != nil {
		t.Fatalf("parseBootstrapArgs(env) unexpected error: %v", err)
	}
	if opts.Username != "root_admin" || opts.Password != "StrongPass#2026" || !opts.ResetPassword {
		t.Fatalf("unexpected opts: %+v", opts)
	}

	// Flags override env cleanly.
	opts, err = parseBootstrapArgs([]string{"--username", " admin2 ", "--password", "FlagPass#2026"}, func(k string) string {
		if k == "BOOTSTRAP_ADMIN_PASSWORD" {
			return "EnvPass#2026"
		}
		return ""
	})
	if err != nil {
		t.Fatalf("parseBootstrapArgs(flags) unexpected error: %v", err)
	}
	if opts.Username != "admin2" || opts.Password != "FlagPass#2026" || opts.ResetPassword {
		t.Fatalf("unexpected flag override opts: %+v", opts)
	}
	if strings.Contains(opts.Username, " ") {
		t.Fatalf("username was not trimmed: %q", opts.Username)
	}
}
