-- +goose Up
SET LOCAL search_path = pg_catalog, pg_temp;

-- Mỗi lớp chính chỉ có thể được xác nhận hủy một lần. Bản ghi này cũng
-- đóng tất cả các nhóm TH con. Không xóa lớp, lịch hay lịch sử đăng ký.
CREATE TABLE registration.section_cancellations (
    section_id        bigint PRIMARY KEY REFERENCES scheduling.sections(id),
    confirmed_by      text NOT NULL CHECK (btrim(confirmed_by) <> ''),
    db_user           name NOT NULL DEFAULT session_user,
    cancelled_at      timestamptz NOT NULL DEFAULT clock_timestamp(),
    reason            text NOT NULL CHECK (btrim(reason) <> ''),
    minimum_at_review smallint NOT NULL CHECK (minimum_at_review > 0),
    size_at_review    integer NOT NULL CHECK (size_at_review >= 0 AND size_at_review < minimum_at_review)
);
COMMENT ON COLUMN registration.section_cancellations.confirmed_by IS
    'Mã cán bộ xác nhận do dịch vụ phòng đào tạo lấy từ danh tính đã xác thực.';

-- Số chỗ đang giữ. Nguồn đối soát là registration.enrollments với status = 'active'.
ALTER TABLE scheduling.sections ADD COLUMN current_enrollment integer NOT NULL DEFAULT 0
    CHECK (current_enrollment BETWEEN 0 AND capacity);
ALTER TABLE scheduling.lab_sections ADD COLUMN current_enrollment integer NOT NULL DEFAULT 0
    CHECK (current_enrollment BETWEEN 0 AND capacity);

-- Danh sách lựa chọn sinh viên nhìn thấy. Mỗi dòng biểu diễn đúng một tổ hợp.
CREATE VIEW scheduling.registration_options AS
SELECT s.offering_id, s.id AS section_id, s.code AS section_code,
       l.id AS lab_id, l.code AS lab_code, s.capacity AS section_capacity,
       l.capacity AS lab_capacity,
       s.current_enrollment AS section_enrollment,l.current_enrollment AS lab_enrollment,
       s.capacity-s.current_enrollment AS section_remaining,
       l.capacity-l.current_enrollment AS lab_remaining,
       least(s.capacity-s.current_enrollment,l.capacity-l.current_enrollment) AS available_seats
FROM scheduling.sections s LEFT JOIN scheduling.lab_sections l ON l.section_id = s.id
WHERE (NOT s.has_lab OR l.id IS NOT NULL)
  AND NOT EXISTS (SELECT 1 FROM registration.section_cancellations x WHERE x.section_id=s.id);

-- Mỗi dòng là một buổi học thực tế. lab_id trống là buổi chung của lớp chính.
-- Hai buổi liền kề có giờ kết thúc và bắt đầu bằng nhau được phép.
CREATE TABLE scheduling.meetings (
    id           bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    section_id   bigint NOT NULL REFERENCES scheduling.sections(id),
    lab_id       bigint,
    starts_at    timestamptz NOT NULL,
    ends_at      timestamptz NOT NULL,
    lecturer_id  bigint REFERENCES academic.lecturers(id),
    room_code    text,
    CHECK (starts_at < ends_at),
    FOREIGN KEY (section_id, lab_id) REFERENCES scheduling.lab_sections(section_id, id)
);
CREATE INDEX meetings_for_option ON scheduling.meetings(section_id, lab_id, starts_at);

-- 3b. Từng học kỳ có giờ bắt đầu và kết thúc của từng tiết, theo giờ Việt Nam.
-- Khung tiết được dùng cho cả lớp chính và các nhóm thực hành.
CREATE TABLE scheduling.class_periods (
    semester_id bigint NOT NULL REFERENCES scheduling.semesters(id),
    period_no   smallint NOT NULL CHECK (period_no > 0),
    starts_at   time NOT NULL,
    ends_at     time NOT NULL,
    PRIMARY KEY (semester_id,period_no),
    CHECK (starts_at < ends_at)
);
-- +goose StatementBegin
CREATE FUNCTION scheduling.validate_class_period() RETURNS trigger
LANGUAGE plpgsql SET search_path = pg_catalog, pg_temp AS $$
BEGIN
    PERFORM 1 FROM scheduling.semesters WHERE id=NEW.semester_id FOR NO KEY UPDATE;
    IF EXISTS (
        SELECT 1 FROM scheduling.class_periods p WHERE p.semester_id=NEW.semester_id
        AND ((p.period_no < NEW.period_no AND p.ends_at > NEW.starts_at)
          OR (p.period_no > NEW.period_no AND p.starts_at < NEW.ends_at))
    ) THEN
        RAISE EXCEPTION 'Các tiết phải đúng thứ tự và không chồng giờ' USING ERRCODE='P1016';
    END IF;
    RETURN NEW;
END $$;
-- +goose StatementEnd
CREATE TRIGGER class_period_order BEFORE INSERT OR UPDATE ON scheduling.class_periods
FOR EACH ROW EXECUTE FUNCTION scheduling.validate_class_period();

-- Mỗi dòng là một lịch lặp của lớp chính hoặc một nhóm TH. Có thể có nhiều
-- dòng cho các thứ khác nhau. Dùng thứ ISO với thứ Hai = 1, Chủ nhật = 7.
ALTER TABLE scheduling.course_offerings ADD CONSTRAINT offering_in_semester UNIQUE (semester_id,id);
CREATE TABLE scheduling.section_schedules (
    id            bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    section_id    bigint NOT NULL,
    lab_id        bigint,
    offering_id   bigint NOT NULL,
    semester_id   bigint NOT NULL,
    iso_weekday   smallint NOT NULL CHECK (iso_weekday BETWEEN 1 AND 7),
    first_period  smallint NOT NULL,
    last_period   smallint NOT NULL,
    first_week    smallint NOT NULL CHECK (first_week > 0),
    last_week     smallint NOT NULL,
    room_code     text,
    lecturer_id   bigint REFERENCES academic.lecturers(id),
    CHECK (first_period <= last_period AND first_week <= last_week),
    FOREIGN KEY (section_id,lab_id) REFERENCES scheduling.lab_sections(section_id,id),
    FOREIGN KEY (offering_id,section_id) REFERENCES scheduling.sections(offering_id,id),
    FOREIGN KEY (semester_id,offering_id) REFERENCES scheduling.course_offerings(semester_id,id),
    FOREIGN KEY (semester_id,first_period) REFERENCES scheduling.class_periods(semester_id,period_no),
    FOREIGN KEY (semester_id,last_period) REFERENCES scheduling.class_periods(semester_id,period_no)
);
CREATE INDEX schedules_by_section ON scheduling.section_schedules(section_id, lab_id);
CREATE INDEX schedules_by_semester ON scheduling.section_schedules(semester_id, last_week);
CREATE TABLE scheduling.schedule_skips (
    schedule_id bigint NOT NULL REFERENCES scheduling.section_schedules(id) ON DELETE CASCADE,
    week_no     smallint NOT NULL CHECK (week_no > 0),
    reason      text,
    PRIMARY KEY (schedule_id,week_no)
);

-- offering_id và semester_id do hệ thống điền từ lớp. Các FK ghép giữ
-- khóa của lịch, lớp và khung tiết nhất quán khi dữ liệu được chỉnh sửa.
-- +goose StatementBegin
CREATE FUNCTION scheduling.validate_weekly_schedule() RETURNS trigger
LANGUAGE plpgsql SET search_path = pg_catalog, pg_temp AS $$
DECLARE
    n integer;
BEGIN
    SELECT o.id, o.semester_id, t.teaching_weeks INTO STRICT NEW.offering_id, NEW.semester_id, n
    FROM scheduling.sections s JOIN scheduling.course_offerings o ON o.id=s.offering_id
    JOIN scheduling.semesters t ON t.id=o.semester_id WHERE s.id=NEW.section_id FOR SHARE OF t;
    IF n IS NULL OR NEW.last_week > n THEN
        RAISE EXCEPTION 'Thiếu lịch học kỳ hoặc tuần nằm ngoài học kỳ' USING ERRCODE='P1017';
    END IF;
    IF EXISTS (SELECT FROM scheduling.schedule_skips x WHERE x.schedule_id=NEW.id
               AND x.week_no NOT BETWEEN NEW.first_week AND NEW.last_week) THEN
        RAISE EXCEPTION 'Có tuần nghỉ nằm ngoài khoảng tuần mới' USING ERRCODE='P1017';
    END IF;
    RETURN NEW;
END $$;
-- +goose StatementEnd
CREATE TRIGGER validate_weekly BEFORE INSERT OR UPDATE ON scheduling.section_schedules
FOR EACH ROW EXECUTE FUNCTION scheduling.validate_weekly_schedule();

-- +goose StatementBegin
CREATE FUNCTION scheduling.validate_week_skip() RETURNS trigger
LANGUAGE plpgsql SET search_path = pg_catalog, pg_temp AS $$
BEGIN
    PERFORM 1 FROM scheduling.section_schedules s WHERE s.id=NEW.schedule_id
        AND NEW.week_no BETWEEN s.first_week AND s.last_week FOR SHARE;
    IF NOT FOUND THEN
        RAISE EXCEPTION 'Tuần nghỉ phải nằm trong lịch của lớp' USING ERRCODE='P1017';
    END IF;
    RETURN NEW;
END $$;
-- +goose StatementEnd
CREATE TRIGGER validate_skip BEFORE INSERT OR UPDATE ON scheduling.schedule_skips
FOR EACH ROW EXECUTE FUNCTION scheduling.validate_week_skip();

-- +goose StatementBegin
CREATE FUNCTION scheduling.guard_semester_weeks() RETURNS trigger
LANGUAGE plpgsql SET search_path = pg_catalog, pg_temp AS $$
BEGIN
    IF EXISTS (SELECT FROM scheduling.section_schedules s WHERE s.semester_id=NEW.id
         AND (NEW.teaching_weeks IS NULL OR s.last_week>NEW.teaching_weeks)) THEN
        RAISE EXCEPTION 'Lịch lớp đã tạo vượt quá số tuần mới của học kỳ' USING ERRCODE='P1017';
    END IF;
    RETURN NEW;
END $$;
-- +goose StatementEnd
CREATE TRIGGER check_semester_length BEFORE UPDATE OF teaching_weeks ON scheduling.semesters
FOR EACH ROW EXECUTE FUNCTION scheduling.guard_semester_weeks();

-- Lịch chính thức dùng khi xét trùng. Kết hợp buổi nhập riêng (gồm cả buổi
-- học bù) với các buổi sinh ra từ lịch lặp sau khi loại đúng các tuần nghỉ.
-- Mỗi buổi phân biệt bằng bộ (source,source_id,week_no). Với buổi nhập tay,
-- week_no để trống. Dùng múi giờ tường minh để tránh phụ thuộc máy chủ.
CREATE VIEW scheduling.actual_meetings AS
SELECT 'single'::text AS source, m.id AS source_id, NULL::integer AS week_no,
       m.section_id,m.lab_id,m.starts_at,m.ends_at,m.lecturer_id,m.room_code
FROM scheduling.meetings m
UNION ALL
SELECT 'weekly',s.id,w.week_no,s.section_id,s.lab_id,
       ((t.week1_monday + (7*(w.week_no-1)+s.iso_weekday-1)) + p.starts_at)
           AT TIME ZONE 'Asia/Ho_Chi_Minh',
       ((t.week1_monday + (7*(w.week_no-1)+s.iso_weekday-1)) + q.ends_at)
           AT TIME ZONE 'Asia/Ho_Chi_Minh',
       s.lecturer_id,s.room_code
FROM scheduling.section_schedules s JOIN scheduling.semesters t ON t.id=s.semester_id
JOIN scheduling.class_periods p ON p.semester_id=s.semester_id AND p.period_no=s.first_period
JOIN scheduling.class_periods q ON q.semester_id=s.semester_id AND q.period_no=s.last_period
CROSS JOIN LATERAL generate_series(s.first_week::integer,s.last_week::integer) AS w(week_no)
WHERE NOT EXISTS (SELECT 1 FROM scheduling.schedule_skips x WHERE x.schedule_id=s.id AND x.week_no=w.week_no);

-- 4. Một đăng ký giữ một chỗ lớp chính và, nếu có, một chỗ thực hành.
CREATE TABLE registration.enrollments (
    id                bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    student_id        bigint NOT NULL REFERENCES academic.students(id),
    offering_id       bigint NOT NULL REFERENCES scheduling.course_offerings(id),
    section_id        bigint NOT NULL,
    lab_id            bigint,
    has_lab           boolean GENERATED ALWAYS AS (lab_id IS NOT NULL) STORED,
    credits           smallint NOT NULL CHECK (credits > 0),
    is_free_elective  boolean NOT NULL,
    status            text NOT NULL DEFAULT 'active'
                          CHECK (status IN ('active', 'cancelled', 'closed')),
    registered_at     timestamptz NOT NULL DEFAULT clock_timestamp(),
    FOREIGN KEY (offering_id, section_id) REFERENCES scheduling.sections(offering_id, id),
    FOREIGN KEY (section_id, has_lab) REFERENCES scheduling.sections(id, has_lab),
    FOREIGN KEY (section_id, lab_id) REFERENCES scheduling.lab_sections(section_id, id)
);
COMMENT ON COLUMN registration.enrollments.status IS 'active = đang giữ chỗ, cancelled = đã hủy, closed = đã đối soát kết quả.';
CREATE UNIQUE INDEX one_enrollment_per_offering ON registration.enrollments(student_id, offering_id)
    WHERE status <> 'cancelled';
CREATE INDEX active_section_seats ON registration.enrollments(section_id, lab_id) WHERE status = 'active';
CREATE INDEX active_by_student ON registration.enrollments(student_id, offering_id) WHERE status = 'active';

-- Chỉ cộng trừ phần thay đổi. Chuyển TH trong một LT không ghi lại dòng LT.
-- Cùng giao dịch với đăng ký. Khi bị từ chối hoặc rollback, cả hai bộ đếm
-- đều quay lại giá trị ban đầu. Quyền ghi trực tiếp chỉ cho chủ dữ liệu.
-- +goose StatementBegin
CREATE FUNCTION registration.sync_enrollment_count() RETURNS trigger
LANGUAGE plpgsql SET search_path = pg_catalog, pg_temp AS $$
DECLARE
    from_section bigint; to_section bigint; from_lab bigint; to_lab bigint;
BEGIN
    IF TG_OP <> 'INSERT' AND OLD.status='active' THEN
        from_section:=OLD.section_id; from_lab:=OLD.lab_id;
    END IF;
    IF TG_OP <> 'DELETE' AND NEW.status='active' THEN
        to_section:=NEW.section_id; to_lab:=NEW.lab_id;
    END IF;
    IF from_section IS DISTINCT FROM to_section THEN
        IF from_section IS NOT NULL THEN
            UPDATE scheduling.sections SET current_enrollment=current_enrollment-1 WHERE id=from_section;
        END IF;
        IF to_section IS NOT NULL THEN
            UPDATE scheduling.sections SET current_enrollment=current_enrollment+1
            WHERE id=to_section AND current_enrollment<capacity;
            IF NOT FOUND THEN RAISE EXCEPTION 'Lớp chính đã đầy' USING ERRCODE='P1005'; END IF;
        END IF;
    END IF;
    IF from_lab IS DISTINCT FROM to_lab THEN
        IF from_lab IS NOT NULL THEN
            UPDATE scheduling.lab_sections SET current_enrollment=current_enrollment-1 WHERE id=from_lab;
        END IF;
        IF to_lab IS NOT NULL THEN
            UPDATE scheduling.lab_sections SET current_enrollment=current_enrollment+1
            WHERE id=to_lab AND current_enrollment<capacity;
            IF NOT FOUND THEN RAISE EXCEPTION 'Nhóm thực hành đã đầy' USING ERRCODE='P1006'; END IF;
        END IF;
    END IF;
    RETURN NULL;
END $$;
-- +goose StatementEnd
CREATE TRIGGER enrollment_counts AFTER INSERT OR DELETE OR UPDATE OF status,section_id,lab_id
ON registration.enrollments FOR EACH ROW EXECUTE FUNCTION registration.sync_enrollment_count();

-- +goose StatementBegin
CREATE FUNCTION registration.reset_enrollment_counts() RETURNS trigger
LANGUAGE plpgsql SET search_path = pg_catalog, pg_temp AS $$
BEGIN
    UPDATE scheduling.sections SET current_enrollment=0 WHERE current_enrollment<>0;
    UPDATE scheduling.lab_sections SET current_enrollment=0 WHERE current_enrollment<>0;
    RETURN NULL;
END $$;
-- +goose StatementEnd
CREATE TRIGGER reset_counts AFTER TRUNCATE ON registration.enrollments
FOR EACH STATEMENT EXECUTE FUNCTION registration.reset_enrollment_counts();

-- Đây là báo cáo đối soát dành cho quản trị. Không chạy lại phép đếm này ở mỗi lần đăng ký.
CREATE VIEW audit.enrollment_count_mismatches AS
WITH counts AS (
    SELECT section_id,lab_id,grouping(lab_id) AS parent,count(*)::integer AS counted
    FROM registration.enrollments WHERE status='active'
    GROUP BY GROUPING SETS ((section_id),(section_id,lab_id))
), inventory AS (
    SELECT id AS section_id,NULL::bigint AS lab_id,1 AS parent,current_enrollment FROM scheduling.sections
    UNION ALL SELECT section_id,id,0,current_enrollment FROM scheduling.lab_sections
)
SELECT i.section_id,i.lab_id,i.current_enrollment,coalesce(c.counted,0) AS counted
FROM inventory i LEFT JOIN counts c
    ON c.section_id=i.section_id AND c.parent=i.parent AND c.lab_id IS NOT DISTINCT FROM i.lab_id
WHERE i.current_enrollment<>coalesce(c.counted,0);


CREATE TABLE audit.enrollment_history (
    id              bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    enrollment_id   bigint NOT NULL REFERENCES registration.enrollments(id),
    action          text NOT NULL CHECK (action IN ('register','switch_lab','cancel','close')),
    old_lab_id      bigint REFERENCES scheduling.lab_sections(id),
    new_lab_id      bigint REFERENCES scheduling.lab_sections(id),
    recorded_at     timestamptz NOT NULL DEFAULT clock_timestamp()
);
CREATE INDEX history_by_registration ON audit.enrollment_history(enrollment_id, id);

-- Lịch sử phân biệt đổi nhóm TH và chuyển cả tổ hợp cùng một môn.
ALTER TABLE audit.enrollment_history
    DROP CONSTRAINT enrollment_history_action_check,
    ADD CONSTRAINT enrollment_history_action_check
        CHECK (action IN ('register','switch_lab','switch_section','cancel','close')),
    ADD COLUMN period_id bigint REFERENCES registration.registration_periods(id),
    ADD COLUMN old_section_id bigint REFERENCES scheduling.sections(id),
    ADD COLUMN new_section_id bigint REFERENCES scheduling.sections(id);

-- Sĩ số tính trên từng đăng ký đang hiệu lực ở lớp chính. Không nối nhóm
-- TH vào phép đếm để tránh nhân số sinh viên theo số nhóm.
CREATE VIEW scheduling.section_overview AS
SELECT s.id AS section_id,s.code AS section_code,o.id AS offering_id,
       o.semester_id,o.course_id,s.capacity,s.min_enrollment,
       n.active_count,
       CASE WHEN x.section_id IS NULL THEN s.capacity-n.active_count ELSE 0 END AS remaining_seats,
       x.cancelled_at, n.has_results,
       (x.section_id IS NULL AND NOT n.has_results AND s.min_enrollment IS NOT NULL
         AND n.active_count<s.min_enrollment) AS underfilled
FROM scheduling.sections s JOIN scheduling.course_offerings o ON o.id=s.offering_id
LEFT JOIN registration.section_cancellations x ON x.section_id=s.id
CROSS JOIN LATERAL (
    SELECT s.current_enrollment AS active_count, EXISTS (
        SELECT 1 FROM registration.enrollments e WHERE e.section_id=s.id AND e.status='closed'
    ) AS has_results
) n;
CREATE INDEX enrollment_section_status ON registration.enrollments(section_id,status);

-- Phòng đào tạo lọc theo semester_id. Danh sách này chỉ phục vụ xem xét.
CREATE VIEW scheduling.underfilled_sections AS
SELECT v.*,v.min_enrollment-v.active_count AS missing_count
FROM scheduling.section_overview v WHERE v.underfilled;

-- Lịch sử phân biệt sinh viên tự hủy với trường hủy cả lớp.
ALTER TABLE audit.enrollment_history DROP CONSTRAINT enrollment_history_action_check,
    ADD CONSTRAINT enrollment_history_action_check
        CHECK (action IN ('register','switch_lab','switch_section','cancel','close','school_cancel'));
CREATE VIEW registration.affected_enrollments AS
SELECT x.section_id,h.old_lab_id AS lab_id,e.student_id,e.id AS enrollment_id,
       e.offering_id,x.confirmed_by,x.cancelled_at,x.reason
FROM registration.section_cancellations x JOIN audit.enrollment_history h ON h.old_section_id=x.section_id
JOIN registration.enrollments e ON e.id=h.enrollment_id WHERE h.action='school_cancel';

RESET search_path;

-- +goose Down
SET LOCAL search_path = pg_catalog, pg_temp;

DROP VIEW IF EXISTS registration.affected_enrollments;
DROP VIEW IF EXISTS scheduling.underfilled_sections;
DROP VIEW IF EXISTS scheduling.section_overview;
DROP TABLE IF EXISTS audit.enrollment_history;
DROP VIEW IF EXISTS audit.enrollment_count_mismatches;
DROP TRIGGER IF EXISTS reset_counts ON registration.enrollments;
DROP FUNCTION IF EXISTS registration.reset_enrollment_counts();
DROP TRIGGER IF EXISTS enrollment_counts ON registration.enrollments;
DROP FUNCTION IF EXISTS registration.sync_enrollment_count();
DROP TABLE IF EXISTS registration.enrollments;
DROP VIEW IF EXISTS scheduling.actual_meetings;
DROP TRIGGER IF EXISTS check_semester_length ON scheduling.semesters;
DROP FUNCTION IF EXISTS scheduling.guard_semester_weeks();
DROP TRIGGER IF EXISTS validate_skip ON scheduling.schedule_skips;
DROP FUNCTION IF EXISTS scheduling.validate_week_skip();
DROP TRIGGER IF EXISTS validate_weekly ON scheduling.section_schedules;
DROP FUNCTION IF EXISTS scheduling.validate_weekly_schedule();
DROP TABLE IF EXISTS scheduling.schedule_skips;
DROP TABLE IF EXISTS scheduling.section_schedules;
ALTER TABLE scheduling.course_offerings DROP CONSTRAINT IF EXISTS offering_in_semester;
DROP TRIGGER IF EXISTS class_period_order ON scheduling.class_periods;
DROP FUNCTION IF EXISTS scheduling.validate_class_period();
DROP TABLE IF EXISTS scheduling.class_periods;
DROP TABLE IF EXISTS scheduling.meetings;
DROP VIEW IF EXISTS scheduling.registration_options;
ALTER TABLE scheduling.lab_sections DROP COLUMN IF EXISTS current_enrollment;
ALTER TABLE scheduling.sections DROP COLUMN IF EXISTS current_enrollment;
DROP TABLE IF EXISTS registration.section_cancellations;

RESET search_path;
