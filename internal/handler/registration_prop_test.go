package handler

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"testing/quick"
	"time"

	"course-registration-system/internal/dao"
	"course-registration-system/internal/service"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"
)

func formatQuickUUID(raw [16]byte) string {
	return fmt.Sprintf(
		"%08x-%04x-%04x-%04x-%012x",
		raw[0:4],
		raw[4:6],
		raw[6:8],
		raw[8:10],
		raw[10:16],
	)
}

func TestPropertyWriteTimeoutAndNeverRetryOnSerializationConflict(t *testing.T) {
	prop := func(rawTimeout int8, isCancel bool, outcomeMode uint8) bool {
		timeout := time.Duration(rawTimeout) * time.Millisecond
		var wantTimeout time.Duration
		if timeout <= 0 {
			wantTimeout = defaultRegistrationWriteTimeout
		} else {
			// Keep arbitrary positive timeout well bounded for fast test execution.
			timeout = time.Duration(int(uint8(rawTimeout)%40)+10) * time.Millisecond
			wantTimeout = timeout
		}

		var dbCalls atomic.Int32
		token, _ := makeBearerToken(77)

		db := &fakeDBTX{
			queryRowFn: func(ctx context.Context, _ string, _ ...any) pgx.Row {
				dbCalls.Add(1)
				deadline, hasDeadline := ctx.Deadline()
				if !hasDeadline {
					return fakeRow{scanFn: func(...any) error {
						return fmt.Errorf("missing request context deadline")
					}}
				}
				remaining := time.Until(deadline)
				if remaining <= 0 || remaining > wantTimeout+2*time.Second {
					return fakeRow{scanFn: func(...any) error {
						return fmt.Errorf("unexpected remaining deadline %v vs want %v", remaining, wantTimeout)
					}}
				}

				switch outcomeMode % 3 {
				case 0:
					// PostgreSQL 40001 serialization conflict must never be retried on register/cancel.
					return fakeRow{scanFn: func(...any) error {
						return &pgconn.PgError{Code: "40001", Message: "could not serialize access"}
					}}
				case 1:
					// Pre-receipt register rejection (turn_no = nil) or cancel rejected (accepted = false) -> 409 JSON error.
					if isCancel {
						return fakeRow{scanFn: func(dest ...any) error {
							*dest[0].(*bool) = false
							*dest[1].(*string) = "P1018"
							*dest[2].(*string) = "Không có đăng ký phù hợp để hủy"
							return nil
						}}
					}
					return fakeRow{scanFn: func(dest ...any) error {
						*dest[0].(**int64) = nil
						*dest[1].(*bool) = false
						*dest[2].(*string) = "P1018"
						*dest[3].(*string) = "Đổi nhóm phải gửi mã đăng ký đang giữ"
						*dest[4].(**int64) = nil
						*dest[5].(*pgtype.Text) = pgtype.Text{}
						return nil
					}}
				default:
					// Accepted write returns 200 receipt (register) or 204 (cancel).
					if isCancel {
						return fakeRow{scanFn: func(dest ...any) error {
							*dest[0].(*bool) = true
							*dest[1].(*string) = "00000"
							*dest[2].(*string) = "Thành công"
							return nil
						}}
					}
					turn := int64(42)
					enrollID := int64(99)
					return fakeRow{scanFn: func(dest ...any) error {
						*dest[0].(**int64) = &turn
						*dest[1].(*bool) = true
						*dest[2].(*string) = "00000"
						*dest[3].(*string) = "Thành công"
						*dest[4].(**int64) = &enrollID
						*dest[5].(*pgtype.Text) = pgtype.Text{String: "P-V1", Valid: true}
						return nil
					}}
				}
			},
		}

		h := NewRegistrationHandlerWithTimeout(
			service.NewRegistrationService(dao.NewRegistrationDAO(&fakeQuerier{}, db)),
			timeout,
		)
		if h.writeTimeout != wantTimeout {
			t.Logf("writeTimeout=%v, want=%v", h.writeTimeout, wantTimeout)
			return false
		}

		r := newRegistrationTestRouter(h)
		target := "/api/v1/registrations"
		body := `{"section_id":101,"request_id":"12345678-1234-4234-8234-1234567890ab"}`
		if isCancel {
			target = "/api/v1/registrations/cancel"
			body = `{"enrollment_id":101,"request_id":"12345678-1234-4234-8234-1234567890ab"}`
		}
		req := httptest.NewRequest(http.MethodPost, target, bytes.NewBufferString(body))
		req.Header.Set("Authorization", "Bearer "+token)
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)

		if dbCalls.Load() != 1 {
			t.Logf("write path executed %d times (must never retry)", dbCalls.Load())
			return false
		}

		switch outcomeMode % 3 {
		case 0:
			return rec.Code == http.StatusConflict && decodeErrorBody(t, rec.Body.Bytes()).Code == "concurrency_conflict"
		case 1:
			return rec.Code == http.StatusConflict && decodeErrorBody(t, rec.Body.Bytes()).Code == "P1018"
		default:
			if isCancel {
				return rec.Code == http.StatusNoContent && rec.Body.Len() == 0
			}
			var resp receiptResponse
			return rec.Code == http.StatusOK && json.Unmarshal(rec.Body.Bytes(), &resp) == nil && resp.Accepted && resp.TurnNo == 42
		}
	}

	if err := quick.Check(prop, &quick.Config{MaxCount: 100}); err != nil {
		t.Fatalf("property failed: %v", err)
	}
}

func TestPropertyRequestStatusEndpointOutcomes(t *testing.T) {
	prop := func(rawUUID [16]byte, uppercase bool, scenario uint8) bool {
		canonical := formatQuickUUID(rawUUID)
		reqParam := canonical
		if uppercase {
			reqParam = fmt.Sprintf(
				"%08X-%04X-%04X-%04X-%012X",
				rawUUID[0:4],
				rawUUID[4:6],
				rawUUID[6:8],
				rawUUID[8:10],
				rawUUID[10:16],
			)
		}

		var calls atomic.Int32
		token, _ := makeBearerToken(88)
		mode := scenario % 7

		db := &fakeDBTX{
			queryRowFn: func(context.Context, string, ...any) pgx.Row {
				attempt := calls.Add(1)
				if mode == 6 && attempt == 1 {
					// Read status endpoint must retry PostgreSQL 40001 once cleanly.
					return fakeRow{scanFn: func(...any) error {
						return &pgconn.PgError{Code: "40001", Message: "retry read"}
					}}
				}
				return fakeRow{scanFn: func(dest ...any) error {
					switch mode {
					case 0: // not found
						*dest[0].(*bool) = false
					case 1, 6: // completed register receipt
						turn := int64(55)
						eid := int64(701)
						*dest[0].(*bool) = true
						*dest[1].(*pgtype.Text) = pgtype.Text{String: "register", Valid: true}
						*dest[2].(*pgtype.Text) = pgtype.Text{String: "completed", Valid: true}
						*dest[3].(*pgtype.Int2) = pgtype.Int2{Int16: 200, Valid: true}
						*dest[4].(*pgtype.Text) = pgtype.Text{String: "00000", Valid: true}
						*dest[5].(*pgtype.Text) = pgtype.Text{String: "Thành công", Valid: true}
						*dest[6].(**int64) = &turn
						*dest[7].(**int64) = &eid
						*dest[8].(*pgtype.Text) = pgtype.Text{String: "v1", Valid: true}
					case 2: // post-receipt rejected register
						turn := int64(56)
						*dest[0].(*bool) = true
						*dest[1].(*pgtype.Text) = pgtype.Text{String: "register", Valid: true}
						*dest[2].(*pgtype.Text) = pgtype.Text{String: "rejected", Valid: true}
						*dest[3].(*pgtype.Int2) = pgtype.Int2{Int16: 409, Valid: true}
						*dest[4].(*pgtype.Text) = pgtype.Text{String: "P1005", Valid: true}
						*dest[5].(*pgtype.Text) = pgtype.Text{String: "Full", Valid: true}
						*dest[6].(**int64) = &turn
						*dest[7].(**int64) = nil
						*dest[8].(*pgtype.Text) = pgtype.Text{String: "v1", Valid: true}
					case 3: // pre-receipt rejected register (turn_no = nil -> error payload)
						*dest[0].(*bool) = true
						*dest[1].(*pgtype.Text) = pgtype.Text{String: "register", Valid: true}
						*dest[2].(*pgtype.Text) = pgtype.Text{String: "rejected", Valid: true}
						*dest[3].(*pgtype.Int2) = pgtype.Int2{Int16: 409, Valid: true}
						*dest[4].(*pgtype.Text) = pgtype.Text{String: "P1020", Valid: true}
						*dest[5].(*pgtype.Text) = pgtype.Text{String: "Not found", Valid: true}
						*dest[6].(**int64) = nil
						*dest[7].(**int64) = nil
						*dest[8].(*pgtype.Text) = pgtype.Text{}
					case 4: // completed cancel
						eid := int64(701)
						*dest[0].(*bool) = true
						*dest[1].(*pgtype.Text) = pgtype.Text{String: "cancel", Valid: true}
						*dest[2].(*pgtype.Text) = pgtype.Text{String: "completed", Valid: true}
						*dest[3].(*pgtype.Int2) = pgtype.Int2{Int16: 204, Valid: true}
						*dest[4].(*pgtype.Text) = pgtype.Text{String: "00000", Valid: true}
						*dest[5].(*pgtype.Text) = pgtype.Text{String: "Thành công", Valid: true}
						*dest[6].(**int64) = nil
						*dest[7].(**int64) = &eid
						*dest[8].(*pgtype.Text) = pgtype.Text{}
					case 5: // rejected cancel -> error payload
						*dest[0].(*bool) = true
						*dest[1].(*pgtype.Text) = pgtype.Text{String: "cancel", Valid: true}
						*dest[2].(*pgtype.Text) = pgtype.Text{String: "rejected", Valid: true}
						*dest[3].(*pgtype.Int2) = pgtype.Int2{Int16: 409, Valid: true}
						*dest[4].(*pgtype.Text) = pgtype.Text{String: "P1018", Valid: true}
						*dest[5].(*pgtype.Text) = pgtype.Text{String: "Already cancelled", Valid: true}
						*dest[6].(**int64) = nil
						*dest[7].(**int64) = nil
						*dest[8].(*pgtype.Text) = pgtype.Text{}
					}
					return nil
				}}
			},
		}

		h := NewRegistrationHandler(service.NewRegistrationService(dao.NewRegistrationDAO(&fakeQuerier{}, db)))
		r := newRegistrationTestRouter(h)
		req := httptest.NewRequest(http.MethodGet, "/api/v1/registrations/requests/"+reqParam, nil)
		req.Header.Set("Authorization", "Bearer "+token)
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)

		if rec.Code != http.StatusOK {
			t.Logf("unexpected status %d: %s", rec.Code, rec.Body.String())
			return false
		}
		var body registrationRequestStatusResponse
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
			t.Logf("invalid JSON response: %v", err)
			return false
		}
		if body.RequestID != canonical {
			t.Logf("expected canonical lowercase UUID %q, got %q", canonical, body.RequestID)
			return false
		}

		switch mode {
		case 0:
			return !body.Found && body.Receipt == nil && body.Error == nil
		case 1, 6:
			expectedCalls := int32(1)
			if mode == 6 {
				expectedCalls = 2
			}
			return calls.Load() == expectedCalls && body.Found && body.Receipt != nil && body.Receipt.Accepted && body.Error == nil
		case 2:
			return body.Found && body.Receipt != nil && !body.Receipt.Accepted && body.Receipt.ResultCode == "P1005" && body.Error == nil
		case 3:
			return body.Found && body.Receipt == nil && body.Error != nil && body.Error.Code == "P1020"
		case 4:
			return body.Found && body.Operation == "cancel" && body.HTTPStatus == http.StatusNoContent && body.Receipt == nil && body.Error == nil
		case 5:
			return body.Found && body.Operation == "cancel" && body.HTTPStatus == http.StatusConflict && body.Receipt == nil && body.Error != nil && body.Error.Code == "P1018"
		default:
			return false
		}
	}

	if err := quick.Check(prop, &quick.Config{MaxCount: 120}); err != nil {
		t.Fatalf("property failed: %v", err)
	}
}
