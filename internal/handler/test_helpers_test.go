package handler

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"testing"

	"course-registration-system/internal/database"
	"course-registration-system/internal/httpx"
	"course-registration-system/internal/middleware"

	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"
)

func init() {
	gin.SetMode(gin.TestMode)
}

type fakeRow struct {
	scanFn func(dest ...any) error
}

func (r fakeRow) Scan(dest ...any) error {
	return r.scanFn(dest...)
}

type fakeRows struct {
	pgx.Rows
	rows   [][]any
	idx    int
	err    error
	closed bool
}

func (r *fakeRows) Close() {
	r.closed = true
}

func (r *fakeRows) Err() error {
	return r.err
}

func (r *fakeRows) Next() bool {
	if r.idx >= len(r.rows) {
		return false
	}
	r.idx++
	return true
}

func (r *fakeRows) Scan(dest ...any) error {
	row := r.rows[r.idx-1]
	if len(dest) != len(row) {
		return errors.New("column count mismatch in fakeRows.Scan")
	}
	for i := range dest {
		switch d := dest[i].(type) {
		case *int64:
			*d = row[i].(int64)
		case **int64:
			*d = row[i].(*int64)
		case *int32:
			*d = row[i].(int32)
		case **int32:
			*d = row[i].(*int32)
		case *int16:
			*d = row[i].(int16)
		case **int16:
			*d = row[i].(*int16)
		case *bool:
			*d = row[i].(bool)
		case **bool:
			*d = row[i].(*bool)
		case *string:
			*d = row[i].(string)
		case **string:
			*d = row[i].(*string)
		case *[]string:
			*d = row[i].([]string)
		case *[]byte:
			*d = row[i].([]byte)
		case *pgtype.Date:
			*d = row[i].(pgtype.Date)
		case *pgtype.Timestamptz:
			*d = row[i].(pgtype.Timestamptz)
		default:
			return errors.New("unsupported scan destination in fakeRows.Scan")
		}
	}
	return nil
}

type fakeDBTX struct {
	queryRowFn func(ctx context.Context, sql string, args ...any) pgx.Row
	queryFn    func(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
}

func (db *fakeDBTX) Exec(context.Context, string, ...any) (pgconn.CommandTag, error) {
	return pgconn.CommandTag{}, errors.New("unexpected Exec call")
}

func (db *fakeDBTX) Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error) {
	if db.queryFn == nil {
		return nil, errors.New("unexpected Query call")
	}
	return db.queryFn(ctx, sql, args...)
}

func (db *fakeDBTX) QueryRow(ctx context.Context, sql string, args ...any) pgx.Row {
	if db.queryRowFn == nil {
		return fakeRow{scanFn: func(...any) error { return pgx.ErrNoRows }}
	}
	return db.queryRowFn(ctx, sql, args...)
}

type fakeQuerier struct {
	database.Querier
	openSessionFn         func(ctx context.Context, arg database.OpenSessionParams) (pgtype.Timestamptz, error)
	logoutFn              func(ctx context.Context, tokenDigest []byte) error
	classOptionsFn        func(ctx context.Context, arg database.ClassOptionsParams) ([]database.SchedulingRegistrationOption, error)
	cancelEnrollmentFn    func(ctx context.Context, arg database.CancelEnrollmentParams) error
	underfilledSectionsFn func(ctx context.Context, arg database.UnderfilledSectionsParams) ([]database.SchedulingUnderfilledSection, error)
	reviewCorequisitesFn  func(ctx context.Context, arg database.ReviewCorequisitesParams) ([]database.RegistrationCorequisiteReview, error)
	cancelUnderfilledFn   func(ctx context.Context, arg database.CancelUnderfilledParams) (int32, error)
}

func (q *fakeQuerier) OpenSession(ctx context.Context, arg database.OpenSessionParams) (pgtype.Timestamptz, error) {
	if q.openSessionFn == nil {
		return pgtype.Timestamptz{}, errors.New("unexpected OpenSession call")
	}
	return q.openSessionFn(ctx, arg)
}

func (q *fakeQuerier) Logout(ctx context.Context, tokenDigest []byte) error {
	if q.logoutFn == nil {
		return errors.New("unexpected Logout call")
	}
	return q.logoutFn(ctx, tokenDigest)
}

func (q *fakeQuerier) ClassOptions(ctx context.Context, arg database.ClassOptionsParams) ([]database.SchedulingRegistrationOption, error) {
	if q.classOptionsFn == nil {
		return nil, errors.New("unexpected ClassOptions call")
	}
	return q.classOptionsFn(ctx, arg)
}

func (q *fakeQuerier) CancelEnrollment(ctx context.Context, arg database.CancelEnrollmentParams) error {
	if q.cancelEnrollmentFn == nil {
		return errors.New("unexpected CancelEnrollment call")
	}
	return q.cancelEnrollmentFn(ctx, arg)
}

func (q *fakeQuerier) UnderfilledSections(ctx context.Context, arg database.UnderfilledSectionsParams) ([]database.SchedulingUnderfilledSection, error) {
	if q.underfilledSectionsFn == nil {
		return nil, errors.New("unexpected UnderfilledSections call")
	}
	return q.underfilledSectionsFn(ctx, arg)
}

func (q *fakeQuerier) ReviewCorequisites(ctx context.Context, arg database.ReviewCorequisitesParams) ([]database.RegistrationCorequisiteReview, error) {
	if q.reviewCorequisitesFn == nil {
		return nil, errors.New("unexpected ReviewCorequisites call")
	}
	return q.reviewCorequisitesFn(ctx, arg)
}

func (q *fakeQuerier) CancelUnderfilled(ctx context.Context, arg database.CancelUnderfilledParams) (int32, error) {
	if q.cancelUnderfilledFn == nil {
		return 0, errors.New("unexpected CancelUnderfilled call")
	}
	return q.cancelUnderfilledFn(ctx, arg)
}

func makeBearerToken(seed byte) (string, middleware.SessionDigest) {
	raw := make([]byte, 32)
	for i := range raw {
		raw[i] = seed + byte(i)
	}
	token := base64.RawURLEncoding.EncodeToString(raw)
	digest := middleware.SessionDigest(sha256.Sum256(raw))
	return token, digest
}

func decodeErrorBody(t *testing.T, body []byte) httpx.ErrorResponse {
	t.Helper()
	var resp httpx.ErrorResponse
	if err := json.Unmarshal(body, &resp); err != nil {
		t.Fatalf("unmarshal error response %q: %v", string(body), err)
	}
	return resp
}
