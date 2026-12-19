-- 03  |  Chạy trên CSDL thử nghiệm sau 01 và 02, với quyền chủ schema.
-- Toàn bộ dữ liệu mẫu được ROLLBACK. Các sequence ID có thể tăng.
-- Với psql, dùng tùy chọn -v ON_ERROR_STOP=1 để dừng ngay khi có lỗi.
BEGIN;
SET LOCAL search_path = pg_catalog, pg_temp;
SET LOCAL plpgsql.check_asserts = on;

-- Không sử dụng search_path của ứng dụng để tìm đối tượng nghiệp vụ.
DO $domains$
DECLARE ns text;
BEGIN
    FOREACH ns IN ARRAY ARRAY['academic','catalog','scheduling','policy','registration','iam','audit','api'] LOOP
        ASSERT to_regnamespace(ns) IS NOT NULL, 'Thiếu schema ' || ns;
    END LOOP;
    ASSERT NOT EXISTS (
        SELECT 1 FROM unnest(ARRAY[
            'academic.faculties', 'academic.majors', 'academic.specializations', 'academic.cohorts', 'academic.students', 'academic.lecturers', 'academic.student_completed_courses', 'academic.imported_course_attempts',
            'catalog.courses', 'catalog.course_majors', 'catalog.course_requirements',
            'scheduling.academic_years', 'scheduling.semesters', 'scheduling.course_offerings', 'scheduling.sections', 'scheduling.lab_sections', 'scheduling.meetings', 'scheduling.class_periods', 'scheduling.section_schedules', 'scheduling.schedule_skips',
            'policy.phase_permissions', 'policy.student_term_groups', 'policy.credit_limit_rules', 'policy.policy_versions',
            'registration.registration_periods', 'registration.enrollments', 'registration.section_cancellations',
            'iam.users', 'iam.roles', 'iam.permissions', 'iam.user_roles', 'iam.role_permissions', 'iam.user_sessions',
            'audit.registration_receipts', 'audit.enrollment_history', 'audit.client_request_outcomes'
        ]) q(name) WHERE to_regclass(q.name) IS NULL
    ), 'Sai vị trí bảng';
    ASSERT (SELECT count(*) = 18 AND bool_and(p.prosecdef AND
               coalesce(p.proconfig @> ARRAY['search_path=pg_catalog, pg_temp'],false))
        FROM pg_proc p WHERE p.pronamespace='api'::regnamespace AND p.prokind='f'),
        'Kiểm tra 18 hàm dịch vụ và search_path';
    ASSERT NOT EXISTS (
        SELECT FROM pg_proc p CROSS JOIN LATERAL aclexplode(coalesce(p.proacl,acldefault('f',p.proowner))) a
        WHERE p.pronamespace='api'::regnamespace AND a.grantee=0 AND a.privilege_type='EXECUTE'
    ), 'PUBLIC có quyền gọi API';
    RAISE NOTICE 'Đạt | 8 schema, 36 bảng, 18 hàm API và quyền thực thi';
END $domains$;

DO $test$
DECLARE
    faculty bigint; cs bigint; econ bigint; spec bigint; k25 bigint;
    s bigint; normal bigint; member bigint; outsider bigint;
    t1 bigint; t2 bigint; java bigint; intro bigint;
    off_java bigint; off_intro bigint; sec bigint; alt bigint; single_sec bigint;
    l1 bigint; l2 bigint; l3 bigint; other_lab bigint; en bigint; swap_id bigint;
    e2 bigint; offer_id bigint; course_key bigint; sec_key bigint;
    sec1 bigint; sec2 bigint; sec3 bigint; sec4 bigint; repeat_sec bigint;
    usage_row record; i integer;
BEGIN
    INSERT INTO academic.faculties(code,name) VALUES ('TEST-F','Khoa mẫu') RETURNING id INTO faculty;
    INSERT INTO academic.majors(faculty_id,code,name) VALUES (faculty,'TEST-CS','Khoa học máy tính') RETURNING id INTO cs;
    INSERT INTO academic.majors(faculty_id,code,name) VALUES (faculty,'TEST-EC','Kinh tế') RETURNING id INTO econ;
    INSERT INTO academic.specializations(major_id,code,name) VALUES (cs,'AI','Trí tuệ nhân tạo') RETURNING id INTO spec;
    INSERT INTO academic.cohorts(code,admission_year) VALUES ('TEST-K25',2025) RETURNING id INTO k25;
    BEGIN
        INSERT INTO academic.students(student_code,full_name,cohort_id,major_id,specialization_id)
        VALUES ('TEST-MISMATCH','Sai ngành',k25,econ,spec);
        RAISE EXCEPTION 'Không chặn chuyên ngành sai ngành chính';
    EXCEPTION WHEN foreign_key_violation THEN NULL;
    END;
    INSERT INTO academic.students(student_code,full_name,cohort_id,major_id,specialization_id)
    VALUES ('TEST-S','An',k25,cs,spec) RETURNING id INTO s;
    INSERT INTO academic.students(student_code,full_name,cohort_id,major_id)
    VALUES ('TEST-N','Bình',k25,cs) RETURNING id INTO normal;
    INSERT INTO academic.students(student_code,full_name,cohort_id,major_id)
    VALUES ('TEST-U','Uyên',k25,econ) RETURNING id INTO outsider;
    RAISE NOTICE 'Đạt | Một ngành chính, chuyên ngành tùy chọn và đúng ngành';

    INSERT INTO scheduling.semesters(code,default_max_credits) VALUES ('TEST-251',21) RETURNING id INTO t1;
    INSERT INTO scheduling.semesters(code,default_max_credits) VALUES ('TEST-252',18) RETURNING id INTO t2;
    INSERT INTO policy.credit_limit_rules(semester_id,priority,group_code,max_credits)
    VALUES (t1,20,'EXCELLENT',25), (t2,20,'EXCELLENT',23);
    INSERT INTO policy.student_term_groups(student_id,semester_id,group_code)
    VALUES (s,t1,'EXCELLENT'), (s,t2,'EXCELLENT');
    ASSERT policy.credit_limit(normal,t1)=21 AND policy.credit_limit(normal,t2)=18;
    ASSERT policy.credit_limit(s,t1)=25 AND policy.credit_limit(s,t2)=23;
    INSERT INTO policy.credit_limit_rules(semester_id,priority,cohort_id,major_id,max_credits)
    VALUES (t1,10,k25,cs,22);
    ASSERT policy.credit_limit(normal,t1)=22 AND policy.credit_limit(s,t1)=25 AND policy.credit_limit(outsider,t1)=21;
    INSERT INTO policy.credit_limit_rules(semester_id,priority,student_id,max_credits)
    VALUES (t1,30,normal,3);
    ASSERT policy.credit_limit(normal,t1)=3 AND policy.credit_limit(normal,t2)=18;
    RAISE NOTICE 'Đạt | Trần 251 = 21/25, 252 = 18/23 và thứ tự ưu tiên khi trùng điều kiện';

    INSERT INTO catalog.courses(code,name,credits) VALUES ('TEST-JAVA','Lập trình Java',3) RETURNING id INTO java;
    INSERT INTO catalog.course_majors(course_id,major_id) VALUES (java,cs);
    INSERT INTO catalog.courses(code,name,credits,is_common)
    VALUES ('TEST-INTRO','Nhập môn',3,true) RETURNING id INTO intro;
    INSERT INTO scheduling.course_offerings(course_id,semester_id) VALUES (java,t1) RETURNING id INTO off_java;
    INSERT INTO scheduling.course_offerings(course_id,semester_id) VALUES (intro,t1) RETURNING id INTO off_intro;
    INSERT INTO scheduling.sections(offering_id,code,capacity,has_lab)
    VALUES (off_java,'LT01',120,true) RETURNING id INTO sec;
    INSERT INTO scheduling.sections(offering_id,code,capacity,has_lab)
    VALUES (off_java,'LT02',40,true) RETURNING id INTO alt;
    INSERT INTO scheduling.sections(offering_id,code,capacity) VALUES (off_intro,'NM',20) RETURNING id INTO single_sec;
    INSERT INTO scheduling.lab_sections(section_id,code,capacity) VALUES (sec,'TH01',40) RETURNING id INTO l1;
    INSERT INTO scheduling.lab_sections(section_id,code,capacity) VALUES (sec,'TH02',40) RETURNING id INTO l2;
    INSERT INTO scheduling.lab_sections(section_id,code,capacity) VALUES (sec,'TH03',40) RETURNING id INTO l3;
    INSERT INTO scheduling.lab_sections(section_id,code,capacity) VALUES (alt,'TH04',40) RETURNING id INTO other_lab;
    ASSERT (SELECT count(*) FROM scheduling.registration_options WHERE section_id=sec)=3;
    ASSERT (SELECT count(*) FROM scheduling.registration_options WHERE section_id=single_sec AND lab_id IS NULL)=1;
    BEGIN
        PERFORM registration.register_section(s,sec,l1);
        RAISE EXCEPTION 'Cho đăng ký khi chưa mở';
    EXCEPTION WHEN SQLSTATE 'P1001' THEN NULL; END;
    UPDATE registration.registration_periods SET opens_at=now()-interval '1 day', closes_at=now()+interval '1 day'
    WHERE semester_id IN (t1,t2) AND phase='official';
    INSERT INTO catalog.course_requirements(course_id,related_course_id,requirement_type,group_no)
    VALUES (java,intro,'prerequisite',1);
    BEGIN
        PERFORM registration.register_section(s,sec,l1);
        RAISE EXCEPTION 'Thiếu tiên quyết vẫn đăng ký được';
    EXCEPTION WHEN SQLSTATE 'P1008' THEN NULL; END;
    INSERT INTO academic.student_completed_courses VALUES (s,intro,3,false),(normal,intro,3,false);
    BEGIN
        PERFORM registration.register_section(s,sec,NULL);
        RAISE EXCEPTION 'Thiếu nhóm TH';
    EXCEPTION WHEN SQLSTATE 'P1002' THEN NULL; END;
    BEGIN
        PERFORM registration.register_section(s,single_sec,l1);
        RAISE EXCEPTION 'Lớp đơn lại nhận nhóm TH';
    EXCEPTION WHEN SQLSTATE 'P1002' THEN NULL; END;
    BEGIN
        PERFORM registration.register_section(s,sec,other_lab);
        RAISE EXCEPTION 'Nhóm TH không thuộc lớp LT';
    EXCEPTION WHEN SQLSTATE 'P1003' THEN NULL; END;
    RAISE NOTICE 'Đạt | Kiểm tra thời gian, tiên quyết, lớp đơn và tổ hợp LT–TH cố định';

    INSERT INTO scheduling.meetings(section_id,lab_id,starts_at,ends_at) VALUES
       (sec,NULL,'2026-01-05 07:00+07','2026-01-05 09:00+07'),
       (sec,l1,'2026-01-06 07:00+07','2026-01-06 09:00+07'),
       (sec,l2,'2026-01-07 07:00+07','2026-01-07 09:00+07'),
       (sec,l3,'2026-01-05 09:00+07','2026-01-05 11:00+07'),
       (single_sec,NULL,'2026-01-07 08:00+07','2026-01-07 10:00+07');
    en := registration.register_section(s,sec,l1);
    BEGIN
        PERFORM registration.register_section(s,alt,other_lab);
        RAISE EXCEPTION 'Cho học hai lớp cùng môn trong kỳ';
    EXCEPTION WHEN SQLSTATE 'P1004' THEN NULL; END;
    PERFORM registration.register_section(s,single_sec);
    BEGIN
        PERFORM registration.register_section(s,sec,l2);
        RAISE EXCEPTION 'Bỏ qua trùng lịch khi đổi TH';
    EXCEPTION WHEN SQLSTATE 'P1007' THEN NULL; END;
    ASSERT (SELECT lab_id FROM registration.enrollments WHERE id=en)=l1;
    swap_id := registration.register_section(s,sec,l3);
    ASSERT swap_id=en AND policy.semester_usage(s,t1)=6;
    ASSERT (SELECT count(*) FROM audit.enrollment_history WHERE enrollment_id=en)=2;
    ASSERT (SELECT count(*) FROM registration.enrollments WHERE section_id=sec AND status='active')=1;
    PERFORM registration.register_section(normal,sec,l1);
    BEGIN
        PERFORM registration.register_section(normal,single_sec);
        RAISE EXCEPTION 'Cho vượt mức tín chỉ của từng sinh viên';
    EXCEPTION WHEN SQLSTATE 'P1009' THEN NULL; END;
    RAISE NOTICE 'Đạt | Đổi TH giữ mã, tính môn một lần, chặn trùng lịch và vượt tín chỉ';

    -- Hiện có 1 người ở TH01, 0 ở TH02 và 1 ở TH03.
    FOR i IN 1..118 LOOP
        INSERT INTO academic.students(student_code,full_name,cohort_id,major_id)
        VALUES ('TEST-LOAD-'||i,'Sinh viên '||i,k25,cs) RETURNING id INTO member;
        INSERT INTO academic.student_completed_courses VALUES (member,intro,3,false);
        IF i=118 THEN
            -- Khi còn chỗ LT nhưng TH01 đã đầy, An vẫn giữ chỗ ở TH03.
            BEGIN
                PERFORM registration.register_section(s,sec,l1);
                RAISE EXCEPTION 'Cho đổi vào nhóm đã đầy';
            EXCEPTION WHEN SQLSTATE 'P1006' THEN NULL; END;
            ASSERT (SELECT lab_id FROM registration.enrollments WHERE id=en)=l3;
        END IF;
        PERFORM registration.register_section(member,sec,CASE WHEN i<=39 THEN l1 WHEN i<=79 THEN l2 ELSE l3 END);
    END LOOP;
    ASSERT (SELECT count(*) FROM registration.enrollments WHERE section_id=sec AND status='active')=120;
    ASSERT (SELECT count(*) FROM (
        SELECT lab_id FROM registration.enrollments WHERE section_id=sec AND status='active'
        GROUP BY lab_id HAVING count(*)=40) z)=3;
    BEGIN
        PERFORM registration.register_section(outsider,sec,l3);
        RAISE EXCEPTION 'Nhận người thứ 121';
    EXCEPTION WHEN SQLSTATE 'P1005' THEN NULL; END;
    PERFORM registration.cancel_enrollment(s,en);
    ASSERT policy.semester_usage(s,t1)=3;
    ASSERT (SELECT count(*) FROM registration.enrollments WHERE section_id=sec AND status='active')=119;
    ASSERT (SELECT count(*) FROM registration.enrollments WHERE lab_id=l3 AND status='active')=39;
    PERFORM registration.register_section(s,sec,l3);
    RAISE NOTICE 'Đạt | LT 120, ba nhóm 40, từ chối người thứ 121, hủy và đăng ký lại';

    -- Bốn môn của ngành khác. Môn 2 mở hai kỳ để thử học cải thiện.
    FOR i IN 1..4 LOOP
        INSERT INTO catalog.courses(code,name,credits) VALUES ('TEST-E'||i,'Kinh tế '||i,3)
        RETURNING id INTO course_key;
        INSERT INTO catalog.course_majors VALUES (course_key,econ);
        INSERT INTO scheduling.course_offerings(course_id,semester_id)
        VALUES (course_key,CASE WHEN i<=2 THEN t1 ELSE t2 END) RETURNING id INTO offer_id;
        INSERT INTO scheduling.sections(offering_id,code,capacity) VALUES (offer_id,'01',30)
        RETURNING id INTO sec_key;
        IF i=1 THEN sec1:=sec_key;
        ELSIF i=2 THEN e2:=course_key; sec2:=sec_key;
        ELSIF i=3 THEN sec3:=sec_key;
        ELSE sec4:=sec_key;
        END IF;
    END LOOP;
    INSERT INTO scheduling.course_offerings(course_id,semester_id) VALUES (e2,t2) RETURNING id INTO offer_id;
    INSERT INTO scheduling.sections(offering_id,code,capacity) VALUES (offer_id,'01',30) RETURNING id INTO repeat_sec;

    -- Cùng môn 1 là môn đúng ngành của sinh viên Kinh tế và môn tự do của An.
    PERFORM registration.register_section(outsider,sec1);
    SELECT * INTO usage_row FROM policy.elective_usage(outsider);
    ASSERT usage_row.earned=0 AND usage_row.pending=0;
    en := registration.register_section(s,sec1);
    PERFORM registration.close_enrollment(en,true);
    en := registration.register_section(s,sec2);
    PERFORM registration.close_enrollment(en,true);
    SELECT * INTO usage_row FROM policy.elective_usage(s);
    ASSERT usage_row.earned=6 AND usage_row.pending=0;
    ASSERT policy.semester_usage(s,t1)=12;

    en := registration.register_section(s,sec3);
    SELECT * INTO usage_row FROM policy.elective_usage(s);
    ASSERT usage_row.earned=6 AND usage_row.pending=3;
    BEGIN
        PERFORM registration.register_section(s,sec4);
        RAISE EXCEPTION 'Hạn mức đã được giữ hết';
    EXCEPTION WHEN SQLSTATE 'P1011' THEN NULL; END;
    PERFORM registration.cancel_enrollment(s,en);
    SELECT * INTO usage_row FROM policy.elective_usage(s);
    ASSERT usage_row.earned=6 AND usage_row.pending=0 AND policy.semester_usage(s,t2)=0;
    en := registration.register_section(s,sec3);
    PERFORM registration.close_enrollment(en,false);
    SELECT * INTO usage_row FROM policy.elective_usage(s);
    ASSERT usage_row.earned=6 AND usage_row.pending=0 AND policy.semester_usage(s,t2)=3;
    en := registration.register_section(s,sec4);
    PERFORM registration.close_enrollment(en,true);
    SELECT * INTO usage_row FROM policy.elective_usage(s);
    ASSERT usage_row.earned=9 AND usage_row.pending=0;
    RAISE NOTICE 'Đạt | 6 tín chỉ kỳ trước và 3 tín chỉ kỳ sau. Hủy hoặc trượt trả lại hạn mức';

    en := registration.register_section(s,repeat_sec);
    SELECT * INTO usage_row FROM policy.elective_usage(s);
    ASSERT usage_row.earned=9 AND usage_row.pending=0 AND policy.semester_usage(s,t2)=9;
    PERFORM registration.close_enrollment(en,true);
    ASSERT (SELECT earned FROM policy.elective_usage(s))=9;
    ASSERT (SELECT count(*) FROM academic.student_completed_courses WHERE student_id=s AND course_id=e2)=1;
    RAISE NOTICE 'Đạt | Học cải thiện khi đủ 9 tín chỉ. Học kỳ tính thêm 3, tích lũy không tăng';

    -- Sinh viên mới có thể đăng ký 3 môn trong một kỳ.
    INSERT INTO academic.students(student_code,full_name,cohort_id,major_id)
    VALUES ('TEST-ONE-TERM','Hà',k25,cs) RETURNING id INTO member;
    PERFORM registration.register_section(member,sec3);
    PERFORM registration.register_section(member,sec4);
    PERFORM registration.register_section(member,repeat_sec);
    SELECT * INTO usage_row FROM policy.elective_usage(member);
    ASSERT usage_row.earned=0 AND usage_row.pending=9 AND policy.semester_usage(member,t2)=9;
    RAISE NOTICE 'Đạt | 9 tín chỉ tự do trong cùng kỳ vẫn là 0 tín chỉ đã đạt khi chưa có kết quả';
    ASSERT NOT EXISTS (SELECT 1 FROM policy.below_minimum(t1));
    UPDATE scheduling.semesters SET min_credits=6 WHERE id=t1;
    ASSERT EXISTS (SELECT 1 FROM policy.below_minimum(t1) b WHERE b.student_id=member AND b.registered_credits=0);
    ASSERT NOT EXISTS (SELECT 1 FROM policy.below_minimum(t1) b WHERE b.student_id IN (normal,s));
    RAISE NOTICE 'Đạt | Kiểm tra mức tối thiểu khi chốt kỳ, có cả người chưa đăng ký';
END $test$;

-- Mỗi quan hệ được khai báo từ môn muốn đăng ký tới môn cần xét.
DO $courses$
DECLARE
    f bigint; home bigint; other_major bigint; k bigint; sv bigint; sv2 bigint;
    term1 bigint; term2 bigint; a bigint; b bigint; c bigint; offer bigint;
    sec_a bigint; sec_b bigint; sec_c bigint; old_a bigint; ea bigint; eb bigint; ec bigint;
BEGIN
    INSERT INTO academic.faculties(code,name) VALUES ('REQ-TEST','Khoa thử nghiệm') RETURNING id INTO f;
    INSERT INTO academic.majors(faculty_id,code,name) VALUES (f,'REQ-M1','Ngành chính') RETURNING id INTO home;
    INSERT INTO academic.majors(faculty_id,code,name) VALUES (f,'REQ-M2','Ngành khác') RETURNING id INTO other_major;
    INSERT INTO academic.cohorts(code,admission_year) VALUES ('REQ-K',2025) RETURNING id INTO k;
    INSERT INTO academic.students(student_code,full_name,cohort_id,major_id)
    VALUES ('REQ-S1','Thanh',k,home) RETURNING id INTO sv;
    INSERT INTO academic.students(student_code,full_name,cohort_id,major_id)
    VALUES ('REQ-S2','Hà',k,home) RETURNING id INTO sv2;
    INSERT INTO scheduling.semesters(code,default_max_credits) VALUES ('REQ-251',21) RETURNING id INTO term1;
    INSERT INTO scheduling.semesters(code,default_max_credits) VALUES ('REQ-252',18) RETURNING id INTO term2;
    UPDATE registration.registration_periods SET opens_at=now()-interval '1 day', closes_at=now()+interval '1 day'
    WHERE semester_id IN (term1,term2) AND phase='official';
    INSERT INTO catalog.courses(code,name,credits,is_common) VALUES ('REQ-A','Môn A',3,true) RETURNING id INTO a;
    INSERT INTO catalog.courses(code,name,credits) VALUES ('REQ-B','Môn B',3) RETURNING id INTO b;
    INSERT INTO catalog.courses(code,name,credits) VALUES ('REQ-C','Môn C',4) RETURNING id INTO c;
    INSERT INTO catalog.course_majors VALUES (b,other_major),(c,home),(c,other_major);
    INSERT INTO scheduling.course_offerings(course_id,semester_id) VALUES (a,term1) RETURNING id INTO offer;
    INSERT INTO scheduling.sections(offering_id,code,capacity) VALUES (offer,'01',4) RETURNING id INTO old_a;
    INSERT INTO scheduling.course_offerings(course_id,semester_id) VALUES (a,term2) RETURNING id INTO offer;
    INSERT INTO scheduling.sections(offering_id,code,capacity) VALUES (offer,'01',4) RETURNING id INTO sec_a;
    INSERT INTO scheduling.course_offerings(course_id,semester_id) VALUES (b,term2) RETURNING id INTO offer;
    INSERT INTO scheduling.sections(offering_id,code,capacity) VALUES (offer,'01',4) RETURNING id INTO sec_b;
    INSERT INTO scheduling.course_offerings(course_id,semester_id) VALUES (c,term2) RETURNING id INTO offer;
    INSERT INTO scheduling.sections(offering_id,code,capacity) VALUES (offer,'01',4) RETURNING id INTO sec_c;

    INSERT INTO catalog.course_requirements VALUES (b,a,'corequisite',1),(c,a,'recommended',1);
    BEGIN
        INSERT INTO catalog.course_requirements VALUES (a,a,'prerequisite',1);
        RAISE EXCEPTION 'Cho phép môn tự tham chiếu';
    EXCEPTION WHEN check_violation THEN NULL; END;
    BEGIN
        INSERT INTO catalog.course_requirements VALUES (b,a,'recommended',1);
        RAISE EXCEPTION 'Có nhiều loại quan hệ cho cùng cặp cùng hướng';
    EXCEPTION WHEN unique_violation THEN NULL; END;

    -- A kỳ 251 chưa đạt và A đã hủy ở kỳ 252 đều không đủ cho B ở kỳ 252.
    PERFORM registration.register_section(sv,old_a);
    ea := registration.register_section(sv,sec_a);
    PERFORM registration.cancel_enrollment(sv,ea);
    BEGIN
        PERFORM registration.register_section(sv,sec_b);
        RAISE EXCEPTION 'Đã chấp nhận điều kiện song hành sai kỳ hoặc đã hủy';
    EXCEPTION WHEN SQLSTATE 'P1012' THEN NULL; END;
    ASSERT policy.semester_usage(sv,term2)=0;
    ea := registration.register_section(sv,sec_a);
    eb := registration.register_section(sv,sec_b);
    ASSERT (SELECT is_free_elective FROM registration.enrollments WHERE id=eb);
    ASSERT (SELECT pending FROM policy.elective_usage(sv))=3 AND policy.semester_usage(sv,term2)=6;
    BEGIN
        PERFORM registration.cancel_enrollment(sv,ea);
        RAISE EXCEPTION 'Đã cho hủy A trong khi B vẫn yêu cầu A';
    EXCEPTION WHEN SQLSTATE 'P1012' THEN NULL; END;
    ASSERT (SELECT status FROM registration.enrollments WHERE id=ea)='active';
    ASSERT (SELECT count(*) FROM audit.enrollment_history WHERE enrollment_id=ea)=1;
    PERFORM registration.cancel_enrollment(sv,eb);
    PERFORM registration.cancel_enrollment(sv,ea);
    ASSERT policy.semester_usage(sv,term2)=0 AND (SELECT pending FROM policy.elective_usage(sv))=0;
    RAISE NOTICE 'Đạt | Môn ngoài ngành được mở cho mọi sinh viên, vẫn kiểm tra song hành và bảo vệ khi hủy';

    -- Đã đạt A thì được chọn B độc lập, kể cả lúc hủy lớp cải thiện A.
    INSERT INTO academic.student_completed_courses VALUES (sv2,a,3,false);
    eb := registration.register_section(sv2,sec_b);
    ea := registration.register_section(sv2,sec_a);
    PERFORM registration.cancel_enrollment(sv2,ea);
    ASSERT (SELECT status FROM registration.enrollments WHERE id=eb)='active';
    PERFORM registration.cancel_enrollment(sv2,eb);
    RAISE NOTICE 'Đạt | Sinh viên đã đạt A không cần đăng ký lại A để học B';

    -- A đang học hoặc đã hủy chưa được xem là một lần học đã kết thúc.
    ASSERT EXISTS (SELECT 1 FROM policy.unmet_recommendations(sv,c) m WHERE m.course_id=a);
    BEGIN
        PERFORM registration.register_section(sv,sec_c);
        RAISE EXCEPTION 'Chưa từng học A vẫn qua điều kiện khuyến nghị';
    EXCEPTION WHEN SQLSTATE 'P1013' THEN NULL; END;
    ASSERT NOT EXISTS (SELECT 1 FROM policy.unmet_recommendations(sv2,c));
    -- Nguồn nhập lịch sử trước triển khai không cộng tín chỉ tích lũy.
    INSERT INTO academic.imported_course_attempts VALUES (sv,a);
    ASSERT NOT EXISTS (SELECT 1 FROM policy.unmet_recommendations(sv,c));
    ASSERT (SELECT earned FROM policy.elective_usage(sv))=0;
    DELETE FROM academic.imported_course_attempts WHERE student_id=sv AND course_id=a;
    -- Đã học A nhưng chưa đạt. Học C được, chưa đủ làm tiên quyết hoặc song hành.
    SELECT e.id INTO STRICT ea FROM registration.enrollments e
    WHERE e.student_id=sv AND e.section_id=old_a AND e.status='active';
    PERFORM registration.close_enrollment(ea,false);
    ASSERT NOT EXISTS (SELECT 1 FROM policy.unmet_recommendations(sv,c));
    ec := registration.register_section(sv,sec_c);
    ASSERT NOT (SELECT is_free_elective FROM registration.enrollments WHERE id=ec);
    ASSERT policy.semester_usage(sv,term2)=4;
    PERFORM registration.cancel_enrollment(sv,ec);
    BEGIN
        PERFORM registration.register_section(sv,sec_b);
        RAISE EXCEPTION 'A chưa đạt ở kỳ khác không thỏa điều kiện song hành';
    EXCEPTION WHEN SQLSTATE 'P1012' THEN NULL; END;
    UPDATE catalog.course_requirements SET requirement_type='prerequisite'
    WHERE course_id=c AND related_course_id=a;
    BEGIN
        PERFORM registration.register_section(sv,sec_c);
        RAISE EXCEPTION 'Từng học nhưng trượt chưa đủ điều kiện tiên quyết';
    EXCEPTION WHEN SQLSTATE 'P1008' THEN NULL; END;
    RAISE NOTICE 'Đạt | Phân biệt đã học và đã đạt. Môn thuộc nhiều ngành được phân loại đúng';

    -- Khi quan hệ có cả hai chiều, kiểm tra khi đã xử lý trọn cặp.
    INSERT INTO catalog.course_requirements VALUES (a,b,'corequisite',1);
    SET CONSTRAINTS registration.enrollment_corequisites DEFERRED;
    eb := registration.register_section(sv,sec_b);
    ea := registration.register_section(sv,sec_a);
    SET CONSTRAINTS registration.enrollment_corequisites IMMEDIATE;
    ASSERT policy.semester_usage(sv,term2)=6;
    SET CONSTRAINTS registration.enrollment_corequisites DEFERRED;
    PERFORM registration.cancel_enrollment(sv,ea);
    PERFORM registration.cancel_enrollment(sv,eb);
    SET CONSTRAINTS registration.enrollment_corequisites IMMEDIATE;
    ASSERT policy.semester_usage(sv,term2)=0;
    BEGIN
        SET CONSTRAINTS registration.enrollment_corequisites DEFERRED;
        PERFORM registration.register_section(sv,sec_a);
        SET CONSTRAINTS registration.enrollment_corequisites IMMEDIATE;
        RAISE EXCEPTION 'Đã bỏ qua môn song hành khi giao dịch thiếu một môn';
    EXCEPTION WHEN SQLSTATE 'P1012' THEN NULL; END;
    ASSERT policy.semester_usage(sv,term2)=0;
    RAISE NOTICE 'Đạt | Đăng ký và hủy trọn cặp song hành, từ chối giao dịch thiếu một môn';
END $courses$;

-- Kiểm tra qua cả hàm xem trước và thao tác đăng ký thật trên dữ liệu mẫu.
DO $logical$
DECLARE
    f bigint; major bigint; cohort bigint; term bigint; s bigint;
    a bigint; b bigint; c bigint; d bigint; offer bigint;
    sa bigint; sb bigint; sd bigint; ea bigint; eb bigint; ed bigint;
    mask integer; mode integer; ok boolean; accepted boolean; subject bigint;
BEGIN
    INSERT INTO academic.faculties(code,name) VALUES ('LOG-F','Khoa mẫu') RETURNING id INTO f;
    INSERT INTO academic.majors(faculty_id,code,name) VALUES (f,'LOG-M','Ngành mẫu') RETURNING id INTO major;
    INSERT INTO academic.cohorts(code,admission_year) VALUES ('LOG-K',2025) RETURNING id INTO cohort;
    INSERT INTO scheduling.semesters(code,default_max_credits) VALUES ('LOG-251',21) RETURNING id INTO term;
    UPDATE registration.registration_periods SET opens_at=now()-interval '1 day', closes_at=now()+interval '1 day'
    WHERE semester_id IN (term) AND phase='official';
    INSERT INTO catalog.courses(code,name,credits,is_common) VALUES ('LOG-A','Nhập môn lập trình',3,true) RETURNING id INTO a;
    INSERT INTO catalog.courses(code,name,credits,is_common) VALUES ('LOG-B','Kỹ thuật lập trình',3,true) RETURNING id INTO b;
    INSERT INTO catalog.courses(code,name,credits,is_common) VALUES ('LOG-C','Cấu trúc dữ liệu',3,true) RETURNING id INTO c;
    INSERT INTO catalog.courses(code,name,credits,is_common) VALUES ('LOG-D','Lập trình nâng cao',3,true) RETURNING id INTO d;
    FOREACH subject IN ARRAY ARRAY[a,b,d] LOOP
        INSERT INTO scheduling.course_offerings(course_id,semester_id) VALUES (subject,term) RETURNING id INTO offer;
        INSERT INTO scheduling.sections(offering_id,code,capacity) VALUES (offer,'LT',40) RETURNING id INTO sd;
        IF subject=a THEN sa:=sd; ELSIF subject=b THEN sb:=sd; END IF;
    END LOOP;

    BEGIN
        INSERT INTO catalog.course_requirements VALUES (d,a,'prerequisite',0);
        RAISE EXCEPTION 'Đã chấp nhận group_no bằng 0';
    EXCEPTION WHEN check_violation THEN NULL; END;
    BEGIN
        INSERT INTO catalog.course_requirements VALUES (d,a,'prerequisite',NULL);
        RAISE EXCEPTION 'Đã chấp nhận group_no để trống';
    EXCEPTION WHEN not_null_violation THEN NULL; END;

    -- Mỗi dạng điều kiện chạy đủ 8 tổ hợp. Các bit 1, 2, 4 đại diện A, B, C.
    FOR mode IN 1..3 LOOP
        DELETE FROM catalog.course_requirements WHERE course_id=d;
        IF mode=1 THEN
            -- A OR B
            INSERT INTO catalog.course_requirements VALUES (d,a,'prerequisite',1),(d,b,'prerequisite',1);
        ELSIF mode=2 THEN
            -- (A OR B) AND C
            INSERT INTO catalog.course_requirements VALUES
                (d,a,'prerequisite',1),(d,b,'prerequisite',1),(d,c,'prerequisite',2);
        ELSE
            -- (A AND B) OR C được lưu thành (A OR C) AND (B OR C).
            INSERT INTO catalog.course_requirements VALUES
                (d,a,'prerequisite',1),(d,c,'prerequisite',1),
                (d,b,'prerequisite',2),(d,c,'prerequisite',2);
        END IF;
        FOR mask IN 0..7 LOOP
            INSERT INTO academic.students(student_code,full_name,cohort_id,major_id)
            VALUES ('LOG-'||mode||'-'||mask,'Sinh viên mẫu',cohort,major) RETURNING id INTO s;
            IF (mask & 1)>0 THEN INSERT INTO academic.student_completed_courses VALUES (s,a,3,false); END IF;
            IF (mask & 2)>0 THEN INSERT INTO academic.student_completed_courses VALUES (s,b,3,false); END IF;
            IF (mask & 4)>0 THEN INSERT INTO academic.student_completed_courses VALUES (s,c,3,false); END IF;
            ok := CASE mode WHEN 1 THEN mask IN (1,2,3,5,6,7)
                            WHEN 2 THEN mask IN (5,6,7)
                            ELSE mask IN (3,4,5,6,7) END;
            ASSERT (NOT EXISTS (SELECT 1 FROM policy.unmet_requirement_groups(s,d,term))) = ok;
            IF mode=2 AND mask=0 THEN
                ASSERT (SELECT count(*) FROM policy.unmet_requirement_groups(s,d,term))=2;
            END IF;
            accepted:=true;
            BEGIN
                ed:=registration.register_section(s,sd);
            EXCEPTION WHEN SQLSTATE 'P1008' THEN accepted:=false;
            END;
            IF accepted IS DISTINCT FROM ok THEN
                RAISE EXCEPTION 'Kết quả sai cho dạng % ở tổ hợp %',mode,mask;
            END IF;
            IF accepted THEN PERFORM registration.cancel_enrollment(s,ed); END IF;
            ASSERT policy.semester_usage(s,term)=0;
        END LOOP;
    END LOOP;
    RAISE NOTICE 'Đạt | 24 tổ hợp của A OR B, (A OR B) AND C, (A AND B) OR C';

    -- A hoặc B song hành. Khi đã có cả hai, chỉ được hủy một trong hai.
    DELETE FROM catalog.course_requirements WHERE course_id=d;
    INSERT INTO catalog.course_requirements VALUES (d,a,'corequisite',1),(d,b,'corequisite',1);
    INSERT INTO academic.students(student_code,full_name,cohort_id,major_id)
    VALUES ('LOG-MIX','Hải',cohort,major) RETURNING id INTO s;
    ea:=registration.register_section(s,sa);
    eb:=registration.register_section(s,sb);
    ed:=registration.register_section(s,sd);
    PERFORM registration.cancel_enrollment(s,ea);
    BEGIN
        PERFORM registration.cancel_enrollment(s,eb);
        RAISE EXCEPTION 'Đã cho hủy lựa chọn song hành cuối cùng';
    EXCEPTION WHEN SQLSTATE 'P1012' THEN NULL; END;
    ASSERT (SELECT status FROM registration.enrollments WHERE id=eb)='active';
    ASSERT policy.semester_usage(s,term)=6;
    -- Có thể đổi B sang A ngay cả khi hủy B trước trong cùng một giao dịch.
    SET CONSTRAINTS registration.enrollment_corequisites DEFERRED;
    PERFORM registration.cancel_enrollment(s,eb);
    ea:=registration.register_section(s,sa);
    SET CONSTRAINTS registration.enrollment_corequisites IMMEDIATE;
    ASSERT policy.semester_usage(s,term)=6;
    PERFORM registration.cancel_enrollment(s,ed);
    PERFORM registration.cancel_enrollment(s,ea);
    RAISE NOTICE 'Đạt | Hủy một trong hai lựa chọn, giữ lựa chọn cuối, đổi môn trong cùng giao dịch';

    -- (đạt A OR song hành B) AND (đã học C OR đạt B).
    DELETE FROM catalog.course_requirements WHERE course_id=d;
    INSERT INTO catalog.course_requirements VALUES
        (d,a,'prerequisite',1),(d,b,'corequisite',1),(d,c,'recommended',2),(d,b,'prerequisite',2);
    eb:=registration.register_section(s,sb);
    ASSERT (SELECT array_agg(group_no) FROM policy.unmet_requirement_groups(s,d,term))=ARRAY[2];
    BEGIN
        PERFORM registration.register_section(s,sd);
        RAISE EXCEPTION 'Đăng ký B không đồng nghĩa với việc đã đạt B';
    EXCEPTION WHEN SQLSTATE 'P1008' THEN NULL; END;
    INSERT INTO academic.imported_course_attempts VALUES (s,c);
    ed:=registration.register_section(s,sd);
    INSERT INTO academic.student_completed_courses VALUES (s,a,3,false);
    PERFORM registration.cancel_enrollment(s,eb);
    ASSERT (SELECT status FROM registration.enrollments WHERE id=ed)='active';
    ASSERT NOT EXISTS (SELECT 1 FROM policy.unmet_requirement_groups(s,d,term));
    PERFORM registration.cancel_enrollment(s,ed);
    INSERT INTO academic.students(student_code,full_name,cohort_id,major_id)
    VALUES ('LOG-PASS','Linh',cohort,major) RETURNING id INTO s;
    INSERT INTO academic.student_completed_courses VALUES (s,b,3,false);
    ASSERT NOT EXISTS (SELECT 1 FROM policy.unmet_recommendations(s,d));
    PERFORM registration.register_section(s,sd);
    RAISE NOTICE 'Đạt | Nhóm kết hợp tiên quyết, khuyến nghị và song hành. Mỗi dòng được xét đúng loại';
END $logical$;

-- Dữ liệu thử cho năm học, ba đợt, lịch theo tiết và chuyển cả tổ hợp.
-- Mốc giờ và ngày minh họa có thể thay bằng khung giờ của trường.
SET LOCAL TIME ZONE 'UTC';
DO $calendar$
DECLARE
    yr smallint; t bigint; t2 bigint; ts bigint; anchor date:=date '2025-09-01';
    f bigint; prog bigint; k bigint; sv bigint; other_sv bigint;
    a bigint; b bigint; c bigint; offered bigint; alt_offered bigint;
    lt1 bigint; lt2 bigint; lt3 bigint; lt4 bigint; th1 bigint; th2 bigint;
    th3 bigint; th4 bigint; th5 bigint; th6 bigint; other_class bigint; clash bigint;
    weekly_id bigint; reg bigint; extra bigint; held bigint; moment timestamptz:=now();
BEGIN
    SELECT n INTO yr FROM generate_series(2025,2200) AS years(n)
    WHERE NOT EXISTS (SELECT 1 FROM scheduling.academic_years y WHERE y.start_year=n)
    ORDER BY n LIMIT 1;
    INSERT INTO scheduling.academic_years(start_year) VALUES (yr);
    INSERT INTO scheduling.semesters(code,academic_year_start,term_no,week1_monday,teaching_weeks,default_max_credits)
    VALUES ('CAL-251',yr,1,anchor,15,21) RETURNING id INTO t;
    INSERT INTO scheduling.semesters(code,academic_year_start,term_no,week1_monday,teaching_weeks,default_max_credits)
    VALUES ('CAL-252',yr,2,date '2026-01-05',15,18) RETURNING id INTO t2;
    INSERT INTO scheduling.semesters(code,academic_year_start,term_no,week1_monday,teaching_weeks,default_max_credits)
    VALUES ('CAL-253',yr,3,date '2026-06-01',8,9) RETURNING id INTO ts;
    ASSERT (SELECT count(*) FROM scheduling.semesters WHERE academic_year_start=yr AND term_type='regular')=2;
    ASSERT (SELECT term_type FROM scheduling.semesters WHERE id=ts)='summer';
    ASSERT (SELECT count(*) FROM registration.registration_periods WHERE semester_id IN(t,t2,ts))=9;
    BEGIN
        UPDATE scheduling.semesters SET week1_monday=anchor+1 WHERE id=t;
        RAISE EXCEPTION 'Chấp nhận tuần 1 bắt đầu sai thứ';
    EXCEPTION WHEN check_violation THEN NULL; END;
    BEGIN
        DELETE FROM registration.registration_periods WHERE semester_id=t AND phase='adjustment';
        RAISE EXCEPTION 'Mất một đợt của kỳ';
    EXCEPTION WHEN SQLSTATE 'P1015' THEN NULL; END;

    -- Mở chính thức, sau đó bổ sung, cuối cùng là điều chỉnh và hủy.
    UPDATE registration.registration_periods SET opens_at=moment-interval '1 day',closes_at=moment+interval '1 day'
        WHERE semester_id=t AND phase='official';
    UPDATE registration.registration_periods SET opens_at=moment+interval '1 day',closes_at=moment+interval '2 days'
        WHERE semester_id=t AND phase='supplementary';
    UPDATE registration.registration_periods SET opens_at=moment+interval '2 days',closes_at=moment+interval '3 days'
        WHERE semester_id=t AND phase='adjustment';
    BEGIN
        UPDATE registration.registration_periods SET opens_at=moment WHERE semester_id=t AND phase='supplementary';
        RAISE EXCEPTION 'Chấp nhận chồng đợt';
    EXCEPTION WHEN SQLSTATE 'P1015' THEN NULL; END;
    BEGIN
        UPDATE registration.registration_periods SET opens_at=moment-interval '3 days',closes_at=moment-interval '2 days'
        WHERE semester_id=t AND phase='adjustment';
        RAISE EXCEPTION 'Chấp nhận đảo thứ tự đợt';
    EXCEPTION WHEN SQLSTATE 'P1015' THEN NULL; END;
    BEGIN
        PERFORM registration.active_period(t2,'register');
        RAISE EXCEPTION 'Đợt để trống vẫn cho phép đăng ký';
    EXCEPTION WHEN SQLSTATE 'P1001' THEN NULL; END;
    RAISE NOTICE 'Đạt | Hai kỳ chính, một kỳ hè, đủ ba đợt mỗi kỳ. Đợt không chồng, tiếp giáp được';

    INSERT INTO academic.faculties(code,name) VALUES ('CAL-F','Khoa thử nghiệm') RETURNING id INTO f;
    INSERT INTO academic.majors(code,name,faculty_id) VALUES ('CAL-M','Ngành thử nghiệm',f) RETURNING id INTO prog;
    INSERT INTO academic.cohorts(code,admission_year) VALUES ('CAL-K',2025) RETURNING id INTO k;
    INSERT INTO academic.students(student_code,full_name,major_id,cohort_id)
        VALUES ('CAL-S','Minh',prog,k) RETURNING id INTO sv;
    INSERT INTO academic.students(student_code,full_name,major_id,cohort_id)
        VALUES ('CAL-U','An',prog,k) RETURNING id INTO other_sv;
    INSERT INTO catalog.courses(code,name,credits,is_common) VALUES ('CAL-A','Môn A',3,true) RETURNING id INTO a;
    INSERT INTO catalog.courses(code,name,credits,is_common) VALUES ('CAL-B','Môn B',3,true) RETURNING id INTO b;
    INSERT INTO catalog.courses(code,name,credits,is_common) VALUES ('CAL-C','Môn C',3,true) RETURNING id INTO c;
    INSERT INTO scheduling.course_offerings(semester_id,course_id) VALUES (t,a) RETURNING id INTO offered;
    INSERT INTO scheduling.sections(offering_id,code,capacity,has_lab) VALUES (offered,'LT1',2,true) RETURNING id INTO lt1;
    INSERT INTO scheduling.sections(offering_id,code,capacity,has_lab) VALUES (offered,'LT2',2,true) RETURNING id INTO lt2;
    INSERT INTO scheduling.sections(offering_id,code,capacity,has_lab) VALUES (offered,'LT3',1,true) RETURNING id INTO lt3;
    INSERT INTO scheduling.sections(offering_id,code,capacity,has_lab) VALUES (offered,'LT4',1,true) RETURNING id INTO lt4;
    INSERT INTO scheduling.lab_sections(section_id,code,capacity) VALUES (lt1,'TH1',1) RETURNING id INTO th1;
    INSERT INTO scheduling.lab_sections(section_id,code,capacity) VALUES (lt1,'TH2',1) RETURNING id INTO th2;
    INSERT INTO scheduling.lab_sections(section_id,code,capacity) VALUES (lt2,'TH3',1) RETURNING id INTO th3;
    INSERT INTO scheduling.lab_sections(section_id,code,capacity) VALUES (lt2,'TH4',1) RETURNING id INTO th4;
    INSERT INTO scheduling.lab_sections(section_id,code,capacity) VALUES (lt3,'TH5',1) RETURNING id INTO th5;
    INSERT INTO scheduling.lab_sections(section_id,code,capacity) VALUES (lt4,'TH6',1) RETURNING id INTO th6;
    INSERT INTO scheduling.course_offerings(semester_id,course_id) VALUES (t,b) RETURNING id INTO alt_offered;
    INSERT INTO scheduling.sections(offering_id,code,capacity) VALUES (alt_offered,'B1',10) RETURNING id INTO other_class;
    INSERT INTO scheduling.course_offerings(semester_id,course_id) VALUES (t,c) RETURNING id INTO alt_offered;
    INSERT INTO scheduling.sections(offering_id,code,capacity) VALUES (alt_offered,'C1',10) RETURNING id INTO clash;

    INSERT INTO scheduling.class_periods(semester_id,period_no,starts_at,ends_at) VALUES
        (t,1,'07:00','07:50'),(t,2,'07:55','08:45'),(t,3,'08:50','09:40'),(t,4,'09:40','10:30');
    BEGIN
        INSERT INTO scheduling.class_periods VALUES(t,5,'10:20','11:15');
        RAISE EXCEPTION 'Cho khai báo khung giờ tiết bị trùng';
    EXCEPTION WHEN SQLSTATE 'P1016' THEN NULL; END;
    INSERT INTO scheduling.section_schedules(section_id,iso_weekday,first_period,last_period,first_week,last_week)
        VALUES (lt1,1,1,3,1,15) RETURNING id INTO weekly_id;
    INSERT INTO scheduling.schedule_skips(schedule_id,week_no) VALUES (weekly_id,5),(weekly_id,10);
    ASSERT (SELECT array_agg(week_no ORDER BY week_no) FROM scheduling.actual_meetings WHERE section_id=lt1)
        = ARRAY[1,2,3,4,6,7,8,9,11,12,13,14,15];
    ASSERT (SELECT min(starts_at) FROM scheduling.actual_meetings WHERE section_id=lt1)='2025-09-01 07:00+07'::timestamptz;
    ASSERT (SELECT max(ends_at) FROM scheduling.actual_meetings WHERE section_id=lt1)='2025-12-08 09:40+07'::timestamptz;
    BEGIN
        INSERT INTO scheduling.schedule_skips VALUES (weekly_id,16,NULL);
        RAISE EXCEPTION 'Cho nghỉ tuần ngoài lịch';
    EXCEPTION WHEN SQLSTATE 'P1017' THEN NULL; END;
    BEGIN
        UPDATE scheduling.semesters SET teaching_weeks=14 WHERE id=t;
        RAISE EXCEPTION 'Thu ngắn học kỳ làm sai lịch đã lập';
    EXCEPTION WHEN SQLSTATE 'P1017' THEN NULL; END;
    -- B học bù đúng hai tuần A nghỉ. C học vào tuần 6 nên trùng A.
    INSERT INTO scheduling.meetings(section_id,starts_at,ends_at) VALUES
        (other_class,'2025-09-29 07:00+07','2025-09-29 09:40+07'),
        (other_class,'2025-11-03 07:00+07','2025-11-03 09:40+07'),
        (clash,'2025-10-06 09:00+07','2025-10-06 10:00+07');
    INSERT INTO scheduling.section_schedules(section_id,lab_id,iso_weekday,first_period,last_period,first_week,last_week)
    VALUES (lt2,NULL,2,1,3,1,15),(lt2,th3,3,1,3,1,15),(lt2,th4,1,4,4,1,15),
           (lt3,NULL,1,2,3,5,5),(lt4,NULL,4,1,3,1,15);
    reg:=registration.register_section(sv,lt1,th1);
    extra:=registration.register_section(sv,other_class);
    BEGIN
        PERFORM registration.register_section(sv,clash);
        RAISE EXCEPTION 'Không chặn trùng tuần 6';
    EXCEPTION WHEN SQLSTATE 'P1007' THEN NULL; END;
    ASSERT registration.switch_section(sv,reg,lt1,th2)=reg;
    PERFORM registration.cancel_enrollment(sv,extra);
    ASSERT (SELECT count(*) FROM audit.enrollment_history h JOIN registration.registration_periods w ON h.period_id=w.id
        WHERE w.phase='official' AND h.enrollment_id IN(reg,extra))=4;
    RAISE NOTICE 'Đạt | Thứ Hai tiết 1–3 nghỉ tuần 5, 10 còn 13 buổi. Cho học bù tuần nghỉ và chặn trùng tuần 6';

    -- Dịch mốc tương đối để chạy thử trong đợt bổ sung.
    UPDATE registration.registration_periods SET opens_at=moment-interval '3 days',closes_at=moment-interval '2 days'
        WHERE semester_id=t AND phase='official';
    UPDATE registration.registration_periods SET opens_at=moment-interval '1 day',closes_at=moment+interval '1 day'
        WHERE semester_id=t AND phase='supplementary';
    extra:=registration.register_section(sv,other_class);
    ASSERT registration.switch_section(sv,reg,lt1,th1)=reg;
    held:=registration.register_section(other_sv,lt4,th6);
    BEGIN
        PERFORM registration.switch_section(sv,reg,lt4,th6);
        RAISE EXCEPTION 'Đổi vào lớp chính đã đầy';
    EXCEPTION WHEN SQLSTATE 'P1005' THEN NULL; END;
    PERFORM registration.cancel_enrollment(other_sv,held);
    held:=registration.register_section(other_sv,lt2,th3);
    BEGIN
        PERFORM registration.switch_section(sv,reg,lt2,th3);
        RAISE EXCEPTION 'Đổi vào nhóm TH đã đầy';
    EXCEPTION WHEN SQLSTATE 'P1006' THEN NULL; END;
    BEGIN
        PERFORM registration.switch_section(sv,reg,lt3,th5);
        RAISE EXCEPTION 'Cho phép đổi vào lớp trùng lịch B';
    EXCEPTION WHEN SQLSTATE 'P1007' THEN NULL; END;
    ASSERT (SELECT section_id=lt1 AND lab_id=th1 AND status='active' FROM registration.enrollments WHERE id=reg);
    ASSERT (SELECT count(*) FROM audit.enrollment_history WHERE enrollment_id=reg)=3;
    RAISE NOTICE 'Đạt | Bổ sung cho đăng ký, đổi, hủy. Giữ nguyên chỗ cũ khi hết chỗ LT, TH hoặc trùng lịch';

    UPDATE registration.registration_periods SET opens_at=moment-interval '2 days',closes_at=moment-interval '1 day'
        WHERE semester_id=t AND phase='supplementary';
    UPDATE registration.registration_periods SET opens_at=moment-interval '1 day',closes_at=moment+interval '1 day'
        WHERE semester_id=t AND phase='adjustment';
    BEGIN
        PERFORM registration.register_section(sv,clash);
        RAISE EXCEPTION 'Cho đăng ký môn mới trong đợt cuối';
    EXCEPTION WHEN SQLSTATE 'P1014' THEN NULL; END;
    BEGIN
        PERFORM registration.switch_section(sv,reg,clash);
        RAISE EXCEPTION 'Chuyển sang môn khác để lách đợt cuối';
    EXCEPTION WHEN SQLSTATE 'P1018' THEN NULL; END;
    ASSERT registration.switch_section(sv,reg,lt2,th4)=reg;
    ASSERT (SELECT section_id=lt2 AND lab_id=th4 FROM registration.enrollments WHERE id=reg);
    ASSERT policy.semester_usage(sv,t)=6;
    ASSERT EXISTS (SELECT 1 FROM audit.enrollment_history h JOIN registration.registration_periods w ON w.id=h.period_id
        WHERE h.enrollment_id=reg AND action='switch_section' AND w.phase='adjustment'
          AND h.old_section_id=lt1 AND h.new_section_id=lt2 AND old_lab_id=th1 AND new_lab_id=th4);
    PERFORM registration.cancel_enrollment(sv,extra);
    BEGIN
        PERFORM registration.register_section(sv,other_class);
        RAISE EXCEPTION 'Cho đăng ký lại sau khi hủy ở đợt cuối';
    EXCEPTION WHEN SQLSTATE 'P1014' THEN NULL; END;
    ASSERT policy.semester_usage(sv,t)=3;
    UPDATE registration.registration_periods SET closes_at=moment WHERE semester_id=t AND phase='adjustment';
    BEGIN
        PERFORM registration.cancel_enrollment(sv,reg);
        RAISE EXCEPTION 'Cho hủy khi đợt đã đóng';
    EXCEPTION WHEN SQLSTATE 'P1001' THEN NULL; END;
    ASSERT (SELECT status='active' FROM registration.enrollments WHERE id=reg);
    RAISE NOTICE 'Đạt | Đợt cuối cho đổi nguyên tổ hợp và hủy, giữ mã và tín chỉ, chặn môn mới và ghi lịch sử';
END $calendar$;

-- Hai yêu cầu khác nhau tranh một chỗ. Không cấp lại suất cho người đã bị từ chối.
DO $receipts$
DECLARE
    f bigint; m bigint; k bigint; t bigint; a bigint; b bigint; c bigint;
    ofr bigint; sec bigint; r1 audit.registration_receipts%ROWTYPE;
    r2 audit.registration_receipts%ROWTYPE; r3 audit.registration_receipts%ROWTYPE;
BEGIN
    INSERT INTO academic.faculties(code,name) VALUES ('TURN-F','Khoa mẫu') RETURNING id INTO f;
    INSERT INTO academic.majors(code,name,faculty_id) VALUES ('TURN-M','Ngành mẫu',f) RETURNING id INTO m;
    INSERT INTO academic.cohorts(code,admission_year) VALUES ('TURN-K',2025) RETURNING id INTO k;
    INSERT INTO academic.students(student_code,full_name,cohort_id,major_id)
        VALUES ('TURN-A','An',k,m) RETURNING id INTO a;
    INSERT INTO academic.students(student_code,full_name,cohort_id,major_id)
        VALUES ('TURN-B','Bình',k,m) RETURNING id INTO b;
    INSERT INTO scheduling.semesters(code,default_max_credits) VALUES ('TURN-251',21) RETURNING id INTO t;
    UPDATE registration.registration_periods SET opens_at=now()-interval '1 hour',closes_at=now()+interval '1 hour'
        WHERE semester_id=t AND phase='official';
    INSERT INTO catalog.courses(code,name,credits,is_common) VALUES ('TURN-C','Môn mẫu',3,true) RETURNING id INTO c;
    INSERT INTO scheduling.course_offerings(course_id,semester_id) VALUES (c,t) RETURNING id INTO ofr;
    INSERT INTO scheduling.sections(offering_id,code,capacity) VALUES (ofr,'01',1) RETURNING id INTO sec;
    r1:=registration.request_section(a,sec);
    r2:=registration.request_section(b,sec);
    ASSERT r1.accepted AND r1.turn_no < r2.turn_no AND r2.result_code='P1005';
    ASSERT NOT r2.accepted AND r2.enrollment_id IS NULL;
    ASSERT (SELECT count(*) FROM registration.enrollments WHERE section_id=sec)=1;
    PERFORM registration.cancel_enrollment(a,r1.enrollment_id);
    ASSERT NOT EXISTS (SELECT 1 FROM registration.enrollments WHERE section_id=sec AND status='active');
    ASSERT (SELECT NOT accepted FROM audit.registration_receipts WHERE turn_no=r2.turn_no);
    r3:=registration.request_section(b,sec);
    ASSERT r3.accepted AND r3.turn_no>r2.turn_no AND policy.semester_usage(b,t)=3;
    RAISE NOTICE 'Đạt | Có kết quả ngay. Đầy thì từ chối, chỗ trống sau đó chỉ cấp cho lần yêu cầu mới';
END $receipts$;

-- Phòng đào tạo xem danh sách rồi xác nhận hủy lớp chính và toàn bộ nhóm TH.
-- Sinh viên đã tự hủy, hoặc chuyển lớp trước đó, không bị tính là trường hủy.
DO $school$
DECLARE
    f bigint; m bigint; outside bigint; k bigint; t bigint; a bigint; b bigint; c bigint;
    course_key bigint; ofr bigint; main bigint; target bigint; empty_class bigint;
    g1 bigint; g2 bigint; g3 bigint; e1 bigint; e2 bigint; e3 bigint; n int;
    r audit.registration_receipts%ROWTYPE;
BEGIN
    INSERT INTO academic.faculties(code,name) VALUES ('SCH-F','Khoa mẫu') RETURNING id INTO f;
    INSERT INTO academic.majors(code,name,faculty_id) VALUES ('SCH-M','Ngành mẫu',f) RETURNING id INTO m;
    INSERT INTO academic.majors(code,name,faculty_id) VALUES ('SCH-N','Ngành khác',f) RETURNING id INTO outside;
    INSERT INTO academic.cohorts(code,admission_year) VALUES ('SCH-K',2025) RETURNING id INTO k;
    INSERT INTO academic.students(student_code,full_name,cohort_id,major_id)
        VALUES ('SCH-A','An',k,m) RETURNING id INTO a;
    INSERT INTO academic.students(student_code,full_name,cohort_id,major_id)
        VALUES ('SCH-B','Bình',k,m) RETURNING id INTO b;
    INSERT INTO academic.students(student_code,full_name,cohort_id,major_id)
        VALUES ('SCH-C','Châu',k,m) RETURNING id INTO c;
    INSERT INTO scheduling.semesters(code,default_max_credits) VALUES ('SCH-251',21) RETURNING id INTO t;
    UPDATE registration.registration_periods SET opens_at=now()-interval '1 hour',closes_at=now()+interval '1 hour'
        WHERE semester_id=t AND phase='official';
    INSERT INTO catalog.courses(code,name,credits) VALUES ('SCH-MH','Môn tự do',3) RETURNING id INTO course_key;
    INSERT INTO catalog.course_majors(course_id,major_id) VALUES(course_key,outside);
    INSERT INTO scheduling.course_offerings(course_id,semester_id) VALUES (course_key,t) RETURNING id INTO ofr;
    INSERT INTO scheduling.sections(offering_id,code,capacity,min_enrollment,has_lab)
        VALUES(ofr,'LT01',6,3,true) RETURNING id INTO main;
    INSERT INTO scheduling.sections(offering_id,code,capacity) VALUES(ofr,'LT02',5) RETURNING id INTO target;
    INSERT INTO scheduling.sections(offering_id,code,capacity,min_enrollment)
        VALUES(ofr,'LT03',5,2) RETURNING id INTO empty_class;
    INSERT INTO scheduling.lab_sections(section_id,code,capacity) VALUES (main,'TH01',2) RETURNING id INTO g1;
    INSERT INTO scheduling.lab_sections(section_id,code,capacity) VALUES (main,'TH02',2) RETURNING id INTO g2;
    INSERT INTO scheduling.lab_sections(section_id,code,capacity) VALUES (main,'TH03',2) RETURNING id INTO g3;
    BEGIN
        UPDATE scheduling.sections SET min_enrollment=7 WHERE id=main;
        RAISE EXCEPTION 'Sĩ số tối thiểu cao hơn sức chứa';
    EXCEPTION WHEN check_violation THEN NULL; END;
    BEGIN
        PERFORM registration.cancel_underfilled_section(target,'PDT-01');
        RAISE EXCEPTION 'Hủy lớp chưa có ngưỡng';
    EXCEPTION WHEN SQLSTATE 'P1022' THEN NULL; END;
    ASSERT registration.cancel_underfilled_section(empty_class,'PDT-01')=0;
    ASSERT NOT EXISTS (SELECT FROM scheduling.registration_options WHERE section_id=empty_class);
    e1:=registration.register_section(a,main,g1);
    e2:=registration.register_section(b,main,g2);
    ASSERT (SELECT active_count=2 AND missing_count=1 FROM scheduling.underfilled_sections WHERE section_id=main);
    ASSERT (SELECT count(*) FROM scheduling.registration_options WHERE section_id=main)=3;
    e3:=registration.register_section(c,main,g3);
    ASSERT NOT EXISTS (SELECT FROM scheduling.underfilled_sections WHERE section_id=main);
    BEGIN
        PERFORM registration.cancel_underfilled_section(main,'PDT-01');
        RAISE EXCEPTION 'Cán bộ vẫn hủy được lớp đã đủ sĩ số';
    EXCEPTION WHEN SQLSTATE 'P1022' THEN NULL; END;
    ASSERT (SELECT count(*) FROM registration.enrollments WHERE section_id=main AND status='active')=3;
    PERFORM registration.cancel_enrollment(c,e3);
    ASSERT (SELECT pending FROM policy.elective_usage(a))=3;
    ASSERT policy.semester_usage(a,t)=3;
    RAISE NOTICE 'Đạt | Đếm sinh viên theo lớp chính, tự cập nhật danh sách và kiểm tra lại khi xác nhận';

    -- Chuyển thời gian mô phỏng sang đợt điều chỉnh.
    UPDATE registration.registration_periods SET opens_at=now()-interval '4 days',closes_at=now()-interval '3 days'
        WHERE semester_id=t AND phase='official';
    UPDATE registration.registration_periods SET opens_at=now()-interval '2 days',closes_at=now()-interval '1 day'
        WHERE semester_id=t AND phase='supplementary';
    UPDATE registration.registration_periods SET opens_at=now()-interval '1 hour',closes_at=now()+interval '1 hour'
        WHERE semester_id=t AND phase='adjustment';
    n:=registration.cancel_underfilled_section(main,'PDT-02');
    ASSERT n=2;
    ASSERT (SELECT size_at_review=2 AND minimum_at_review=3 AND confirmed_by='PDT-02'
            FROM registration.section_cancellations WHERE section_id=main);
    ASSERT (SELECT count(*) FROM registration.affected_enrollments WHERE section_id=main)=2;
    ASSERT NOT EXISTS (SELECT FROM registration.affected_enrollments WHERE enrollment_id=e3);
    ASSERT (SELECT count(*) FROM registration.enrollments WHERE section_id=main AND status='cancelled')=3;
    ASSERT NOT EXISTS (SELECT FROM scheduling.registration_options WHERE section_id=main);
    ASSERT NOT EXISTS (SELECT FROM scheduling.underfilled_sections WHERE section_id=main);
    ASSERT (SELECT remaining_seats=0 FROM scheduling.section_overview WHERE section_id=main);
    ASSERT (SELECT count(*) FROM scheduling.lab_sections WHERE section_id=main)=3;
    ASSERT policy.semester_usage(a,t)=0 AND policy.semester_usage(b,t)=0;
    ASSERT (SELECT pending=0 AND earned=0 FROM policy.elective_usage(a));
    r:=registration.request_section(a,main,g1);
    ASSERT NOT r.accepted AND r.result_code='P1021';
    r:=registration.request_section(a,target);
    ASSERT NOT r.accepted AND r.result_code='P1014';
    r:=registration.request_section(a,target,NULL,e1);
    ASSERT NOT r.accepted AND r.result_code='P1018';
    BEGIN
        PERFORM registration.cancel_underfilled_section(main,'PDT-02');
        RAISE EXCEPTION 'Ghi nhận hủy trùng';
    EXCEPTION WHEN SQLSTATE 'P1021' THEN NULL; END;
    ASSERT (SELECT count(*) FROM audit.enrollment_history WHERE enrollment_id=e1 AND action='school_cancel')=1;
    RAISE NOTICE 'Đạt | Phòng đào tạo hủy cả lớp và nhóm TH, trả tín chỉ, không chọn lại hoặc đổi bằng đăng ký đã hủy ở đợt cuối';
    UPDATE registration.registration_periods SET opens_at=now()+interval '2 days',closes_at=now()+interval '3 days'
        WHERE semester_id=t AND phase='adjustment';
    UPDATE registration.registration_periods SET opens_at=now()-interval '1 day',closes_at=now()+interval '1 day'
        WHERE semester_id=t AND phase='supplementary';
    r:=registration.request_section(a,target);
    ASSERT r.accepted AND r.enrollment_id<>e1 AND policy.semester_usage(a,t)=3;
    ASSERT (SELECT pending FROM policy.elective_usage(a))=3;
    r:=registration.request_section(a,main,g2,r.enrollment_id);
    ASSERT NOT r.accepted AND r.result_code='P1021';
    ASSERT (SELECT count(*) FROM registration.enrollments WHERE student_id=a AND section_id=target AND status='active')=1;
    RAISE NOTICE 'Đạt | Đợt bổ sung cho đăng ký lớp khác còn chỗ, không tự chuyển và không quay lại lớp đã hủy';
END $school$;

-- B cần (song hành A OR đã đạt C). Trường hủy A, giữ B và chỉ đưa
-- những sinh viên thực sự không còn lựa chọn hợp lệ vào danh sách xử lý.
DO $review$
DECLARE
    f bigint; m bigint; k bigint; t bigint; sa bigint; sb bigint; sc bigint;
    a bigint; b bigint; c bigint; oa bigint; ob bigint;
    aa bigint; aa2 bigint; bb bigint; x bigint; y bigint; z bigint;
    notice_row audit.registration_receipts%ROWTYPE;
BEGIN
    INSERT INTO academic.faculties(code,name) VALUES ('REV-F','Khoa mẫu') RETURNING id INTO f;
    INSERT INTO academic.majors(code,name,faculty_id) VALUES ('REV-M','Ngành mẫu',f) RETURNING id INTO m;
    INSERT INTO academic.cohorts(code,admission_year) VALUES ('REV-K',2025) RETURNING id INTO k;
    INSERT INTO academic.students(student_code,full_name,cohort_id,major_id)
        VALUES ('REV-S1','An',k,m) RETURNING id INTO sa;
    INSERT INTO academic.students(student_code,full_name,cohort_id,major_id)
        VALUES ('REV-S2','Bình',k,m) RETURNING id INTO sb;
    INSERT INTO academic.students(student_code,full_name,cohort_id,major_id)
        VALUES ('REV-S3','Minh',k,m) RETURNING id INTO sc;
    INSERT INTO scheduling.semesters(code,default_max_credits) VALUES ('REV-251',21) RETURNING id INTO t;
    UPDATE registration.registration_periods SET opens_at=now()-interval '1 hour',closes_at=now()+interval '1 hour'
        WHERE semester_id=t AND phase='supplementary';
    INSERT INTO catalog.courses(code,name,credits,is_common) VALUES ('REV-A','Môn A',3,true) RETURNING id INTO a;
    INSERT INTO catalog.courses(code,name,credits,is_common) VALUES ('REV-B','Môn B',4,true) RETURNING id INTO b;
    INSERT INTO catalog.courses(code,name,credits,is_common) VALUES ('REV-C','Môn C',2,true) RETURNING id INTO c;
    INSERT INTO scheduling.course_offerings(course_id,semester_id) VALUES (a,t) RETURNING id INTO oa;
    INSERT INTO scheduling.course_offerings(course_id,semester_id) VALUES (b,t) RETURNING id INTO ob;
    INSERT INTO scheduling.sections(offering_id,code,capacity,min_enrollment) VALUES (oa,'A1',40,10) RETURNING id INTO aa;
    INSERT INTO scheduling.sections(offering_id,code,capacity) VALUES (oa,'A2',40) RETURNING id INTO aa2;
    INSERT INTO scheduling.sections(offering_id,code,capacity) VALUES (ob,'B1',40) RETURNING id INTO bb;
    INSERT INTO catalog.course_requirements VALUES (b,a,'corequisite',1),(b,c,'prerequisite',1);
    INSERT INTO academic.student_completed_courses VALUES (sb,c,2,false);
    x:=registration.register_section(sa,aa);
    y:=registration.register_section(sa,bb);
    PERFORM registration.register_section(sb,aa);
    z:=registration.register_section(sb,bb);
    PERFORM registration.register_section(sc,aa);
    PERFORM registration.register_section(sc,bb);
    BEGIN
        PERFORM registration.cancel_enrollment(sa,x);
        RAISE EXCEPTION 'Hủy cá nhân đã bỏ qua song hành';
    EXCEPTION WHEN SQLSTATE 'P1012' THEN NULL; END;
    ASSERT NOT EXISTS(SELECT FROM registration.corequisite_reviews WHERE semester_id=t);
    ASSERT registration.cancel_underfilled_section(aa,'PDT-03')=3;
    ASSERT (SELECT active_count FROM scheduling.section_overview WHERE section_id=bb)=3;
    ASSERT (SELECT count(*) FROM registration.corequisite_reviews WHERE semester_id=t)=2;
    ASSERT EXISTS (SELECT FROM registration.corequisite_reviews WHERE enrollment_id=y AND cancelled_section_ids=ARRAY[aa]);
    ASSERT NOT EXISTS (SELECT FROM registration.corequisite_reviews WHERE enrollment_id=z);
    ASSERT policy.semester_usage(sa,t)=4 AND policy.semester_usage(sb,t)=4;
    ASSERT (SELECT status FROM registration.enrollments WHERE id=y)='active';
    -- Đợt bổ sung còn mở nên An có thể tự chọn lớp khác của A.
    notice_row:=registration.request_section(sa,aa2);
    ASSERT notice_row.accepted;
    ASSERT NOT EXISTS (SELECT FROM registration.corequisite_reviews WHERE student_id=sa);
    ASSERT policy.semester_usage(sa,t)=7;
    ASSERT (SELECT count(*) FROM registration.corequisite_reviews WHERE semester_id=t)=1;
    -- Khi sang đợt cuối, Minh vẫn giữ B nhưng không thể chọn lại A.
    UPDATE registration.registration_periods SET opens_at=now()-interval '3 hours',closes_at=now()-interval '2 hours'
        WHERE semester_id=t AND phase='supplementary';
    UPDATE registration.registration_periods SET opens_at=now()-interval '1 hour',closes_at=now()+interval '1 hour'
        WHERE semester_id=t AND phase='adjustment';
    notice_row:=registration.request_section(sc,aa2);
    ASSERT NOT notice_row.accepted AND notice_row.result_code='P1014';
    ASSERT EXISTS (SELECT FROM registration.corequisite_reviews WHERE student_id=sc AND section_id=bb);
    ASSERT policy.semester_usage(sc,t)=4;
    INSERT INTO academic.student_completed_courses VALUES (sc,c,2,false);
    ASSERT NOT EXISTS (SELECT FROM registration.corequisite_reviews WHERE semester_id=t);
    RAISE NOTICE 'Đạt | Giữ B khi trường hủy A, xét đầy đủ OR, tự bỏ cảnh báo sau khi đủ điều kiện. Tự hủy vẫn bị kiểm tra';
END $review$;

-- Kiểm thử số chỗ, phiên, RBAC và thay chính sách mà không sửa Go.
DO $scale$
DECLARE
    f bigint; m bigint; m2 bigint; k bigint; t bigint; s bigint; s2 bigint;
    c bigint; off_id bigint; a bigint; b bigint; g1 bigint; g2 bigint; g3 bigint;
    uid bigint; suid bigint; admin_id bigint; staff_id bigint;
    id1 bigint; id2 bigint; auth bytea:=sha256(convert_to('fixture-user','UTF8'));
    other_auth bytea:=sha256(convert_to('fixture-other','UTF8'));
    adm bytea:=sha256(convert_to('fixture-admin','UTF8'));
    pdt bytea:=sha256(convert_to('fixture-registrar','UTF8'));
    r record;
BEGIN
    INSERT INTO academic.faculties(code,name) VALUES ('RB-F','Khoa mẫu') RETURNING id INTO f;
    INSERT INTO academic.majors(code,name,faculty_id) VALUES ('RB-M','Ngành chính',f) RETURNING id INTO m;
    INSERT INTO academic.majors(code,name,faculty_id) VALUES ('RB-N','Ngành khác',f) RETURNING id INTO m2;
    INSERT INTO academic.cohorts(code,admission_year) VALUES ('RB-K',2025) RETURNING id INTO k;
    INSERT INTO academic.students(student_code,full_name,cohort_id,major_id)
        VALUES ('RB-A','An',k,m) RETURNING id INTO s;
    INSERT INTO academic.students(student_code,full_name,cohort_id,major_id)
        VALUES ('RB-B','Bình',k,m) RETURNING id INTO s2;
    INSERT INTO scheduling.semesters(code,default_max_credits) VALUES ('RB-251',21) RETURNING id INTO t;
    UPDATE registration.registration_periods SET opens_at=now()-interval '1 hour',closes_at=now()+interval '1 hour'
        WHERE semester_id=t AND phase='official';
    INSERT INTO catalog.courses(code,name,credits) VALUES ('RB-C','Tự do',3) RETURNING id INTO c;
    INSERT INTO catalog.course_majors VALUES(c,m2);
    INSERT INTO scheduling.course_offerings(course_id,semester_id) VALUES (c,t) RETURNING id INTO off_id;
    INSERT INTO scheduling.sections(offering_id,code,capacity,min_enrollment,has_lab) VALUES (off_id,'A',4,3,true) RETURNING id INTO a;
    INSERT INTO scheduling.sections(offering_id,code,capacity,min_enrollment,has_lab) VALUES (off_id,'B',4,3,true) RETURNING id INTO b;
    INSERT INTO scheduling.lab_sections(section_id,code,capacity) VALUES (a,'01',2) RETURNING id INTO g1;
    INSERT INTO scheduling.lab_sections(section_id,code,capacity) VALUES (a,'02',2) RETURNING id INTO g2;
    INSERT INTO scheduling.lab_sections(section_id,code,capacity) VALUES (b,'03',4) RETURNING id INTO g3;
    -- Các chuỗi bên dưới là dữ liệu mẫu không dùng được để đăng nhập.
    INSERT INTO iam.users(username,password_hash,student_id) VALUES ('rb_an','$argon2id$test-only',s) RETURNING id INTO uid;
    INSERT INTO iam.users(username,password_hash,student_id) VALUES ('rb_binh','$argon2id$test-only',s2) RETURNING id INTO suid;
    INSERT INTO iam.users(username,password_hash) VALUES ('rb_pdt','$argon2id$test-only') RETURNING id INTO staff_id;
    INSERT INTO iam.users(username,password_hash) VALUES ('rb_admin','$argon2id$test-only') RETURNING id INTO admin_id;
    INSERT INTO iam.user_roles VALUES (uid,'student'),(suid,'student'),(admin_id,'admin'),(staff_id,'registrar');
    PERFORM api.open_session(uid,1,auth);
    PERFORM api.open_session(suid,1,other_auth);
    PERFORM api.open_session(admin_id,1,adm);
    PERFORM api.open_session(staff_id,1,pdt);
    BEGIN
        INSERT INTO iam.users(username,password_hash) VALUES ('RB_AN','$argon2id$test-only');
        RAISE EXCEPTION 'Không chặn trùng tên tài khoản';
    EXCEPTION WHEN unique_violation THEN NULL; END;
    BEGIN
        PERFORM api.set_role(auth,uid,'admin',true);
        RAISE EXCEPTION 'Sinh viên tự cấp quyền';
    EXCEPTION WHEN insufficient_privilege THEN NULL; END;
    PERFORM api.set_role(adm,uid,'student',false);
    BEGIN
        PERFORM api.request_section(auth,a,g1);
        RAISE EXCEPTION 'Chưa thu hồi quyền';
    EXCEPTION WHEN insufficient_privilege THEN NULL; END;
    PERFORM api.set_role(adm,uid,'student',true);
    INSERT INTO policy.policy_versions VALUES ('test-cap-2',2,true,now());
    UPDATE scheduling.semesters SET policy_code='test-cap-2' WHERE id=t;
    SELECT * INTO STRICT r FROM api.request_section(auth,a,g1);
    ASSERT NOT r.accepted AND r.result_code='P1011' AND r.policy_code='test-cap-2';
    ASSERT (SELECT current_enrollment FROM scheduling.sections WHERE id=a)=0;
    UPDATE scheduling.semesters SET policy_code='v1' WHERE id=t;
    SELECT * INTO STRICT r FROM api.request_section(auth,a,g1);
    ASSERT r.accepted AND r.policy_code='v1';
    id1:=r.enrollment_id;
    ASSERT (SELECT current_enrollment FROM scheduling.sections WHERE id=a)=1;
    ASSERT (SELECT current_enrollment FROM scheduling.lab_sections WHERE id=g1)=1;
    ASSERT (SELECT available_seats FROM scheduling.registration_options WHERE lab_id=g1)=1;
    RAISE NOTICE 'Đạt | Quyền theo vai trò, định danh từ phiên, thay hạn mức qua chính sách và lưu phiên bản vào biên nhận';
    BEGIN
        PERFORM api.cancel_enrollment(other_auth,id1);
        RAISE EXCEPTION 'Cho hủy đăng ký của người khác';
    EXCEPTION WHEN SQLSTATE 'P1018' THEN NULL; END;
    BEGIN
        PERFORM api.cancel_underfilled(auth,a,'Không đủ sĩ số');
        RAISE EXCEPTION 'Cho sinh viên hủy lớp';
    EXCEPTION WHEN insufficient_privilege THEN NULL; END;

    SELECT * INTO STRICT r FROM api.request_section(auth,a,g2,id1);
    ASSERT r.accepted AND r.enrollment_id=id1;
    ASSERT (SELECT current_enrollment FROM scheduling.sections WHERE id=a)=1;
    ASSERT (SELECT current_enrollment FROM scheduling.lab_sections WHERE id=g1)=0;
    ASSERT (SELECT current_enrollment FROM scheduling.lab_sections WHERE id=g2)=1;
    BEGIN
        PERFORM api.request_section(auth,b,g3,id1);
        ASSERT (SELECT current_enrollment FROM scheduling.sections WHERE id=b)=1;
        RAISE EXCEPTION 'Chủ động hoàn tác' USING ERRCODE='P9901';
    EXCEPTION WHEN SQLSTATE 'P9901' THEN NULL; END;
    ASSERT (SELECT current_enrollment FROM scheduling.sections WHERE id=b)=0;
    ASSERT (SELECT current_enrollment FROM scheduling.lab_sections WHERE id=g2)=1;
    SELECT * INTO STRICT r FROM api.request_section(auth,b,g3,id1);
    ASSERT r.accepted AND (SELECT current_enrollment FROM scheduling.sections WHERE id=a)=0;
    ASSERT (SELECT current_enrollment FROM scheduling.lab_sections WHERE id=g3)=1;
    PERFORM api.cancel_enrollment(auth,id1);
    ASSERT (SELECT current_enrollment FROM scheduling.lab_sections WHERE id=g3)=0;
    SELECT enrollment_id INTO STRICT id2 FROM api.request_section(other_auth,a,g1);
    PERFORM registration.close_enrollment(id2,true);
    ASSERT (SELECT current_enrollment FROM scheduling.sections WHERE id=a)=0;
    ASSERT (SELECT current_enrollment FROM scheduling.lab_sections WHERE id=g1)=0;
    PERFORM api.request_section(auth,b,g3);
    ASSERT api.cancel_underfilled(pdt,b,'Không đủ sĩ số')=1;
    ASSERT (SELECT confirmed_by_user_id FROM registration.section_cancellations WHERE section_id=b)=staff_id;
    ASSERT NOT EXISTS (SELECT FROM audit.enrollment_count_mismatches);
    RAISE NOTICE 'Đạt | Sĩ số khi chuyển TH, đổi LT, hủy, đối soát, hủy lớp và rollback. Không lệch số chỗ';
    UPDATE iam.users SET is_active=false WHERE id=uid;
    UPDATE iam.users SET is_active=true WHERE id=uid;
    BEGIN
        PERFORM api.my_enrollments(auth,t);
        RAISE EXCEPTION 'Phiên cũ còn dùng được sau khi khóa tài khoản';
    EXCEPTION WHEN SQLSTATE '28000' THEN NULL; END;
    PERFORM api.logout(other_auth);
    BEGIN
        PERFORM api.my_enrollments(other_auth,t);
        RAISE EXCEPTION 'Phiên đã thoát vẫn dùng được';
    EXCEPTION WHEN SQLSTATE '28000' THEN NULL; END;
    RAISE NOTICE 'Đạt | Thu hồi phiên khi đăng xuất hoặc khóa tài khoản';
END $scale$;

DO $m1_api$
DECLARE
    f bigint; m bigint; k bigint;
    s1 bigint; s2 bigint;
    admin_uid bigint; admin_tok bytea := decode('0101010101010101010101010101010101010101010101010101010101010101','hex');
    stu_uid bigint; stu_tok bytea := decode('0202020202020202020202020202020202020202020202020202020202020202','hex');
    stu_tok2 bytea := decode('0303030303030303030303030303030303030303030303030303030303030303','hex');
    stu_tok3 bytea := decode('0404040404040404040404040404040404040404040404040404040404040404','hex');
    sem_open bigint; sem_closed bigint;
    c_ltth bigint; c_pct bigint; c_under bigint;
    o_ltth bigint; o_pct bigint; o_under bigint;
    sec_ltth bigint; lab1 bigint; lab2 bigint; sec_pct bigint; sec_under bigint;
    me_rec record; sem_rec record; off_rec record; en_rec record;
    cnt integer;
BEGIN
    INSERT INTO academic.faculties(code, name) VALUES ('M1F', 'Khoa M1') RETURNING id INTO f;
    INSERT INTO academic.majors(faculty_id, code, name) VALUES (f, 'M1M', 'Ngành M1') RETURNING id INTO m;
    INSERT INTO academic.cohorts(code, admission_year) VALUES ('M1K', 2025) RETURNING id INTO k;
    INSERT INTO academic.students(student_code, full_name, cohort_id, major_id)
        VALUES ('M1SV1', 'Sinh viên M1 1', k, m) RETURNING id INTO s1;
    INSERT INTO academic.students(student_code, full_name, cohort_id, major_id)
        VALUES ('M1SV2', 'Sinh viên M1 2', k, m) RETURNING id INTO s2;

    INSERT INTO iam.users(username, password_hash)
        VALUES ('m1_admin', '$argon2id$v=19$m=19456,t=2,p=1$c2FsdHNhbHRzYWx0$aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa')
        RETURNING id INTO admin_uid;
    INSERT INTO iam.user_roles(user_id, role_code) VALUES (admin_uid, 'admin');
    PERFORM api.open_session(admin_uid, 1, admin_tok);

    -- 1. api.create_user & RBAC / validation / conflict checks
    stu_uid := api.create_user(admin_tok, '  m1_sv1 ', '$argon2id$v=19$m=19456,t=2,p=1$c2FsdHNhbHRzYWx0$bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb', s1);
    PERFORM api.set_role(admin_tok, stu_uid, 'student', true);
    PERFORM api.open_session(stu_uid, 1, stu_tok);

    -- Non-admin student cannot create users
    BEGIN
        PERFORM api.create_user(stu_tok, 'illegal_user', '$argon2id$v=19$m=19456,t=2,p=1$c2FsdHNhbHRzYWx0$ccccccccccccccccccccccccccccccccccccccccccc', NULL);
        RAISE EXCEPTION 'Sinh viên không được phép tạo tài khoản';
    EXCEPTION WHEN SQLSTATE '42501' THEN NULL; END;

    -- Blank username or invalid hash -> 22004
    BEGIN
        PERFORM api.create_user(admin_tok, '   ', '$argon2id$v=19$m=19456,t=2,p=1$c2FsdHNhbHRzYWx0$ccccccccccccccccccccccccccccccccccccccccccc', NULL);
        RAISE EXCEPTION 'Username rỗng phải lỗi 22004';
    EXCEPTION WHEN SQLSTATE '22004' THEN NULL; END;
    BEGIN
        PERFORM api.create_user(admin_tok, 'badhash_user', 'plain-password', NULL);
        RAISE EXCEPTION 'Password không phải Argon2id phải lỗi 22004';
    EXCEPTION WHEN SQLSTATE '22004' THEN NULL; END;

    -- Missing student_id -> 23503; case-insensitive duplicate username or duplicate student_id -> 23505
    BEGIN
        PERFORM api.create_user(admin_tok, 'missing_stu_user', '$argon2id$v=19$m=19456,t=2,p=1$c2FsdHNhbHRzYWx0$ccccccccccccccccccccccccccccccccccccccccccc', 99999999);
        RAISE EXCEPTION 'Thiếu student_id phải lỗi 23503';
    EXCEPTION WHEN SQLSTATE '23503' THEN NULL; END;
    BEGIN
        PERFORM api.create_user(admin_tok, 'M1_SV1', '$argon2id$v=19$m=19456,t=2,p=1$c2FsdHNhbHRzYWx0$ccccccccccccccccccccccccccccccccccccccccccc', NULL);
        RAISE EXCEPTION 'Trùng username không phân biệt hoa thường phải lỗi 23505';
    EXCEPTION WHEN SQLSTATE '23505' THEN NULL; END;
    BEGIN
        PERFORM api.create_user(admin_tok, 'm1_dup_stu', '$argon2id$v=19$m=19456,t=2,p=1$c2FsdHNhbHRzYWx0$ccccccccccccccccccccccccccccccccccccccccccc', s1);
        RAISE EXCEPTION 'Trùng student_id phải lỗi 23505';
    EXCEPTION WHEN SQLSTATE '23505' THEN NULL; END;

    -- 2. api.me for admin vs student
    SELECT * INTO STRICT me_rec FROM api.me(admin_tok);
    ASSERT me_rec.user_id = admin_uid AND me_rec.student_id IS NULL AND me_rec.roles = ARRAY['admin'] AND 'users.manage' = ANY(me_rec.permissions);
    SELECT * INTO STRICT me_rec FROM api.me(stu_tok);
    ASSERT me_rec.user_id = stu_uid AND me_rec.student_id = s1 AND me_rec.student_code = 'M1SV1' AND me_rec.major_code = 'M1M' AND 'student' = ANY(me_rec.roles);

    -- 3. api.link_user_student bumps auth_version and invalidates old token; NULL unlinks
    BEGIN
        PERFORM api.link_user_student(admin_tok, 99999999, s2);
        RAISE EXCEPTION 'User không tồn tại phải lỗi P0002';
    EXCEPTION WHEN SQLSTATE 'P0002' THEN NULL; END;
    BEGIN
        PERFORM api.link_user_student(admin_tok, stu_uid, 99999999);
        RAISE EXCEPTION 'Student không tồn tại phải lỗi 23503';
    EXCEPTION WHEN SQLSTATE '23503' THEN NULL; END;

    PERFORM api.link_user_student(admin_tok, stu_uid, s2);
    BEGIN
        PERFORM api.me(stu_tok);
        RAISE EXCEPTION 'Token cũ còn hiệu lực sau khi đổi student_id';
    EXCEPTION WHEN SQLSTATE '28000' THEN NULL; END;
    PERFORM api.open_session(stu_uid, (SELECT auth_version FROM iam.users WHERE id = stu_uid), stu_tok2);
    SELECT * INTO STRICT me_rec FROM api.me(stu_tok2);
    ASSERT me_rec.student_id = s2 AND me_rec.student_code = 'M1SV2';
    PERFORM api.link_user_student(admin_tok, stu_uid, NULL);
    PERFORM api.link_user_student(admin_tok, stu_uid, s1);
    PERFORM api.open_session(stu_uid, (SELECT auth_version FROM iam.users WHERE id = stu_uid), stu_tok3);
    stu_tok := stu_tok3;

    -- 4. api.semesters, api.offerings (LIKE escape, non-double-counted seats, empty page total), api.my_enrollment_details
    INSERT INTO scheduling.semesters(code, default_max_credits) VALUES ('M1-OPEN', 21) RETURNING id INTO sem_open;
    INSERT INTO scheduling.semesters(code, default_max_credits) VALUES ('M1-CLOSED', 18) RETURNING id INTO sem_closed;
    UPDATE registration.registration_periods SET opens_at = clock_timestamp() - interval '1 hour', closes_at = clock_timestamp() + interval '1 hour'
        WHERE semester_id = sem_open AND phase = 'official';

    SELECT * INTO STRICT sem_rec FROM api.semesters(stu_tok) WHERE semester_id = sem_open;
    ASSERT sem_rec.active_phase = 'official' AND sem_rec.can_register AND sem_rec.can_switch AND sem_rec.can_cancel AND sem_rec.effective_credit_limit = 21;
    ASSERT jsonb_array_length(sem_rec.periods_json) = 3;

    INSERT INTO catalog.courses(code, name, credits, is_common) VALUES ('M1-LTTH', 'Môn LT-TH', 4, true) RETURNING id INTO c_ltth;
    INSERT INTO catalog.courses(code, name, credits, is_common) VALUES ('M1-100%_ESC', 'Môn 100% thực_tế', 3, true) RETURNING id INTO c_pct;
    INSERT INTO catalog.courses(code, name, credits, is_common) VALUES ('M1-CANC', 'Môn hủy lớp', 2, true) RETURNING id INTO c_under;
    INSERT INTO scheduling.course_offerings(course_id, semester_id) VALUES (c_ltth, sem_open) RETURNING id INTO o_ltth;
    INSERT INTO scheduling.course_offerings(course_id, semester_id) VALUES (c_pct, sem_open) RETURNING id INTO o_pct;
    INSERT INTO scheduling.course_offerings(course_id, semester_id) VALUES (c_under, sem_open) RETURNING id INTO o_under;

    -- LT capacity = 2, TH1 = 2, TH2 = 2 => available_seats must be 2 (not 4!)
    INSERT INTO scheduling.sections(offering_id, code, capacity, has_lab) VALUES (o_ltth, 'L1', 2, true) RETURNING id INTO sec_ltth;
    INSERT INTO scheduling.lab_sections(section_id, code, capacity) VALUES (sec_ltth, 'TH1', 2) RETURNING id INTO lab1;
    INSERT INTO scheduling.lab_sections(section_id, code, capacity) VALUES (sec_ltth, 'TH2', 2) RETURNING id INTO lab2;
    INSERT INTO scheduling.sections(offering_id, code, capacity, has_lab) VALUES (o_pct, 'L1', 5, false) RETURNING id INTO sec_pct;
    INSERT INTO scheduling.sections(offering_id, code, capacity, has_lab, min_enrollment) VALUES (o_under, 'L1', 10, false, 5) RETURNING id INTO sec_under;

    SELECT * INTO STRICT off_rec FROM api.offerings(stu_tok, sem_open, '100%_esc', 20, 0);
    ASSERT off_rec.offering_id = o_pct AND off_rec.total_count = 1;
    -- '%' literal must only match course containing '%'
    SELECT count(*) INTO cnt FROM api.offerings(stu_tok, sem_open, '%', 20, 0) WHERE offering_id IS NOT NULL;
    ASSERT cnt = 1;
    -- Non-double-counted LT-TH available_seats = 2
    SELECT * INTO STRICT off_rec FROM api.offerings(stu_tok, sem_open, 'M1-LTTH', 20, 0);
    ASSERT off_rec.available_seats = 2 AND off_rec.section_count = 1;
    -- Empty out-of-range page still returns accurate total_count = 3
    SELECT * INTO STRICT off_rec FROM api.offerings(stu_tok, sem_open, '', 20, 100);
    ASSERT off_rec.offering_id IS NULL AND off_rec.total_count = 3;
    -- Missing semester raises P0002
    BEGIN
        PERFORM * FROM api.offerings(stu_tok, 99999999, '', 20, 0);
        RAISE EXCEPTION 'Học kỳ không tồn tại phải lỗi P0002';
    EXCEPTION WHEN SQLSTATE 'P0002' THEN NULL; END;

    -- 5. api.my_enrollment_details including school-cancelled row and null student_id rejection
    PERFORM api.request_section(stu_tok, sec_ltth, lab1);
    PERFORM api.request_section(stu_tok, sec_under, NULL);
    INSERT INTO iam.user_roles(user_id, role_code) VALUES (admin_uid, 'registrar');
    PERFORM api.cancel_underfilled(admin_tok, sec_under, 'Thiếu sĩ số M1');

    SELECT count(*) INTO cnt FROM api.my_enrollment_details(stu_tok, sem_open);
    ASSERT cnt = 2;
    SELECT * INTO STRICT en_rec FROM api.my_enrollment_details(stu_tok, sem_open) WHERE offering_id = o_ltth;
    ASSERT en_rec.course_code = 'M1-LTTH' AND en_rec.section_code = 'L1' AND en_rec.lab_code = 'TH1' AND en_rec.status = 'active';
    SELECT * INTO STRICT en_rec FROM api.my_enrollment_details(stu_tok, sem_open) WHERE offering_id = o_under;
    ASSERT en_rec.course_code = 'M1-CANC' AND en_rec.section_code = 'L1' AND en_rec.lab_code IS NULL AND en_rec.status = 'cancelled';

    -- Staff without student_id cannot call api.my_enrollment_details
    INSERT INTO iam.user_roles(user_id, role_code) VALUES (admin_uid, 'student');
    BEGIN
        PERFORM * FROM api.my_enrollment_details(admin_tok, sem_open);
        RAISE EXCEPTION 'Tài khoản không có student_id không được gọi my_enrollment_details';
    EXCEPTION WHEN SQLSTATE '42501' THEN NULL; END;

    RAISE NOTICE 'Đạt | M1 IAM provisioning, discovery APIs, LIKE escaping, seat count và enrollment details';
END $m1_api$;

DO $m1_6_recovery$
DECLARE
    fac bigint; maj bigint; coh bigint; stu bigint;
    uid bigint; tok bytea := decode('0909090909090909090909090909090909090909090909090909090909090909','hex');
    sem bigint; crs bigint; off bigint; sec bigint; sec_ltth bigint; lab1 bigint; lab2 bigint; sec_full bigint;
    req1 uuid := '11111111-1111-4111-8111-111111111111';
    req2 uuid := '22222222-2222-4222-8222-222222222222';
    req3 uuid := '33333333-3333-4333-8333-333333333333';
    req4 uuid := '44444444-4444-4444-8444-444444444444';
    req5 uuid := '55555555-5555-4555-8555-555555555555';
    req6 uuid := '66666666-6666-4666-8666-666666666666';
    req7 uuid := '77777777-7777-4777-8777-777777777777';
    req8 uuid := '88888888-8888-4888-8888-888888888888';
    req9 uuid := '99999999-9999-4999-8999-999999999999';
    req10 uuid := 'aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa';
    r1 record; r2 record; st record; c1 record;
    t_switch_reject bigint; e_switch_id bigint; o_row audit.client_request_outcomes%ROWTYPE;
BEGIN
    ASSERT to_regclass('registration.enrollments_student_offering_all') IS NOT NULL,
        'Thiếu index enrollments_student_offering_all';

    INSERT INTO academic.faculties(code, name) VALUES ('M16-F', 'Khoa M16') RETURNING id INTO fac;
    INSERT INTO academic.majors(faculty_id, code, name) VALUES (fac, 'M16-M', 'Ngành M16') RETURNING id INTO maj;
    INSERT INTO academic.cohorts(code, admission_year) VALUES ('M16-K', 2025) RETURNING id INTO coh;
    INSERT INTO academic.students(student_code, full_name, cohort_id, major_id)
        VALUES ('M16-SV1', 'Sinh viên M16', coh, maj) RETURNING id INTO stu;
    INSERT INTO iam.users(username, password_hash, student_id)
        VALUES ('m16-sv1', '$argon2id$v=19$m=19456,t=2,p=1$c2FsdHNhbHQ$hash', stu) RETURNING id INTO uid;
    INSERT INTO iam.user_roles(user_id, role_code) VALUES (uid, 'student');
    PERFORM api.open_session(uid, 1, tok);

    INSERT INTO scheduling.semesters(code, default_max_credits) VALUES ('M16-SEM', 21) RETURNING id INTO sem;
    UPDATE registration.registration_periods
    SET opens_at = clock_timestamp() - interval '1 hour', closes_at = clock_timestamp() + interval '1 hour'
    WHERE semester_id = sem AND phase = 'official';

    INSERT INTO catalog.courses(code, name, credits, is_common) VALUES ('M16-101', 'Môn M16', 3, true) RETURNING id INTO crs;
    INSERT INTO scheduling.course_offerings(course_id, semester_id) VALUES (crs, sem) RETURNING id INTO off;
    INSERT INTO scheduling.sections(offering_id, code, capacity, has_lab) VALUES (off, 'L1', 5, false) RETURNING id INTO sec;
    INSERT INTO scheduling.sections(offering_id, code, capacity, has_lab) VALUES (off, 'L2', 1, false) RETURNING id INTO sec_full;
    UPDATE scheduling.sections SET current_enrollment = 1 WHERE id = sec_full;
    INSERT INTO scheduling.sections(offering_id, code, capacity, has_lab) VALUES (off, 'L3', 5, true) RETURNING id INTO sec_ltth;
    INSERT INTO scheduling.lab_sections(section_id, code, capacity) VALUES (sec_ltth, 'TH1', 5) RETURNING id INTO lab1;
    INSERT INTO scheduling.lab_sections(section_id, code, capacity) VALUES (sec_ltth, 'TH2', 5) RETURNING id INTO lab2;

    SELECT * INTO STRICT st FROM api.registration_request_status(tok, req1);
    ASSERT NOT st.found;

    -- 1. Idempotent request_section (accepted) + payload mismatch checks (IS DISTINCT FROM)
    SELECT * INTO STRICT r1 FROM api.request_section(tok, sec, NULL, NULL, req1);
    SELECT * INTO STRICT r2 FROM api.request_section(tok, sec, NULL, NULL, req1);
    ASSERT r1.accepted AND r2.accepted AND r1.turn_no = r2.turn_no AND r1.enrollment_id = r2.enrollment_id;

    BEGIN
        PERFORM * FROM api.request_section(tok, sec_full, NULL, NULL, req1);
        RAISE EXCEPTION 'Cùng request_id nhưng khác section_id phải báo lỗi P1024';
    EXCEPTION WHEN SQLSTATE 'P1024' THEN NULL; END;

    BEGIN
        PERFORM * FROM api.request_section(tok, sec, lab1, NULL, req1);
        RAISE EXCEPTION 'Cùng request_id nhưng khác lab_id (NULL vs NOT NULL) phải báo lỗi P1024';
    EXCEPTION WHEN SQLSTATE 'P1024' THEN NULL; END;

    BEGIN
        PERFORM * FROM api.cancel_enrollment(tok, r1.enrollment_id, req1);
        RAISE EXCEPTION 'Cùng request_id nhưng khác operation phải báo lỗi P1024';
    EXCEPTION WHEN SQLSTATE 'P1024' THEN NULL; END;

    SELECT * INTO STRICT st FROM api.registration_request_status(tok, req1);
    ASSERT st.found AND st.operation = 'register' AND st.status = 'completed' AND st.http_status = 200 AND st.turn_no = r1.turn_no AND st.enrollment_id = r1.enrollment_id;

    -- 2. Idempotent cancel_enrollment + payload mismatch + rejected double-cancel persistence
    SELECT * INTO STRICT c1 FROM api.cancel_enrollment(tok, r1.enrollment_id, req2);
    ASSERT c1.accepted AND c1.result_code = '00000';
    SELECT * INTO STRICT c1 FROM api.cancel_enrollment(tok, r1.enrollment_id, req2);
    ASSERT c1.accepted AND c1.result_code = '00000';
    BEGIN
        PERFORM * FROM api.cancel_enrollment(tok, r1.enrollment_id + 1, req2);
        RAISE EXCEPTION 'Cùng request_id nhưng khác enrollment_id phải báo lỗi P1024';
    EXCEPTION WHEN SQLSTATE 'P1024' THEN NULL; END;
    SELECT * INTO STRICT st FROM api.registration_request_status(tok, req2);
    ASSERT st.found AND st.operation = 'cancel' AND st.status = 'completed' AND st.http_status = 204 AND st.enrollment_id = r1.enrollment_id;

    -- Cancelling an already-cancelled enrollment with a fresh request_id persists rejected P1018
    SELECT * INTO STRICT c1 FROM api.cancel_enrollment(tok, r1.enrollment_id, req4);
    ASSERT NOT c1.accepted AND c1.result_code = 'P1018';
    SELECT * INTO STRICT st FROM api.registration_request_status(tok, req4);
    ASSERT st.found AND st.operation = 'cancel' AND st.status = 'rejected' AND st.http_status = 409 AND st.result_code = 'P1018';

    -- 3. Rejected P1005 receipt persisted in client_request_outcomes
    SELECT * INTO STRICT r1 FROM api.request_section(tok, sec_full, NULL, NULL, req3);
    ASSERT NOT r1.accepted AND r1.result_code = 'P1005';
    SELECT * INTO STRICT st FROM api.registration_request_status(tok, req3);
    ASSERT st.found AND st.operation = 'register' AND st.status = 'rejected' AND st.http_status = 409 AND st.result_code = 'P1005' AND st.turn_no = r1.turn_no;

    -- 4. Pre-receipt rejections (P1018 missing existing_id & P1020 missing section) persist with turn_no IS NULL
    SELECT * INTO STRICT r1 FROM api.request_section(tok, sec_ltth, lab1, NULL);
    ASSERT r1.accepted;
    SELECT * INTO STRICT r2 FROM api.request_section(tok, sec_ltth, lab2, NULL, req5);
    ASSERT NOT r2.accepted AND r2.turn_no IS NULL AND r2.result_code = 'P1018';
    SELECT * INTO STRICT st FROM api.registration_request_status(tok, req5);
    ASSERT st.found AND st.operation = 'register' AND st.status = 'rejected' AND st.http_status = 409 AND st.result_code = 'P1018' AND st.turn_no IS NULL;

    -- Replaying same (req5, sec_ltth, lab2, NULL) returns cached P1018, while swapping lab raises P1024
    SELECT * INTO STRICT r2 FROM api.request_section(tok, sec_ltth, lab2, NULL, req5);
    ASSERT NOT r2.accepted AND r2.turn_no IS NULL AND r2.result_code = 'P1018';
    BEGIN
        PERFORM * FROM api.request_section(tok, sec_ltth, lab1, NULL, req5);
        RAISE EXCEPTION 'Cùng req5 nhưng đổi sang lab1 phải báo lỗi P1024';
    EXCEPTION WHEN SQLSTATE 'P1024' THEN NULL; END;

    SELECT * INTO STRICT r2 FROM api.request_section(tok, 9999999, NULL, NULL, req6);
    ASSERT NOT r2.accepted AND r2.turn_no IS NULL AND r2.result_code = 'P1020';
    SELECT * INTO STRICT st FROM api.registration_request_status(tok, req6);
    ASSERT st.found AND st.operation = 'register' AND st.status = 'rejected' AND st.http_status = 409 AND st.result_code = 'P1020';

    -- 5. Legacy 00008 outcome compatibility (un-backfillable row stays has_request_params = false)
    INSERT INTO audit.client_request_outcomes(student_id, request_id, operation, status, http_status, result_code, detail, turn_no, enrollment_id, policy_code, has_request_params)
    VALUES (stu, req7, 'register', 'completed', 200, '00000', 'Legacy OK', 999999, r1.enrollment_id, 'v1', false);
    SELECT * INTO STRICT r2 FROM api.request_section(tok, sec, NULL, NULL, req7);
    ASSERT r2.accepted AND r2.turn_no = 999999;

    -- 6. Deterministic backfill of legacy 00008 outcomes from receipts & cancel enrollment_id
    e_switch_id := r1.enrollment_id;
    SELECT * INTO STRICT r2 FROM api.request_section(tok, sec_full, NULL, e_switch_id);
    ASSERT NOT r2.accepted AND r2.turn_no IS NOT NULL;
    t_switch_reject := r2.turn_no;

    INSERT INTO audit.client_request_outcomes(student_id, request_id, operation, status, http_status, result_code, detail, turn_no, enrollment_id, policy_code, has_request_params)
    VALUES (stu, req8, 'register', 'completed', 200, '00000', 'Legacy LTTH', r1.turn_no, e_switch_id, 'v1', false);
    INSERT INTO audit.client_request_outcomes(student_id, request_id, operation, status, http_status, result_code, detail, turn_no, enrollment_id, policy_code, has_request_params)
    VALUES (stu, req9, 'register', 'rejected', 409, r2.result_code, r2.detail, t_switch_reject, NULL, 'v1', false);
    INSERT INTO audit.client_request_outcomes(student_id, request_id, operation, status, http_status, result_code, detail, enrollment_id, has_request_params)
    VALUES (stu, req10, 'cancel', 'completed', 204, '00000', 'Thành công', e_switch_id, false);

    UPDATE audit.client_request_outcomes o
    SET
        has_request_params = true,
        section_id = r.section_id,
        lab_id = r.requested_lab_id,
        existing_id = r.existing_id
    FROM audit.registration_receipts r
    WHERE o.has_request_params = false
      AND o.operation = 'register'
      AND o.turn_no IS NOT NULL
      AND r.turn_no = o.turn_no
      AND r.student_id = o.student_id;

    UPDATE audit.client_request_outcomes o
    SET
        has_request_params = true,
        target_enrollment_id = o.enrollment_id
    WHERE o.has_request_params = false
      AND o.operation = 'cancel'
      AND o.enrollment_id IS NOT NULL;

    SELECT * INTO STRICT o_row FROM audit.client_request_outcomes WHERE student_id = stu AND request_id = req8;
    ASSERT o_row.has_request_params AND o_row.section_id = sec_ltth AND o_row.lab_id = lab1 AND o_row.existing_id IS NULL;
    SELECT * INTO STRICT o_row FROM audit.client_request_outcomes WHERE student_id = stu AND request_id = req9;
    ASSERT o_row.has_request_params AND o_row.section_id = sec_full AND o_row.lab_id IS NULL AND o_row.existing_id = e_switch_id;
    SELECT * INTO STRICT o_row FROM audit.client_request_outcomes WHERE student_id = stu AND request_id = req10;
    ASSERT o_row.has_request_params AND o_row.target_enrollment_id = e_switch_id;
    SELECT * INTO STRICT o_row FROM audit.client_request_outcomes WHERE student_id = stu AND request_id = req7;
    ASSERT NOT o_row.has_request_params;

    -- Backfilled rows allow exact replay and reject parameter mismatches with P1024.
    SELECT * INTO STRICT r2 FROM api.request_section(tok, sec_ltth, lab1, NULL, req8);
    ASSERT r2.accepted AND r2.turn_no = r1.turn_no;
    BEGIN
        PERFORM * FROM api.request_section(tok, sec_ltth, lab2, NULL, req8);
        RAISE EXCEPTION 'req8 đã backfill khác lab_id phải báo P1024';
    EXCEPTION WHEN SQLSTATE 'P1024' THEN NULL; END;

    SELECT * INTO STRICT r2 FROM api.request_section(tok, sec_full, NULL, e_switch_id, req9);
    ASSERT NOT r2.accepted AND r2.turn_no = t_switch_reject;
    BEGIN
        PERFORM * FROM api.request_section(tok, sec_full, NULL, NULL, req9);
        RAISE EXCEPTION 'req9 đã backfill khác existing_id phải báo P1024';
    EXCEPTION WHEN SQLSTATE 'P1024' THEN NULL; END;

    SELECT * INTO STRICT c1 FROM api.cancel_enrollment(tok, e_switch_id, req10);
    ASSERT c1.accepted AND c1.result_code = '00000';
    BEGIN
        PERFORM * FROM api.cancel_enrollment(tok, e_switch_id + 1, req10);
        RAISE EXCEPTION 'req10 đã backfill khác enrollment_id phải báo P1024';
    EXCEPTION WHEN SQLSTATE 'P1024' THEN NULL; END;

    RAISE NOTICE 'Đạt | M1.6/00010 request_id idempotency, từ chối tiền biên nhận, tương thích bản cũ và index';
END $m1_6_recovery$;

ROLLBACK;
