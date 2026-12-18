package main

import (
	"fmt"
	"testing"
	"testing/quick"
)

func TestPropertyValidateTargetDatabaseIsolation(t *testing.T) {
	prop := func(idx uint8, allowNonDev, usePostgresqlScheme bool) bool {
		scheme := "postgres://"
		if usePostgresqlScheme {
			scheme = "postgresql://"
		}
		candidates := []struct {
			db   string
			want func(allow bool) bool
		}{
			{"", func(bool) bool { return false }},
			{"course_registration_test", func(allow bool) bool { return allow }},
			{"course_registration_load", func(allow bool) bool { return allow }},
			{"course_registration", func(bool) bool { return true }},
			{"course_registration_e2e", func(bool) bool { return true }},
			{"custom_dev_db", func(bool) bool { return true }},
		}
		chosen := candidates[int(idx)%len(candidates)]
		dsn := fmt.Sprintf("%sreg_owner:reg_owner@localhost:5432/%s?sslmode=disable", scheme, chosen.db)
		err := validateTargetDSN(dsn, allowNonDev)
		return (err == nil) == chosen.want(allowNonDev)
	}

	if err := quick.Check(prop, &quick.Config{MaxCount: 200}); err != nil {
		t.Fatalf("property failed: %v", err)
	}
}
