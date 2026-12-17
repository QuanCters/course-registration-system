//go:build integration

package server

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"course-registration-system/internal/database"
	"course-registration-system/internal/handler"
	"course-registration-system/internal/httpx"
	"course-registration-system/internal/modules/iam"
	"course-registration-system/internal/modules/registration"
	"course-registration-system/internal/modules/scheduling"

	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

const (
	defaultIntegrationOwnerDSN = "postgres://reg_owner:reg_owner@localhost:5432/course_registration_test?sslmode=disable"
	defaultIntegrationAPIDSN   = "postgres://reg_app:reg_app@localhost:5432/course_registration_test?sslmode=disable"
	defaultIntegrationAuthDSN  = "postgres://reg_auth:reg_auth@localhost:5432/course_registration_test?sslmode=disable"
)

func resolveIntegrationDSN(t *testing.T, primaryEnv, fallbackEnv, defaultDSN string) string {
	t.Helper()
	if val, ok := os.LookupEnv(primaryEnv); ok {
		if strings.TrimSpace(val) == "" {
			t.Fatalf("%s is set to empty", primaryEnv)
		}
		return val
	}
	if val := strings.TrimSpace(os.Getenv(fallbackEnv)); val != "" {
		return val
	}
	return defaultDSN
}

func openIntegrationPool(ctx context.Context, t *testing.T, dsn string, maxConns int32) *pgxpool.Pool {
	t.Helper()
	pool, err := database.NewPool(ctx, database.PoolConfig{
		URL:      dsn,
		MaxConns: maxConns,
	})
	if err != nil {
		t.Fatalf("connect test database (%s): %v", primaryHostHint(dsn), err)
	}
	t.Cleanup(pool.Close)
	return pool
}

func primaryHostHint(dsn string) string {
	if idx := strings.Index(dsn, "@"); idx >= 0 {
		return dsn[idx+1:]
	}
	return dsn
}

func doJSONRequest(r *gin.Engine, method, path, body, token string) *httptest.ResponseRecorder {
	var bodyReader io.Reader
	if body != "" {
		bodyReader = strings.NewReader(body)
	}
	req := httptest.NewRequest(method, path, bodyReader)
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	return w
}

func decodeJSON[T any](t *testing.T, w *httptest.ResponseRecorder) T {
	t.Helper()
	var out T
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
		t.Fatalf("decode JSON (%d %s): %v", w.Code, w.Body.String(), err)
	}
	return out
}

func TestAPIEndToEndIntegration(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	ownerPool := openIntegrationPool(ctx, t, resolveIntegrationDSN(t, "TEST_OWNER_DSN", "MIGRATION_DATABASE_URL", defaultIntegrationOwnerDSN), 2)
	appPool := openIntegrationPool(ctx, t, resolveIntegrationDSN(t, "TEST_API_DSN", "DATABASE_URL", defaultIntegrationAPIDSN), 4)
	authPool := openIntegrationPool(ctx, t, resolveIntegrationDSN(t, "TEST_AUTH_DSN", "AUTH_DATABASE_URL", defaultIntegrationAuthDSN), 2)

	// Prevent accidentally truncating a benchmark-seeded database.
	var isBenchmarkSeed bool
	if err := ownerPool.QueryRow(ctx, `
		SELECT EXISTS (
			SELECT 1 FROM iam.users
			WHERE username LIKE 'sv%' AND password_hash = '$argon2id$disabled-fixture'
		)
	`).Scan(&isBenchmarkSeed); err != nil {
		t.Fatalf("check benchmark seed guard: %v", err)
	}
	if isBenchmarkSeed {
		t.Fatal("refusing to run destructive E2E integration tests against a benchmark-seeded database")
	}

	// Clean transactional and fixture tables while preserving migration reference data.
	if _, err := ownerPool.Exec(ctx, `
		TRUNCATE
			academic.faculties,
			academic.cohorts,
			academic.students,
			academic.lecturers,
			scheduling.academic_years,
			scheduling.semesters,
			catalog.courses,
			iam.users,
			audit.registration_receipts
		RESTART IDENTITY CASCADE
	`); err != nil {
		t.Fatalf("truncate integration fixture tables: %v", err)
	}

	var clean bool
	if err := ownerPool.QueryRow(ctx, `
		SELECT NOT EXISTS (SELECT FROM academic.students)
		   AND NOT EXISTS (SELECT FROM iam.users)
		   AND NOT EXISTS (SELECT FROM audit.registration_receipts)
		   AND EXISTS (SELECT FROM iam.roles WHERE code = 'student')
		   AND EXISTS (SELECT FROM policy.phase_permissions WHERE phase = 'official')
	`).Scan(&clean); err != nil || !clean {
		t.Fatalf("unexpected post-truncate database state (clean=%v): %v", clean, err)
	}

	appStore := database.NewStore(appPool)
	authStore := database.NewStore(authPool)

	iamRepo := iam.NewRepository(iam.RepositoryDeps{
		AuthDB:      authStore.DB(),
		AuthQuerier: authStore.Queries(),
		AppQuerier:  appStore.Queries(),
	})
	iamSvc := iam.NewService(iamRepo, 4)
	schedulingSvc := scheduling.NewService(scheduling.NewRepository(appStore.Queries()))
	registrationSvc := registration.NewService(registration.NewRepository(appStore.Queries(), appStore.DB()))

	gin.SetMode(gin.TestMode)
	router := NewRouter(RouterDeps{
		Logger:              slog.New(slog.NewTextHandler(io.Discard, nil)),
		LoginRateLimitRPS:   0,
		LoginRateLimitBurst: 0,
		Health:              handler.NewHealthHandler(appStore, authStore),
		IAM:                 iam.NewHandler(iamSvc),
		Scheduling:          scheduling.NewHandler(schedulingSvc),
		Registration:        registration.NewHandler(registrationSvc),
	})

	// 1. Health endpoints.
	for _, healthPath := range []string{"/health", "/api/v1/health"} {
		w := doJSONRequest(router, http.MethodGet, healthPath, "", "")
		if w.Code != http.StatusOK {
			t.Fatalf("GET %s = %d, want 200 (%s)", healthPath, w.Code, w.Body.String())
		}
	}

	// 2. Database role privilege boundaries (reg_app vs reg_auth).
	for _, role := range []struct {
		label string
		pool  *pgxpool.Pool
		auth  bool
	}{
		{"reg_app", appPool, false},
		{"reg_auth", authPool, true},
	} {
		var boundary bool
		err := role.pool.QueryRow(ctx, `
			SELECT has_schema_privilege('api', 'USAGE')
			   AND NOT has_schema_privilege('api', 'CREATE')
			   AND NOT EXISTS (
			       SELECT FROM pg_namespace n
			       WHERE n.nspname IN ('academic','catalog','scheduling','policy','registration','iam','audit')
			         AND has_schema_privilege(n.oid, 'USAGE,CREATE')
			   )
			   AND (
			       SELECT count(*) = 11
			          AND bool_and(has_function_privilege(p.oid, 'EXECUTE')
			              = ((p.proname IN ('login_material', 'open_session')) = $1::boolean))
			       FROM pg_proc p
			       WHERE p.pronamespace = 'api'::regnamespace
			   )
		`, role.auth).Scan(&boundary)
		if err != nil || !boundary {
			t.Fatalf("unexpected schema or function privileges for %s (boundary=%v): %v", role.label, boundary, err)
		}
	}

	for _, forbiddenSQL := range []string{
		"SELECT id FROM iam.users LIMIT 1",
		"SELECT * FROM api.login_material('nobody')",
		"UPDATE scheduling.sections SET current_enrollment = 0 WHERE false",
	} {
		_, err := appPool.Exec(ctx, forbiddenSQL)
		var pgErr *pgconn.PgError
		if !errors.As(err, &pgErr) || pgErr.Code != "42501" {
			t.Fatalf("expected 42501 for reg_app executing %q, got %v", forbiddenSQL, err)
		}
	}
	if _, err := authPool.Exec(ctx, "SELECT api.logout($1)", []byte{0}); err == nil {
		t.Fatal("expected reg_auth to be denied api.logout")
	} else {
		var pgErr *pgconn.PgError
		if !errors.As(err, &pgErr) || pgErr.Code != "42501" {
			t.Fatalf("expected 42501 for reg_auth api.logout, got %v", err)
		}
	}

	// 3. Seed integration fixtures.
	if _, err := ownerPool.Exec(ctx, `
		SET search_path = pg_catalog, pg_temp;
		INSERT INTO academic.faculties(code, name) VALUES ('IT-F', 'Khoa CNTT');
		INSERT INTO academic.majors(code, name, faculty_id)
			SELECT 'IT-M', 'Ky thuat phan mem', id FROM academic.faculties WHERE code = 'IT-F';
		INSERT INTO academic.cohorts(code, admission_year) VALUES ('IT-K', 2025);
		INSERT INTO academic.students(student_code, full_name, major_id, cohort_id)
			SELECT v, v, m.id, k.id
			FROM academic.majors m
			CROSS JOIN academic.cohorts k
			CROSS JOIN unnest(ARRAY['IT-A', 'IT-B']) a(v)
			WHERE m.code = 'IT-M' AND k.code = 'IT-K';

		INSERT INTO scheduling.semesters(code, default_max_credits) VALUES ('IT-251', 21);
		UPDATE registration.registration_periods
			SET opens_at = now() - interval '1 hour',
			    closes_at = now() + interval '1 hour'
			WHERE phase = 'official'
			  AND semester_id = (SELECT id FROM scheduling.semesters WHERE code = 'IT-251');

		INSERT INTO catalog.courses(code, name, credits, is_common) VALUES
			('IT-1', 'Lap trinh he thong', 3, true),
			('IT-FULL', 'Mon gioi han cho', 3, true),
			('IT-COREQ-REQ', 'Mon song hanh nen', 3, true),
			('IT-COREQ-DEP', 'Mon song hanh phu thuoc', 3, true);

		INSERT INTO catalog.course_requirements(course_id, related_course_id, requirement_type, group_no)
			SELECT dep.id, req.id, 'corequisite', 1
			FROM catalog.courses dep, catalog.courses req
			WHERE dep.code = 'IT-COREQ-DEP' AND req.code = 'IT-COREQ-REQ';

		INSERT INTO scheduling.course_offerings(course_id, semester_id)
			SELECT c.id, t.id
			FROM catalog.courses c, scheduling.semesters t
			WHERE t.code = 'IT-251' AND c.code IN ('IT-1', 'IT-FULL', 'IT-COREQ-REQ', 'IT-COREQ-DEP');

		INSERT INTO scheduling.sections(offering_id, code, capacity, has_lab, min_enrollment)
			SELECT o.id, 'IT-LT1', 40, true, 10
			FROM scheduling.course_offerings o
			JOIN catalog.courses c ON c.id = o.course_id
			WHERE c.code = 'IT-1';

		INSERT INTO scheduling.lab_sections(section_id, code, capacity)
			SELECT s.id, lab_code, 20
			FROM scheduling.sections s
			CROSS JOIN unnest(ARRAY['TH1', 'TH2']) lab_code
			WHERE s.code = 'IT-LT1';

		INSERT INTO scheduling.sections(offering_id, code, capacity, has_lab, min_enrollment)
			SELECT o.id, v.sec_code, v.cap, false, v.min_enr
			FROM scheduling.course_offerings o
			JOIN catalog.courses c ON c.id = o.course_id
			JOIN (VALUES
				('IT-FULL', 'IT-LT-FULL', 1, NULL::smallint),
				('IT-COREQ-REQ', 'IT-CR-REQ', 10, 5::smallint),
				('IT-COREQ-DEP', 'IT-CR-DEP', 10, NULL::smallint)
			) AS v(course_code, sec_code, cap, min_enr) ON v.course_code = c.code;
	`); err != nil {
		t.Fatalf("seed integration fixtures: %v", err)
	}

	var semID, off1ID, sec1ID, lab1ID, lab2ID, secFullID, secCoreqReqID, secCoreqDepID int64
	if err := ownerPool.QueryRow(ctx, `SELECT id FROM scheduling.semesters WHERE code = 'IT-251'`).Scan(&semID); err != nil {
		t.Fatalf("query semester id: %v", err)
	}
	if err := ownerPool.QueryRow(ctx, `SELECT id, offering_id FROM scheduling.sections WHERE code = 'IT-LT1'`).Scan(&sec1ID, &off1ID); err != nil {
		t.Fatalf("query IT-LT1: %v", err)
	}
	if err := ownerPool.QueryRow(ctx, `SELECT id FROM scheduling.lab_sections WHERE section_id = $1 AND code = 'TH1'`, sec1ID).Scan(&lab1ID); err != nil {
		t.Fatalf("query TH1: %v", err)
	}
	if err := ownerPool.QueryRow(ctx, `SELECT id FROM scheduling.lab_sections WHERE section_id = $1 AND code = 'TH2'`, sec1ID).Scan(&lab2ID); err != nil {
		t.Fatalf("query TH2: %v", err)
	}
	if err := ownerPool.QueryRow(ctx, `SELECT id FROM scheduling.sections WHERE code = 'IT-LT-FULL'`).Scan(&secFullID); err != nil {
		t.Fatalf("query IT-LT-FULL: %v", err)
	}
	if err := ownerPool.QueryRow(ctx, `SELECT id FROM scheduling.sections WHERE code = 'IT-CR-REQ'`).Scan(&secCoreqReqID); err != nil {
		t.Fatalf("query IT-CR-REQ: %v", err)
	}
	if err := ownerPool.QueryRow(ctx, `SELECT id FROM scheduling.sections WHERE code = 'IT-CR-DEP'`).Scan(&secCoreqDepID); err != nil {
		t.Fatalf("query IT-CR-DEP: %v", err)
	}

	// 4. Create accounts and test POST /api/v1/login.
	passBytes := make([]byte, 24)
	if _, err := rand.Read(passBytes); err != nil {
		t.Fatal(err)
	}
	pwd := base64.RawURLEncoding.EncodeToString(passBytes)
	pwdHash, err := iam.PasswordHash(pwd)
	if err != nil {
		t.Fatalf("hash test password: %v", err)
	}

	createAndLogin := func(username, role string) (string, int64) {
		var uid int64
		if err := ownerPool.QueryRow(ctx, `
			INSERT INTO iam.users(username, password_hash, student_id)
			VALUES ($1, $2, (SELECT id FROM academic.students WHERE student_code = $1))
			RETURNING id
		`, username, pwdHash).Scan(&uid); err != nil {
			t.Fatalf("insert user %s: %v", username, err)
		}
		if _, err := ownerPool.Exec(ctx, `INSERT INTO iam.user_roles(user_id, role_code) VALUES ($1, $2)`, uid, role); err != nil {
			t.Fatalf("insert role %s for %s: %v", role, username, err)
		}

		w := doJSONRequest(router, http.MethodPost, "/api/v1/login", fmt.Sprintf(`{"username":%q,"password":%q}`, strings.ToLower(username), pwd), "")
		if w.Code != http.StatusOK {
			t.Fatalf("login %s status = %d, want 200 (%s)", username, w.Code, w.Body.String())
		}
		if got := w.Header().Get("Cache-Control"); got != "no-store" {
			t.Fatalf("login Cache-Control = %q, want no-store", got)
		}
		resp := decodeJSON[iam.LoginResponse](t, w)
		if resp.AccessToken == "" || resp.ExpiresAt.IsZero() {
			t.Fatalf("login response missing token or expiry: %+v", resp)
		}
		return resp.AccessToken, uid
	}

	tokA, uidA := createAndLogin("IT-A", "student")
	tokB, _ := createAndLogin("IT-B", "student")
	tokStaff, _ := createAndLogin("IT-STAFF", "registrar")
	tokAdmin, _ := createAndLogin("IT-ADMIN", "admin")

	if w := doJSONRequest(router, http.MethodPost, "/api/v1/login", `{"username":"IT-A","password":"wrong-password"}`, ""); w.Code != http.StatusUnauthorized {
		t.Fatalf("wrong password status = %d, want 401", w.Code)
	}
	if w := doJSONRequest(router, http.MethodPost, "/api/v1/login", fmt.Sprintf(`{"username":"nobody","password":%q}`, pwd), ""); w.Code != http.StatusUnauthorized {
		t.Fatalf("unknown user status = %d, want 401", w.Code)
	}

	// 5. GET /api/v1/offerings/:id/sections initial available_seats.
	assertLabSeats := func(wantLab1, wantLab2 int32) {
		t.Helper()
		w := doJSONRequest(router, http.MethodGet, fmt.Sprintf("/api/v1/offerings/%d/sections", off1ID), "", tokA)
		if w.Code != http.StatusOK {
			t.Fatalf("GET offering sections status = %d, want 200 (%s)", w.Code, w.Body.String())
		}
		opts := decodeJSON[scheduling.ClassOptionsResponse](t, w)
		if len(opts.Items) != 2 {
			t.Fatalf("offering sections count = %d, want 2", len(opts.Items))
		}
		got := make(map[int64]int32, 2)
		for _, item := range opts.Items {
			if item.LabID != nil {
				got[*item.LabID] = item.AvailableSeats
			}
		}
		if got[lab1ID] != wantLab1 || got[lab2ID] != wantLab2 {
			t.Fatalf("available_seats lab1=%d lab2=%d, want lab1=%d lab2=%d", got[lab1ID], got[lab2ID], wantLab1, wantLab2)
		}
	}
	assertLabSeats(20, 20)

	// 6. POST /api/v1/registrations (auth, role, strict JSON, register, switch, conflict).
	regBodyLab1 := fmt.Sprintf(`{"section_id":%d,"lab_id":%d}`, sec1ID, lab1ID)
	if w := doJSONRequest(router, http.MethodPost, "/api/v1/registrations", regBodyLab1, ""); w.Code != http.StatusUnauthorized {
		t.Fatalf("anonymous registration status = %d, want 401", w.Code)
	}
	if w := doJSONRequest(router, http.MethodPost, "/api/v1/registrations", regBodyLab1, tokStaff); w.Code != http.StatusForbidden {
		t.Fatalf("registrar registration status = %d, want 403", w.Code)
	}
	if w := doJSONRequest(router, http.MethodPost, "/api/v1/registrations", fmt.Sprintf(`{"section_id":%d,"student_id":2}`, sec1ID), tokA); w.Code != http.StatusBadRequest {
		t.Fatalf("unknown field student_id status = %d, want 400", w.Code)
	}

	type receiptPayload struct {
		TurnNo       int64  `json:"turn_no"`
		Accepted     bool   `json:"accepted"`
		ResultCode   string `json:"result_code"`
		Detail       string `json:"detail"`
		EnrollmentID *int64 `json:"enrollment_id"`
		PolicyCode   string `json:"policy_code"`
	}

	wReg := doJSONRequest(router, http.MethodPost, "/api/v1/registrations", regBodyLab1, tokA)
	if wReg.Code != http.StatusOK {
		t.Fatalf("register sec1+lab1 status = %d, want 200 (%s)", wReg.Code, wReg.Body.String())
	}
	rec := decodeJSON[receiptPayload](t, wReg)
	if !rec.Accepted || rec.ResultCode != "00000" || rec.EnrollmentID == nil || rec.TurnNo <= 0 {
		t.Fatalf("unexpected register receipt: %+v", rec)
	}
	enrollmentID := *rec.EnrollmentID
	assertLabSeats(19, 20)

	// Switching lab without existing_id is rejected (409 P1018).
	if w := doJSONRequest(router, http.MethodPost, "/api/v1/registrations", fmt.Sprintf(`{"section_id":%d,"lab_id":%d}`, sec1ID, lab2ID), tokA); w.Code != http.StatusConflict {
		t.Fatalf("switch without existing_id status = %d, want 409 (%s)", w.Code, w.Body.String())
	}

	// Switch lab with existing_id succeeds (200).
	wSwitch := doJSONRequest(router, http.MethodPost, "/api/v1/registrations", fmt.Sprintf(`{"section_id":%d,"lab_id":%d,"existing_id":%d}`, sec1ID, lab2ID, enrollmentID), tokA)
	if wSwitch.Code != http.StatusOK {
		t.Fatalf("switch lab status = %d, want 200 (%s)", wSwitch.Code, wSwitch.Body.String())
	}
	switchRec := decodeJSON[receiptPayload](t, wSwitch)
	if !switchRec.Accepted || switchRec.ResultCode != "00000" || switchRec.EnrollmentID == nil || *switchRec.EnrollmentID != enrollmentID {
		t.Fatalf("unexpected switch receipt: %+v", switchRec)
	}
	assertLabSeats(20, 19)

	// Capacity exhaustion -> 409.
	if w := doJSONRequest(router, http.MethodPost, "/api/v1/registrations", fmt.Sprintf(`{"section_id":%d}`, secFullID), tokB); w.Code != http.StatusOK {
		t.Fatalf("IT-B register secFull status = %d, want 200 (%s)", w.Code, w.Body.String())
	}
	wFull := doJSONRequest(router, http.MethodPost, "/api/v1/registrations", fmt.Sprintf(`{"section_id":%d}`, secFullID), tokA)
	if wFull.Code != http.StatusConflict {
		t.Fatalf("IT-A register full section status = %d, want 409 (%s)", wFull.Code, wFull.Body.String())
	}
	fullRec := decodeJSON[receiptPayload](t, wFull)
	if fullRec.Accepted || fullRec.ResultCode != "P1005" {
		t.Fatalf("unexpected full section receipt: %+v", fullRec)
	}

	// 7. GET /api/v1/enrollments?semester_id=...
	type enrollmentsPayload struct {
		Items []struct {
			EnrollmentID int64  `json:"enrollment_id"`
			OfferingID   int64  `json:"offering_id"`
			SectionID    int64  `json:"section_id"`
			LabID        *int64 `json:"lab_id"`
			Credits      int16  `json:"credits"`
			Status       string `json:"status"`
		} `json:"items"`
	}
	wEnroll := doJSONRequest(router, http.MethodGet, fmt.Sprintf("/api/v1/enrollments?semester_id=%d", semID), "", tokA)
	if wEnroll.Code != http.StatusOK {
		t.Fatalf("GET enrollments status = %d, want 200 (%s)", wEnroll.Code, wEnroll.Body.String())
	}
	enrList := decodeJSON[enrollmentsPayload](t, wEnroll)
	if len(enrList.Items) != 1 || enrList.Items[0].EnrollmentID != enrollmentID || enrList.Items[0].LabID == nil || *enrList.Items[0].LabID != lab2ID || enrList.Items[0].Status != "active" {
		t.Fatalf("unexpected enrollments list: %+v", enrList)
	}

	// 8. POST /api/v1/registrations/cancel (409 cross-student, 204 owner).
	cancelPayload := fmt.Sprintf(`{"enrollment_id":%d}`, enrollmentID)
	if w := doJSONRequest(router, http.MethodPost, "/api/v1/registrations/cancel", cancelPayload, tokB); w.Code != http.StatusConflict {
		t.Fatalf("cross-student cancel status = %d, want 409 (%s)", w.Code, w.Body.String())
	}
	if w := doJSONRequest(router, http.MethodPost, "/api/v1/registrations/cancel", cancelPayload, tokA); w.Code != http.StatusNoContent {
		t.Fatalf("owner cancel status = %d, want 204 (%s)", w.Code, w.Body.String())
	}
	assertLabSeats(20, 20)

	wEnrollAfter := doJSONRequest(router, http.MethodGet, fmt.Sprintf("/api/v1/enrollments?semester_id=%d", semID), "", tokA)
	if wEnrollAfter.Code != http.StatusOK {
		t.Fatalf("GET enrollments after cancel status = %d, want 200", wEnrollAfter.Code)
	}
	enrAfter := decodeJSON[enrollmentsPayload](t, wEnrollAfter)
	if len(enrAfter.Items) != 1 || enrAfter.Items[0].Status != "cancelled" {
		t.Fatalf("expected cancelled enrollment after cancel, got %+v", enrAfter)
	}

	// 9. Corequisite & underfilled flows.
	if w := doJSONRequest(router, http.MethodPost, "/api/v1/registrations", fmt.Sprintf(`{"section_id":%d}`, secCoreqReqID), tokB); w.Code != http.StatusOK {
		t.Fatalf("register corequisite required course status = %d, want 200 (%s)", w.Code, w.Body.String())
	}
	if w := doJSONRequest(router, http.MethodPost, "/api/v1/registrations", fmt.Sprintf(`{"section_id":%d}`, secCoreqDepID), tokB); w.Code != http.StatusOK {
		t.Fatalf("register corequisite dependent course status = %d, want 200 (%s)", w.Code, w.Body.String())
	}

	underfilledPath := fmt.Sprintf("/api/v1/registrar/underfilled-sections?semester_id=%d", semID)
	if w := doJSONRequest(router, http.MethodGet, underfilledPath, "", tokA); w.Code != http.StatusForbidden {
		t.Fatalf("student underfilled-sections status = %d, want 403", w.Code)
	}
	wUnder := doJSONRequest(router, http.MethodGet, underfilledPath, "", tokStaff)
	if wUnder.Code != http.StatusOK {
		t.Fatalf("registrar underfilled-sections status = %d, want 200 (%s)", wUnder.Code, wUnder.Body.String())
	}
	type underfilledPayload struct {
		Items []struct {
			SectionID    int64 `json:"section_id"`
			ActiveCount  int32 `json:"active_count"`
			Underfilled  bool  `json:"underfilled"`
			MissingCount int32 `json:"missing_count"`
		} `json:"items"`
	}
	underList := decodeJSON[underfilledPayload](t, wUnder)
	foundCoreqUnderfilled := false
	for _, item := range underList.Items {
		if item.SectionID == secCoreqReqID {
			foundCoreqUnderfilled = true
			if !item.Underfilled || item.ActiveCount != 1 || item.MissingCount != 4 {
				t.Fatalf("unexpected underfilled entry for secCoreqReq: %+v", item)
			}
		}
	}
	if !foundCoreqUnderfilled {
		t.Fatalf("secCoreqReq (%d) not found in underfilled list: %+v", secCoreqReqID, underList)
	}

	cancelSecBody := fmt.Sprintf(`{"section_id":%d,"reason":"Khong du si so toi thieu"}`, secCoreqReqID)
	if w := doJSONRequest(router, http.MethodPost, "/api/v1/registrar/cancel-section", cancelSecBody, tokA); w.Code != http.StatusForbidden {
		t.Fatalf("student cancel-section status = %d, want 403", w.Code)
	}
	wCancelSec := doJSONRequest(router, http.MethodPost, "/api/v1/registrar/cancel-section", cancelSecBody, tokStaff)
	if wCancelSec.Code != http.StatusOK {
		t.Fatalf("registrar cancel-section status = %d, want 200 (%s)", wCancelSec.Code, wCancelSec.Body.String())
	}
	var cancelSecResp struct {
		Affected int32 `json:"affected"`
	}
	cancelSecResp = decodeJSON[struct {
		Affected int32 `json:"affected"`
	}](t, wCancelSec)
	if cancelSecResp.Affected != 1 {
		t.Fatalf("cancel-section affected = %d, want 1", cancelSecResp.Affected)
	}

	reviewsPath := fmt.Sprintf("/api/v1/registrar/corequisite-reviews?semester_id=%d", semID)
	if w := doJSONRequest(router, http.MethodGet, reviewsPath, "", tokA); w.Code != http.StatusForbidden {
		t.Fatalf("student corequisite-reviews status = %d, want 403", w.Code)
	}
	wReviews := doJSONRequest(router, http.MethodGet, reviewsPath, "", tokStaff)
	if wReviews.Code != http.StatusOK {
		t.Fatalf("registrar corequisite-reviews status = %d, want 200 (%s)", wReviews.Code, wReviews.Body.String())
	}
	type coreqReviewsPayload struct {
		Items []struct {
			SectionID           int64   `json:"section_id"`
			CancelledSectionIDs []int64 `json:"cancelled_section_ids"`
			MissingRequirement  string  `json:"missing_requirement"`
		} `json:"items"`
	}
	reviews := decodeJSON[coreqReviewsPayload](t, wReviews)
	if len(reviews.Items) != 1 ||
		reviews.Items[0].SectionID != secCoreqDepID ||
		!slices.Equal(reviews.Items[0].CancelledSectionIDs, []int64{secCoreqReqID}) ||
		strings.TrimSpace(reviews.Items[0].MissingRequirement) == "" {
		t.Fatalf("unexpected corequisite reviews: %+v", reviews)
	}

	// 10. PUT /api/v1/admin/users/:id/roles/:role.
	rolePath := fmt.Sprintf("/api/v1/admin/users/%d/roles/registrar", uidA)
	if w := doJSONRequest(router, http.MethodPut, rolePath, `{"enabled":true}`, tokA); w.Code != http.StatusForbidden {
		t.Fatalf("student set-role status = %d, want 403", w.Code)
	}
	if w := doJSONRequest(router, http.MethodPut, rolePath, `{"enabled":true}`, tokStaff); w.Code != http.StatusForbidden {
		t.Fatalf("registrar set-role status = %d, want 403", w.Code)
	}
	if w := doJSONRequest(router, http.MethodPut, "/api/v1/admin/users/999999/roles/registrar", `{"enabled":true}`, tokAdmin); w.Code != http.StatusNotFound {
		t.Fatalf("set-role non-existent user status = %d, want 404 (%s)", w.Code, w.Body.String())
	}
	if w := doJSONRequest(router, http.MethodPut, fmt.Sprintf("/api/v1/admin/users/%d/roles/nonexistent_role", uidA), `{"enabled":true}`, tokAdmin); w.Code != http.StatusNotFound {
		t.Fatalf("set-role non-existent role status = %d, want 404 (%s)", w.Code, w.Body.String())
	}
	if w := doJSONRequest(router, http.MethodPut, rolePath, `{"enabled":true}`, tokAdmin); w.Code != http.StatusNoContent {
		t.Fatalf("admin enable role status = %d, want 204 (%s)", w.Code, w.Body.String())
	}
	if w := doJSONRequest(router, http.MethodGet, underfilledPath, "", tokA); w.Code != http.StatusOK {
		t.Fatalf("IT-A after granted registrar role status = %d, want 200", w.Code)
	}
	if w := doJSONRequest(router, http.MethodPut, rolePath, `{"enabled":false}`, tokAdmin); w.Code != http.StatusNoContent {
		t.Fatalf("admin disable role status = %d, want 204 (%s)", w.Code, w.Body.String())
	}
	if w := doJSONRequest(router, http.MethodGet, underfilledPath, "", tokA); w.Code != http.StatusForbidden {
		t.Fatalf("IT-A after revoked registrar role status = %d, want 403", w.Code)
	}

	// 11. Deactivation invalidates active session; logout revokes token; zero count mismatches.
	if _, err := ownerPool.Exec(ctx, `UPDATE iam.users SET is_active = false WHERE id = $1`, uidA); err != nil {
		t.Fatalf("deactivate IT-A: %v", err)
	}
	if w := doJSONRequest(router, http.MethodPost, "/api/v1/registrations", regBodyLab1, tokA); w.Code != http.StatusUnauthorized {
		t.Fatalf("deactivated user registration status = %d, want 401", w.Code)
	}
	if w := doJSONRequest(router, http.MethodGet, fmt.Sprintf("/api/v1/enrollments?semester_id=%d", semID), "", tokA); w.Code != http.StatusUnauthorized {
		t.Fatalf("deactivated user enrollments status = %d, want 401", w.Code)
	}

	if w := doJSONRequest(router, http.MethodPost, "/api/v1/logout", "", tokB); w.Code != http.StatusNoContent {
		t.Fatalf("logout status = %d, want 204", w.Code)
	}
	if w := doJSONRequest(router, http.MethodPost, "/api/v1/registrations", regBodyLab1, tokB); w.Code != http.StatusUnauthorized {
		t.Fatalf("logged-out token status = %d, want 401", w.Code)
	}

	// Verify httpx.ErrorResponse contract on a 401 response.
	errResp := decodeJSON[httpx.ErrorResponse](t, doJSONRequest(router, http.MethodGet, fmt.Sprintf("/api/v1/enrollments?semester_id=%d", semID), "", tokB))
	if errResp.Code != "unauthorized" {
		t.Fatalf("unexpected error response: %+v", errResp)
	}

	var mismatches int
	if err := ownerPool.QueryRow(ctx, `SELECT count(*) FROM audit.enrollment_count_mismatches`).Scan(&mismatches); err != nil || mismatches != 0 {
		t.Fatalf("enrollment count mismatches = %d, err = %v", mismatches, err)
	}
}
