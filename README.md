# Course registration system API

Backend Go dùng Gin cho hệ thống đăng ký học phần. Bản khởi tạo có HTTP server, API health kiểm tra kết nối PostgreSQL, cấu hình môi trường, `sqlc` và `goose`.

## Chạy ứng dụng

Dự án yêu cầu Go 1.26.12 trở lên (cùng Docker, `sqlc` và `goose` cho phát triển cục bộ). Với `GOTOOLCHAIN=auto`, lệnh `go` tự tải toolchain phù hợp nếu cần.
Chạy các lệnh sau tại thư mục dự án.

```bash
make db-up
go mod download
go run ./cmd/api
```

Server mặc định lắng nghe tại cổng `8080`. Mở terminal khác để kiểm tra.

```bash
curl http://localhost:8080/health
curl http://localhost:8080/api/v1/health
```

Cả hai endpoint trả HTTP `200` với JSON sau.

```json
{"service":"course-registration-system","status":"ok"}
```

## Đổi cấu hình

Truyền biến môi trường khi chạy để đổi cổng hoặc chế độ Gin.

```bash
PORT=9090 GIN_MODE=release go run ./cmd/api
```

`PORT` mặc định là `8080`, nhận số nguyên từ `1` đến `65535`.
`GIN_MODE` mặc định là `debug`, nhận `debug`, `release` hoặc `test`.
`DATABASE_URL` mặc định là `postgres://postgres:postgres@localhost:5432/course_registration?sslmode=disable`, nhận URL `postgres://` hoặc `postgresql://`.
Ứng dụng thoát với mã lỗi khác `0` nếu cấu hình không hợp lệ, không kết nối được PostgreSQL hoặc cổng đã được sử dụng.

Để dùng file cấu hình trong Bash hoặc Zsh, sao chép mẫu rồi nạp biến trước khi chạy.
Ứng dụng đọc biến môi trường của tiến trình, không tự đọc `.env`.

```bash
cp .env.example .env
# Sửa .env theo cấu hình của bạn trước khi chạy các lệnh tiếp theo.
set -a
. ./.env
set +a
go run ./cmd/api
```

File `.env` chỉ dùng cho máy cá nhân và đã được đưa vào `.gitignore`.

## Phát triển

Nếu đã cài Make, dùng các lệnh sau tại thư mục dự án.

```bash
make run              # Chạy API với biến môi trường hiện tại
make build            # Biên dịch ra bin/api
make test             # Chạy unit test (không phụ thuộc DB ngoài)
make test-integration # Chạy integration test với PostgreSQL
make vet              # Phân tích tĩnh bằng go vet
make fmt              # Định dạng mã Go
make tidy             # Cập nhật go.mod và go.sum
make db-up            # Khởi động PostgreSQL 19 qua Docker Compose
make db-down          # Dừng PostgreSQL 19
make sqlc             # Sinh mã Go từ SQL trong db/queries và db/migrations
make migrate-create name=create_users # Tạo file migration mới bằng goose
make migrate-up       # Áp dụng migration lên DATABASE_URL
make migrate-down     # Hoàn tác 1 migration gần nhất
make migrate-status   # Xem trạng thái migration
```

Không có Make, chạy trực tiếp lệnh Go tương ứng trong `Makefile`.
Để kiểm tra race condition, chạy `go test -race ./...`.

## Thêm API

Đặt handler mới trong `internal/handler`, rồi đăng ký route trong nhóm `/api/v1` tại `internal/server/router.go`.
Đặt cấu hình bổ sung trong `internal/config/config.go`.
`cmd/api/main.go` quản lý khởi động, timeout và tắt HTTP server.

Router có middleware ghi log và khôi phục khi handler panic.
Route không tồn tại trả JSON với HTTP `404`; phương thức không được hỗ trợ trả JSON với HTTP `405`.
Server không tin cậy header IP do proxy chuyển tiếp. Khi thêm reverse proxy, cấu hình danh sách proxy tin cậy trong router.

Nhấn Ctrl+C hoặc gửi SIGTERM để tắt server. Server chờ tối đa 10 giây cho request đang xử lý rồi đóng pool kết nối PostgreSQL.
Health xác nhận tiến trình HTTP và kết nối tới PostgreSQL thông qua query `Ping` sinh bởi `sqlc`. Khi thêm file migration `.sql` vào `db/migrations/` và query vào `db/queries/`, chạy `make migrate-up` rồi `make sqlc` để cập nhật mã Go trong `internal/database/`.

## Tài liệu Gin

Mã khởi tạo dùng Gin `v1.12.0`. Xem [tài liệu Gin](https://gin-gonic.com/en/docs/) và [ví dụ graceful shutdown](https://gin-gonic.com/en/docs/examples/graceful-restart-or-stop/).
