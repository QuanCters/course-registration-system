# Thiết kế tích hợp lõi đăng ký học phần PostgreSQL vào backend Go Gin

**Ngày:** 2026-12-17  
**Trạng thái:** Tài liệu thiết kế Giai đoạn 1 (đã hoàn thành); cấu trúc mã Go & Docker đã được refactor ngày 2026-12-18 theo [AGENTS.md](file:///home/quan/workspace/personal/projects/course-registration-system/AGENTS.md)  
**Nguồn tích hợp:** `/mnt/c/Users/ACER/Downloads/dang_ky_hoc_phan_go_postgresql`

> [!NOTE]
> Từ ngày 2026-12-18, cấu trúc gói Go từ thiết kế ban đầu (`internal/modules/{iam,scheduling,registration}`, `internal/server/router.go`, `compose.yaml`) đã được tổ chức lại theo kiến trúc phân tầng được quy định tại [AGENTS.md](file:///home/quan/workspace/personal/projects/course-registration-system/AGENTS.md): `internal/entity/`, `internal/dao/`, `internal/service/`, `internal/admin/`, `internal/handler/`, `internal/router/`, `internal/server/`, kèm `web/` và `docker/` (`compose.local.yaml`, `compose.prod.yaml`, `Dockerfile`). Logic PostgreSQL 8 schema / 11 hàm `api.*`, dual pool (`reg_app`/`reg_auth`) và hợp đồng HTTP vẫn giữ nguyên.

---

## 1. Mục tiêu và lý do

### Mục tiêu (Goals)
Tích hợp toàn bộ mô hình dữ liệu 8 schema và 11 hàm `api.*` của gói đăng ký học phần PostgreSQL vào khung dịch vụ Go `1.26.12` + Gin `v1.12.0` của `course-registration-system`, đạt các tiêu chuẩn sản phẩm và vận hành của dự án:
- Bảo toàn 100% logic nghiệp vụ, kiểm soát đồng thời (locking), sĩ số, điều kiện học thuật, lịch học, RBAC và audit trail trong PostgreSQL.
- Áp dụng tách biệt tối thiểu quyền kết nối DB: `reg_app` (`DATABASE_URL`), `reg_auth` (`AUTH_DATABASE_URL`) cho runtime với kích thước pool cấu hình độc lập, và tài khoản chủ schema (`MIGRATION_DATABASE_URL`) chỉ dùng cho `goose` migration/bootstrap.
- Hoàn thiện đủ **10 HTTP endpoint** dưới `/api/v1` (bao gồm 5 endpoint từ bản Gin mẫu gọi 6 hàm DB và 5 endpoint mới gọi 5 hàm DB còn lại) cùng `/health` kiểm tra sẵn sàng cho cả hai pool runtime.
- Tuân thủ kiến trúc module theo domain (`internal/modules/{iam,scheduling,registration}`), phân tách ranh giới `handler -> service -> repository`, DTO tường minh, structured logging bằng `log/slog`, middleware đầy đủ (Auth token parsing, Request ID, logging, rate limiting), và chuẩn hóa JSON error response.
- Giữ `make test` thuần unit test không phụ thuộc DB ngoài; phân tách **integration test** (`//go:build integration`) và **load test** 10.000–15.000 yêu cầu đồng thời trên 50.000 hồ sơ chạy trên PostgreSQL `19-alpine` của dự án.

### Không nằm trong phạm vi giai đoạn 1 (Non-goals)
- Không viết lại các quy tắc đăng ký, kiểm tra tiên quyết/song hành, giới hạn tín chỉ hoặc khóa sĩ số trong Go.
- Không triển khai các API quản trị danh mục đào tạo (`academic`, `catalog`), tạo tài khoản (`iam.users` provisioning), mở/đóng học kỳ/đợt đăng ký hay đối soát kết thúc học phần (`registration.close_enrollment`) — các phần này thuộc Giai đoạn 2.
- Không tạo sẵn các thư mục module rỗng cho `academic/`, `catalog/`, `policy/`, `audit/` khi chưa có mã chạy ở Giai đoạn 1.
- Không sửa đổi hợp đồng chữ ký hay xóa bỏ quy tắc trong SQL chỉ để `sqlc` parse được.
- Không triển khai rule engine bên ngoài; giữ nguyên điểm tích hợp `policy.evaluate_registration_policy(student_id, offering_id)` trong PostgreSQL.

### Tránh sai lệch (Anti-goals)
- Không dùng tài khoản chủ schema hoặc superuser cho tiến trình API runtime.
- Không chạy truy vấn kiểm tra phiên (`iam.require_actor` / `SELECT` session) thêm một lần ở middleware trước khi gọi hàm `api.*`, tránh nhân đôi số round-trip DB khi tải cao.
- Không tự động retry `POST /api/v1/registrations` khi mất kết nối hoặc chưa xác định trạng thái commit.
- Không ghi mật khẩu, `Authorization` header, bearer token thô hay token digest vào log.
- Không đọc `MIGRATION_DATABASE_URL` trong `internal/config/config.go`.

---

## 2. Phương án kiến trúc đã xem xét & lựa chọn

### Các phương án đã đối chiếu
1. **Phương án 1 (Đã chọn): Modular Monolith theo domain đang hoạt động (`internal/modules/{iam,scheduling,registration}`) + hợp đồng `db/sqlc/` & `pgx` lai**
   - Gom mã Go theo vertical slice tương ứng với các schema có API ở Giai đoạn 1 (`iam`, `scheduling`, `registration`), mỗi module gồm `handler`, `service`, `repository`, `dto`.
   - `db/migrations/` giữ nguyên toàn bộ DDL/function/trigger/view gốc theo thứ tự phụ thuộc bằng `goose`; `db/sqlc/` chỉ chứa bản khai báo hợp đồng cho `sqlc` sinh mã 8/11 hàm mà `sqlc v1.31.1` hỗ trợ (`open_session`, `logout`, `cancel_enrollment`, `class_options`, `underfilled`, `review_corequisites`, `cancel_underfilled`, `set_role`); 3 hàm `RETURNS TABLE(...)` (`login_material`, `request_section`, `my_enrollments`) gọi trực tiếp bằng `pgx` (`DBTX`) tại repository.
   - *Lý do chọn*: Phản ánh ranh giới 8 schema PostgreSQL, giữ code Giai đoạn 1 gọn (không tạo package rỗng), dễ mở rộng thêm module `academic`, `catalog`, `policy`, `audit` ở Giai đoạn 2, và tôn trọng `sqlc` mà không bóp méo SQL nghiệp vụ.

2. **Phương án 2 (Loại): Phân tầng ngang truyền thống (`internal/handler`, `internal/service`, `internal/repository`)**
   - *Lý do loại*: Không cần sửa mục layout trong `AGENTS.md`, nhưng khi Giai đoạn 2 thêm CRUD cho 4 domain còn lại sẽ dồn nhiều domain vào cùng package ngang.

3. **Các hướng bị loại ngay từ đầu**:
   - Nhúng thẳng `gin/api.go` làm package đơn lẻ (thiếu phân tầng DTO/`service`/`slog`, trả lỗi rỗng, thiếu 5 endpoint mới).
   - Chỉnh hàm PostgreSQL sang `SETOF` hoặc chạy `sqlc` live-DB introspection để ép `sqlc` sinh cả 11 hàm (vi phạm nguyên tắc không sửa SQL vì tool và gắn cứng `make sqlc` vào DB đang chạy).

---

## 3. Ràng buộc và cấu trúc hệ thống

### 3.1. Cấu trúc thư mục mục tiêu (Giai đoạn 1)

```text
cmd/
  api/
    main.go                  # Khởi tạo config, 2 pool runtime (app/auth), router, http.Server, graceful shutdown
internal/
  config/
    config.go                # Đọc biến môi trường runtime (không đọc MIGRATION_DATABASE_URL, không đọc .env)
    config_test.go
  database/
    pool.go                  # NewPool(ctx, dsn, maxConns), Store / DBTX, WithTx, Ping
    pool_integration_test.go
    db.go                    # Sinh bởi sqlc
    models.go                # Sinh bởi sqlc
    querier.go               # Sinh bởi sqlc
    *.sql.go                 # Sinh bởi sqlc từ db/queries/ và db/sqlc/
  httpx/                     # Quy ước dùng chung cho HTTP (DTO lỗi chuẩn, strict JSON decoder, mapper SQLSTATE -> HTTP)
    errors.go
    json.go
  middleware/
    request_id.go            # Sinh/truyền X-Request-ID vào context và response header
    logger.go                # Structured logging qua slog (dùng c.FullPath(), ẩn header nhạy cảm)
    auth.go                  # Tách Bearer token (32-byte base64url) -> SHA-256 digest -> context
    ratelimit.go             # Rate limit in-memory theo IP/route (bảo vệ /api/v1/login)
    body_limit.go            # Giới hạn kích thước body request (http.MaxBytesReader)
  handler/
    health.go                # GET /health và GET /api/v1/health kiểm tra cả appPool và authPool
  server/
    router.go                # Đăng ký middleware toàn cục, NoRoute/NoMethod, /health và nhóm /api/v1
    router_test.go
  modules/
    iam/                     # login, logout, set_role (Argon2id + semaphore, 2 pool)
      dto.go
      handler.go
      service.go
      repository.go
    scheduling/              # class_options
      dto.go
      handler.go
      service.go
      repository.go
    registration/            # request_section, cancel_enrollment, my_enrollments, underfilled, review_corequisites, cancel_underfilled
      dto.go
      handler.go
      service.go
      repository.go
db/
  init/                      # Script tạo role local reg_app, reg_auth cho PostgreSQL Docker khi khởi tạo lần đầu
  migrations/                # Nguồn DDL chính thức cho goose (8 schema, trigger, constraint, view, function, grants)
  queries/                   # Câu lệnh SQL cho sqlc (health + 8 hàm api.*)
  sqlc/                      # Hợp đồng schema tối giản chỉ dùng cho sqlc codegen (KHÔNG chạy lên DB thật)
```

*(Ghi chú — quyết định của người thiết kế)*:
- Các endpoint `/registrar/*` (`underfilled`, `review_corequisites`, `cancel_underfilled`) được đặt trong module `registration` ở Giai đoạn 1 vì chia sẻ quy trình hủy lớp - rà soát song hành và `registration.section_cancellations` / `registration.corequisite_reviews`, trong khi `scheduling` phục vụ tra cứu lịch & lựa chọn lớp (`class_options`). Khi Giai đoạn 2 mở CRUD lịch học phần, có thể giữ nguyên hoặc tách `underfilled` nếu cần.
- Đặt `internal/httpx/` (tên cụ thể theo giao thức HTTP, tránh tên chung chung `util`/`common` bị `AGENTS.md` cấm) để mọi handler dùng chung bộ decode JSON strict và ánh xạ lỗi thống nhất.
- Thư mục `internal/handler/health.go` được giữ nguyên vị trí cho healthcheck (hoặc kiểm tra cả hai `DBPinger`), tránh xáo trộn đường dẫn không cần thiết.
- `AGENTS.md` sẽ được cập nhật ở bước triển khai để phản ánh cấu trúc `internal/modules/`, `internal/middleware/`, `internal/httpx/`, `db/sqlc/` và hai pool kết nối.

---

## 4. Thiết kế chi tiết từng tầng

### 4.1. Database, Goose Migrations, Roles và Đồng bộ `sqlc`

#### Thứ tự Migration trong `db/migrations/`
Vì các schema trong `02_dang_ky_hoc_phan.sql` tham chiếu chéo lẫn nhau (ví dụ `scheduling.registration_options` phụ thuộc `registration.section_cancellations`; `scheduling.section_overview` phụ thuộc `registration.enrollments`; `registration.section_cancellations` có cột tham chiếu `iam.users`), các tệp migration `goose` phải giữ đúng thứ tự phụ thuộc sau khi chuyển từ `01_to_chuc_dao_tao.sql` và `02_dang_ky_hoc_phan.sql`:

1. `00001_academic.sql`: Tạo schema `academic` (`REVOKE ALL ... FROM PUBLIC`), các bảng `faculties`, `majors`, `specializations`, `cohorts`, `students`, `lecturers` và index.
2. `00002_catalog_scheduling_base.sql`: Tạo 7 schema còn lại (`catalog`, `scheduling`, `policy`, `registration`, `iam`, `audit`, `api`, đều `REVOKE ALL FROM PUBLIC`), `scheduling.semesters`, `scheduling.academic_years`, `registration.registration_phase`, `registration.registration_periods` + trigger `seed_registration_periods`/`guard_registration_periods`, `policy.phase_permissions`, `registration.active_period`, `policy.student_term_groups`, `policy.credit_limit_rules`, `policy.credit_limit`, `catalog.courses`, `catalog.course_majors`, `catalog.course_requirements`, `academic.student_completed_courses`, `scheduling.course_offerings`, `scheduling.sections`, `scheduling.lab_sections`.
3. `00003_scheduling_calendars_and_enrollments.sql`: `registration.section_cancellations`, view `scheduling.registration_options`, `scheduling.meetings`, `scheduling.class_periods` + trigger, `scheduling.section_schedules`, `scheduling.schedule_skips` + các trigger kiểm tra lịch/tuần, view `scheduling.actual_meetings`, `registration.enrollments` + trigger `sync_enrollment_count`/`reset_enrollment_counts`, view `audit.enrollment_count_mismatches`, `audit.enrollment_history`, view `scheduling.section_overview`, view `scheduling.underfilled_sections`, view `registration.affected_enrollments`.
4. `00004_policy_and_registration_engine.sql`: `academic.imported_course_attempts`, `policy.unmet_requirement_groups`, `policy.unmet_recommendations`, `registration.enforce_corequisites` + `CONSTRAINT TRIGGER enrollment_corequisites`, view `registration.corequisite_reviews`, `policy.elective_usage`, `policy.semester_usage`, `policy.below_minimum`, `policy.policy_versions` + `v1`, `policy.evaluate_registration_policy`, `registration.decide_section`, `audit.registration_turn_seq`, `audit.registration_receipts`, `registration.request_section`, `apply_section`, `register_section`, `switch_section`, `cancel_enrollment`, `close_enrollment`, `cancel_underfilled_section`.
5. `00005_iam_and_api.sql`: `iam.users`, `iam.roles`, `iam.permissions`, `iam.user_roles`, `iam.role_permissions` + dữ liệu vai trò/quyền cài sẵn, `iam.user_sessions`, `iam.bump_auth_version` + trigger, `iam.require_actor`, toàn bộ 11 hàm `api.*` (`SECURITY DEFINER`, `SET search_path = pg_catalog, pg_temp`) và `REVOKE EXECUTE ... FROM PUBLIC` cho tất cả 38 hàm.
6. `00006_api_grants.sql`: Kiểm tra `reg_app` và `reg_auth` đã tồn tại trong `pg_roles` (báo lỗi rõ ràng nếu thiếu), cấp `USAGE ON SCHEMA api` và `EXECUTE` trên đúng 2 hàm cho `reg_auth` (`login_material`, `open_session`) và 9 hàm cho `reg_app` (`logout`, `request_section`, `cancel_enrollment`, `my_enrollments`, `class_options`, `underfilled`, `review_corequisites`, `cancel_underfilled`, `set_role`).

**Quy ước kỹ thuật cho migration `goose`:**
- Bỏ `BEGIN;` / `COMMIT;` thủ công trong từng file SQL gốc vì `goose` tự bọc mỗi migration trong một transaction.
- Mọi khối `CREATE FUNCTION` hoặc `DO $$ ... $$` chứa dấu `;` phải được bọc trong `-- +goose StatementBegin` và `-- +goose StatementEnd`.
- Mỗi file có `-- +goose Down` hoàn tác đối xứng (từ trên xuống dưới `00006 -> 00001`). Riêng `-- +goose Down` của `00006_api_grants.sql` chỉ `REVOKE EXECUTE` và `REVOKE USAGE ON SCHEMA api` khỏi `reg_app` và `reg_auth`, **không xóa role**.
- Không dùng `psql` meta-command hay biến `:"api_role"` trong `db/migrations/`.

#### Chuẩn hóa Role PostgreSQL (`reg_app`, `reg_auth`) và thứ tự triển khai
- Chuẩn hóa cố định tên hai PostgreSQL role runtime là `reg_app` và `reg_auth` trên **tất cả** môi trường (dev, test, production).
- **Không** chứa `CREATE ROLE` hay mật khẩu cứng bên trong `db/migrations/`.
- Thứ tự triển khai thống nhất trên mọi môi trường:
  1. **Bootstrap roles**: Tạo `reg_app` và `reg_auth` với `LOGIN` (không có `SUPERUSER`, `CREATEDB`, `CREATEROLE`, không là chủ schema) trước khi chạy migration (trong Docker/CI dùng `db/init/01_create_roles.sql` và `make db-bootstrap`; trên môi trường vận hành do DBA cấp trước).
  2. **Chạy `goose` migration**: Thực thi `00001`–`00006` bằng `MIGRATION_DATABASE_URL` (chủ sở hữu các đối tượng database). Nếu thiếu `reg_app` hoặc `reg_auth`, `00006_api_grants.sql` fail ngay với thông báo hướng dẫn bootstrap role.
  3. **Khởi động Go Gin**: Chạy tiến trình API với `DATABASE_URL` (`reg_app`) và `AUTH_DATABASE_URL` (`reg_auth`), không cần thông tin đăng nhập của chủ schema.
- **Tách chủ schema khỏi `postgres` superuser**: Trong `compose.yaml` và test bootstrap, tạo role chủ sở hữu riêng (ví dụ `reg_owner`, dùng cho `MIGRATION_DATABASE_URL`) để xác minh ranh giới quyền thực sự (`42501` khi `reg_app` hoặc `reg_auth` thử truy cập bảng trực tiếp hoặc gọi chéo hàm của nhau). Cần kiểm tra boundary privileges này trong integration test giống `TestLoginAndPermissions`.

#### Hợp đồng `db/sqlc/` và kiểm thử chống sai lệch (Drift Detection)
- `sqlc.yaml` trỏ `schema: "db/sqlc"` và `queries: "db/queries"`, sinh mã vào `internal/database/`.
- `db/sqlc/00_api_contract.sql` chỉ khai báo:
  - 3 bảng mô phỏng hình dạng cột của 3 view mà hàm `SETOF` trả về (`scheduling.registration_options`, `scheduling.underfilled_sections`, `registration.corequisite_reviews`), giữ đúng kiểu dữ liệu và tính nullability thực tế trong PostgreSQL (ví dụ: ở `registration_options`, `lab_id`, `lab_code`, `lab_capacity`, `lab_enrollment`, `lab_remaining` là nullable, còn `available_seats` là `NOT NULL`).
  - Khai báo chữ ký của 8 hàm `api.*` không dùng `RETURNS TABLE(...)` để `sqlc` sinh code Go an toàn:
    1. `api.open_session(bigint, bigint, bytea) -> timestamptz`
    2. `api.logout(bytea) -> void`
    3. `api.cancel_enrollment(bytea, bigint) -> void`
    4. `api.class_options(bytea, bigint) -> SETOF scheduling.registration_options`
    5. `api.underfilled(bytea, bigint) -> SETOF scheduling.underfilled_sections`
    6. `api.review_corequisites(bytea, bigint) -> SETOF registration.corequisite_reviews`
    7. `api.cancel_underfilled(bytea, bigint, text) -> integer`
    8. `api.set_role(bytea, bigint, text, boolean) -> void`
- **3 hàm dùng `pgx` trực tiếp (`DBTX`)** tại repository tương ứng:
  1. `api.login_material(text)` -> `iam` repository (`QueryRow` scan `user_id`, `password_hash`, `auth_version`; phân biệt `pgx.ErrNoRows`).
  2. `api.request_section(bytea, bigint, *int64, *int64)` -> `registration` repository (`QueryRow` scan `turn_no`, `accepted`, `result_code`, `detail`, `enrollment_id`, `policy_code`).
  3. `api.my_enrollments(bytea, bigint)` -> `registration` repository (`Query` + `rows.Next()` + `rows.Err()` + `defer rows.Close()`).
- **Kiểm thử phát hiện sai lệch hợp đồng (Schema Contract Drift Test)**:
  - Trong bộ `//go:build integration`, viết `TestAPIContractMatchesMigrations` (kiểm tra trên DB đã chạy sạch `db/migrations/`):
    1. Truy vấn `pg_catalog.pg_proc` cho toàn bộ hàm thuộc `api` (`pronamespace = 'api'::regnamespace`), lấy tên hàm, danh sách kiểu đối số (`pg_get_function_identity_arguments(oid)`), kiểu trả về (`pg_get_function_result(oid)`).
    2. Truy vấn `pg_catalog.pg_attribute` cho 3 view (`scheduling.registration_options`, `scheduling.underfilled_sections`, `registration.corequisite_reviews`) lấy tên cột + kiểu dữ liệu.
    3. Parse nội dung `db/sqlc/00_api_contract.sql` (hoặc đối chiếu bảng đặc tả chữ ký hàm trong test dùng chung với contract SQL) và kiểm tra 100% khớp cho 8 hàm `sqlc`, đồng thời chạy một smoke call/describe (`pgx` prepare/execute trong transaction rollback hoặc kiểm tra kết quả `pg_get_function_result`) cho cả 3 hàm `pgx` trực tiếp (`login_material`, `request_section`, `my_enrollments`) để mọi thay đổi chữ ký hàm, đổi thứ tự tham số hay thêm/bớt cột ở `db/migrations/` làm fail integration test ngay lập tức.

---

### 4.2. Cấu hình và Vòng đời Hai Pool Runtime (`config`, `database`, `main.go`)

#### Biến môi trường trong `internal/config/config.go`
| Biến môi trường | Mặc định | Bắt buộc / Quy tắc | Mục đích |
|---|---|---|---|
| `PORT` | `8080` | Số nguyên `1..65535` | Cổng HTTP server |
| `GIN_MODE` | `debug` | `debug \| release \| test` | Chế độ Gin |
| `DATABASE_URL` | `postgres://reg_app:reg_app@localhost:5432/course_registration?sslmode=disable` | URL `postgres://` hoặc `postgresql://` hợp lệ với `pgxpool.ParseConfig` | Pool `reg_app` nghiệp vụ |
| `AUTH_DATABASE_URL` | `postgres://reg_auth:reg_auth@localhost:5432/course_registration?sslmode=disable` | URL `postgres://` hoặc `postgresql://` hợp lệ với `pgxpool.ParseConfig` | Pool `reg_auth` xác thực |
| `DB_MAX_CONNS` | `16` | Số nguyên dương `>= 1` | Giới hạn kết nối tối đa của `appPool` |
| `AUTH_DB_MAX_CONNS` | `2` | Số nguyên dương `>= 1` | Giới hạn kết nối tối đa của `authPool` |
| `MAX_PASSWORD_HASHES` | `4` | Số nguyên dương `>= 1` | Số phép kiểm tra Argon2id đồng thời tối đa |
| `LOGIN_RATE_LIMIT_RPS` | `20` | Số thực `>= 0` (`0` = tắt rate limit, hữu ích khi test riêng luồng/tải) | Tần suất refill token bucket cho `/api/v1/login` theo IP |
| `LOGIN_RATE_LIMIT_BURST` | `40` | Số nguyên `>= 1` (khi `RPS > 0`) | Burst tối đa mỗi IP cho `/api/v1/login` |

*(Ghi chú — quyết định của người thiết kế)*:
- Kiểm tra `DATABASE_URL` và `AUTH_DATABASE_URL` phải hợp lệ khi khởi động; không đọc `MIGRATION_DATABASE_URL` trong `config.Load()`.
- `NewPool` trong `internal/database/pool.go` nhận thêm cấu hình pool (`PoolConfig{DSN, MaxConns}`) để cấu hình `cfg.MaxConns` cho từng pool độc lập.
- Tại `cmd/api/main.go`, đóng theo thứ tự ngược lại với lúc khởi tạo (`srv.Shutdown` -> `authPool.Close()` -> `appPool.Close()`).
- **Bảo mật dữ liệu kết nối khi log lỗi**: Không log raw DSN có chứa mật khẩu trong `slog` khi `NewPool` lỗi (`pgxpool.ParseConfig` không đưa password vào error thông thường, nhưng vẫn chỉ log message lỗi chuẩn hóa hoặc host/db không kèm credentials).

---

### 4.3. Middleware, Bảo mật Phiên và Ánh xạ Lỗi

#### Chuỗi Middleware (tại `internal/server/router.go`)
1. `middleware.Recovery()`: Recovery dùng `gin.CustomRecovery`, ghi log qua `slog.ErrorContext` và trả JSON `500` theo `httpx.ErrorResponse{Code: "internal_error", Error: "internal server error"}`.
2. `middleware.RequestID()`: Đọc `X-Request-ID` từ request (hoặc sinh mới bằng `crypto/rand` / hex 16 byte), gắn vào `context.Context` qua unexported key struct và đặt lại vào response header `X-Request-ID`.
3. `middleware.Logger()`: Log qua `slog.InfoContext` / `slog.ErrorContext` với `request_id`, `method`, `path: c.FullPath()`, `status`, `latency_ms`, `client_ip` (tôn trọng `SetTrustedProxies(nil)`). Tuyệt đối không log header `Authorization`, body `/login` hay token digest.
4. `middleware.MaxBodySize(8192)` cho nhóm route API (giữ giới hạn 8 KiB như [api.go](file:///mnt/c/Users/ACER/Downloads/dang_ky_hoc_phan_go_postgresql/gin/api.go)).
5. `middleware.LoginRateLimit(...)`: Gắn riêng lên `POST /api/v1/login` (bộ đếm token-bucket theo `c.ClientIP()`, tự dọn entry hết hạn định kỳ hoặc giới hạn dung lượng map tránh rò rỉ bộ nhớ, có `sync.Mutex` bảo vệ, không dùng goroutine giữ `*gin.Context`). Không gắn rate limit thấp lên các endpoint đã xác thực như `/api/v1/registrations` để không bóp nghẹt kịch bản 10.000–15.000 yêu cầu đồng thời; cấu hình `LOGIN_RATE_LIMIT_RPS=0` cho phép tắt tường minh khi kiểm thử hiệu năng đăng nhập nếu cần.
6. `middleware.BearerAuth()`: Gắn lên **tất cả** route cần xác thực (9/10 route API, trừ `POST /api/v1/login` và `/health`).
   - Parse `Authorization: Bearer <token>` (case-insensitive scheme `"Bearer"` như `api.go`).
   - Giải mã `base64.RawURLEncoding.Strict().DecodeString(token)` và kiểm tra `len(raw) == 32`. Nếu thiếu/sai định dạng -> `c.AbortWithStatusJSON(http.StatusUnauthorized, ...)` và `return`.
   - Băm SHA-256 (`[32]byte`) thành `iam.SessionDigest` (distinct domain type, không truyền raw `[]byte` hay token gốc xuống dưới), lưu vào `c.Request = c.Request.WithContext(...)` bằng unexported context key.
   - **Không gọi DB ở middleware**: toàn bộ xác thực phiên (`iam.user_sessions`, `expires_at`, `is_active`, `auth_version`) và kiểm tra quyền (`iam.role_permissions`) được PostgreSQL `iam.require_actor` thực thi nguyên tử trong lời gọi hàm `api.*`.

#### Chuẩn hóa JSON Error & Ánh xạ SQLSTATE (`internal/httpx/`)
Dùng chung một kiểu `httpx.ErrorResponse` và helper phản hồi lỗi cho toàn bộ `NoRoute`, `NoMethod`, middleware và các handler:
```go
type ErrorResponse struct {
    Code  string `json:"code"`
    Error string `json:"error"`
}
```
Ví dụ:
```json
{
  "code": "route_not_found",
  "error": "route not found"
}
```
- Chuẩn hóa `NoRoute` (`404`: `code="route_not_found"`, `error="route not found"`) và `NoMethod` (`405`: `code="method_not_allowed"`, `error="method not allowed"`) trong `internal/server/router.go`, đồng thời cập nhật `internal/server/router_test.go` để kiểm tra contract 2 field mới.
- Riêng `POST /api/v1/registrations`, khi PostgreSQL trả về dòng biên nhận từ `api.request_section`:
  - `accepted == true` -> `200 OK` với DTO `ReceiptResponse` (`turn_no`, `accepted`, `result_code`, `detail`, `enrollment_id`, `policy_code`).
  - `accepted == false` -> `409 Conflict` với **chính DTO `ReceiptResponse`** đó (giữ nguyên hợp đồng biên nhận từ chối nghiệp vụ của bản gốc, đồng thời vẫn mang `result_code` và `detail`).
- Mọi lỗi khác đi qua `httpx.WriteError(c, err)` (sử dụng `ErrorResponse`):

| Nguồn lỗi / SQLSTATE | HTTP Status | `code` trong JSON | Ghi chú |
|---|---|---|---|
| Validation / JSON decode lỗi / unknown field / path-query ID `<= 0` | `400 Bad Request` | `invalid_request` | Dùng `json.NewDecoder` + `DisallowUnknownFields()` cho JSON body để chặn `student_id` giả mạo |
| Thiếu/sai Bearer token, sai thông tin đăng nhập, SQLSTATE `28000` | `401 Unauthorized` | `unauthorized` | Không tiết lộ tài khoản tồn tại hay đã bị khóa |
| SQLSTATE `42501` (thiếu quyền hoặc chưa gắn `student_id`) | `403 Forbidden` | `forbidden` | Do `iam.require_actor` hoặc `api.*` trả ra |
| SQLSTATE `23503` ở `api.set_role` (`user_id` hoặc `role` không tồn tại) | `404 Not Found` | `not_found` | Ánh xạ có ngữ cảnh trong `iam` service/repository; không lộ raw SQL constraint |
| SQLSTATE `22004` (`null_value_not_allowed` ở `api.set_role`) | `400 Bad Request` | `invalid_request` | Validation tầng handler sẽ chặn trước |
| SQLSTATE `P1001..P1023` (lỗi nghiệp vụ ngoài biên nhận) | `409 Conflict` | `<SQLSTATE>` (vd: `P1018`, `P1020`, `P1021`, `P1022`) | Giữ thông điệp nghiệp vụ `e.Message` ở field `error` |
| SQLSTATE `40001` (xung đột đồng thời / `cancel_underfilled` thay đổi sĩ số) | `409 Conflict` | `concurrency_conflict` | Chỉ retry hữu hạn cho thao tác an toàn đã chắc chắn rollback; hết lượt trả `409` |
| `429 Too Many Requests` (vượt `maxHashes` hoặc rate limit `/login`) | `429 Too Many Requests` | `rate_limited` | Kèm `Retry-After` nếu từ rate limiter |
| `context.DeadlineExceeded` | `504 Gateway Timeout` | `gateway_timeout` | — |
| Lỗi hệ thống không xác định | `500 Internal Server Error` | `internal_error` | Log chi tiết qua `slog.ErrorContext`, không lộ lỗi DB nội bộ |

#### Chiến lược Retry an toàn với SQLSTATE `40001`
- Tạo helper `RetryOnSerializationConflict(ctx, maxAttempts, fn)` nhỏ gọn dùng `errors.As` kiểm tra `*pgconn.PgError` có `Code == "40001"`.
- **Áp dụng cho**: các thao tác `GET` đọc (`class_options`, `my_enrollments`, `underfilled`, `review_corequisites`) và `cancel_underfilled` (`POST /api/v1/registrar/cancel-section`) khi gọi đơn câu lệnh PostgreSQL mà câu lệnh thất bại ở mức `40001` (PostgreSQL đảm bảo transaction tự động rollback toàn bộ trước khi trả `40001`, và `cancel_underfilled_section` kiểm tra lại trạng thái `underfilled`/`cancelled_at` ở lần chạy mới; giới hạn tối đa ví dụ 3 lần thử với jitter ngắn 5–15ms).
- **Cấm áp dụng cho**: `POST /api/v1/registrations` (`api.request_section`), `POST /api/v1/login` (`open_session`), hoặc mọi trường hợp lỗi mạng/EOF/timeout sau khi đã gửi lệnh tới PostgreSQL khi chưa xác minh được kết quả commit (client phải đọc lại `GET /api/v1/enrollments` trước khi thử lại thủ công).

---

### 4.4. Chi tiết 3 Module & 10 HTTP Endpoints

Định nghĩa distinct domain types tại mỗi module (tránh tráo đổi nguyên thủy `int64`/`string` như `SectionID`, `LabID`, `EnrollmentID`, `OfferingID`, `SemesterID`, `UserID`, `RoleCode`, `SessionDigest` theo `AGENTS.md` và `go-best-practices`).

#### Module `iam` (`internal/modules/iam/`)
- **Phụ thuộc pool**: dùng cả `authPool` (`login_material`, `open_session`) và `appPool` (`logout`, `set_role`).
- **Xác thực mật khẩu**: dùng `github.com/alexedwards/argon2id` với tham số PHC tương thích (`Memory: 19456`, `Iterations: 2`, `Parallelism: 1`, `SaltLength: 16`, `KeyLength: 32`).
- **Bảo vệ chống timing attack & cạn CPU**:
  - `Service` giữ semaphore `slots chan struct{}` kích thước `MAX_PASSWORD_HASHES` và một `dummyHash` sinh lúc khởi tạo.
  - Khi nhận request `/login`: chiếm slot (nếu hết slot trả `ErrTooManyAuthAttempts` -> `429`), gọi `api.login_material(username)` qua `authPool`, luôn chạy `argon2id.ComparePasswordAndHash` (dùng `dummyHash` nếu user không tồn tại/inactive), sau đó sinh 32 byte ngẫu nhiên từ `crypto/rand`, tính SHA-256 digest và gọi `api.open_session` qua `authPool`.
- **Endpoints**:
  1. `POST /api/v1/login` (Public + `LoginRateLimit`)
     - Body: `{"username": "...", "password": "..."}` (strict JSON, non-empty sau khi kiểm tra, nếu rỗng trả `401` hoặc `400` — giữ `401` cho username/password rỗng để đồng bộ với [api.go](file:///mnt/c/Users/ACER/Downloads/dang_ky_hoc_phan_go_postgresql/gin/api.go) hoặc `400` nếu sai JSON). *(Quyết định chi tiết)*: Sai cú pháp JSON/field lạ trả `400`, JSON hợp lệ nhưng `username == ""` hoặc `password == ""` trả `401` như [api.go](file:///mnt/c/Users/ACER/Downloads/dang_ky_hoc_phan_go_postgresql/gin/api.go).
     - Response `200`: `{"access_token": "<base64url>", "expires_at": "<RFC3339>"}` + header `Cache-Control: no-store`.
  2. `POST /api/v1/logout` (BearerAuth)
     - Không cần body; gọi `api.logout(digest)` qua `appPool` -> `204 No Content`.
  3. `PUT /api/v1/admin/users/:id/roles/:role` (BearerAuth)
     - Path params: `:id` (`UserID > 0`), `:role` (`RoleCode` non-empty sau `TrimSpace`).
     - Body: `{"enabled": true}` hoặc `{"enabled": false}` (dùng `*bool` trong DTO để phân biệt trường `enabled` bị thiếu/`null` -> `400` với `false`).
     - Gọi `api.set_role(digest, userID, role, enabled)` qua `appPool` (ánh xạ PostgreSQL `23503` thành `ErrNotFound` -> `404`) -> `204 No Content`.

#### Module `scheduling` (`internal/modules/scheduling/`)
- **Phụ thuộc pool**: dùng `appPool`.
- **Endpoint**:
  4. `GET /api/v1/offerings/:id/sections` (BearerAuth)
     - Path param: `:id` (`OfferingID > 0`, nếu `<= 0` hoặc không phải số -> `400`).
     - Gọi `api.class_options(digest, offeringID)` qua `sqlc` (`ClassOptions`).
     - Response `200`: JSON object bọc danh sách hoặc mảng? *(Quyết định)*: Trả object `{"items": [...]}` (rỗng là `[]`, không phải `null`, nhờ `emit_empty_slices: true` trong `sqlc.yaml`) để nhất quán mở rộng phân trang/metadata sau này mà không phá schema JSON. Trường hợp muốn check từng field: `offering_id`, `section_id`, `section_code`, `lab_id`, `lab_code`, `section_capacity`, `lab_capacity`, `section_enrollment`, `lab_enrollment`, `section_remaining`, `lab_remaining`, `available_seats`.

#### Module `registration` (`internal/modules/registration/`)
- **Phụ thuộc pool**: dùng `appPool`.
- **Endpoints**:
  5. `POST /api/v1/registrations` (BearerAuth)
     - Body (strict JSON, cấm field lạ như `student_id`): `{"section_id": int64, "lab_id": *int64, "existing_id": *int64}`. Validate `section_id > 0`; nếu `lab_id != nil && *lab_id <= 0` hoặc `existing_id != nil && *existing_id <= 0` -> `400`.
     - Gọi `api.request_section(digest, sectionID, labID, existingID)` trực tiếp qua `pgx` (`DBTX`).
     - Response: `200` (`Receipt`) nếu `accepted == true`, `409` (`Receipt`) nếu `accepted == false` (hoặc `409` chuẩn hóa nếu `api.request_section` ném `P1018`/`P1020` trước khi ghi biên nhận). Không auto-retry!
  6. `POST /api/v1/registrations/cancel` (BearerAuth)
     - Body (strict JSON): `{"enrollment_id": int64}` (`> 0`).
     - Gọi `api.cancel_enrollment(digest, enrollmentID)` qua `sqlc` (`CancelEnrollment`) -> `204 No Content`.
  7. `GET /api/v1/enrollments` (BearerAuth)
     - Query param bắt buộc: `semester_id` (`SemesterID > 0`, thiếu hoặc không hợp lệ -> `400`).
     - Gọi `api.my_enrollments(digest, semesterID)` trực tiếp qua `pgx` (`DBTX`).
     - Response `200`: `{"items": [{"enrollment_id", "offering_id", "section_id", "lab_id", "credits", "status"}, ...]}`.
  8. `GET /api/v1/registrar/underfilled-sections` (BearerAuth)
     - Query param bắt buộc: `semester_id` (`SemesterID > 0`).
     - Gọi `api.underfilled(digest, semesterID)` qua `sqlc` (`UnderfilledSections`).
     - Response `200`: `{"items": [...]}` gồm đầy đủ cột của `scheduling.underfilled_sections` (`section_id`, `section_code`, `offering_id`, `semester_id`, `course_id`, `capacity`, `min_enrollment`, `active_count`, `remaining_seats`, `cancelled_at`, `has_results`, `underfilled`, `missing_count`).
  9. `GET /api/v1/registrar/corequisite-reviews` (BearerAuth)
     - Query param bắt buộc: `semester_id` (`SemesterID > 0`).
     - Gọi `api.review_corequisites(digest, semesterID)` qua `sqlc` (`ReviewCorequisites`).
     - Response `200`: `{"items": [...]}` gồm đầy đủ 10 cột của `registration.corequisite_reviews` (`enrollment_id`, `student_id`, `section_id`, `lab_id`, `semester_id`, `course_id`, `group_no`, `cancelled_section_ids`, `last_cancellation_at`, `missing_requirement`).
  10. `POST /api/v1/registrar/cancel-section` (BearerAuth)
      - Body (strict JSON): `{"section_id": int64, "reason": string}` (`section_id > 0`, `strings.TrimSpace(reason) != ""`).
      - Gọi `api.cancel_underfilled(digest, sectionID, reason)` qua `sqlc` (`CancelUnderfilled`, có retry hữu hạn nếu SQLSTATE `40001`).
      - Response `200`: `{"affected": n}`.

---

## 5. Phân tích lỗ hổng sản xuất & Biện pháp bảo vệ (Production Gaps & Safeguards)

| Lĩnh vực | Kịch bản lỗi & tác động | Biện pháp bảo vệ (Safeguard) | Kiểm tra chấp nhận (Acceptance Check) |
|---|---|---|---|
| **Ranh giới quyền DB** | `reg_app` truy cập nhầm bảng trực tiếp hoặc gọi `login_material`; `reg_auth` gọi `request_section` | Tách 2 pool với `DATABASE_URL` (`reg_app`) và `AUTH_DATABASE_URL` (`reg_auth`); `grants.sql` + `REVOKE ALL FROM PUBLIC`; tách `MIGRATION_DATABASE_URL` khỏi config runtime | Integration test kiểm tra `pg_namespace`/`pg_proc` privileges và xác minh SQLSTATE `42501` khi gọi chéo |
| **PostgreSQL 19 vs 16.2** | Dự án dùng `postgres:19-alpine` trong `compose.yaml` trong khi gói ngoài test trên `16.2` | Chạy sạch toàn bộ migration `goose`, `03_kiem_thu.sql` (chạy trên DB test) và toàn bộ integration + load test trên container `postgres:19-alpine` thật | `make db-up && make migrate-up` và `make test-integration` pass 100% trên PostgreSQL 19 |
| **Sai lệch `db/sqlc/` với `db/migrations/`** | Sửa migration mà quên cập nhật `db/sqlc/` gây lỗi runtime `Scan` hoặc sai kiểu | Viết integration test đối chiếu `pg_proc`/`pg_attribute` của DB đã migrate với `db/sqlc/` và signature thực thi cả 11 hàm | `TestAPIContractMatchesMigrations` trong `//go:build integration` pass |
| **Cạn CPU / Pool khi đăng nhập hàng loạt** | Hàng ngàn `/login` đồng thời chiếm hết connection hoặc CPU cho Argon2id làm nghẽn `/registrations` | Pool `reg_auth` tách biệt (`AUTH_DB_MAX_CONNS=2`), semaphore `MAX_PASSWORD_HASHES=4` trả `429`, rate limit IP cho `/login`, và pool `reg_app` riêng (`DB_MAX_CONNS=16`) | Burst/concurrency test `/login` không làm nghẽn `appPool`; user thiếu trả `401` cùng timing dummy hash |
| **Trùng lặp đăng ký khi retry sai** | Client mất kết nối hoặc retry tự động ở `/registrations` tạo 2 lượt `turn_no` hoặc lỗi không mong muốn | Cấm auto-retry ở `POST /api/v1/registrations`; chỉ retry giới hạn `40001` cho read và `cancel_underfilled` | Code review + unit test helper retry chứng minh `/registrations` không retry khi gặp `40001` |
| **Rò rỉ bí mật trong log / mass assignment** | Log in ra Bearer token, password hoặc handler nhận `student_id` từ JSON | Middleware logger không log `Authorization`/body; JSON decoder bật `DisallowUnknownFields()`; chỉ lấy danh tính từ `iam.require_actor` | Unit test gửi `{"section_id":1,"student_id":2}` phải trả `400`; log test không chứa token/password |
| **Nhầm lẫn đơn vị tải & CI unit tests** | Test cần DB chạy lẫn vào `make test` mặc định, hoặc load test 15k chạy nhầm mỗi lần `make test-integration` | Unit test không build tag, không dùng `t.Skip` bằng env; Integration test dùng `//go:build integration`; Load test tách riêng bằng `//go:build load` (hoặc subpackage/build tag `load`) | `make test` chạy dưới 1s không cần DB; `make test-integration` pass; `make test-load` chạy chủ động 10k–15k burst với `drift=0` |

---

## 6. Chiến lược kiểm thử (3 tầng rõ ràng)

1. **Unit test (`make test` — không build tag, không DB ngoài)**:
   - `internal/config`: kiểm tra `PORT`, `GIN_MODE`, `DATABASE_URL`, `AUTH_DATABASE_URL`, pool size, `MAX_PASSWORD_HASHES`, rate-limit config; xác nhận không phụ thuộc `.env` và không đọc `MIGRATION_DATABASE_URL`.
   - `internal/middleware`: kiểm tra `BearerAuth` (missing, sai scheme, sai base64url, sai độ dài != 32 byte, hợp lệ -> đúng SHA-256 `SessionDigest`), `RequestID`, `LoginRateLimit` (under/over limit, không race khi chạy `-race`), `Logger` (không rò rỉ token).
   - `internal/httpx` & module handlers (dùng `httptest.NewRecorder()` qua real `server.NewRouter` với mock/stub service interface): kiểm tra đầy đủ 10 endpoints + `/health` cho validation lỗi (`400`, chặn unknown fields như `student_id`), ánh xạ lỗi (`28000`->`401`, `42501`->`403`, `23503`->`404`, `P1xxx`->`409`, `40001`->`409`, `DeadlineExceeded`->`504`, `429`), và retry policy.

2. **Integration test (`make test-integration` -> `go test -tags integration ./...`)**:
   - Đọc `TEST_OWNER_DSN`, `TEST_API_DSN`, `TEST_AUTH_DSN` (hoặc fallback mặc định phù hợp DB test cô lập; fail rõ ràng nếu DB chưa sẵn sàng chứ không `t.Skip` âm thầm trong untagged test).
   - Chạy trên database test riêng đã migrate bằng `db/migrations/` (và kiểm chứng thêm `03_kiem_thu.sql` chạy rollback thành công trên PostgreSQL 19).
   - Bao gồm:
     - `TestAPIContractMatchesMigrations`: đối chiếu toàn bộ 11 hàm `api.*` và 3 view giữa `pg_catalog` và `db/sqlc/`.
     - `TestRoleBoundariesAndEndToEndFlows`: kiểm tra quyền schema/hàm cho `reg_app` và `reg_auth`, toàn bộ 10 HTTP endpoint đi qua real Gin router -> real PostgreSQL 19 (login, role checks, `class_options`, `request_section` mới & đổi lớp/nhóm TH, `my_enrollments`, `cancel_enrollment`, `underfilled`, `cancel_underfilled`, `review_corequisites`, `set_role`, deactivate user invalidating session, `logout`, và `audit.enrollment_count_mismatches = 0`).

3. **Load test (`make test-load` -> `go test -tags load -count=1 ./...`)**:
   - Tách build tag `load` riêng để CI chạy `make test-integration` nhanh mà vẫn có lệnh chuyên biệt kiểm thử tải cao trên DB benchmark riêng đã seed 50.000 hồ sơ (`seed.sql`).
   - Hỗ trợ `TEST_BURST=10000` và `TEST_BURST=15000`, `TEST_POOL=16`, thực thi hai kịch bản:
     - **Spread** (10.000 / 15.000 request rải vào 100 / 150 lớp): xác minh 100% thành công (`00000`), `drift = 0`.
     - **Hot** (10.000 / 15.000 request tranh 1 lớp 120 chỗ, 3 nhóm TH 40 chỗ): xác minh đúng `120` đăng ký `00000`, toàn bộ còn lại `P1005`/`P1006`, và `audit.enrollment_count_mismatches = 0`.
   - Ghi nhận metric `p50`, `p95`, `p99`, `last` để so sánh với kết quả tham chiếu trong [README.md](file:///mnt/c/Users/ACER/Downloads/dang_ky_hoc_phan_go_postgresql/README.md) (`benchmark.csv`).

---

## 7. Lộ trình triển khai theo giai đoạn (Giai đoạn 1 & định hướng Giai đoạn 2)

Sau khi tài liệu thiết kế này được phê duyệt, bước kế tiếp sẽ lập **Implementation Plan** chi tiết theo thứ tự:
- **Giai đoạn 1A — Nền tảng DB & Migration**: Cập nhật `compose.yaml`, `db/init/`, chuyển DDL sang `db/migrations/` (`00001`–`00006`), bổ sung target `Makefile` (`db-bootstrap`, `test-load`, `MIGRATION_DATABASE_URL`), chạy thử migration và `sql/03_kiem_thu.sql` trên PostgreSQL 19.
- **Giai đoạn 1B — Hợp đồng `sqlc`, Config & Dual Pool**: Tạo `db/sqlc/` và `db/queries/`, chạy `make sqlc`, thêm dependency `github.com/alexedwards/argon2id`, cập nhật `internal/config/`, `internal/database/`, `cmd/api/main.go`, cập nhật `AGENTS.md`.
- **Giai đoạn 1C — Middleware, HTTP Error Mapping & 3 Module Domain**: Xây dựng `internal/httpx/`, `internal/middleware/`, các module `iam`, `scheduling`, `registration`, nối `HealthHandler` (2 pool) và 10 route vào `internal/server/router.go`.
- **Giai đoạn 1D — Kiểm thử toàn diện & Chạy thử tải**: Viết unit tests (`make test`, `go test -race ./...`), integration tests (`make test-integration`, gồm kiểm tra sai lệch `sqlc` và full E2E), load tests 10k/15k (`make test-load`), verify binary khởi động phục vụ `/health` và `/api/v1/login`.
- **Giai đoạn 2 (Kế tiếp — ngoài phạm vi thiết kế lần này)**: Mở rộng `internal/modules/academic`, `catalog`, `policy`, `audit` cho quản trị danh mục môn, lịch học phần, tạo/khóa tài khoản, cấu hình đợt đăng ký và đối soát kết thúc học kỳ (`close_enrollment`).

---

## 8. Những phần giao cho bước lập kế hoạch / triển khai quyết định
- Tên chính xác các biến môi trường `TEST_*_DSN` trong `Makefile` / test helper và đường dẫn tệp test trong từng package.
- Chi tiết cấu trúc nội bộ của bộ dọn entry cho token bucket rate limiter (số lượng shard/cleanup interval) miễn an toàn với `-race`.
- Chia nhỏ file nội bộ trong từng module (`handler.go`, `service.go`, `repository.go`, `dto.go`, `types.go`) sao cho giữ hàm ngắn gọn theo `go-best-practices`.
