# Course Registration System API

Backend Go (Gin) + Next.js App Router BFF tích hợp PostgreSQL 19 cho hệ thống đăng ký học phần. Kiến trúc sử dụng dual database pool tách quyền (`reg_app` cho nghiệp vụ và `reg_auth` riêng cho đăng nhập), schema PostgreSQL gồm 8 schema và 18 hàm `api.*` thực thi kiểm tra phiên, RBAC, sức chứa, điều kiện tiên quyết và trùng lịch nguyên tử trong DB, kết hợp `sqlc` và `pgx` qua các tầng `entity`, `dao`, `service`, `admin`, `handler`, `router` và `server`, cùng cổng sinh viên Next.js sử dụng `HttpOnly` cookie qua BFF mỏng.

Tài liệu kỹ thuật chi tiết: [Kiến trúc](docs/architecture.md) · [Database & sqlc](docs/database.md) · [Business Rules](docs/business-rules.md) · [API Contracts](docs/api-contracts.md) · [Giao diện & BFF (UI)](docs/ui.md) · [Runbook](docs/runbook.md).

## Yêu cầu môi trường

- Go `1.26.12` trở lên (`GOTOOLCHAIN=auto` tự tải toolchain nếu cần)
- Docker & Docker Compose (PostgreSQL 19 qua `docker/compose.local.yaml` và stack production qua `docker/compose.prod.yaml`)
- `psql` (PostgreSQL client), `goose` (migration), `sqlc` (sinh mã SQL)

## Cấu trúc thư mục

- `cmd/api/main.go`: CLI entrypoint gọi `server.Run()`.
- `cmd/manage/main.go`: CLI vận hành ngoài runtime cho `bootstrap-admin` và `seed-dev` (chạy trên `MIGRATION_DATABASE_URL`, bảo vệ DB test/tải).
- `internal/config/`: nạp và kiểm tra biến môi trường runtime (không tự nạp `.env`, không đọc `MIGRATION_DATABASE_URL`, `BOOTSTRAP_*`, `TEST_*`).
- `internal/database/`: khởi tạo pool `pgxpool` (`NewPool`), wrapper `Store` (`Queries()`, `DB()`, `Ping`, `WithTx`), mã sinh từ `sqlc`, và integration test ranh giới pool/contract.
- `internal/entity/`: các domain ID (`UserID`, `OfferingID`, `SectionID`, `LabID`, `SemesterID`, `EnrollmentID`, v.v.), sentinel error (`ErrInvalidCredentials`), và model dùng chung.
- `internal/dao/`: tầng truy cập dữ liệu (`IAMDAO`, `SchedulingDAO`, `RegistrationDAO`) gọi 18 hàm `api.*` qua `database.Querier` và `database.DBTX`.
- `internal/httpx/`: chuẩn hóa `ErrorResponse` (`{"code","error"}`), `WriteError`, `DecodeStrictJSON`, `ParsePositiveID`, và `RetryOnSerializationConflict` (`40001`).
- `internal/middleware/`: `RequestID`, `Logger` (`slog`), `Recovery`, `MaxBodySize`, `LoginRateLimit`, và `BearerAuth` (parse bearer token 32-byte raw base64url và tính SHA-256 `SessionDigest` không truy vấn DB).
- `internal/service/`: nghiệp vụ (`IAMService`, `SchedulingService`, `RegistrationService`), interface store phía consumer, và giới hạn đồng thời Argon2id.
- `internal/admin/`: route, handler và service quản trị tài khoản (`POST /api/v1/admin/users`, `PUT/DELETE /api/v1/admin/users/:id/student`, `PUT /api/v1/admin/users/:id/roles/:role`).
- `internal/handler/`: HTTP handler và DTO cho healthcheck, xác thực, lịch học phần, đăng ký và tác vụ registrar.
- `internal/router/`: đăng ký router Gin (`New` / `NewWithError`), `TRUSTED_PROXY_CIDRS`, chính sách method/body limit và unit test router.
- `internal/server/`: khởi tạo dual pool (`appStore`, `authStore`), wire dependency (`NewHandler`, `Run`), timeout `http.Server`, graceful shutdown (`10s`), E2E integration test và burst load test.
- `web/`: frontend Next.js App Router + thin BFF ([docs/ui.md](docs/ui.md), [web/README.md](web/README.md)) sử dụng `HttpOnly` cookie, kiểm tra CSRF, allowlist 9 route sinh viên, TanStack Query + Zustand + Radix UI + Tailwind CSS (chủ đạo `#032b91`, `Open Sans`), lịch các đợt đăng ký, tự mở khóa khi tới giờ, phục hồi qua `request_id`, i18n `vi`/`en` và assets `web/public/`.
- `docker/`: cấu hình container local (`compose.local.yaml`) và production (`compose.prod.yaml`, `Dockerfile`, `nginx.conf`).
- `db/`: script bootstrap role (`db/init/01_create_roles.sql`), migration `goose` (`db/migrations/`), bộ test SQL (`db/tests/03_kiem_thu.sql`), fixture tải (`db/fixtures/seed.sql`), truy vấn và contract `sqlc` (`db/queries/`, `db/sqlc/`).

## Khởi tạo và chạy từ đầu

Chạy các lệnh sau tại thư mục gốc của dự án:

```bash
make db-up          # Khởi động PostgreSQL 19 (tự chạy db/init/01_create_roles.sql khi tạo volume mới)
make db-bootstrap   # Tạo idempotent các role reg_owner, reg_app, reg_auth (an toàn khi chạy lại)
- `make migrate-up     # Áp dụng migration 00001..00010 lên MIGRATION_DATABASE_URL (reg_owner)`
make db-dev-seed    # Nạp dữ liệu mẫu phát triển idempotent (admin, sv01, sv02, DEV-251)
go mod download
make run            # Hoặc: make build && ./bin/api
```

Server mặc định lắng nghe tại cổng `8080`. Kiểm tra readiness và error mapping từ terminal khác:

```bash
curl -sf http://localhost:8080/health
curl -sf http://localhost:8080/api/v1/health
```

Cả hai endpoint trả HTTP `200` khi cả hai pool (`DATABASE_URL` và `AUTH_DATABASE_URL`) sẵn sàng, hoặc `503` nếu một pool mất kết nối:

```json
{"service":"course-registration-system","status":"ok"}
```

Route không tồn tại trả HTTP `404`:

```json
{"code":"route_not_found","error":"route not found"}
```

Nhấn `Ctrl+C` hoặc gửi `SIGTERM` để tắt server; HTTP server chờ tối đa `10s` cho request đang xử lý trước khi đóng cả hai pool kết nối.

## Biến môi trường

Ứng dụng chỉ đọc biến môi trường của tiến trình qua `internal/config/config.go` và không tự nạp file `.env`.

### Biến runtime (`internal/config`)

| Biến | Mặc định | Mô tả |
|---|---|---|
| `PORT` | `8080` | Cổng HTTP (`1`–`65535`) |
| `GIN_MODE` | `debug` | Chế độ Gin: `debug`, `release`, hoặc `test` |
| `DATABASE_URL` | `postgres://reg_app:reg_app@localhost:5432/course_registration?sslmode=disable` | Pool ứng dụng (`reg_app`) cho toàn bộ nghiệp vụ sau đăng nhập |
| `AUTH_DATABASE_URL` | `postgres://reg_auth:reg_auth@localhost:5432/course_registration?sslmode=disable` | Pool xác thực (`reg_auth`) chỉ dùng cho `api.login_material` và `api.open_session` |
| `DB_MAX_CONNS` | `16` | Số kết nối tối đa của pool ứng dụng (`int32 >= 1`) |
| `AUTH_DB_MAX_CONNS` | `2` | Số kết nối tối đa của pool xác thực (`int32 >= 1`) |
| `MAX_PASSWORD_HASHES` | `4` | Giới hạn đồng thời tác vụ Argon2id khi login (`int >= 1`) |
| `LOGIN_RATE_LIMIT_RPS` | `20` | Tốc độ hồi token bucket theo IP cho `/api/v1/login` (`>= 0`; `0` để tắt) |
| `LOGIN_RATE_LIMIT_BURST` | `40` | Dung lượng burst theo IP cho `/api/v1/login` (`>= 1` khi RPS `> 0`) |
| `REGISTRATION_WRITE_TIMEOUT` | `23s` | Timeout context cho các API ghi đăng ký/hủy lớp |
| `HTTP_WRITE_TIMEOUT` | `25s` | `http.Server.WriteTimeout` của Go API |
| `TRUSTED_PROXY_CIDRS` | *(rỗng)* | Danh sách CIDR phân tách dấu phẩy được tin cậy cho `X-Forwarded-For` (`nil` khi rỗng) |

### Biến migration, bootstrap và test (ngoài `internal/config`)

- `MIGRATION_DATABASE_URL`: mặc định `postgres://reg_owner:reg_owner@localhost:5432/course_registration?sslmode=disable` — dùng bởi `make migrate-up`, `make migrate-down`, `make migrate-status` (không bao giờ nạp vào binary API runtime).
- `POSTGRES_HOST`, `POSTGRES_PORT`, `POSTGRES_USER`, `POSTGRES_PASSWORD`, `POSTGRES_DB`, `POSTGRES_SSLMODE`, `BOOTSTRAP_DATABASE_URL`, `BOOTSTRAP_ADMIN_URL`: dùng bởi `Makefile` cho `db-bootstrap` và `db-test-reset`.
- `TEST_DB` (mặc định `course_registration_test`), `TEST_OWNER_DSN`, `TEST_API_DSN`, `TEST_AUTH_DSN`: dùng để cô lập DB integration test (mặc định trỏ về `course_registration_test`, không đụng vào DB phát triển `course_registration`).
- `LOAD_DB` (mặc định `course_registration_load`), `LOAD_OWNER_DSN`, `LOAD_API_DSN`, `LOAD_AUTH_DSN`: dùng để cô lập DB benchmark cho `make test-load`.
- `TEST_POOL` (mặc định `16`), `TEST_BURST` (`10000` hoặc `15000`): tham số cho `make test-load`.

Nạp biến từ `.env.example` khi phát triển cục bộ (`.env` đã nằm trong `.gitignore`):

```bash
cp .env.example .env
set -a
. ./.env
set +a
make run
```

## Danh sách Endpoints

Ngoài `GET /health` và `GET /api/v1/health`, router `/api/v1` (giới hạn kích thước body JSON `8192` bytes qua `middleware.MaxBodySize` và `httpx.DecodeStrictJSON`) cung cấp 17 endpoint nghiệp vụ (chi tiết tại `docs/api-contracts.md`), gồm xác thực (`login`, `logout`, `me`), quản trị (`users`, `users/:id/student`, `users/:id/roles/:role`), tra cứu (`semesters`, `semesters/:id/offerings`, `offerings/:id/sections`), đăng ký/hủy/tra cứu (`registrations`, `registrations/cancel`, `registrations/requests/:requestId`, `enrollments`, `enrollments/details`), và registrar (`underfilled-sections`, `corequisite-reviews`, `cancel-section`).

Lỗi chuẩn từ handler, middleware và `NoRoute`/`NoMethod` dùng định dạng JSON `{"code":"...","error":"..."}` (`400`, `401`, `403`, `404`, `405`, `409`, `429`, `500`, `504`).

### 5. Frontend (`web/`) & Playwright E2E

```bash
make web-install    # Cài đặt phụ thuộc Next.js + Playwright qua pnpm
make web-check      # Chạy eslint, tsc --noEmit, Vitest/RTL (31 test) và standalone next build
make web-e2e        # Chạy Playwright full-stack (8 E2E spec) trên DB cô lập E2E_DB
make bench-bff      # Đo độ trễ Go trực tiếp vs Next.js BFF -> Go -> Postgres (scripts/bench_bff.mjs)
```

## Kiểm thử và Benchmark

### 1. Tier 1 — Unit test & kiểm tra tĩnh (không cần DB)

```bash
make fmt
make vet
make test                 # Unit test (không cần PostgreSQL)
make test-race            # Unit test kèm race detector
make docs-check           # Kiểm tra liên kết tài liệu & đối chiếu BR-*
make check                # fmt-check + vet + docs-check + test-race + biên dịch toàn bộ tag + build
```

### 2. Tier 2 — Integration test & SQL suite (DB test cô lập `TEST_DB`)

Integration test kiểm tra migration round-trip, bộ SQL `db/tests/03_kiem_thu.sql`, dual pool & least-privilege RBAC, độ khớp `db/sqlc/00_api_contract.sql`, nghiệp vụ E2E 17 endpoint và tranh chấp đồng thời:

```bash
make db-test-reset
make db-test-roundtrip
make test-sql
make test-integration
```

Cả `make test-integration` lẫn `go test -tags integration ./...` đều nhắm tới DB test cô lập (`TEST_DB`, mặc định `course_registration_test`), không chạm tới DB phát triển `course_registration` hay DB tải `course_registration_load`. `Makefile` chặn mọi thao tác reset/test nhắm nhầm `POSTGRES_DB` hoặc DB còn lại.

### 3. Tier 3 — Runtime Binary Smoke Check

Biên dịch `./bin/api`, chạy với `DATABASE_URL` (`reg_app`) và `AUTH_DATABASE_URL` (`reg_auth`), kiểm tra `GET /health` và `GET /api/v1/health` trả `200`, `404` chuẩn `ErrorResponse`, và `SIGTERM` tắt sạch trong `10s` (xem chi tiết tại `docs/runbook.md`).

### 4. Tier 4 — Load test / Benchmark (DB riêng `LOAD_DB` nạp `db/fixtures/seed.sql`)

`make test-load` chạy `TestBurst` (`//go:build load`) trên DB benchmark cô lập (`LOAD_DB`, mặc định `course_registration_load`) đã nạp mới `db/fixtures/seed.sql` (50.000 sinh viên, 50.000 enrollment ban đầu, chưa có `audit.registration_receipts`):

```bash
# Reset DB benchmark riêng và nạp db/fixtures/seed.sql
make db-load-reset
make db-load-seed

# Chạy burst 10.000 request đồng thời (spread + hot) trên LOAD_DB=course_registration_load
TEST_BURST=10000 make test-load

# Trước khi chạy burst 15.000, cần reset & nạp lại seed sạch
make db-load-reset
make db-load-seed
TEST_BURST=15000 make test-load
```

## Lệnh phát triển & Database

```bash
make build                              # Biên dịch binary tại bin/api
make sqlc                               # Sinh mã Go trong internal/database/ từ db/queries/ và db/sqlc/
make migrate-create name=create_users   # Tạo file migration mới trong db/migrations/
make migrate-up                         # Chạy migration lên MIGRATION_DATABASE_URL
make migrate-down                       # Hoàn tác 1 migration gần nhất
make migrate-status                     # Xem trạng thái migration
make db-down                            # Dừng container PostgreSQL
```

> Lưu ý: `db/sqlc/00_api_contract.sql` chỉ là contract phục vụ `sqlc generate`, **không bao giờ** chạy file này lên PostgreSQL thật. Schema chính thức nằm trong `db/migrations/`.
