//go:build integration

package server

import (
	"context"
	"fmt"
	"net/http"
	"sync"
	"testing"
	"time"
)

func TestConcurrentHotSectionRaceIntegration(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	env := setupRuleEnv(ctx, t, 16, 4)

	var semID, secID, lab1ID, lab2ID int64
	if err := env.ownerPool.QueryRow(ctx, `
		WITH f AS (INSERT INTO academic.faculties(code, name) VALUES ('CF', 'Faculty') RETURNING id),
		     m AS (INSERT INTO academic.majors(faculty_id, code, name) SELECT id, 'CM', 'Major' FROM f RETURNING id),
		     k AS (INSERT INTO academic.cohorts(code, admission_year) VALUES ('CK', 2025) RETURNING id),
		     sem AS (INSERT INTO scheduling.semesters(code, default_max_credits) VALUES ('RACE-251', 21) RETURNING id),
		     c AS (INSERT INTO catalog.courses(code, name, credits, is_common) VALUES ('RACE-1', 'Race Course', 3, true) RETURNING id),
		     o AS (INSERT INTO scheduling.course_offerings(course_id, semester_id) SELECT c.id, sem.id FROM c, sem RETURNING id),
		     sec AS (INSERT INTO scheduling.sections(offering_id, code, capacity, has_lab) SELECT id, 'HOT-1', 5, true FROM o RETURNING id),
		     l1 AS (INSERT INTO scheduling.lab_sections(section_id, code, capacity) SELECT id, 'TH1', 3 FROM sec RETURNING id),
		     l2 AS (INSERT INTO scheduling.lab_sections(section_id, code, capacity) SELECT id, 'TH2', 2 FROM sec RETURNING id)
		SELECT (SELECT id FROM sem), (SELECT id FROM sec), (SELECT id FROM l1), (SELECT id FROM l2)
	`).Scan(&semID, &secID, &lab1ID, &lab2ID); err != nil {
		t.Fatalf("seed race fixture: %v", err)
	}
	if _, err := env.ownerPool.Exec(ctx, `
		UPDATE registration.registration_periods
		SET opens_at = now() - interval '1 hour', closes_at = now() + interval '1 hour'
		WHERE semester_id = $1 AND phase = 'official'
	`, semID); err != nil {
		t.Fatalf("open official: %v", err)
	}

	const totalStudents = 20
	tokens := make([]string, totalStudents)
	for i := range totalStudents {
		var stuID int64
		if err := env.ownerPool.QueryRow(ctx, `
			INSERT INTO academic.students(student_code, full_name, major_id, cohort_id)
			SELECT $1, $1, m.id, k.id
			FROM academic.majors m, academic.cohorts k
			WHERE m.code = 'CM' AND k.code = 'CK'
			RETURNING id
		`, fmt.Sprintf("RACE-%02d", i+1)).Scan(&stuID); err != nil {
			t.Fatalf("insert student %d: %v", i, err)
		}
		_, tokens[i] = env.createUserAndLogin(ctx, t, fmt.Sprintf("race_u_%02d", i+1), &stuID, "student")
	}

	var readyWG, doneWG sync.WaitGroup
	gate := make(chan struct{})
	statuses := make([]int, totalStudents)
	receipts := make([]ruleReceipt, totalStudents)

	readyWG.Add(totalStudents)
	doneWG.Add(totalStudents)
	for i := range totalStudents {
		go func(idx int) {
			defer doneWG.Done()
			labID := lab1ID
			if idx%2 == 1 {
				labID = lab2ID
			}
			body := fmt.Sprintf(`{"section_id":%d,"lab_id":%d}`, secID, labID)
			readyWG.Done()
			<-gate

			w := doJSONRequest(env.router, http.MethodPost, "/api/v1/registrations", body, tokens[idx])
			statuses[idx] = w.Code
			if w.Code == http.StatusOK || w.Code == http.StatusConflict {
				receipts[idx] = decodeJSON[ruleReceipt](t, w)
			}
		}(i)
	}

	readyWG.Wait()
	close(gate)
	doneWG.Wait()

	var acceptedCount, rejectedFullCount int
	turns := make(map[int64]bool, totalStudents)
	for i := range totalStudents {
		rec := receipts[i]
		if statuses[i] == http.StatusOK && rec.Accepted && rec.ResultCode == "00000" {
			acceptedCount++
		} else if statuses[i] == http.StatusConflict && !rec.Accepted && (rec.ResultCode == "P1005" || rec.ResultCode == "P1006") {
			rejectedFullCount++
		} else {
			t.Fatalf("unexpected result for worker %d: status=%d receipt=%+v", i, statuses[i], rec)
		}
		if rec.TurnNo <= 0 || turns[rec.TurnNo] {
			t.Fatalf("duplicate or non-positive turn_no for worker %d: %d", i, rec.TurnNo)
		}
		turns[rec.TurnNo] = true
	}
	if acceptedCount != 5 || rejectedFullCount != totalStudents-5 {
		t.Fatalf("accepted=%d rejectedFull=%d, want 5 and %d", acceptedCount, rejectedFullCount, totalStudents-5)
	}
	env.assertZeroMismatches(ctx, t)
}

func TestConcurrentBidirectionalSwitchNoDeadlockIntegration(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	env := setupRuleEnv(ctx, t, 16, 4)

	var stuAID, stuBID, semID, sec1ID, sec2ID int64
	if err := env.ownerPool.QueryRow(ctx, `
		WITH f AS (INSERT INTO academic.faculties(code, name) VALUES ('DF', 'Faculty') RETURNING id),
		     m AS (INSERT INTO academic.majors(faculty_id, code, name) SELECT id, 'DM', 'Major' FROM f RETURNING id),
		     k AS (INSERT INTO academic.cohorts(code, admission_year) VALUES ('DK', 2025) RETURNING id),
		     sa AS (INSERT INTO academic.students(student_code, full_name, major_id, cohort_id) SELECT 'DA', 'Stu A', m.id, k.id FROM m, k RETURNING id),
		     sb AS (INSERT INTO academic.students(student_code, full_name, major_id, cohort_id) SELECT 'DB', 'Stu B', m.id, k.id FROM m, k RETURNING id),
		     sem AS (INSERT INTO scheduling.semesters(code, default_max_credits) VALUES ('DL-251', 21) RETURNING id),
		     c AS (INSERT INTO catalog.courses(code, name, credits, is_common) VALUES ('DL-1', 'Deadlock Course', 3, true) RETURNING id),
		     o AS (INSERT INTO scheduling.course_offerings(course_id, semester_id) SELECT c.id, sem.id FROM c, sem RETURNING id),
		     s1 AS (INSERT INTO scheduling.sections(offering_id, code, capacity) SELECT id, 'S1', 2 FROM o RETURNING id),
		     s2 AS (INSERT INTO scheduling.sections(offering_id, code, capacity) SELECT id, 'S2', 2 FROM o RETURNING id)
		SELECT (SELECT id FROM sa), (SELECT id FROM sb), (SELECT id FROM sem), (SELECT id FROM s1), (SELECT id FROM s2)
	`).Scan(&stuAID, &stuBID, &semID, &sec1ID, &sec2ID); err != nil {
		t.Fatalf("seed bidirectional switch fixture: %v", err)
	}
	if _, err := env.ownerPool.Exec(ctx, `
		UPDATE registration.registration_periods
		SET opens_at = now() - interval '1 hour', closes_at = now() + interval '1 hour'
		WHERE semester_id = $1 AND phase = 'official'
	`, semID); err != nil {
		t.Fatalf("open official: %v", err)
	}

	_, tokA := env.createUserAndLogin(ctx, t, "dl_a", &stuAID, "student")
	_, tokB := env.createUserAndLogin(ctx, t, "dl_b", &stuBID, "student")

	wA := doJSONRequest(env.router, http.MethodPost, "/api/v1/registrations", fmt.Sprintf(`{"section_id":%d}`, sec1ID), tokA)
	wB := doJSONRequest(env.router, http.MethodPost, "/api/v1/registrations", fmt.Sprintf(`{"section_id":%d}`, sec2ID), tokB)
	if wA.Code != http.StatusOK || wB.Code != http.StatusOK {
		t.Fatalf("initial registrations failed: A=%d B=%d", wA.Code, wB.Code)
	}
	enrA := *decodeJSON[ruleReceipt](t, wA).EnrollmentID
	enrB := *decodeJSON[ruleReceipt](t, wB).EnrollmentID

	// Swap S1 <-> S2 concurrently across 5 rounds to exercise deterministic ORDER BY id FOR UPDATE locking.
	for round := range 5 {
		targetA, targetB := sec2ID, sec1ID
		if round%2 == 1 {
			targetA, targetB = sec1ID, sec2ID
		}

		var readyWG, doneWG sync.WaitGroup
		gate := make(chan struct{})
		res := make([]int, 2)
		bodies := []string{
			fmt.Sprintf(`{"section_id":%d,"existing_id":%d}`, targetA, enrA),
			fmt.Sprintf(`{"section_id":%d,"existing_id":%d}`, targetB, enrB),
		}
		toks := []string{tokA, tokB}

		readyWG.Add(2)
		doneWG.Add(2)
		for i := range 2 {
			go func(idx int) {
				defer doneWG.Done()
				readyWG.Done()
				<-gate
				w := doJSONRequest(env.router, http.MethodPost, "/api/v1/registrations", bodies[idx], toks[idx])
				res[idx] = w.Code
			}(i)
		}
		readyWG.Wait()
		close(gate)
		doneWG.Wait()

		if res[0] != http.StatusOK || res[1] != http.StatusOK {
			t.Fatalf("round %d concurrent swap failed: A=%d B=%d", round, res[0], res[1])
		}
	}

	env.assertZeroMismatches(ctx, t)
}

func TestConcurrentLoginSemaphoreIntegration(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	// Constrain MaxPasswordHashes to 2 so concurrent logins exercise 429 saturation cleanly against real authStore.
	env := setupRuleEnv(ctx, t, 4, 2)

	var stuID int64
	if err := env.ownerPool.QueryRow(ctx, `
		WITH f AS (INSERT INTO academic.faculties(code, name) VALUES ('LF', 'Faculty') RETURNING id),
		     m AS (INSERT INTO academic.majors(faculty_id, code, name) SELECT id, 'LM', 'Major' FROM f RETURNING id),
		     k AS (INSERT INTO academic.cohorts(code, admission_year) VALUES ('LK', 2025) RETURNING id),
		     s AS (INSERT INTO academic.students(student_code, full_name, major_id, cohort_id) SELECT 'L1', 'Stu L', m.id, k.id FROM m, k RETURNING id)
		SELECT id FROM s
	`).Scan(&stuID); err != nil {
		t.Fatalf("seed login concurrency fixture: %v", err)
	}
	env.createUserAndLogin(ctx, t, "login_burst", &stuID, "student")

	const workers = 8
	var readyWG, doneWG sync.WaitGroup
	gate := make(chan struct{})
	statuses := make([]int, workers)

	readyWG.Add(workers)
	doneWG.Add(workers)
	for i := range workers {
		go func(idx int) {
			defer doneWG.Done()
			body := fmt.Sprintf(`{"username":"login_burst","password":%q}`, env.pwd)
			readyWG.Done()
			<-gate
			statuses[idx] = doJSONRequest(env.router, http.MethodPost, "/api/v1/login", body, "").Code
		}(i)
	}
	readyWG.Wait()
	close(gate)
	doneWG.Wait()

	var okCount, rateLimitedCount int
	for i, code := range statuses {
		switch code {
		case http.StatusOK:
			okCount++
		case http.StatusTooManyRequests:
			rateLimitedCount++
		default:
			t.Fatalf("worker %d unexpected status %d (want 200 or 429)", i, code)
		}
	}
	if okCount == 0 {
		t.Fatalf("expected at least one 200 OK during concurrent logins, got statuses=%v", statuses)
	}
	if okCount+rateLimitedCount != workers {
		t.Fatalf("unexpected status distribution: %v", statuses)
	}
}
