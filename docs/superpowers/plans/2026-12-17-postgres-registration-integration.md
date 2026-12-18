# PostgreSQL Course Registration Integration Implementation Plan

> **Historical note (2026-12-18):** Kế hoạch bên dưới phản ánh cấu trúc triển khai ban đầu ngày 2026-12-17 (`internal/modules/{iam,scheduling,registration}`, `internal/server/router.go`, `compose.yaml`). Sau đợt refactor ngày 2026-12-18, bố cục mã nguồn hiện hành được chuẩn hóa trong [AGENTS.md](file:///home/quan/workspace/personal/projects/course-registration-system/AGENTS.md) (`internal/{entity,dao,service,admin,handler,router,server}`, `web/`, `docker/`).

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Tích hợp toàn bộ mô hình 8 PostgreSQL schema và 11 hàm `api.*` từ `dang_ky_hoc_phan_go_postgresql` vào kiến trúc Go/Gin modular monolith của `course-registration-system`, với 10 HTTP endpoint dưới `/api/v1`, tách biệt 2 pool runtime (`reg_app`, `reg_auth`), chuẩn hóa lỗi/logging/middleware, và bộ kiểm thử unit/integration/load đầy đủ trên PostgreSQL 19.

**Architecture:** PostgreSQL giữ toàn bộ luật nghiệp vụ, khóa giao dịch, sĩ số, RBAC (`iam.require_actor`) và audit trail sau 11 hàm `SECURITY DEFINER` trong schema `api`. Tầng Go tổ chức theo các module domain đang hoạt động ở Giai đoạn 1 (`internal/modules/{iam,scheduling,registration}`), tách `handler -> service -> repository`, dùng `sqlc` (từ hợp đồng `db/sqlc/`) cho 8 hàm và `pgx` (`DBTX`) trực tiếp cho 3 hàm `RETURNS TABLE`, cùng middleware chỉ parse & hash Bearer token thành `SessionDigest` vào `context.Context` để tránh query kiểm tra phiên lặp lại.

**Tech Stack:** Go `1.26.12`, Gin `v1.12.0`, `pgx/v5 v5.13.0`, `github.com/alexedwards/argon2id v1.0.0`, PostgreSQL `19-alpine`, `goose v3.27.0`, `sqlc v1.31.1`.

**Spec:** [2026-12-17-postgres-registration-integration-design.md](file:///home/quan/workspace/personal/projects/course-registration-system/docs/superpowers/specs/2026-12-17-postgres-registration-integration-design.md)

## Global Constraints

- Không sửa đổi hoặc loại bỏ business rule, trigger, constraint, view hay chữ ký hàm PostgreSQL chỉ để `sqlc` parse được.
- Giữ nguyên hai role runtime cố định `reg_app` (`DATABASE_URL`) và `reg_auth` (`AUTH_DATABASE_URL`) với kích thước pool cấu hình độc lập; `internal/config/config.go` tuyệt đối không đọc `MIGRATION_DATABASE_URL` và không tự đọc `.env`.
- Không chứa `CREATE ROLE` hay mật khẩu cứng trong `db/migrations/`; triển khai luôn theo thứ tự: bootstrap role -> chạy `goose` bằng chủ schema (`00001`–`00006`) -> chạy Go Gin.
- `00006_api_grants.sql` chỉ cấp `USAGE ON SCHEMA api` và `EXECUTE` trên đúng 2 + 9 hàm `api.*`; báo lỗi rõ ràng nếu thiếu role khi Up, và Down chỉ `REVOKE` (không xóa role).
- Mọi HTTP error (gồm cả `NoRoute` 404, `NoMethod` 405, middleware và handler) dùng chung `httpx.ErrorResponse` (`{"code", "error"}`), ngoại trừ biên nhận nghiệp vụ `ReceiptResponse` (`200`/`409`) của `POST /api/v1/registrations` và healthcheck `/health`.
- Never pass `*gin.Context` below HTTP handlers; dùng distinct domain types (`UserID`, `RoleCode`, `SessionDigest`, `OfferingID`, `SectionID`, `LabID`, `SemesterID`, `EnrollmentID`); bật `DisallowUnknownFields()` và `http.MaxBytesReader` (8192 bytes) cho JSON body.
- Không auto-retry `POST /api/v1/registrations`; chỉ retry giới hạn khi gặp SQLSTATE `40001` cho read và `POST /api/v1/registrar/cancel-section`, hết lượt trả `409 Conflict`.
- Không ghi mật khẩu, `Authorization` header, bearer token thô hay token digest vào log; giữ `make test` thuần unit test (không `t.Skip` bằng biến môi trường), integration test dùng `//go:build integration`, load test dùng `//go:build load`.

## Review Focus

- JSON payload giả mạo hoặc dị dạng (`{"section_id":1,"student_id":2}`, hai JSON object nối tiếp trong body, payload > 8192 bytes, `enabled` bị thiếu/`null` ở `PUT /api/v1/admin/users/:id/roles/:role`) -> phải trả `400` (`code: "invalid_request"`), được test ở Task 5, Task 7, Task 9.
- Phiên không hợp lệ/hết hạn/bị thu hồi/tài khoản bị khóa (`Authorization` thiếu, sai scheme, token khác 32 byte rawurl-base64, SQLSTATE `28000`, `is_active=false`) -> trả `401` (`code: "unauthorized"`), login sai/thiếu user vẫn chạy dummy Argon2id và log không rò token/password, được test ở Task 6, Task 7, Task 11.
- Sai quyền hoặc thiếu hồ sơ sinh viên/đích không tồn tại (staff gọi `/registrations`, student gọi `/registrar/*` hoặc `/admin/*` -> `42501` -> `403`; `PUT /admin/users/:id/roles/:role` với user/role không tồn tại -> `23503` -> `404`), được test ở Task 7, Task 9, Task 11.
- Xung đột đồng thời `40001` và giao dịch không rõ trạng thái (`POST /api/v1/registrations` không retry khi `40001`; `cancel_underfilled` retry tối đa 3 lần khi `40001` và trả `409` nếu vẫn xung đột; `P1018`/`P1020` trước biên nhận trả `409` `ErrorResponse`, từ chối trong biên nhận trả `409` `ReceiptResponse`), được test ở Task 5, Task 9, Task 11.
- Tải đăng nhập đồng loạt (`MAX_PASSWORD_HASHES` và `LOGIN_RATE_LIMIT_*` trả `429`) không làm cạn `appPool` (`DATABASE_URL`) và không bóp nghẹt burst `10.000–15.000` request `/api/v1/registrations`, được test ở Task 6, Task 7, Task 11.

---

## File Structure

- `compose.yaml`, `.env.example`, `Makefile`, `db/init/01_create_roles.sql`: cấu hình PostgreSQL 19 local với `reg_owner`, `reg_app`, `reg_auth` và các target bootstrap/migrate/sqlc/test/load.
- `db/migrations/00001_academic.sql` .. `00006_api_grants.sql`: 6 migration `goose` chuyển nguyên vẹn từ `01_to_chuc_dao_tao.sql`, `02_dang_ky_hoc_phan.sql` và `grants.sql`.
- `sqlc.yaml`, `db/sqlc/00_api_contract.sql`, `db/queries/api.sql`: hợp đồng `sqlc` cho 8 hàm `api.*` và 3 view trả về.
- `internal/config/config.go`, `internal/config/config_test.go`: đọc cấu hình runtime (2 DSN, pool sizes, hash concurrency, login rate limit).
- `internal/database/pool.go`, `internal/database/pool_integration_test.go`, `internal/database/contract_integration_test.go`: quản lý pool `pgxpool`, wrapper `Store`/`Queries`, test ranh giới quyền và kiểm tra sai lệch `db/sqlc/` với `pg_catalog`.
- `internal/httpx/errors.go`, `internal/httpx/json.go`, `internal/httpx/retry.go`, `internal/httpx/httpx_test.go`: `ErrorResponse`, ánh xạ `PgError`, strict JSON decode, helper parse path/query ID và `RetryOnSerializationConflict`.
- `internal/middleware/request_id.go`, `logger.go`, `body_limit.go`, `auth.go`, `ratelimit.go`, `middleware_test.go`: chuỗi middleware HTTP không query DB, định nghĩa `middleware.SessionDigest` và an toàn với `-race`.
- `internal/modules/iam/{types,dto,repository,service,handler}.go` (+ unit tests): login, logout, gán/thu hồi role.
- `internal/modules/scheduling/{types,dto,repository,service,handler}.go` (+ unit tests): tra cứu lựa chọn lớp/nhóm TH (`api.class_options`).
- `internal/modules/registration/{types,dto,repository,service,handler}.go` (+ unit tests): đăng ký/đổi lớp, hủy đăng ký, xem đăng ký của tôi, xem lớp thiếu sĩ số, rà song hành, xác nhận hủy lớp thiếu sĩ số.
- `internal/handler/health.go`, `internal/server/router.go`, `internal/server/router_test.go`, `cmd/api/main.go`: healthcheck 2 pool, gắn 10 route `/api/v1`, chuẩn hóa `NoRoute`/`NoMethod`, graceful shutdown 2 pool.
- `internal/server/api_integration_test.go`, `internal/server/load_test.go`: integration test E2E và burst load test 10k/15k.
- `AGENTS.md`, `README.md`: tài liệu hóa kiến trúc và lệnh vận hành mới.

---

### Task 1: Bootstrap PostgreSQL Roles, Compose, Env & Makefile

**Files:**
- Create: `db/init/01_create_roles.sql`
- Modify: `compose.yaml`
- Modify: `.env.example`
- Modify: `Makefile`

**Interfaces:**
- Produces: PostgreSQL local có 3 role `reg_owner` (chủ schema cho `MIGRATION_DATABASE_URL`), `reg_app` (`DATABASE_URL`), `reg_auth` (`AUTH_DATABASE_URL`) và các target `make db-bootstrap`, `make migrate-up`, `make migrate-down`, `make migrate-status`, `make test-load`.

- [ ] **Step 1: Tạo `db/init/01_create_roles.sql` khởi tạo role idempotent cho môi trường dev/CI**
  - Dùng khối `DO $$ ... $$` tạo `reg_owner`, `reg_app`, `reg_auth` nếu chưa tồn tại trong `pg_roles` với `LOGIN` (mật khẩu dev cục bộ khớp `.env.example`, không `SUPERUSER`, `CREATEDB`, `CREATEROLE`).
  - Cấp `GRANT CREATE ON DATABASE course_registration TO reg_owner;` và `GRANT USAGE, CREATE ON SCHEMA public TO reg_owner;` (để `goose` tạo `goose_db_version` bằng `reg_owner`).
  - Đảm bảo `reg_app` và `reg_auth` không nhận quyền tạo schema/bảng trên `public` (`REVOKE CREATE ON SCHEMA public FROM PUBLIC;` — mặc định PostgreSQL 15+ đã thu hồi).

- [ ] **Step 2: Cập nhật `compose.yaml` và `.env.example`**
  - Trong `compose.yaml`, mount `./db/init:/docker-entrypoint-initdb.d:ro` vào service `postgres`.
  - Trong `.env.example`, cập nhật mẫu:
    - `DATABASE_URL=postgres://reg_app:reg_app@localhost:5432/course_registration?sslmode=disable`
    - `AUTH_DATABASE_URL=postgres://reg_auth:reg_auth@localhost:5432/course_registration?sslmode=disable`
    - `MIGRATION_DATABASE_URL=postgres://reg_owner:reg_owner@localhost:5432/course_registration?sslmode=disable`
    - `DB_MAX_CONNS=16`, `AUTH_DB_MAX_CONNS=2`, `MAX_PASSWORD_HASHES=4`, `LOGIN_RATE_LIMIT_RPS=20`, `LOGIN_RATE_LIMIT_BURST=40`.

- [ ] **Step 3: Cập nhật `Makefile`**
  - Đặt `MIGRATION_DATABASE_URL ?= postgres://reg_owner:reg_owner@localhost:5432/course_registration?sslmode=disable`.
  - Đặt `BOOTSTRAP_DATABASE_URL ?= postgres://postgres:postgres@localhost:5432/course_registration?sslmode=disable`.
  - Trỏ `migrate-up`, `migrate-down`, `migrate-status` sang `"$(MIGRATION_DATABASE_URL)"`.
  - Thêm `db-bootstrap`: chạy `psql -v ON_ERROR_STOP=1 "$(BOOTSTRAP_DATABASE_URL)" -f db/init/01_create_roles.sql`.
  - Hỗ trợ DB tách biệt cho integration & load benchmark (vì `seed.sql` giả định ID bắt đầu từ `1` trên DB sạch chưa chạy `03_kiem_thu.sql` hay test khác): thêm `test-integration` (`go test -tags integration -count=1 ./...`) và `test-load` (`go test -tags load -count=1 -v ./internal/server/...`) đọc `TEST_OWNER_DSN`, `TEST_API_DSN`, `TEST_AUTH_DSN` (kèm hướng dẫn/target tạo DB cô lập từ template/bootstrap khi cần).

- [ ] **Step 4: Kiểm tra khởi động PostgreSQL 19 và role bootstrap**
  - Run: `make db-down && docker volume rm -f course-registration-system_postgres_data || true` (nếu cần reset DB trống) rồi `make db-up && make db-bootstrap`.
  - Verify bằng `psql "$(BOOTSTRAP_DATABASE_URL)" -c "\du reg_*"`: thấy đủ `reg_owner`, `reg_app`, `reg_auth`, không role nào là `Superuser`.

---

### Task 2: Chuyển DDL sang 6 Goose Migrations & Kiểm chứng trên PostgreSQL 19

**Files:**
- Create: `db/migrations/00001_academic.sql`
- Create: `db/migrations/00002_catalog_scheduling_base.sql`
- Create: `db/migrations/00003_scheduling_calendars_and_enrollments.sql`
- Create: `db/migrations/00004_policy_and_registration_engine.sql`
- Create: `db/migrations/00005_iam_and_api.sql`
- Create: `db/migrations/00006_api_grants.sql`

**Interfaces:**
- Consumes: `/mnt/c/Users/ACER/Downloads/dang_ky_hoc_phan_go_postgresql/sql/01_to_chuc_dao_tao.sql`, `/mnt/c/Users/ACER/Downloads/dang_ky_hoc_phan_go_postgresql/sql/02_dang_ky_hoc_phan.sql`, `/mnt/c/Users/ACER/Downloads/dang_ky_hoc_phan_go_postgresql/gin/grants.sql`.
- Produces: Toàn bộ 8 schema, 35 bảng, 7 view, 38 hàm và quyền cho `reg_app` / `reg_auth` thuộc sở hữu của `reg_owner`.

- [ ] **Step 1: Tạo `db/migrations/00001_academic.sql`**
  - Chuyển nguyên văn nội dung [01_to_chuc_dao_tao.sql](file:///mnt/c/Users/ACER/Downloads/dang_ky_hoc_phan_go_postgresql/sql/01_to_chuc_dao_tao.sql#L5-L64) vào `-- +goose Up` (bỏ `BEGIN;`/`COMMIT;`, giữ `SET LOCAL search_path = pg_catalog, pg_temp;`, thêm `RESET search_path;` ở cuối block).
  - Trong `-- +goose Down`, thêm `DROP SCHEMA IF EXISTS academic CASCADE;`.

- [ ] **Step 2: Tạo `db/migrations/00002_catalog_scheduling_base.sql` đến `00005_iam_and_api.sql`**
  - Chia theo đúng thứ tự phụ thuộc trong [02_dang_ky_hoc_phan.sql](file:///mnt/c/Users/ACER/Downloads/dang_ky_hoc_phan_go_postgresql/sql/02_dang_ky_hoc_phan.sql):
    - `00002_catalog_scheduling_base.sql`: lines `17-287`.
    - `00003_scheduling_calendars_and_enrollments.sql`: lines `288-602`.
    - `00004_policy_and_registration_engine.sql`: lines `603-1180`.
    - `00005_iam_and_api.sql`: lines `1182-1444`.
  - Quy tắc chuyển đổi bắt buộc cho cả 4 file:
    1. Bỏ `BEGIN;` / `COMMIT;` ngoài cùng; thêm `SET LOCAL search_path = pg_catalog, pg_temp;` ở đầu `-- +goose Up` và `RESET search_path;` ở cuối `-- +goose Up`.
    2. Bọc **mọi** `CREATE FUNCTION ... $$ ... $$;` trong `-- +goose StatementBegin` và `-- +goose StatementEnd`.
    3. Không thay đổi bất kỳ câu lệnh `CREATE TABLE`, `ALTER TABLE`, `CREATE VIEW`, `CREATE TRIGGER`, `CREATE CONSTRAINT TRIGGER`, `CREATE FUNCTION`, `ERRCODE`, `SECURITY DEFINER`, `REVOKE EXECUTE ... FROM PUBLIC` nào.
    4. Mỗi file có `-- +goose Down` hoàn tác đối xứng các đối tượng mà file đó tạo (hoặc drop ngược thứ tự).

- [ ] **Step 3: Tạo `db/migrations/00006_api_grants.sql`**
  - `-- +goose Up` bọc bằng `-- +goose StatementBegin` / `-- +goose StatementEnd`:
    - `DO $$` kiểm tra `EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'reg_app')` và `'reg_auth'`, nếu thiếu thì `RAISE EXCEPTION 'Required PostgreSQL roles reg_app and reg_auth must be bootstrapped before running migrations'`.
    - Thực thi đúng tập `GRANT USAGE ON SCHEMA api TO reg_app, reg_auth;` và `GRANT EXECUTE ON FUNCTION ...` cho `reg_auth` (2 hàm) và `reg_app` (9 hàm) từ [grants.sql](file:///mnt/c/Users/ACER/Downloads/dang_ky_hoc_phan_go_postgresql/gin/grants.sql).
  - `-- +goose Down`: `REVOKE EXECUTE ON FUNCTION ... FROM reg_auth;`, `REVOKE EXECUTE ON FUNCTION ... FROM reg_app;`, `REVOKE USAGE ON SCHEMA api FROM reg_app, reg_auth;` — **không** `DROP ROLE`.

- [ ] **Step 4: Kiểm chứng migration up/down và chạy `03_kiem_thu.sql` trên PostgreSQL 19**
  - Run: `make migrate-up && make migrate-status` -> Expected: 6 migrations applied.
  - Run: `psql -v ON_ERROR_STOP=1 "$(MIGRATION_DATABASE_URL)" -f /mnt/c/Users/ACER/Downloads/dang_ky_hoc_phan_go_postgresql/sql/03_kiem_thu.sql` -> Expected: exit 0 (tất cả `ASSERT` pass, kết thúc `ROLLBACK`).
  - Test rollback/reapply vòng tròn: `make migrate-down` lặp tới `0` rồi `make migrate-up` lên lại `6` -> Expected: exit 0, không lỗi dependency.

---

### Task 3: Hợp đồng `db/sqlc/`, Queries và Dependency `argon2id`

**Files:**
- Modify: `sqlc.yaml`
- Create: `db/sqlc/00_api_contract.sql`
- Create: `db/queries/api.sql`
- Modify: `go.mod`, `go.sum`
- Regenerate: `internal/database/{db.go,models.go,querier.go,health.sql.go,api.sql.go}`

**Interfaces:**
- Produces: `database.Querier` gồm `Ping`, `OpenSession`, `Logout`, `CancelEnrollment`, `ClassOptions`, `UnderfilledSections`, `ReviewCorequisites`, `CancelUnderfilled`, `SetRole` cùng các model `SchedulingRegistrationOption`, `SchedulingUnderfilledSection`, `RegistrationCorequisiteReview`.

- [ ] **Step 1: Tạo `db/sqlc/00_api_contract.sql` mô phỏng đúng hình dạng 3 view & 8 hàm cho `sqlc`**
  - Khai báo schema `scheduling`, `registration`, `api` (chỉ phục vụ `sqlc`, **không** nằm trong `db/migrations/`).
  - Khai báo 3 table mô phỏng cột và tính nullability của:
    - `scheduling.registration_options` (12 cột; `lab_id`, `lab_code`, `lab_capacity`, `lab_enrollment`, `lab_remaining` nullable; các cột còn lại `NOT NULL`).
    - `scheduling.underfilled_sections` (13 cột theo `scheduling.section_overview` + `missing_count`; `min_enrollment`, `cancelled_at` nullable).
    - `registration.corequisite_reviews` (10 cột gồm cả `missing_requirement text NOT NULL`; `lab_id` nullable; `cancelled_section_ids bigint[] NOT NULL`).
  - Khai báo chữ ký 8 hàm `api.*` mà `sqlc` hỗ trợ (`open_session`, `logout`, `cancel_enrollment`, `class_options`, `underfilled`, `review_corequisites`, `cancel_underfilled`, `set_role`) kèm comment đầu file ghi rõ: chỉ dùng cho `sqlc generate`, không thực thi lên PostgreSQL.

- [ ] **Step 2: Tạo `db/queries/api.sql` cho 8 hàm và cập nhật `sqlc.yaml`**
  - Trong `sqlc.yaml`, đổi `schema: "db/migrations"` thành `schema: "db/sqlc"`.
  - Trong `db/queries/api.sql`, viết đủ 8 query (`OpenSession :one`, `Logout :exec`, `CancelEnrollment :exec`, `ClassOptions :many`, `UnderfilledSections :many`, `ReviewCorequisites :many`, `CancelUnderfilled :one`, `SetRole :exec`) dùng `sqlc.arg(...)` có ép kiểu tường minh (`::bytea`, `::bigint`, `::text`, `::boolean`).

- [ ] **Step 3: Thêm `github.com/alexedwards/argon2id` và chạy `make sqlc`**
  - Run: `go get github.com/alexedwards/argon2id@v1.0.0 && make sqlc && go build ./...`
  - Expected: `sqlc generate` thoát mã `0`, tạo `internal/database/api.sql.go` và `internal/database/models.go`, `go build ./...` thành công.

---

### Task 4: Mở rộng Runtime Config & Dual Pool (`internal/config`, `internal/database`)

**Files:**
- Modify: `internal/config/config.go`
- Modify: `internal/config/config_test.go`
- Modify: `internal/database/pool.go`
- Modify: `internal/database/pool_integration_test.go`

**Interfaces:**
- Produces:
  - `config.Config` với `Address`, `GinMode`, `DatabaseURL`, `AuthDatabaseURL`, `DBMaxConns int32`, `AuthDBMaxConns int32`, `MaxPasswordHashes int`, `LoginRateLimitRPS float64`, `LoginRateLimitBurst int`.
  - `database.PoolConfig{URL string, MaxConns int32}` và `database.NewPool(ctx context.Context, cfg PoolConfig) (*pgxpool.Pool, error)`.
  - `Store.DB() DBTX` (hoặc expose `pool` qua `DBTX` cho 3 hàm `pgx` trực tiếp mà không tạo wrapper song song).

- [ ] **Step 1: Viết unit test thất bại trong `internal/config/config_test.go`**
  - Test `Load()` kiểm tra mặc định mới (`DBMaxConns=16`, `AuthDBMaxConns=2`, `MaxPasswordHashes=4`, `LoginRateLimitRPS=20`, `LoginRateLimitBurst=40`, `AuthDatabaseURL` hợp lệ).
  - Test các case invalid: `AUTH_DATABASE_URL` rỗng/sai scheme, `DB_MAX_CONNS <= 0`, `AUTH_DB_MAX_CONNS <= 0`, `MAX_PASSWORD_HASHES <= 0`, `LOGIN_RATE_LIMIT_RPS < 0`, `LOGIN_RATE_LIMIT_BURST <= 0` khi `RPS > 0`.
  - Test xác nhận dù đặt `MIGRATION_DATABASE_URL` bừa hay hợp lệ, `Config` không đọc và không chứa trường migration DSN.
  - Run: `go test ./internal/config/...` -> Expected: FAIL (missing fields/validation).

- [ ] **Step 2: Implement `internal/config/config.go` và kiểm tra unit test pass**
  - Reuse `validateDatabaseURL` cho cả `DATABASE_URL` và `AUTH_DATABASE_URL`.
  - Run: `go test ./internal/config/...` -> Expected: PASS.

- [ ] **Step 3: Cập nhật `internal/database/pool.go` nhận `PoolConfig{URL string, MaxConns int32}`**
  - Trong `NewPool(ctx context.Context, cfg PoolConfig)`, nếu `cfg.MaxConns <= 0` trả lỗi validation rõ ràng; gán `poolCfg.MaxConns = cfg.MaxConns` trước `pgxpool.NewWithConfig`.
  - Thêm `func (s *Store) DB() DBTX { return s.pool }` để các repository cần `pgx` trực tiếp (3 hàm `RETURNS TABLE`) chạy trên cùng `DBTX` mà không đụng thẳng `pgxpool.Pool` riêng lẻ.

- [ ] **Step 4: Cập nhật `internal/database/pool_integration_test.go` test cả `DATABASE_URL` (`reg_app`) và `AUTH_DATABASE_URL` (`reg_auth`)**
  - Dùng `config.Load()`, mở cả `appPool` và `authPool`, gọi `Ping`.
  - Kiểm tra `appPool` không đọc được `iam.users` (`42501`) và không gọi được `api.login_material` (`42501`); `authPool` không gọi được `api.logout` (`42501`).
  - Run: `go test -tags integration ./internal/database/...` -> Expected: PASS (khi PostgreSQL 19 đã migrate).

---

### Task 5: HTTP Shared Contract, Strict JSON, Error Mapping & Retry (`internal/httpx`)

**Files:**
- Create: `internal/httpx/errors.go`
- Create: `internal/httpx/json.go`
- Create: `internal/httpx/retry.go`
- Create: `internal/httpx/httpx_test.go`

**Interfaces:**
- Produces:
  - `type ErrorResponse struct { Code string \`json:"code"\`; Error string \`json:"error"\` }`
  - Sentinel errors: `ErrInvalidRequest`, `ErrUnauthorized`, `ErrForbidden`, `ErrNotFound`, `ErrConflict`, `ErrRateLimited`
  - `func WriteError(c *gin.Context, err error)`
  - `func DecodeStrictJSON(c *gin.Context, dst any) bool` (giới hạn `8192` bytes + `DisallowUnknownFields()` + check `io.EOF` thứ hai)
  - `func ParsePositiveID(raw string) (int64, error)`
  - `func RetryOnSerializationConflict(ctx context.Context, maxAttempts int, fn func() error) error`

- [ ] **Step 1: Viết unit tests thất bại trong `internal/httpx/httpx_test.go`**
  - Test `DecodeStrictJSON`: hợp lệ; unknown field (`{"section_id":1,"student_id":2}`) trả `400` `ErrorResponse{Code:"invalid_request"}`; 2 JSON object nối nhau trả `400`; body > 8192 bytes trả `400`; body rỗng trả `400`.
  - Test `WriteError`: ánh xạ đầy đủ `PgError{Code: "28000"}`->401, `"42501"`->403, `"22004"`->400, `"P1018"`->409 (`Code:"P1018"`), `"40001"`->409 (`Code:"concurrency_conflict"`), `ErrNotFound`->404 (`Code:"not_found"`), `ErrRateLimited`->429, `context.DeadlineExceeded`->504, lỗi thường->500 (không rò message gốc ra JSON!).
  - Test `RetryOnSerializationConflict`: chạy lại tối đa `maxAttempts` khi `PgError{Code: "40001"}`, dừng ngay không retry với `P1005` hoặc lỗi `io.EOF`, tôn trọng `ctx.Done()`.
  - Run: `go test ./internal/httpx/...` -> Expected: FAIL (package missing).

- [ ] **Step 2: Implement `errors.go`, `json.go`, `retry.go` và chạy test**
  - Run: `go test -race ./internal/httpx/...` -> Expected: PASS.

---

### Task 6: Middleware Stack (`internal/middleware`)

**Files:**
- Create: `internal/middleware/recovery.go`
- Create: `internal/middleware/request_id.go`
- Create: `internal/middleware/logger.go`
- Create: `internal/middleware/body_limit.go`
- Create: `internal/middleware/auth.go`
- Create: `internal/middleware/ratelimit.go`
- Create: `internal/middleware/middleware_test.go`

**Interfaces:**
- Consumes: `internal/httpx` (`ErrorResponse`, `ErrRateLimited`, `WriteError`).
- Produces:
  - `type SessionDigest [32]byte` cùng `func (d SessionDigest) Bytes() []byte` và `func SessionDigestFromContext(ctx context.Context) (SessionDigest, bool)` (không gây import vòng với `modules/*`).
  - `func Recovery() gin.HandlerFunc` (dùng `gin.CustomRecovery`, trả `500` theo `httpx.ErrorResponse` và log `slog.ErrorContext`)
  - `func RequestID() gin.HandlerFunc`, `func RequestIDFromContext(ctx context.Context) string`
  - `func Logger(logger *slog.Logger) gin.HandlerFunc`
  - `func MaxBodySize(limit int64) gin.HandlerFunc`
  - `func BearerAuth() gin.HandlerFunc`
  - `func LoginRateLimit(rps float64, burst int) gin.HandlerFunc`

- [ ] **Step 1: Viết unit tests thất bại trong `internal/middleware/middleware_test.go`**
  - `BearerAuth`: thiếu header, sai scheme (`Basic`), token không đúng base64url, token độ dài != 32 bytes -> đều abort `401` với `ErrorResponse{Code:"unauthorized"}` và **không** chạy handler kế tiếp; token hợp lệ -> chuyển đúng `sha256(raw)` vào `c.Request.Context()`.
  - `RequestID` + `Logger`: tái sử dụng hoặc tự sinh `X-Request-ID`, đặt header response, ghi log `slog` chứa `request_id` và `c.FullPath()`, và test xác nhận log KHÔNG chứa chuỗi `Authorization` hay Bearer token.
  - `LoginRateLimit`: cho phép tới `burst`, request kế tiếp trả `429` (`code: "rate_limited"`, header `Retry-After`), an toàn khi nhiều goroutine gọi đồng thời dưới `-race`; khi `rps == 0` luôn cho qua.
  - Run: `go test -race ./internal/middleware/...` -> Expected: FAIL.

- [ ] **Step 2: Implement 5 file middleware (dùng unexported struct context keys, cleanup map cho rate limiter không tạo goroutine rò rỉ hoặc dừng theo context/lazy eviction)**
  - Dùng lazy eviction / periodic sweep gắn với mutex trong `Allow(ip)` (không spawn goroutine nền vô chủ) để giữ lifecycle sạch sẽ và an toàn với `-race`.
  - Run: `go test -race ./internal/middleware/...` -> Expected: PASS.

---

### Task 7: `iam` Module (`internal/modules/iam`)

**Files:**
- Create: `internal/modules/iam/types.go`
- Create: `internal/modules/iam/dto.go`
- Create: `internal/modules/iam/repository.go`
- Create: `internal/modules/iam/service.go`
- Create: `internal/modules/iam/handler.go`
- Create: `internal/modules/iam/iam_test.go`

**Interfaces:**
- Consumes: `database.Querier` (`OpenSession`, `Logout`, `SetRole`), `database.DBTX` (`api.login_material`), `httpx`, `middleware.SessionDigest`, `middleware.SessionDigestFromContext`, `argon2id`.
- Produces:
  - `PasswordHash(password string) (string, error)` (dùng thông số Argon2id tương thích `Memory: 19456, Iterations: 2, Parallelism: 1, SaltLength: 16, KeyLength: 32`)
  - `iam.NewHandler(svc *Service) *Handler` với `Login`, `Logout`, `SetRole` cho router:
    - `POST /api/v1/login`
    - `POST /api/v1/logout`
    - `PUT /api/v1/admin/users/:id/roles/:role`

- [ ] **Step 1: Viết unit tests thất bại trong `internal/modules/iam/iam_test.go`**
  - `Login`: thành công trả `200` (`access_token`, `expires_at`) + `Cache-Control: no-store`; user không tồn tại vẫn chạy dummy hash và trả `401`; password sai trả `401`; body thiếu/field lạ trả `400`; username hoặc password rỗng trả `401`; khi semaphore `maxHashes` đầy trả `429`.
  - `Logout`: có `SessionDigest` trong context -> gọi `Logout` trả `204`; thiếu digest -> `401`.
  - `SetRole`: `:id <= 0` hoặc `:role` rỗng hoặc thiếu/null `"enabled"` -> `400`; `{"enabled": true}` và `{"enabled": false}` -> `204`; lỗi `ErrNotFound` (ánh xạ từ `23503` trong repository) -> `404`; lỗi `42501` -> `403`.
  - Run: `go test -race ./internal/modules/iam/...` -> Expected: FAIL.

- [ ] **Step 2: Implement `types.go`, `dto.go`, `repository.go`, `service.go`, `handler.go`**
  - Repository chạy `api.login_material` trực tiếp qua `authDB.QueryRow(...)`, chuyển `pgx.ErrNoRows` thành `ErrInvalidCredentials` (`Service` vẫn verify dummy hash khi absent!).
  - Repository chạy `OpenSession` trên `authQuerier`; `Logout` và `SetRole` trên `appQuerier`, chuyển `PgError{Code: "23503"}` trong `SetRole` thành `fmt.Errorf("set role: %w", httpx.ErrNotFound)`.
  - Run: `go test -race ./internal/modules/iam/...` -> Expected: PASS.

---

### Task 8: `scheduling` Module (`internal/modules/scheduling`)

**Files:**
- Create: `internal/modules/scheduling/types.go`
- Create: `internal/modules/scheduling/dto.go`
- Create: `internal/modules/scheduling/repository.go`
- Create: `internal/modules/scheduling/service.go`
- Create: `internal/modules/scheduling/handler.go`
- Create: `internal/modules/scheduling/scheduling_test.go`

**Interfaces:**
- Consumes: `database.Querier` (`ClassOptions`), `httpx`, `middleware.SessionDigest`, `middleware.SessionDigestFromContext`.
- Produces: `scheduling.NewHandler(svc *Service) *Handler` với `ListOfferingSections` cho `GET /api/v1/offerings/:id/sections`.

- [ ] **Step 1: Viết unit tests thất bại trong `internal/modules/scheduling/scheduling_test.go`**
  - `:id` không phải số nguyên dương -> `400`; thiếu `SessionDigest` -> `401`; service trả danh sách rỗng -> `200` `{"items":[]}`; service trả options (gồm cả lớp không có lab với `lab_id: null` và lớp có lab) -> `200` `{"items":[...]}`; lỗi `42501` -> `403`.
  - Run: `go test ./internal/modules/scheduling/...` -> Expected: FAIL.

- [ ] **Step 2: Implement `types.go`, `dto.go`, `repository.go`, `service.go`, `handler.go`**
  - `repository.ListClassOptions` dùng `httpx.RetryOnSerializationConflict(ctx, 3, ...)` bao quanh `q.ClassOptions(...)`.
  - Run: `go test -race ./internal/modules/scheduling/...` -> Expected: PASS.

---

### Task 9: `registration` Module (`internal/modules/registration`)

**Files:**
- Create: `internal/modules/registration/types.go`
- Create: `internal/modules/registration/dto.go`
- Create: `internal/modules/registration/repository.go`
- Create: `internal/modules/registration/service.go`
- Create: `internal/modules/registration/handler.go`
- Create: `internal/modules/registration/registration_test.go`

**Interfaces:**
- Consumes: `database.Querier` (`CancelEnrollment`, `UnderfilledSections`, `ReviewCorequisites`, `CancelUnderfilled`), `database.DBTX` (`api.request_section`, `api.my_enrollments`), `httpx`, `middleware.SessionDigest`, `middleware.SessionDigestFromContext`.
- Produces: `registration.NewHandler(svc *Service) *Handler` với 6 methods:
  - `RequestSection` -> `POST /api/v1/registrations`
  - `CancelEnrollment` -> `POST /api/v1/registrations/cancel`
  - `ListMyEnrollments` -> `GET /api/v1/enrollments`
  - `ListUnderfilledSections` -> `GET /api/v1/registrar/underfilled-sections`
  - `ListCorequisiteReviews` -> `GET /api/v1/registrar/corequisite-reviews`
  - `CancelUnderfilledSection` -> `POST /api/v1/registrar/cancel-section`

- [ ] **Step 1: Viết unit tests thất bại trong `internal/modules/registration/registration_test.go`**
  - `RequestSection`: body có `"student_id":2` -> `400`; `section_id <= 0` hoặc `lab_id <= 0` -> `400`; `accepted: true` -> `200` `ReceiptResponse`; `accepted: false` -> `409` `ReceiptResponse`; SQLSTATE `P1020`/`P1018` -> `409` `ErrorResponse`; kiểm chứng khi repo nhận `40001` trên `RequestSection` KHÔNG hề retry (chỉ gọi 1 lần) và trả `409`.
  - `CancelEnrollment`: `enrollment_id <= 0` -> `400`; thành công -> `204`; `P1018` -> `409`.
  - `ListMyEnrollments`: thiếu hoặc `semester_id <= 0` -> `400`; thành công -> `200` `{"items":[...]}` (rỗng vẫn là `[]`).
  - `ListUnderfilledSections` & `ListCorequisiteReviews`: thiếu/`<=0` `semester_id` -> `400`; `42501` -> `403`; thành công -> `200` `{"items":[...]}` (gồm `missing_requirement` ở `corequisite_reviews`).
  - `CancelUnderfilledSection`: `section_id <= 0` hoặc `reason` rỗng/toàn khoảng trắng -> `400`; retry tối đa 3 lần khi repo gặp `40001` rồi thành công -> `200` `{"affected":n}`; hết lượt vẫn `40001` -> `409`.
  - Run: `go test -race ./internal/modules/registration/...` -> Expected: FAIL.

- [ ] **Step 2: Implement `types.go`, `dto.go`, `repository.go`, `service.go`, `handler.go`**
  - `RequestSection`: gọi thẳng `db.QueryRow(ctx, "SELECT turn_no, accepted, result_code, detail, enrollment_id, policy_code FROM api.request_section($1, $2, $3, $4)", ...)` — **tuyệt đối không dùng** `RetryOnSerializationConflict`.
  - `ListMyEnrollments`: gọi thẳng `db.Query(ctx, "SELECT enrollment_id, offering_id, section_id, lab_id, credits, status FROM api.my_enrollments($1, $2)", ...)` trong `RetryOnSerializationConflict(ctx, 3, ...)` với `defer rows.Close()` và kiểm tra `rows.Err()`.
  - `ListUnderfilledSections`, `ListCorequisiteReviews`, `CancelUnderfilled`: bọc `RetryOnSerializationConflict(ctx, 3, ...)`.
  - Run: `go test -race ./internal/modules/registration/...` -> Expected: PASS.

---

### Task 10: Nối Dual Healthcheck, Router `/api/v1` và `cmd/api/main.go`

**Files:**
- Modify: `internal/handler/health.go`
- Modify: `internal/server/router.go`
- Modify: `internal/server/router_test.go`
- Modify: `cmd/api/main.go`

**Interfaces:**
- Consumes: `iam.Handler`, `scheduling.Handler`, `registration.Handler`, `middleware.*`, `httpx.ErrorResponse`, `config.Config`, `database.NewPool`, `database.NewStore`.
- Produces: `server.NewRouter(deps RouterDeps) *gin.Engine` và binary `cmd/api` quản lý trọn vòng đời 2 pool.

- [ ] **Step 1: Cập nhật `internal/server/router_test.go` cho hợp đồng mới (test thất bại trước)**
  - Test `NoRoute` trả `404` `{"code":"route_not_found","error":"route not found"}` và `NoMethod` trả `405` `{"code":"method_not_allowed","error":"method not allowed"}`.
  - Test `/health` trả `503` nếu **một trong hai** `appPool` hoặc `authPool` ping lỗi, và `200` chỉ khi cả hai khỏe.
  - Test `NewRouter` gắn đủ cả 10 route dưới `/api/v1` (route public `/api/v1/login` không bị `BearerAuth` chặn, 9 route còn lại trả `401` `{"code":"unauthorized",...}` khi thiếu Bearer token) và vẫn giữ `TestRouterIgnoresUntrustedForwardedHeaders`.
  - Run: `go test ./internal/server/...` -> Expected: FAIL.

- [ ] **Step 2: Cập nhật `internal/handler/health.go`, `internal/server/router.go` và `cmd/api/main.go`**
  - `HealthHandler` kiểm tra danh sách `DBPinger` (`appStore`, `authStore`).
  - `server.NewRouter` dùng `RouterDeps` struct (Config/RateLimit/Logger/Health/IAM/Scheduling/Registration) vì vượt 3 tham số (`go-best-practices`), gắn `middleware.RequestID()`, `middleware.Logger(deps.Logger)`, `middleware.Recovery()`, `SetTrustedProxies(nil)`, `HandleMethodNotAllowed = true`, `NoRoute`, `NoMethod`, `MaxBodySize(8192)`, `LoginRateLimit` trên `/api/v1/login`, và `BearerAuth` trên 9 route được bảo vệ.
  - `cmd/api/main.go` mở `appPool` (`cfg.DatabaseURL`, `cfg.DBMaxConns`) và `authPool` (`cfg.AuthDatabaseURL`, `cfg.AuthDBMaxConns`), khởi tạo đủ repository/service/handler, `defer` đóng theo thứ tự ngược (`authStore.Close()`, `appStore.Close()`).
  - Run: `go test -race ./... && make vet` -> Expected: PASS.

---

### Task 11: Integration Tests (Contract Drift + E2E) và Load Tests (10k–15k)

**Files:**
- Create: `internal/database/contract_integration_test.go` (`//go:build integration`)
- Create: `internal/server/api_integration_test.go` (`//go:build integration`)
- Create: `internal/server/load_test.go` (`//go:build load`)

**Interfaces:**
- Consumes: PostgreSQL 19 đã migrate (`TEST_OWNER_DSN`, `TEST_API_DSN`, `TEST_AUTH_DSN`), `server.NewRouter`, `iam.PasswordHash`.
- Produces: Kiểm thử tự động phát hiện sai lệch `db/sqlc/` vs `db/migrations/`, E2E 10 endpoint + phân quyền, và load test 10.000/15.000 request đồng thời trên 50.000 hồ sơ.

- [ ] **Step 1: Viết `internal/database/contract_integration_test.go` (`//go:build integration`)**
  - `TestAPIContractMatchesMigrations`:
    - Truy vấn `pg_catalog.pg_proc` cho mọi hàm thuộc schema `api` (xác nhận đúng 11 hàm, `prosecdef = true`, `search_path = 'pg_catalog, pg_temp'`, `PUBLIC` không có `EXECUTE`).
    - Đối chiếu tên hàm, `pg_get_function_identity_arguments(oid)` và `pg_get_function_result(oid)` của cả 11 hàm (8 hàm `sqlc` khớp `db/sqlc/00_api_contract.sql`, và 3 hàm `pgx` trực tiếp `login_material`, `request_section`, `my_enrollments` khớp chữ ký & cột mong đợi trong Go), đồng thời đối chiếu cột + kiểu dữ liệu từ `pg_attribute` của 3 view (`scheduling.registration_options`, `scheduling.underfilled_sections`, `registration.corequisite_reviews`) với `db/sqlc/00_api_contract.sql`.

- [ ] **Step 2: Viết `internal/server/api_integration_test.go` (`//go:build integration`)**
  - Chạy trên database integration riêng (`TEST_OWNER_DSN`, `TEST_API_DSN`, `TEST_AUTH_DSN`) đã migrate `00001`–`00006` (không chạy chung DB với `seed.sql` benchmark). Xác minh DB sạch ở đầu test hoặc cô lập dữ liệu test, không dùng `t.Skip` env var trong untagged unit test.
  - Kiểm tra toàn bộ kịch bản từ [api_test.go](file:///mnt/c/Users/ACER/Downloads/dang_ky_hoc_phan_go_postgresql/gin/api_test.go) **cộng thêm** 5 endpoint mới qua `httptest.NewRecorder()` + `server.NewRouter`:
    - `POST /api/v1/login` (student, registrar, admin, sai mật khẩu, unknown user)
    - `GET /api/v1/offerings/:id/sections` (xác nhận `available_seats` trước và sau khi đăng ký)
    - `POST /api/v1/registrations` (401 anonymous, 403 registrar, 400 `student_id` lạ, 200 đăng ký thành công, 200 đổi nhóm/lớp với `existing_id`, 409 khi đầy/trùng lịch)
    - `GET /api/v1/enrollments?semester_id=...`
    - `POST /api/v1/registrations/cancel` (409 cross-student, 204 chính chủ)
    - `GET /api/v1/registrar/underfilled-sections?semester_id=...` (403 student, 200 registrar)
    - `POST /api/v1/registrar/cancel-section` (403 student, 200 registrar)
    - `GET /api/v1/registrar/corequisite-reviews?semester_id=...` (kiểm tra dòng review xuất hiện khi hủy lớp song hành)
    - `PUT /api/v1/admin/users/:id/roles/:role` (403 non-admin, 404 user/role không tồn tại, 204 gán và thu hồi role)
    - Vô hiệu hóa `iam.users.is_active = false` -> `401`; `POST /api/v1/logout` -> `204` -> `401`; `audit.enrollment_count_mismatches` = `0`.

- [ ] **Step 3: Viết `internal/server/load_test.go` (`//go:build load`)**
  - Chuyển thể từ [load_test.go](file:///mnt/c/Users/ACER/Downloads/dang_ky_hoc_phan_go_postgresql/gin/load_test.go) đi qua full `server.NewRouter` (tắt hoặc chỉnh `LoginRateLimitRPS=0` để không bóp nghẹt burst test đăng ký).
  - Chạy trên một DB benchmark riêng vừa migrate `00001`–`00006` (chưa chạy `03_kiem_thu.sql` hay `api_integration_test.go`) và đã nạp `seed.sql` (50.000 hồ sơ, ID bắt đầu từ `1`); chạy hai kịch bản `spread` và `hot` với `TEST_BURST=10000` (hoặc `15000`) và `TEST_POOL=16`, assert `drift = 0`, `spread` nhận đủ `n` mã `00000`, `hot` nhận đúng `120` mã `00000` và `n - 120` mã `P1005`/`P1006`.

- [ ] **Step 4: Chạy toàn bộ unit test và integration test**
  - Run: `make test && go test -race ./... && make test-integration`
  - Expected: Tất cả unit tests và integration tests pass 100%, không race condition.

---

### Task 12: Cập nhật `AGENTS.md`, `README.md` và Xác minh Vận hành Thực tế

**Files:**
- Modify: `AGENTS.md`
- Modify: `README.md`

**Interfaces:**
- Produces: Tài liệu dự án đồng bộ với cấu trúc module, biến môi trường, quy trình bootstrap/migration và lệnh test/load mới.

- [ ] **Step 1: Cập nhật `AGENTS.md`**
  - Cập nhật Repository layout (`internal/modules/`, `internal/middleware/`, `internal/httpx/`, `db/init/`, `db/sqlc/`), quy tắc dual pools (`DATABASE_URL` = `reg_app`, `AUTH_DATABASE_URL` = `reg_auth`, `MIGRATION_DATABASE_URL` tách khỏi runtime config), quy tắc `sqlc` + `pgx` hybrid, quy tắc retry `40001` vs cấm retry `request_section`, phân loại test `unit` / `integration` / `load` (`make test-load`).

- [ ] **Step 2: Cập nhật `README.md`**
  - Hướng dẫn khởi tạo từ đầu: `make db-up`, `make db-bootstrap`, `make migrate-up`, chạy API với `DATABASE_URL` & `AUTH_DATABASE_URL`, danh sách 10 endpoint `/api/v1/*`, và cách chạy `make test-integration` / `make test-load` trên DB test/benchmark riêng.

- [ ] **Step 3: Chạy full verification trước khi kết thúc**
  - Run: `make fmt && make vet && make test && go test -race ./... && make build`
  - Run: `make test-integration`
  - Khởi động `./bin/api` với `DATABASE_URL` (`reg_app`) và `AUTH_DATABASE_URL` (`reg_auth`), gọi thật `curl -sf http://localhost:8080/health`, `curl -sf http://localhost:8080/api/v1/health`, kiểm tra `404` trả `{"code":"route_not_found","error":"route not found"}`, rồi gửi `SIGTERM` xác nhận graceful shutdown sạch.
  - Chạy `make test-load` trên DB benchmark cô lập đã chạy `seed.sql` cho `TEST_BURST=10000` và `TEST_BURST=15000`, đối chiếu số liệu `p50`/`p95`/`p99` và `drift=0`.
