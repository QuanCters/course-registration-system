# Roadmap hệ thống đăng ký học phần

**Mục tiêu phát hành đầu tiên** là để phòng đào tạo tự chuẩn bị một học kỳ, sinh viên tự chọn hoặc đổi lớp và trường chốt được danh sách đăng ký. Toàn bộ quy trình thường ngày thực hiện qua giao diện hoặc import có kiểm tra, không cần can thiệp SQL thủ công.

Đây là backlog đề xuất dựa trên báo cáo tích hợp Phase 1. Các ô trống thể hiện việc cần triển khai hoặc xác nhận lại trong repository. Mốc tính theo kết quả nghiệm thu vì chưa có quy mô đội và lịch mở cổng.

## Điểm xuất phát (sau M1 & M1.6)

| Nhóm | Hiện trạng đã xác minh trong repository | Việc tiếp theo (M2–M6) |
|---|---|---|
| Tài khoản | Đăng nhập, đăng xuất, phiên `HttpOnly` cookie, BFF CSRF/allowlist, cấp tài khoản, liên kết sinh viên, gán/thu hồi vai trò | Nhập hàng loạt, đổi/đặt lại mật khẩu, khóa tài khoản |
| Sinh viên | Đầy đủ luồng tra cứu kỳ/đợt/lớp, tìm kiếm phân trang, đăng ký/đổi/hủy, giao diện mới (`#032b91`, bảng lịch các đợt) và phục hồi theo `request_id` ([docs/ui.md](ui.md)) | Thời khóa biểu tuần, bộ lọc chi tiết, xem lịch sử biên nhận rộng |
| Phòng đào tạo | API lớp thiếu sĩ số, xác nhận hủy, rà soát song hành | Cấu hình kỳ, nhập dữ liệu, chốt kỳ và xuất danh sách |
| Nền tảng | 8 schema, migration `00001`–`00010`, 18 hàm `api.*`, 17 endpoint `/api/v1/*` + 2 `/health`, cấu hình timeout env (`23s`/`25s`/`28s`/`32s`/`35s`), Go/SQL test & Playwright E2E | Benchmark burst 10.000–15.000 đồng thời toàn luồng qua BFF trên môi trường triển khai |
| Đối soát | Hàm nội bộ `policy.below_minimum` và `registration.close_enrollment` | Bổ sung quyền, API, giao diện hoặc công cụ nhập theo lô |

**Phạm vi** gồm đăng ký học phần và dữ liệu tối thiểu để xét điều kiện. Điểm chi tiết, học phí, lớp sinh hoạt, chương trình đào tạo riêng và danh sách chờ nằm ngoài phạm vi. Các trạng thái đã học, đã đạt hoặc chưa đạt được nhập từ nguồn đào tạo.

## Mốc 1 · Chạy được một lượt đăng ký từ đầu đến cuối

**Ưu tiên đầu tiên.** Dùng dữ liệu thử trước khi nhập hồ sơ toàn trường. Có thể làm màn hình sinh viên song song với luồng cấp tài khoản và chuẩn bị dữ liệu.

- [x] **M1.1** Khởi tạo quản trị viên đầu tiên, tạo tài khoản và liên kết đúng hồ sơ sinh viên. Tận dụng chức năng gán vai trò hiện có.
- [x] **M1.2** Tạo dữ liệu mẫu tái sử dụng gồm một kỳ đang mở, một ngành, hai sinh viên, một môn có LT–TH và một môn chỉ có lớp chính.
- [x] **M1.3** Bổ sung API tra học kỳ, đợt hiện hành, quyền thao tác và danh sách môn mở theo kỳ. Tìm theo mã hoặc tên, phân trang và trả mã mở môn để gọi API xem tổ hợp.
- [x] **M1.4** Làm giao diện đăng nhập, danh sách môn, chọn tổ hợp, xem kết quả và danh sách đã đăng ký. Tận dụng API đăng ký, đổi và hủy.
- [x] **M1.5** Hiển thị lý do từ chối. Nếu mất phản hồi, tải lại trạng thái trước khi đề nghị thao tác tiếp. Không tự gửi lại yêu cầu đăng ký.

**Nghiệm thu:** Hai sinh viên cùng chọn chỗ cuối. Một người nhận chỗ, người còn lại thấy lý do. Đổi sang nhóm đầy vẫn giữ nguyên đăng ký cũ. Tải lại trang cho kết quả khớp database.

## Mốc 1.6 · Ổn định tải, phục hồi giao dịch và giao diện cổng sinh viên

Hoàn thiện độ tin cậy giao diện và hiệu năng truy vấn sau review M1 trước khi triển khai M2:

- [x] **M1.6.1** Khôi phục CI `docs-check` (xử lý liên kết tới đường dẫn gitignored trong [runbook.md](runbook.md) và [check_docs.py](../scripts/check_docs.py)) và đồng bộ tài liệu.
- [x] **M1.6.2** Tự động mở khóa nút đăng ký theo mốc `opens_at`/`closes_at` không cần F5 và đồng bộ lại khi nhận `P1001`/`P1014` ([options.ts](../web/src/lib/query/options.ts)).
- [x] **M1.6.3** Ghi nhận kết quả theo `request_id` trong PostgreSQL (`00008` & `00010`), thêm `GET /api/v1/registrations/requests/:requestId`, lưu cả từ chối tiền biên nhận (`P1018`/`P1020`) và `cancel`, kiểm tra trùng tham số bằng `IS DISTINCT FROM` (`P1024`), tách `40001` rollback khỏi mất kết nối, và bổ sung nút phụ `Dừng chờ xác nhận` → trạng thái `unresolved`.
- [x] **M1.6.4** Migration `00009_enrollment_index_and_offerings_pagination.sql` tối ưu index `enrollments_student_offering_all` + phân trang trước khi tính sĩ số trong `api.offerings`, kết hợp debounce ô tìm kiếm `300ms` (không ghi đè `?page=2` và khóa chọn môn cũ khi đang debounce).
- [x] **M1.6.5** Giữ timeout `ApiClient` & BFF (`upstream.text()`) suốt quá trình đọc body + kiểm tra đầy đủ schema receipt, invalidation theo đúng `offeringId`, đồng bộ lệch đồng hồ server qua HTTP `Date`, khóa nút khi danh sách đăng ký đang tải, và bỏ thuật ngữ kỹ thuật trên UI.
- [x] **M1.6.6** Bổ sung regression test (42 Vitest tests gồm property tests, 8 Playwright E2E specs, SQL `$m1_6_recovery$` & Go/PostgreSQL property integration) và cấu hình dải timeout ghi qua env (`23s`/`25s`/`28s`/`32s`/`35s`, chi tiết tại [docs/ui.md](ui.md)).
- [ ] **M1.6.7** Benchmark toàn luồng 10.000–15.000 request qua BFF *(đã chạy `TEST_BURST=10000 make test-load` có `request_id` với `drift=0`, và `make bench-bff` có `request_id` ở mức 100 lượt đọc / 20 lượt ghi loopback qua BFF; cần đo tải đồng thời cao nhiều sinh viên qua BFF+Nginx trước khi mở cổng)*.
- [ ] **M1.6.8** Tổng hợp P50, P95, P99, timeout, pool wait và counter drift ở tải 10.000–15.000 qua full stack Next.js → Go → PostgreSQL trên hạ tầng mục tiêu.

## Mốc 2 · Chuẩn bị hồ sơ và danh mục toàn trường

**Phụ thuộc:** Tài khoản quản trị và dữ liệu mẫu của M1. Có thể phát triển song song với phần lịch ở M3 sau khi thống nhất định danh.

- [ ] **M2.1** Quản lý khoa, ngành, chuyên ngành, khóa tuyển sinh, sinh viên, giảng viên. Mỗi sinh viên có một ngành, chuyên ngành có thể để trống và phải thuộc ngành đó.
- [ ] **M2.2** Nhập hồ sơ và cấp tài khoản hàng loạt. Xem trước, kiểm tra trùng mã, hiển thị lỗi từng dòng và cho nhập lại có kiểm soát.
- [ ] **M2.3** Đổi mật khẩu, đặt lại mật khẩu qua quản trị, khóa và mở khóa tài khoản, thu hồi phiên. Ghi nhận người thực hiện thao tác quản trị.
- [ ] **M2.4** Quản lý môn, tổng tín chỉ, môn chung, môn thuộc nhiều ngành. Tín chỉ áp dụng cho toàn môn, không chia LT và TH.
- [ ] **M2.5** Biên tập tiên quyết, khuyến nghị và song hành theo nhóm AND/OR. Hiển thị biểu thức để cán bộ đối chiếu trước khi lưu.
- [ ] **M2.6** Nhập dữ liệu đã học, đã đạt và nhóm đối tượng theo kỳ. Đối soát mã sinh viên, mã môn và phân loại tín chỉ tự do.

**Nghiệm thu:** Nhập lại cùng tệp không tạo hồ sơ trùng. Dữ liệu thiếu liên kết bị chỉ rõ. Một sinh viên được học cải thiện, một sinh viên bị từ chối đúng nhóm điều kiện còn thiếu.

## Mốc 3 · Phòng đào tạo tự cấu hình và công bố học kỳ

**Phụ thuộc:** Danh mục môn, hồ sơ và quyền quản trị dữ liệu. Mọi kiểm tra khi ghi đăng ký vẫn thực thi trong PostgreSQL.

- [ ] **M3.1** Cấu hình năm học, hai kỳ chính và kỳ hè, tuần bắt đầu, số tuần, khung giờ từng tiết.
- [ ] **M3.2** Mở môn theo kỳ, tạo lớp chính và nhóm TH, đặt sức chứa từng lớp cùng sĩ số tối thiểu ở lớp chính. Hỗ trợ lớp không chia nhóm.
- [ ] **M3.3** Xếp lịch theo tuần, quản lý tuần nghỉ, buổi học bù, phòng và giảng viên. Cảnh báo trùng phòng hoặc giảng viên trước khi công bố.
- [ ] **M3.4** Quản lý ba đợt chung toàn trường. Chính thức và bổ sung cho đăng ký, đổi, hủy. Điều chỉnh chỉ cho đổi và hủy. Hiển thị thời gian Việt Nam.
- [ ] **M3.5** Cấu hình hạn mức theo kỳ, khóa, ngành, nhóm và cá nhân. Xem trước quy tắc thắng theo độ ưu tiên trên một sinh viên mẫu.
- [ ] **M3.6** Kiểm tra dữ liệu trước khi mở cổng. Báo thiếu lịch, phân loại môn, nhóm TH và đợt đăng ký chồng nhau. Chốt cấu hình và ghi nhận mọi sửa đổi về sau.

**Nghiệm thu:** Phòng đào tạo tự mở một lớp 120 chỗ với ba nhóm 40. Chính sách kỳ 251 cho 21 hoặc 25 tín chỉ, kỳ 252 cho 18 hoặc 23 theo nhóm. Khi sang đợt cuối, API từ chối đăng ký mới kể cả khi gọi trực tiếp.

## Mốc 4 · Hoàn thiện cổng sinh viên và nghiệp vụ phòng đào tạo

**Phụ thuộc:** Có thể làm giao diện từ M1, nghiệm thu trên kỳ tạo ở M3.

- [ ] **M4.1** Lọc lớp theo ngày, tiết, giảng viên và số chỗ. Hiển thị đồng thời chỗ LT, TH và số chỗ khả dụng cho cả tổ hợp.
- [ ] **M4.2** Thời khóa biểu cá nhân theo tuần, xem trước lịch của tổ hợp, cảnh báo trùng kể cả lịch bù. Hai buổi liền kề được phép.
- [ ] **M4.3** Hiển thị tổng tín chỉ kỳ, trần cá nhân, tín chỉ tự do đã đạt và đang giữ riêng biệt. Cho chọn môn ngoài ngành, học lại và học cải thiện.
- [ ] **M4.4** Cho sinh viên tra cứu biên nhận của mình. Phòng đào tạo tra theo sinh viên, môn, lớp, kỳ và số lượt trong phạm vi được cấp quyền.
- [ ] **M4.5** Màn hình lớp thiếu sĩ số, danh sách bị ảnh hưởng, xác nhận hủy có lý do và thông báo trong cổng sinh viên. Hủy lớp chính áp dụng cho toàn bộ nhóm TH.
- [ ] **M4.6** Theo dõi hồ sơ mất điều kiện song hành khi trường hủy lớp. Giữ chỗ môn phụ thuộc, kiểm tra lựa chọn OR, ghi nhận cách xử lý và người phụ trách.
- [ ] **M4.7** Xuất danh sách lớp LT và TH, thống kê sĩ số, xem sinh viên dưới mức tối thiểu khi kỳ có cấu hình. Bổ sung API có phân quyền cho `policy.below_minimum`.

**Nghiệm thu:** Đổi TH cùng LT giữ nguyên sĩ số LT và mã đăng ký. Đổi cả tổ hợp thất bại giữ cả hai chỗ cũ. Trường hủy lớp trong đợt cuối không tạo quyền đăng ký mới. Môn phụ thuộc còn phương án OR hợp lệ không xuất hiện trong danh sách cần xử lý.

## Mốc 5 · Diễn tập và mở cổng toàn trường

**Bắt đầu đo hiệu năng từ M1.** Hoàn tất các tiêu chí dưới đây trước khi mở đồng loạt. Sau tối ưu M1.6 (`00009` + `00010`, có `request_id`), lượt đo cục bộ `TEST_BURST=10000 make test-load` (Go → PostgreSQL, `pool=16`, `timeout=23s`) đạt `spread` P95 `9,749s` (`last=10,308s`, `00000:10000`, `drift=0`) và `hot` P95 `19,734s` (`last=20,780s`, `00000:120`, `drift=0`), và `make bench-bff` có `request_id` đạt `85,5 iter/s` (`256,5 HTTP req/s`) đọc / `54,3 iter/s` (`108,6 HTTP req/s`) ghi qua Next.js BFF. Vì `hot` 10.000 chỉ còn biên dự phòng nhỏ dưới ngưỡng context `23s`, vẫn cần đo tải lớn nhiều sinh viên qua BFF/Nginx trên hạ tầng mục tiêu để hiệu chỉnh ngưỡng timeout và pool.

- [ ] **M5.1** Đo riêng thời gian đợi pool, khóa, SQL, ghi biên nhận và HTTP. Theo dõi lỗi, số chỗ, độ trễ và sai lệch sĩ số trong lúc vận hành.
- [ ] **M5.2** Chạy CI trên runner thật. Kiểm thử giao dịch đồng thời khi cùng sinh viên chọn hai môn vượt trần, khi đổi nhóm và khi trường hủy lớp. Kiểm tra nhánh SQLSTATE `40001` ở DB và retry của Go riêng biệt.
- [ ] **M5.3** Thử tải 10.000 và 15.000 yêu cầu trên dữ liệu 50.000 hồ sơ. Lặp lại trên cùng môi trường. Tách thử nghiệm đăng ký với phiên có sẵn và luồng đăng nhập, tra cứu, đăng ký qua HTTP thực tế.
- [ ] **M5.4** Thử mất kết nối sau khi gửi yêu cầu. Cân nhắc khóa chống gửi trùng nếu cần hỗ trợ gửi lại. Xác minh một yêu cầu không tạo hai lần đăng ký.
- [ ] **M5.5** Diễn tập sao lưu, khôi phục, tạm ngừng tiếp nhận, mở lại cổng và đối soát. Thử trên nhóm tài khoản mô phỏng trước ngày mở chung.

**Điều kiện mở cổng:** Không vượt chỗ, không giữ trùng môn, không vượt trần khi có yêu cầu song song, không lệch bộ đếm. Kịch bản tranh một lớp LT 120 và ba nhóm 40 phải có đúng 120 lượt thành công khi đủ người hợp lệ và các nhóm đều có người chọn. Cần thống nhất mức P95, P99 và tỷ lệ lỗi hệ thống chấp nhận được trên môi trường triển khai. Tách từ chối nghiệp vụ khỏi lỗi hệ thống.

## Mốc 6 · Đối soát sau kỳ và chuẩn bị kỳ kế tiếp

**Thời hạn:** Hoàn tất trước khi cần dùng kết quả kỳ này để xét điều kiện kỳ sau. Nếu lịch mở kỳ sau đến sớm, đẩy phần nhập kết quả lên trước.

- [ ] **M6.1** Nhập trạng thái đạt hoặc chưa đạt có xem trước, kiểm tra trùng và phân quyền. Dùng `registration.close_enrollment` qua API hoặc tác vụ nội bộ có kiểm soát.
- [ ] **M6.2** Đối soát chỗ và tín chỉ, giữ lần đạt đầu tiên cho mỗi môn. Hủy hoặc trượt giải phóng hạn mức đang giữ. Học cải thiện không cộng lại tín chỉ tự do đã tích lũy.
- [ ] **M6.3** Xuất báo cáo kết thúc kỳ, danh sách lỗi cần xử lý và kiểm tra khả năng đăng ký kỳ tiếp theo.

**Nghiệm thu:** Sinh viên đạt 6 tín chỉ tự do kỳ trước và 3 tín chỉ kỳ này có tổng 9. Học cải thiện môn đã đạt giữ nguyên tổng tích lũy. Môn chưa đạt vẫn được ghi nhận là từng học theo quy tắc khuyến nghị.

## Các quyết định còn cần xác nhận

| Thời điểm | Quyết định | Mặc định đề xuất |
|---|---|---|
| Trước M2 | Nguồn hồ sơ và trạng thái học tập | Bắt đầu bằng tệp CSV có mẫu, kiểm tra trước khi ghi |
| Trước M3 | Giữ hạn mức cho môn tự do đang học | Giữ cấu hình v1 `reserve_pending=true` cho tới khi trường xác nhận. Chỉ môn đã đạt mới cộng vào tích lũy |
| Trước M4 | Cách xử lý cuối cùng khi thiếu môn song hành | Giữ chỗ và chuyển phòng đào tạo. Mọi quyền ngoại lệ mới cần quy định riêng |
| Trước M5 | Mức độ trễ và lỗi chấp nhận được | Đo trên hạ tầng triển khai trước khi phê duyệt |

## Nguyên tắc bàn giao từng tính năng

- Ưu tiên hoàn thành từng luồng gồm API, giao diện, kiểm thử và tài liệu. Dùng cấu trúc Go hiện tại trong repository.
- Giữ logic đăng ký và khóa giao dịch ở PostgreSQL. Thêm migration mới khi thay đổi schema hoặc quyền. Không cấp quyền ghi bảng trực tiếp cho ứng dụng.
- Cập nhật quy tắc BR, hợp đồng API và test hành vi liên quan. Phân biệt test đã chạy, chỉ biên dịch và chưa chạy.
- Sau đợt đầu mới ưu tiên lịch yêu thích, gợi ý xếp lịch, email, báo cáo nâng cao và rule engine bên ngoài nếu phát sinh nhu cầu.
