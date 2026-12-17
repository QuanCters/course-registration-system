-- +goose Up
CREATE SCHEMA academic;
REVOKE ALL ON SCHEMA academic FROM PUBLIC;
COMMENT ON SCHEMA academic IS 'Khoa, ngành, chuyên ngành, khóa tuyển sinh, hồ sơ và thông tin học tập đầu vào.';
SET LOCAL search_path = pg_catalog, pg_temp;

CREATE TABLE academic.faculties (
    id          bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    code        text NOT NULL UNIQUE CHECK (btrim(code) <> ''),
    name        text NOT NULL CHECK (btrim(name) <> '')
);

CREATE TABLE academic.majors (
    id          bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    faculty_id  bigint NOT NULL REFERENCES academic.faculties(id),
    code        text NOT NULL UNIQUE CHECK (btrim(code) <> ''),
    name        text NOT NULL CHECK (btrim(name) <> '')
);
CREATE INDEX majors_by_faculty ON academic.majors(faculty_id);

CREATE TABLE academic.specializations (
    id          bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    major_id    bigint NOT NULL REFERENCES academic.majors(id),
    code        text NOT NULL CHECK (btrim(code) <> ''),
    name        text NOT NULL CHECK (btrim(name) <> ''),
    UNIQUE (major_id, code),
    -- Khóa đích để kiểm tra cả ngành lẫn chuyên ngành ở academic.students.
    UNIQUE (major_id, id)
);

CREATE TABLE academic.cohorts (
    id              bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    code            text NOT NULL UNIQUE CHECK (btrim(code) <> ''),
    admission_year  smallint NOT NULL CHECK (admission_year > 0)
);
COMMENT ON TABLE academic.cohorts IS 'Khóa tuyển sinh, ví dụ K25. Một năm có thể có nhiều khóa.';

CREATE TABLE academic.students (
    id                  bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    student_code        text NOT NULL UNIQUE CHECK (btrim(student_code) <> ''),
    full_name           text NOT NULL CHECK (btrim(full_name) <> ''),
    cohort_id           bigint NOT NULL REFERENCES academic.cohorts(id),
    major_id            bigint NOT NULL REFERENCES academic.majors(id),
    specialization_id   bigint,
    CONSTRAINT student_specialization_in_major
        FOREIGN KEY (major_id, specialization_id)
        REFERENCES academic.specializations(major_id, id)
);
-- FK đơn của major_id vẫn có hiệu lực khi specialization_id để trống.
CREATE INDEX students_by_major ON academic.students(major_id, specialization_id);
CREATE INDEX students_by_cohort ON academic.students(cohort_id);
COMMENT ON COLUMN academic.students.major_id IS 'Ngành chính duy nhất. Đăng ký môn tự do giữ nguyên cột này.';
COMMENT ON COLUMN academic.students.specialization_id IS 'Có thể để trống khi sinh viên chưa chọn chuyên ngành.';

CREATE TABLE academic.lecturers (
    id              bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    lecturer_code   text NOT NULL UNIQUE CHECK (btrim(lecturer_code) <> ''),
    full_name       text NOT NULL CHECK (btrim(full_name) <> ''),
    faculty_id      bigint NOT NULL REFERENCES academic.faculties(id)
);
CREATE INDEX lecturers_by_faculty ON academic.lecturers(faculty_id);

RESET search_path;

-- +goose Down
DROP SCHEMA IF EXISTS academic CASCADE;
