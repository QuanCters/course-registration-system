# Thiết kế M2.1 — Quản lý khoa, ngành, chuyên ngành, khóa tuyển sinh, sinh viên, giảng viên

**Ngày:** 2026-12-19
**Trạng thái:** Chờ duyệt spec và plan (đã cập nhật theo review `baad948`)
**Phạm vi mốc:** M2.1 trong [roadmap-dang-ky-hoc-phan.md](../../roadmap-dang-ky-hoc-phan.md#L48) — bàn giao trọn luồng PostgreSQL (`00011`), Go API, Next.js BFF và giao diện quản trị.

---

## 1. Mục tiêu nghiệp vụ & lý do

Hệ thống hiện đã hoàn thiện luồng đăng ký học phần đầu-cuối cho sinh viên (M1 & M1.6), nhưng toàn bộ 6 bảng học vụ trong [00001_academic.sql](../../../db/migrations/00001_academic.sql) mới chỉ có cấu trúc DDL mà chưa có quyền RBAC, hàm `api.*`, endpoint Go hay giao diện quản trị. Việc chuẩn bị khoa, ngành, chuyên ngành, khóa tuyển sinh, hồ sơ sinh viên và giảng viên vẫn phụ thuộc SQL thủ công.

M2.1 giải quyết trọn luồng quản trị thường ngày cho 6 danh mục này để tạo nền dữ liệu sạch, có vết kiểm toán và ràng buộc toàn vẹn trước khi bước vào M2.2 (nhập hàng loạt & cấp tài khoản) và M3 (tự cấu hình học kỳ).

## 2. Goals, Non-goals & Anti-goals

### Goals (Mục tiêu bắt buộc)
1. **Quản lý đầy đủ 6 danh mục học vụ** qua giao diện quản trị `web/`, BFF, Go API và PostgreSQL `api.*`: `faculties` (khoa), `majors` (ngành), `specializations` (chuyên ngành), `cohorts` (khóa tuyển sinh), `students` (sinh viên), `lecturers` (giảng viên).
2. **Bảo toàn toàn vẹn dữ liệu bằng `is_active` (không xóa cứng)**:
   - Bổ sung `is_active boolean NOT NULL DEFAULT true` cho cả 6 bảng.
   - Chặn tạo mới hoặc gán bản ghi sang bản ghi cha đang `is_active = false`.
   - Chặn ngừng sử dụng bản ghi cha khi vẫn còn bản ghi con đang `is_active = true`.
   - Chặn đăng ký, đổi lớp/nhóm và tự hủy học phần đối với sinh viên có `academic.students.is_active = false` ngay trong PostgreSQL.
3. **Chuẩn hóa mã không phân biệt hoa/thường**: thêm unique index theo `lower(btrim(code))` (và `(major_id, lower(btrim(code)))` cho `specializations`), cho phép sửa mã khi nhập nhầm vì toàn bộ khóa ngoại đều trỏ theo `id`.
4. **Phân quyền RBAC tách bạch, tạm cấp ngang cho `registrar` và `admin`**: thêm quyền `academic.read` và `academic.manage`, cấp cho cả hai vai trò `registrar` và `admin` mà không gộp vai trò hay mở rộng các quyền cũ (`users.manage`, `section.*`).
5. **Lịch sử thay đổi nguyên tử (`audit.academic_changes`)**: ghi nhận mọi thao tác tạo, sửa, kích hoạt lại và ngừng sử dụng kèm `actor_user_id`, thời điểm, `old_data`, `new_data` trong cùng transaction với thay đổi dữ liệu.
6. **Giao diện quản trị bố cục Sidebar trái + Bảng + Ngăn trượt phải**: đồng bộ tông màu `#032b91` / `#f6f8fb` sẵn có, song ngữ `vi`/`en`, không lộ thuật ngữ kỹ thuật cho người dùng cuối, có trang xem lịch sử tổng và lịch sử theo từng bản ghi.
7. **Giữ liên kết tài khoản tách biệt, chỉ hiển thị trạng thái đọc**: danh sách sinh viên/giảng viên cho biết bản ghi đã liên kết với `iam.users` hay chưa (`has_account`, `linked_username`, `linked_user_is_active`) mà không lộ `password_hash`.
8. **Thông báo chủ động trên cổng sinh viên khi hồ sơ bị tắt**: mở rộng `api.me` trả thêm `student_is_active` (`boolean`, `NULL` nếu không gắn sinh viên) để `/registration` khóa nút thao tác và hiển thị thông báo sớm, trong khi PostgreSQL vẫn là nguồn sự thật cuối cùng (`P1025`).

### Non-goals (Ngoài phạm vi M2.1)
- API hoặc nút **xóa cứng** (hard delete) các bản ghi học vụ.
- Nhập file CSV/Excel hàng loạt và cấp tài khoản tự động (thuộc **M2.2**).
- Tạo/sửa tài khoản, đặt lại mật khẩu, khóa `iam.users` hay thu hồi phiên ngay trong form học vụ (giữ ở `/api/v1/admin/users*` và **M2.3**).
- Quản lý môn học, tín chỉ, điều kiện tiên quyết/song hành (thuộc **M2.4–M2.5**).
- Lọc bỏ sinh viên `is_active = false` khỏi `policy.below_minimum` (thuộc Phase 2 / **M4.7** — ghi nhận lại để xử lý đúng mốc).
- Gộp hoặc thay đổi phân quyền hiện có của `users.manage`, `section.review`, `section.cancel`.
- Chuyển đổi `major_id` của một `specializations` đã tạo (cố định `major_id` sau khi tạo để bảo toàn toàn vẹn `student_specialization_in_major`).
- Kiểm soát xung đột ghi đồng thời dạng optimistic locking (`version`/`updated_at`) trên `PUT` học vụ — M2.1 chấp nhận ghi đè lần lưu sau thắng (`last-write-wins`).
- Mở rộng `api.me` để trả `lecturer_id`.

### Anti-goals (Những điều làm M2.1 thất bại dù chạy được)
- Cho phép `reg_app` truy cập trực tiếp bảng `academic.*` hoặc `audit.*` thay vì qua hàm `api.*` `SECURITY DEFINER`.
- Bỏ qua kiểm tra `students.is_active` trong `request_section`/`cancel_enrollment`, hoặc làm hỏng bảo đảm không vượt chỗ/idempotency `request_id`/`00010` hiện có.
- Phá ranh giới `HttpOnly` cookie của Next.js BFF (ví dụ: gửi bearer token xuống client, gọi thẳng Go API bằng CORS, hoặc mở wildcard proxy `/api/v1/*`).
- Dùng biến phiên ẩn (`current_setting`) + trigger để ghi audit khiến luồng SQL khác có thể vô tình quên đặt `actor_id` hoặc lỗi ngầm.
- Cho phép race condition khi đồng thời tạo bản ghi con và tắt bản ghi cha.
- Sửa các migration đã áp dụng (`00001`–`00010`).

## 3. Ràng buộc kỹ thuật

- **Migration bất biến**: giữ nguyên `00001`–`00010`; mọi thay đổi DB nằm trong migration mới `db/migrations/00011_academic_management.sql` tạo qua `make migrate-create`, có `-- +goose Down` hoàn nguyên sạch (cần kiểm chứng bằng `make db-test-roundtrip` khi triển khai `00011`).
- **Quy tắc quyền 2 pool (`reg_auth` vs `reg_app` vs `PUBLIC`)**:
  - `PUBLIC`: `0` quyền `EXECUTE` trên toàn bộ hàm `api.*` và `audit.record_academic_change`.
  - `reg_auth`: giữ nguyên đúng 2 hàm `api.login_material` và `api.open_session` (bị từ chối `42501` với `api.me` và cả 19 hàm học vụ mới).
  - `reg_app`: giữ nguyên 16 hàm cũ (gồm `api.me` được thay thế tại chỗ) và chỉ cấp thêm `EXECUTE` cho đúng **19 hàm học vụ mới** (tổng `35` hàm; bị từ chối `42501` với 2 hàm đăng nhập). Không cấp quyền truy cập bảng trực tiếp cho hai role runtime.
- **Quy tắc `sqlc` + `DBTX`**: khai báo `00_api_contract.sql` chỉ để sinh code (`sqlc`), tuyệt đối không chạy lên PostgreSQL thật. 12 hàm ghi trả `bigint`/`void` đi qua `database.Querier` (`db/queries/academic.sql`, nâng tổng `sqlc` contract từ `9` lên `21`); 7 hàm đọc `RETURNS TABLE(...)` gọi qua `database.DBTX` trong `internal/dao/academic_dao.go` (nâng tổng DBTX từ `9` lên `16`). Cập nhật `TestAPIContractMatchesMigrations` khớp đủ `37` hàm `api.*` (`18 + 19 = 37`, vì `api.me` thay thế tại chỗ).
- **Chặn retry trên thao tác ghi**: `httpx.RetryOnSerializationConflict` (`40001`, tối đa 3 lượt) chỉ áp dụng cho 7 hàm đọc; **tuyệt đối không** retry 12 hàm ghi học vụ hoặc `request_section`/`cancel_enrollment`.
- **An toàn JSON & proxy**: mọi body JSON đi qua `httpx.DecodeStrictJSON` (giới hạn `8192` bytes, `DisallowUnknownFields`, một JSON object duy nhất). Không dùng `Bind*`/`ShouldBindJSON`. Không truyền `*gin.Context` xuống dưới handler.
- **Bảo mật BFF**: `web/src/lib/api/bff-allowlist.ts` giữ nguyên 9 mẫu đường dẫn sinh viên (`9` cặp `(method, path)`) và bổ sung tường minh **13 mẫu đường dẫn** cho `/api/v1/admin/academic/*` tương ứng **19 cặp `(method, path)`** (`7 GET`, `6 POST`, `6 PUT`) — tổng **22 mẫu đường dẫn / 28 cặp `(method, path)`**. Mọi ID số nguyên dương được kiểm tra bằng `POSITIVE_INT_PATTERN`. Query param ngoài danh sách cho phép trên `GET` bị **loại bỏ trước khi chuyển tiếp** (khớp hành vi `buildFilteredQuery` hiện có), còn trường JSON lạ trong body tiếp tục trả `400`. Mọi kiểm tra quyền thật sự vẫn do PostgreSQL `iam.require_actor` thực thi.
- **Không phụ thuộc tài nguyên mạng ngoài**: tiếp tục dùng CSS font stack `"Open Sans"` sẵn có trong `web/src/app/globals.css`, không thêm `next/font/google`.

## 4. Các phương án đã cân nhắc (Approaches)

| Phương án | Tóm tắt | Đánh đổi |
|---|---|---|
| **1. Typed `api.*` + helper audit tường minh + `internal/academic` + mở rộng BFF allowlist *(Đã chọn)*** | 19 hàm `api.*` định kiểu riêng cho từng danh mục/audit; ghi `audit.academic_changes` qua helper `audit.record_academic_change(...)` nhận `actor_id` tường minh; `internal/dao/academic_dao.go` + feature package `internal/academic` theo khuôn `internal/admin`; mở rộng `bff-allowlist.ts`. | Nhiều hàm SQL và DTO Go hơn, nhưng kiểm tra chặt được bằng `DecodeStrictJSON`, `sqlc` và `TestAPIContractMatchesMigrations`; giữ `internal/handler` và `internal/service` gọn khi M2.4–M3 tới. |
| **2. Giống Phương án 1 về DB/BFF nhưng dồn toàn bộ Go vào lớp ngang `internal/{entity,dao,service,handler}`** | Giữ duy nhất một kiểu tổ chức package như `scheduling` / `registration`. | Đồng nhất ban đầu, nhưng `internal/handler` và `internal/service` sẽ phình nhanh khi thêm catalog, lịch và chính sách ở M2.4–M3. |
| **3. Hàm `api.*` đa hình (`entity_type` + `jsonb`) + trigger audit đọc `current_setting`** | Gom còn 3–4 hàm `api.*` và 3–4 route `/admin/academic/:entity`. | Ít mã lặp ban đầu, nhưng mất kiểm tra kiểu chặt ở chữ ký SQL/`TestAPIContractMatchesMigrations`; validation từng bảng dồn vào `CASE WHEN` JSON; `DecodeStrictJSON` khó chặn field thừa theo từng loại; `current_setting` tạo trạng thái ngầm dễ bị bỏ sót. |

*Ghi chú: Hướng gọi thẳng Go API từ trình duyệt qua CORS hoặc ghi audit ở tầng Go sau khi DB commit đã bị loại từ đầu vì phá ranh giới cookie `HttpOnly` và mất tính nguyên tử với giao dịch DB.*

**Lý do chọn Phương án 1:** khớp chặt nhất với nguyên tắc bảo mật và kiểm thử tự động của repository (`DecodeStrictJSON`, `TestAPIContractMatchesMigrations`, audit nguyên tử không trạng thái ngầm) đồng thời tái sử dụng đúng khuôn mẫu [internal/admin/](../../../internal/admin/handler.go).

---

## 5. Thiết kế chi tiết

### 5.1. Cơ sở dữ liệu (`db/migrations/00011_academic_management.sql`)

#### A. Bổ sung `is_active` và unique index chuẩn hóa
- `ALTER TABLE` thêm `is_active boolean NOT NULL DEFAULT true` cho 6 bảng: `academic.faculties`, `academic.majors`, `academic.specializations`, `academic.cohorts`, `academic.students`, `academic.lecturers`.
- Giữ nguyên các constraint `UNIQUE` gốc từ `00001_academic.sql` và bổ sung unique index không phân biệt hoa/thường sau khi `btrim`:
  - `faculties_code_normalized` on `academic.faculties (lower(btrim(code)))`
  - `majors_code_normalized` on `academic.majors (lower(btrim(code)))`
  - `specializations_major_code_normalized` on `academic.specializations (major_id, lower(btrim(code)))`
  - `cohorts_code_normalized` on `academic.cohorts (lower(btrim(code)))`
  - `students_code_normalized` on `academic.students (lower(btrim(student_code)))`
  - `lecturers_code_normalized` on `academic.lecturers (lower(btrim(lecturer_code)))`
- Bổ sung index hỗ trợ lọc danh sách nếu cần (tối ưu khi bảng lớn): `specializations(major_id, is_active)`, `students(is_active, id)`, `lecturers(is_active, id)`, `majors(is_active, id)`, `faculties(is_active, id)`, `cohorts(is_active, id)` *(mặc định builder chọn bộ index gọn nhất phù hợp query plan)*.
- **Kiểm tra dữ liệu cũ trước khi tạo 6 index chuẩn hóa:** dữ liệu hợp lệ ở `00010` có thể chứa hai mã chỉ khác hoa/thường hoặc khoảng trắng và gây lỗi `23505` khi tạo unique index. Quy trình nâng cấp (`docs/runbook.md`) phải chạy truy vấn phát hiện trùng theo `lower(btrim(<code>))` (riêng `specializations` nhóm thêm `major_id`) và xuất ID trùng để cán bộ xử lý thủ công — không tự gộp hồ sơ.

#### B. Phân quyền RBAC mới
- Thêm 2 quyền vào `iam.permissions`:
  - `'academic.read'` — Xem danh mục học vụ và lịch sử thay đổi
  - `'academic.manage'` — Tạo, sửa và bật/tắt trạng thái danh mục học vụ
- Cấp cả 2 quyền vào `iam.role_permissions` cho `'registrar'` và `'admin'` (`ON CONFLICT DO NOTHING`).
- Giữ nguyên vai trò `student` (không có quyền `academic.*`), giữ nguyên `users.manage` (chỉ `admin`), `section.review`/`section.cancel` (chỉ `registrar`).

#### C. Bảng lịch sử thay đổi `audit.academic_changes` & helper
```sql
CREATE TABLE audit.academic_changes (
    id             bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    entity_type    text NOT NULL CHECK (entity_type IN ('faculty', 'major', 'specialization', 'cohort', 'student', 'lecturer')),
    entity_id      bigint NOT NULL,
    action         text NOT NULL CHECK (action IN ('create', 'update', 'activate', 'deactivate')),
    actor_user_id  bigint NOT NULL REFERENCES iam.users(id),
    old_data       jsonb,
    new_data       jsonb NOT NULL,
    changed_at     timestamptz NOT NULL DEFAULT clock_timestamp(),
    CHECK ((action = 'create') = (old_data IS NULL))
);
CREATE INDEX academic_changes_by_entity ON audit.academic_changes (entity_type, entity_id, id DESC);
CREATE INDEX academic_changes_by_time ON audit.academic_changes (changed_at DESC, id DESC);
```
- Hàm nội bộ `audit.record_academic_change(p_entity_type text, p_entity_id bigint, p_actor_user_id bigint, p_old_data jsonb, p_new_data jsonb) RETURNS void` (revoked from `PUBLIC`):
  - Nếu `p_old_data IS NULL`: ghi `action = 'create'`.
  - Nếu `p_old_data IS NOT DISTINCT FROM p_new_data`: bỏ qua (không ghi log rỗng cho update no-op).
  - Nếu `(p_old_data->>'is_active')::boolean IS DISTINCT FROM (p_new_data->>'is_active')::boolean`: ghi `action = 'activate'` khi `new = true`, `'deactivate'` khi `new = false` (vẫn lưu đầy đủ snapshot các cột khác trong `old_data`/`new_data`).
  - Ngược lại: ghi `action = 'update'`.
- `old_data`/`new_data` lưu đúng các cột gốc của bản ghi (ví dụ sinh viên: `id`, `student_code`, `full_name`, `cohort_id`, `major_id`, `specialization_id`, `is_active`), không nhúng tên bảng cha để snapshot bất biến khi cha đổi tên sau này.

#### D. Mã lỗi nghiệp vụ mới (`P1025`–`P1029`)
Các mã hiện có dừng ở `P1024` ([00010](../../../db/migrations/00010_idempotency_payload_and_rejected_outcomes.sql)). M2.1 bổ sung:

| Mã | HTTP | Ý nghĩa |
|---|---|---|
| `P1025` | `409` | Hồ sơ sinh viên đã ngừng sử dụng, không thể đăng ký, đổi hoặc hủy học phần |
| `P1026` | `409` | Mã danh mục đã tồn tại (trùng sau khi bỏ khoảng trắng đầu/cuối và không phân biệt hoa/thường) |
| `P1027` | `409` | Bản ghi cha đang ngừng sử dụng, không thể tạo mới hoặc gán vào bản ghi này |
| `P1028` | `409` | Không thể ngừng sử dụng khi vẫn còn bản ghi con đang hoạt động |
| `P1029` | `409` | Chuyên ngành đã chọn không thuộc ngành đã chọn |

Lỗi còn lại:
- `P0002` (không tìm thấy bản ghi cần cập nhật hoặc không tìm thấy bản ghi cha) → DAO map sang `httpx.ErrNotFound` (`404`).
- `23503` (fallback FK) → `httpx.ErrNotFound` (`404`).
- `23505` (fallback unique) → `P1026` hoặc `httpx.ErrConflict` (`409`).
- `22004` / `23514` (chuỗi rỗng sau `btrim`, `admission_year <= 0`, `is_active IS NULL`) → `httpx.ErrInvalidRequest` (`400`).

*(Quyết định thiết kế của mình: trả `404` khi `id` cha/đích không tồn tại, trả `409 P1029` khi cả `major_id` lẫn `specialization_id` đều tồn tại nhưng chuyên ngành không thuộc ngành đó — rõ ràng hơn `23503` chung chung.)*

#### E. Bảo vệ `students.is_active` trong luồng đăng ký học phần
- Trong `registration.decide_section` (cập nhật bằng `CREATE OR REPLACE FUNCTION` trong `00011`, giữ nguyên hoàn toàn chữ ký và mọi quy tắc/khóa còn lại từ `00004`):
  - Thay `PERFORM id FROM academic.students WHERE id=p_student FOR UPDATE;` bằng:
    ```sql
    SELECT is_active INTO v_student_active FROM academic.students WHERE id = p_student FOR UPDATE;
    IF NOT FOUND THEN
        RAISE EXCEPTION 'Không tìm thấy sinh viên' USING ERRCODE = 'P1023';
    END IF;
    IF NOT v_student_active THEN
        RAISE EXCEPTION 'Hồ sơ sinh viên đã ngừng sử dụng, không thể đăng ký hoặc đổi lớp' USING ERRCODE = 'P1025';
    END IF;
    ```
  - Vì `decide_section` chạy bên trong `BEGIN ... EXCEPTION WHEN OTHERS` của `registration.request_section` (bắt `P1___`), lỗi `P1025` tự động sinh biên nhận (`accepted = false`, `result_code = 'P1025'`) và được `api.request_section` lưu vào `audit.client_request_outcomes` khi có `request_id`.
- Trong `registration.cancel_enrollment` (`CREATE OR REPLACE FUNCTION` trong `00011`):
  - Kiểm tra `is_active` ngay sau `SELECT is_active INTO v_student_active FROM academic.students WHERE id = p_student FOR UPDATE;`: nếu `NOT FOUND` → `P1023`; nếu `NOT v_student_active` → `P1025`.
  - Lỗi `P1025` tự động được `api.cancel_enrollment` (từ `00010`) lưu vào `audit.client_request_outcomes` với `status = 'rejected'`, `http_status = 409`, `result_code = 'P1025'` khi có `request_id`.
- **Không sửa** `registration.cancel_underfilled_section`: trường hủy lớp thiếu sĩ số vẫn giải phóng chỗ bình thường kể cả khi sinh viên đã ngừng hoạt động.
- **Không sửa** `iam.users.is_active` hay `iam.bump_auth_version`: tài khoản đăng nhập độc lập với `academic.students.is_active` (sinh viên ngừng học vẫn xem được lịch sử nếu tài khoản chưa khóa).
- **Cập nhật `api.me(bytea)` trong `00011`**: `DROP FUNCTION api.me(bytea);` rồi tạo lại bổ sung cột cuối `student_is_active boolean` (`st.is_active`, `NULL` khi `u.student_id IS NULL`), giữ nguyên `SECURITY DEFINER`, `search_path = pg_catalog, pg_temp`, `REVOKE ... FROM PUBLIC`, `GRANT ... TO reg_app` (giữ `reg_auth` không có quyền gọi). *(Không cần sửa `auth_version` vì `api.me` đọc trực tiếp từ `academic.students`.)*
- **Hoàn tác (`-- +goose Down`) và phục hồi dữ liệu**: `Down` xóa liên kết `iam.role_permissions` của `'academic.read'`/`'academic.manage'` trước khi xóa khỏi `iam.permissions`, xóa các hàm/bảng/index/cột mới, rồi khôi phục nguyên văn `registration.decide_section`, `registration.cancel_enrollment` từ `00004` và `api.me(bytea)` từ `00007` (kèm `REVOKE ... FROM PUBLIC`, `GRANT ... TO reg_app`). Lưu ý: `Down` làm mất cột `is_active` và bảng `audit.academic_changes`; chạy lại `Up` sẽ đặt mặc định `is_active = true` cho toàn bộ hồ sơ nên môi trường thật bắt buộc sao lưu trước khi nâng cấp/hoàn tác (ghi rõ trong `docs/runbook.md`).

#### F. Thứ tự khóa chống deadlock và thời điểm đọc ở `READ COMMITTED` khi ghi `academic.*`
Mọi hàm tạo/cập nhật tuân theo thứ tự khóa từ trên xuống, chỉ `FOR SHARE` trên bản ghi cha khi kiểm tra `is_active` và `FOR UPDATE` trên bản ghi đang sửa/tắt:
1. `academic.faculties`
2. `academic.majors`
3. `academic.specializations`
4. `academic.cohorts`
5. `academic.students` / `academic.lecturers`

**Quy tắc bắt buộc dưới `READ COMMITTED` (trong hàm ghi `VOLATILE`):**
- **Tách câu khóa khỏi câu kiểm tra bản ghi con:** khi tắt bản ghi cha (`is_active: true -> false`), phải chạy `SELECT f.* INTO v_old FROM academic.<parent> AS f WHERE f.id = p_id FOR UPDATE OF f;` trước, sau đó mới chạy **một câu SQL `IF EXISTS (...)` riêng biệt** ở statement kế tiếp để kiểm tra con đang `is_active = true` (`P1028`). **Tuyệt đối không** gộp `EXISTS(...)` và `FOR UPDATE` vào cùng một câu lệnh hoặc cùng CTE vì snapshot của câu gộp không thấy bản ghi con do giao dịch giữ `FOR SHARE` vừa commit.
- Với tạo mới, đổi cha, hoặc kích hoạt lại (`false -> true`): khóa các cha đích `FOR SHARE` theo đúng thứ tự trên và kiểm tra `is_active` ngay trên dòng đã khóa (`P0002` nếu không tồn tại, `P1027` nếu `false`).
- Với cập nhật: lấy dữ liệu cũ (`v_old`) từ chính dòng đích đã khóa `FOR UPDATE` để so sánh thay đổi và ghi `audit.record_academic_change`.
- *(Quyết định của mình: nếu một bản ghi con đang `is_active = true` đã nằm sẵn dưới cha bị tắt vì dữ liệu cũ/thủ công thì chỉ kiểm tra `P1027` khi tạo mới, đổi cha, hoặc kích hoạt lại từ `false` → `true`; cho phép sửa tên/mã an toàn. Với `specializations`, `major_id` cố định sau khi tạo nên khi sửa chỉ khóa `majors FOR SHARE` nếu kích hoạt lại từ `false` → `true`.)*
- Khi cập nhật một bản ghi từ `is_active = true` → `false`, câu kiểm tra con riêng biệt áp dụng cho:
  - `faculty`: `majors` và `lecturers`.
  - `major`: `specializations` và `students`.
  - `specialization`: `students`.
  - `cohort`: `students`.
  - `student` / `lecturer`: không có bản ghi con chặn (sinh viên vẫn có thể ngừng sử dụng khi đang có đăng ký cũ).
- Khi tuân thủ đầy đủ cả thứ tự khóa lẫn quy tắc tách 2 câu lệnh ở trên, `FOR SHARE` (tạo/bật lại/đổi cha) xung đột với `FOR UPDATE` (tắt cha) sẽ khiến bên sau luôn nhìn thấy trạng thái đã commit của bên trước (`P1028` nếu con thắng trước, `P1027` nếu cha tắt trước). Và vì luồng đăng ký chỉ khóa `academic.students` (không bao giờ khóa `faculties`/`majors`/`specializations`/`cohorts`), không có chu trình deadlock giữa quản trị học vụ và đăng ký nóng.

#### G. 19 hàm `api.*` (`SECURITY DEFINER`, `search_path = pg_catalog, pg_temp`, `REVOKE ... FROM PUBLIC`, `GRANT ... TO reg_app`)

**7 hàm đọc (`academic.read`, `STABLE`, phân trang trước khi đếm con / join `iam.users`):**
1. `api.academic_faculties(p_digest bytea, p_query text, p_is_active boolean, p_limit integer, p_offset integer)`
   → `(id, code, name, is_active, active_major_count, active_lecturer_count, total_count)`
2. `api.academic_majors(p_digest bytea, p_faculty_id bigint, p_query text, p_is_active boolean, p_limit integer, p_offset integer)`
   → `(id, faculty_id, faculty_code, faculty_name, code, name, is_active, active_specialization_count, active_student_count, total_count)`
3. `api.academic_specializations(p_digest bytea, p_major_id bigint, p_query text, p_is_active boolean, p_limit integer, p_offset integer)`
   → `(id, major_id, major_code, major_name, faculty_id, code, name, is_active, active_student_count, total_count)`
4. `api.academic_cohorts(p_digest bytea, p_query text, p_is_active boolean, p_limit integer, p_offset integer)`
   → `(id, code, admission_year, is_active, active_student_count, total_count)`
5. `api.academic_students(p_digest bytea, p_cohort_id bigint, p_major_id bigint, p_specialization_id bigint, p_query text, p_is_active boolean, p_limit integer, p_offset integer)`
   → `(id, student_code, full_name, cohort_id, cohort_code, major_id, major_code, major_name, specialization_id, specialization_code, specialization_name, is_active, has_account, linked_username, linked_user_is_active, total_count)`
6. `api.academic_lecturers(p_digest bytea, p_faculty_id bigint, p_query text, p_is_active boolean, p_limit integer, p_offset integer)`
   → `(id, lecturer_code, full_name, faculty_id, faculty_code, faculty_name, is_active, has_account, linked_username, linked_user_is_active, total_count)`
7. `api.academic_audit_logs(p_digest bytea, p_entity_type text, p_entity_id bigint, p_action text, p_limit integer, p_offset integer)`
   → `(id, entity_type, entity_id, entity_code, entity_name, action, actor_user_id, actor_username, old_data jsonb, new_data jsonb, old_labels jsonb, new_labels jsonb, changed_at timestamptz, total_count)`

*Quy ước đọc:*
- Kiểu cột chuẩn: `bigint` cho các cột ID và `active_*_count`/`total_count` (`count(*)`), `smallint` cho `admission_year`, `timestamptz` cho `changed_at`, `boolean` cho `is_active`/`has_account`/`linked_user_is_active`, `text` cho mã/tên/`actor_username`, `jsonb` cho `old_data`/`new_data`/`old_labels`/`new_labels`.
- Thứ tự phân trang ổn định (có `id` làm khóa phụ): `faculties`/`majors`/`specializations`/`cohorts` sắp xếp `code ASC, id ASC`; `students` theo `student_code ASC, id ASC`; `lecturers` theo `lecturer_code ASC, id ASC`; `academic_audit_logs` theo `id DESC` (mới nhất trước).
- `p_query` cắt khoảng trắng và escape `\`, `%`, `_` cho `ILIKE` giống `api.offerings`; `p_limit` kẹp `[1, 100]` (mặc định `20`), `p_offset >= 0`; đếm bản ghi con và join `iam.users` thực hiện trong `LEFT JOIN paged p ON true` sau `LIMIT`/`OFFSET` (giống mẫu `00009`). Khi trang rỗng, các cột thuộc dòng dữ liệu đều có thể `NULL` (trừ `total_count`): DAO phải scan bằng con trỏ/nullable, bỏ qua dòng có `id IS NULL`, và trả `{"items":[],"page":...,"page_size":...,"total":...}`.
- *(Quyết định của mình — `has_account` & `linked_user_is_active`):* vì `iam.users.student_id`/`lecturer_id` là `UNIQUE` không phụ thuộc `iam.users.is_active`, `has_account` phản ánh **mọi** dòng liên kết tồn tại trong `iam.users` (kể cả đã khóa), và `linked_user_is_active` (`boolean`, `NULL` khi chưa liên kết) giúp giao diện phân biệt rõ `Đã liên kết`, `Đã liên kết (đã khóa)` và `Chưa có tài khoản`.
- *(Quyết định của mình — nhãn hiển thị audit):* `audit.academic_changes` chỉ lưu ID gốc trong `old_data`/`new_data` để snapshot bất biến; `api.academic_audit_logs` (chỉ trên 20 dòng sau phân trang) tự join trả thêm `entity_code`, `entity_name` cùng `old_labels`/`new_labels` (`jsonb` chứa nhãn đọc được hiện tại của `faculty_id`, `major_id`, `specialization_id`, `cohort_id`, ví dụ `{"major":"KTPM — Kỹ thuật phần mềm"}`) để bảng và ngăn diff hiển thị thân thiện kể cả khi vượt 100 bản ghi cha. Vì nhãn được giải mã lúc đọc nên UI ghi chú rõ đây là **tên hiện tại** của đơn vị cha/bản ghi. `p_entity_type`/`p_action` sai giá trị cho trước trả `22004`.

**12 hàm ghi (`academic.manage`, `sqlc`-generated, không retry `40001`):**
8. `api.create_faculty(p_digest bytea, p_code text, p_name text) RETURNS bigint`
9. `api.update_faculty(p_digest bytea, p_id bigint, p_code text, p_name text, p_is_active boolean) RETURNS void`
10. `api.create_major(p_digest bytea, p_faculty_id bigint, p_code text, p_name text) RETURNS bigint`
11. `api.update_major(p_digest bytea, p_id bigint, p_faculty_id bigint, p_code text, p_name text, p_is_active boolean) RETURNS void`
12. `api.create_specialization(p_digest bytea, p_major_id bigint, p_code text, p_name text) RETURNS bigint`
13. `api.update_specialization(p_digest bytea, p_id bigint, p_code text, p_name text, p_is_active boolean) RETURNS void` *(khóa cố định `major_id` sau khi tạo)*
14. `api.create_cohort(p_digest bytea, p_code text, p_admission_year smallint) RETURNS bigint`
15. `api.update_cohort(p_digest bytea, p_id bigint, p_code text, p_admission_year smallint, p_is_active boolean) RETURNS void`
16. `api.create_student(p_digest bytea, p_student_code text, p_full_name text, p_cohort_id bigint, p_major_id bigint, p_specialization_id bigint) RETURNS bigint`
17. `api.update_student(p_digest bytea, p_id bigint, p_student_code text, p_full_name text, p_cohort_id bigint, p_major_id bigint, p_specialization_id bigint, p_is_active boolean) RETURNS void`
18. `api.create_lecturer(p_digest bytea, p_lecturer_code text, p_full_name text, p_faculty_id bigint) RETURNS bigint`
19. `api.update_lecturer(p_digest bytea, p_id bigint, p_lecturer_code text, p_full_name text, p_faculty_id bigint, p_is_active boolean) RETURNS void`

*Quy ước ghi:* Mọi hàm tự `btrim` chuỗi mã/tên, kiểm tra không rỗng (`22004`), kiểm tra `p_is_active IS NOT NULL` (`22004`), `p_admission_year > 0` (`22004`), bắt `unique_violation` để raise `P1026`, kiểm tra tồn tại chuyên ngành thuộc đúng ngành (`P1029`), gọi `audit.record_academic_change(...)` với `actor.actor_id` tường minh trước khi trả về.

---

### 5.2. Go Backend

#### Package layout (theo mẫu `internal/admin`)
- `internal/entity/academic.go`: distinct IDs (`FacultyID`, `MajorID`, `SpecializationID`, `CohortID`, `LecturerID`; tái sử dụng `StudentID`, `UserID` có sẵn), struct domain/filter/page result cho 6 danh mục và `AcademicAuditEntry` (`EntityType`, `Action`, `OldData`/`NewData` kiểu `json.RawMessage`).
- `db/queries/academic.sql` + `db/sqlc/00_api_contract.sql`: khai báo 12 hàm ghi `sqlc` và chạy `make sqlc`.
- `internal/dao/academic_dao.go`: `AcademicDAO` giữ `queries database.Querier` và `db database.DBTX`.
  - 7 phương thức đọc bọc `httpx.RetryOnSerializationConflict`.
  - 12 phương thức ghi gọi thẳng `d.queries.*`, **không** retry `40001`, map `P0002`/`23503` → `httpx.ErrNotFound`, `23505` → `httpx.ErrConflict` (fallback), `23514` → `httpx.ErrInvalidRequest`, giữ nguyên `P1025`–`P1029`, `42501`, `28000`, `40001` cho `httpx.WriteError`.
- `internal/academic/service.go`: interface `Store` phía consumer, kiểm tra validation đầu vào (`id > 0`, `btrim` không rỗng, `q` max 100 runes, `page >= 1`, `page_size` trong `[1, 100]`, `(page-1)*page_size <= math.MaxInt32`, `admission_year` trong `[1, 32767]`, `entity_type`/`action` allowlist).
- `internal/academic/handler.go`: DTOs unexported, `DecodeStrictJSON`, `ParsePositiveID`, `RegisterRoutes(authed *gin.RouterGroup, h *Handler)`.
- `internal/router/router.go` & `internal/server/`: nối `Academic *academic.Handler` vào `router.Deps` và `server.NewHandler`.
- Cập nhật `api.me` ở lớp hiện có: thêm `StudentIsActive *bool` vào `entity.ActorProfile`, cập nhật `IAMDAO.Me` (`internal/dao/iam_dao.go`) scan thêm cột thứ 10 (`student_is_active`), và cập nhật JSON response `GET /api/v1/me` (`internal/handler/iam.go`) trả `"student_is_active": true|false|null`.

#### Hợp đồng HTTP (`/api/v1/admin/academic/*`, tất cả sau `middleware.BearerAuth()`)

| Method & Path | Query / Request JSON (strict) | Response |
|---|---|---|
| `GET /faculties` | `q`, `is_active` (`true`/`false`), `page`, `page_size` | `200 {"items":[...],"page","page_size","total"}` |
| `POST /faculties` | `{"code","name"}` | `201 {"id": <int64>}` |
| `PUT /faculties/:id` | `{"code","name","is_active": <bool>}` | `204` |
| `GET /majors` | `faculty_id`, `q`, `is_active`, `page`, `page_size` | `200 {"items":[...],"page","page_size","total"}` |
| `POST /majors` | `{"faculty_id","code","name"}` | `201 {"id": <int64>}` |
| `PUT /majors/:id` | `{"faculty_id","code","name","is_active"}` | `204` |
| `GET /specializations` | `major_id`, `q`, `is_active`, `page`, `page_size` | `200 {"items":[...],"page","page_size","total"}` |
| `POST /specializations` | `{"major_id","code","name"}` | `201 {"id": <int64>}` |
| `PUT /specializations/:id` | `{"code","name","is_active"}` *(không nhận `major_id` — cố định sau khi tạo)* | `204` |
| `GET /cohorts` | `q`, `is_active`, `page`, `page_size` | `200 {"items":[...],"page","page_size","total"}` |
| `POST /cohorts` | `{"code","admission_year": <int16>}` | `201 {"id": <int64>}` |
| `PUT /cohorts/:id` | `{"code","admission_year","is_active"}` | `204` |
| `GET /students` | `cohort_id`, `major_id`, `specialization_id`, `q`, `is_active`, `page`, `page_size` | `200 {"items":[...],"page","page_size","total"}` |
| `POST /students` | `{"student_code","full_name","cohort_id","major_id","specialization_id"?: <int64\|null>}` *(thiếu hoặc `null` đều là chưa chọn chuyên ngành)* | `201 {"id": <int64>}` |
| `PUT /students/:id` | `{"student_code","full_name","cohort_id","major_id","specialization_id": <int64\|null>,"is_active"}` *(bắt buộc có key `specialization_id`; thiếu trả `400`, gửi `null` để chủ động xóa)* | `204` |
| `GET /lecturers` | `faculty_id`, `q`, `is_active`, `page`, `page_size` | `200 {"items":[...],"page","page_size","total"}` |
| `POST /lecturers` | `{"lecturer_code","full_name","faculty_id"}` | `201 {"id": <int64>}` |
| `PUT /lecturers/:id` | `{"lecturer_code","full_name","faculty_id","is_active"}` | `204` |
| `GET /audit-logs` | `entity_type`, `entity_id`, `action`, `page`, `page_size` | `200 {"items":[...],"page","page_size","total"}` |

*Quyết định đã chốt:* dùng `PUT` toàn phần thay vì `PATCH` để loại bỏ sự mơ hồ giữa "bỏ qua trường" và "gửi `specialization_id: null` để xóa chuyên ngành", đồng thời khớp convention `PUT` hiện có của `/api/v1/admin/users/*`. Với `PUT /students/:id`, DTO phải theo dõi sự hiện diện của key `specialization_id` (`json.RawMessage` hoặc kiểu `{Present, Value}`), từ chối `400 invalid_request` khi thiếu trường (không dùng `*int64` thông thường vì Go sẽ đồng nhất thiếu key với `null`); cả hai query `sqlc` dùng `sqlc.narg(specialization_id)::bigint` theo mẫu `db/queries/api.sql`. Với `is_active`, dùng `*bool` ở DTO để bắt buộc client gửi tường minh khi `PUT` (`nil` → `400`), mặc định `true` khi `POST`. M2.1 chấp nhận `last-write-wins` cho ghi đồng thời trên `PUT` (chưa thêm cột `version` optimistic locking).

*Chính sách đổi ngành / khóa khi sinh viên đang giữ lớp (giữ nguyên hành vi hiện có của engine `00002`/`00004`):* đổi `major_id` hoặc `cohort_id` có thể làm thay đổi trần tín chỉ học kỳ `policy.credit_limit(s, t)` (ví dụ sinh viên đang giữ `21/21` đổi sang ngành trần `18` thành `21/18`). Các lớp đã đăng ký **vẫn được giữ nguyên** (không tự hủy chỗ); đăng ký môn mới bị xét lại theo trần mới (`P1009`) và `is_free_elective` mới, còn đổi lớp hợp lệ giữ nguyên cờ `is_free_elective` ban đầu của bản ghi đăng ký.

---

### 5.3. Next.js BFF & Giao diện quản trị (`web/`)

#### BFF Allowlist (`web/src/lib/api/bff-allowlist.ts`)
- Giữ nguyên 9 mẫu đường dẫn sinh viên (`9` cặp `(method, path)`).
- Thêm **13 mẫu đường dẫn** tường minh cho `/api/v1/admin/academic/*` tương ứng **19 cặp `(method, path)`** (`7 GET`, `6 POST`, `6 PUT`; tổng **22 mẫu đường dẫn / 28 cặp `(method, path)`**):
  - `GET`/`POST` `admin/academic/faculties` (query `GET`: `q`, `is_active`, `page`, `page_size`) & `PUT` `admin/academic/faculties/:id`
  - `GET`/`POST` `admin/academic/majors` (query `GET`: `faculty_id`, `q`, `is_active`, `page`, `page_size`) & `PUT` `admin/academic/majors/:id`
  - `GET`/`POST` `admin/academic/specializations` (query `GET`: `major_id`, `q`, `is_active`, `page`, `page_size`) & `PUT` `admin/academic/specializations/:id`
  - `GET`/`POST` `admin/academic/cohorts` (query `GET`: `q`, `is_active`, `page`, `page_size`) & `PUT` `admin/academic/cohorts/:id`
  - `GET`/`POST` `admin/academic/students` (query `GET`: `cohort_id`, `major_id`, `specialization_id`, `q`, `is_active`, `page`, `page_size`) & `PUT` `admin/academic/students/:id`
  - `GET`/`POST` `admin/academic/lecturers` (query `GET`: `faculty_id`, `q`, `is_active`, `page`, `page_size`) & `PUT` `admin/academic/lecturers/:id`
  - `GET` `admin/academic/audit-logs` (query `GET`: `entity_type`, `entity_id`, `action`, `page`, `page_size`)
- Giữ nguyên toàn bộ kiểm tra CSRF (`X-CSRF-Protection: 1`, `Origin`/`Referer`, `Sec-Fetch-Site`), giới hạn `8192` bytes, redaction log, timeout và xóa cookie khi upstream `401`. Query param ngoài danh sách cho phép trên `GET` bị loại bỏ trước khi chuyển tiếp (chỉ chuyển tiếp bộ lọc trên `GET`); trường JSON lạ trong body tiếp tục trả `400`.
- Không tự kiểm tra quyền ở BFF proxy — để Go/PostgreSQL trả `403`.

#### Điều hướng & bảo vệ trang SSR
- Tạo helper SSR `fetchServerMe` đọc `/api/v1/me` (trả `{ status, me }`).
- Quy tắc `resolvePostLoginPath(me)` dựa theo **quyền thực tế** (không suy diễn chỉ từ `student_id`):
  - Vào `/registration` khi `student_id !== null && permissions.includes("enrollment.read")`.
  - Nếu có `permissions.includes("academic.read")` và thiếu điều kiện vào cổng sinh viên (hoặc `student_id === null`), chuyển tới `/admin/academic`.
  - Trường hợp có cả hai quyền (`academic.read` và `student_id !== null && enrollment.read`), `home`/`login` mặc định vào `/registration` và `AppHeader` hiển thị nút chuyển nhanh giữa hai cổng.
- `web/src/app/(admin)/admin/academic/page.tsx`: nếu chưa đăng nhập (`401` hoặc thiếu cookie) → redirect `/login`; nếu không có quyền `academic.read` → redirect `/registration`.
- **Cổng sinh viên (`/registration`)**: cập nhật `web/src/types/api.ts` bổ sung `student_is_active: boolean | null` trên `MeResponse` (và dùng `client.getMe()` trong `LoginForm`/test). Khi `me.student_is_active === false`, `RegistrationWorkspace` hiển thị thông báo rõ ràng rằng hồ sơ sinh viên đã ngừng sử dụng nên không thể đăng ký, đổi hoặc hủy học phần mới, đồng thời vô hiệu hóa các nút thao tác ghi ở `SectionPicker`, `EnrollmentList` và cả nút xác nhận bên trong hộp thoại hủy (`AlertDialog`) đang mở (server vẫn giữ kiểm tra `P1025`).
- **Đồng bộ `me.student_is_active` trên tab đang mở**: bật `refetchOnWindowFocus: true` riêng trên `useMeQuery` + nút làm mới thủ công trên banner hồ sơ bị khóa; khi nhận `P1025` từ biên nhận đăng ký/đổi, lỗi hủy hoặc tra cứu lại `request_id`, invalidate `queryKeys.me` (không khóa cứng theo mã lỗi của UUID cũ vì UUID cũ vẫn phát lại `P1025` sau khi hồ sơ đã được bật lại — quyết định khóa luôn dựa theo `me.student_is_active` mới nhất). Không polling hàng loạt và không gọi thêm `GET /me` trước mỗi lần ghi.
- `AppHeader`: hiển thị link chuyển nhanh tới `Quản trị học vụ` khi có `academic.read`, và tới `Cổng sinh viên` khi có `student_id !== null && permissions.includes("enrollment.read")`.

#### Bố cục giao diện đã chọn (Phương án A — Sidebar trái + Bảng + Ngăn trượt phải)
- Khung chính dùng `AppHeader` (`#032b91`) + thân trang 2 vùng (`#ecf2fb` sidebar trái + nội dung bảng `#f6f8fb` bên phải) + `AppFooter`.
- **Sidebar trái** gồm nhóm `HỌC VỤ` (`Khoa`, `Ngành`, `Chuyên ngành`, `Khóa tuyển sinh`, `Sinh viên`, `Giảng viên`) và mục `Lịch sử thay đổi`. Đồng bộ mục đang chọn, bộ lọc và `page` qua URL query params (`?tab=students&q=&is_active=&major_id=&page=`) để reload hoặc chia sẻ link vẫn giữ đúng ngữ cảnh.
- **Vùng bảng trung tâm**:
  - Thanh tiêu đề hiển thị tên danh mục, tổng số bản ghi và nút `+ Thêm <đối tượng>`.
  - Thanh tìm kiếm debounce `300ms` (giữ hành vi không ghi đè `?page=2` khi mount như `OfferingList`) + bộ lọc `is_active` (`Tất cả` / `Hoạt động` / `Ngừng sử dụng`) + bộ lọc cha tương ứng (`Khoa` cho ngành/giảng viên; `Ngành` cho chuyên ngành; `Khóa`, `Ngành`, `Chuyên ngành` phụ thuộc nhau cho sinh viên).
  - Bảng dữ liệu hiển thị mã, tên, đơn vị trực thuộc, số lượng bản ghi con đang hoạt động (cho `khoa`/`ngành`/`chuyên ngành`/`khóa`), huy hiệu trạng thái tài khoản (`Đã liên kết: <username>` / `Đã liên kết (đã khóa): <username>` / `Chưa có tài khoản` cho `sinh viên`/`giảng viên`), huy hiệu `Hoạt động` / `Ngừng sử dụng`, và phân trang `20` dòng/trang.
- **Ngăn trượt phải (Create / Edit + Audit tab)**:
  - Nhấn `+ Thêm` mở form tạo mới; nhấn vào một dòng mở ngăn phải giữ nguyên bảng nền nhìn thấy được.
  - Có 2 tab khi sửa: **Thông tin** và **Lịch sử** (lọc `GET /audit-logs?entity_type=...&entity_id=...`).
  - Form chuyên ngành: khi sửa bản ghi đã tồn tại, trường `Ngành` hiển thị ở chế độ chỉ đọc (không cho đổi sau khi tạo).
  - Form sinh viên: khi đổi `Ngành`, tự xóa `Chuyên ngành` nếu chuyên ngành hiện tại không thuộc ngành mới; khi đổi `Ngành` hoặc `Khóa tuyển sinh`, hiển thị cảnh báo màu vàng: *"Đổi ngành hoặc khóa tuyển sinh có thể thay đổi hạn mức tín chỉ học kỳ. Khi đổi ngành, các môn đăng ký mới cũng được xét lại theo quy định tín chỉ tự do. Các lớp đã đăng ký vẫn được giữ nguyên."*
  - Nút bật/tắt `is_active` xác nhận qua `AlertDialog` khi **ngừng sử dụng** (với sinh viên, nhắc rõ sinh viên sẽ không thể đăng ký, đổi hoặc hủy học phần mới); nếu DB trả `P1028`, hiển thị rõ thông báo không thể tắt do còn bản ghi con đang hoạt động.
  - Mục **Lịch sử thay đổi** ở sidebar hiển thị bảng tổng hợp (`entity_code — entity_name`, thao tác, người sửa, thời điểm) lọc theo loại danh mục và loại thao tác (`Tạo mới`, `Cập nhật`, `Kích hoạt lại`, `Ngừng sử dụng`), có thể mở ngăn phải xem bảng so sánh từng trường `Giá trị cũ → Giá trị mới` dựa trên `old_labels`/`new_labels` đã giải mã từ DB (không lộ ID nội bộ thô hay JSON thô) kèm ghi chú rõ đây là **tên hiện tại** của bản ghi/đơn vị cha.
  - Sau mỗi mutation thành công, invalidate cả danh sách chính, `audit-logs`, và các danh sách liên đới (số bản ghi con đang hoạt động của cha, tên cha ở bảng con).
- **Quản lý trạng thái**: dùng TanStack Query cho toàn bộ dữ liệu server (`academicKeys` tách riêng) và Zustand/URL state tối giản cho UI drawer; không retry với mutation `POST`/`PUT`.
- **i18n**: tạo namespace mới `academic.json` (song song `web/src/locales/vi/academic.json` và `web/src/locales/en/academic.json`) và bổ sung `P1025`–`P1029` cùng `academic` error message vào `errors.json` cả 2 ngôn ngữ. Đảm bảo từ ngữ tự nhiên cho người dùng cuối, không lộ jargon (`PostgreSQL`, `BFF`, `SQLSTATE`, `JSONB`, `is_active`).

---

## 6. Kiểm thử & cập nhật tài liệu

1. **SQL (`db/tests/03_kiem_thu.sql`)**:
   - Cập nhật block `$domains$` đầu file từ `18` hàm lên `37` hàm, bổ sung `'audit.academic_changes'` (37 bảng) và cập nhật notice `37 bảng, 37 hàm API`.
   - Bổ sung block `$m2_1_academic$` (trước `ROLLBACK` cuối file) kiểm thử RBAC (`student` bị `42501`, `registrar` và `admin` đều dùng được `academic.read`/`academic.manage`), chuẩn hóa trùng mã (`P1026`), `LIKE` literal `%`/`_`/`\`, `BR-ACAD-01` (`P1029`), chặn tạo con/bật lại dưới cha inactive (`P1027`), chặn tắt cha còn con active (`P1028`), `api.update_specialization` không đổi `major_id`, `audit.academic_changes` (create/update/activate/deactivate + bỏ qua no-op + resolved `entity_code`/`old_labels`/`new_labels` cập nhật theo tên hiện tại sau khi đổi tên cha), `has_account`/`linked_user_is_active` với tài khoản bị khóa, `api.me` trả `student_is_active` đúng cho sinh viên active/inactive và `NULL` cho staff, và `students.is_active = false` chặn `request_section`/`cancel_enrollment` (`P1025`) nhưng không chặn `cancel_underfilled`. Chạy `make db-test-reset && make db-test-roundtrip && make test-sql` (gồm cả kiểm tra quyền `api.me` sau `Down` rồi `Up` lại và kiểm tra nâng cấp `00010` có mã trùng hoa/thường trước khi làm sạch).
2. **Go unit & contract/integration tests**:
   - Cập nhật `TestAPIContractMatchesMigrations`: `pg_proc` = `37`, stub `sqlc` = `21` (`9` cũ + `12` mới), DBTX = `16` (`9` cũ + `7` mới), `expectedAllProcs` đủ 37 chữ ký hai chiều và `api.me` 10 cột.
   - Mở rộng `TestStoreIntegration` (`internal/database/pool_integration_test.go`) kiểm tra đúng tập chữ ký của `reg_auth` (`2` hàm), `reg_app` (`35` hàm), `PUBLIC` (`0` hàm gồm cả `audit.record_academic_change`), và cấm truy cập bảng trực tiếp.
   - Cập nhật `internal/handler/iam_test.go` và `internal/server/api_integration_test.go` kiểm tra key `student_is_active` (`true`, `false`, `null`) trên `GET /api/v1/me`.
   - Unit test cho `internal/academic` (`PUT /specializations/:id` từ chối `major_id`, `PUT /students/:id` thiếu `specialization_id` → `400` không đổi DB/không ghi audit, `null` xóa, validation, error mapping, query parsing) và `internal/dao/academic_dao.go` (retry `40001` cho read, không retry write, 7 kiểu trang rỗng & nullable, map `P0002`/`23503`/`23505`).
   - Integration test trên `TEST_DB`: vòng đời CRUD + audit trail (kể cả đổi tên cha) + kiểm thử 2 kết nối đồng thời có đồng bộ `pg_blocking_pids` (`FOR SHARE` vs `FOR UPDATE`: A tạo/bật lại/đổi cha thắng → B `P1028`; B tắt cha thắng → A `P1027`; tắt SV đồng thời với đăng ký/đổi/hủy) + đổi ngành/khóa làm vượt trần tín chỉ (`21/21` → `21/18`, chỗ cũ giữ nguyên, đăng ký mới `P1009`, đổi lớp `00000` giữ `is_free_elective`) + đầy đủ ma trận M1.6 `P1025` (lớp/enrollment hợp lệ, UUID riêng cho register/switch có `turn_no` và cancel không có `turn_no`, HTTP `409` vs status-GET `200` với `http_status: 409`, phát lại UUID thành công trước khi tắt, phát lại UUID `P1025` sau khi bật lại, UUID khác payload `P1024`, `P1020`/`P1018` khi hồ sơ đang tắt, bật lại đăng ký UUID mới, `cancel_underfilled` với SV đã tắt, `0` drift).
3. **Frontend Vitest & Playwright E2E**:
   - Cập nhật `bff.test.ts`, `properties.test.ts` (verify đủ 22 mẫu đường dẫn / 28 cặp `(method, path)` gồm toàn bộ 19 thao tác học vụ mới, method sai, ID sai, thiếu CSRF ở thao tác ghi, bỏ query ngoài danh sách trên `GET`, path traversal) và `i18n.test.ts` (parity `vi`/`en` cho namespace `academic`, thông báo `student_is_active = false` ở `registration.json`, `P1025`–`P1029`).
   - Component/flow test cho Sidebar + Table + Drawer (chuyên ngành chỉ đọc `Ngành` khi sửa, đổi ngành/khóa sinh viên hiện cảnh báo trần tín chỉ + reset chuyên ngành, tắt sinh viên xác nhận `AlertDialog`, hiển thị lỗi `P1026`/`P1027`/`P1028`/`P1029`, hiển thị `Đã liên kết (đã khóa)`, diff audit dùng nhãn hiện tại, invalidate danh sách phụ thuộc) và test `/registration` (`useMeQuery` tải lại khi focus + `P1025` từ receipt/cancel/tra cứu lại, vô hiệu hóa cả nút xác nhận trong `AlertDialog` hủy đang mở, phân quyền redirect cho tài khoản có `academic.read` + `student_id` nhưng thiếu `enrollment.read`).
   - Playwright E2E spec độc lập: dùng `admin` sẵn có (+ `registrar` test nếu kiểm tra), tạo 6 danh mục qua UI, lấy `student_id` từ `201`, dùng Playwright `APIRequestContext` gọi trực tiếp Go (`GO_URL` truyền qua `scripts/run_web_e2e.sh`) `POST /api/v1/admin/users` + `PUT /api/v1/admin/users/:id/roles/student` (không đưa token Go xuống trình duyệt), đăng ký sẵn một lớp dư chỗ từ context sinh viên riêng (không chạm `sv01`/`sv02`), tắt hồ sơ từ context cán bộ và kiểm tra cả tab sinh viên đang mở lẫn sau F5 (`409 P1025` cho register/switch/cancel + `GET /registrations/requests/:requestId`), sau đó bật lại hồ sơ, xác nhận nút dùng lại được, và dọn dữ liệu.
4. **Tier 3, Tier 4 & cập nhật tài liệu**:
   - **Tier 3 (smoke binary):** build `bin/api`, chạy trên DB cô lập, xác nhận `/health` + `/api/v1/health` `200`, route lạ `404` JSON, `SIGTERM` thoát sạch `<= 10s`.
   - **Tier 4 (manual `LOAD_DB` vì M2.1 sửa `decide_section`/`cancel_enrollment`):** `make db-load-reset && make db-load-seed && TEST_BURST=10000 make test-load`, xác nhận `drift=0`, `hot` đúng `120` lượt thành công, theo dõi timeout và `p95`/`p99`.
   - **Tài liệu:** [AGENTS.md](../../../AGENTS.md), [docs/runbook.md](../../runbook.md) (kiểm tra trùng mã trước `00011`, backup/restore khi `Down`, `GO_URL` E2E), [docs/database.md](../../database.md), [docs/api-contracts.md](../../api-contracts.md), [docs/business-rules.md](../../business-rules.md) (`BR-ACAD-02`..`BR-ACAD-05` — chỉ đánh dấu `VERIFIED` sau khi có test chạy thật), [docs/architecture.md](../../architecture.md), [docs/ui.md](../../ui.md), [web/AGENTS.md](../../../web/AGENTS.md), và đánh dấu `[x]` M2.1 trong [roadmap-dang-ky-hoc-phan.md](../../roadmap-dang-ky-hoc-phan.md) sau khi toàn bộ gate pass.

---

## 7. Những phần giao cho người triển khai (What's left to the builder)

- Tên file và cấu trúc component con bên trong `web/src/features/academic/` (giữ theo quy tắc tách component gọn giống `features/registration` và `features/offerings`).
- Chi tiết hiển thị bảng trên màn hình hẹp (mobile/tablet: ẩn bớt cột phụ hoặc cho cuộn ngang, ngăn trượt chuyển sang full-width overlay).
- Bộ selector cha trong form tạo/sửa (`khoa`, `ngành`, `chuyên ngành`, `khóa`) mặc định nạp tối đa `page_size=100` (ưu tiên `is_active=true`, vẫn giữ giá trị cha hiện tại nếu đang sửa bản ghi cũ trỏ vào cha đã tắt). Nếu dữ liệu thật có thể vượt 100 mục, bổ sung nút tải tiếp hoặc ô tìm kiếm gọi máy chủ (`q`, `page`) để không chặn việc gán mới cho mục thứ 101+ mà không đổi contract API.
- Bộ index phụ trên `academic.*` để tối ưu filter/count theo truy vấn thực tế và kế hoạch kiểm thử.
- Không cần đụng vào `cmd/manage seed-dev` ngoài việc đảm bảo dữ liệu seed hiện tại vẫn chạy xanh qua migration `00011` (không trùng mã sau `lower(btrim(code))`).
- Chi tiết nhãn `vi`/`en` trong `academic.json` và diff renderer của `audit.academic_changes` miễn rõ ràng, dễ đối chiếu và không chứa thuật ngữ kỹ thuật.
