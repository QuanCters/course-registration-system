package admin

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"course-registration-system/internal/dao"
	"course-registration-system/internal/database"
	"course-registration-system/internal/httpx"
	"course-registration-system/internal/middleware"

	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

func init() {
	gin.SetMode(gin.TestMode)
}

type fakeDBTX struct{}

func (f *fakeDBTX) Exec(context.Context, string, ...any) (pgconn.CommandTag, error) {
	return pgconn.CommandTag{}, errors.New("unexpected Exec call")
}

func (f *fakeDBTX) Query(context.Context, string, ...any) (pgx.Rows, error) {
	return nil, errors.New("unexpected Query call")
}

func (f *fakeDBTX) QueryRow(context.Context, string, ...any) pgx.Row {
	return nil
}

type fakeQuerier struct {
	database.Querier
	setRoleFn func(ctx context.Context, arg database.SetRoleParams) error
}

func (q *fakeQuerier) SetRole(ctx context.Context, arg database.SetRoleParams) error {
	if q.setRoleFn == nil {
		return errors.New("unexpected SetRole call")
	}
	return q.setRoleFn(ctx, arg)
}

func newAdminTestRouter(h *Handler) *gin.Engine {
	r := gin.New()
	authed := r.Group("/api/v1", middleware.BearerAuth())
	RegisterRoutes(authed, h)
	authed.PUT("/admin/users/:id/roles/", h.SetRole)
	return r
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

func TestSetRole(t *testing.T) {
	token, expectedDigest := makeBearerToken(9)

	t.Run("validation errors return 400", func(t *testing.T) {
		iamDAO := dao.NewIAMDAO(dao.IAMDeps{
			AuthDB:      &fakeDBTX{},
			AuthQuerier: &fakeQuerier{},
			AppQuerier:  &fakeQuerier{},
		})
		r := newAdminTestRouter(NewHandler(NewService(iamDAO)))

		cases := []struct {
			name string
			path string
			body string
		}{
			{name: "id zero", path: "/api/v1/admin/users/0/roles/admin", body: `{"enabled":true}`},
			{name: "id negative", path: "/api/v1/admin/users/-3/roles/admin", body: `{"enabled":true}`},
			{name: "id non-numeric", path: "/api/v1/admin/users/abc/roles/admin", body: `{"enabled":true}`},
			{name: "empty role", path: "/api/v1/admin/users/5/roles/", body: `{"enabled":true}`},
			{name: "whitespace role", path: "/api/v1/admin/users/5/roles/%20%20", body: `{"enabled":true}`},
			{name: "missing enabled", path: "/api/v1/admin/users/5/roles/admin", body: `{}`},
			{name: "null enabled", path: "/api/v1/admin/users/5/roles/admin", body: `{"enabled":null}`},
			{name: "unknown field", path: "/api/v1/admin/users/5/roles/admin", body: `{"enabled":true,"extra":1}`},
			{name: "invalid json", path: "/api/v1/admin/users/5/roles/admin", body: `{`},
		}

		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				req := httptest.NewRequest(http.MethodPut, tc.path, strings.NewReader(tc.body))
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
	})

	for _, enabled := range []bool{true, false} {
		name := "enable role"
		body := `{"enabled":true}`
		if !enabled {
			name = "disable role"
			body = `{"enabled":false}`
		}
		t.Run(name, func(t *testing.T) {
			var gotParams database.SetRoleParams
			appQ := &fakeQuerier{
				setRoleFn: func(_ context.Context, arg database.SetRoleParams) error {
					gotParams = arg
					return nil
				},
			}
			iamDAO := dao.NewIAMDAO(dao.IAMDeps{
				AuthDB:      &fakeDBTX{},
				AuthQuerier: &fakeQuerier{},
				AppQuerier:  appQ,
			})
			r := newAdminTestRouter(NewHandler(NewService(iamDAO)))

			req := httptest.NewRequest(http.MethodPut, "/api/v1/admin/users/15/roles/registrar", strings.NewReader(body))
			req.Header.Set("Authorization", "Bearer "+token)
			rec := httptest.NewRecorder()
			r.ServeHTTP(rec, req)

			if rec.Code != http.StatusNoContent {
				t.Fatalf("status = %d, want %d (body=%s)", rec.Code, http.StatusNoContent, rec.Body.String())
			}
			if !bytes.Equal(gotParams.TokenDigest, expectedDigest.Bytes()) ||
				gotParams.UserID != 15 ||
				gotParams.RoleCode != "registrar" ||
				gotParams.Enabled != enabled {
				t.Fatalf("unexpected SetRole params: %+v", gotParams)
			}
		})
	}

	t.Run("pg 23503 maps to 404", func(t *testing.T) {
		appQ := &fakeQuerier{
			setRoleFn: func(context.Context, database.SetRoleParams) error {
				return &pgconn.PgError{Code: "23503", Message: "fk violation"}
			},
		}
		iamDAO := dao.NewIAMDAO(dao.IAMDeps{
			AuthDB:      &fakeDBTX{},
			AuthQuerier: &fakeQuerier{},
			AppQuerier:  appQ,
		})
		r := newAdminTestRouter(NewHandler(NewService(iamDAO)))

		req := httptest.NewRequest(http.MethodPut, "/api/v1/admin/users/999/roles/registrar", strings.NewReader(`{"enabled":true}`))
		req.Header.Set("Authorization", "Bearer "+token)
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)

		if rec.Code != http.StatusNotFound {
			t.Fatalf("status = %d, want %d (body=%s)", rec.Code, http.StatusNotFound, rec.Body.String())
		}
		if errResp := decodeErrorBody(t, rec.Body.Bytes()); errResp.Code != "not_found" {
			t.Fatalf("error code = %q, want not_found", errResp.Code)
		}
	})

	t.Run("pg 42501 maps to 403", func(t *testing.T) {
		appQ := &fakeQuerier{
			setRoleFn: func(context.Context, database.SetRoleParams) error {
				return &pgconn.PgError{Code: "42501", Message: "permission denied"}
			},
		}
		iamDAO := dao.NewIAMDAO(dao.IAMDeps{
			AuthDB:      &fakeDBTX{},
			AuthQuerier: &fakeQuerier{},
			AppQuerier:  appQ,
		})
		r := newAdminTestRouter(NewHandler(NewService(iamDAO)))

		req := httptest.NewRequest(http.MethodPut, "/api/v1/admin/users/15/roles/registrar", strings.NewReader(`{"enabled":true}`))
		req.Header.Set("Authorization", "Bearer "+token)
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)

		if rec.Code != http.StatusForbidden {
			t.Fatalf("status = %d, want %d (body=%s)", rec.Code, http.StatusForbidden, rec.Body.String())
		}
		if errResp := decodeErrorBody(t, rec.Body.Bytes()); errResp.Code != "forbidden" {
			t.Fatalf("error code = %q, want forbidden", errResp.Code)
		}
	})

	t.Run("missing digest in context returns 401", func(t *testing.T) {
		iamDAO := dao.NewIAMDAO(dao.IAMDeps{
			AuthDB:      &fakeDBTX{},
			AuthQuerier: &fakeQuerier{},
			AppQuerier:  &fakeQuerier{},
		})
		h := NewHandler(NewService(iamDAO))
		r := gin.New()
		r.PUT("/api/v1/admin/users/:id/roles/:role", h.SetRole)

		req := httptest.NewRequest(http.MethodPut, "/api/v1/admin/users/15/roles/registrar", strings.NewReader(`{"enabled":true}`))
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)

		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("status = %d, want %d", rec.Code, http.StatusUnauthorized)
		}
	})
}
