//go:build integration

package server

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"testing/quick"
	"time"
)

func TestPropertyOfferingsSearchEscapesWildcardsAndCountsAccuratelyIntegration(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()

	env := setupRuleEnv(ctx, t, 8, 4)

	var stuID, semID int64
	if err := env.ownerPool.QueryRow(ctx, `
		WITH f AS (INSERT INTO academic.faculties(code, name) VALUES ('PF', 'CNTT') RETURNING id),
		     m AS (INSERT INTO academic.majors(faculty_id, code, name) SELECT id, 'PM', 'KTPM' FROM f RETURNING id),
		     k AS (INSERT INTO academic.cohorts(code, admission_year) VALUES ('KP25', 2025) RETURNING id),
		     s AS (INSERT INTO academic.students(student_code, full_name, cohort_id, major_id) SELECT 'SVP01', 'Prop Student', k.id, m.id FROM k, m RETURNING id),
		     sem AS (INSERT INTO scheduling.semesters(code, default_max_credits) VALUES ('PROP-251', 21) RETURNING id),
		     c1 AS (INSERT INTO catalog.courses(code, name, credits, is_common) VALUES ('LIKE%100', 'Special _ Course\\A', 4, true) RETURNING id),
		     c2 AS (INSERT INTO catalog.courses(code, name, credits, is_common) VALUES ('PLAIN200', 'Regular Data Structures', 3, true) RETURNING id),
		     o1 AS (INSERT INTO scheduling.course_offerings(course_id, semester_id) SELECT c1.id, sem.id FROM c1, sem RETURNING id),
		     o2 AS (INSERT INTO scheduling.course_offerings(course_id, semester_id) SELECT c2.id, sem.id FROM c2, sem RETURNING id),
		     sec1 AS (INSERT INTO scheduling.sections(offering_id, code, capacity, has_lab) SELECT id, 'L01', 2, true FROM o1 RETURNING id),
		     l1 AS (INSERT INTO scheduling.lab_sections(section_id, code, capacity) SELECT id, 'TH1', 3 FROM sec1 RETURNING id),
		     l2 AS (INSERT INTO scheduling.lab_sections(section_id, code, capacity) SELECT id, 'TH2', 4 FROM sec1 RETURNING id),
		     sec2 AS (INSERT INTO scheduling.sections(offering_id, code, capacity, has_lab) SELECT id, 'L01', 5, false FROM o2 RETURNING id)
		SELECT (SELECT id FROM s), (SELECT id FROM sem)
	`).Scan(&stuID, &semID); err != nil {
		t.Fatalf("seed integration property fixture: %v", err)
	}

	_, tok := env.createUserAndLogin(ctx, t, "prop_sv", &stuID, "student")

	type fixtureCourse struct {
		code  string
		name  string
		seats int32
	}
	fixtures := []fixtureCourse{
		// sec cap 2 < sum(lab 3+4) => 2 (never double-counted as 7!)
		{code: "LIKE%100", name: `Special _ Course\A`, seats: 2},
		{code: "PLAIN200", name: "Regular Data Structures", seats: 5},
	}

	tokens := []string{"%", "_", `\`, "like%", "_ course", "regular", "100", "nonexistent", "'", "data"}

	prop := func(tIdx, pIdx uint8, rawPage uint8) bool {
		q := tokens[int(tIdx)%len(tokens)]
		if pIdx%3 == 0 {
			q = "  " + q + "  "
		}
		page := int(rawPage%5) + 1

		path := fmt.Sprintf("/api/v1/semesters/%d/offerings?q=%s&page=%d&page_size=1", semID, url.QueryEscape(q), page)
		w := doJSONRequest(env.router, http.MethodGet, path, "", tok)
		if w.Code != http.StatusOK {
			t.Logf("unexpected status %d for q=%q: %s", w.Code, q, w.Body.String())
			return false
		}
		resp := decodeJSON[struct {
			Items []struct {
				CourseCode     string `json:"course_code"`
				CourseName     string `json:"course_name"`
				AvailableSeats int32  `json:"available_seats"`
			} `json:"items"`
			Total int64 `json:"total"`
			Page  int32 `json:"page"`
		}](t, w)

		needle := strings.ToLower(strings.TrimSpace(q))
		var expectedTotal int64
		expectedSeats := map[string]int32{}
		for _, fx := range fixtures {
			if needle == "" || strings.Contains(strings.ToLower(fx.code), needle) || strings.Contains(strings.ToLower(fx.name), needle) {
				expectedTotal++
				expectedSeats[fx.code] = fx.seats
			}
		}

		if resp.Total != expectedTotal || int(resp.Page) != page {
			t.Logf("q=%q page=%d total=%d want=%d", q, page, resp.Total, expectedTotal)
			return false
		}
		for _, item := range resp.Items {
			wantSeats, ok := expectedSeats[item.CourseCode]
			if !ok || item.AvailableSeats != wantSeats {
				t.Logf("q=%q returned unexpected item %+v (expected matches=%v)", q, item, expectedSeats)
				return false
			}
		}
		return true
	}

	if err := quick.Check(prop, &quick.Config{MaxCount: 40}); err != nil {
		t.Fatalf("integration property failed: %v", err)
	}
}

func TestPropertyOfferingsPaginationMatchesUnpaginatedOracleIntegration(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()

	env := setupRuleEnv(ctx, t, 8, 4)

	var stuID, semID int64
	if err := env.ownerPool.QueryRow(ctx, `
		WITH f AS (INSERT INTO academic.faculties(code, name) VALUES ('PGF', 'CNTT') RETURNING id),
		     m AS (INSERT INTO academic.majors(faculty_id, code, name) SELECT id, 'PGM', 'KTPM' FROM f RETURNING id),
		     k AS (INSERT INTO academic.cohorts(code, admission_year) VALUES ('PGK', 2025) RETURNING id),
		     s AS (INSERT INTO academic.students(student_code, full_name, cohort_id, major_id) SELECT 'PGSV1', 'Page Prop Student', k.id, m.id FROM k, m RETURNING id),
		     occ AS (INSERT INTO academic.students(student_code, full_name, cohort_id, major_id) SELECT 'PGSV2', 'Seat Occupant', k.id, m.id FROM k, m RETURNING id),
		     sem AS (INSERT INTO scheduling.semesters(code, default_max_credits) VALUES ('PAGE-251', 21) RETURNING id),
		     c1 AS (INSERT INTO catalog.courses(code, name, credits, is_common) VALUES ('CS101', 'Alpha Algorithms', 4, true) RETURNING id),
		     c2 AS (INSERT INTO catalog.courses(code, name, credits, is_common) VALUES ('CS102', 'Alpha Systems', 3, true) RETURNING id),
		     c3 AS (INSERT INTO catalog.courses(code, name, credits, is_common) VALUES ('CS103', 'Beta Compilers', 4, true) RETURNING id),
		     c4 AS (INSERT INTO catalog.courses(code, name, credits, is_common) VALUES ('CS104', 'Alpha Networks', 3, true) RETURNING id),
		     c5 AS (INSERT INTO catalog.courses(code, name, credits, is_common) VALUES ('CS105', 'Gamma Security', 3, true) RETURNING id),
		     o1 AS (INSERT INTO scheduling.course_offerings(course_id, semester_id) SELECT id, (SELECT id FROM sem) FROM c1 RETURNING id),
		     o2 AS (INSERT INTO scheduling.course_offerings(course_id, semester_id) SELECT id, (SELECT id FROM sem) FROM c2 RETURNING id),
		     o3 AS (INSERT INTO scheduling.course_offerings(course_id, semester_id) SELECT id, (SELECT id FROM sem) FROM c3 RETURNING id),
		     o4 AS (INSERT INTO scheduling.course_offerings(course_id, semester_id) SELECT id, (SELECT id FROM sem) FROM c4 RETURNING id),
		     o5 AS (INSERT INTO scheduling.course_offerings(course_id, semester_id) SELECT id, (SELECT id FROM sem) FROM c5 RETURNING id),
		     sec1 AS (INSERT INTO scheduling.sections(offering_id, code, capacity, has_lab) SELECT id, 'L01', 4, true FROM o1 RETURNING id),
		     l1 AS (INSERT INTO scheduling.lab_sections(section_id, code, capacity) SELECT id, 'TH1', 3 FROM sec1 RETURNING id),
		     l2 AS (INSERT INTO scheduling.lab_sections(section_id, code, capacity) SELECT id, 'TH2', 3 FROM sec1 RETURNING id),
		     sec2 AS (INSERT INTO scheduling.sections(offering_id, code, capacity, has_lab) SELECT id, 'L01', 2, false FROM o2 RETURNING id),
		     sec3 AS (INSERT INTO scheduling.sections(offering_id, code, capacity, has_lab) SELECT id, 'L01', 3, false FROM o3 RETURNING id),
		     sec4 AS (INSERT INTO scheduling.sections(offering_id, code, capacity, has_lab) SELECT id, 'L01', 5, false FROM o4 RETURNING id),
		     sec5 AS (INSERT INTO scheduling.sections(offering_id, code, capacity, has_lab) SELECT id, 'L01', 1, false FROM o5 RETURNING id),
		     enr2 AS (
		         INSERT INTO registration.enrollments(student_id, offering_id, section_id, credits, is_free_elective, status)
		         SELECT (SELECT id FROM occ), (SELECT id FROM o2), (SELECT id FROM sec2), 3, false, 'active'
		         RETURNING id
		     ),
		     upd2 AS (UPDATE scheduling.sections SET current_enrollment = 1 WHERE id = (SELECT id FROM sec2))
		SELECT (SELECT id FROM s), (SELECT id FROM sem)
	`).Scan(&stuID, &semID); err != nil {
		t.Fatalf("seed pagination property fixture: %v", err)
	}

	_, tok := env.createUserAndLogin(ctx, t, "page_prop_sv", &stuID, "student")

	type offeringItem struct {
		OfferingID     int64  `json:"offering_id"`
		CourseCode     string `json:"course_code"`
		SectionCount   int32  `json:"section_count"`
		AvailableSeats int32  `json:"available_seats"`
	}
	type offeringPage struct {
		Items    []offeringItem `json:"items"`
		Page     int32          `json:"page"`
		PageSize int32          `json:"page_size"`
		Total    int64          `json:"total"`
	}

	queries := []string{"", "alpha", "cs1", "beta", "missing"}
	prop := func(qIdx, rawPage, rawPageSize uint8) bool {
		q := queries[int(qIdx)%len(queries)]
		page := int(rawPage%8) + 1
		pageSize := int(rawPageSize%5) + 1

		oraclePath := fmt.Sprintf("/api/v1/semesters/%d/offerings?q=%s&page=1&page_size=100", semID, url.QueryEscape(q))
		oracleW := doJSONRequest(env.router, http.MethodGet, oraclePath, "", tok)
		if oracleW.Code != http.StatusOK {
			t.Logf("oracle status %d: %s", oracleW.Code, oracleW.Body.String())
			return false
		}
		oracle := decodeJSON[offeringPage](t, oracleW)

		pagePath := fmt.Sprintf("/api/v1/semesters/%d/offerings?q=%s&page=%d&page_size=%d", semID, url.QueryEscape(q), page, pageSize)
		w := doJSONRequest(env.router, http.MethodGet, pagePath, "", tok)
		if w.Code != http.StatusOK {
			t.Logf("paged status %d: %s", w.Code, w.Body.String())
			return false
		}
		got := decodeJSON[offeringPage](t, w)

		if got.Total != oracle.Total || got.Total != int64(len(oracle.Items)) {
			t.Logf("total mismatch q=%q page=%d size=%d got=%d oracle=%d len=%d", q, page, pageSize, got.Total, oracle.Total, len(oracle.Items))
			return false
		}
		offset := (page - 1) * pageSize
		var wantSlice []offeringItem
		if offset < len(oracle.Items) {
			end := offset + pageSize
			if end > len(oracle.Items) {
				end = len(oracle.Items)
			}
			wantSlice = oracle.Items[offset:end]
		}
		if len(got.Items) != len(wantSlice) {
			t.Logf("slice len mismatch q=%q page=%d size=%d got=%d want=%d", q, page, pageSize, len(got.Items), len(wantSlice))
			return false
		}
		for i := range wantSlice {
			if got.Items[i] != wantSlice[i] {
				t.Logf("item[%d] mismatch: got=%+v want=%+v", i, got.Items[i], wantSlice[i])
				return false
			}
		}
		return true
	}

	if err := quick.Check(prop, &quick.Config{MaxCount: 40}); err != nil {
		t.Fatalf("pagination parity property failed: %v", err)
	}
}
