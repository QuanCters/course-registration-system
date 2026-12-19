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
	"slices"
	"strings"
	"testing"
	"time"

	"course-registration-system/internal/config"
	"course-registration-system/internal/database"
	"course-registration-system/internal/handler"
	"course-registration-system/internal/httpx"
	"course-registration-system/internal/service"

	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

const (
	defaultIntegrationOwnerDSN = "postgres://reg_owner:reg_owner@localhost:5432/course_registration_test?sslmode=disable"
	defaultIntegrationAPIDSN   = "postgres://reg_app:reg_app@localhost:5432/course_registration_test?sslmode=disable"
	defaultIntegrationAuthDSN  = "postgres://reg_auth:reg_auth@localhost:5432/course_registration_test?sslmode=disable"
)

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

	ownerPool := openTestPool(ctx, t, resolveTestDSN(t, "TEST_OWNER_DSN", defaultIntegrationOwnerDSN), 2)
	appPool := openTestPool(ctx, t, resolveTestDSN(t, "TEST_API_DSN", defaultIntegrationAPIDSN), 4)
	authPool := openTestPool(ctx, t, resolveTestDSN(t, "TEST_AUTH_DSN", defaultIntegrationAuthDSN), 2)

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

	gin.SetMode(gin.TestMode)
	router := NewHandler(appStore, authStore, Options{
		Logger:              slog.New(slog.NewTextHandler(io.Discard, nil)),
		MaxPasswordHashes:   4,
		LoginRateLimitRPS:   0,
		LoginRateLimitBurst: 0,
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
			       SELECT count(*) = 18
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
	pwdHash, err := service.PasswordHash(pwd)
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
		resp := decodeJSON[handler.LoginResponse](t, w)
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
		opts := decodeJSON[handler.ClassOptionsResponse](t, w)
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
	type cancelSectionPayload struct {
		Affected int32 `json:"affected"`
	}
	cancelSecResp := decodeJSON[cancelSectionPayload](t, wCancelSec)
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

func TestMilestone1AdminDiscoveryAndTrustedProxyIntegration(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	env := setupRuleEnv(ctx, t, 8, 4)

	var stu1ID, stu2ID, semID, offLTTHID, offPctID, secLTTHID, lab1ID, lab2ID, secLTFullID, secLTOpenID int64
	if err := env.ownerPool.QueryRow(ctx, `
		WITH f AS (INSERT INTO academic.faculties(code, name) VALUES ('M1F', 'CNTT') RETURNING id),
		     m AS (INSERT INTO academic.majors(faculty_id, code, name) SELECT id, 'M1M', 'KTPM' FROM f RETURNING id),
		     k AS (INSERT INTO academic.cohorts(code, admission_year) VALUES ('K25', 2025) RETURNING id),
		     s1 AS (INSERT INTO academic.students(student_code, full_name, cohort_id, major_id) SELECT 'SV001', 'Nguyễn Minh An', k.id, m.id FROM k, m RETURNING id),
		     s2 AS (INSERT INTO academic.students(student_code, full_name, cohort_id, major_id) SELECT 'SV002', 'Trần Thảo Vy', k.id, m.id FROM k, m RETURNING id),
		     sem AS (INSERT INTO scheduling.semesters(code, default_max_credits) VALUES ('DEV-251', 21) RETURNING id),
		     c1 AS (INSERT INTO catalog.courses(code, name, credits, is_common) VALUES ('CS101', 'Cấu trúc dữ liệu', 4, true) RETURNING id),
		     c2 AS (INSERT INTO catalog.courses(code, name, credits, is_common) VALUES ('PCT100%', 'Môn 100%_test', 3, true) RETURNING id),
		     o1 AS (INSERT INTO scheduling.course_offerings(course_id, semester_id) SELECT c1.id, sem.id FROM c1, sem RETURNING id),
		     o2 AS (INSERT INTO scheduling.course_offerings(course_id, semester_id) SELECT c2.id, sem.id FROM c2, sem RETURNING id),
		     sec1 AS (INSERT INTO scheduling.sections(offering_id, code, capacity, has_lab) SELECT id, 'L01', 2, true FROM o1 RETURNING id),
		     l1 AS (INSERT INTO scheduling.lab_sections(section_id, code, capacity) SELECT id, 'TH1', 1 FROM sec1 RETURNING id),
		     l2 AS (INSERT INTO scheduling.lab_sections(section_id, code, capacity) SELECT id, 'TH2', 2 FROM sec1 RETURNING id),
		     sec2f AS (INSERT INTO scheduling.sections(offering_id, code, capacity, has_lab) SELECT id, 'L01', 1, false FROM o2 RETURNING id),
		     sec2o AS (INSERT INTO scheduling.sections(offering_id, code, capacity, has_lab) SELECT id, 'L02', 5, false FROM o2 RETURNING id)
		SELECT
			(SELECT id FROM s1), (SELECT id FROM s2), (SELECT id FROM sem),
			(SELECT id FROM o1), (SELECT id FROM o2), (SELECT id FROM sec1),
			(SELECT id FROM l1), (SELECT id FROM l2), (SELECT id FROM sec2f), (SELECT id FROM sec2o)
	`).Scan(&stu1ID, &stu2ID, &semID, &offLTTHID, &offPctID, &secLTTHID, &lab1ID, &lab2ID, &secLTFullID, &secLTOpenID); err != nil {
		t.Fatalf("seed M1 integration fixture: %v", err)
	}
	if _, err := env.ownerPool.Exec(ctx, `
		UPDATE registration.registration_periods
		SET opens_at = now() - interval '1 hour', closes_at = now() + interval '1 hour'
		WHERE semester_id = $1 AND phase = 'official'
	`, semID); err != nil {
		t.Fatalf("open official window: %v", err)
	}

	_, adminTok := env.createUserAndLogin(ctx, t, "m1_admin", nil, "admin")

	// 1. Admin creates user, tests conflict, links & unlinks student, verifies auth_version invalidation.
	w := doJSONRequest(env.router, http.MethodPost, "/api/v1/admin/users", fmt.Sprintf(`{"username":"m1_sv1","password":"Password123!","student_id":%d}`, stu1ID), adminTok)
	if w.Code != http.StatusCreated {
		t.Fatalf("create user status=%d body=%s", w.Code, w.Body.String())
	}
	createdUser := decodeJSON[struct {
		UserID    int64  `json:"user_id"`
		Username  string `json:"username"`
		StudentID *int64 `json:"student_id"`
	}](t, w)
	if createdUser.UserID <= 0 || createdUser.StudentID == nil || *createdUser.StudentID != stu1ID {
		t.Fatalf("unexpected created user: %+v", createdUser)
	}

	if w := doJSONRequest(env.router, http.MethodPost, "/api/v1/admin/users", `{"username":"M1_SV1","password":"Password123!"}`, adminTok); w.Code != http.StatusConflict {
		t.Fatalf("duplicate username status=%d, want 409", w.Code)
	}
	if w := doJSONRequest(env.router, http.MethodPut, fmt.Sprintf("/api/v1/admin/users/%d/roles/student", createdUser.UserID), `{"enabled":true}`, adminTok); w.Code != http.StatusNoContent {
		t.Fatalf("set student role status=%d, want 204", w.Code)
	}

	loginBody := `{"username":"m1_sv1","password":"Password123!"}`
	w = doJSONRequest(env.router, http.MethodPost, "/api/v1/login", loginBody, "")
	if w.Code != http.StatusOK {
		t.Fatalf("sv1 login status=%d body=%s", w.Code, w.Body.String())
	}
	sv1TokOld := decodeJSON[handler.LoginResponse](t, w).AccessToken

	// Link to stu2 bumps auth_version and invalidates old token -> 401.
	if w := doJSONRequest(env.router, http.MethodPut, fmt.Sprintf("/api/v1/admin/users/%d/student", createdUser.UserID), fmt.Sprintf(`{"student_id":%d}`, stu2ID), adminTok); w.Code != http.StatusNoContent {
		t.Fatalf("link student 2 status=%d, want 204", w.Code)
	}
	if w := doJSONRequest(env.router, http.MethodGet, "/api/v1/me", "", sv1TokOld); w.Code != http.StatusUnauthorized {
		t.Fatalf("old token after student link change status=%d, want 401", w.Code)
	}
	// Unlink and re-link stu1, then login fresh.
	if w := doJSONRequest(env.router, http.MethodDelete, fmt.Sprintf("/api/v1/admin/users/%d/student", createdUser.UserID), "", adminTok); w.Code != http.StatusNoContent {
		t.Fatalf("unlink student status=%d, want 204", w.Code)
	}
	if w := doJSONRequest(env.router, http.MethodPut, fmt.Sprintf("/api/v1/admin/users/%d/student", createdUser.UserID), fmt.Sprintf(`{"student_id":%d}`, stu1ID), adminTok); w.Code != http.StatusNoContent {
		t.Fatalf("relink student 1 status=%d, want 204", w.Code)
	}
	sv1Tok := decodeJSON[handler.LoginResponse](t, doJSONRequest(env.router, http.MethodPost, "/api/v1/login", loginBody, "")).AccessToken

	// 2. /me, /semesters, /offerings discovery endpoints.
	me := decodeJSON[struct {
		UserID      int64    `json:"user_id"`
		StudentID   *int64   `json:"student_id"`
		StudentCode *string  `json:"student_code"`
		Roles       []string `json:"roles"`
		Permissions []string `json:"permissions"`
	}](t, doJSONRequest(env.router, http.MethodGet, "/api/v1/me", "", sv1Tok))
	if me.StudentID == nil || *me.StudentID != stu1ID || me.StudentCode == nil || *me.StudentCode != "SV001" || !slices.Contains(me.Permissions, "catalog.read") {
		t.Fatalf("unexpected /me response: %+v", me)
	}

	sems := decodeJSON[struct {
		Items []struct {
			SemesterID   int64 `json:"semester_id"`
			ActivePeriod *struct {
				Phase       string `json:"phase"`
				CanRegister bool   `json:"can_register"`
				CanSwitch   bool   `json:"can_switch"`
				CanCancel   bool   `json:"can_cancel"`
			} `json:"active_period"`
			Periods []any `json:"periods"`
		} `json:"items"`
	}](t, doJSONRequest(env.router, http.MethodGet, "/api/v1/semesters", "", sv1Tok))
	if len(sems.Items) != 1 || sems.Items[0].ActivePeriod == nil || sems.Items[0].ActivePeriod.Phase != "official" || !sems.Items[0].ActivePeriod.CanRegister || len(sems.Items[0].Periods) != 3 {
		t.Fatalf("unexpected /semesters response: %+v", sems)
	}

	// Literal % and _ escaping + LT-TH available_seats non-double-count + out-of-range page total.
	type offeringsResp struct {
		Items []struct {
			OfferingID     int64  `json:"offering_id"`
			CourseCode     string `json:"course_code"`
			AvailableSeats int32  `json:"available_seats"`
		} `json:"items"`
		Total int64 `json:"total"`
	}
	pctOff := decodeJSON[offeringsResp](t, doJSONRequest(env.router, http.MethodGet, fmt.Sprintf("/api/v1/semesters/%d/offerings?q=100%%25_test", semID), "", sv1Tok))
	if pctOff.Total != 1 || len(pctOff.Items) != 1 || pctOff.Items[0].OfferingID != offPctID {
		t.Fatalf("unexpected escaped LIKE offerings response: %+v", pctOff)
	}
	ltthOff := decodeJSON[offeringsResp](t, doJSONRequest(env.router, http.MethodGet, fmt.Sprintf("/api/v1/semesters/%d/offerings?q=CS101", semID), "", sv1Tok))
	if len(ltthOff.Items) != 1 || ltthOff.Items[0].OfferingID != offLTTHID || ltthOff.Items[0].AvailableSeats != 2 {
		t.Fatalf("unexpected LT-TH offerings seat count: %+v", ltthOff)
	}
	emptyPage := decodeJSON[offeringsResp](t, doJSONRequest(env.router, http.MethodGet, fmt.Sprintf("/api/v1/semesters/%d/offerings?page=10&page_size=20", semID), "", sv1Tok))
	if len(emptyPage.Items) != 0 || emptyPage.Total != 2 {
		t.Fatalf("empty out-of-range page expected items=0 total=2, got %+v", emptyPage)
	}
	if w := doJSONRequest(env.router, http.MethodGet, "/api/v1/semesters/999999/offerings", "", sv1Tok); w.Code != http.StatusNotFound {
		t.Fatalf("unknown semester offerings status=%d, want 404", w.Code)
	}

	// 3. Detailed enrollments + switching edge cases (P1018, P1006, P1004, P1005, adjustment P1014).
	_, sv2Tok := env.createUserAndLogin(ctx, t, "m1_sv2", &stu2ID, "student")

	// sv2 takes the only seat in TH1 (cap=1) and the only seat in MATH/PCT L01 (cap=1).
	if w := doJSONRequest(env.router, http.MethodPost, "/api/v1/registrations", fmt.Sprintf(`{"section_id":%d,"lab_id":%d}`, secLTTHID, lab1ID), sv2Tok); w.Code != http.StatusOK {
		t.Fatalf("sv2 take TH1 status=%d body=%s", w.Code, w.Body.String())
	}
	if w := doJSONRequest(env.router, http.MethodPost, "/api/v1/registrations", fmt.Sprintf(`{"section_id":%d}`, secLTFullID), sv2Tok); w.Code != http.StatusOK {
		t.Fatalf("sv2 take L01 status=%d body=%s", w.Code, w.Body.String())
	}

	// sv1 registers TH2 and L02.
	recTH2 := decodeJSON[ruleReceipt](t, doJSONRequest(env.router, http.MethodPost, "/api/v1/registrations", fmt.Sprintf(`{"section_id":%d,"lab_id":%d}`, secLTTHID, lab2ID), sv1Tok))
	if !recTH2.Accepted || recTH2.EnrollmentID == nil {
		t.Fatalf("sv1 register TH2 failed: %+v", recTH2)
	}
	recL02 := decodeJSON[ruleReceipt](t, doJSONRequest(env.router, http.MethodPost, "/api/v1/registrations", fmt.Sprintf(`{"section_id":%d}`, secLTOpenID), sv1Tok))
	if !recL02.Accepted || recL02.EnrollmentID == nil {
		t.Fatalf("sv1 register L02 failed: %+v", recL02)
	}

	// Same-section lab switch without existing_id -> 409 P1018.
	w = doJSONRequest(env.router, http.MethodPost, "/api/v1/registrations", fmt.Sprintf(`{"section_id":%d,"lab_id":%d}`, secLTTHID, lab1ID), sv1Tok)
	if w.Code != http.StatusConflict || decodeJSON[httpx.ErrorResponse](t, w).Code != "P1018" {
		t.Fatalf("switch without existing_id expected 409 P1018, got %d %s", w.Code, w.Body.String())
	}

	// Switch TH2 -> full TH1 -> 409 P1006 receipt, keeping TH2 active.
	w = doJSONRequest(env.router, http.MethodPost, "/api/v1/registrations", fmt.Sprintf(`{"section_id":%d,"lab_id":%d,"existing_id":%d}`, secLTTHID, lab1ID, *recTH2.EnrollmentID), sv1Tok)
	if w.Code != http.StatusConflict || decodeJSON[ruleReceipt](t, w).ResultCode != "P1006" {
		t.Fatalf("switch to full TH1 expected 409 P1006, got %d %s", w.Code, w.Body.String())
	}

	// Identical switch TH2 -> TH2 -> 409 P1004.
	w = doJSONRequest(env.router, http.MethodPost, "/api/v1/registrations", fmt.Sprintf(`{"section_id":%d,"lab_id":%d,"existing_id":%d}`, secLTTHID, lab2ID, *recTH2.EnrollmentID), sv1Tok)
	if w.Code != http.StatusConflict || decodeJSON[ruleReceipt](t, w).ResultCode != "P1004" {
		t.Fatalf("identical switch expected 409 P1004, got %d %s", w.Code, w.Body.String())
	}

	// LT-only switch L02 -> full L01 -> 409 P1005.
	w = doJSONRequest(env.router, http.MethodPost, "/api/v1/registrations", fmt.Sprintf(`{"section_id":%d,"existing_id":%d}`, secLTFullID, *recL02.EnrollmentID), sv1Tok)
	if w.Code != http.StatusConflict || decodeJSON[ruleReceipt](t, w).ResultCode != "P1005" {
		t.Fatalf("switch to full L01 expected 409 P1005, got %d %s", w.Code, w.Body.String())
	}

	// Verify /enrollments/details preserves course/section/lab codes for TH2 and L02.
	details := decodeJSON[struct {
		Items []struct {
			EnrollmentID int64   `json:"enrollment_id"`
			CourseCode   string  `json:"course_code"`
			SectionCode  string  `json:"section_code"`
			LabCode      *string `json:"lab_code"`
			Status       string  `json:"status"`
		} `json:"items"`
	}](t, doJSONRequest(env.router, http.MethodGet, fmt.Sprintf("/api/v1/enrollments/details?semester_id=%d", semID), "", sv1Tok))
	if len(details.Items) != 2 || details.Items[0].CourseCode != "CS101" || details.Items[0].LabCode == nil || *details.Items[0].LabCode != "TH2" || details.Items[1].LabCode != nil {
		t.Fatalf("unexpected /enrollments/details response: %+v", details)
	}

	// Move to adjustment phase: switch allowed (when seats available), new register rejected P1014.
	if _, err := env.ownerPool.Exec(ctx, `
		UPDATE registration.registration_periods
		SET opens_at = now() - interval '2 hours', closes_at = now() - interval '1 hour'
		WHERE semester_id = $1 AND phase = 'official'
	`, semID); err != nil {
		t.Fatalf("close official phase: %v", err)
	}
	if _, err := env.ownerPool.Exec(ctx, `
		UPDATE registration.registration_periods
		SET opens_at = now() - interval '10 minutes', closes_at = now() + interval '1 hour'
		WHERE semester_id = $1 AND phase = 'adjustment'
	`, semID); err != nil {
		t.Fatalf("switch to adjustment phase: %v", err)
	}
	if w := doJSONRequest(env.router, http.MethodPost, "/api/v1/registrations/cancel", fmt.Sprintf(`{"enrollment_id":%d}`, *recL02.EnrollmentID), sv1Tok); w.Code != http.StatusNoContent {
		t.Fatalf("cancel in adjustment status=%d body=%s", w.Code, w.Body.String())
	}
	w = doJSONRequest(env.router, http.MethodPost, "/api/v1/registrations", fmt.Sprintf(`{"section_id":%d}`, secLTOpenID), sv1Tok)
	if w.Code != http.StatusConflict || decodeJSON[ruleReceipt](t, w).ResultCode != "P1014" {
		t.Fatalf("register in adjustment expected 409 P1014, got %d %s", w.Code, w.Body.String())
	}

	// 4. Trusted proxy rate-limit split across 2 forwarded client IPs.
	proxyRouter := NewHandler(database.NewStore(env.appPool), database.NewStore(env.authPool), Options{
		Logger:              slog.New(slog.NewTextHandler(io.Discard, nil)),
		MaxPasswordHashes:   4,
		LoginRateLimitRPS:   0.001,
		LoginRateLimitBurst: 1,
		TrustedProxyCIDRs:   []string{"127.0.0.1/32"},
	})
	doProxyLogin := func(remoteAddr, xff string) int {
		req := httptest.NewRequest(http.MethodPost, "/api/v1/login", strings.NewReader(loginBody))
		req.Header.Set("Content-Type", "application/json")
		req.RemoteAddr = remoteAddr
		req.Header.Set("X-Forwarded-For", xff)
		rec := httptest.NewRecorder()
		proxyRouter.ServeHTTP(rec, req)
		return rec.Code
	}
	if code := doProxyLogin("127.0.0.1:41000", "198.51.100.10"); code != http.StatusOK {
		t.Fatalf("proxy login 1 code=%d, want 200", code)
	}
	if code := doProxyLogin("127.0.0.1:41000", "198.51.100.10"); code != http.StatusTooManyRequests {
		t.Fatalf("proxy login 1 repeat code=%d, want 429", code)
	}
	if code := doProxyLogin("127.0.0.1:41001", "198.51.100.20"); code != http.StatusOK {
		t.Fatalf("proxy login 2 (different XFF IP) code=%d, want 200", code)
	}

	// 5. M1.6 request_id idempotency, status lookup, cross-student isolation, and offerings pagination parity.
	if _, err := env.ownerPool.Exec(ctx, `
		UPDATE registration.registration_periods
		SET opens_at = NULL, closes_at = NULL
		WHERE semester_id = $1 AND phase = 'adjustment'
	`, semID); err != nil {
		t.Fatalf("clear adjustment phase: %v", err)
	}
	if _, err := env.ownerPool.Exec(ctx, `
		UPDATE registration.registration_periods
		SET opens_at = now() - interval '10 minutes', closes_at = now() + interval '1 hour'
		WHERE semester_id = $1 AND phase = 'supplementary'
	`, semID); err != nil {
		t.Fatalf("open supplementary phase: %v", err)
	}

	const reqRegID = "12345678-1234-4234-8234-1234567890ab"
	const reqCancelID = "22345678-1234-4234-8234-1234567890ab"
	const reqRejectID = "32345678-1234-4234-8234-1234567890ab"

	w = doJSONRequest(env.router, http.MethodGet, "/api/v1/registrations/requests/"+reqRegID, "", sv1Tok)
	if w.Code != http.StatusOK || strings.Contains(w.Body.String(), `"found":true`) {
		t.Fatalf("absent request status expected found=false, got %d %s", w.Code, w.Body.String())
	}

	regPayload := fmt.Sprintf(`{"section_id":%d,"request_id":%q}`, secLTOpenID, reqRegID)
	w = doJSONRequest(env.router, http.MethodPost, "/api/v1/registrations", regPayload, sv1Tok)
	firstReg := decodeJSON[ruleReceipt](t, w)
	if w.Code != http.StatusOK || !firstReg.Accepted || firstReg.EnrollmentID == nil {
		t.Fatalf("first request_id registration failed: %d %s", w.Code, w.Body.String())
	}
	w = doJSONRequest(env.router, http.MethodPost, "/api/v1/registrations", regPayload, sv1Tok)
	replayReg := decodeJSON[ruleReceipt](t, w)
	if w.Code != http.StatusOK || replayReg.TurnNo != firstReg.TurnNo || *replayReg.EnrollmentID != *firstReg.EnrollmentID {
		t.Fatalf("replayed request_id registration mismatch: first=%+v replay=%+v", firstReg, replayReg)
	}

	w = doJSONRequest(env.router, http.MethodGet, "/api/v1/registrations/requests/"+reqRegID, "", sv1Tok)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"found":true`) || !strings.Contains(w.Body.String(), fmt.Sprintf(`"turn_no":%d`, firstReg.TurnNo)) {
		t.Fatalf("request status lookup mismatch: %d %s", w.Code, w.Body.String())
	}

	// Cross-student isolation: another student cannot read sv1's request_id.
	var otherStuID int64
	if err := env.ownerPool.QueryRow(ctx, `
		INSERT INTO academic.students(student_code, full_name, cohort_id, major_id)
		SELECT 'SV_OTHER', 'Sinh viên khác', k.id, m.id
		FROM academic.cohorts k, academic.majors m
		WHERE k.code = 'K25' AND m.code = 'M1M'
		RETURNING id
	`).Scan(&otherStuID); err != nil {
		t.Fatalf("insert second student: %v", err)
	}
	_, otherTok := env.createUserAndLogin(ctx, t, "sv_other", &otherStuID, "student")
	w = doJSONRequest(env.router, http.MethodGet, "/api/v1/registrations/requests/"+reqRegID, "", otherTok)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"found":false`) {
		t.Fatalf("other student must see found=false, got %d %s", w.Code, w.Body.String())
	}

	// Cancel with request_id + lookup + rejected double-cancel persistence + payload mismatch 409 + pre-receipt P1018/P1020 persistence.
	cancelPayload := fmt.Sprintf(`{"enrollment_id":%d,"request_id":%q}`, *firstReg.EnrollmentID, reqCancelID)
	if w := doJSONRequest(env.router, http.MethodPost, "/api/v1/registrations/cancel", cancelPayload, sv1Tok); w.Code != http.StatusNoContent {
		t.Fatalf("cancel with request_id status=%d %s", w.Code, w.Body.String())
	}
	// Replaying identical cancel request_id returns 204 idempotently; reusing with different enrollment_id returns 409 P1024.
	if w := doJSONRequest(env.router, http.MethodPost, "/api/v1/registrations/cancel", cancelPayload, sv1Tok); w.Code != http.StatusNoContent {
		t.Fatalf("replay cancel with same payload status=%d %s", w.Code, w.Body.String())
	}
	if w := doJSONRequest(env.router, http.MethodPost, "/api/v1/registrations/cancel", fmt.Sprintf(`{"enrollment_id":%d,"request_id":%q}`, *firstReg.EnrollmentID+1, reqCancelID), sv1Tok); w.Code != http.StatusConflict || decodeJSON[httpx.ErrorResponse](t, w).Code != "P1024" {
		t.Fatalf("mismatch cancel request_id expected 409 P1024, got %d %s", w.Code, w.Body.String())
	}
	w = doJSONRequest(env.router, http.MethodGet, "/api/v1/registrations/requests/"+reqCancelID, "", sv1Tok)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"operation":"cancel"`) || !strings.Contains(w.Body.String(), `"http_status":204`) {
		t.Fatalf("cancel request status lookup mismatch: %d %s", w.Code, w.Body.String())
	}

	// Reusing register request_id with different section_id/lab_id returns 409 P1024.
	if w := doJSONRequest(env.router, http.MethodPost, "/api/v1/registrations", fmt.Sprintf(`{"section_id":%d,"request_id":%q}`, secLTFullID, reqRegID), sv1Tok); w.Code != http.StatusConflict || decodeJSON[httpx.ErrorResponse](t, w).Code != "P1024" {
		t.Fatalf("mismatch register request_id expected 409 P1024, got %d %s", w.Code, w.Body.String())
	}

	// Double-cancelling an already-cancelled enrollment persists rejected outcome for recovery.
	const reqCancelRejectID = "42345678-1234-4234-8234-1234567890ab"
	if w := doJSONRequest(env.router, http.MethodPost, "/api/v1/registrations/cancel", fmt.Sprintf(`{"enrollment_id":%d,"request_id":%q}`, *firstReg.EnrollmentID, reqCancelRejectID), sv1Tok); w.Code != http.StatusConflict || decodeJSON[httpx.ErrorResponse](t, w).Code != "P1018" {
		t.Fatalf("double cancel expected 409 P1018, got %d %s", w.Code, w.Body.String())
	}
	w = doJSONRequest(env.router, http.MethodGet, "/api/v1/registrations/requests/"+reqCancelRejectID, "", sv1Tok)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"status":"rejected"`) || !strings.Contains(w.Body.String(), `"code":"P1018"`) {
		t.Fatalf("rejected cancel lookup mismatch: %d %s", w.Code, w.Body.String())
	}

	// Pre-receipt P1018 (switch lab missing existing_id) and P1020 (missing section) persist rejected outcomes.
	const reqPreP1018ID = "52345678-1234-4234-8234-1234567890ab"
	const reqPreP1020ID = "62345678-1234-4234-8234-1234567890ab"
	if w := doJSONRequest(env.router, http.MethodPost, "/api/v1/registrations", fmt.Sprintf(`{"section_id":%d,"lab_id":%d,"request_id":%q}`, secLTTHID, lab1ID, reqPreP1018ID), sv1Tok); w.Code != http.StatusConflict || decodeJSON[httpx.ErrorResponse](t, w).Code != "P1018" {
		t.Fatalf("pre-receipt switch without existing_id expected 409 P1018, got %d %s", w.Code, w.Body.String())
	}
	w = doJSONRequest(env.router, http.MethodGet, "/api/v1/registrations/requests/"+reqPreP1018ID, "", sv1Tok)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"status":"rejected"`) || !strings.Contains(w.Body.String(), `"code":"P1018"`) {
		t.Fatalf("pre-receipt P1018 lookup mismatch: %d %s", w.Code, w.Body.String())
	}
	if w := doJSONRequest(env.router, http.MethodPost, "/api/v1/registrations", fmt.Sprintf(`{"section_id":9999999,"request_id":%q}`, reqPreP1020ID), sv1Tok); w.Code != http.StatusConflict || decodeJSON[httpx.ErrorResponse](t, w).Code != "P1020" {
		t.Fatalf("pre-receipt P1020 expected 409 P1020, got %d %s", w.Code, w.Body.String())
	}
	w = doJSONRequest(env.router, http.MethodGet, "/api/v1/registrations/requests/"+reqPreP1020ID, "", sv1Tok)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"status":"rejected"`) || !strings.Contains(w.Body.String(), `"code":"P1020"`) {
		t.Fatalf("pre-receipt P1020 lookup mismatch: %d %s", w.Code, w.Body.String())
	}

	// Rejected switch with existing_id & request_id persists P1006, replays idempotently, and detects existing_id mismatch (P1024).
	const reqSwitchRejectID = "72345678-1234-4234-8234-1234567890ab"
	switchRejectPayload := fmt.Sprintf(`{"section_id":%d,"lab_id":%d,"existing_id":%d,"request_id":%q}`, secLTTHID, lab1ID, *recTH2.EnrollmentID, reqSwitchRejectID)
	w = doJSONRequest(env.router, http.MethodPost, "/api/v1/registrations", switchRejectPayload, sv1Tok)
	if w.Code != http.StatusConflict || decodeJSON[ruleReceipt](t, w).ResultCode != "P1006" {
		t.Fatalf("switch with request_id expected 409 P1006, got %d %s", w.Code, w.Body.String())
	}
	w = doJSONRequest(env.router, http.MethodPost, "/api/v1/registrations", switchRejectPayload, sv1Tok)
	if w.Code != http.StatusConflict || decodeJSON[ruleReceipt](t, w).ResultCode != "P1006" {
		t.Fatalf("replay switch with request_id expected 409 P1006, got %d %s", w.Code, w.Body.String())
	}
	w = doJSONRequest(env.router, http.MethodPost, "/api/v1/registrations", fmt.Sprintf(`{"section_id":%d,"lab_id":%d,"existing_id":%d,"request_id":%q}`, secLTTHID, lab1ID, *recTH2.EnrollmentID+1, reqSwitchRejectID), sv1Tok)
	if w.Code != http.StatusConflict || decodeJSON[httpx.ErrorResponse](t, w).Code != "P1024" {
		t.Fatalf("mismatch switch existing_id expected 409 P1024, got %d %s", w.Code, w.Body.String())
	}

	w = doJSONRequest(env.router, http.MethodPost, "/api/v1/registrations", fmt.Sprintf(`{"section_id":%d,"request_id":%q}`, secLTFullID, reqRejectID), sv1Tok)
	if w.Code != http.StatusConflict {
		t.Fatalf("expected 409 P1005, got %d %s", w.Code, w.Body.String())
	}
	w = doJSONRequest(env.router, http.MethodGet, "/api/v1/registrations/requests/"+reqRejectID, "", sv1Tok)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"status":"rejected"`) || !strings.Contains(w.Body.String(), `"result_code":"P1005"`) {
		t.Fatalf("rejected request status lookup mismatch: %d %s", w.Code, w.Body.String())
	}

	// Offerings pagination: page 1, page 2, and out-of-range page 99 return accurate total and valid items.
	for _, p := range []int{1, 2, 99} {
		w = doJSONRequest(env.router, http.MethodGet, fmt.Sprintf("/api/v1/semesters/%d/offerings?page=%d&page_size=1", semID, p), "", sv1Tok)
		if w.Code != http.StatusOK {
			t.Fatalf("offerings page=%d status=%d body=%s", p, w.Code, w.Body.String())
		}
		var pageResp struct {
			Items []json.RawMessage `json:"items"`
			Total int64             `json:"total"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &pageResp); err != nil {
			t.Fatal(err)
		}
		if pageResp.Total != 2 {
			t.Fatalf("offerings page=%d total=%d, want 2", p, pageResp.Total)
		}
		if p == 99 && len(pageResp.Items) != 0 {
			t.Fatalf("offerings out-of-range page items=%d, want 0", len(pageResp.Items))
		}
	}

	env.assertZeroMismatches(ctx, t)

	// 6. Verify config default timeout (23s) and Options.RegistrationWriteTimeout deadline enforcement against real PostgreSQL lock.
	cfg, err := config.Load()
	if err != nil {
		t.Fatalf("config.Load: %v", err)
	}
	if cfg.RegistrationWriteTimeout != 23*time.Second || cfg.HTTPWriteTimeout != 25*time.Second {
		t.Fatalf("unexpected default write timeouts: reg=%v http=%v", cfg.RegistrationWriteTimeout, cfg.HTTPWriteTimeout)
	}

	shortRouter := NewHandler(database.NewStore(env.appPool), database.NewStore(env.authPool), Options{
		Logger:                   slog.New(slog.NewTextHandler(io.Discard, nil)),
		MaxPasswordHashes:        4,
		LoginRateLimitRPS:        0,
		LoginRateLimitBurst:      0,
		RegistrationWriteTimeout: 120 * time.Millisecond,
	})
	lockTx, err := env.ownerPool.Begin(ctx)
	if err != nil {
		t.Fatalf("begin lock tx: %v", err)
	}
	defer func() { _ = lockTx.Rollback(ctx) }()
	if _, err := lockTx.Exec(ctx, `SELECT id FROM scheduling.sections WHERE id = $1 FOR UPDATE`, secLTOpenID); err != nil {
		t.Fatalf("lock section row: %v", err)
	}
	const reqTimeoutID = "82345678-1234-4234-8234-1234567890ab"
	startWait := time.Now()
	w = doJSONRequest(shortRouter, http.MethodPost, "/api/v1/registrations", fmt.Sprintf(`{"section_id":%d,"request_id":%q}`, secLTOpenID, reqTimeoutID), sv1Tok)
	elapsed := time.Since(startWait)
	if w.Code != http.StatusGatewayTimeout || decodeJSON[httpx.ErrorResponse](t, w).Code != "gateway_timeout" {
		t.Fatalf("expected 504 gateway_timeout under lock, got %d %s", w.Code, w.Body.String())
	}
	if elapsed > 2*time.Second {
		t.Fatalf("expected 120ms registration timeout, took %v", elapsed)
	}
	_ = lockTx.Rollback(ctx)
}
