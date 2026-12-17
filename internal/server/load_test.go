//go:build load

package server

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"course-registration-system/internal/database"
	"course-registration-system/internal/handler"
	"course-registration-system/internal/modules/iam"
	"course-registration-system/internal/modules/registration"
	"course-registration-system/internal/modules/scheduling"

	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

const (
	defaultLoadOwnerDSN = "postgres://reg_owner:reg_owner@localhost:5432/course_registration_load?sslmode=disable"
	defaultLoadAPIDSN   = "postgres://reg_app:reg_app@localhost:5432/course_registration_load?sslmode=disable"
	defaultLoadAuthDSN  = "postgres://reg_auth:reg_auth@localhost:5432/course_registration_load?sslmode=disable"
)

func resolveLoadDSN(t *testing.T, primaryEnv, fallbackEnv, defaultDSN string) string {
	t.Helper()
	if val, ok := os.LookupEnv(primaryEnv); ok {
		if strings.TrimSpace(val) == "" {
			t.Fatalf("%s is set to empty", primaryEnv)
		}
		return val
	}
	if val := strings.TrimSpace(os.Getenv(fallbackEnv)); val != "" {
		return val
	}
	return defaultDSN
}

func openLoadPool(ctx context.Context, t *testing.T, dsn string, maxConns int32) *pgxpool.Pool {
	t.Helper()
	pool, err := database.NewPool(ctx, database.PoolConfig{
		URL:      dsn,
		MaxConns: maxConns,
	})
	if err != nil {
		t.Fatalf("connect load database: %v", err)
	}
	t.Cleanup(pool.Close)
	return pool
}

// Run only on an isolated benchmark database freshly populated by seed.sql.
func TestBurst(t *testing.T) {
	poolSize := 16
	if rawPool := strings.TrimSpace(os.Getenv("TEST_POOL")); rawPool != "" {
		parsed, err := strconv.Atoi(rawPool)
		if err != nil || parsed <= 0 {
			t.Fatalf("invalid TEST_POOL %q: must be a positive integer", rawPool)
		}
		poolSize = parsed
	}

	n := 10000
	if rawBurst := strings.TrimSpace(os.Getenv("TEST_BURST")); rawBurst != "" {
		parsed, err := strconv.Atoi(rawBurst)
		if err != nil || (parsed != 10000 && parsed != 15000) {
			t.Fatalf("invalid TEST_BURST %q: expected 10000 or 15000", rawBurst)
		}
		n = parsed
	}

	ctx := context.Background()
	ownerPool := openLoadPool(ctx, t, resolveLoadDSN(t, "TEST_OWNER_DSN", "MIGRATION_DATABASE_URL", defaultLoadOwnerDSN), 2)
	appPool := openLoadPool(ctx, t, resolveLoadDSN(t, "TEST_API_DSN", "DATABASE_URL", defaultLoadAPIDSN), int32(poolSize))
	authPool := openLoadPool(ctx, t, resolveLoadDSN(t, "TEST_AUTH_DSN", "AUTH_DATABASE_URL", defaultLoadAuthDSN), 2)

	var ready bool
	err := ownerPool.QueryRow(ctx, `
		SELECT (SELECT count(*) FROM iam.users WHERE username = 'sv' || id::text) = 50000
		   AND NOT EXISTS (SELECT FROM audit.registration_receipts)
		   AND (SELECT count(*) FROM registration.enrollments) = 50000
	`).Scan(&ready)
	if err != nil || !ready {
		t.Fatalf("fresh seed.sql benchmark database required (ready=%v): %v", ready, err)
	}

	appStore := database.NewStore(appPool)
	authStore := database.NewStore(authPool)

	iamRepo := iam.NewRepository(iam.RepositoryDeps{
		AuthDB:      authStore.DB(),
		AuthQuerier: authStore.Queries(),
		AppQuerier:  appStore.Queries(),
	})
	iamSvc := iam.NewService(iamRepo, 4)
	schedulingSvc := scheduling.NewService(scheduling.NewRepository(appStore.Queries()))
	registrationSvc := registration.NewService(registration.NewRepository(appStore.Queries(), appStore.DB()))

	gin.SetMode(gin.ReleaseMode)
	router := NewRouter(RouterDeps{
		Logger:              slog.New(slog.NewTextHandler(io.Discard, nil)),
		LoginRateLimitRPS:   0,
		LoginRateLimitBurst: 0,
		Health:              handler.NewHealthHandler(appStore, authStore),
		IAM:                 iam.NewHandler(iamSvc),
		Scheduling:          scheduling.NewHandler(schedulingSvc),
		Registration:        registration.NewHandler(registrationSvc),
	})

	classes := n / 100
	tokens := make([]string, n*2)
	sessionRows := make([][]any, n*2)
	for i := range tokens {
		var rawToken [32]byte
		if _, err := rand.Read(rawToken[:]); err != nil {
			t.Fatal(err)
		}
		digest := sha256.Sum256(rawToken[:])
		tokens[i] = base64.RawURLEncoding.EncodeToString(rawToken[:])
		sessionRows[i] = []any{digest[:], int64(1 + i), int64(1), time.Now().Add(time.Hour)}
	}

	if _, err := ownerPool.CopyFrom(
		ctx,
		pgx.Identifier{"iam", "user_sessions"},
		[]string{"token_digest", "user_id", "auth_version", "expires_at"},
		pgx.CopyFromRows(sessionRows),
	); err != nil {
		t.Fatalf("seed user_sessions: %v", err)
	}

	// Pre-warm the application pool so burst timing does not include initial TCP/TLS setup.
	conns := make([]*pgxpool.Conn, poolSize)
	for i := range conns {
		conns[i], err = appPool.Acquire(ctx)
		if err != nil {
			t.Fatalf("warm pool conn %d: %v", i, err)
		}
	}
	for _, conn := range conns {
		conn.Release()
	}

	type receiptPayload struct {
		Accepted   bool   `json:"accepted"`
		ResultCode string `json:"result_code"`
	}

	for which, scenario := range []string{"spread", "hot"} {
		var done, readyWG sync.WaitGroup
		var start time.Time
		gate := make(chan struct{})
		durations := make([]time.Duration, n)
		codes := make([]string, n)

		done.Add(n)
		readyWG.Add(n)
		for i := range n {
			go func(idx int) {
				defer done.Done()
				sectionID := 501 + idx%classes
				labID := 1 + (idx%classes)*3 + (idx/classes)%3
				if which == 1 {
					sectionID = 651
					labID = 451 + idx%3
				}
				body := fmt.Sprintf(`{"section_id":%d,"lab_id":%d}`, sectionID, labID)
				req := httptest.NewRequest(http.MethodPost, "/api/v1/registrations", strings.NewReader(body))
				req.Header.Set("Content-Type", "application/json")
				req.Header.Set("Authorization", "Bearer "+tokens[which*n+idx])

				readyWG.Done()
				<-gate

				w := httptest.NewRecorder()
				router.ServeHTTP(w, req)
				durations[idx] = time.Since(start)

				var rec receiptPayload
				if err := json.Unmarshal(w.Body.Bytes(), &rec); err != nil ||
					(w.Code != http.StatusOK && w.Code != http.StatusConflict) ||
					rec.Accepted != (w.Code == http.StatusOK) {
					codes[idx] = fmt.Sprintf("http_%d", w.Code)
					return
				}
				codes[idx] = rec.ResultCode
			}(i)
		}

		readyWG.Wait()
		start = time.Now()
		close(gate)
		done.Wait()

		sort.Slice(durations, func(i, j int) bool { return durations[i] < durations[j] })
		counts := make(map[string]int)
		for _, code := range codes {
			counts[code]++
		}

		var drift int
		if err := ownerPool.QueryRow(ctx, `SELECT count(*) FROM audit.enrollment_count_mismatches`).Scan(&drift); err != nil {
			t.Fatalf("query enrollment_count_mismatches: %v", err)
		}

		t.Logf(
			"case=%s pool=%d n=%d p50=%v p95=%v p99=%v last=%v counts=%v drift=%d",
			scenario,
			poolSize,
			n,
			durations[n/2-1],
			durations[n*95/100-1],
			durations[n*99/100-1],
			durations[n-1],
			counts,
			drift,
		)

		if drift != 0 ||
			(which == 0 && counts["00000"] != n) ||
			(which == 1 && (counts["00000"] != 120 || counts["P1005"]+counts["P1006"] != n-120)) {
			t.Fatalf("unexpected burst result for %s: counts=%v drift=%d", scenario, counts, drift)
		}
	}
}
