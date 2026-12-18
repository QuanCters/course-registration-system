//go:build integration

package server

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"testing"
	"time"

	"course-registration-system/internal/database"
	"course-registration-system/internal/handler"
	"course-registration-system/internal/httpx"
	"course-registration-system/internal/service"

	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5/pgxpool"
)

type ruleReceipt struct {
	TurnNo       int64  `json:"turn_no"`
	Accepted     bool   `json:"accepted"`
	ResultCode   string `json:"result_code"`
	Detail       string `json:"detail"`
	EnrollmentID *int64 `json:"enrollment_id"`
	PolicyCode   string `json:"policy_code"`
}

type ruleEnv struct {
	ownerPool *pgxpool.Pool
	appPool   *pgxpool.Pool
	authPool  *pgxpool.Pool
	router    *gin.Engine
	pwd       string
	pwdHash   string
}

func setupRuleEnv(ctx context.Context, t *testing.T, appMaxConns int32, maxPasswordHashes int) *ruleEnv {
	t.Helper()

	ownerPool := openTestPool(ctx, t, resolveTestDSN(t, "TEST_OWNER_DSN", defaultIntegrationOwnerDSN), 2)
	appPool := openTestPool(ctx, t, resolveTestDSN(t, "TEST_API_DSN", defaultIntegrationAPIDSN), appMaxConns)
	authPool := openTestPool(ctx, t, resolveTestDSN(t, "TEST_AUTH_DSN", defaultIntegrationAuthDSN), 4)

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
		t.Fatal("refusing to run destructive integration tests against a benchmark-seeded database")
	}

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

	passBytes := make([]byte, 24)
	if _, err := rand.Read(passBytes); err != nil {
		t.Fatal(err)
	}
	pwd := base64.RawURLEncoding.EncodeToString(passBytes)
	pwdHash, err := service.PasswordHash(pwd)
	if err != nil {
		t.Fatalf("hash test password: %v", err)
	}

	gin.SetMode(gin.TestMode)
	r := NewHandler(database.NewStore(appPool), database.NewStore(authPool), Options{
		Logger:              slog.New(slog.NewTextHandler(io.Discard, nil)),
		MaxPasswordHashes:   maxPasswordHashes,
		LoginRateLimitRPS:   0,
		LoginRateLimitBurst: 0,
	})

	return &ruleEnv{
		ownerPool: ownerPool,
		appPool:   appPool,
		authPool:  authPool,
		router:    r,
		pwd:       pwd,
		pwdHash:   pwdHash,
	}
}

func (e *ruleEnv) createUserAndLogin(ctx context.Context, t *testing.T, username string, studentID *int64, role string) (int64, string) {
	t.Helper()
	var uid int64
	if err := e.ownerPool.QueryRow(ctx, `
		INSERT INTO iam.users(username, password_hash, student_id)
		VALUES ($1, $2, $3)
		RETURNING id
	`, username, e.pwdHash, studentID).Scan(&uid); err != nil {
		t.Fatalf("insert user %s: %v", username, err)
	}
	if role != "" {
		if _, err := e.ownerPool.Exec(ctx, `INSERT INTO iam.user_roles(user_id, role_code) VALUES ($1, $2)`, uid, role); err != nil {
			t.Fatalf("assign role %s to %s: %v", role, username, err)
		}
	}
	w := doJSONRequest(e.router, http.MethodPost, "/api/v1/login", fmt.Sprintf(`{"username":%q,"password":%q}`, username, e.pwd), "")
	if w.Code != http.StatusOK {
		t.Fatalf("login %s status = %d, want 200 (%s)", username, w.Code, w.Body.String())
	}
	return uid, decodeJSON[handler.LoginResponse](t, w).AccessToken
}

func (e *ruleEnv) assertZeroMismatches(ctx context.Context, t *testing.T) {
	t.Helper()
	var mismatches int
	if err := e.ownerPool.QueryRow(ctx, `SELECT count(*) FROM audit.enrollment_count_mismatches`).Scan(&mismatches); err != nil {
		t.Fatalf("query enrollment_count_mismatches: %v", err)
	}
	if mismatches != 0 {
		t.Fatalf("enrollment_count_mismatches = %d, want 0", mismatches)
	}
}

func TestAuthAndSessionRulesIntegration(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	env := setupRuleEnv(ctx, t, 4, 4)

	var stuID, semID, offID, secID int64
	if err := env.ownerPool.QueryRow(ctx, `
		WITH f AS (INSERT INTO academic.faculties(code, name) VALUES ('AF', 'Faculty') RETURNING id),
		     m AS (INSERT INTO academic.majors(faculty_id, code, name) SELECT id, 'AM', 'Major' FROM f RETURNING id),
		     k AS (INSERT INTO academic.cohorts(code, admission_year) VALUES ('AK', 2025) RETURNING id),
		     s AS (INSERT INTO academic.students(student_code, full_name, major_id, cohort_id) SELECT 'A1', 'Student A', m.id, k.id FROM m, k RETURNING id),
		     sem AS (INSERT INTO scheduling.semesters(code, default_max_credits) VALUES ('A-251', 21) RETURNING id),
		     c AS (INSERT INTO catalog.courses(code, name, credits, is_common) VALUES ('AC1', 'Course 1', 3, true) RETURNING id),
		     o AS (INSERT INTO scheduling.course_offerings(course_id, semester_id) SELECT c.id, sem.id FROM c, sem RETURNING id),
		     sec AS (INSERT INTO scheduling.sections(offering_id, code, capacity) SELECT id, '01', 10 FROM o RETURNING id)
		SELECT (SELECT id FROM s), (SELECT id FROM sem), (SELECT id FROM o), (SELECT id FROM sec)
	`).Scan(&stuID, &semID, &offID, &secID); err != nil {
		t.Fatalf("seed auth fixture: %v", err)
	}
	if _, err := env.ownerPool.Exec(ctx, `
		UPDATE registration.registration_periods
		SET opens_at = now() - interval '1 hour', closes_at = now() + interval '1 hour'
		WHERE semester_id = $1 AND phase = 'official'
	`, semID); err != nil {
		t.Fatalf("open official period: %v", err)
	}

	// BR-AUTH-01 & BR-AUTH-03 & BR-AUTH-04: inactive login blocked, expired session rejected, password change bumps auth_version.
	uid, tok := env.createUserAndLogin(ctx, t, "auth_student", &stuID, "student")

	if _, err := env.ownerPool.Exec(ctx, `UPDATE iam.user_sessions SET created_at = now() - interval '9 hours', expires_at = now() - interval '1 minute' WHERE user_id = $1`, uid); err != nil {
		t.Fatalf("expire session: %v", err)
	}
	if w := doJSONRequest(env.router, http.MethodGet, fmt.Sprintf("/api/v1/enrollments?semester_id=%d", semID), "", tok); w.Code != http.StatusUnauthorized {
		t.Fatalf("expired session status = %d, want 401 (%s)", w.Code, w.Body.String())
	}

	// Re-login then update password_hash -> old session immediately invalidated by bump_auth_version.
	wLogin := doJSONRequest(env.router, http.MethodPost, "/api/v1/login", fmt.Sprintf(`{"username":"auth_student","password":%q}`, env.pwd), "")
	if wLogin.Code != http.StatusOK {
		t.Fatalf("re-login status = %d, want 200", wLogin.Code)
	}
	tok2 := decodeJSON[handler.LoginResponse](t, wLogin).AccessToken

	newPwd := env.pwd + "-rotated"
	newHash, err := service.PasswordHash(newPwd)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := env.ownerPool.Exec(ctx, `UPDATE iam.users SET password_hash = $1 WHERE id = $2`, newHash, uid); err != nil {
		t.Fatalf("rotate password_hash: %v", err)
	}
	if w := doJSONRequest(env.router, http.MethodGet, fmt.Sprintf("/api/v1/enrollments?semester_id=%d", semID), "", tok2); w.Code != http.StatusUnauthorized {
		t.Fatalf("post-password-rotation old token status = %d, want 401 (%s)", w.Code, w.Body.String())
	}
	if w := doJSONRequest(env.router, http.MethodPost, "/api/v1/login", fmt.Sprintf(`{"username":"auth_student","password":%q}`, newPwd), ""); w.Code != http.StatusOK {
		t.Fatalf("login with rotated password status = %d, want 200 (%s)", w.Code, w.Body.String())
	}

	// Inactive account cannot log in (BR-AUTH-01).
	if _, err := env.ownerPool.Exec(ctx, `UPDATE iam.users SET is_active = false WHERE id = $1`, uid); err != nil {
		t.Fatalf("deactivate user: %v", err)
	}
	if w := doJSONRequest(env.router, http.MethodPost, "/api/v1/login", fmt.Sprintf(`{"username":"auth_student","password":%q}`, newPwd), ""); w.Code != http.StatusUnauthorized {
		t.Fatalf("inactive user login status = %d, want 401 (%s)", w.Code, w.Body.String())
	}

	// BR-AUTH-05: student role without student_id can read class_options (200), gets 403 on request_section/my_enrollments, and gets 409 P1018 on cancel_enrollment.
	_, tokNoProfile := env.createUserAndLogin(ctx, t, "student_no_profile", nil, "student")
	if w := doJSONRequest(env.router, http.MethodGet, fmt.Sprintf("/api/v1/offerings/%d/sections", offID), "", tokNoProfile); w.Code != http.StatusOK {
		t.Fatalf("class_options with student_id=NULL status = %d, want 200 (%s)", w.Code, w.Body.String())
	}
	for _, tc := range []struct {
		method string
		path   string
		body   string
	}{
		{http.MethodPost, "/api/v1/registrations", fmt.Sprintf(`{"section_id":%d}`, secID)},
		{http.MethodGet, fmt.Sprintf("/api/v1/enrollments?semester_id=%d", semID), ""},
	} {
		w := doJSONRequest(env.router, tc.method, tc.path, tc.body, tokNoProfile)
		if w.Code != http.StatusForbidden {
			t.Fatalf("%s %s with student_id=NULL status = %d, want 403 (%s)", tc.method, tc.path, w.Code, w.Body.String())
		}
		if errResp := decodeJSON[httpx.ErrorResponse](t, w); errResp.Code != "forbidden" {
			t.Fatalf("%s %s error code = %q, want forbidden", tc.method, tc.path, errResp.Code)
		}
	}
	wCancelNoProfile := doJSONRequest(env.router, http.MethodPost, "/api/v1/registrations/cancel", `{"enrollment_id":1}`, tokNoProfile)
	if wCancelNoProfile.Code != http.StatusConflict {
		t.Fatalf("POST /api/v1/registrations/cancel with student_id=NULL status = %d, want 409 (%s)", wCancelNoProfile.Code, wCancelNoProfile.Body.String())
	}
	if errResp := decodeJSON[httpx.ErrorResponse](t, wCancelNoProfile); errResp.Code != "P1018" {
		t.Fatalf("POST /api/v1/registrations/cancel with student_id=NULL code = %q, want P1018", errResp.Code)
	}
	env.assertZeroMismatches(ctx, t)
}

func TestRegistrationPeriodRulesIntegration(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	env := setupRuleEnv(ctx, t, 4, 4)

	var stuID, semID, sec1ID, sec2ID, secOtherID int64
	if err := env.ownerPool.QueryRow(ctx, `
		WITH f AS (INSERT INTO academic.faculties(code, name) VALUES ('PF', 'Faculty') RETURNING id),
		     m AS (INSERT INTO academic.majors(faculty_id, code, name) SELECT id, 'PM', 'Major' FROM f RETURNING id),
		     k AS (INSERT INTO academic.cohorts(code, admission_year) VALUES ('PK', 2025) RETURNING id),
		     s AS (INSERT INTO academic.students(student_code, full_name, major_id, cohort_id) SELECT 'P1', 'Student P', m.id, k.id FROM m, k RETURNING id),
		     sem AS (INSERT INTO scheduling.semesters(code, default_max_credits) VALUES ('P-251', 21) RETURNING id),
		     c1 AS (INSERT INTO catalog.courses(code, name, credits, is_common) VALUES ('PC1', 'Course 1', 3, true) RETURNING id),
		     c2 AS (INSERT INTO catalog.courses(code, name, credits, is_common) VALUES ('PC2', 'Course 2', 3, true) RETURNING id),
		     o1 AS (INSERT INTO scheduling.course_offerings(course_id, semester_id) SELECT c1.id, sem.id FROM c1, sem RETURNING id),
		     o2 AS (INSERT INTO scheduling.course_offerings(course_id, semester_id) SELECT c2.id, sem.id FROM c2, sem RETURNING id),
		     s1 AS (INSERT INTO scheduling.sections(offering_id, code, capacity) SELECT id, '01', 10 FROM o1 RETURNING id),
		     s2 AS (INSERT INTO scheduling.sections(offering_id, code, capacity) SELECT id, '02', 10 FROM o1 RETURNING id),
		     s3 AS (INSERT INTO scheduling.sections(offering_id, code, capacity) SELECT id, '01', 10 FROM o2 RETURNING id)
		SELECT (SELECT id FROM s), (SELECT id FROM sem), (SELECT id FROM s1), (SELECT id FROM s2), (SELECT id FROM s3)
	`).Scan(&stuID, &semID, &sec1ID, &sec2ID, &secOtherID); err != nil {
		t.Fatalf("seed period fixture: %v", err)
	}
	_, tok := env.createUserAndLogin(ctx, t, "period_student", &stuID, "student")

	// All windows NULL -> P1001 receipt on register.
	wClosed := doJSONRequest(env.router, http.MethodPost, "/api/v1/registrations", fmt.Sprintf(`{"section_id":%d}`, sec1ID), tok)
	if wClosed.Code != http.StatusConflict {
		t.Fatalf("closed period register status = %d, want 409 (%s)", wClosed.Code, wClosed.Body.String())
	}
	if rec := decodeJSON[ruleReceipt](t, wClosed); rec.Accepted || rec.ResultCode != "P1001" {
		t.Fatalf("closed period receipt = %+v, want P1001", rec)
	}

	// Open official window, register sec1, then close all windows -> cancel returns 409 P1001.
	if _, err := env.ownerPool.Exec(ctx, `
		UPDATE registration.registration_periods
		SET opens_at = now() - interval '1 hour', closes_at = now() + interval '1 hour'
		WHERE semester_id = $1 AND phase = 'official'
	`, semID); err != nil {
		t.Fatalf("open official: %v", err)
	}
	wReg := doJSONRequest(env.router, http.MethodPost, "/api/v1/registrations", fmt.Sprintf(`{"section_id":%d}`, sec1ID), tok)
	if wReg.Code != http.StatusOK {
		t.Fatalf("official register status = %d, want 200 (%s)", wReg.Code, wReg.Body.String())
	}
	enrID := *decodeJSON[ruleReceipt](t, wReg).EnrollmentID

	if _, err := env.ownerPool.Exec(ctx, `
		UPDATE registration.registration_periods
		SET opens_at = now() - interval '3 hours', closes_at = now() - interval '2 hours'
		WHERE semester_id = $1 AND phase = 'official'
	`, semID); err != nil {
		t.Fatalf("close official: %v", err)
	}
	wCancelClosed := doJSONRequest(env.router, http.MethodPost, "/api/v1/registrations/cancel", fmt.Sprintf(`{"enrollment_id":%d}`, enrID), tok)
	if wCancelClosed.Code != http.StatusConflict {
		t.Fatalf("closed period cancel status = %d, want 409 (%s)", wCancelClosed.Code, wCancelClosed.Body.String())
	}
	if errResp := decodeJSON[httpx.ErrorResponse](t, wCancelClosed); errResp.Code != "P1001" {
		t.Fatalf("closed period cancel code = %q, want P1001", errResp.Code)
	}

	// Open adjustment phase -> new register P1014, switch allowed, cancel allowed.
	if _, err := env.ownerPool.Exec(ctx, `
		UPDATE registration.registration_periods
		SET opens_at = now() - interval '1 hour', closes_at = now() + interval '1 hour'
		WHERE semester_id = $1 AND phase = 'adjustment'
	`, semID); err != nil {
		t.Fatalf("open adjustment: %v", err)
	}
	wAdjNew := doJSONRequest(env.router, http.MethodPost, "/api/v1/registrations", fmt.Sprintf(`{"section_id":%d}`, secOtherID), tok)
	if wAdjNew.Code != http.StatusConflict {
		t.Fatalf("adjustment new register status = %d, want 409 (%s)", wAdjNew.Code, wAdjNew.Body.String())
	}
	if rec := decodeJSON[ruleReceipt](t, wAdjNew); rec.Accepted || rec.ResultCode != "P1014" {
		t.Fatalf("adjustment new register receipt = %+v, want P1014", rec)
	}
	wAdjSwitch := doJSONRequest(env.router, http.MethodPost, "/api/v1/registrations", fmt.Sprintf(`{"section_id":%d,"existing_id":%d}`, sec2ID, enrID), tok)
	if wAdjSwitch.Code != http.StatusOK {
		t.Fatalf("adjustment switch status = %d, want 200 (%s)", wAdjSwitch.Code, wAdjSwitch.Body.String())
	}
	if w := doJSONRequest(env.router, http.MethodPost, "/api/v1/registrations/cancel", fmt.Sprintf(`{"enrollment_id":%d}`, enrID), tok); w.Code != http.StatusNoContent {
		t.Fatalf("adjustment cancel status = %d, want 204 (%s)", w.Code, w.Body.String())
	}
	env.assertZeroMismatches(ctx, t)
}

func TestSectionStructureCapacityAndSwitchRulesIntegration(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	env := setupRuleEnv(ctx, t, 4, 4)

	var stuAID, stuBID, semID, secLabID, secNoLabID, lab1ID, labOtherID int64
	if err := env.ownerPool.QueryRow(ctx, `
		WITH f AS (INSERT INTO academic.faculties(code, name) VALUES ('SF', 'Faculty') RETURNING id),
		     m AS (INSERT INTO academic.majors(faculty_id, code, name) SELECT id, 'SM', 'Major' FROM f RETURNING id),
		     k AS (INSERT INTO academic.cohorts(code, admission_year) VALUES ('SK', 2025) RETURNING id),
		     sa AS (INSERT INTO academic.students(student_code, full_name, major_id, cohort_id) SELECT 'SA', 'Stu A', m.id, k.id FROM m, k RETURNING id),
		     sb AS (INSERT INTO academic.students(student_code, full_name, major_id, cohort_id) SELECT 'SB', 'Stu B', m.id, k.id FROM m, k RETURNING id),
		     sem AS (INSERT INTO scheduling.semesters(code, default_max_credits) VALUES ('S-251', 21) RETURNING id),
		     c AS (INSERT INTO catalog.courses(code, name, credits, is_common) VALUES ('SC1', 'Course 1', 3, true) RETURNING id),
		     o AS (INSERT INTO scheduling.course_offerings(course_id, semester_id) SELECT c.id, sem.id FROM c, sem RETURNING id),
		     s_lab AS (INSERT INTO scheduling.sections(offering_id, code, capacity, has_lab) SELECT id, 'LT-LAB', 2, true FROM o RETURNING id),
		     s_other AS (INSERT INTO scheduling.sections(offering_id, code, capacity, has_lab) SELECT id, 'LT-OTHER', 2, true FROM o RETURNING id),
		     s_nolab AS (INSERT INTO scheduling.sections(offering_id, code, capacity, has_lab) SELECT id, 'LT-SOLO', 2, false FROM o RETURNING id),
		     l1 AS (INSERT INTO scheduling.lab_sections(section_id, code, capacity) SELECT id, 'TH1', 1 FROM s_lab RETURNING id),
		     l_other AS (INSERT INTO scheduling.lab_sections(section_id, code, capacity) SELECT id, 'TH-X', 1 FROM s_other RETURNING id)
		SELECT (SELECT id FROM sa), (SELECT id FROM sb), (SELECT id FROM sem),
		       (SELECT id FROM s_lab), (SELECT id FROM s_nolab), (SELECT id FROM l1), (SELECT id FROM l_other)
	`).Scan(&stuAID, &stuBID, &semID, &secLabID, &secNoLabID, &lab1ID, &labOtherID); err != nil {
		t.Fatalf("seed structure fixture: %v", err)
	}
	if _, err := env.ownerPool.Exec(ctx, `
		UPDATE registration.registration_periods
		SET opens_at = now() - interval '1 hour', closes_at = now() + interval '1 hour'
		WHERE semester_id = $1 AND phase = 'official'
	`, semID); err != nil {
		t.Fatalf("open official: %v", err)
	}

	_, tokA := env.createUserAndLogin(ctx, t, "cap_a", &stuAID, "student")
	_, tokB := env.createUserAndLogin(ctx, t, "cap_b", &stuBID, "student")

	// BR-CAP-01: P1002 & P1003.
	for _, tc := range []struct {
		name string
		body string
		want string
	}{
		{"has_lab true without lab_id", fmt.Sprintf(`{"section_id":%d}`, secLabID), "P1002"},
		{"has_lab false with lab_id", fmt.Sprintf(`{"section_id":%d,"lab_id":%d}`, secNoLabID, lab1ID), "P1002"},
		{"lab from another section", fmt.Sprintf(`{"section_id":%d,"lab_id":%d}`, secLabID, labOtherID), "P1003"},
	} {
		w := doJSONRequest(env.router, http.MethodPost, "/api/v1/registrations", tc.body, tokA)
		if w.Code != http.StatusConflict {
			t.Fatalf("%s status = %d, want 409 (%s)", tc.name, w.Code, w.Body.String())
		}
		if rec := decodeJSON[ruleReceipt](t, w); rec.Accepted || rec.ResultCode != tc.want {
			t.Fatalf("%s receipt = %+v, want %s", tc.name, rec, tc.want)
		}
	}

	// Register A into secLab + lab1 (lab cap=1, section cap=2).
	wA := doJSONRequest(env.router, http.MethodPost, "/api/v1/registrations", fmt.Sprintf(`{"section_id":%d,"lab_id":%d}`, secLabID, lab1ID), tokA)
	if wA.Code != http.StatusOK {
		t.Fatalf("register A status = %d, want 200 (%s)", wA.Code, wA.Body.String())
	}
	enrA := *decodeJSON[ruleReceipt](t, wA).EnrollmentID

	// BR-CAP-02: identical re-register -> P1004; different section without existing_id -> P1004; bad existing_id -> P1018.
	for _, tc := range []struct {
		name  string
		token string
		body  string
		want  string
	}{
		{"identical re-register", tokA, fmt.Sprintf(`{"section_id":%d,"lab_id":%d}`, secLabID, lab1ID), "P1004"},
		{"other section without existing_id", tokA, fmt.Sprintf(`{"section_id":%d}`, secNoLabID), "P1004"},
		{"wrong existing_id for B", tokB, fmt.Sprintf(`{"section_id":%d,"existing_id":%d}`, secNoLabID, enrA), "P1018"},
	} {
		w := doJSONRequest(env.router, http.MethodPost, "/api/v1/registrations", tc.body, tc.token)
		if w.Code != http.StatusConflict {
			t.Fatalf("%s status = %d, want 409 (%s)", tc.name, w.Code, w.Body.String())
		}
		if rec := decodeJSON[ruleReceipt](t, w); rec.Accepted || rec.ResultCode != tc.want {
			t.Fatalf("%s receipt = %+v, want %s", tc.name, rec, tc.want)
		}
	}

	// BR-CAP-03: B hits lab full (P1006) while parent section still has 1/2 seats.
	wLabFull := doJSONRequest(env.router, http.MethodPost, "/api/v1/registrations", fmt.Sprintf(`{"section_id":%d,"lab_id":%d}`, secLabID, lab1ID), tokB)
	if wLabFull.Code != http.StatusConflict {
		t.Fatalf("B lab full status = %d, want 409 (%s)", wLabFull.Code, wLabFull.Body.String())
	}
	recB1 := decodeJSON[ruleReceipt](t, wLabFull)
	if recB1.Accepted || recB1.ResultCode != "P1006" {
		t.Fatalf("B lab full receipt = %+v, want P1006", recB1)
	}

	// BR-CAP-02 cross-section switch: A switches from secLab+lab1 to secNoLab preserving enrollmentID.
	wSwitchSec := doJSONRequest(env.router, http.MethodPost, "/api/v1/registrations", fmt.Sprintf(`{"section_id":%d,"existing_id":%d}`, secNoLabID, enrA), tokA)
	if wSwitchSec.Code != http.StatusOK {
		t.Fatalf("cross-section switch status = %d, want 200 (%s)", wSwitchSec.Code, wSwitchSec.Body.String())
	}
	recSwitch := decodeJSON[ruleReceipt](t, wSwitchSec)
	if !recSwitch.Accepted || recSwitch.EnrollmentID == nil || *recSwitch.EnrollmentID != enrA {
		t.Fatalf("cross-section switch receipt = %+v, want enrollmentID=%d", recSwitch, enrA)
	}

	// BR-AUDIT-01: rejected turn B1 stays accepted=false; B must send a new request to take the freed lab1 slot.
	var stillRejected bool
	if err := env.ownerPool.QueryRow(ctx, `SELECT NOT accepted FROM audit.registration_receipts WHERE turn_no = $1`, recB1.TurnNo).Scan(&stillRejected); err != nil || !stillRejected {
		t.Fatalf("expected prior rejected receipt turn %d to remain accepted=false (got %v, err=%v)", recB1.TurnNo, stillRejected, err)
	}
	wB2 := doJSONRequest(env.router, http.MethodPost, "/api/v1/registrations", fmt.Sprintf(`{"section_id":%d,"lab_id":%d}`, secLabID, lab1ID), tokB)
	if wB2.Code != http.StatusOK {
		t.Fatalf("B retry after freed seat status = %d, want 200 (%s)", wB2.Code, wB2.Body.String())
	}
	if recB2 := decodeJSON[ruleReceipt](t, wB2); !recB2.Accepted || recB2.TurnNo <= recB1.TurnNo {
		t.Fatalf("B second attempt receipt = %+v, want accepted with turn_no > %d", recB2, recB1.TurnNo)
	}
	env.assertZeroMismatches(ctx, t)
}

func TestScheduleAndPolicyRulesIntegration(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	env := setupRuleEnv(ctx, t, 4, 4)

	var stu1ID, stu2ID, semID int64
	var secA, secBClash, secCAdj, secDSkip, secPrereq, secRec, secCoreqDep, secUnclass int64
	var cAID, cRecID int64
	var secElectives [4]int64

	if err := env.ownerPool.QueryRow(ctx, `
		WITH f AS (INSERT INTO academic.faculties(code, name) VALUES ('PF', 'Faculty') RETURNING id),
		     m_home AS (INSERT INTO academic.majors(faculty_id, code, name) SELECT id, 'CS', 'CS' FROM f RETURNING id),
		     m_other AS (INSERT INTO academic.majors(faculty_id, code, name) SELECT id, 'EC', 'EC' FROM f RETURNING id),
		     k AS (INSERT INTO academic.cohorts(code, admission_year) VALUES ('K25', 2025) RETURNING id),
		     s1 AS (INSERT INTO academic.students(student_code, full_name, major_id, cohort_id) SELECT 'S1', 'Stu 1', m_home.id, k.id FROM m_home, k RETURNING id),
		     s2 AS (INSERT INTO academic.students(student_code, full_name, major_id, cohort_id) SELECT 'S2', 'Stu 2', m_home.id, k.id FROM m_home, k RETURNING id),
		     sem AS (INSERT INTO scheduling.semesters(code, week1_monday, teaching_weeks, default_max_credits) VALUES ('POL-251', date '2025-09-01', 15, 30) RETURNING id)
		SELECT (SELECT id FROM s1), (SELECT id FROM s2), (SELECT id FROM sem)
	`).Scan(&stu1ID, &stu2ID, &semID); err != nil {
		t.Fatalf("seed policy base: %v", err)
	}
	if _, err := env.ownerPool.Exec(ctx, `
		UPDATE registration.registration_periods
		SET opens_at = now() - interval '1 hour', closes_at = now() + interval '1 hour'
		WHERE semester_id = $1 AND phase = 'official'
	`, semID); err != nil {
		t.Fatalf("open official period: %v", err)
	}
	if _, err := env.ownerPool.Exec(ctx, `
		INSERT INTO scheduling.class_periods(semester_id, period_no, starts_at, ends_at) VALUES
			($1, 1, '07:00', '07:50'),
			($1, 2, '07:55', '08:45'),
			($1, 3, '08:45', '09:35')
	`, semID); err != nil {
		t.Fatalf("seed class_periods: %v", err)
	}

	makeSection := func(code string, credits int16, isCommon bool, majorCode string) (int64, int64) {
		var courseID, secID int64
		if err := env.ownerPool.QueryRow(ctx, `
			WITH c AS (INSERT INTO catalog.courses(code, name, credits, is_common) VALUES ($1, $1, $2, $3) RETURNING id),
			     o AS (INSERT INTO scheduling.course_offerings(course_id, semester_id) SELECT id, $4 FROM c RETURNING id),
			     s AS (INSERT INTO scheduling.sections(offering_id, code, capacity) SELECT id, '01', 20 FROM o RETURNING id)
			SELECT (SELECT id FROM c), (SELECT id FROM s)
		`, code, credits, isCommon, semID).Scan(&courseID, &secID); err != nil {
			t.Fatalf("create course/section %s: %v", code, err)
		}
		if majorCode != "" {
			if _, err := env.ownerPool.Exec(ctx, `
				INSERT INTO catalog.course_majors(course_id, major_id)
				SELECT $1, id FROM academic.majors WHERE code = $2
			`, courseID, majorCode); err != nil {
				t.Fatalf("assign major %s to %s: %v", majorCode, code, err)
			}
		}
		return courseID, secID
	}

	cAID, secA = makeSection("POL-A", 3, true, "")
	_, secBClash = makeSection("POL-B", 3, true, "")
	var cCID int64
	cCID, secCAdj = makeSection("POL-C", 3, true, "")
	_, secDSkip = makeSection("POL-D", 3, true, "")
	cPrereqID, secPrereqLocal := makeSection("POL-PRE", 3, true, "")
	secPrereq = secPrereqLocal
	cRecID, _ = makeSection("POL-REC-BASE", 3, true, "")
	cNeedRecID, secRecLocal := makeSection("POL-REC-NEED", 3, true, "")
	secRec = secRecLocal
	cCoreqDepID, secCoreqDepLocal := makeSection("POL-COREQ", 3, true, "")
	secCoreqDep = secCoreqDepLocal
	_, secUnclass = makeSection("POL-UNCLASS", 3, false, "")
	for i := range secElectives {
		_, secElectives[i] = makeSection(fmt.Sprintf("POL-ELEC-%d", i+1), 3, false, "EC")
	}

	// Schedules: A Mon p1-2 w1-15 skip w5; B Mon p2-2 w1-15 (clash); C Mon p3-3 w1-15 (adjacent); D Mon p1-2 w5-5 (only on skipped week).
	if _, err := env.ownerPool.Exec(ctx, `
		WITH sa AS (
			INSERT INTO scheduling.section_schedules(section_id, iso_weekday, first_period, last_period, first_week, last_week)
			VALUES ($1, 1, 1, 2, 1, 15) RETURNING id
		)
		INSERT INTO scheduling.schedule_skips(schedule_id, week_no) SELECT id, 5 FROM sa
	`, secA); err != nil {
		t.Fatalf("seed schedule A & skip: %v", err)
	}
	if _, err := env.ownerPool.Exec(ctx, `
		INSERT INTO scheduling.section_schedules(section_id, iso_weekday, first_period, last_period, first_week, last_week) VALUES
			($1, 1, 2, 2, 1, 15),
			($2, 1, 3, 3, 1, 15),
			($3, 1, 1, 2, 5, 5)
	`, secBClash, secCAdj, secDSkip); err != nil {
		t.Fatalf("seed schedules B/C/D: %v", err)
	}
	if _, err := env.ownerPool.Exec(ctx, `
		INSERT INTO catalog.course_requirements(course_id, related_course_id, requirement_type, group_no) VALUES
			($1, $2, 'prerequisite', 1),
			($3, $4, 'recommended', 1),
			($5, $6, 'corequisite', 1)
	`, cPrereqID, cAID, cNeedRecID, cRecID, cCoreqDepID, cCID); err != nil {
		t.Fatalf("seed course requirements: %v", err)
	}

	_, tok1 := env.createUserAndLogin(ctx, t, "pol_s1", &stu1ID, "student")
	_, tok2 := env.createUserAndLogin(ctx, t, "pol_s2", &stu2ID, "student")

	// Register A -> 200; B clashes (P1007); C adjacent (200); D in skipped week 5 (200).
	if w := doJSONRequest(env.router, http.MethodPost, "/api/v1/registrations", fmt.Sprintf(`{"section_id":%d}`, secA), tok1); w.Code != http.StatusOK {
		t.Fatalf("register A status = %d, want 200 (%s)", w.Code, w.Body.String())
	}
	if w := doJSONRequest(env.router, http.MethodPost, "/api/v1/registrations", fmt.Sprintf(`{"section_id":%d}`, secBClash), tok1); w.Code != http.StatusConflict {
		t.Fatalf("clash B status = %d, want 409 (%s)", w.Code, w.Body.String())
	} else if rec := decodeJSON[ruleReceipt](t, w); rec.ResultCode != "P1007" {
		t.Fatalf("clash B code = %q, want P1007", rec.ResultCode)
	}
	wC := doJSONRequest(env.router, http.MethodPost, "/api/v1/registrations", fmt.Sprintf(`{"section_id":%d}`, secCAdj), tok1)
	if wC.Code != http.StatusOK {
		t.Fatalf("adjacent C status = %d, want 200 (%s)", wC.Code, wC.Body.String())
	}
	enrC := *decodeJSON[ruleReceipt](t, wC).EnrollmentID
	if w := doJSONRequest(env.router, http.MethodPost, "/api/v1/registrations", fmt.Sprintf(`{"section_id":%d}`, secDSkip), tok1); w.Code != http.StatusOK {
		t.Fatalf("skip-week D status = %d, want 200 (%s)", w.Code, w.Body.String())
	}

	// BR-POLICY-01: prerequisite P1008 & recommended P1013 & corequisite P1012.
	if w := doJSONRequest(env.router, http.MethodPost, "/api/v1/registrations", fmt.Sprintf(`{"section_id":%d}`, secPrereq), tok1); w.Code != http.StatusConflict {
		t.Fatalf("missing prereq status = %d, want 409", w.Code)
	} else if rec := decodeJSON[ruleReceipt](t, w); rec.ResultCode != "P1008" {
		t.Fatalf("missing prereq code = %q, want P1008", rec.ResultCode)
	}
	if _, err := env.ownerPool.Exec(ctx, `INSERT INTO academic.student_completed_courses VALUES ($1, $2, 3, false)`, stu1ID, cAID); err != nil {
		t.Fatal(err)
	}
	if w := doJSONRequest(env.router, http.MethodPost, "/api/v1/registrations", fmt.Sprintf(`{"section_id":%d}`, secPrereq), tok1); w.Code != http.StatusOK {
		t.Fatalf("satisfied prereq status = %d, want 200 (%s)", w.Code, w.Body.String())
	}

	if w := doJSONRequest(env.router, http.MethodPost, "/api/v1/registrations", fmt.Sprintf(`{"section_id":%d}`, secRec), tok1); w.Code != http.StatusConflict {
		t.Fatalf("missing recommended status = %d, want 409", w.Code)
	} else if rec := decodeJSON[ruleReceipt](t, w); rec.ResultCode != "P1013" {
		t.Fatalf("missing recommended code = %q, want P1013", rec.ResultCode)
	}
	if _, err := env.ownerPool.Exec(ctx, `INSERT INTO academic.imported_course_attempts VALUES ($1, $2)`, stu1ID, cRecID); err != nil {
		t.Fatal(err)
	}
	if w := doJSONRequest(env.router, http.MethodPost, "/api/v1/registrations", fmt.Sprintf(`{"section_id":%d}`, secRec), tok1); w.Code != http.StatusOK {
		t.Fatalf("satisfied recommended status = %d, want 200 (%s)", w.Code, w.Body.String())
	}

	// BR-COREQ-01: stu2 lacks coreq C -> P1012 on register; stu1 has C -> 200, then self-cancelling C fails P1012 until dep cancelled.
	if w := doJSONRequest(env.router, http.MethodPost, "/api/v1/registrations", fmt.Sprintf(`{"section_id":%d}`, secCoreqDep), tok2); w.Code != http.StatusConflict {
		t.Fatalf("missing coreq status = %d, want 409", w.Code)
	} else if rec := decodeJSON[ruleReceipt](t, w); rec.ResultCode != "P1012" {
		t.Fatalf("missing coreq code = %q, want P1012", rec.ResultCode)
	}
	wCoreq := doJSONRequest(env.router, http.MethodPost, "/api/v1/registrations", fmt.Sprintf(`{"section_id":%d}`, secCoreqDep), tok1)
	if wCoreq.Code != http.StatusOK {
		t.Fatalf("register coreq dep status = %d, want 200 (%s)", wCoreq.Code, wCoreq.Body.String())
	}
	enrCoreqDep := *decodeJSON[ruleReceipt](t, wCoreq).EnrollmentID
	if w := doJSONRequest(env.router, http.MethodPost, "/api/v1/registrations/cancel", fmt.Sprintf(`{"enrollment_id":%d}`, enrC), tok1); w.Code != http.StatusConflict {
		t.Fatalf("self-cancel base coreq status = %d, want 409 (%s)", w.Code, w.Body.String())
	} else if errResp := decodeJSON[httpx.ErrorResponse](t, w); errResp.Code != "P1012" {
		t.Fatalf("self-cancel base coreq code = %q, want P1012", errResp.Code)
	}
	if w := doJSONRequest(env.router, http.MethodPost, "/api/v1/registrations/cancel", fmt.Sprintf(`{"enrollment_id":%d}`, enrCoreqDep), tok1); w.Code != http.StatusNoContent {
		t.Fatalf("cancel dependent status = %d, want 204", w.Code)
	}
	if w := doJSONRequest(env.router, http.MethodPost, "/api/v1/registrations/cancel", fmt.Sprintf(`{"enrollment_id":%d}`, enrC), tok1); w.Code != http.StatusNoContent {
		t.Fatalf("cancel base after dep cancelled status = %d, want 204", w.Code)
	}

	// BR-POLICY-03: P1010 unclassified & P1011 9-credit free-elective limit (stu1 has 12 credits currently, default cap 21).
	if w := doJSONRequest(env.router, http.MethodPost, "/api/v1/registrations", fmt.Sprintf(`{"section_id":%d}`, secUnclass), tok1); w.Code != http.StatusConflict {
		t.Fatalf("unclassified course status = %d, want 409", w.Code)
	} else if rec := decodeJSON[ruleReceipt](t, w); rec.ResultCode != "P1010" {
		t.Fatalf("unclassified course code = %q, want P1010", rec.ResultCode)
	}
	var enrElec0 int64
	for i := range 3 {
		w := doJSONRequest(env.router, http.MethodPost, "/api/v1/registrations", fmt.Sprintf(`{"section_id":%d}`, secElectives[i]), tok1)
		if w.Code != http.StatusOK {
			t.Fatalf("elective %d status = %d, want 200 (%s)", i+1, w.Code, w.Body.String())
		}
		if i == 0 {
			enrElec0 = *decodeJSON[ruleReceipt](t, w).EnrollmentID
		}
	}
	if w := doJSONRequest(env.router, http.MethodPost, "/api/v1/registrations", fmt.Sprintf(`{"section_id":%d}`, secElectives[3]), tok1); w.Code != http.StatusConflict {
		t.Fatalf("4th elective status = %d, want 409 (%s)", w.Code, w.Body.String())
	} else if rec := decodeJSON[ruleReceipt](t, w); rec.ResultCode != "P1011" {
		t.Fatalf("4th elective code = %q, want P1011", rec.ResultCode)
	}
	// Cancelling one elective returns pending quota so 4th succeeds.
	if w := doJSONRequest(env.router, http.MethodPost, "/api/v1/registrations/cancel", fmt.Sprintf(`{"enrollment_id":%d}`, enrElec0), tok1); w.Code != http.StatusNoContent {
		t.Fatalf("cancel elective status = %d, want 204", w.Code)
	}
	if w := doJSONRequest(env.router, http.MethodPost, "/api/v1/registrations", fmt.Sprintf(`{"section_id":%d}`, secElectives[3]), tok1); w.Code != http.StatusOK {
		t.Fatalf("4th elective after cancel status = %d, want 200 (%s)", w.Code, w.Body.String())
	}

	// BR-POLICY-02: priority credit limit rule for stu2 (priority 10 cohort=3, priority 20 group EXCELLENT=6).
	if _, err := env.ownerPool.Exec(ctx, `
		INSERT INTO policy.student_term_groups(student_id, semester_id, group_code) VALUES ($1, $2, 'EXCELLENT')
	`, stu2ID, semID); err != nil {
		t.Fatalf("seed student term group: %v", err)
	}
	if _, err := env.ownerPool.Exec(ctx, `
		INSERT INTO policy.credit_limit_rules(semester_id, priority, cohort_id, max_credits)
		SELECT $1, 10, id, 3 FROM academic.cohorts WHERE code = 'K25'
	`, semID); err != nil {
		t.Fatalf("seed cohort credit rule: %v", err)
	}
	if _, err := env.ownerPool.Exec(ctx, `
		INSERT INTO policy.credit_limit_rules(semester_id, priority, group_code, max_credits)
		VALUES ($1, 20, 'EXCELLENT', 6)
	`, semID); err != nil {
		t.Fatalf("seed group credit rule: %v", err)
	}
	if w := doJSONRequest(env.router, http.MethodPost, "/api/v1/registrations", fmt.Sprintf(`{"section_id":%d}`, secA), tok2); w.Code != http.StatusOK {
		t.Fatalf("stu2 first 3 credits status = %d, want 200", w.Code)
	}
	if w := doJSONRequest(env.router, http.MethodPost, "/api/v1/registrations", fmt.Sprintf(`{"section_id":%d}`, secCAdj), tok2); w.Code != http.StatusOK {
		t.Fatalf("stu2 second 3 credits (limit 6 wins over 3) status = %d, want 200", w.Code)
	}
	if w := doJSONRequest(env.router, http.MethodPost, "/api/v1/registrations", fmt.Sprintf(`{"section_id":%d}`, secDSkip), tok2); w.Code != http.StatusConflict {
		t.Fatalf("stu2 exceeding 6 credits status = %d, want 409", w.Code)
	} else if rec := decodeJSON[ruleReceipt](t, w); rec.ResultCode != "P1009" {
		t.Fatalf("exceeding credit limit code = %q, want P1009", rec.ResultCode)
	}
	env.assertZeroMismatches(ctx, t)
}

func TestCancellationEdgeRulesIntegration(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	env := setupRuleEnv(ctx, t, 4, 4)

	var stuID, semID, secNoMinID, secMetMinID, secUnderID int64
	if err := env.ownerPool.QueryRow(ctx, `
		WITH f AS (INSERT INTO academic.faculties(code, name) VALUES ('CF', 'Faculty') RETURNING id),
		     m AS (INSERT INTO academic.majors(faculty_id, code, name) SELECT id, 'CM', 'Major' FROM f RETURNING id),
		     k AS (INSERT INTO academic.cohorts(code, admission_year) VALUES ('CK', 2025) RETURNING id),
		     s AS (INSERT INTO academic.students(student_code, full_name, major_id, cohort_id) SELECT 'C1', 'Stu C', m.id, k.id FROM m, k RETURNING id),
		     sem AS (INSERT INTO scheduling.semesters(code, default_max_credits) VALUES ('C-251', 21) RETURNING id),
		     c1 AS (INSERT INTO catalog.courses(code, name, credits, is_common) VALUES ('CC1', 'Course 1', 3, true) RETURNING id),
		     c2 AS (INSERT INTO catalog.courses(code, name, credits, is_common) VALUES ('CC2', 'Course 2', 3, true) RETURNING id),
		     c3 AS (INSERT INTO catalog.courses(code, name, credits, is_common) VALUES ('CC3', 'Course 3', 3, true) RETURNING id),
		     o1 AS (INSERT INTO scheduling.course_offerings(course_id, semester_id) SELECT c1.id, sem.id FROM c1, sem RETURNING id),
		     o2 AS (INSERT INTO scheduling.course_offerings(course_id, semester_id) SELECT c2.id, sem.id FROM c2, sem RETURNING id),
		     o3 AS (INSERT INTO scheduling.course_offerings(course_id, semester_id) SELECT c3.id, sem.id FROM c3, sem RETURNING id),
		     s1 AS (INSERT INTO scheduling.sections(offering_id, code, capacity, min_enrollment) SELECT id, 'NOMIN', 10, NULL FROM o1 RETURNING id),
		     s2 AS (INSERT INTO scheduling.sections(offering_id, code, capacity, min_enrollment) SELECT id, 'MET', 10, 1 FROM o2 RETURNING id),
		     s3 AS (INSERT INTO scheduling.sections(offering_id, code, capacity, min_enrollment) SELECT id, 'UNDER', 10, 5 FROM o3 RETURNING id)
		SELECT (SELECT id FROM s), (SELECT id FROM sem), (SELECT id FROM s1), (SELECT id FROM s2), (SELECT id FROM s3)
	`).Scan(&stuID, &semID, &secNoMinID, &secMetMinID, &secUnderID); err != nil {
		t.Fatalf("seed cancel fixture: %v", err)
	}
	if _, err := env.ownerPool.Exec(ctx, `
		UPDATE registration.registration_periods
		SET opens_at = now() - interval '1 hour', closes_at = now() + interval '1 hour'
		WHERE semester_id = $1 AND phase = 'official'
	`, semID); err != nil {
		t.Fatalf("open official: %v", err)
	}

	_, tokStu := env.createUserAndLogin(ctx, t, "cancel_stu", &stuID, "student")
	staffUID, tokStaff := env.createUserAndLogin(ctx, t, "cancel_staff", nil, "registrar")

	// Register into met-min and underfilled sections; register and cancel secNoMin to test double-cancel P1018.
	w1 := doJSONRequest(env.router, http.MethodPost, "/api/v1/registrations", fmt.Sprintf(`{"section_id":%d}`, secNoMinID), tokStu)
	enrNoMin := *decodeJSON[ruleReceipt](t, w1).EnrollmentID
	if w := doJSONRequest(env.router, http.MethodPost, "/api/v1/registrations/cancel", fmt.Sprintf(`{"enrollment_id":%d}`, enrNoMin), tokStu); w.Code != http.StatusNoContent {
		t.Fatalf("first cancel status = %d, want 204", w.Code)
	}
	// BR-CANCEL-01: repeat cancel -> 409 P1018.
	if w := doJSONRequest(env.router, http.MethodPost, "/api/v1/registrations/cancel", fmt.Sprintf(`{"enrollment_id":%d}`, enrNoMin), tokStu); w.Code != http.StatusConflict {
		t.Fatalf("repeat cancel status = %d, want 409", w.Code)
	} else if errResp := decodeJSON[httpx.ErrorResponse](t, w); errResp.Code != "P1018" {
		t.Fatalf("repeat cancel code = %q, want P1018", errResp.Code)
	}

	if w := doJSONRequest(env.router, http.MethodPost, "/api/v1/registrations", fmt.Sprintf(`{"section_id":%d}`, secMetMinID), tokStu); w.Code != http.StatusOK {
		t.Fatalf("register met-min status = %d, want 200", w.Code)
	}
	if w := doJSONRequest(env.router, http.MethodPost, "/api/v1/registrations", fmt.Sprintf(`{"section_id":%d}`, secUnderID), tokStu); w.Code != http.StatusOK {
		t.Fatalf("register underfilled status = %d, want 200", w.Code)
	}

	// BR-CANCEL-02: P1020 missing section; P1022 null min_enrollment & met minimum; 200 + confirmed_by_user_id; P1021 duplicate & re-register blocked.
	for _, tc := range []struct {
		name string
		sec  int64
		want string
	}{
		{"missing section", 999999, "P1020"},
		{"null min_enrollment", secNoMinID, "P1022"},
		{"already meets minimum", secMetMinID, "P1022"},
	} {
		w := doJSONRequest(env.router, http.MethodPost, "/api/v1/registrar/cancel-section", fmt.Sprintf(`{"section_id":%d,"reason":"review"}`, tc.sec), tokStaff)
		if w.Code != http.StatusConflict {
			t.Fatalf("%s status = %d, want 409 (%s)", tc.name, w.Code, w.Body.String())
		}
		if errResp := decodeJSON[httpx.ErrorResponse](t, w); errResp.Code != tc.want {
			t.Fatalf("%s code = %q, want %s", tc.name, errResp.Code, tc.want)
		}
	}

	wCancelUnder := doJSONRequest(env.router, http.MethodPost, "/api/v1/registrar/cancel-section", fmt.Sprintf(`{"section_id":%d,"reason":"underfilled"}`, secUnderID), tokStaff)
	if wCancelUnder.Code != http.StatusOK {
		t.Fatalf("cancel underfilled status = %d, want 200 (%s)", wCancelUnder.Code, wCancelUnder.Body.String())
	}
	var gotStaffUID int64
	if err := env.ownerPool.QueryRow(ctx, `SELECT confirmed_by_user_id FROM registration.section_cancellations WHERE section_id = $1`, secUnderID).Scan(&gotStaffUID); err != nil {
		t.Fatalf("query confirmed_by_user_id: %v", err)
	}
	if gotStaffUID != staffUID {
		t.Fatalf("confirmed_by_user_id = %d, want %d", gotStaffUID, staffUID)
	}

	if w := doJSONRequest(env.router, http.MethodPost, "/api/v1/registrar/cancel-section", fmt.Sprintf(`{"section_id":%d,"reason":"again"}`, secUnderID), tokStaff); w.Code != http.StatusConflict {
		t.Fatalf("duplicate section cancel status = %d, want 409", w.Code)
	} else if errResp := decodeJSON[httpx.ErrorResponse](t, w); errResp.Code != "P1021" {
		t.Fatalf("duplicate section cancel code = %q, want P1021", errResp.Code)
	}

	if w := doJSONRequest(env.router, http.MethodPost, "/api/v1/registrations", fmt.Sprintf(`{"section_id":%d}`, secUnderID), tokStu); w.Code != http.StatusConflict {
		t.Fatalf("register cancelled section status = %d, want 409", w.Code)
	} else if rec := decodeJSON[ruleReceipt](t, w); rec.ResultCode != "P1021" {
		t.Fatalf("register cancelled section code = %q, want P1021", rec.ResultCode)
	}

	env.assertZeroMismatches(ctx, t)
}
