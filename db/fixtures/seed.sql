-- Chỉ chạy trong PostgreSQL thử nghiệm riêng, ngay sau tệp 01 và 02.
-- Mọi dữ liệu là giả lập. Tài khoản tải dùng phiên tạo sẵn, không có mật khẩu đăng nhập.
BEGIN;
SET LOCAL search_path = pg_catalog, pg_temp;
DO $$ BEGIN
 IF EXISTS (SELECT FROM academic.students) OR EXISTS (SELECT FROM iam.users) OR EXISTS (SELECT FROM scheduling.sections)
    OR EXISTS (SELECT FROM scheduling.semesters) THEN RAISE EXCEPTION 'Cần cơ sở dữ liệu thử nghiệm trống'; END IF;
END $$;
INSERT INTO academic.faculties(code,name) VALUES ('LOAD','Khoa thử nghiệm');
INSERT INTO academic.majors(code,name,faculty_id) VALUES ('LOAD','Ngành mẫu',1);
INSERT INTO academic.cohorts(code,admission_year) VALUES ('LOAD',2025);
INSERT INTO academic.students(student_code,full_name,cohort_id,major_id)
SELECT 'S'||n,'Sinh viên '||n,1,1 FROM generate_series(1,50000) n;
INSERT INTO iam.users(username,password_hash,student_id)
SELECT 'sv'||id,'$argon2id$disabled-fixture',id FROM academic.students ORDER BY id;
INSERT INTO iam.user_roles SELECT id,'student' FROM iam.users;
INSERT INTO scheduling.semesters(code,week1_monday,teaching_weeks,default_max_credits)
 VALUES ('LOAD-251','2025-09-01',15,21);
UPDATE registration.registration_periods SET opens_at=now()-interval '1 hour',closes_at=now()+interval '1 hour'
 WHERE phase='official';
INSERT INTO scheduling.class_periods VALUES (1,1,'07:00','07:50'),(1,2,'08:00','08:50'),(1,3,'09:00','09:50');
-- 500 lớp ban đầu. 150 lớp đích trên 150 môn khác nhau và một lớp tập trung.
INSERT INTO catalog.courses(code,name,credits,is_common) SELECT 'C'||i,'Môn '||i,3,true FROM generate_series(1,651) i;
INSERT INTO scheduling.course_offerings(course_id,semester_id) SELECT id,1 FROM catalog.courses ORDER BY id;
INSERT INTO scheduling.sections(offering_id,code,capacity,has_lab) SELECT id,'L'||id,120,id>500 FROM scheduling.course_offerings ORDER BY id;
INSERT INTO scheduling.lab_sections(section_id,code,capacity)
SELECT s.id,'TH'||g,40 FROM scheduling.sections s CROSS JOIN generate_series(1,3) g WHERE s.id>500 ORDER BY s.id,g;
INSERT INTO scheduling.section_schedules(section_id,iso_weekday,first_period,last_period,first_week,last_week)
SELECT id,CASE WHEN id<=500 THEN 1 ELSE 2 END,1,3,1,15 FROM scheduling.sections;
INSERT INTO scheduling.section_schedules(section_id,lab_id,iso_weekday,first_period,last_period,first_week,last_week)
SELECT section_id,id,3,1,3,1,15 FROM scheduling.lab_sections;
INSERT INTO registration.enrollments(student_id,offering_id,section_id,credits,is_free_elective)
SELECT id,1+(id-1)/100,1+(id-1)/100,3,false FROM academic.students ORDER BY id;
COMMIT;
ANALYZE;
