-- +goose Up
SET LOCAL search_path = pg_catalog, pg_temp;

-- Các đối tượng nghiệp vụ đều dùng tên đầy đủ. Tệp 01 đã tạo academic.
CREATE SCHEMA catalog;
REVOKE ALL ON SCHEMA catalog FROM PUBLIC;
COMMENT ON SCHEMA catalog IS 'Danh mục môn, phân loại theo ngành và quan hệ điều kiện giữa các môn.';
CREATE SCHEMA scheduling;
REVOKE ALL ON SCHEMA scheduling FROM PUBLIC;
COMMENT ON SCHEMA scheduling IS 'Năm học, học kỳ, môn được mở, lớp chính, nhóm thực hành, lịch học và sĩ số.';
CREATE SCHEMA policy;
REVOKE ALL ON SCHEMA policy FROM PUBLIC;
COMMENT ON SCHEMA policy IS 'Cấu hình và đánh giá điều kiện, giới hạn tín chỉ, quyền theo đợt và phiên bản chính sách.';
CREATE SCHEMA registration;
REVOKE ALL ON SCHEMA registration FROM PUBLIC;
COMMENT ON SCHEMA registration IS 'Đợt đăng ký, ghi danh, đổi tổ hợp, hủy và xử lý môn song hành.';
CREATE SCHEMA iam;
REVOKE ALL ON SCHEMA iam FROM PUBLIC;
COMMENT ON SCHEMA iam IS 'Tài khoản, vai trò, quyền và phiên đăng nhập.';
CREATE SCHEMA audit;
REVOKE ALL ON SCHEMA audit FROM PUBLIC;
COMMENT ON SCHEMA audit IS 'Biên nhận, lịch sử thao tác và đối soát chênh lệch sĩ số.';
CREATE SCHEMA api;
REVOKE ALL ON SCHEMA api FROM PUBLIC;
COMMENT ON SCHEMA api IS 'Giao diện hàm dành cho vai trò dịch vụ của Go Gin.';

-- 1. Kỳ học, thời gian mở chung và ngoại lệ về tín chỉ
CREATE TABLE scheduling.semesters (
    id                 bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    code               text NOT NULL UNIQUE,
    default_max_credits smallint NOT NULL CHECK (default_max_credits > 0),
    min_credits         smallint CHECK (min_credits BETWEEN 0 AND default_max_credits)
);

-- Mã học kỳ do nhà trường đặt. Không suy luận năm hoặc ngày học từ chuỗi mã.
CREATE TABLE scheduling.academic_years (
    start_year smallint PRIMARY KEY CHECK (start_year > 0),
    label text GENERATED ALWAYS AS (start_year::text || '–' || (start_year + 1)::text) STORED
);
ALTER TABLE scheduling.semesters
    ADD COLUMN academic_year_start smallint REFERENCES scheduling.academic_years(start_year),
    ADD COLUMN term_no smallint CHECK (term_no BETWEEN 1 AND 3),
    ADD COLUMN term_type text GENERATED ALWAYS AS
        (CASE WHEN term_no = 3 THEN 'summer' WHEN term_no IN (1,2) THEN 'regular' END) STORED,
    ADD COLUMN week1_monday date CHECK (extract(isodow FROM week1_monday) = 1),
    ADD COLUMN teaching_weeks smallint CHECK (teaching_weeks > 0),
    ADD CONSTRAINT one_term_per_year UNIQUE (academic_year_start, term_no),
    ADD CONSTRAINT year_and_term_together CHECK ((academic_year_start IS NULL) = (term_no IS NULL)),
    ADD CONSTRAINT calendar_pair CHECK ((week1_monday IS NULL) = (teaching_weeks IS NULL));
COMMENT ON COLUMN scheduling.semesters.term_no IS
    '1 và 2 là kỳ chính, 3 là kỳ hè tùy năm. Có thể để trống cả năm lẫn kỳ cho dữ liệu cũ chưa đối chiếu.';
COMMENT ON COLUMN scheduling.semesters.week1_monday IS
    'Thứ Hai của tuần học 1. Tuần nghỉ vẫn giữ số tuần của lịch, không đánh lại số.';

-- Thứ tự của kiểu này cũng là thứ tự ba đợt. Hai đợt có thể tiếp giáp.
CREATE TYPE registration.registration_phase AS ENUM ('official','supplementary','adjustment');

CREATE TABLE registration.registration_periods (
    id           bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    semester_id  bigint NOT NULL REFERENCES scheduling.semesters(id),
    phase        registration.registration_phase NOT NULL,
    opens_at     timestamptz,
    closes_at    timestamptz,
    CONSTRAINT phase_once UNIQUE (semester_id, phase),
    CONSTRAINT valid_window CHECK (
        (opens_at IS NULL AND closes_at IS NULL) OR
        (opens_at IS NOT NULL AND closes_at IS NOT NULL AND opens_at < closes_at)
    )
);

-- Từng đợt có một dòng riêng, chưa có giờ mở và đóng thì đợt đó chưa hoạt động.
-- Kỳ mới tự có đủ ba dòng. Đặt mốc bằng UPDATE, không cần INSERT đợt.
-- +goose StatementBegin
CREATE FUNCTION registration.seed_registration_periods() RETURNS trigger
LANGUAGE plpgsql SET search_path = pg_catalog, pg_temp AS $$
BEGIN
    INSERT INTO registration.registration_periods(semester_id, phase)
    SELECT NEW.id, p FROM unnest(enum_range(NULL::registration.registration_phase)) AS phases(p);
    RETURN NEW;
END $$;
-- +goose StatementEnd
CREATE TRIGGER new_semester_periods AFTER INSERT ON scheduling.semesters
FOR EACH ROW EXECUTE FUNCTION registration.seed_registration_periods();

-- +goose StatementBegin
CREATE FUNCTION registration.guard_registration_periods() RETURNS trigger
LANGUAGE plpgsql SET search_path = pg_catalog, pg_temp AS $$
BEGIN
    IF TG_OP = 'DELETE' THEN
        RAISE EXCEPTION 'Để đóng đợt, đặt cả hai mốc thời gian về NULL' USING ERRCODE='P1015';
    END IF;
    IF TG_OP = 'UPDATE' AND (NEW.id, NEW.semester_id, NEW.phase)
            IS DISTINCT FROM (OLD.id, OLD.semester_id, OLD.phase) THEN
        RAISE EXCEPTION 'Chỉ cập nhật thời gian của từng đợt' USING ERRCODE='P1015';
    END IF;
    IF NEW.opens_at IS NULL THEN RETURN NEW; END IF;
    -- Xếp lần lượt các thay đổi lịch của cùng học kỳ ở READ COMMITTED.
    PERFORM 1 FROM scheduling.semesters WHERE id=NEW.semester_id FOR NO KEY UPDATE;
    IF EXISTS (
        SELECT 1 FROM registration.registration_periods p
        WHERE p.semester_id = NEW.semester_id
          AND ((p.phase < NEW.phase AND p.closes_at > NEW.opens_at)
            OR (p.phase > NEW.phase AND p.opens_at < NEW.closes_at))
    ) THEN
        RAISE EXCEPTION 'Các đợt phải đúng thứ tự và không chồng thời gian' USING ERRCODE='P1015';
    END IF;
    RETURN NEW;
END $$;
-- +goose StatementEnd
CREATE TRIGGER validate_registration_periods BEFORE INSERT OR UPDATE OR DELETE
ON registration.registration_periods FOR EACH ROW EXECUTE FUNCTION registration.guard_registration_periods();

-- Cấu hình quyền chung cho toàn trường, mỗi đợt một chính sách.
CREATE TABLE policy.phase_permissions (
    phase            registration.registration_phase PRIMARY KEY,
    can_register     boolean NOT NULL,
    can_switch       boolean NOT NULL,
    can_cancel       boolean NOT NULL
);
INSERT INTO policy.phase_permissions VALUES
    ('official',      true,  true, true),
    ('supplementary', true,  true, true),
    ('adjustment',    false, true, true);

-- Mốc mở được tính, mốc đóng không được tính. Quyền tra theo hành động thực tế.
-- +goose StatementBegin
CREATE FUNCTION registration.active_period(p_semester bigint, p_action text)
RETURNS bigint LANGUAGE plpgsql SET search_path = pg_catalog, pg_temp AS $$
DECLARE
    at_time timestamptz := clock_timestamp();
    p record;
BEGIN
    SELECT w.id, w.phase, a.can_register, a.can_switch, a.can_cancel INTO p
    FROM registration.registration_periods w JOIN policy.phase_permissions a USING (phase)
    WHERE w.semester_id = p_semester AND w.opens_at <= at_time AND at_time < w.closes_at;
    IF NOT FOUND THEN
        RAISE EXCEPTION 'Đợt đăng ký chưa mở hoặc đã đóng' USING ERRCODE='P1001';
    END IF;
    IF NOT (CASE p_action WHEN 'register' THEN p.can_register
            WHEN 'switch' THEN p.can_switch WHEN 'cancel' THEN p.can_cancel ELSE false END) THEN
        RAISE EXCEPTION 'Đợt % không cho phép thao tác %', p.phase, p_action USING ERRCODE='P1014';
    END IF;
    RETURN p.id;
END $$;
-- +goose StatementEnd

-- Nhóm đối tượng do hệ thống đào tạo cung cấp cho từng kỳ, ví dụ EXCELLENT.
-- Một sinh viên có thể thuộc nhiều nhóm cùng lúc. Không lưu điểm hay GPA.
CREATE TABLE policy.student_term_groups (
    student_id   bigint NOT NULL REFERENCES academic.students(id),
    semester_id  bigint NOT NULL REFERENCES scheduling.semesters(id),
    group_code   text NOT NULL CHECK (btrim(group_code) <> ''),
    PRIMARY KEY (student_id, semester_id, group_code)
);

-- Các điều kiện có giá trị phải đồng thời đúng. NULL nghĩa là không lọc.
-- Quy tắc ưu tiên cao nhất thắng. Số ưu tiên lớn hơn được xét trước.
CREATE TABLE policy.credit_limit_rules (
    id           bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    semester_id  bigint NOT NULL REFERENCES scheduling.semesters(id),
    priority     integer NOT NULL,
    cohort_id    bigint REFERENCES academic.cohorts(id),
    major_id     bigint REFERENCES academic.majors(id),
    group_code   text CHECK (btrim(group_code) <> ''),
    student_id   bigint REFERENCES academic.students(id),
    max_credits  smallint NOT NULL CHECK (max_credits > 0),
    CHECK (num_nonnulls(cohort_id, major_id, group_code, student_id) > 0),
    UNIQUE (semester_id, priority)
);

-- +goose StatementBegin
CREATE FUNCTION policy.credit_limit(p_student bigint, p_semester bigint)
RETURNS smallint LANGUAGE sql STABLE
SET search_path = pg_catalog, pg_temp AS $$
    SELECT COALESCE((
        SELECT r.max_credits
        FROM policy.credit_limit_rules r
        WHERE r.semester_id = t.id
          AND (r.cohort_id IS NULL OR r.cohort_id = s.cohort_id)
          AND (r.major_id IS NULL OR r.major_id = s.major_id)
          AND (r.student_id IS NULL OR r.student_id = s.id)
          AND (r.group_code IS NULL OR EXISTS (
              SELECT 1 FROM policy.student_term_groups g
              WHERE g.student_id = s.id AND g.semester_id = t.id
                AND g.group_code = r.group_code))
        ORDER BY r.priority DESC LIMIT 1
    ), t.default_max_credits)
    FROM academic.students s CROSS JOIN scheduling.semesters t
    WHERE s.id = p_student AND t.id = p_semester
$$;
-- +goose StatementEnd

-- 2. Môn học, phân loại theo ngành và kết quả đầu vào
CREATE TABLE catalog.courses (
    id           bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    code         text NOT NULL UNIQUE,
    name         text NOT NULL,
    credits      smallint NOT NULL CHECK (credits > 0),
    is_common    boolean NOT NULL DEFAULT false
);

COMMENT ON COLUMN catalog.courses.credits IS 'Tổng số tín chỉ của môn. Lớp lý thuyết và nhóm thực hành dùng chung số tín chỉ này.';

-- Sinh viên được chọn môn của bất kỳ ngành nào. Chỉ dùng bảng này để
-- xác định tín chỉ đúng ngành hay tự do. Không lọc quyền đăng ký theo ngành.
-- Một môn có thể thuộc nhiều ngành. Môn dùng chung không tiêu hạn mức tự do.
-- Môn chưa gắn ngành nào và chưa đánh dấu dùng chung cần được phân loại trước.
CREATE TABLE catalog.course_majors (
    course_id    bigint NOT NULL REFERENCES catalog.courses(id),
    major_id     bigint NOT NULL REFERENCES academic.majors(id),
    PRIMARY KEY (course_id, major_id)
);

-- Các dòng có cùng (course_id, group_no) nối bằng OR. Mọi nhóm của môn đều phải đạt (AND).
-- Ví dụ D yêu cầu (A OR B) AND C. Dùng mã định danh D=4, A=1, B=2, C=3.
-- INSERT INTO catalog.course_requirements
--     (course_id, related_course_id, requirement_type, group_no) VALUES
--     (4, 1, 'prerequisite', 1), (4, 2, 'prerequisite', 1), (4, 3, 'prerequisite', 2);
-- Trường hợp (A AND B) OR C, viết thành (A OR C) AND (B OR C).
-- Một môn có thể xuất hiện ở nhiều nhóm. Mỗi quan hệ có hướng từ môn
-- muốn đăng ký đến môn cần xét. Không có điều kiện thì không cần thêm dòng.
CREATE TABLE catalog.course_requirements (
    course_id          bigint NOT NULL REFERENCES catalog.courses(id),
    related_course_id  bigint NOT NULL REFERENCES catalog.courses(id),
    requirement_type   text NOT NULL
        CHECK (requirement_type IN ('prerequisite', 'recommended', 'corequisite')),
    group_no           integer NOT NULL CHECK (group_no > 0),
    PRIMARY KEY (course_id, group_no, related_course_id),
    CHECK (course_id <> related_course_id)
);
CREATE INDEX requirements_by_related ON catalog.course_requirements(related_course_id, course_id)
    WHERE requirement_type = 'corequisite';
COMMENT ON COLUMN catalog.course_requirements.group_no IS
    'Trong từng môn, cùng nhóm là OR, khác nhóm là AND. Mỗi điều kiện bắt buộc riêng có nhóm riêng.';

-- Nguồn dữ liệu đầu vào là danh sách môn đã đạt. Chỉ ghi lần đạt đầu tiên.
-- Lưu phân loại và số tín chỉ tại thời điểm ghi nhận để bảo toàn lịch sử.
CREATE TABLE academic.student_completed_courses (
    student_id         bigint NOT NULL REFERENCES academic.students(id),
    course_id          bigint NOT NULL REFERENCES catalog.courses(id),
    earned_credits     smallint NOT NULL CHECK (earned_credits > 0),
    is_free_elective   boolean NOT NULL,
    PRIMARY KEY (student_id, course_id)
);

-- 3. Đợt mở môn, lớp chính và các nhóm thực hành trực thuộc
CREATE TABLE scheduling.course_offerings (
    id           bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    course_id    bigint NOT NULL REFERENCES catalog.courses(id),
    semester_id  bigint NOT NULL REFERENCES scheduling.semesters(id),
    UNIQUE (semester_id, course_id)
);

CREATE TABLE scheduling.sections (
    id           bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    offering_id  bigint NOT NULL REFERENCES scheduling.course_offerings(id),
    code         text NOT NULL,
    capacity     smallint NOT NULL CHECK (capacity > 0),
    has_lab      boolean NOT NULL DEFAULT false,
    UNIQUE (offering_id, code),
    UNIQUE (offering_id, id),
    UNIQUE (id, has_lab)
);
COMMENT ON TABLE scheduling.sections IS 'Lớp chính. Môn chỉ có một thành phần dùng một lớp chính và has_lab = false.';

CREATE TABLE scheduling.lab_sections (
    id           bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    section_id   bigint NOT NULL,
    code         text NOT NULL,
    capacity     smallint NOT NULL CHECK (capacity > 0),
    needs_lab    boolean GENERATED ALWAYS AS (true) STORED,
    FOREIGN KEY (section_id, needs_lab) REFERENCES scheduling.sections(id, has_lab),
    UNIQUE (section_id, code),
    UNIQUE (section_id, id)
);

-- Sĩ số tối thiểu chỉ thiết lập ở lớp chính. Để trống nếu chưa áp dụng.
-- Không tự đặt ngưỡng cho lớp cũ hoặc suy ra ngưỡng từ sức chứa.
ALTER TABLE scheduling.sections ADD COLUMN min_enrollment smallint
    CHECK (min_enrollment > 0 AND min_enrollment <= capacity);

RESET search_path;

-- +goose Down
SET LOCAL search_path = pg_catalog, pg_temp;

DROP TABLE IF EXISTS academic.student_completed_courses;
DROP SCHEMA IF EXISTS api CASCADE;
DROP SCHEMA IF EXISTS audit CASCADE;
DROP SCHEMA IF EXISTS iam CASCADE;
DROP SCHEMA IF EXISTS registration CASCADE;
DROP SCHEMA IF EXISTS policy CASCADE;
DROP SCHEMA IF EXISTS scheduling CASCADE;
DROP SCHEMA IF EXISTS catalog CASCADE;

RESET search_path;
