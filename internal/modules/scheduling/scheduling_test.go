package scheduling

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"course-registration-system/internal/database"
	"course-registration-system/internal/httpx"
	"course-registration-system/internal/middleware"

	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5/pgconn"
)

func init() {
	gin.SetMode(gin.TestMode)
}

type fakeQuerier struct {
	database.Querier
	classOptionsFn func(ctx context.Context, arg database.ClassOptionsParams) ([]database.SchedulingRegistrationOption, error)
}

func (q *fakeQuerier) ClassOptions(ctx context.Context, arg database.ClassOptionsParams) ([]database.SchedulingRegistrationOption, error) {
	if q.classOptionsFn == nil {
		return nil, errors.New("unexpected ClassOptions call")
	}
	return q.classOptionsFn(ctx, arg)
}

func newTestRouter(h *Handler) *gin.Engine {
	r := gin.New()
	v1 := r.Group("/api/v1")
	authed := v1.Group("")
	authed.Use(middleware.BearerAuth())
	authed.GET("/offerings/:id/sections", h.ListOfferingSections)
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

func TestListOfferingSectionsValidationErrors(t *testing.T) {
	token, _ := makeBearerToken(3)
	called := false
	repo := NewRepository(&fakeQuerier{
		classOptionsFn: func(context.Context, database.ClassOptionsParams) ([]database.SchedulingRegistrationOption, error) {
			called = true
			return nil, nil
		},
	})
	r := newTestRouter(NewHandler(NewService(repo)))

	cases := []struct {
		name string
		path string
	}{
		{name: "zero id", path: "/api/v1/offerings/0/sections"},
		{name: "negative id", path: "/api/v1/offerings/-7/sections"},
		{name: "non-numeric id", path: "/api/v1/offerings/abc/sections"},
		{name: "overflow id", path: "/api/v1/offerings/9223372036854775808/sections"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, tc.path, nil)
			req.Header.Set("Authorization", "Bearer "+token)
			rec := httptest.NewRecorder()
			r.ServeHTTP(rec, req)

			if rec.Code != http.StatusBadRequest {
				t.Fatalf("status = %d, want %d (body=%s)", rec.Code, http.StatusBadRequest, rec.Body.String())
			}
			errResp := decodeErrorBody(t, rec.Body.Bytes())
			if errResp.Code != "invalid_request" {
				t.Fatalf("error code = %q, want invalid_request", errResp.Code)
			}
		})
	}

	if called {
		t.Fatal("ClassOptions must not be called for invalid offering id")
	}
}

func TestListOfferingSectionsUnauthorized(t *testing.T) {
	t.Run("missing bearer header via middleware returns 401", func(t *testing.T) {
		repo := NewRepository(&fakeQuerier{})
		r := newTestRouter(NewHandler(NewService(repo)))

		req := httptest.NewRequest(http.MethodGet, "/api/v1/offerings/12/sections", nil)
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
		repo := NewRepository(&fakeQuerier{})
		h := NewHandler(NewService(repo))
		r := gin.New()
		r.GET("/api/v1/offerings/:id/sections", h.ListOfferingSections)

		req := httptest.NewRequest(http.MethodGet, "/api/v1/offerings/12/sections", nil)
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)

		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("status = %d, want %d (body=%s)", rec.Code, http.StatusUnauthorized, rec.Body.String())
		}
		if errResp := decodeErrorBody(t, rec.Body.Bytes()); errResp.Code != "unauthorized" {
			t.Fatalf("error code = %q, want unauthorized", errResp.Code)
		}
	})
}

func TestListOfferingSectionsEmptyReturnsEmptyArray(t *testing.T) {
	token, expectedDigest := makeBearerToken(5)
	var gotParams database.ClassOptionsParams

	repo := NewRepository(&fakeQuerier{
		classOptionsFn: func(_ context.Context, arg database.ClassOptionsParams) ([]database.SchedulingRegistrationOption, error) {
			gotParams = arg
			return nil, nil
		},
	})
	r := newTestRouter(NewHandler(NewService(repo)))

	req := httptest.NewRequest(http.MethodGet, "/api/v1/offerings/44/sections", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d (body=%s)", rec.Code, http.StatusOK, rec.Body.String())
	}
	if !bytes.Equal(gotParams.TokenDigest, expectedDigest.Bytes()) || gotParams.OfferingID != 44 {
		t.Fatalf("unexpected ClassOptions params: %+v", gotParams)
	}
	if got := rec.Body.String(); got != `{"items":[]}` {
		t.Fatalf("body = %s, want %s", got, `{"items":[]}`)
	}
}

func TestListOfferingSectionsWithAndWithoutLab(t *testing.T) {
	token, expectedDigest := makeBearerToken(7)

	labID := int64(301)
	labCode := "L01"
	labCap := int16(20)
	labEnroll := int32(12)
	labRem := int32(8)

	repo := NewRepository(&fakeQuerier{
		classOptionsFn: func(_ context.Context, arg database.ClassOptionsParams) ([]database.SchedulingRegistrationOption, error) {
			if !bytes.Equal(arg.TokenDigest, expectedDigest.Bytes()) || arg.OfferingID != 99 {
				t.Fatalf("unexpected ClassOptions params: %+v", arg)
			}
			return []database.SchedulingRegistrationOption{
				{
					OfferingID:        99,
					SectionID:         101,
					SectionCode:       "S01",
					LabID:             nil,
					LabCode:           nil,
					SectionCapacity:   40,
					LabCapacity:       nil,
					SectionEnrollment: 15,
					LabEnrollment:     nil,
					SectionRemaining:  25,
					LabRemaining:      nil,
					AvailableSeats:    25,
				},
				{
					OfferingID:        99,
					SectionID:         102,
					SectionCode:       "S02",
					LabID:             &labID,
					LabCode:           &labCode,
					SectionCapacity:   40,
					LabCapacity:       &labCap,
					SectionEnrollment: 18,
					LabEnrollment:     &labEnroll,
					SectionRemaining:  22,
					LabRemaining:      &labRem,
					AvailableSeats:    8,
				},
			}, nil
		},
	})
	r := newTestRouter(NewHandler(NewService(repo)))

	req := httptest.NewRequest(http.MethodGet, "/api/v1/offerings/99/sections", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d (body=%s)", rec.Code, http.StatusOK, rec.Body.String())
	}

	var raw struct {
		Items []map[string]any `json:"items"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &raw); err != nil {
		t.Fatalf("unmarshal raw response: %v", err)
	}
	if len(raw.Items) != 2 {
		t.Fatalf("len(items) = %d, want 2", len(raw.Items))
	}

	expectedKeys := []string{
		"offering_id",
		"section_id",
		"section_code",
		"lab_id",
		"lab_code",
		"section_capacity",
		"lab_capacity",
		"section_enrollment",
		"lab_enrollment",
		"section_remaining",
		"lab_remaining",
		"available_seats",
	}
	for i, item := range raw.Items {
		if len(item) != len(expectedKeys) {
			t.Fatalf("item[%d] key count = %d, want %d (%v)", i, len(item), len(expectedKeys), item)
		}
		for _, key := range expectedKeys {
			if _, ok := item[key]; !ok {
				t.Fatalf("item[%d] missing key %q", i, key)
			}
		}
	}

	// First item has no lab -> nullable fields must be explicitly serialized as JSON null.
	for _, nullKey := range []string{"lab_id", "lab_code", "lab_capacity", "lab_enrollment", "lab_remaining"} {
		if raw.Items[0][nullKey] != nil {
			t.Fatalf("item[0][%q] = %v, want nil", nullKey, raw.Items[0][nullKey])
		}
	}

	var resp ClassOptionsResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("unmarshal typed response: %v", err)
	}
	if resp.Items[0].OfferingID != 99 || resp.Items[0].SectionID != 101 || resp.Items[0].SectionCode != "S01" ||
		resp.Items[0].SectionCapacity != 40 || resp.Items[0].SectionEnrollment != 15 ||
		resp.Items[0].SectionRemaining != 25 || resp.Items[0].AvailableSeats != 25 {
		t.Fatalf("unexpected item[0]: %+v", resp.Items[0])
	}
	if resp.Items[1].OfferingID != 99 || resp.Items[1].SectionID != 102 || resp.Items[1].SectionCode != "S02" ||
		resp.Items[1].LabID == nil || *resp.Items[1].LabID != 301 ||
		resp.Items[1].LabCode == nil || *resp.Items[1].LabCode != "L01" ||
		resp.Items[1].SectionCapacity != 40 ||
		resp.Items[1].LabCapacity == nil || *resp.Items[1].LabCapacity != 20 ||
		resp.Items[1].SectionEnrollment != 18 ||
		resp.Items[1].LabEnrollment == nil || *resp.Items[1].LabEnrollment != 12 ||
		resp.Items[1].SectionRemaining != 22 ||
		resp.Items[1].LabRemaining == nil || *resp.Items[1].LabRemaining != 8 ||
		resp.Items[1].AvailableSeats != 8 {
		t.Fatalf("unexpected item[1]: %+v", resp.Items[1])
	}
}

func TestListOfferingSectionsErrorsAndRetry(t *testing.T) {
	token, _ := makeBearerToken(11)

	t.Run("pg 42501 maps to 403 without retry", func(t *testing.T) {
		var attempts int
		repo := NewRepository(&fakeQuerier{
			classOptionsFn: func(context.Context, database.ClassOptionsParams) ([]database.SchedulingRegistrationOption, error) {
				attempts++
				return nil, &pgconn.PgError{Code: "42501", Message: "permission denied"}
			},
		})
		r := newTestRouter(NewHandler(NewService(repo)))

		req := httptest.NewRequest(http.MethodGet, "/api/v1/offerings/10/sections", nil)
		req.Header.Set("Authorization", "Bearer "+token)
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)

		if rec.Code != http.StatusForbidden {
			t.Fatalf("status = %d, want %d (body=%s)", rec.Code, http.StatusForbidden, rec.Body.String())
		}
		if errResp := decodeErrorBody(t, rec.Body.Bytes()); errResp.Code != "forbidden" {
			t.Fatalf("error code = %q, want forbidden", errResp.Code)
		}
		if attempts != 1 {
			t.Fatalf("attempts = %d, want 1", attempts)
		}
	})

	t.Run("pg 28000 maps to 401", func(t *testing.T) {
		repo := NewRepository(&fakeQuerier{
			classOptionsFn: func(context.Context, database.ClassOptionsParams) ([]database.SchedulingRegistrationOption, error) {
				return nil, &pgconn.PgError{Code: "28000", Message: "invalid session"}
			},
		})
		r := newTestRouter(NewHandler(NewService(repo)))

		req := httptest.NewRequest(http.MethodGet, "/api/v1/offerings/10/sections", nil)
		req.Header.Set("Authorization", "Bearer "+token)
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)

		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("status = %d, want %d (body=%s)", rec.Code, http.StatusUnauthorized, rec.Body.String())
		}
		if errResp := decodeErrorBody(t, rec.Body.Bytes()); errResp.Code != "unauthorized" {
			t.Fatalf("error code = %q, want unauthorized", errResp.Code)
		}
	})

	t.Run("pg 40001 retries up to 3 attempts and succeeds", func(t *testing.T) {
		var attempts int
		repo := NewRepository(&fakeQuerier{
			classOptionsFn: func(context.Context, database.ClassOptionsParams) ([]database.SchedulingRegistrationOption, error) {
				attempts++
				if attempts < 3 {
					return nil, &pgconn.PgError{Code: "40001", Message: "could not serialize access"}
				}
				return []database.SchedulingRegistrationOption{
					{
						OfferingID:        10,
						SectionID:         20,
						SectionCode:       "S01",
						SectionCapacity:   30,
						SectionEnrollment: 5,
						SectionRemaining:  25,
						AvailableSeats:    25,
					},
				}, nil
			},
		})
		r := newTestRouter(NewHandler(NewService(repo)))

		req := httptest.NewRequest(http.MethodGet, "/api/v1/offerings/10/sections", nil)
		req.Header.Set("Authorization", "Bearer "+token)
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)

		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, want %d (body=%s)", rec.Code, http.StatusOK, rec.Body.String())
		}
		if attempts != 3 {
			t.Fatalf("attempts = %d, want 3", attempts)
		}
	})

	t.Run("pg 40001 stops after 3 attempts and maps to 409", func(t *testing.T) {
		var attempts int
		repo := NewRepository(&fakeQuerier{
			classOptionsFn: func(context.Context, database.ClassOptionsParams) ([]database.SchedulingRegistrationOption, error) {
				attempts++
				return nil, &pgconn.PgError{Code: "40001", Message: "could not serialize access"}
			},
		})
		r := newTestRouter(NewHandler(NewService(repo)))

		req := httptest.NewRequest(http.MethodGet, "/api/v1/offerings/10/sections", nil)
		req.Header.Set("Authorization", "Bearer "+token)
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)

		if rec.Code != http.StatusConflict {
			t.Fatalf("status = %d, want %d (body=%s)", rec.Code, http.StatusConflict, rec.Body.String())
		}
		if errResp := decodeErrorBody(t, rec.Body.Bytes()); errResp.Code != "concurrency_conflict" {
			t.Fatalf("error code = %q, want concurrency_conflict", errResp.Code)
		}
		if attempts != 3 {
			t.Fatalf("attempts = %d, want 3", attempts)
		}
	})
}

func TestServiceValidatesOfferingID(t *testing.T) {
	_, digest := makeBearerToken(1)
	called := false
	repo := NewRepository(&fakeQuerier{
		classOptionsFn: func(context.Context, database.ClassOptionsParams) ([]database.SchedulingRegistrationOption, error) {
			called = true
			return nil, nil
		},
	})
	svc := NewService(repo)

	_, err := svc.ListClassOptions(context.Background(), digest, 0)
	if !errors.Is(err, httpx.ErrInvalidRequest) {
		t.Fatalf("err = %v, want errors.Is(httpx.ErrInvalidRequest)", err)
	}
	if called {
		t.Fatal("repo must not be called when offeringID <= 0")
	}
}
