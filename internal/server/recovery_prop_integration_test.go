//go:build integration

package server

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"testing/quick"
	"time"

	"course-registration-system/internal/httpx"
)

func TestPropertyIdempotencyPayloadParityAndPreReceiptPersistenceIntegration(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	env := setupRuleEnv(ctx, t, 8, 4)

	var (
		stuID, otherStuID, semID                    int64
		secOpenID, secFullID, secLTTHID, lab1, lab2 int64
		holdLTTHID                                  int64
	)
	if err := env.ownerPool.QueryRow(ctx, `
		WITH f AS (INSERT INTO academic.faculties(code, name) VALUES ('RF', 'CNTT') RETURNING id),
		     m AS (INSERT INTO academic.majors(faculty_id, code, name) SELECT id, 'RM', 'KTPM' FROM f RETURNING id),
		     k AS (INSERT INTO academic.cohorts(code, admission_year) VALUES ('KR25', 2025) RETURNING id),
		     s1 AS (INSERT INTO academic.students(student_code, full_name, cohort_id, major_id) SELECT 'RSV01', 'Recovery SV1', k.id, m.id FROM k, m RETURNING id),
		     s2 AS (INSERT INTO academic.students(student_code, full_name, cohort_id, major_id) SELECT 'RSV02', 'Recovery SV2', k.id, m.id FROM k, m RETURNING id),
		     sem AS (INSERT INTO scheduling.semesters(code, default_max_credits) VALUES ('REC-251', 21) RETURNING id),
		     c1 AS (INSERT INTO catalog.courses(code, name, credits, is_common) VALUES ('REC101', 'Open Course', 3, true) RETURNING id),
		     c2 AS (INSERT INTO catalog.courses(code, name, credits, is_common) VALUES ('REC102', 'Full Course', 3, true) RETURNING id),
		     c3 AS (INSERT INTO catalog.courses(code, name, credits, is_common) VALUES ('REC103', 'LTTH Course', 4, true) RETURNING id),
		     o1 AS (INSERT INTO scheduling.course_offerings(course_id, semester_id) SELECT id, (SELECT id FROM sem) FROM c1 RETURNING id),
		     o2 AS (INSERT INTO scheduling.course_offerings(course_id, semester_id) SELECT id, (SELECT id FROM sem) FROM c2 RETURNING id),
		     o3 AS (INSERT INTO scheduling.course_offerings(course_id, semester_id) SELECT id, (SELECT id FROM sem) FROM c3 RETURNING id),
		     sec_open AS (INSERT INTO scheduling.sections(offering_id, code, capacity, has_lab) SELECT id, 'L01', 10, false FROM o1 RETURNING id),
		     sec_full AS (INSERT INTO scheduling.sections(offering_id, code, capacity, has_lab) SELECT id, 'L01', 1, false FROM o2 RETURNING id),
		     sec_ltth AS (INSERT INTO scheduling.sections(offering_id, code, capacity, has_lab) SELECT id, 'L01', 5, true FROM o3 RETURNING id),
		     l1 AS (INSERT INTO scheduling.lab_sections(section_id, code, capacity) SELECT id, 'TH1', 5 FROM sec_ltth RETURNING id),
		     l2 AS (INSERT INTO scheduling.lab_sections(section_id, code, capacity) SELECT id, 'TH2', 1 FROM sec_ltth RETURNING id),
		     enr_full AS (
		         INSERT INTO registration.enrollments(student_id, offering_id, section_id, credits, is_free_elective, status)
		         SELECT (SELECT id FROM s2), (SELECT id FROM o2), (SELECT id FROM sec_full), 3, false, 'active'
		         RETURNING id
		     ),
		     enr_hold AS (
		         INSERT INTO registration.enrollments(student_id, offering_id, section_id, lab_id, credits, is_free_elective, status)
		         SELECT (SELECT id FROM s1), (SELECT id FROM o3), (SELECT id FROM sec_ltth), (SELECT id FROM l1), 4, false, 'active'
		         RETURNING id
		     ),
		     enr_occ AS (
		         INSERT INTO registration.enrollments(student_id, offering_id, section_id, lab_id, credits, is_free_elective, status)
		         SELECT (SELECT id FROM s2), (SELECT id FROM o3), (SELECT id FROM sec_ltth), (SELECT id FROM l2), 4, false, 'active'
		         RETURNING id
		     )
		SELECT (SELECT id FROM s1), (SELECT id FROM s2), (SELECT id FROM sem),
		       (SELECT id FROM sec_open), (SELECT id FROM sec_full), (SELECT id FROM sec_ltth),
		       (SELECT id FROM l1), (SELECT id FROM l2), (SELECT id FROM enr_hold)
	`).Scan(&stuID, &otherStuID, &semID, &secOpenID, &secFullID, &secLTTHID, &lab1, &lab2, &holdLTTHID); err != nil {
		t.Fatalf("seed recovery property fixture: %v", err)
	}
	if _, err := env.ownerPool.Exec(ctx, `
		UPDATE registration.registration_periods
		SET opens_at = now() - interval '1 hour', closes_at = now() + interval '2 hours'
		WHERE semester_id = $1 AND phase = 'official'
	`, semID); err != nil {
		t.Fatalf("open official period: %v", err)
	}

	_, sv1Tok := env.createUserAndLogin(ctx, t, "rec_sv1", &stuID, "student")
	_, sv2Tok := env.createUserAndLogin(ctx, t, "rec_sv2", &otherStuID, "student")

	type statusBody struct {
		RequestID  string               `json:"request_id"`
		Found      bool                 `json:"found"`
		Operation  string               `json:"operation"`
		Status     string               `json:"status"`
		HTTPStatus int16                `json:"http_status"`
		Receipt    *ruleReceipt         `json:"receipt"`
		Error      *httpx.ErrorResponse `json:"error"`
	}

	var iterSeq uint64
	prop := func(mode uint8, variant uint8, uppercaseReplay bool) bool {
		iterSeq++
		reqUUID := fmt.Sprintf("%08x-%04x-4%03x-8%03x-%012x", iterSeq, iterSeq&0xffff, iterSeq&0xfff, (iterSeq>>12)&0xfff, iterSeq)
		replayUUID := reqUUID
		if uppercaseReplay {
			replayUUID = strings.ToUpper(reqUUID)
		}

		var (
			initOp          string
			initPayload     string
			replayPayload   string
			mismatchPayload string
			crossOpMethod   string
			crossOpPayload  string
			wantInitHTTP    int
			wantCode        string
			wantTurnNil     bool
			cleanupEnrollID *int64
		)

		switch mode % 5 {
		case 0: // Accepted plain register -> 200 completed
			initOp = "register"
			initPayload = fmt.Sprintf(`{"section_id":%d,"request_id":%q}`, secOpenID, reqUUID)
			replayPayload = fmt.Sprintf(`{"section_id":%d,"request_id":%q}`, secOpenID, replayUUID)
			mismatchPayload = fmt.Sprintf(`{"section_id":%d,"request_id":%q}`, secFullID, reqUUID)
			crossOpMethod = "/api/v1/registrations/cancel"
			crossOpPayload = fmt.Sprintf(`{"enrollment_id":%d,"request_id":%q}`, holdLTTHID, reqUUID)
			wantInitHTTP = http.StatusOK
			wantCode = "00000"
		case 1: // Full section register -> 409 P1005 with receipt
			initOp = "register"
			initPayload = fmt.Sprintf(`{"section_id":%d,"request_id":%q}`, secFullID, reqUUID)
			replayPayload = fmt.Sprintf(`{"section_id":%d,"request_id":%q}`, secFullID, replayUUID)
			mismatchPayload = fmt.Sprintf(`{"section_id":%d,"request_id":%q}`, secOpenID, reqUUID)
			crossOpMethod = "/api/v1/registrations/cancel"
			crossOpPayload = fmt.Sprintf(`{"enrollment_id":%d,"request_id":%q}`, holdLTTHID, reqUUID)
			wantInitHTTP = http.StatusConflict
			wantCode = "P1005"
		case 2: // Switch lab with existing_id hitting full lab2 -> 409 P1006, mismatch existing_id -> P1024
			initOp = "register"
			initPayload = fmt.Sprintf(`{"section_id":%d,"lab_id":%d,"existing_id":%d,"request_id":%q}`, secLTTHID, lab2, holdLTTHID, reqUUID)
			replayPayload = fmt.Sprintf(`{"section_id":%d,"lab_id":%d,"existing_id":%d,"request_id":%q}`, secLTTHID, lab2, holdLTTHID, replayUUID)
			mismatchPayload = fmt.Sprintf(`{"section_id":%d,"lab_id":%d,"existing_id":%d,"request_id":%q}`, secLTTHID, lab2, holdLTTHID+1, reqUUID)
			crossOpMethod = "/api/v1/registrations/cancel"
			crossOpPayload = fmt.Sprintf(`{"enrollment_id":%d,"request_id":%q}`, holdLTTHID, reqUUID)
			wantInitHTTP = http.StatusConflict
			wantCode = "P1006"
		case 3: // Pre-receipt rejection (P1018 missing existing_id OR P1020 missing section) -> turn_no nil & persisted
			initOp = "register"
			if variant%2 == 0 {
				initPayload = fmt.Sprintf(`{"section_id":%d,"lab_id":%d,"request_id":%q}`, secLTTHID, lab2, reqUUID)
				replayPayload = fmt.Sprintf(`{"section_id":%d,"lab_id":%d,"request_id":%q}`, secLTTHID, lab2, replayUUID)
				mismatchPayload = fmt.Sprintf(`{"section_id":%d,"lab_id":%d,"request_id":%q}`, secLTTHID, lab1, reqUUID)
				wantCode = "P1018"
			} else {
				initPayload = fmt.Sprintf(`{"section_id":9999999,"request_id":%q}`, reqUUID)
				replayPayload = fmt.Sprintf(`{"section_id":9999999,"request_id":%q}`, replayUUID)
				mismatchPayload = fmt.Sprintf(`{"section_id":9999998,"request_id":%q}`, reqUUID)
				wantCode = "P1020"
			}
			crossOpMethod = "/api/v1/registrations/cancel"
			crossOpPayload = fmt.Sprintf(`{"enrollment_id":%d,"request_id":%q}`, holdLTTHID, reqUUID)
			wantInitHTTP = http.StatusConflict
			wantTurnNil = true
		default: // Cancel: active (via fresh setup on secOpenID) or non-existent inactive -> P1018 persisted
			initOp = "cancel"
			if variant%2 == 0 {
				prepW := doJSONRequest(env.router, http.MethodPost, "/api/v1/registrations", fmt.Sprintf(`{"section_id":%d}`, secOpenID), sv1Tok)
				if prepW.Code != http.StatusOK {
					t.Logf("prep register failed: %d %s", prepW.Code, prepW.Body.String())
					return false
				}
				targetID := *decodeJSON[ruleReceipt](t, prepW).EnrollmentID
				initPayload = fmt.Sprintf(`{"enrollment_id":%d,"request_id":%q}`, targetID, reqUUID)
				replayPayload = fmt.Sprintf(`{"enrollment_id":%d,"request_id":%q}`, targetID, replayUUID)
				mismatchPayload = fmt.Sprintf(`{"enrollment_id":%d,"request_id":%q}`, targetID+1, reqUUID)
				wantInitHTTP = http.StatusNoContent
				wantCode = "00000"
			} else {
				initPayload = fmt.Sprintf(`{"enrollment_id":9999999,"request_id":%q}`, reqUUID)
				replayPayload = fmt.Sprintf(`{"enrollment_id":9999999,"request_id":%q}`, replayUUID)
				mismatchPayload = fmt.Sprintf(`{"enrollment_id":9999998,"request_id":%q}`, reqUUID)
				wantInitHTTP = http.StatusConflict
				wantCode = "P1018"
			}
			crossOpMethod = "/api/v1/registrations"
			crossOpPayload = fmt.Sprintf(`{"section_id":%d,"request_id":%q}`, secOpenID, reqUUID)
			wantTurnNil = true
		}

		writePath := "/api/v1/registrations"
		if initOp == "cancel" {
			writePath = "/api/v1/registrations/cancel"
		}

		w1 := doJSONRequest(env.router, http.MethodPost, writePath, initPayload, sv1Tok)
		if w1.Code != wantInitHTTP {
			t.Logf("mode=%d init status=%d want=%d body=%s", mode%5, w1.Code, wantInitHTTP, w1.Body.String())
			return false
		}
		var firstTurnNo int64
		if initOp == "register" && !wantTurnNil {
			rec1 := decodeJSON[ruleReceipt](t, w1)
			if rec1.ResultCode != wantCode {
				t.Logf("mode=%d init result_code=%q want=%q", mode%5, rec1.ResultCode, wantCode)
				return false
			}
			firstTurnNo = rec1.TurnNo
			cleanupEnrollID = rec1.EnrollmentID
		} else if wantInitHTTP == http.StatusConflict {
			if errResp := decodeJSON[httpx.ErrorResponse](t, w1); errResp.Code != wantCode {
				t.Logf("mode=%d init error=%q want=%q", mode%5, errResp.Code, wantCode)
				return false
			}
		}

		// Clean up active open-section enrollment at exit regardless of checks below.
		if cleanupEnrollID != nil {
			defer func(eid int64) {
				_ = doJSONRequest(env.router, http.MethodPost, "/api/v1/registrations/cancel", fmt.Sprintf(`{"enrollment_id":%d}`, eid), sv1Tok)
			}(*cleanupEnrollID)
		}

		// 1. Exact replay (including uppercase UUID variant) must return identical outcome.
		wReplay := doJSONRequest(env.router, http.MethodPost, writePath, replayPayload, sv1Tok)
		if wReplay.Code != wantInitHTTP {
			t.Logf("mode=%d replay status=%d want=%d body=%s", mode%5, wReplay.Code, wantInitHTTP, wReplay.Body.String())
			return false
		}
		if initOp == "register" && !wantTurnNil {
			recR := decodeJSON[ruleReceipt](t, wReplay)
			if recR.TurnNo != firstTurnNo || recR.ResultCode != wantCode {
				t.Logf("mode=%d replay receipt mismatch: %+v vs turn %d", mode%5, recR, firstTurnNo)
				return false
			}
		} else if wantInitHTTP == http.StatusConflict {
			if errResp := decodeJSON[httpx.ErrorResponse](t, wReplay); errResp.Code != wantCode {
				return false
			}
		}

		// 2. Payload mismatch (same operation, different param) & cross-operation reuse MUST fail with 409 P1024.
		wMismatch := doJSONRequest(env.router, http.MethodPost, writePath, mismatchPayload, sv1Tok)
		if wMismatch.Code != http.StatusConflict || decodeJSON[httpx.ErrorResponse](t, wMismatch).Code != "P1024" {
			t.Logf("mode=%d param mismatch got %d %s", mode%5, wMismatch.Code, wMismatch.Body.String())
			return false
		}
		wCross := doJSONRequest(env.router, http.MethodPost, crossOpMethod, crossOpPayload, sv1Tok)
		if wCross.Code != http.StatusConflict || decodeJSON[httpx.ErrorResponse](t, wCross).Code != "P1024" {
			t.Logf("mode=%d cross-op got %d %s", mode%5, wCross.Code, wCross.Body.String())
			return false
		}

		// 3. Status lookup matches original persisted outcome cleanly and stays isolated from sv2.
		wStatus := doJSONRequest(env.router, http.MethodGet, "/api/v1/registrations/requests/"+replayUUID, "", sv1Tok)
		if wStatus.Code != http.StatusOK {
			return false
		}
		st := decodeJSON[statusBody](t, wStatus)
		if !st.Found || st.RequestID != reqUUID || st.Operation != initOp || st.HTTPStatus != int16(wantInitHTTP) {
			t.Logf("mode=%d status mismatch: %+v", mode%5, st)
			return false
		}
		if initOp == "register" && !wantTurnNil {
			if st.Receipt == nil || st.Receipt.TurnNo != firstTurnNo || st.Receipt.ResultCode != wantCode || st.Error != nil {
				return false
			}
		} else if wantInitHTTP == http.StatusConflict {
			if st.Receipt != nil || st.Error == nil || st.Error.Code != wantCode {
				return false
			}
		} else {
			if st.Receipt != nil || st.Error != nil || st.Status != "completed" {
				return false
			}
		}

		wOther := doJSONRequest(env.router, http.MethodGet, "/api/v1/registrations/requests/"+reqUUID, "", sv2Tok)
		if wOther.Code != http.StatusOK || decodeJSON[statusBody](t, wOther).Found {
			return false
		}
		return true
	}

	if err := quick.Check(prop, &quick.Config{MaxCount: 30}); err != nil {
		t.Fatalf("idempotency & pre-receipt property failed: %v", err)
	}
	env.assertZeroMismatches(ctx, t)
}

func TestPropertyMyEnrollmentDetailsPreservesCancelledHistoryIntegration(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()

	env := setupRuleEnv(ctx, t, 8, 4)

	var stuID, semID, sec1ID, sec2ID int64
	if err := env.ownerPool.QueryRow(ctx, `
		WITH f AS (INSERT INTO academic.faculties(code, name) VALUES ('EDF', 'CNTT') RETURNING id),
		     m AS (INSERT INTO academic.majors(faculty_id, code, name) SELECT id, 'EDM', 'KTPM' FROM f RETURNING id),
		     k AS (INSERT INTO academic.cohorts(code, admission_year) VALUES ('EDK', 2025) RETURNING id),
		     s AS (INSERT INTO academic.students(student_code, full_name, cohort_id, major_id) SELECT 'EDSV', 'Detail Prop', k.id, m.id FROM k, m RETURNING id),
		     sem AS (INSERT INTO scheduling.semesters(code, default_max_credits) VALUES ('ED-251', 21) RETURNING id),
		     c1 AS (INSERT INTO catalog.courses(code, name, credits, is_common) VALUES ('ED101', 'Course 1', 3, true) RETURNING id),
		     c2 AS (INSERT INTO catalog.courses(code, name, credits, is_common) VALUES ('ED102', 'Course 2', 4, true) RETURNING id),
		     o1 AS (INSERT INTO scheduling.course_offerings(course_id, semester_id) SELECT id, (SELECT id FROM sem) FROM c1 RETURNING id),
		     o2 AS (INSERT INTO scheduling.course_offerings(course_id, semester_id) SELECT id, (SELECT id FROM sem) FROM c2 RETURNING id),
		     s1 AS (INSERT INTO scheduling.sections(offering_id, code, capacity, has_lab) SELECT id, 'L01', 10, false FROM o1 RETURNING id),
		     s2 AS (INSERT INTO scheduling.sections(offering_id, code, capacity, has_lab) SELECT id, 'L01', 10, false FROM o2 RETURNING id)
		SELECT (SELECT id FROM s), (SELECT id FROM sem), (SELECT id FROM s1), (SELECT id FROM s2)
	`).Scan(&stuID, &semID, &sec1ID, &sec2ID); err != nil {
		t.Fatalf("seed enrollment history fixture: %v", err)
	}
	if _, err := env.ownerPool.Exec(ctx, `
		UPDATE registration.registration_periods
		SET opens_at = now() - interval '1 hour', closes_at = now() + interval '2 hours'
		WHERE semester_id = $1 AND phase = 'official'
	`, semID); err != nil {
		t.Fatalf("open official period: %v", err)
	}

	_, tok := env.createUserAndLogin(ctx, t, "ed_prop_sv", &stuID, "student")

	var expectedHistory []string
	var active1, active2 *int64

	prop := func(pickSecond, doCancel bool) bool {
		targetSec := sec1ID
		targetActive := &active1
		if pickSecond {
			targetSec = sec2ID
			targetActive = &active2
		}

		if doCancel && *targetActive != nil {
			w := doJSONRequest(env.router, http.MethodPost, "/api/v1/registrations/cancel", fmt.Sprintf(`{"enrollment_id":%d}`, **targetActive), tok)
			if w.Code != http.StatusNoContent {
				t.Logf("cancel failed: %d %s", w.Code, w.Body.String())
				return false
			}
			*targetActive = nil
		} else if !doCancel && *targetActive == nil {
			w := doJSONRequest(env.router, http.MethodPost, "/api/v1/registrations", fmt.Sprintf(`{"section_id":%d}`, targetSec), tok)
			if w.Code != http.StatusOK {
				t.Logf("register failed: %d %s", w.Code, w.Body.String())
				return false
			}
			rec := decodeJSON[ruleReceipt](t, w)
			*targetActive = rec.EnrollmentID
			expectedHistory = append(expectedHistory, fmt.Sprintf("%d", *rec.EnrollmentID))
		}

		wActive := doJSONRequest(env.router, http.MethodGet, fmt.Sprintf("/api/v1/enrollments?semester_id=%d", semID), "", tok)
		wDetails := doJSONRequest(env.router, http.MethodGet, fmt.Sprintf("/api/v1/enrollments/details?semester_id=%d", semID), "", tok)
		if wActive.Code != http.StatusOK || wDetails.Code != http.StatusOK {
			return false
		}
		var activeResp struct {
			Items []struct {
				EnrollmentID int64  `json:"enrollment_id"`
				Status       string `json:"status"`
			} `json:"items"`
		}
		var detailResp struct {
			Items []struct {
				EnrollmentID int64  `json:"enrollment_id"`
				Status       string `json:"status"`
			} `json:"items"`
		}
		if err := json.Unmarshal(wActive.Body.Bytes(), &activeResp); err != nil {
			return false
		}
		if err := json.Unmarshal(wDetails.Body.Bytes(), &detailResp); err != nil {
			return false
		}

		wantActiveCount := 0
		if active1 != nil {
			wantActiveCount++
		}
		if active2 != nil {
			wantActiveCount++
		}
		gotEnrollmentsActive := 0
		for _, item := range activeResp.Items {
			if item.Status == "active" {
				gotEnrollmentsActive++
			}
		}
		gotDetailsActive := 0
		for _, item := range detailResp.Items {
			if item.Status == "active" {
				gotDetailsActive++
			}
		}
		if len(activeResp.Items) != len(expectedHistory) ||
			len(detailResp.Items) != len(expectedHistory) ||
			gotEnrollmentsActive != wantActiveCount ||
			gotDetailsActive != wantActiveCount {
			t.Logf("history mismatch: len(activeResp)=%d len(details)=%d wantHistory=%d gotActive=(%d,%d) wantActive=%d",
				len(activeResp.Items), len(detailResp.Items), len(expectedHistory), gotEnrollmentsActive, gotDetailsActive, wantActiveCount)
			return false
		}
		for i := range detailResp.Items {
			if activeResp.Items[i].EnrollmentID != detailResp.Items[i].EnrollmentID ||
				activeResp.Items[i].Status != detailResp.Items[i].Status {
				return false
			}
		}
		return true
	}

	if err := quick.Check(prop, &quick.Config{MaxCount: 25}); err != nil {
		t.Fatalf("enrollment history property failed: %v", err)
	}
	env.assertZeroMismatches(ctx, t)
}
