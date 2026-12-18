# Thiết kế Mốc 1: Chạy được một lượt đăng ký học phần từ đầu đến cuối (Next.js BFF + Go Gin + PostgreSQL)

**Ngày:** 2026-12-18  
**Trạng thái:** Đã chốt Phương án B (Next.js App Router + BFF Route Handlers + HttpOnly Cookie), chờ duyệt trước khi chạy `/superpowers:executing-plans`  
**Phạm vi roadmap:** Mốc 1 (`M1.1`–`M1.5`) trong [roadmap-dang-ky-hoc-phan.md](../../roadmap-dang-ky-hoc-phan.md)  
**Tài liệu nền tảng:** [AGENTS.md](../../../AGENTS.md), [architecture.md](../../architecture.md), [database.md](../../database.md), [api-contracts.md](../../api-contracts.md), [business-rules.md](../../business-rules.md), [runbook.md](../../runbook.md)

---

## 1. Mục tiêu, Non-goals và Anti-goals

### Mục tiêu (Goals)
- **M1.1 (Quản trị tài khoản tối thiểu):** Khởi tạo tài khoản `admin` đầu tiên bằng CLI vận hành qua `MIGRATION_DATABASE_URL`, và bổ sung API để `admin` tạo tài khoản mới (`api.create_user`), liên kết hồ sơ sinh viên (`api.link_user_student`), kết hợp với `PUT /api/v1/admin/users/:id/roles/:role` (`api.set_role`) hiện có.
- **M1.2 (Dữ liệu mẫu tái sử dụng):** Tạo bộ seed development idempotent tách biệt hoàn toàn với `TEST_DB` (`course_registration_test`) và `LOAD_DB` (`db/fixtures/seed.sql`), gồm 1 học kỳ đang mở đợt `official`, 1 khoa/ngành/khóa, 2 sinh viên có tài khoản liên kết, 1 môn có LT–TH (chứa nhóm TH 1 chỗ để tranh chấp và 1 nhóm còn chỗ để test đổi sang nhóm đầy), và 1 môn chỉ có lớp chính (`has_lab = false`).
- **M1.3 (API khám phá dữ liệu & quyền):** Bổ sung `GET /api/v1/me`, `GET /api/v1/semesters` (kèm thông tin các đợt và quyền thao tác của đợt hiện hành), và `GET /api/v1/semesters/:id/offerings` (tìm theo mã/tên môn, phân trang, trả `offering_id` và tổng hợp chỗ trống).
- **M1.4 (Giao diện sinh viên Next.js + BFF):** Triển khai `web/` thành ứng dụng Next.js App Router + TypeScript + Radix UI + Tailwind CSS + Zustand + TanStack Query + i18n (`web/src/locales/{vi,en}/*.json`) và `web/AGENTS.md`, kết nối Go `cmd/api` qua Next.js BFF Route Handlers dùng `HttpOnly` cookie và bảo vệ CSRF.
- **M1.5 (Hiển thị lỗi & phục hồi an toàn):** Dịch thông báo lỗi theo mã ổn định (`P1xxx`, HTTP error code), khóa gửi trùng khi request đang chạy, tuyệt đối không tự gửi lại `POST /api/v1/registrations` hay `POST /api/v1/registrations/cancel` (`retry: false`), và khi mất kết nối/timeout thì tự động đồng bộ lại trạng thái thật từ PostgreSQL trước khi cho thao tác tiếp.
- **Bảo mật & Vận hành qua BFF:** Bổ sung `TRUSTED_PROXY_CIDRS` trong `internal/config/` để `LoginRateLimit` không gộp IP của mọi sinh viên vào IP của Next.js BFF, đồng thời giữ ranh giới ba dịch vụ độc lập (`web/` `:3000`, `cmd/api/` `:8080`, PostgreSQL `:5432`).

### Không nằm trong phạm vi Mốc 1 (Non-goals)
- Giao diện web cho quản trị tài khoản (`admin`) và phòng đào tạo (`registrar`) — thuộc Mốc 2–4; Mốc 1 chỉ cung cấp CLI + HTTP API cho M1.1.
- Nhập CSV hàng loạt, quản lý danh mục khoa/ngành/môn/lịch tuần/lịch bù, đổi mật khẩu, khóa tài khoản, và `close_enrollment` / `below_minimum` — thuộc Mốc 2–6.
- Bổ sung Redis hoặc session store riêng phía Next.js — PostgreSQL (`iam.user_sessions`) giữ trọn vòng đời phiên.

### Tránh sai lệch (Anti-goals)
- Không trả `access_token` về JavaScript trình duyệt, không lưu token trong Zustand, `localStorage` hay `sessionStorage`.
- Không triển khai lại kiểm tra tín chỉ, sĩ số, điều kiện học phần, trùng lịch hoặc RBAC trong Next.js/BFF.
- Không đọc `MIGRATION_DATABASE_URL`, `BOOTSTRAP_*`, `TEST_*`, `LOAD_*` hay `.env` trong `internal/config/`.
- Không sửa các migration đã áp dụng `00001`–`00006`; không sửa `db/fixtures/seed.sql`.

---

## 2. Phương án kiến trúc đã chọn

Ba phương án đã được đối chiếu trong giai đoạn thiết kế:
- **Phương án A (Loại):** Next.js App Router + `rewrites` + Bearer token trong `sessionStorage`. Đơn giản nhưng lộ token cho JS nếu có XSS và khó xác thực SSR.
- **Phương án B (Đã chọn):** Next.js App Router (`web/`, `:3000`) + **BFF Route Handlers** giữ Bearer token trong `HttpOnly` cookie + Go Gin (`cmd/api/`, `:8080`) + PostgreSQL 19. Bảo vệ token khỏi JS, sẵn sàng SSR, giữ nguyên `BearerAuth` và logic nghiệp vụ trong Go/PostgreSQL, triển khai độc lập với `TRUSTED_PROXY_CIDRS` để rate limit theo IP thật.
- **Phương án C (Loại):** Next.js Static Export (`output: 'export'`) serve tĩnh từ Go/Nginx. Mất khả năng SSR/BFF về sau và gắn Go Docker build vào Node toolchain.

### Sơ đồ luồng và ranh giới trách nhiệm

```text
Browser --(HttpOnly Cookie + CSRF Origin/Header)--> Reverse Proxy (Nginx/Caddy)
  --> Next.js App Router (:3000)
        ├── Pages / SSR: đọc cookie kiểm tra có phiên qua GET /api/v1/me (khi cần)
        └── BFF Route Handlers (/api/auth/*, /api/v1/[...path] allowlist)
              --(Authorization: Bearer <token> + validated X-Forwarded-For)-->
                Go Gin (:8080, TRUSTED_PROXY_CIDRS)
                  ├── POST /api/v1/login -> authStore (reg_auth) -> PostgreSQL
                  └── Authenticated APIs -> appStore (reg_app) -> PostgreSQL api.* SECURITY DEFINER
```

| Thành phần | Trách nhiệm duy nhất |
|---|---|
| Reverse Proxy (Prod) | Terminate TLS, chuẩn hóa `X-Forwarded-For` từ IP TCP thật của client, chuyển tiếp nội bộ |
| Next.js App Router | Render giao diện, i18n (`web/src/locales`), URL search params cho bộ lọc |
| Next.js BFF | Quản lý `HttpOnly` cookie, kiểm tra CSRF (`Origin`/`Sec-Fetch-Site`/custom header), allowlist endpoint/method, chuyển tiếp JSON + status + header |
| Zustand | Trạng thái UI cục bộ (tổ hợp đang chọn, trạng thái đồng bộ sau lỗi mạng `uncertainOp`, dialog/locale UI nếu cần) — **không** giữ token hoặc server state |
| TanStack Query | Server state (`/me`, `semesters`, `offerings`, `sections`, `enrollments`) và mutation (`retry: false` cho đăng ký/hủy) |
| Go Gin (`cmd/api`) | Config, `TRUSTED_PROXY_CIDRS`, IP rate limit, bounded Argon2id, strict JSON (`DecodeStrictJSON`), SQLSTATE mapping, `40001` retry chỉ cho reads/`cancel_underfilled` |
| PostgreSQL 19 | Nguồn chân lý cho phiên, `auth_version`, RBAC (`iam.require_actor`), sức chứa, điều kiện, lịch và audit |

---

## 3. Production Gaps & Safeguards

| Hạng mục | Rủi ro / Failure Mode | Biện pháp bảo vệ (Safeguard) | Kiểm chứng chấp nhận |
|---|---|---|---|
| **Proxy IP & Rate Limit** | Toàn bộ sinh viên đi qua BFF sẽ dùng chung 1 bucket `LoginRateLimit` nếu Go giữ `SetTrustedProxies(nil)` | Thêm `TRUSTED_PROXY_CIDRS` trong `internal/config/`; validate bằng `netip`; giữ mặc định `nil` nếu rỗng; Nginx ghi đè `X-Forwarded-For $remote_addr`; BFF chỉ forward `X-Forwarded-For` khi `BFF_TRUST_PROXY=true` | Unit & integration test: 2 IP sau trusted proxy có bucket độc lập; IP giả mạo từ untrusted peer bị bỏ qua |
| **TLS & `__Host-` cookie** | Proxy TLS termination làm mất scheme HTTPS; trình duyệt trên `http://127.0.0.1:3000` (local/Playwright) loại bỏ cookie `Secure=true` / `__Host-` | Prod dùng `nginx` terminate TLS (hoặc edge TLS) gửi `X-Forwarded-Proto https` + `APP_ORIGIN=https://...`, bật `__Host-session` (`Secure=true; HttpOnly; SameSite=Lax; Path=/`, không `Domain`); local HTTP đặt `AUTH_COOKIE_SECURE=false` dùng `cr_session` (`Secure=false`) | Unit test cookie prod vs dev + Playwright test xác nhận cookie được lưu, giữ qua `F5`, và xóa khi logout/401 |
| **CSRF trên cookie `HttpOnly`** | Trình duyệt tự đính kèm cookie khi request cross-site nếu không kiểm tra | `SameSite=Lax` + BFF kiểm tra chặt `Sec-Fetch-Site !== "cross-site"`, khớp `Origin` (hoặc `Referer`) với `APP_ORIGIN` (hoặc forwarded origin khi `BFF_TRUST_PROXY=true`), và yêu cầu header `X-CSRF-Protection: 1` trên mọi `POST`/`PUT`/`PATCH`/`DELETE` | Unit test BFF: từ chối `403` khi thiếu/sai `Origin`, `Sec-Fetch-Site: cross-site`, hoặc thiếu `X-CSRF-Protection` |
| **BFF Catch-All SSRF / Path Traversal** | Route `[...path]` chuyển tiếp bừa bãi có thể chạm `/api/v1/admin/*`, `/health`, hoặc `../` | Allowlist tường minh theo `(method, pattern)` chỉ cho 8 endpoint sinh viên; mọi `:id` phải khớp `/^[1-9]\d*$/`; từ chối `404`/`405` ngay tại BFF | Unit test BFF: `/api/v1/admin/users`, `/api/v1/../login`, `DELETE /api/v1/me` bị chặn |
| **Enrollment thiếu tên môn/lớp khi filter/paginate** | `api.my_enrollments` (bất biến ở `00005`) chỉ trả ID; UI lọc `offerings` theo trang không thể tra tên môn hoặc lớp đã bị trường hủy | Bổ sung `api.my_enrollment_details` (`00007`) + `GET /api/v1/enrollments/details?semester_id=...` giữ nguyên `GET /api/v1/enrollments` cũ | Integration test `GET /api/v1/enrollments/details` trả đủ `course_code`, `course_name`, `section_code`, `lab_code` kể cả lớp đã hủy |
| **Spoofing `X-Forwarded-For` / sai `Origin` sau TLS Proxy** | Mở `api:8080` hoặc `web:3000` trực tiếp khi bật `BFF_TRUST_PROXY` cho phép giả IP; `csrf.ts` so `request.nextUrl.origin` sẽ fail `403` sau TLS proxy | Prod compose chỉ public reverse proxy (`nginx`), `web`/`api`/`postgres` ở mạng nội bộ; `nginx` ghi đè `X-Forwarded-For $remote_addr`; `csrf.ts` đối chiếu `APP_ORIGIN` | Integration test 2 IP qua proxy + unit test `csrf.ts` với `APP_ORIGIN` và `X-Forwarded-Host`/`Proto` |
| **Mất phản hồi & Timeout (`POST /registrations`)** | Mạng rớt hoặc timeout sau khi PostgreSQL đã commit -> retry tạo lỗi giả hoặc thao tác nhầm; Go `WriteTimeout=15s` > BFF `10s` < client `12s` | `retry: false` ở Go DAO và TanStack Query; khóa nút gửi khi `isPending`; khi gặp `network_uncertain` (`12s` timeout/network abort)/`502`/`504` (`10s` BFF timeout)/`409 concurrency_conflict`, đặt `syncRecoveryStatus='syncing'` khóa thao tác và tự refetch `enrollments/details` + `sections`; nếu refetch lỗi thì giữ khóa ở `sync_failed` kèm nút tải lại | Unit/component test + Playwright test chặn/giả lập timeout `POST /api/v1/registrations` kiểm tra không tự retry, khóa khi `sync_failed`, và tự mở lại sau khi sync DB thành công |
| **Các trường hợp đổi lớp / nhóm TH** | Đổi nhóm TH cùng lớp chính thiếu `existing_id` (`P1018`), đổi sang nhóm/lớp đầy (`P1005`/`P1006`), hoặc chọn lại đúng tổ hợp đang giữ (`P1004`) | UI tự điền `existing_id` khi SV đã có đăng ký active của môn, vô hiệu hóa tổ hợp đang giữ, bật nút đổi ngay cả trong đợt `adjustment` (`can_switch=true`, `can_register=false`), và refetch `enrollments/details` + `sections` sau mọi kết quả | Integration test + Playwright E2E: đổi `TH2 -> TH1` (đầy) giữ nguyên `TH2`; đổi lớp LT-only `MATH101 L02 -> L01` (đầy) giữ nguyên `L02`; `F5` khớp DB |
| **Thay đổi `student_id` giữa phiên** | Admin gán `student_id` mới cho user đang đăng nhập nhưng token cũ không còn hợp lệ | Trigger `iam.bump_auth_version` (đã có trong `00005`) tự tăng `auth_version` -> request kế tiếp trả `401` (`28000`) -> BFF xóa cookie -> UI dọn cache và đưa về `/login` | Integration test: link/change `student_id` làm token cũ trả `401`; login lại hoạt động với `student_id` mới |
| **SQL `LIKE` wildcard & phân trang** | Tìm `100%` hoặc `_` trong `q` biến thành wildcard; `page` quá cuối trả `total=0` | Escape `\`, `%`, `_` trong SQL `ILIKE ... ESCAPE '\'`; dùng CTE tách `total_count` khỏi `LIMIT/OFFSET`; giới hạn `q <= 100` ký tự và `page_size <= 100` | Integration test tìm chuỗi chứa `%`/`_` và phân trang vượt trang cuối vẫn giữ `total` đúng |

---

## 4. Thiết kế Database & CLI (`M1.1`, `M1.2`, `M1.3`)

### 4.1. Migration `00007_milestone1_iam_and_discovery.sql`
Áp dụng sau `00006_api_grants.sql` (các migration `00001`–`00006` bất biến). Toàn bộ hàm mới trong `api.*` đặt `SECURITY DEFINER SET search_path = pg_catalog, pg_temp`, `REVOKE EXECUTE ... FROM PUBLIC`, và chỉ `GRANT EXECUTE` cho `reg_app`.

1. **Permission mới:**
   - Thêm `'catalog.read'` (`'Xem danh mục học kỳ và môn học mở'`) vào `iam.permissions`, gán cho `student`, `registrar`, `admin`.
2. **Hàm M1.1 (`sqlc`-compatible):**
   - `api.create_user(p_digest bytea, p_username text, p_password_hash text, p_student_id bigint DEFAULT NULL) RETURNS bigint`
     - Gọi `iam.require_actor(p_digest, 'users.manage')`.
     - Chuẩn hóa `v_username := btrim(p_username)`; nếu `v_username = ''` hoặc `p_password_hash IS NULL` hoặc `p_password_hash NOT LIKE '$argon2id$%'` -> `RAISE EXCEPTION USING ERRCODE = '22004'` (`400 invalid_request`).
     - `INSERT INTO iam.users(username, password_hash, student_id) VALUES (v_username, p_password_hash, p_student_id) RETURNING id`.
     - Vi phạm FK `student_id` (`23503`) -> DAO map thành `httpx.ErrNotFound` (`404`); vi phạm unique `lower(username)` hoặc `student_id` (`23505`) -> DAO map thành `httpx.ErrConflict` (`409`).
   - `api.link_user_student(p_digest bytea, p_user_id bigint, p_student_id bigint) RETURNS void`
     - Gọi `iam.require_actor(p_digest, 'users.manage')`.
     - `UPDATE iam.users SET student_id = p_student_id WHERE id = p_user_id;` (cho phép `p_student_id IS NULL` để gỡ liên kết; trigger `iam.bump_auth_version` tự tăng `auth_version` khi thay đổi).
     - `IF NOT FOUND THEN RAISE EXCEPTION 'Không tìm thấy tài khoản' USING ERRCODE = 'P0002'` (DAO map `P0002` và `23503` -> `httpx.ErrNotFound` `404`; `23505` -> `httpx.ErrConflict` `409`).
3. **Hàm M1.3 (`RETURNS TABLE(...)` gọi qua `database.DBTX`):**
   - `api.me(p_digest bytea) RETURNS TABLE (user_id bigint, username text, student_id bigint, student_code text, full_name text, major_code text, major_name text, roles text[], permissions text[])`
     - Xác thực phiên hoạt động từ `iam.user_sessions` JOIN `iam.users` (`auth_version` khớp, `expires_at > statement_timestamp()`, `is_active`) — không yêu cầu role cố định để cả user chưa gán role hoặc admin/registrar đều gọi được; thất bại trả `28000` (`401`).
     - LEFT JOIN `academic.students` và `academic.majors`; tổng hợp `COALESCE(array_agg(DISTINCT ur.role_code ORDER BY ur.role_code) FILTER (WHERE ur.role_code IS NOT NULL), ARRAY[]::text[])` và tương tự cho `permissions`.
   - `api.semesters(p_digest bytea) RETURNS TABLE (semester_id bigint, code text, default_max_credits smallint, min_credits smallint, academic_year_start smallint, term_no smallint, term_type text, week1_monday date, teaching_weeks smallint, effective_credit_limit smallint, active_period_id bigint, active_phase text, active_opens_at timestamptz, active_closes_at timestamptz, can_register boolean, can_switch boolean, can_cancel boolean, periods_json jsonb)`
     - Gọi `iam.require_actor(p_digest, 'catalog.read')` lấy `actor.profile_id`.
     - Với mỗi học kỳ `t` (sắp xếp `t.academic_year_start DESC NULLS LAST, t.term_no DESC NULLS LAST, t.id DESC`):
       - `effective_credit_limit`: nếu `actor.profile_id IS NOT NULL` thì `policy.credit_limit(actor.profile_id, t.id)`, ngược lại `NULL`.
       - Tìm đợt đang mở (`w.opens_at <= clock_timestamp() AND clock_timestamp() < w.closes_at`) JOIN `policy.phase_permissions`.
       - `periods_json`: mảng JSON các đợt (`phase`, `opens_at`, `closes_at`, `can_register`, `can_switch`, `can_cancel`) sắp theo `w.phase::text` / thứ tự enum (`official`, `supplementary`, `adjustment`) để UI hiển thị cả lịch sử/sắp mở khi hiện tại không có đợt mở.
   - `api.offerings(p_digest bytea, p_semester bigint, p_query text, p_limit integer, p_offset integer) RETURNS TABLE (offering_id bigint, semester_id bigint, course_id bigint, course_code text, course_name text, credits smallint, is_common boolean, section_count integer, available_seats integer, total_count bigint)`
     - Gọi `iam.require_actor(p_digest, 'catalog.read')`.
     - Kiểm tra `EXISTS (SELECT 1 FROM scheduling.semesters WHERE id = p_semester)`; nếu không tồn tại -> `RAISE EXCEPTION 'Không tìm thấy học kỳ' USING ERRCODE = 'P0002'`.
     - Chuẩn hóa tìm kiếm: escape `\`, `%`, `_` trong `btrim(coalesce(p_query, ''))` thành pattern `%<escaped>%` (`ILIKE ... ESCAPE '\'`) khớp `c.code` hoặc `c.name`.
     - Tính `section_count` và `available_seats` chỉ trên các lớp chính chưa bị hủy (`registration.section_cancellations`) và hợp lệ (`NOT s.has_lab OR EXISTS (SELECT 1 FROM scheduling.lab_sections l WHERE l.section_id = s.id)`), không đếm trùng sức chứa lớp chính qua các nhóm TH:
       `available_seats` của từng section = `CASE WHEN NOT s.has_lab THEN s.capacity - s.current_enrollment ELSE least(s.capacity - s.current_enrollment, COALESCE((SELECT sum(l.capacity - l.current_enrollment) FROM scheduling.lab_sections l WHERE l.section_id = s.id), 0)) END`.
     - Dùng CTE `filtered` để trả `total_count` chính xác ngay cả khi `p_offset` vượt quá số dòng (dùng `WITH filtered AS (...), paged AS (...) SELECT ... FROM (SELECT count(*)::bigint AS total_count FROM filtered) cnt LEFT JOIN paged p ON true` -> nếu trang rỗng vẫn có 1 dòng với `offering_id IS NULL` và `total_count` chính xác -> DAO bỏ qua dòng `offering_id IS NULL` và vẫn lấy được `total`).
   - `api.my_enrollment_details(p_digest bytea, p_semester bigint) RETURNS TABLE (enrollment_id bigint, offering_id bigint, course_id bigint, course_code text, course_name text, section_id bigint, section_code text, lab_id bigint, lab_code text, credits smallint, status text)`
     - Giữ nguyên `api.my_enrollments` trong `00005` để bảo toàn hợp đồng cũ; gọi `iam.require_actor(p_digest, 'enrollment.read')` + kiểm tra `actor.profile_id IS NOT NULL` (`42501` nếu null).
     - JOIN `registration.enrollments e`, `scheduling.course_offerings o`, `catalog.courses c`, `scheduling.sections s`, `LEFT JOIN scheduling.lab_sections l ON l.id = e.lab_id` lọc `e.student_id = actor.profile_id AND o.semester_id = p_semester` sắp theo `e.id`.

### 4.2. CLI vận hành (`cmd/manage/main.go`)
- Độc lập với `internal/config/` (đọc `--dsn` hoặc `MIGRATION_DATABASE_URL`, mặc định local `postgres://reg_owner:reg_owner@localhost:5432/course_registration?sslmode=disable`).
- Chống chạy nhầm: nếu database name là `course_registration_test` hoặc `course_registration_load`, hoặc phát hiện user `sv%` với `$argon2id$disabled-fixture` (từ `db/fixtures/seed.sql`), từ chối thực thi trừ khi có cờ tường minh cho mục đích test riêng.
- Subcommand:
  1. `bootstrap-admin --username <user> --password <pass> [--reset-password]` (hoặc `BOOTSTRAP_ADMIN_USERNAME` / `BOOTSTRAP_ADMIN_PASSWORD`; bắt buộc cung cấp mật khẩu `>= 8` ký tự, không dùng mật khẩu cứng ngầm định trong subcommand `bootstrap-admin`): tạo/cập nhật hash Argon2id (dùng `service.PasswordHash`), bật `is_active = true`, chỉ cập nhật mật khẩu/mở khóa khi truyền `--reset-password`, và gán role `admin` trong `iam.user_roles` idempotently.
  2. `seed-dev`: idempotently tạo dữ liệu mẫu M1.2 (chỉ cho dev DB hoặc khi truyền cờ `--allow-non-dev` ở CI E2E):
     - Admin mặc định dev (`admin` / `Admin@12345`, có thể override qua flag/env)
     - Khoa `CNTT`, ngành `KTPM`, khóa `K25` (`2025`)
     - 2 sinh viên `SV001` (`Nguyễn Minh An`), `SV002` (`Trần Thảo Vy`) + 2 tài khoản `sv01`, `sv02` (mật khẩu `Student@12345`, gán role `student`, liên kết đúng `student_id`)
     - Học kỳ `DEV-251` (`2025`, `term_no=1`, `week1_monday='2025-09-01'`, `teaching_weeks=15`, `default_max_credits=21`), khung tiết `1..10`, đợt `official` mở từ `now() - 1 day` đến `now() + 30 days`
     - Môn `CS101` (`Cấu trúc dữ liệu và giải thuật`, `4` tín chỉ, `is_common=true`): 1 lớp chính `L01` (`capacity=2`, `has_lab=true`, Thứ 2 tiết 1–2) có 2 nhóm `TH1` (`capacity=1`, Thứ 4 tiết 1–2 — dùng tranh chỗ cuối) và `TH2` (`capacity=2`, Thứ 5 tiết 1–2 — dùng làm lớp đang giữ khi test đổi sang nhóm `TH1` đầy)
     - Môn `MATH101` (`Đại số tuyến tính`, `3` tín chỉ, `is_common=true`): 2 lớp chính không có TH (`L01` `capacity=1` Thứ 3 tiết 1–3 để test tranh chỗ cuối lớp không TH, `L02` `capacity=5` Thứ 6 tiết 1–3).
     - `Makefile` thêm target `db-dev-seed` (bị chặn trên `TEST_DB` và `LOAD_DB`).

---

## 5. Thiết kế Go Backend API (`M1.1`, `M1.3`, `TRUSTED_PROXY_CIDRS`)

### 5.1. Config & Router (`TRUSTED_PROXY_CIDRS`)
- `internal/config/config.go`:
  - Thêm `TrustedProxyCIDRs []string` từ env `TRUSTED_PROXY_CIDRS` (danh sách phân cách bằng dấu phẩy, mặc định rỗng `nil`).
  - Parse/validate từng phần tử bằng `netip.ParsePrefix` hoặc `netip.ParseAddr` (từ chối chuỗi rỗng giữa dấu phẩy hoặc CIDR/IP sai định dạng).
- `internal/router/router.go`:
  - Thêm `TrustedProxyCIDRs []string` vào `router.Deps`.
  - Nếu `len(deps.TrustedProxyCIDRs) == 0` -> `r.SetTrustedProxies(nil)` (mặc định). Ngược lại gọi `r.SetTrustedProxies(deps.TrustedProxyCIDRs)`; để giữ chữ ký `router.New(deps Deps) *gin.Engine` hoặc trả lỗi rõ ràng khi cấu hình sai, `server.NewHandler` / `router.New` kiểm tra error từ `SetTrustedProxies` (thất bại thì log và fallback `SetTrustedProxies(nil)` trong `New`, hoặc `NewWithError` được gọi từ `server.Run()` để fail-fast lúc khởi động!). **Quyết định:** dùng `router.NewWithError(deps Deps) (*gin.Engine, error)` cho `server.Run()` fail-fast khi CIDR sai, giữ `router.New(deps Deps) *gin.Engine` gọi `NewWithError` (panic hoặc `SetTrustedProxies(nil)` fallback cho test nếu truyền valid CIDR — fail-fast nếu test truyền invalid bằng `NewWithError`).
  - `.env.example` & `docker/compose.prod.yaml` & `docker/nginx.conf`:
    - `.env.example` bổ sung `TRUSTED_PROXY_CIDRS=` (rỗng mặc định).
    - `docker/compose.prod.yaml` giữ 3 service độc lập trên mạng nội bộ (`postgres`, `api`, `web`) và thêm `proxy` (`nginx:1.27-alpine` + `docker/nginx.conf`) là điểm public duy nhất ra port `80`/`443` (`ports` trên `api` và `web` đổi thành `expose` nội bộ). `nginx` terminate TLS (hoặc tiếp nhận TLS từ LB ngoài, kèm cấu hình mẫu server block `443 ssl` chú thích mount cert và redirect HTTPS), ghi đè `X-Forwarded-For $remote_addr` (chống giả mạo client header), `X-Forwarded-Proto $scheme`, `Host $http_host`; `api` cấu hình `TRUSTED_PROXY_CIDRS` cho dải mạng Docker nội bộ; `web` cấu hình `API_BASE_URL=http://api:8080`, `BFF_TRUST_PROXY=true`, `APP_ORIGIN=${APP_ORIGIN:?APP_ORIGIN is required}`, `AUTH_COOKIE_SECURE=${AUTH_COOKIE_SECURE:-true}`.

### 5.2. HTTP Endpoints mới (đều dùng `BearerAuth` + `DecodeStrictJSON` + `httpx.WriteError`)

1. **`POST /api/v1/admin/users`** (`admin.Handler.CreateUser`, quyền `users.manage`)
   - Request: `{"username": "<string>", "password": "<string >= 8 chars>", "student_id"?: <int64 > 0 | null>}`
   - Go hash password qua `service.PasswordHash`, gọi `api.create_user`.
   - Response `201 Created`: `{"user_id": 4, "username": "sv03", "student_id": 3}`
   - Errors: `400` (`invalid_request`), `401`, `403`, `404` (`not_found` nếu `student_id` không tồn tại), `409` (`conflict` nếu trùng `username` hoặc `student_id` đã gắn user khác).

2. **`PUT /api/v1/admin/users/:id/student`** (`admin.Handler.LinkStudent`) và **`DELETE /api/v1/admin/users/:id/student`** (`admin.Handler.UnlinkStudent`), quyền `users.manage`
   - Path: `:id` positive `int64`.
   - `PUT`: Request `{"student_id": <int64 > 0>}` (`student_id` bắt buộc non-null, `> 0`, giống mẫu `SetRole`).
   - `DELETE`: không cần JSON body, gọi `api.link_user_student(digest, userID, NULL)` để gỡ liên kết.
   - Response: `204 No Content`.
   - Errors: `400`, `401`, `403`, `404` (user hoặc student không tồn tại), `409` (student đã liên kết user khác).

3. **`GET /api/v1/me`** (`handler.IAMHandler.Me`)
   - Auth: `BearerAuth` (phiên hợp lệ, mọi role). Retry `40001` <= 3.
   - Response `200 OK`:
     ```json
     {
       "user_id": 2,
       "username": "sv01",
       "student_id": 1,
       "student_code": "SV001",
       "full_name": "Nguyễn Minh An",
       "major_code": "KTPM",
       "major_name": "Kỹ thuật phần mềm",
       "roles": ["student"],
       "permissions": ["enrollment.cancel", "enrollment.create", "enrollment.read", "enrollment.switch", "catalog.read"]
     }
     ```

4. **`GET /api/v1/semesters`** (`handler.SchedulingHandler.ListSemesters`, quyền `catalog.read`)
   - Retry `40001` <= 3.
   - Response `200 OK`:
     ```json
     {
       "items": [
         {
           "semester_id": 1,
           "code": "DEV-251",
           "default_max_credits": 21,
           "min_credits": null,
           "academic_year_start": 2025,
           "term_no": 1,
           "term_type": "regular",
           "week1_monday": "2025-09-01",
           "teaching_weeks": 15,
           "effective_credit_limit": 21,
           "active_period": {
             "period_id": 1,
             "phase": "official",
             "opens_at": "2026-12-17T09:00:00Z",
             "closes_at": "2027-01-17T09:00:00Z",
             "can_register": true,
             "can_switch": true,
             "can_cancel": true
           },
           "periods": [...]
         }
       ]
     }
     ```

5. **`GET /api/v1/semesters/:id/offerings`** (`handler.SchedulingHandler.ListSemesterOfferings`, quyền `catalog.read`)
   - Params: `:id` positive `int64`. Query: `q` (optional, max 100 runes), `page` (default `1`, `>= 1`), `page_size` (default `20`, `1..100`).
   - Retry `40001` <= 3.
   - Response `200 OK`:
     ```json
     {
       "items": [
         {
           "offering_id": 1,
           "semester_id": 1,
           "course_id": 1,
           "course_code": "CS101",
           "course_name": "Cấu trúc dữ liệu và giải thuật",
           "credits": 4,
           "is_common": true,
           "section_count": 1,
           "available_seats": 2
         }
       ],
       "page": 1,
       "page_size": 20,
       "total": 2
     }
     ```

6. **`GET /api/v1/enrollments/details?semester_id=<id>`** (`handler.RegistrationHandler.ListMyEnrollmentDetails`, quyền `enrollment.read` + non-null `student_id`)
   - Query: `semester_id` required positive `int64`. Retry `40001` <= 3.
   - Response `200 OK`:
     ```json
     {
       "items": [
         {
           "enrollment_id": 101,
           "offering_id": 1,
           "course_id": 1,
           "course_code": "CS101",
           "course_name": "Cấu trúc dữ liệu và giải thuật",
           "section_id": 10,
           "section_code": "L01",
           "lab_id": 20,
           "lab_code": "TH1",
           "credits": 4,
           "status": "active"
         }
       ]
     }
     ```
     (Giữ nguyên `GET /api/v1/enrollments` cũ cho tương thích ngược.)

---

## 6. Thiết kế Next.js Frontend & BFF (`M1.4`, `M1.5`)

### 6.1. Cấu trúc thư mục tối thiểu cho Mốc 1 (YAGNI)
Chỉ tạo các thư mục/file thực sự dùng trong Mốc 1 (không tạo trước `dashboard/`, `schedule/`, hay hooks thừa):

```text
web/
├── AGENTS.md
├── Dockerfile
├── package.json
├── next.config.ts
├── tsconfig.json
├── playwright.config.ts
├── vitest.config.ts
├── e2e/
│   └── registration.spec.ts
└── src/
    ├── app/
    │   ├── (auth)/login/page.tsx
    │   ├── (student)/registration/page.tsx
    │   ├── api/
    │   │   ├── auth/login/route.ts
    │   │   ├── auth/logout/route.ts
    │   │   └── v1/[...path]/route.ts
    │   ├── globals.css
    │   ├── layout.tsx
    │   ├── page.tsx                 # Redirect server-side: có cookie hợp lệ -> /registration, không -> /login
    │   └── providers.tsx            # TanStack QueryClientProvider + i18n provider
    ├── components/
    │   ├── ui/                      # Radix wrappers (button, dialog, alert-dialog, select, input, badge)
    │   └── layout/app-header.tsx    # Thông tin SV, chọn học kỳ, chuyển ngôn ngữ VI/EN, nút đăng xuất
    ├── features/
    │   ├── auth/login-form.tsx
    │   ├── offerings/
    │   │   ├── offering-list.tsx    # Tìm mã/tên + phân trang đồng bộ URL searchParams
    │   │   └── section-picker.tsx   # Hiển thị LT/TH/available_seats, chọn tổ hợp & gửi đăng ký/đổi
    │   ├── registration/
    │   │   ├── receipt-banner.tsx   # Kết quả 00000 / P1xxx + hướng dẫn hành động tiếp
    │   │   └── sync-recovery-banner.tsx # Cảnh báo mất phản hồi M1.5 + khóa gửi trùng + tự sync DB
    │   └── enrollments/
    │       └── enrollment-list.tsx  # Danh sách đã đăng ký, nút chọn đổi và dialog xác nhận hủy
    ├── lib/
    │   ├── api/
    │   │   ├── bff-allowlist.ts     # Allowlist method + path + query + validation ID dương
    │   │   ├── bff-proxy.ts         # Forward fetch sang API_BASE_URL, xử lý 401/429/504, không log token
    │   │   └── client.ts            # Fetch wrapper trình duyệt (luôn gửi X-CSRF-Protection: 1, xử lý 401)
    │   ├── auth/
    │   │   ├── cookie.ts            # __Host-session (prod HTTPS) / cr_session (HTTP dev), helper đọc/set/clear
    │   │   └── csrf.ts              # Kiểm tra Origin/Referer + Sec-Fetch-Site + X-CSRF-Protection
    │   ├── i18n/
    │   │   ├── index.tsx            # Provider + hook useTranslation(), dịch mã lỗi P1xxx/HTTP
    │   │   └── types.ts             # Type-safe dictionary keys đối chiếu vi vs en
    │   └── query/
    │       ├── keys.ts              # Query keys chuẩn hóa
    │       └── options.ts           # QueryClient defaults
    ├── stores/
    │   └── registration-ui-store.ts # Selected offering/section/lab, uncertainSyncState, lastReceipt (KHÔNG có token)
    ├── types/
    │   └── api.ts                   # DTO khớp docs/api-contracts.md
    └── locales/
        ├── vi/{common,auth,registration,errors}.json
        └── en/{common,auth,registration,errors}.json
```

### 6.2. Hành vi BFF (`web/src/app/api/`)
- **Allowlist tại `bff-allowlist.ts`:**
  - `GET /api/v1/me`
  - `GET /api/v1/semesters`
  - `GET /api/v1/semesters/:id/offerings` (chỉ chuyển tiếp query `q`, `page`, `page_size`)
  - `GET /api/v1/offerings/:id/sections`
  - `GET /api/v1/enrollments` (chỉ chuyển tiếp query `semester_id`)
  - `GET /api/v1/enrollments/details` (chỉ chuyển tiếp query `semester_id`)
  - `POST /api/v1/registrations`
  - `POST /api/v1/registrations/cancel`
  - Mọi path khác -> `404 {"code":"route_not_found","error":"route not found"}`; sai method -> `405 {"code":"method_not_allowed","error":"method not allowed"}`.
- **CSRF tại `csrf.ts`:**
  - Đọc `APP_ORIGIN` (danh sách origin cho phép, phân cách bởi dấu phẩy). Nếu `APP_ORIGIN` trống (local dev), xác định origin kỳ vọng từ `x-forwarded-proto` + `x-forwarded-host` (chỉ khi `BFF_TRUST_PROXY=true`) hoặc `request.nextUrl.origin`.
  - Mọi request thay đổi dữ liệu (`POST`, `PUT`, `PATCH`, `DELETE`) phải: `Sec-Fetch-Site !== "cross-site"`, `Origin` (hoặc `Referer` origin nếu `Origin` thiếu) khớp với allowed origin, và có header `X-CSRF-Protection: 1`. Thất bại trả `403 {"code":"csrf_forbidden","error":"invalid request origin"}`.
- **Login & Logout (`/api/auth/login`, `/api/auth/logout`):**
  - Kiểm tra CSRF trước khi xử lý.
  - `POST /api/auth/login`: gửi body tới `POST ${API_BASE_URL}/api/v1/login`; nếu `200`, parse `{access_token, expires_at}`, set `HttpOnly` cookie khớp `expires_at`, trả `200 {"authenticated":true,"expires_at":...}` với `Cache-Control: no-store`. Nếu `400`/`401`/`429`, trả nguyên status, body và `Retry-After`.
  - `POST /api/auth/logout`: nếu có cookie, gọi `POST ${API_BASE_URL}/api/v1/logout` với `Authorization: Bearer <token>`; **luôn** xóa cookie và trả `204`.
- **Proxy authenticated calls (`/api/v1/[...path]`):**
  - Nếu là method thay đổi dữ liệu (`POST`, v.v.): kiểm tra CSRF.
  - Đọc token từ cookie; thiếu hoặc sai định dạng 32-byte base64url (43 ký tự `[A-Za-z0-9_-]`) -> xóa cookie (nếu có) và trả `401 {"code":"unauthorized","error":"unauthorized"}`.
  - Đính kèm `Authorization: Bearer <token>`, `X-Request-ID`, và (chỉ khi `BFF_TRUST_PROXY=true`) chuyển tiếp `X-Forwarded-For`/`X-Real-IP`.
  - Timeout 10s (`AbortSignal.timeout(10000)` -> `504 gateway_timeout`); upstream không kết nối được -> `502 bad_gateway`.
  - Nếu Go trả `401` -> gắn header xóa cookie vào response BFF trả về browser.

### 6.3. An toàn thao tác, Đổi lớp & Mất phản hồi (`M1.5`)
- Toàn bộ mutation đăng ký (`POST /api/v1/registrations`) và hủy (`POST /api/v1/registrations/cancel`) dùng **`retry: false`** và không optimistic update.
- Chuỗi timeout phân tầng nhất quán: Browser client fetch `12s` (`network_uncertain`) -> Next.js BFF `AbortSignal.timeout(10_000)` (`504 gateway_timeout`) -> Go `http.Server` (`ReadTimeout: 10s`, `WriteTimeout: 15s`).
- Khi có mutation đang `isPending`, nút đăng ký/đổi/hủy bị disable để chặn double-click.
- **Quy tắc đổi lớp/nhóm TH trên UI:** Khi sinh viên đã có đăng ký `active` cho `offering_id`, `section-picker.tsx` tự truyền `existing_id` từ danh sách `enrollments/details`, disable tổ hợp đang giữ (tránh gửi nhầm `P1004`), và hiển thị nút "Đổi lớp / nhóm TH" dựa theo `active_period.can_switch` (hoạt động cả trong đợt `adjustment` khi `can_register=false`).
- Nếu mutation trả kết quả:
  - `200` (`accepted: true`, `00000`) hoặc `204` (hủy): lưu biên nhận vào `lastReceipt`, xóa cờ recovery, invalidate `["enrollments", semesterId]`, `["sections", offeringId]`, `["offerings", semesterId]` để UI hiển thị số chỗ mới nhất.
  - `409` với `ReceiptResponse` (`accepted: false`, `result_code: "P1xxx"`): lưu biên nhận từ chối vào `lastReceipt`, hiển thị lý do dịch theo `errors.json[result_code]` (kèm chi tiết từ backend), invalidate `sections` & `enrollments` để đảm bảo trạng thái cũ (nhất là khi đổi sang nhóm đầy) hiển thị khớp DB.
  - **Lỗi mạng / timeout `12s` (`network_uncertain`) / `502` / `504 gateway_timeout` / `409 concurrency_conflict`:** Không tự gửi lại request; đặt `syncRecoveryStatus = "syncing"` (khóa mọi nút đăng ký/đổi/hủy), tự động kích hoạt refetch `["enrollments", semesterId]` và `["sections", offeringId]`. Nếu refetch thành công -> chuyển `syncRecoveryStatus = "synced"` mở khóa thao tác kèm thông báo kết quả thực tế từ DB; nếu refetch tiếp tục lỗi mạng -> chuyển `syncRecoveryStatus = "sync_failed"` giữ khóa thao tác và hiển thị nút "Tải lại trạng thái" (chỉ gọi GET, tuyệt đối không gửi lại POST).
  - `401 unauthorized`: xóa cache TanStack Query (`queryClient.clear()`), reset Zustand UI store, điều hướng về `/login`.

---

## 7. Chiến lược kiểm thử, CI & Benchmark

1. **Tier 1 (Go `make check` giữ nguyên không cần DB/Node; Frontend dùng target riêng `make web-check`):**
   - Go unit tests (`make check`): `config_test.go` (`TRUSTED_PROXY_CIDRS` hợp lệ/không hợp lệ), `router_test.go` (trusted vs untrusted `X-Forwarded-For`, rate-limit tách bucket cho 2 IP sau trusted proxy, route mới `401` khi thiếu Bearer, `400` strict JSON), `admin_test.go` (`CreateUser`, `LinkStudent`, `UnlinkStudent`), `iam_test.go` (`Me`), `scheduling_test.go` (`ListSemesters`, `ListSemesterOfferings` pagination/query validation + `40001` retry), `registration_test.go` (`ListMyEnrollmentDetails`).
   - Frontend checks (`make web-check`: `pnpm --dir web lint && pnpm --dir web typecheck && pnpm --dir web test && pnpm --dir web build`): BFF allowlist (8 route) & path traversal, CSRF `APP_ORIGIN`/header validation, cookie attributes prod vs dev HTTP, i18n key parity giữa `vi` và `en`, Zustand/TanStack Query recovery behavior (`retry: false`, không auto-retry khi 504/network error, tự refetch state).
2. **Tier 2 (`TEST_DB` isolated, `make db-test-reset && make db-test-roundtrip && make test-sql && make test-integration`):**
   - Migration roundtrip `00007 -> 0 -> 00007`.
   - SQL regression trong `db/tests/03_kiem_thu.sql` (`DO $m1_api$`): kiểm tra đầy đủ `api.create_user` (`users.manage`, `22004`, `23503`, `23505`), `api.link_user_student` (`P0002`, `23503`, `23505`, `auth_version` bump hủy phiên cũ -> `28000`, `NULL` unlink), `api.me` (student vs admin vs `28000`), `api.semesters`, `api.offerings` (escape `%`/`_`/`\`, không double-count `available_seats`, `total_count` khi trang rỗng, `P0002`), và `api.my_enrollment_details` (bao gồm lớp bị trường hủy, từ chối `42501` khi thiếu `student_id`).
   - `TestAPIContractMatchesMigrations`: cập nhật kiểm tra 17 hàm `api.*` (10 `sqlc` + 7 `DBTX`/`RETURNS TABLE`).
   - Integration tests: `CreateUser`, `LinkStudent`/`UnlinkStudent` (xác nhận `auth_version` tăng hủy token cũ), `Me`, `Semesters`, `Offerings` (escape `%`/`_`, pagination vượt trang cuối, seat sum không double-count LT–TH), `MyEnrollmentDetails`, các trường hợp đổi lớp (`TH2 -> TH1` thiếu `existing_id` trả `P1018`, đổi sang nhóm đầy giữ chỗ cũ, đổi trùng trả `P1004`, `adjustment` cho phép đổi và chặn đăng ký mới), và `TRUSTED_PROXY_CIDRS` với 2 IP qua proxy không gộp quota login.
3. **Browser E2E (`make web-e2e`, `Playwright` trong `web/e2e/`) & CI (`.github/workflows/ci.yml`):**
   - Giữ `check` và `integration` jobs trên Go; thêm job `web` chạy `make web-check` (Node 24 + pnpm) và job `e2e` dùng DB cô lập riêng (`course_registration_e2e`) đã migrate + `cmd/manage seed-dev`, khởi động `cmd/api` (`:8080`, `TRUSTED_PROXY_CIDRS=127.0.0.1/32`) + `web` (`:3000`, `BFF_TRUST_PROXY=true`, `AUTH_COOKIE_SECURE=false`), chạy Playwright:
     1. Login thành công, `F5` vẫn giữ phiên và trạng thái từ DB; logout thu hồi phiên.
     2. Hai browser context độc lập (`sv01` và `sv02`) tranh chỗ cuối ở `CS101 TH1` (`capacity=1`): một người `accepted`, người còn lại nhận thông báo lỗi hết chỗ (`P1006`).
     3. Sinh viên đang giữ `CS101 TH2` đổi sang `TH1` (đầy): nhận `P1006`, `F5` vẫn giữ nguyên `TH2`.
     4. Hủy đăng ký thành công (`204`), `F5` khớp DB.
     5. Giả lập mất phản hồi (`route.abort()` / `504`) sau khi bấm đăng ký: UI không gửi lại request thứ 2, hiển thị thông báo đồng bộ và tự refetch trạng thái từ DB.
4. **Benchmark BFF vs Go trực tiếp (`make bench-bff`):**
   - Script benchmark đo latency (P50/P95/P99) và throughput của chuỗi `Client -> Next.js BFF (:3000) -> Go Gin (:8080) -> PostgreSQL` so với `Client -> Go Gin (:8080)` trên các route đọc (`/api/v1/semesters`, `/offerings`, `/sections`, `/enrollments/details`) và ghi (`/registrations`), ghi hướng dẫn và mẫu kết quả vào `docs/runbook.md`.

---

## 8. Các quyết định chi tiết để builder thực thi (Minor calls)

- Tạo `web/AGENTS.md` tách riêng quy ước Next.js/TypeScript/Radix/Tailwind/Zustand/TanStack Query/i18n khỏi `AGENTS.md` gốc.
- Giữ nguyên `api.my_enrollments` và `GET /api/v1/enrollments` ở `00005`; bổ sung `api.my_enrollment_details` (`00007`) và `GET /api/v1/enrollments/details` để giao diện hiển thị đủ mã/tên môn, mã lớp, mã nhóm TH kể cả khi đang lọc trang hoặc lớp bị trường hủy.
- Dùng `DELETE /api/v1/admin/users/:id/student` tách khỏi `PUT /api/v1/admin/users/:id/student` để `PUT` kiểm tra `student_id > 0` bắt buộc giống mẫu `SetRole` (`enabled *bool`), tránh nhập nhằng JSON `{}` với `{"student_id": null}`.
- Với cookie `__Host-session`: mặc định bật `__Host-session` + `Secure=true` ở production HTTPS, và chuyển sang `cr_session` + `Secure=false` khi `AUTH_COOKIE_SECURE=false` để local/Playwright HTTP không bị trình duyệt từ chối cookie.
- Giữ `make check` thuần Go; tách `make web-check` và `make web-e2e` cho frontend, cập nhật `.github/workflows/ci.yml` thêm job `web` và `e2e`.
- Bổ sung `docker/nginx.conf` cùng `docker/compose.prod.yaml` (chỉ public `proxy`, `web`/`api`/`postgres` nội bộ) và `APP_ORIGIN` cho `csrf.ts`.
- BFF sử dụng `vitest` + `@testing-library/react` cho unit test và `@playwright/test` cho browser E2E trong `web/`.
