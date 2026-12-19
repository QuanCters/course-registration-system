//go:build integration

package database

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

const defaultTestOwnerDSN = "postgres://reg_owner:reg_owner@localhost:5432/course_registration_test?sslmode=disable"

type contractColumn struct {
	name    string
	sqlType string
	notNull bool
}

type contractFunction struct {
	name       string
	args       string
	returnType string
}

type apiContract struct {
	tables    map[string][]contractColumn
	functions map[string]contractFunction
}

type pgProcInfo struct {
	name      string
	secDef    bool
	proConfig []string
	pubExec   bool
	args      string
	result    string
}

type pgViewColumn struct {
	attNum  int16
	name    string
	sqlType string
	notNull bool
}

func TestAPIContractMatchesMigrations(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	ownerPool, err := NewPool(ctx, PoolConfig{
		URL:      resolveTestDSN(t, "TEST_OWNER_DSN", defaultTestOwnerDSN),
		MaxConns: 2,
	})
	if err != nil {
		t.Fatalf("connect owner test database: %v", err)
	}
	defer ownerPool.Close()

	contractPath := filepath.Join("..", "..", "db", "sqlc", "00_api_contract.sql")
	contract := parseAPIContract(t, contractPath)

	procs := queryAPIProcs(ctx, t, ownerPool)
	if len(procs) != 18 {
		t.Fatalf("api.* function count = %d, want 18", len(procs))
	}

	for name, proc := range procs {
		if !proc.secDef {
			t.Errorf("api.%s: prosecdef = false, want true", name)
		}
		if !slices.Contains(proc.proConfig, "search_path=pg_catalog, pg_temp") {
			t.Errorf("api.%s: proconfig = %v, want search_path=pg_catalog, pg_temp", name, proc.proConfig)
		}
		if proc.pubExec {
			t.Errorf("api.%s: PUBLIC has EXECUTE privilege, want revoked", name)
		}
	}

	if len(contract.functions) != 9 {
		t.Fatalf("parsed sqlc contract function count = %d, want 9", len(contract.functions))
	}
	for name, wantFn := range contract.functions {
		proc, ok := procs[name]
		if !ok {
			t.Fatalf("api.%s declared in %s is missing from database", name, contractPath)
		}
		if proc.args != wantFn.args {
			t.Errorf("api.%s args = %q, contract %s has %q", name, proc.args, contractPath, wantFn.args)
		}
		if proc.result != wantFn.returnType {
			t.Errorf("api.%s result = %q, contract %s has %q", name, proc.result, contractPath, wantFn.returnType)
		}
	}

	expectedAllProcs := map[string]contractFunction{
		"login_material": {
			name:       "login_material",
			args:       "p_username text",
			returnType: "TABLE(user_id bigint, password_hash text, auth_version bigint)",
		},
		"open_session": {
			name:       "open_session",
			args:       "p_user bigint, p_version bigint, p_digest bytea",
			returnType: "timestamp with time zone",
		},
		"logout": {
			name:       "logout",
			args:       "p_digest bytea",
			returnType: "void",
		},
		"request_section": {
			name:       "request_section",
			args:       "p_digest bytea, p_section bigint, p_lab bigint, p_existing bigint, p_request_id uuid",
			returnType: "TABLE(turn_no bigint, accepted boolean, result_code text, detail text, enrollment_id bigint, policy_code text)",
		},
		"cancel_enrollment": {
			name:       "cancel_enrollment",
			args:       "p_digest bytea, p_enrollment bigint, p_request_id uuid",
			returnType: "TABLE(accepted boolean, result_code text, detail text)",
		},
		"registration_request_status": {
			name:       "registration_request_status",
			args:       "p_digest bytea, p_request_id uuid",
			returnType: "TABLE(found boolean, operation text, status text, http_status smallint, result_code text, detail text, turn_no bigint, enrollment_id bigint, policy_code text)",
		},
		"my_enrollments": {
			name:       "my_enrollments",
			args:       "p_digest bytea, p_semester bigint",
			returnType: "TABLE(enrollment_id bigint, offering_id bigint, section_id bigint, lab_id bigint, credits smallint, status text)",
		},
		"class_options": {
			name:       "class_options",
			args:       "p_digest bytea, p_offering bigint",
			returnType: "SETOF scheduling.registration_options",
		},
		"underfilled": {
			name:       "underfilled",
			args:       "p_digest bytea, p_semester bigint",
			returnType: "SETOF scheduling.underfilled_sections",
		},
		"review_corequisites": {
			name:       "review_corequisites",
			args:       "p_digest bytea, p_semester bigint",
			returnType: "SETOF registration.corequisite_reviews",
		},
		"cancel_underfilled": {
			name:       "cancel_underfilled",
			args:       "p_digest bytea, p_section bigint, p_reason text",
			returnType: "integer",
		},
		"set_role": {
			name:       "set_role",
			args:       "p_digest bytea, p_user bigint, p_role text, p_enabled boolean",
			returnType: "void",
		},
		"create_user": {
			name:       "create_user",
			args:       "p_digest bytea, p_username text, p_password_hash text, p_student_id bigint",
			returnType: "bigint",
		},
		"link_user_student": {
			name:       "link_user_student",
			args:       "p_digest bytea, p_user_id bigint, p_student_id bigint",
			returnType: "void",
		},
		"me": {
			name:       "me",
			args:       "p_digest bytea",
			returnType: "TABLE(user_id bigint, username text, student_id bigint, student_code text, full_name text, major_code text, major_name text, roles text[], permissions text[])",
		},
		"semesters": {
			name:       "semesters",
			args:       "p_digest bytea",
			returnType: "TABLE(semester_id bigint, code text, default_max_credits smallint, min_credits smallint, academic_year_start smallint, term_no smallint, term_type text, week1_monday date, teaching_weeks smallint, effective_credit_limit smallint, active_period_id bigint, active_phase text, active_opens_at timestamp with time zone, active_closes_at timestamp with time zone, can_register boolean, can_switch boolean, can_cancel boolean, periods_json jsonb)",
		},
		"offerings": {
			name:       "offerings",
			args:       "p_digest bytea, p_semester bigint, p_query text, p_limit integer, p_offset integer",
			returnType: "TABLE(offering_id bigint, semester_id bigint, course_id bigint, course_code text, course_name text, credits smallint, is_common boolean, section_count integer, available_seats integer, total_count bigint)",
		},
		"my_enrollment_details": {
			name:       "my_enrollment_details",
			args:       "p_digest bytea, p_semester bigint",
			returnType: "TABLE(enrollment_id bigint, offering_id bigint, course_id bigint, course_code text, course_name text, section_id bigint, section_code text, lab_id bigint, lab_code text, credits smallint, status text)",
		},
	}

	for name, want := range expectedAllProcs {
		proc, ok := procs[name]
		if !ok {
			t.Fatalf("expected function api.%s missing from database", name)
		}
		if proc.args != want.args {
			t.Errorf("api.%s args = %q, want %q", name, proc.args, want.args)
		}
		if proc.result != want.returnType {
			t.Errorf("api.%s result = %q, want %q", name, proc.result, want.returnType)
		}
	}

	wantViews := []string{
		"scheduling.registration_options",
		"scheduling.underfilled_sections",
		"registration.corequisite_reviews",
	}
	if len(contract.tables) != len(wantViews) {
		t.Fatalf("parsed sqlc contract view table count = %d, want %d", len(contract.tables), len(wantViews))
	}

	// Expected nullable columns for each view (LEFT JOIN or nullable source columns).
	// PostgreSQL views report attnotnull=false in pg_attribute, so we verify both
	// pg_attribute structure/types on the view AND base-table nullability invariants.
	expectedNullableColumns := map[string]map[string]bool{
		"scheduling.registration_options": {
			"lab_id":         true,
			"lab_code":       true,
			"lab_capacity":   true,
			"lab_enrollment": true,
			"lab_remaining":  true,
		},
		"scheduling.underfilled_sections": {
			"min_enrollment": true,
			"cancelled_at":   true,
		},
		"registration.corequisite_reviews": {
			"lab_id": true,
		},
	}

	for _, viewName := range wantViews {
		contractCols, ok := contract.tables[viewName]
		if !ok {
			t.Fatalf("view table %s missing from %s", viewName, contractPath)
		}
		dbCols := queryViewColumns(ctx, t, ownerPool, viewName)
		if len(dbCols) != len(contractCols) {
			t.Fatalf("%s column count: db=%d contract=%d", viewName, len(dbCols), len(contractCols))
		}
		nullableMap := expectedNullableColumns[viewName]
		for i, wantCol := range contractCols {
			gotCol := dbCols[i]
			if gotCol.attNum != int16(i+1) {
				t.Errorf("%s col[%d]: attnum=%d, want %d", viewName, i, gotCol.attNum, i+1)
			}
			if gotCol.name != wantCol.name {
				t.Errorf("%s col[%d]: db name=%q, contract=%q", viewName, i, gotCol.name, wantCol.name)
			}
			if gotCol.sqlType != wantCol.sqlType {
				t.Errorf("%s.%s: db type=%q, contract=%q", viewName, wantCol.name, gotCol.sqlType, wantCol.sqlType)
			}
			// PostgreSQL views always report attnotnull=false in pg_attribute; verify contract nullability explicitly.
			if gotCol.notNull {
				t.Errorf("%s.%s: unexpected attnotnull=true on PostgreSQL view", viewName, wantCol.name)
			}
			wantNotNull := !nullableMap[wantCol.name]
			if wantCol.notNull != wantNotNull {
				t.Errorf("%s.%s: contract notNull=%v, want %v", viewName, wantCol.name, wantCol.notNull, wantNotNull)
			}
		}
	}

	verifyBaseColumnNullability(ctx, t, ownerPool)
}

func verifyBaseColumnNullability(ctx context.Context, t *testing.T, pool *pgxpool.Pool) {
	t.Helper()
	checks := []struct {
		table   string
		column  string
		notNull bool
	}{
		{"scheduling.sections", "min_enrollment", false},
		{"scheduling.sections", "capacity", true},
		{"scheduling.sections", "current_enrollment", true},
		{"scheduling.lab_sections", "capacity", true},
		{"scheduling.lab_sections", "current_enrollment", true},
		{"registration.section_cancellations", "cancelled_at", true},
		{"registration.enrollments", "lab_id", false},
		{"registration.enrollments", "section_id", true},
		{"registration.enrollments", "student_id", true},
		{"scheduling.course_offerings", "semester_id", true},
		{"scheduling.course_offerings", "course_id", true},
		{"catalog.course_requirements", "group_no", true},
	}

	for _, c := range checks {
		var attNotNull bool
		err := pool.QueryRow(ctx, `
			SELECT a.attnotnull
			FROM pg_catalog.pg_attribute a
			WHERE a.attrelid = $1::regclass
			  AND a.attname = $2
			  AND NOT a.attisdropped
		`, c.table, c.column).Scan(&attNotNull)
		if err != nil {
			t.Fatalf("query attnotnull for %s.%s: %v", c.table, c.column, err)
		}
		if attNotNull != c.notNull {
			t.Errorf("%s.%s attnotnull = %v, want %v", c.table, c.column, attNotNull, c.notNull)
		}
	}
}

func queryAPIProcs(ctx context.Context, t *testing.T, pool *pgxpool.Pool) map[string]pgProcInfo {
	t.Helper()
	rows, err := pool.Query(ctx, `
		SELECT p.proname,
		       p.prosecdef,
		       coalesce(p.proconfig, ARRAY[]::text[]),
		       has_function_privilege('public', p.oid, 'EXECUTE'),
		       pg_get_function_identity_arguments(p.oid),
		       pg_get_function_result(p.oid)
		FROM pg_catalog.pg_proc p
		WHERE p.pronamespace = 'api'::regnamespace
		ORDER BY p.proname
	`)
	if err != nil {
		t.Fatalf("query pg_proc for api schema: %v", err)
	}
	defer rows.Close()

	procs := make(map[string]pgProcInfo)
	for rows.Next() {
		var info pgProcInfo
		if err := rows.Scan(&info.name, &info.secDef, &info.proConfig, &info.pubExec, &info.args, &info.result); err != nil {
			t.Fatalf("scan pg_proc row: %v", err)
		}
		if _, dup := procs[info.name]; dup {
			t.Fatalf("overloaded api.%s function is not allowed by contract", info.name)
		}
		procs[info.name] = info
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("iterate pg_proc rows: %v", err)
	}
	return procs
}

func queryViewColumns(ctx context.Context, t *testing.T, pool *pgxpool.Pool, viewName string) []pgViewColumn {
	t.Helper()
	var relKind string
	if err := pool.QueryRow(ctx, `
		SELECT c.relkind::text
		FROM pg_catalog.pg_class c
		WHERE c.oid = $1::regclass
	`, viewName).Scan(&relKind); err != nil {
		t.Fatalf("lookup relation %s: %v", viewName, err)
	}
	if relKind != "v" {
		t.Fatalf("%s relkind = %q, want 'v' (view)", viewName, relKind)
	}

	rows, err := pool.Query(ctx, `
		SELECT a.attnum,
		       a.attname,
		       format_type(a.atttypid, a.atttypmod),
		       a.attnotnull
		FROM pg_catalog.pg_attribute a
		WHERE a.attrelid = $1::regclass
		  AND a.attnum > 0
		  AND NOT a.attisdropped
		ORDER BY a.attnum
	`, viewName)
	if err != nil {
		t.Fatalf("query pg_attribute for %s: %v", viewName, err)
	}
	defer rows.Close()

	var cols []pgViewColumn
	for rows.Next() {
		var col pgViewColumn
		if err := rows.Scan(&col.attNum, &col.name, &col.sqlType, &col.notNull); err != nil {
			t.Fatalf("scan pg_attribute row for %s: %v", viewName, err)
		}
		cols = append(cols, col)
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("iterate pg_attribute rows for %s: %v", viewName, err)
	}
	return cols
}

func parseAPIContract(t *testing.T, path string) apiContract {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}

	// Strip single-line SQL comments before parsing statements.
	var cleanedLines []string
	for _, line := range strings.Split(string(raw), "\n") {
		if idx := strings.Index(line, "--"); idx >= 0 {
			line = line[:idx]
		}
		cleanedLines = append(cleanedLines, line)
	}
	sqlText := strings.Join(cleanedLines, "\n")

	contract := apiContract{
		tables:    make(map[string][]contractColumn),
		functions: make(map[string]contractFunction),
	}

	tableRe := regexp.MustCompile(`(?is)CREATE\s+TABLE\s+([a-z_]+\.[a-z_]+)\s*\((.*?)\)\s*;`)
	for _, match := range tableRe.FindAllStringSubmatch(sqlText, -1) {
		tableName := strings.ToLower(strings.TrimSpace(match[1]))
		body := match[2]
		var cols []contractColumn
		for _, item := range strings.Split(body, ",") {
			def := strings.Join(strings.Fields(item), " ")
			if def == "" {
				continue
			}
			notNull := false
			upper := strings.ToUpper(def)
			if strings.HasSuffix(upper, " NOT NULL") {
				notNull = true
				def = strings.TrimSpace(def[:len(def)-len(" NOT NULL")])
			}
			parts := strings.SplitN(def, " ", 2)
			if len(parts) != 2 {
				t.Fatalf("unexpected column definition %q in %s", item, tableName)
			}
			cols = append(cols, contractColumn{
				name:    strings.ToLower(parts[0]),
				sqlType: normalizeSQLType(parts[1]),
				notNull: notNull,
			})
		}
		contract.tables[tableName] = cols
	}

	funcRe := regexp.MustCompile(`(?is)CREATE\s+FUNCTION\s+api\.([a-z_]+)\s*\(([^)]*)\)\s*RETURNS\s+([^\r\n]+?)\s+LANGUAGE\s+sql`)
	for _, match := range funcRe.FindAllStringSubmatch(sqlText, -1) {
		fnName := strings.ToLower(strings.TrimSpace(match[1]))
		args := normalizeArgList(match[2])
		retType := normalizeSQLType(strings.Join(strings.Fields(match[3]), " "))
		contract.functions[fnName] = contractFunction{
			name:       fnName,
			args:       args,
			returnType: retType,
		}
	}

	return contract
}

func normalizeArgList(raw string) string {
	parts := strings.Split(raw, ",")
	out := make([]string, 0, len(parts))
	for _, part := range parts {
		fields := strings.Fields(part)
		if len(fields) < 2 {
			continue
		}
		argName := strings.ToLower(fields[0])
		argType := normalizeSQLType(strings.Join(fields[1:], " "))
		out = append(out, fmt.Sprintf("%s %s", argName, argType))
	}
	return strings.Join(out, ", ")
}

func normalizeSQLType(t string) string {
	norm := strings.Join(strings.Fields(t), " ")
	if strings.EqualFold(norm, "timestamptz") {
		return "timestamp with time zone"
	}
	if strings.HasPrefix(strings.ToUpper(norm), "SETOF ") {
		return "SETOF " + strings.ToLower(strings.TrimSpace(norm[len("SETOF "):]))
	}
	return strings.ToLower(norm)
}
