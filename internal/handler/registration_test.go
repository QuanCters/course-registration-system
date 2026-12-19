package handler

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"course-registration-system/internal/dao"
	"course-registration-system/internal/database"
	"course-registration-system/internal/entity"
	"course-registration-system/internal/httpx"
	"course-registration-system/internal/middleware"
	"course-registration-system/internal/service"

	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"
)

func newRegistrationTestRouter(h *RegistrationHandler) *gin.Engine {
	r := gin.New()
	authed := r.Group("/api/v1", middleware.BearerAuth())
	authed.POST("/registrations", h.RequestSection)
	authed.POST("/registrations/cancel", h.CancelEnrollment)
	authed.GET("/registrations/requests/:requestId", h.GetRegistrationRequestStatus)
	authed.GET("/enrollments", h.ListMyEnrollments)
	authed.GET("/enrollments/details", h.ListMyEnrollmentDetails)
	authed.GET("/registrar/underfilled-sections", h.ListUnderfilledSections)
	authed.GET("/registrar/corequisite-reviews", h.ListCorequisiteReviews)
	authed.POST("/registrar/cancel-section", h.CancelUnderfilledSection)
	return r
}

func TestRequestSection(t *testing.T) {
	t.Run("missing bearer header returns 401", func(t *testing.T) {
		r := newRegistrationTestRouter(NewRegistrationHandler(service.NewRegistrationService(dao.NewRegistrationDAO(&fakeQuerier{}, &fakeDBTX{}))))

		req := httptest.NewRequest(http.MethodPost, "/api/v1/registrations", bytes.NewBufferString(`{"section_id":10}`))
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)

		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("status = %d, want %d (body=%s)", rec.Code, http.StatusUnauthorized, rec.Body.String())
		}
		if errResp := decodeErrorBody(t, rec.Body.Bytes()); errResp.Code != "unauthorized" {
			t.Fatalf("error code = %q, want unauthorized", errResp.Code)
		}
	})

	t.Run("missing session digest in context returns 401", func(t *testing.T) {
		h := NewRegistrationHandler(service.NewRegistrationService(dao.NewRegistrationDAO(&fakeQuerier{}, &fakeDBTX{})))
		r := gin.New()
		r.POST("/api/v1/registrations", h.RequestSection)

		req := httptest.NewRequest(http.MethodPost, "/api/v1/registrations", bytes.NewBufferString(`{"section_id":10}`))
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)

		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("status = %d, want %d (body=%s)", rec.Code, http.StatusUnauthorized, rec.Body.String())
		}
	})

	t.Run("validation rejects unknown student_id and non-positive IDs", func(t *testing.T) {
		token, _ := makeBearerToken(1)
		called := false
		db := &fakeDBTX{
			queryRowFn: func(context.Context, string, ...any) pgx.Row {
				called = true
				return fakeRow{scanFn: func(...any) error { return nil }}
			},
		}
		r := newRegistrationTestRouter(NewRegistrationHandler(service.NewRegistrationService(dao.NewRegistrationDAO(&fakeQuerier{}, db))))

		cases := []struct {
			name string
			body string
		}{
			{name: "student_id forbidden field", body: `{"student_id":2,"section_id":10}`},
			{name: "zero section_id", body: `{"section_id":0}`},
			{name: "negative section_id", body: `{"section_id":-1}`},
			{name: "zero lab_id", body: `{"section_id":10,"lab_id":0}`},
			{name: "negative lab_id", body: `{"section_id":10,"lab_id":-5}`},
			{name: "zero existing_id", body: `{"section_id":10,"existing_id":0}`},
			{name: "negative existing_id", body: `{"section_id":10,"existing_id":-3}`},
			{name: "empty body", body: ``},
			{name: "trailing json", body: `{"section_id":10}{}`},
		}

		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				req := httptest.NewRequest(http.MethodPost, "/api/v1/registrations", bytes.NewBufferString(tc.body))
				req.Header.Set("Authorization", "Bearer "+token)
				rec := httptest.NewRecorder()
				r.ServeHTTP(rec, req)

				if rec.Code != http.StatusBadRequest {
					t.Fatalf("status = %d, want %d (body=%s)", rec.Code, http.StatusBadRequest, rec.Body.String())
				}
				if errResp := decodeErrorBody(t, rec.Body.Bytes()); errResp.Code != "invalid_request" {
					t.Fatalf("error code = %q, want invalid_request", errResp.Code)
				}
			})
		}

		if called {
			t.Fatal("DB must not be called on invalid request payload")
		}
	})

	t.Run("accepted true returns 200 ReceiptResponse", func(t *testing.T) {
		token, expectedDigest := makeBearerToken(2)
		var gotSQL string
		var gotArgs []any

		db := &fakeDBTX{
			queryRowFn: func(_ context.Context, sql string, args ...any) pgx.Row {
				gotSQL = sql
				gotArgs = args
				return fakeRow{
					scanFn: func(dest ...any) error {
						turnNo := int64(42)
						*dest[0].(**int64) = &turnNo
						*dest[1].(*bool) = true
						*dest[2].(*string) = "00000"
						*dest[3].(*string) = "Thành công"
						eid := int64(9001)
						*dest[4].(**int64) = &eid
						*dest[5].(*pgtype.Text) = pgtype.Text{String: "2026.1", Valid: true}
						return nil
					},
				}
			},
		}
		r := newRegistrationTestRouter(NewRegistrationHandler(service.NewRegistrationService(dao.NewRegistrationDAO(&fakeQuerier{}, db))))

		req := httptest.NewRequest(http.MethodPost, "/api/v1/registrations", bytes.NewBufferString(`{"section_id":201,"lab_id":301,"existing_id":777}`))
		req.Header.Set("Authorization", "Bearer "+token)
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)

		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, want %d (body=%s)", rec.Code, http.StatusOK, rec.Body.String())
		}
		if gotSQL == "" || len(gotArgs) != 5 {
			t.Fatalf("unexpected query call: sql=%q args=%v", gotSQL, gotArgs)
		}
		if reqUUID, ok := gotArgs[4].(pgtype.UUID); !ok || reqUUID.Valid {
			t.Fatalf("requestIDArg = %v, want invalid pgtype.UUID", gotArgs[4])
		}
		if !bytes.Equal(gotArgs[0].([]byte), expectedDigest.Bytes()) {
			t.Fatalf("digest mismatch")
		}
		if gotArgs[1].(int64) != 201 {
			t.Fatalf("sectionID = %v, want 201", gotArgs[1])
		}
		if labPtr := gotArgs[2].(*int64); labPtr == nil || *labPtr != 301 {
			t.Fatalf("labArg = %v, want 301", gotArgs[2])
		}
		if existPtr := gotArgs[3].(*int64); existPtr == nil || *existPtr != 777 {
			t.Fatalf("existingArg = %v, want 777", gotArgs[3])
		}

		var resp receiptResponse
		if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
			t.Fatalf("unmarshal receipt: %v", err)
		}
		if resp.TurnNo != 42 || !resp.Accepted || resp.ResultCode != "00000" ||
			resp.Detail != "Thành công" || resp.EnrollmentID == nil || *resp.EnrollmentID != 9001 ||
			resp.PolicyCode != "2026.1" {
			t.Fatalf("unexpected receipt: %+v", resp)
		}
	})

	t.Run("accepted false returns 409 ReceiptResponse and handles NULL policy_code", func(t *testing.T) {
		token, _ := makeBearerToken(3)
		var gotArgs []any

		db := &fakeDBTX{
			queryRowFn: func(_ context.Context, _ string, args ...any) pgx.Row {
				gotArgs = args
				return fakeRow{
					scanFn: func(dest ...any) error {
						turnNo := int64(43)
						*dest[0].(**int64) = &turnNo
						*dest[1].(*bool) = false
						*dest[2].(*string) = "P1005"
						*dest[3].(*string) = "Lớp đã đầy"
						*dest[4].(**int64) = nil
						*dest[5].(*pgtype.Text) = pgtype.Text{Valid: false}
						return nil
					},
				}
			},
		}
		r := newRegistrationTestRouter(NewRegistrationHandler(service.NewRegistrationService(dao.NewRegistrationDAO(&fakeQuerier{}, db))))

		req := httptest.NewRequest(http.MethodPost, "/api/v1/registrations", bytes.NewBufferString(`{"section_id":202}`))
		req.Header.Set("Authorization", "Bearer "+token)
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)

		if rec.Code != http.StatusConflict {
			t.Fatalf("status = %d, want %d (body=%s)", rec.Code, http.StatusConflict, rec.Body.String())
		}
		if gotArgs[2].(*int64) != nil || gotArgs[3].(*int64) != nil {
			t.Fatalf("expected nil labArg and existingArg, got %v, %v", gotArgs[2], gotArgs[3])
		}

		var raw map[string]any
		if err := json.Unmarshal(rec.Body.Bytes(), &raw); err != nil {
			t.Fatalf("unmarshal raw receipt: %v", err)
		}
		if _, hasKey := raw["enrollment_id"]; !hasKey || raw["enrollment_id"] != nil {
			t.Fatalf("expected explicit enrollment_id: null, got %v", raw)
		}

		var resp receiptResponse
		if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
			t.Fatalf("unmarshal receipt: %v", err)
		}
		if resp.TurnNo != 43 || resp.Accepted || resp.ResultCode != "P1005" ||
			resp.Detail != "Lớp đã đầy" || resp.EnrollmentID != nil || resp.PolicyCode != "" {
			t.Fatalf("unexpected rejected receipt: %+v", resp)
		}
	})

	t.Run("pre-receipt pg errors map via WriteError without retrying 40001", func(t *testing.T) {
		token, _ := makeBearerToken(4)
		cases := []struct {
			name       string
			pgErr      *pgconn.PgError
			wantStatus int
			wantCode   string
		}{
			{
				name:       "P1020",
				pgErr:      &pgconn.PgError{Code: "P1020", Message: "Không tìm thấy lớp học phần"},
				wantStatus: http.StatusConflict,
				wantCode:   "P1020",
			},
			{
				name:       "P1018",
				pgErr:      &pgconn.PgError{Code: "P1018", Message: "Đổi nhóm phải gửi mã đăng ký đang giữ"},
				wantStatus: http.StatusConflict,
				wantCode:   "P1018",
			},
			{
				name:       "28000",
				pgErr:      &pgconn.PgError{Code: "28000", Message: "invalid session"},
				wantStatus: http.StatusUnauthorized,
				wantCode:   "unauthorized",
			},
			{
				name:       "42501",
				pgErr:      &pgconn.PgError{Code: "42501", Message: "forbidden"},
				wantStatus: http.StatusForbidden,
				wantCode:   "forbidden",
			},
			{
				name:       "40001 must not retry",
				pgErr:      &pgconn.PgError{Code: "40001", Message: "could not serialize access"},
				wantStatus: http.StatusConflict,
				wantCode:   "concurrency_conflict",
			},
		}

		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				attempts := 0
				db := &fakeDBTX{
					queryRowFn: func(context.Context, string, ...any) pgx.Row {
						attempts++
						return fakeRow{scanFn: func(...any) error { return tc.pgErr }}
					},
				}
				r := newRegistrationTestRouter(NewRegistrationHandler(service.NewRegistrationService(dao.NewRegistrationDAO(&fakeQuerier{}, db))))

				req := httptest.NewRequest(http.MethodPost, "/api/v1/registrations", bytes.NewBufferString(`{"section_id":201}`))
				req.Header.Set("Authorization", "Bearer "+token)
				rec := httptest.NewRecorder()
				r.ServeHTTP(rec, req)

				if rec.Code != tc.wantStatus {
					t.Fatalf("status = %d, want %d (body=%s)", rec.Code, tc.wantStatus, rec.Body.String())
				}
				if errResp := decodeErrorBody(t, rec.Body.Bytes()); errResp.Code != tc.wantCode {
					t.Fatalf("error code = %q, want %q", errResp.Code, tc.wantCode)
				}
				if attempts != 1 {
					t.Fatalf("attempts = %d, want 1 (RequestSection must not retry)", attempts)
				}
			})
		}
	})

	t.Run("null turn_no with result_code maps to 409 ErrorResponse", func(t *testing.T) {
		token, _ := makeBearerToken(40)
		db := &fakeDBTX{
			queryRowFn: func(context.Context, string, ...any) pgx.Row {
				return fakeRow{
					scanFn: func(dest ...any) error {
						*dest[0].(**int64) = nil
						*dest[1].(*bool) = false
						*dest[2].(*string) = "P1018"
						*dest[3].(*string) = "Đổi nhóm phải gửi mã đăng ký đang giữ"
						*dest[4].(**int64) = nil
						*dest[5].(*pgtype.Text) = pgtype.Text{Valid: false}
						return nil
					},
				}
			},
		}
		r := newRegistrationTestRouter(NewRegistrationHandler(service.NewRegistrationService(dao.NewRegistrationDAO(&fakeQuerier{}, db))))
		req := httptest.NewRequest(http.MethodPost, "/api/v1/registrations", bytes.NewBufferString(`{"section_id":201,"request_id":"11111111-1111-4111-8111-111111111111"}`))
		req.Header.Set("Authorization", "Bearer "+token)
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)
		if rec.Code != http.StatusConflict {
			t.Fatalf("status=%d, want 409 (%s)", rec.Code, rec.Body.String())
		}
		if errResp := decodeErrorBody(t, rec.Body.Bytes()); errResp.Code != "P1018" {
			t.Fatalf("code=%q, want P1018", errResp.Code)
		}
	})

	t.Run("write context timeout maps to 504 gateway_timeout", func(t *testing.T) {
		token, _ := makeBearerToken(41)
		db := &fakeDBTX{
			queryRowFn: func(ctx context.Context, _ string, _ ...any) pgx.Row {
				return fakeRow{scanFn: func(...any) error {
					<-ctx.Done()
					return ctx.Err()
				}}
			},
		}
		h := NewRegistrationHandlerWithTimeout(
			service.NewRegistrationService(dao.NewRegistrationDAO(&fakeQuerier{}, db)),
			15*time.Millisecond,
		)
		r := newRegistrationTestRouter(h)
		req := httptest.NewRequest(http.MethodPost, "/api/v1/registrations", bytes.NewBufferString(`{"section_id":201}`))
		req.Header.Set("Authorization", "Bearer "+token)
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)
		if rec.Code != http.StatusGatewayTimeout {
			t.Fatalf("status=%d, want 504 (%s)", rec.Code, rec.Body.String())
		}
		if errResp := decodeErrorBody(t, rec.Body.Bytes()); errResp.Code != "gateway_timeout" {
			t.Fatalf("code=%q, want gateway_timeout", errResp.Code)
		}
	})
}

func TestCancelEnrollment(t *testing.T) {
	t.Run("invalid enrollment_id returns 400", func(t *testing.T) {
		token, _ := makeBearerToken(5)
		called := false
		db := &fakeDBTX{
			queryRowFn: func(context.Context, string, ...any) pgx.Row {
				called = true
				return fakeRow{scanFn: func(...any) error { return nil }}
			},
		}
		r := newRegistrationTestRouter(NewRegistrationHandler(service.NewRegistrationService(dao.NewRegistrationDAO(&fakeQuerier{}, db))))

		for _, body := range []string{`{"enrollment_id":0}`, `{"enrollment_id":-9}`, `{"enrollment_id":1,"extra":true}`, ``} {
			req := httptest.NewRequest(http.MethodPost, "/api/v1/registrations/cancel", bytes.NewBufferString(body))
			req.Header.Set("Authorization", "Bearer "+token)
			rec := httptest.NewRecorder()
			r.ServeHTTP(rec, req)

			if rec.Code != http.StatusBadRequest {
				t.Fatalf("body=%s status = %d, want 400", body, rec.Code)
			}
		}
		if called {
			t.Fatal("CancelEnrollment must not be called on invalid payload")
		}
	})

	t.Run("success returns 204", func(t *testing.T) {
		token, expectedDigest := makeBearerToken(6)
		var gotArgs []any
		db := &fakeDBTX{
			queryRowFn: func(_ context.Context, _ string, args ...any) pgx.Row {
				gotArgs = args
				return fakeRow{scanFn: func(dest ...any) error {
					*dest[0].(*bool) = true
					*dest[1].(*string) = "00000"
					*dest[2].(*string) = "Thành công"
					return nil
				}}
			},
		}
		r := newRegistrationTestRouter(NewRegistrationHandler(service.NewRegistrationService(dao.NewRegistrationDAO(&fakeQuerier{}, db))))

		req := httptest.NewRequest(http.MethodPost, "/api/v1/registrations/cancel", bytes.NewBufferString(`{"enrollment_id":88}`))
		req.Header.Set("Authorization", "Bearer "+token)
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)

		if rec.Code != http.StatusNoContent {
			t.Fatalf("status = %d, want %d (body=%s)", rec.Code, http.StatusNoContent, rec.Body.String())
		}
		if rec.Body.Len() != 0 {
			t.Fatalf("expected empty body for 204, got %q", rec.Body.String())
		}
		if len(gotArgs) != 3 || !bytes.Equal(gotArgs[0].([]byte), expectedDigest.Bytes()) || gotArgs[1].(int64) != 88 {
			t.Fatalf("unexpected args: %+v", gotArgs)
		}
	})

	t.Run("rejected outcome and 40001 return 409 without retry", func(t *testing.T) {
		token, _ := makeBearerToken(7)
		for _, tc := range []struct {
			name     string
			wantCode string
			rowFn    func(dest ...any) error
		}{
			{
				name:     "persisted rejection P1018",
				wantCode: "P1018",
				rowFn: func(dest ...any) error {
					*dest[0].(*bool) = false
					*dest[1].(*string) = "P1018"
					*dest[2].(*string) = "Không có đăng ký phù hợp để hủy"
					return nil
				},
			},
			{
				name:     "40001 error",
				wantCode: "concurrency_conflict",
				rowFn: func(...any) error {
					return &pgconn.PgError{Code: "40001", Message: "conflict"}
				},
			},
		} {
			t.Run(tc.name, func(t *testing.T) {
				attempts := 0
				db := &fakeDBTX{
					queryRowFn: func(context.Context, string, ...any) pgx.Row {
						attempts++
						return fakeRow{scanFn: tc.rowFn}
					},
				}
				r := newRegistrationTestRouter(NewRegistrationHandler(service.NewRegistrationService(dao.NewRegistrationDAO(&fakeQuerier{}, db))))

				req := httptest.NewRequest(http.MethodPost, "/api/v1/registrations/cancel", bytes.NewBufferString(`{"enrollment_id":88}`))
				req.Header.Set("Authorization", "Bearer "+token)
				rec := httptest.NewRecorder()
				r.ServeHTTP(rec, req)

				if rec.Code != http.StatusConflict {
					t.Fatalf("status = %d, want 409 (%s)", rec.Code, rec.Body.String())
				}
				if attempts != 1 {
					t.Fatalf("attempts = %d, want 1", attempts)
				}
				if errResp := decodeErrorBody(t, rec.Body.Bytes()); errResp.Code != tc.wantCode {
					t.Fatalf("code=%q, want %q", errResp.Code, tc.wantCode)
				}
			})
		}
	})
}

func TestListMyEnrollments(t *testing.T) {
	t.Run("missing or non-positive semester_id returns 400", func(t *testing.T) {
		token, _ := makeBearerToken(8)
		called := false
		db := &fakeDBTX{
			queryFn: func(context.Context, string, ...any) (pgx.Rows, error) {
				called = true
				return nil, nil
			},
		}
		r := newRegistrationTestRouter(NewRegistrationHandler(service.NewRegistrationService(dao.NewRegistrationDAO(&fakeQuerier{}, db))))

		for _, target := range []string{"/api/v1/enrollments", "/api/v1/enrollments?semester_id=0", "/api/v1/enrollments?semester_id=-2", "/api/v1/enrollments?semester_id=abc"} {
			req := httptest.NewRequest(http.MethodGet, target, nil)
			req.Header.Set("Authorization", "Bearer "+token)
			rec := httptest.NewRecorder()
			r.ServeHTTP(rec, req)

			if rec.Code != http.StatusBadRequest {
				t.Fatalf("target=%s status = %d, want 400", target, rec.Code)
			}
		}
		if called {
			t.Fatal("DB must not be called on invalid semester_id")
		}
	})

	t.Run("empty list returns items empty array", func(t *testing.T) {
		token, expectedDigest := makeBearerToken(9)
		var gotArgs []any
		rows := &fakeRows{}
		db := &fakeDBTX{
			queryFn: func(_ context.Context, _ string, args ...any) (pgx.Rows, error) {
				gotArgs = args
				return rows, nil
			},
		}
		r := newRegistrationTestRouter(NewRegistrationHandler(service.NewRegistrationService(dao.NewRegistrationDAO(&fakeQuerier{}, db))))

		req := httptest.NewRequest(http.MethodGet, "/api/v1/enrollments?semester_id=5", nil)
		req.Header.Set("Authorization", "Bearer "+token)
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)

		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200 (body=%s)", rec.Code, rec.Body.String())
		}
		if rec.Body.String() != `{"items":[]}` {
			t.Fatalf("body = %s, want %s", rec.Body.String(), `{"items":[]}`)
		}
		if !rows.closed {
			t.Fatal("rows.Close() must be called")
		}
		if !bytes.Equal(gotArgs[0].([]byte), expectedDigest.Bytes()) || gotArgs[1].(int64) != 5 {
			t.Fatalf("unexpected args: %v", gotArgs)
		}
	})

	t.Run("returns items with nullable lab_id and retries 40001", func(t *testing.T) {
		token, _ := makeBearerToken(10)
		labID := int64(401)
		attempts := 0
		db := &fakeDBTX{
			queryFn: func(context.Context, string, ...any) (pgx.Rows, error) {
				attempts++
				if attempts == 1 {
					return nil, &pgconn.PgError{Code: "40001", Message: "retry me"}
				}
				if attempts == 2 {
					return &fakeRows{err: &pgconn.PgError{Code: "40001", Message: "rows err retry"}}, nil
				}
				return &fakeRows{
					rows: [][]any{
						{int64(1), int64(11), int64(101), (*int64)(nil), int16(3), "active"},
						{int64(2), int64(12), int64(102), &labID, int16(4), "active"},
					},
				}, nil
			},
		}
		r := newRegistrationTestRouter(NewRegistrationHandler(service.NewRegistrationService(dao.NewRegistrationDAO(&fakeQuerier{}, db))))

		req := httptest.NewRequest(http.MethodGet, "/api/v1/enrollments?semester_id=5", nil)
		req.Header.Set("Authorization", "Bearer "+token)
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)

		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200 (body=%s)", rec.Code, rec.Body.String())
		}
		if attempts != 3 {
			t.Fatalf("attempts = %d, want 3", attempts)
		}

		var resp myEnrollmentsResponse
		if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
			t.Fatalf("unmarshal: %v", err)
		}
		if len(resp.Items) != 2 || resp.Items[0].LabID != nil || resp.Items[1].LabID == nil || *resp.Items[1].LabID != 401 {
			t.Fatalf("unexpected items: %+v", resp.Items)
		}
	})

	t.Run("exhausted 40001 retries return 409 and 42501 returns 403 without retry", func(t *testing.T) {
		token, _ := makeBearerToken(10)

		attempts := 0
		db40001 := &fakeDBTX{
			queryFn: func(context.Context, string, ...any) (pgx.Rows, error) {
				attempts++
				return nil, &pgconn.PgError{Code: "40001", Message: "conflict"}
			},
		}
		r := newRegistrationTestRouter(NewRegistrationHandler(service.NewRegistrationService(dao.NewRegistrationDAO(&fakeQuerier{}, db40001))))
		req := httptest.NewRequest(http.MethodGet, "/api/v1/enrollments?semester_id=5", nil)
		req.Header.Set("Authorization", "Bearer "+token)
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)
		if rec.Code != http.StatusConflict || attempts != 3 {
			t.Fatalf("40001 status=%d attempts=%d, want 409 and 3", rec.Code, attempts)
		}

		attempts42501 := 0
		db42501 := &fakeDBTX{
			queryFn: func(context.Context, string, ...any) (pgx.Rows, error) {
				attempts42501++
				return nil, &pgconn.PgError{Code: "42501", Message: "forbidden"}
			},
		}
		r2 := newRegistrationTestRouter(NewRegistrationHandler(service.NewRegistrationService(dao.NewRegistrationDAO(&fakeQuerier{}, db42501))))
		req2 := httptest.NewRequest(http.MethodGet, "/api/v1/enrollments?semester_id=5", nil)
		req2.Header.Set("Authorization", "Bearer "+token)
		rec2 := httptest.NewRecorder()
		r2.ServeHTTP(rec2, req2)
		if rec2.Code != http.StatusForbidden || attempts42501 != 1 {
			t.Fatalf("42501 status=%d attempts=%d, want 403 and 1", rec2.Code, attempts42501)
		}
	})
}

func TestListUnderfilledSections(t *testing.T) {
	t.Run("missing or invalid semester_id returns 400", func(t *testing.T) {
		token, _ := makeBearerToken(11)
		r := newRegistrationTestRouter(NewRegistrationHandler(service.NewRegistrationService(dao.NewRegistrationDAO(&fakeQuerier{}, &fakeDBTX{}))))

		for _, target := range []string{"/api/v1/registrar/underfilled-sections", "/api/v1/registrar/underfilled-sections?semester_id=0", "/api/v1/registrar/underfilled-sections?semester_id=-1"} {
			req := httptest.NewRequest(http.MethodGet, target, nil)
			req.Header.Set("Authorization", "Bearer "+token)
			rec := httptest.NewRecorder()
			r.ServeHTTP(rec, req)

			if rec.Code != http.StatusBadRequest {
				t.Fatalf("target=%s status = %d, want 400", target, rec.Code)
			}
		}
	})

	t.Run("42501 returns 403", func(t *testing.T) {
		token, _ := makeBearerToken(12)
		attempts := 0
		q := &fakeQuerier{
			underfilledSectionsFn: func(context.Context, database.UnderfilledSectionsParams) ([]database.SchedulingUnderfilledSection, error) {
				attempts++
				return nil, &pgconn.PgError{Code: "42501", Message: "forbidden"}
			},
		}
		r := newRegistrationTestRouter(NewRegistrationHandler(service.NewRegistrationService(dao.NewRegistrationDAO(q, &fakeDBTX{}))))

		req := httptest.NewRequest(http.MethodGet, "/api/v1/registrar/underfilled-sections?semester_id=5", nil)
		req.Header.Set("Authorization", "Bearer "+token)
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)

		if rec.Code != http.StatusForbidden {
			t.Fatalf("status = %d, want 403", rec.Code)
		}
		if attempts != 1 {
			t.Fatalf("attempts = %d, want 1", attempts)
		}
	})

	t.Run("success maps all 13 fields and nullable cancelled_at", func(t *testing.T) {
		token, expectedDigest := makeBearerToken(13)
		minEnroll := int16(15)
		cancelledAt := time.Date(2026, 12, 10, 9, 30, 0, 0, time.UTC)

		q := &fakeQuerier{
			underfilledSectionsFn: func(_ context.Context, arg database.UnderfilledSectionsParams) ([]database.SchedulingUnderfilledSection, error) {
				if !bytes.Equal(arg.TokenDigest, expectedDigest.Bytes()) || arg.SemesterID != 5 {
					t.Fatalf("unexpected params: %+v", arg)
				}
				return []database.SchedulingUnderfilledSection{
					{
						SectionID:      201,
						SectionCode:    "S01",
						OfferingID:     101,
						SemesterID:     5,
						CourseID:       55,
						Capacity:       40,
						MinEnrollment:  &minEnroll,
						ActiveCount:    8,
						RemainingSeats: 32,
						CancelledAt:    pgtype.Timestamptz{Valid: false},
						HasResults:     false,
						Underfilled:    true,
						MissingCount:   7,
					},
					{
						SectionID:      202,
						SectionCode:    "S02",
						OfferingID:     102,
						SemesterID:     5,
						CourseID:       56,
						Capacity:       40,
						MinEnrollment:  nil,
						ActiveCount:    4,
						RemainingSeats: 36,
						CancelledAt:    pgtype.Timestamptz{Time: cancelledAt, Valid: true},
						HasResults:     true,
						Underfilled:    true,
						MissingCount:   0,
					},
				}, nil
			},
		}
		r := newRegistrationTestRouter(NewRegistrationHandler(service.NewRegistrationService(dao.NewRegistrationDAO(q, &fakeDBTX{}))))

		req := httptest.NewRequest(http.MethodGet, "/api/v1/registrar/underfilled-sections?semester_id=5", nil)
		req.Header.Set("Authorization", "Bearer "+token)
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)

		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200 (body=%s)", rec.Code, rec.Body.String())
		}

		var resp underfilledSectionsResponse
		if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
			t.Fatalf("unmarshal: %v", err)
		}
		if len(resp.Items) != 2 {
			t.Fatalf("len(items) = %d, want 2", len(resp.Items))
		}
		if resp.Items[0].CancelledAt != nil || resp.Items[0].MinEnrollment == nil || *resp.Items[0].MinEnrollment != 15 {
			t.Fatalf("unexpected item[0]: %+v", resp.Items[0])
		}
		if resp.Items[1].CancelledAt == nil || !resp.Items[1].CancelledAt.Equal(cancelledAt) || resp.Items[1].MinEnrollment != nil {
			t.Fatalf("unexpected item[1]: %+v", resp.Items[1])
		}
	})

	t.Run("empty returns items empty array and 40001 retries up to 3 attempts", func(t *testing.T) {
		token, _ := makeBearerToken(13)
		attempts := 0
		q := &fakeQuerier{
			underfilledSectionsFn: func(context.Context, database.UnderfilledSectionsParams) ([]database.SchedulingUnderfilledSection, error) {
				attempts++
				if attempts < 3 {
					return nil, &pgconn.PgError{Code: "40001", Message: "retry"}
				}
				return nil, nil
			},
		}
		r := newRegistrationTestRouter(NewRegistrationHandler(service.NewRegistrationService(dao.NewRegistrationDAO(q, &fakeDBTX{}))))

		req := httptest.NewRequest(http.MethodGet, "/api/v1/registrar/underfilled-sections?semester_id=5", nil)
		req.Header.Set("Authorization", "Bearer "+token)
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)

		if rec.Code != http.StatusOK || rec.Body.String() != `{"items":[]}` || attempts != 3 {
			t.Fatalf("status=%d body=%s attempts=%d", rec.Code, rec.Body.String(), attempts)
		}
	})
}

func TestListCorequisiteReviews(t *testing.T) {
	t.Run("missing or invalid semester_id returns 400", func(t *testing.T) {
		token, _ := makeBearerToken(14)
		r := newRegistrationTestRouter(NewRegistrationHandler(service.NewRegistrationService(dao.NewRegistrationDAO(&fakeQuerier{}, &fakeDBTX{}))))

		for _, target := range []string{"/api/v1/registrar/corequisite-reviews", "/api/v1/registrar/corequisite-reviews?semester_id=0", "/api/v1/registrar/corequisite-reviews?semester_id=-5"} {
			req := httptest.NewRequest(http.MethodGet, target, nil)
			req.Header.Set("Authorization", "Bearer "+token)
			rec := httptest.NewRecorder()
			r.ServeHTTP(rec, req)

			if rec.Code != http.StatusBadRequest {
				t.Fatalf("target=%s status = %d, want 400", target, rec.Code)
			}
		}
	})

	t.Run("42501 returns 403", func(t *testing.T) {
		token, _ := makeBearerToken(15)
		q := &fakeQuerier{
			reviewCorequisitesFn: func(context.Context, database.ReviewCorequisitesParams) ([]database.RegistrationCorequisiteReview, error) {
				return nil, &pgconn.PgError{Code: "42501", Message: "forbidden"}
			},
		}
		r := newRegistrationTestRouter(NewRegistrationHandler(service.NewRegistrationService(dao.NewRegistrationDAO(q, &fakeDBTX{}))))

		req := httptest.NewRequest(http.MethodGet, "/api/v1/registrar/corequisite-reviews?semester_id=5", nil)
		req.Header.Set("Authorization", "Bearer "+token)
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)

		if rec.Code != http.StatusForbidden {
			t.Fatalf("status = %d, want 403", rec.Code)
		}
	})

	t.Run("success returns all 10 fields including missing_requirement and non-nil cancelled_section_ids", func(t *testing.T) {
		token, _ := makeBearerToken(16)
		labID := int64(301)
		lastCancel := time.Date(2026, 12, 11, 14, 0, 0, 0, time.UTC)

		q := &fakeQuerier{
			reviewCorequisitesFn: func(context.Context, database.ReviewCorequisitesParams) ([]database.RegistrationCorequisiteReview, error) {
				return []database.RegistrationCorequisiteReview{
					{
						EnrollmentID:        1001,
						StudentID:           501,
						SectionID:           201,
						LabID:               &labID,
						SemesterID:          5,
						CourseID:            77,
						GroupNo:             1,
						CancelledSectionIds: []int64{209, 210},
						LastCancellationAt:  pgtype.Timestamptz{Time: lastCancel, Valid: true},
						MissingRequirement:  "PHYS101",
					},
					{
						EnrollmentID:        1002,
						StudentID:           502,
						SectionID:           203,
						LabID:               nil,
						SemesterID:          5,
						CourseID:            78,
						GroupNo:             2,
						CancelledSectionIds: nil,
						LastCancellationAt:  pgtype.Timestamptz{Time: lastCancel, Valid: true},
						MissingRequirement:  "CHEM101",
					},
				}, nil
			},
		}
		r := newRegistrationTestRouter(NewRegistrationHandler(service.NewRegistrationService(dao.NewRegistrationDAO(q, &fakeDBTX{}))))

		req := httptest.NewRequest(http.MethodGet, "/api/v1/registrar/corequisite-reviews?semester_id=5", nil)
		req.Header.Set("Authorization", "Bearer "+token)
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)

		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200 (body=%s)", rec.Code, rec.Body.String())
		}

		var raw struct {
			Items []map[string]any `json:"items"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &raw); err != nil {
			t.Fatalf("unmarshal raw: %v", err)
		}
		expectedKeys := []string{
			"enrollment_id",
			"student_id",
			"section_id",
			"lab_id",
			"semester_id",
			"course_id",
			"group_no",
			"cancelled_section_ids",
			"last_cancellation_at",
			"missing_requirement",
		}
		for i, item := range raw.Items {
			if len(item) != len(expectedKeys) {
				t.Fatalf("item[%d] key count = %d, want %d", i, len(item), len(expectedKeys))
			}
			for _, k := range expectedKeys {
				if _, ok := item[k]; !ok {
					t.Fatalf("item[%d] missing key %q", i, k)
				}
			}
		}
		if arr, ok := raw.Items[1]["cancelled_section_ids"].([]any); !ok || len(arr) != 0 {
			t.Fatalf("item[1].cancelled_section_ids = %v, want []", raw.Items[1]["cancelled_section_ids"])
		}

		var resp corequisiteReviewsResponse
		if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
			t.Fatalf("unmarshal typed: %v", err)
		}
		if resp.Items[0].MissingRequirement != "PHYS101" || len(resp.Items[0].CancelledSectionIDs) != 2 || !resp.Items[0].LastCancellationAt.Equal(lastCancel) {
			t.Fatalf("unexpected item[0]: %+v", resp.Items[0])
		}
	})

	t.Run("empty returns items empty array and 40001 retries up to 3 attempts", func(t *testing.T) {
		token, _ := makeBearerToken(16)
		attempts := 0
		q := &fakeQuerier{
			reviewCorequisitesFn: func(context.Context, database.ReviewCorequisitesParams) ([]database.RegistrationCorequisiteReview, error) {
				attempts++
				if attempts < 3 {
					return nil, &pgconn.PgError{Code: "40001", Message: "retry"}
				}
				return nil, nil
			},
		}
		r := newRegistrationTestRouter(NewRegistrationHandler(service.NewRegistrationService(dao.NewRegistrationDAO(q, &fakeDBTX{}))))

		req := httptest.NewRequest(http.MethodGet, "/api/v1/registrar/corequisite-reviews?semester_id=5", nil)
		req.Header.Set("Authorization", "Bearer "+token)
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)

		if rec.Code != http.StatusOK || rec.Body.String() != `{"items":[]}` || attempts != 3 {
			t.Fatalf("status=%d body=%s attempts=%d", rec.Code, rec.Body.String(), attempts)
		}
	})
}

func TestCancelUnderfilledSection(t *testing.T) {
	t.Run("validation rejects invalid section_id or blank reason", func(t *testing.T) {
		token, _ := makeBearerToken(17)
		called := false
		q := &fakeQuerier{
			cancelUnderfilledFn: func(context.Context, database.CancelUnderfilledParams) (int32, error) {
				called = true
				return 0, nil
			},
		}
		r := newRegistrationTestRouter(NewRegistrationHandler(service.NewRegistrationService(dao.NewRegistrationDAO(q, &fakeDBTX{}))))

		cases := []string{
			`{"section_id":0,"reason":"underfilled"}`,
			`{"section_id":-4,"reason":"underfilled"}`,
			`{"section_id":201,"reason":""}`,
			`{"section_id":201,"reason":"   \t\n  "}`,
			`{"section_id":201,"reason":"ok","extra":1}`,
		}
		for _, body := range cases {
			req := httptest.NewRequest(http.MethodPost, "/api/v1/registrar/cancel-section", bytes.NewBufferString(body))
			req.Header.Set("Authorization", "Bearer "+token)
			rec := httptest.NewRecorder()
			r.ServeHTTP(rec, req)

			if rec.Code != http.StatusBadRequest {
				t.Fatalf("body=%s status = %d, want 400", body, rec.Code)
			}
		}
		if called {
			t.Fatal("CancelUnderfilled must not be called on invalid payload")
		}
	})

	t.Run("retries 40001 up to 3 attempts and succeeds", func(t *testing.T) {
		token, expectedDigest := makeBearerToken(18)
		attempts := 0
		var gotParams database.CancelUnderfilledParams
		q := &fakeQuerier{
			cancelUnderfilledFn: func(_ context.Context, arg database.CancelUnderfilledParams) (int32, error) {
				attempts++
				gotParams = arg
				if attempts < 3 {
					return 0, &pgconn.PgError{Code: "40001", Message: "count changed"}
				}
				return 7, nil
			},
		}
		r := newRegistrationTestRouter(NewRegistrationHandler(service.NewRegistrationService(dao.NewRegistrationDAO(q, &fakeDBTX{}))))

		req := httptest.NewRequest(http.MethodPost, "/api/v1/registrar/cancel-section", bytes.NewBufferString(`{"section_id":201,"reason":"  below minimum  "}`))
		req.Header.Set("Authorization", "Bearer "+token)
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)

		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200 (body=%s)", rec.Code, rec.Body.String())
		}
		if attempts != 3 {
			t.Fatalf("attempts = %d, want 3", attempts)
		}
		if !bytes.Equal(gotParams.TokenDigest, expectedDigest.Bytes()) || gotParams.SectionID != 201 || gotParams.Reason != "below minimum" {
			t.Fatalf("unexpected params: %+v", gotParams)
		}
		if rec.Body.String() != `{"affected":7}` {
			t.Fatalf("body = %s, want %s", rec.Body.String(), `{"affected":7}`)
		}
	})

	t.Run("exhausted 40001 retries return 409", func(t *testing.T) {
		token, _ := makeBearerToken(19)
		attempts := 0
		q := &fakeQuerier{
			cancelUnderfilledFn: func(context.Context, database.CancelUnderfilledParams) (int32, error) {
				attempts++
				return 0, &pgconn.PgError{Code: "40001", Message: "count changed"}
			},
		}
		r := newRegistrationTestRouter(NewRegistrationHandler(service.NewRegistrationService(dao.NewRegistrationDAO(q, &fakeDBTX{}))))

		req := httptest.NewRequest(http.MethodPost, "/api/v1/registrar/cancel-section", bytes.NewBufferString(`{"section_id":201,"reason":"below minimum"}`))
		req.Header.Set("Authorization", "Bearer "+token)
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)

		if rec.Code != http.StatusConflict {
			t.Fatalf("status = %d, want 409", rec.Code)
		}
		if attempts != 3 {
			t.Fatalf("attempts = %d, want 3", attempts)
		}
		if errResp := decodeErrorBody(t, rec.Body.Bytes()); errResp.Code != "concurrency_conflict" {
			t.Fatalf("error code = %q, want concurrency_conflict", errResp.Code)
		}
	})
}

func TestRegistrationServiceValidation(t *testing.T) {
	_, digest := makeBearerToken(20)
	svc := service.NewRegistrationService(dao.NewRegistrationDAO(&fakeQuerier{}, &fakeDBTX{}))
	ctx := context.Background()

	zeroLab := entity.LabID(0)
	zeroExisting := entity.EnrollmentID(0)

	if _, err := svc.RequestSection(ctx, digest, entity.RequestSectionInput{SectionID: 0}); !errors.Is(err, httpx.ErrInvalidRequest) {
		t.Fatalf("RequestSection zero section: got %v, want ErrInvalidRequest", err)
	}
	if _, err := svc.RequestSection(ctx, digest, entity.RequestSectionInput{SectionID: 1, LabID: &zeroLab}); !errors.Is(err, httpx.ErrInvalidRequest) {
		t.Fatalf("RequestSection zero lab: got %v, want ErrInvalidRequest", err)
	}
	if _, err := svc.RequestSection(ctx, digest, entity.RequestSectionInput{SectionID: 1, ExistingID: &zeroExisting}); !errors.Is(err, httpx.ErrInvalidRequest) {
		t.Fatalf("RequestSection zero existing: got %v, want ErrInvalidRequest", err)
	}
	if err := svc.CancelEnrollment(ctx, digest, entity.CancelEnrollmentInput{EnrollmentID: 0}); !errors.Is(err, httpx.ErrInvalidRequest) {
		t.Fatalf("CancelEnrollment zero id: got %v, want ErrInvalidRequest", err)
	}
	if _, err := svc.ListMyEnrollments(ctx, digest, 0); !errors.Is(err, httpx.ErrInvalidRequest) {
		t.Fatalf("ListMyEnrollments zero semester: got %v, want ErrInvalidRequest", err)
	}
	if _, err := svc.ListUnderfilledSections(ctx, digest, 0); !errors.Is(err, httpx.ErrInvalidRequest) {
		t.Fatalf("ListUnderfilledSections zero semester: got %v, want ErrInvalidRequest", err)
	}
	if _, err := svc.ListCorequisiteReviews(ctx, digest, 0); !errors.Is(err, httpx.ErrInvalidRequest) {
		t.Fatalf("ListCorequisiteReviews zero semester: got %v, want ErrInvalidRequest", err)
	}
	if _, err := svc.CancelUnderfilled(ctx, digest, entity.CancelUnderfilledInput{SectionID: 0, Reason: "ok"}); !errors.Is(err, httpx.ErrInvalidRequest) {
		t.Fatalf("CancelUnderfilled zero section: got %v, want ErrInvalidRequest", err)
	}
	if _, err := svc.CancelUnderfilled(ctx, digest, entity.CancelUnderfilledInput{SectionID: 1, Reason: "  \t "}); !errors.Is(err, httpx.ErrInvalidRequest) {
		t.Fatalf("CancelUnderfilled blank reason: got %v, want ErrInvalidRequest", err)
	}
}

func TestListMyEnrollmentDetails(t *testing.T) {
	token, _ := makeBearerToken(37)

	t.Run("invalid semester_id returns 400", func(t *testing.T) {
		r := newRegistrationTestRouter(NewRegistrationHandler(service.NewRegistrationService(dao.NewRegistrationDAO(&fakeQuerier{}, &fakeDBTX{}))))
		req := httptest.NewRequest(http.MethodGet, "/api/v1/enrollments/details?semester_id=0", nil)
		req.Header.Set("Authorization", "Bearer "+token)
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("status=%d, want 400", rec.Code)
		}
	})

	t.Run("maps detailed rows with nullable lab and retries 40001", func(t *testing.T) {
		var attempts int
		labID := int64(20)
		labCode := "TH1"
		db := &fakeDBTX{
			queryFn: func(context.Context, string, ...any) (pgx.Rows, error) {
				attempts++
				if attempts == 1 {
					return nil, &pgconn.PgError{Code: "40001", Message: "serialization"}
				}
				return &fakeRows{rows: [][]any{
					{int64(101), int64(1), int64(1), "CS101", "Cấu trúc dữ liệu", int64(10), "L01", &labID, &labCode, int16(4), "active"},
					{int64(102), int64(2), int64(2), "MATH101", "Đại số tuyến tính", int64(11), "L02", (*int64)(nil), (*string)(nil), int16(3), "active"},
				}}, nil
			},
		}
		r := newRegistrationTestRouter(NewRegistrationHandler(service.NewRegistrationService(dao.NewRegistrationDAO(&fakeQuerier{}, db))))
		req := httptest.NewRequest(http.MethodGet, "/api/v1/enrollments/details?semester_id=1", nil)
		req.Header.Set("Authorization", "Bearer "+token)
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK || attempts != 2 {
			t.Fatalf("status=%d attempts=%d body=%s", rec.Code, attempts, rec.Body.String())
		}
		var resp myEnrollmentDetailsResponse
		if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
			t.Fatal(err)
		}
		if len(resp.Items) != 2 || resp.Items[0].CourseCode != "CS101" || resp.Items[0].LabCode == nil || *resp.Items[0].LabCode != "TH1" || resp.Items[1].LabCode != nil {
			t.Fatalf("unexpected response: %+v", resp)
		}
	})

	t.Run("empty returns items array and 42501 returns 403", func(t *testing.T) {
		dbEmpty := &fakeDBTX{queryFn: func(context.Context, string, ...any) (pgx.Rows, error) { return &fakeRows{}, nil }}
		r := newRegistrationTestRouter(NewRegistrationHandler(service.NewRegistrationService(dao.NewRegistrationDAO(&fakeQuerier{}, dbEmpty))))
		req := httptest.NewRequest(http.MethodGet, "/api/v1/enrollments/details?semester_id=1", nil)
		req.Header.Set("Authorization", "Bearer "+token)
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK || rec.Body.String() != `{"items":[]}` {
			t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
		}

		db403 := &fakeDBTX{queryFn: func(context.Context, string, ...any) (pgx.Rows, error) {
			return nil, &pgconn.PgError{Code: "42501", Message: "forbidden"}
		}}
		r403 := newRegistrationTestRouter(NewRegistrationHandler(service.NewRegistrationService(dao.NewRegistrationDAO(&fakeQuerier{}, db403))))
		rec403 := httptest.NewRecorder()
		r403.ServeHTTP(rec403, req)
		if rec403.Code != http.StatusForbidden {
			t.Fatalf("status=%d, want 403", rec403.Code)
		}
	})
}

func TestRequestIDValidationAndStatusEndpoint(t *testing.T) {
	token, _ := makeBearerToken(41)

	t.Run("rejects invalid request_id on request_section, cancel, and status lookup without touching DB", func(t *testing.T) {
		called := false
		db := &fakeDBTX{
			queryRowFn: func(context.Context, string, ...any) pgx.Row {
				called = true
				return fakeRow{scanFn: func(...any) error { return nil }}
			},
		}
		r := newRegistrationTestRouter(NewRegistrationHandler(service.NewRegistrationService(dao.NewRegistrationDAO(&fakeQuerier{}, db))))

		req1 := httptest.NewRequest(http.MethodPost, "/api/v1/registrations", bytes.NewBufferString(`{"section_id":10,"request_id":"not-a-uuid"}`))
		req1.Header.Set("Authorization", "Bearer "+token)
		rec1 := httptest.NewRecorder()
		r.ServeHTTP(rec1, req1)
		if rec1.Code != http.StatusBadRequest {
			t.Fatalf("request_section invalid request_id status=%d, want 400", rec1.Code)
		}

		req2 := httptest.NewRequest(http.MethodPost, "/api/v1/registrations/cancel", bytes.NewBufferString(`{"enrollment_id":10,"request_id":"123"}`))
		req2.Header.Set("Authorization", "Bearer "+token)
		rec2 := httptest.NewRecorder()
		r.ServeHTTP(rec2, req2)
		if rec2.Code != http.StatusBadRequest {
			t.Fatalf("cancel invalid request_id status=%d, want 400", rec2.Code)
		}

		req3 := httptest.NewRequest(http.MethodGet, "/api/v1/registrations/requests/invalid-uuid", nil)
		req3.Header.Set("Authorization", "Bearer "+token)
		rec3 := httptest.NewRecorder()
		r.ServeHTTP(rec3, req3)
		if rec3.Code != http.StatusBadRequest {
			t.Fatalf("status lookup invalid requestId status=%d, want 400", rec3.Code)
		}

		if called {
			t.Fatal("DB must not be called for invalid request_id")
		}
	})

	t.Run("GET /registrations/requests/:requestId handles found=false, found=true receipt, and retries 40001", func(t *testing.T) {
		const reqID = "aaaaaaaa-bbbb-4ccc-8ddd-eeeeeeeeeeee"
		var attempts int
		db := &fakeDBTX{
			queryRowFn: func(context.Context, string, ...any) pgx.Row {
				attempts++
				if attempts == 1 {
					return fakeRow{scanFn: func(...any) error { return &pgconn.PgError{Code: "40001", Message: "serialization"} }}
				}
				if attempts == 2 {
					return fakeRow{scanFn: func(dest ...any) error {
						*dest[0].(*bool) = false
						return nil
					}}
				}
				return fakeRow{scanFn: func(dest ...any) error {
					turnNo := int64(7)
					eid := int64(501)
					*dest[0].(*bool) = true
					*dest[1].(*pgtype.Text) = pgtype.Text{String: "register", Valid: true}
					*dest[2].(*pgtype.Text) = pgtype.Text{String: "completed", Valid: true}
					*dest[3].(*pgtype.Int2) = pgtype.Int2{Int16: 200, Valid: true}
					*dest[4].(*pgtype.Text) = pgtype.Text{String: "00000", Valid: true}
					*dest[5].(*pgtype.Text) = pgtype.Text{String: "Thành công", Valid: true}
					*dest[6].(**int64) = &turnNo
					*dest[7].(**int64) = &eid
					*dest[8].(*pgtype.Text) = pgtype.Text{String: "v1", Valid: true}
					return nil
				}}
			},
		}
		r := newRegistrationTestRouter(NewRegistrationHandler(service.NewRegistrationService(dao.NewRegistrationDAO(&fakeQuerier{}, db))))

		req := httptest.NewRequest(http.MethodGet, "/api/v1/registrations/requests/"+reqID, nil)
		req.Header.Set("Authorization", "Bearer "+token)
		rec1 := httptest.NewRecorder()
		r.ServeHTTP(rec1, req)
		if rec1.Code != http.StatusOK || attempts != 2 {
			t.Fatalf("first lookup status=%d attempts=%d body=%s", rec1.Code, attempts, rec1.Body.String())
		}
		var notFound registrationRequestStatusResponse
		if err := json.Unmarshal(rec1.Body.Bytes(), &notFound); err != nil {
			t.Fatal(err)
		}
		if notFound.Found || notFound.RequestID != reqID || notFound.Receipt != nil {
			t.Fatalf("unexpected notFound response: %+v", notFound)
		}

		rec2 := httptest.NewRecorder()
		r.ServeHTTP(rec2, req)
		if rec2.Code != http.StatusOK {
			t.Fatalf("second lookup status=%d body=%s", rec2.Code, rec2.Body.String())
		}
		var found registrationRequestStatusResponse
		if err := json.Unmarshal(rec2.Body.Bytes(), &found); err != nil {
			t.Fatal(err)
		}
		if !found.Found || found.Operation != "register" || found.Status != "completed" || found.HTTPStatus != 200 || found.Receipt == nil || found.Receipt.TurnNo != 7 {
			t.Fatalf("unexpected found response: %+v", found)
		}
	})

	t.Run("GET /registrations/requests/:requestId returns error object for rejected outcome without receipt", func(t *testing.T) {
		const reqID = "bbbbbbbb-bbbb-4bbb-8bbb-bbbbbbbbbbbb"
		db := &fakeDBTX{
			queryRowFn: func(context.Context, string, ...any) pgx.Row {
				return fakeRow{scanFn: func(dest ...any) error {
					*dest[0].(*bool) = true
					*dest[1].(*pgtype.Text) = pgtype.Text{String: "cancel", Valid: true}
					*dest[2].(*pgtype.Text) = pgtype.Text{String: "rejected", Valid: true}
					*dest[3].(*pgtype.Int2) = pgtype.Int2{Int16: 409, Valid: true}
					*dest[4].(*pgtype.Text) = pgtype.Text{String: "P1018", Valid: true}
					*dest[5].(*pgtype.Text) = pgtype.Text{String: "Không có đăng ký phù hợp để hủy", Valid: true}
					*dest[6].(**int64) = nil
					*dest[7].(**int64) = nil
					*dest[8].(*pgtype.Text) = pgtype.Text{Valid: false}
					return nil
				}}
			},
		}
		r := newRegistrationTestRouter(NewRegistrationHandler(service.NewRegistrationService(dao.NewRegistrationDAO(&fakeQuerier{}, db))))
		req := httptest.NewRequest(http.MethodGet, "/api/v1/registrations/requests/"+reqID, nil)
		req.Header.Set("Authorization", "Bearer "+token)
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
		}
		var out registrationRequestStatusResponse
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
			t.Fatal(err)
		}
		if !out.Found || out.Operation != "cancel" || out.Status != "rejected" || out.HTTPStatus != 409 || out.Receipt != nil || out.Error == nil || out.Error.Code != "P1018" {
			t.Fatalf("unexpected rejected status response: %+v", out)
		}
	})
}
