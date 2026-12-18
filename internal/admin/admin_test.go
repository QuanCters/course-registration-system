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
	"course-registration-system/internal/entity"
	"course-registration-system/internal/httpx"
	"course-registration-system/internal/middleware"
	"course-registration-system/internal/service"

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
	setRoleFn         func(ctx context.Context, arg database.SetRoleParams) error
	createUserFn      func(ctx context.Context, arg database.CreateUserParams) (int64, error)
	linkUserStudentFn func(ctx context.Context, arg database.LinkUserStudentParams) error
}

func (q *fakeQuerier) SetRole(ctx context.Context, arg database.SetRoleParams) error {
	if q.setRoleFn == nil {
		return errors.New("unexpected SetRole call")
	}
	return q.setRoleFn(ctx, arg)
}

func (q *fakeQuerier) CreateUser(ctx context.Context, arg database.CreateUserParams) (int64, error) {
	if q.createUserFn == nil {
		return 0, errors.New("unexpected CreateUser call")
	}
	return q.createUserFn(ctx, arg)
}

func (q *fakeQuerier) LinkUserStudent(ctx context.Context, arg database.LinkUserStudentParams) error {
	if q.linkUserStudentFn == nil {
		return errors.New("unexpected LinkUserStudent call")
	}
	return q.linkUserStudentFn(ctx, arg)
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
		r := newAdminTestRouter(NewHandler(NewService(iamDAO, service.PasswordHash)))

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
			r := newAdminTestRouter(NewHandler(NewService(iamDAO, service.PasswordHash)))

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
		r := newAdminTestRouter(NewHandler(NewService(iamDAO, service.PasswordHash)))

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
		r := newAdminTestRouter(NewHandler(NewService(iamDAO, service.PasswordHash)))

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
		h := NewHandler(NewService(iamDAO, service.PasswordHash))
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

func TestCreateUser(t *testing.T) {
	token, expectedDigest := makeBearerToken(17)

	t.Run("validation errors return 400", func(t *testing.T) {
		called := false
		appQ := &fakeQuerier{
			createUserFn: func(context.Context, database.CreateUserParams) (int64, error) {
				called = true
				return 1, nil
			},
		}
		iamDAO := dao.NewIAMDAO(dao.IAMDeps{AuthDB: &fakeDBTX{}, AuthQuerier: &fakeQuerier{}, AppQuerier: appQ})
		r := newAdminTestRouter(NewHandler(NewService(iamDAO, service.PasswordHash)))

		for _, tc := range []struct {
			name string
			body string
		}{
			{name: "blank username", body: `{"username":"  ","password":"Password123"}`},
			{name: "short password", body: `{"username":"sv03","password":"short"}`},
			{name: "zero student_id", body: `{"username":"sv03","password":"Password123","student_id":0}`},
			{name: "negative student_id", body: `{"username":"sv03","password":"Password123","student_id":-1}`},
			{name: "unknown field", body: `{"username":"sv03","password":"Password123","role":"admin"}`},
			{name: "invalid json", body: `{`},
		} {
			t.Run(tc.name, func(t *testing.T) {
				req := httptest.NewRequest(http.MethodPost, "/api/v1/admin/users", strings.NewReader(tc.body))
				req.Header.Set("Authorization", "Bearer "+token)
				rec := httptest.NewRecorder()
				r.ServeHTTP(rec, req)
				if rec.Code != http.StatusBadRequest {
					t.Fatalf("status = %d, want 400 (body=%s)", rec.Code, rec.Body.String())
				}
				if errResp := decodeErrorBody(t, rec.Body.Bytes()); errResp.Code != "invalid_request" {
					t.Fatalf("code = %q, want invalid_request", errResp.Code)
				}
			})
		}
		if called {
			t.Fatal("CreateUser must not be called on invalid input")
		}
	})

	t.Run("success hashes password and returns 201", func(t *testing.T) {
		var gotParams database.CreateUserParams
		appQ := &fakeQuerier{
			createUserFn: func(_ context.Context, arg database.CreateUserParams) (int64, error) {
				gotParams = arg
				return 44, nil
			},
		}
		iamDAO := dao.NewIAMDAO(dao.IAMDeps{AuthDB: &fakeDBTX{}, AuthQuerier: &fakeQuerier{}, AppQuerier: appQ})
		r := newAdminTestRouter(NewHandler(NewService(iamDAO, service.PasswordHash)))

		req := httptest.NewRequest(http.MethodPost, "/api/v1/admin/users", strings.NewReader(`{"username":"  sv03 ","password":"Password123","student_id":7}`))
		req.Header.Set("Authorization", "Bearer "+token)
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)

		if rec.Code != http.StatusCreated {
			t.Fatalf("status = %d, want 201 (body=%s)", rec.Code, rec.Body.String())
		}
		if !bytes.Equal(gotParams.TokenDigest, expectedDigest.Bytes()) || gotParams.Username != "sv03" {
			t.Fatalf("unexpected CreateUser params: %+v", gotParams)
		}
		if gotParams.StudentID == nil || *gotParams.StudentID != 7 {
			t.Fatalf("StudentID = %v, want 7", gotParams.StudentID)
		}
		if !strings.HasPrefix(gotParams.PasswordHash, "$argon2id$") || strings.Contains(gotParams.PasswordHash, "Password123") {
			t.Fatalf("expected Argon2id hash, got %q", gotParams.PasswordHash)
		}
		var resp struct {
			UserID    entity.UserID     `json:"user_id"`
			Username  string            `json:"username"`
			StudentID *entity.StudentID `json:"student_id"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
			t.Fatal(err)
		}
		if resp.UserID != 44 || resp.Username != "sv03" || resp.StudentID == nil || *resp.StudentID != 7 {
			t.Fatalf("unexpected response: %+v", resp)
		}
	})

	t.Run("pg errors map to 404, 409, and 403", func(t *testing.T) {
		for _, tc := range []struct {
			name       string
			pgCode     string
			wantStatus int
			wantCode   string
		}{
			{name: "missing student 23503", pgCode: "23503", wantStatus: http.StatusNotFound, wantCode: "not_found"},
			{name: "duplicate username or student 23505", pgCode: "23505", wantStatus: http.StatusConflict, wantCode: "conflict"},
			{name: "forbidden 42501", pgCode: "42501", wantStatus: http.StatusForbidden, wantCode: "forbidden"},
		} {
			t.Run(tc.name, func(t *testing.T) {
				appQ := &fakeQuerier{
					createUserFn: func(context.Context, database.CreateUserParams) (int64, error) {
						return 0, &pgconn.PgError{Code: tc.pgCode, Message: tc.name}
					},
				}
				iamDAO := dao.NewIAMDAO(dao.IAMDeps{AuthDB: &fakeDBTX{}, AuthQuerier: &fakeQuerier{}, AppQuerier: appQ})
				r := newAdminTestRouter(NewHandler(NewService(iamDAO, service.PasswordHash)))

				req := httptest.NewRequest(http.MethodPost, "/api/v1/admin/users", strings.NewReader(`{"username":"sv03","password":"Password123"}`))
				req.Header.Set("Authorization", "Bearer "+token)
				rec := httptest.NewRecorder()
				r.ServeHTTP(rec, req)

				if rec.Code != tc.wantStatus {
					t.Fatalf("status = %d, want %d (body=%s)", rec.Code, tc.wantStatus, rec.Body.String())
				}
				if errResp := decodeErrorBody(t, rec.Body.Bytes()); errResp.Code != tc.wantCode {
					t.Fatalf("code = %q, want %q", errResp.Code, tc.wantCode)
				}
			})
		}
	})

	t.Run("missing digest returns 401", func(t *testing.T) {
		iamDAO := dao.NewIAMDAO(dao.IAMDeps{AuthDB: &fakeDBTX{}, AuthQuerier: &fakeQuerier{}, AppQuerier: &fakeQuerier{}})
		h := NewHandler(NewService(iamDAO, service.PasswordHash))
		r := gin.New()
		r.POST("/api/v1/admin/users", h.CreateUser)

		req := httptest.NewRequest(http.MethodPost, "/api/v1/admin/users", strings.NewReader(`{"username":"sv03","password":"Password123"}`))
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)
		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("status = %d, want 401", rec.Code)
		}
	})
}

func TestLinkAndUnlinkStudent(t *testing.T) {
	token, expectedDigest := makeBearerToken(21)

	t.Run("validation errors return 400", func(t *testing.T) {
		iamDAO := dao.NewIAMDAO(dao.IAMDeps{AuthDB: &fakeDBTX{}, AuthQuerier: &fakeQuerier{}, AppQuerier: &fakeQuerier{}})
		r := newAdminTestRouter(NewHandler(NewService(iamDAO, service.PasswordHash)))

		for _, tc := range []struct {
			name   string
			method string
			path   string
			body   string
		}{
			{name: "put invalid user id", method: http.MethodPut, path: "/api/v1/admin/users/0/student", body: `{"student_id":1}`},
			{name: "put missing student_id", method: http.MethodPut, path: "/api/v1/admin/users/5/student", body: `{}`},
			{name: "put null student_id", method: http.MethodPut, path: "/api/v1/admin/users/5/student", body: `{"student_id":null}`},
			{name: "put zero student_id", method: http.MethodPut, path: "/api/v1/admin/users/5/student", body: `{"student_id":0}`},
			{name: "put unknown field", method: http.MethodPut, path: "/api/v1/admin/users/5/student", body: `{"student_id":2,"extra":true}`},
			{name: "delete invalid user id", method: http.MethodDelete, path: "/api/v1/admin/users/-1/student", body: ``},
		} {
			t.Run(tc.name, func(t *testing.T) {
				req := httptest.NewRequest(tc.method, tc.path, strings.NewReader(tc.body))
				req.Header.Set("Authorization", "Bearer "+token)
				rec := httptest.NewRecorder()
				r.ServeHTTP(rec, req)
				if rec.Code != http.StatusBadRequest {
					t.Fatalf("status = %d, want 400 (body=%s)", rec.Code, rec.Body.String())
				}
			})
		}
	})

	t.Run("link and unlink succeed with 204", func(t *testing.T) {
		var gotParams []database.LinkUserStudentParams
		appQ := &fakeQuerier{
			linkUserStudentFn: func(_ context.Context, arg database.LinkUserStudentParams) error {
				gotParams = append(gotParams, arg)
				return nil
			},
		}
		iamDAO := dao.NewIAMDAO(dao.IAMDeps{AuthDB: &fakeDBTX{}, AuthQuerier: &fakeQuerier{}, AppQuerier: appQ})
		r := newAdminTestRouter(NewHandler(NewService(iamDAO, service.PasswordHash)))

		reqPut := httptest.NewRequest(http.MethodPut, "/api/v1/admin/users/5/student", strings.NewReader(`{"student_id":9}`))
		reqPut.Header.Set("Authorization", "Bearer "+token)
		recPut := httptest.NewRecorder()
		r.ServeHTTP(recPut, reqPut)
		if recPut.Code != http.StatusNoContent {
			t.Fatalf("PUT status = %d, want 204 (body=%s)", recPut.Code, recPut.Body.String())
		}

		reqDel := httptest.NewRequest(http.MethodDelete, "/api/v1/admin/users/5/student", nil)
		reqDel.Header.Set("Authorization", "Bearer "+token)
		recDel := httptest.NewRecorder()
		r.ServeHTTP(recDel, reqDel)
		if recDel.Code != http.StatusNoContent {
			t.Fatalf("DELETE status = %d, want 204 (body=%s)", recDel.Code, recDel.Body.String())
		}

		if len(gotParams) != 2 ||
			!bytes.Equal(gotParams[0].TokenDigest, expectedDigest.Bytes()) ||
			gotParams[0].UserID != 5 || gotParams[0].StudentID == nil || *gotParams[0].StudentID != 9 ||
			gotParams[1].UserID != 5 || gotParams[1].StudentID != nil {
			t.Fatalf("unexpected LinkUserStudent params: %+v", gotParams)
		}
	})

	t.Run("pg errors map to 404 and 409", func(t *testing.T) {
		for _, tc := range []struct {
			pgCode     string
			wantStatus int
			wantCode   string
		}{
			{pgCode: "P0002", wantStatus: http.StatusNotFound, wantCode: "not_found"},
			{pgCode: "23503", wantStatus: http.StatusNotFound, wantCode: "not_found"},
			{pgCode: "23505", wantStatus: http.StatusConflict, wantCode: "conflict"},
		} {
			appQ := &fakeQuerier{
				linkUserStudentFn: func(context.Context, database.LinkUserStudentParams) error {
					return &pgconn.PgError{Code: tc.pgCode, Message: tc.pgCode}
				},
			}
			iamDAO := dao.NewIAMDAO(dao.IAMDeps{AuthDB: &fakeDBTX{}, AuthQuerier: &fakeQuerier{}, AppQuerier: appQ})
			r := newAdminTestRouter(NewHandler(NewService(iamDAO, service.PasswordHash)))

			req := httptest.NewRequest(http.MethodPut, "/api/v1/admin/users/5/student", strings.NewReader(`{"student_id":9}`))
			req.Header.Set("Authorization", "Bearer "+token)
			rec := httptest.NewRecorder()
			r.ServeHTTP(rec, req)
			if rec.Code != tc.wantStatus || decodeErrorBody(t, rec.Body.Bytes()).Code != tc.wantCode {
				t.Fatalf("pgCode=%s status=%d body=%s, want %d %s", tc.pgCode, rec.Code, rec.Body.String(), tc.wantStatus, tc.wantCode)
			}
		}
	})
}
