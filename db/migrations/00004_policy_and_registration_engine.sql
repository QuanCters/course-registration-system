-- +goose Up
SET LOCAL search_path = pg_catalog, pg_temp;

-- Khuyến nghị kế thừa nghĩa "đã học" của yêu cầu ban đầu. Một lần đã học
-- được chứng minh bằng bản ghi đã đạt hoặc lần đăng ký đã đối soát.
-- Bảng này chỉ dùng để nhập bổ sung môn đã học ở hệ thống cũ nếu thiếu
-- cả hai nguồn trên. Không cần điểm số và không cộng tín chỉ tích lũy.
CREATE TABLE academic.imported_course_attempts (
    student_id bigint NOT NULL REFERENCES academic.students(id),
    course_id  bigint NOT NULL REFERENCES catalog.courses(id),
    PRIMARY KEY (student_id, course_id)
);

-- Một hàng kết quả là một nhóm chưa đạt. Không có hàng nghĩa là đủ điều kiện môn học.
-- Xét từng lựa chọn theo đúng loại của nó. Một lựa chọn đúng làm cả nhóm đúng.
-- Khuyến nghị giữ nghĩa "đã học", kể cả khi không đạt. Song hành cần cùng kỳ.
-- Ví dụ gọi trước khi đăng ký
-- SELECT * FROM policy.unmet_requirement_groups(101, 200, 5) ORDER BY group_no;
-- +goose StatementBegin
CREATE FUNCTION policy.unmet_requirement_groups(p_student bigint, p_course bigint, p_semester bigint)
RETURNS TABLE (group_no integer, alternatives text, failure_code text)
LANGUAGE sql STABLE SET search_path = pg_catalog, pg_temp AS $$
    WITH choices AS (
        SELECT r.group_no, a.code, r.requirement_type,
               EXISTS (SELECT 1 FROM academic.student_completed_courses c
                       WHERE c.student_id = p_student AND c.course_id = a.id)
               OR CASE r.requirement_type
                   WHEN 'recommended' THEN
                       EXISTS (SELECT 1 FROM academic.imported_course_attempts i
                               WHERE i.student_id = p_student AND i.course_id = a.id)
                       OR EXISTS (SELECT 1 FROM registration.enrollments e
                                  JOIN scheduling.course_offerings o ON o.id = e.offering_id
                                  WHERE e.student_id = p_student AND o.course_id = a.id
                                    AND e.status = 'closed')
                   WHEN 'corequisite' THEN
                       EXISTS (SELECT 1 FROM registration.enrollments e
                               JOIN scheduling.course_offerings o ON o.id = e.offering_id
                               WHERE e.student_id = p_student AND o.course_id = a.id
                                 AND o.semester_id = p_semester AND e.status = 'active')
                   ELSE false
               END AS satisfied
        FROM catalog.course_requirements r JOIN catalog.courses a ON a.id = r.related_course_id
        WHERE r.course_id = p_course
    )
    SELECT x.group_no,
           string_agg(CASE x.requirement_type
                 WHEN 'prerequisite' THEN 'đã đạt ' || x.code
                 WHEN 'recommended' THEN 'đã học ' || x.code
                 WHEN 'corequisite' THEN '(đã đạt ' || x.code || ' hoặc đăng ký ' || x.code || ' cùng kỳ)'
               END, ' hoặc ' ORDER BY x.code),
           CASE WHEN bool_or(x.requirement_type = 'corequisite') THEN 'P1012'
                WHEN bool_or(x.requirement_type = 'prerequisite') THEN 'P1008'
                ELSE 'P1013' END
    FROM choices x
    GROUP BY x.group_no
    HAVING NOT bool_or(x.satisfied)
    ORDER BY x.group_no
$$;
-- +goose StatementEnd

-- Giữ hàm cũ cho các nhóm có thể xét mà không cần học kỳ. Nếu có lựa chọn
-- song hành, dùng unmet_requirement_groups với kỳ cụ thể để xét toàn bộ nhóm.
-- +goose StatementBegin
CREATE FUNCTION policy.unmet_recommendations(p_student bigint, p_course bigint)
RETURNS TABLE (course_id bigint, course_code text) LANGUAGE sql STABLE
SET search_path = pg_catalog, pg_temp AS $$
    SELECT DISTINCT a.id, a.code
    FROM policy.unmet_requirement_groups(p_student, p_course, NULL) m
    JOIN catalog.course_requirements r ON r.course_id = p_course AND r.group_no = m.group_no
    JOIN catalog.courses a ON a.id = r.related_course_id
    WHERE r.requirement_type = 'recommended' AND m.failure_code <> 'P1012'
    ORDER BY a.code
$$;
-- +goose StatementEnd

-- Đăng ký kiểm tra các nhóm có lựa chọn song hành sau khi thêm bản ghi.
-- Hủy chỉ kiểm tra lại các nhóm bị ảnh hưởng ở những môn vẫn đang đăng ký.
-- Nếu có phương án khác trong cùng nhóm, việc hủy vẫn hợp lệ.
-- Khi đăng ký hoặc hủy trọn cặp theo thứ tự bất kỳ, đặt
-- SET CONSTRAINTS registration.enrollment_corequisites DEFERRED trong giao dịch.
-- Khi đó PostgreSQL kiểm tra trạng thái cuối trước khi COMMIT.
-- +goose StatementBegin
CREATE FUNCTION registration.enforce_corequisites() RETURNS trigger
LANGUAGE plpgsql SET search_path = pg_catalog, pg_temp AS $$
DECLARE
    problem record;
BEGIN
    -- Khi trường hủy lớp, cho phép trả chỗ môn bị hủy và giữ nguyên các
    -- môn phụ thuộc. Mọi thiếu hụt thực tế được hiển thị ở registration.corequisite_reviews.
    -- Sinh viên tự hủy vẫn phải thỏa điều kiện song hành như trước.
    IF NEW.status='cancelled' AND EXISTS (
        SELECT 1 FROM registration.section_cancellations x WHERE x.section_id=NEW.section_id
    ) THEN
        RETURN NULL;
    END IF;

    IF NOT EXISTS (
        SELECT 1 FROM scheduling.course_offerings co JOIN catalog.course_requirements r
          ON r.course_id=co.course_id
        WHERE co.id=NEW.offering_id AND r.requirement_type='corequisite' AND NEW.status='active'
        UNION ALL
        SELECT 1 FROM scheduling.course_offerings co JOIN catalog.course_requirements r
          ON r.related_course_id=co.course_id
        WHERE co.id=NEW.offering_id AND r.requirement_type='corequisite' AND NEW.status='cancelled'
    ) THEN RETURN NULL; END IF;
    SELECT c.code, m.group_no, m.alternatives INTO problem
    FROM scheduling.course_offerings changed
    JOIN registration.enrollments e ON e.student_id = NEW.student_id AND e.status = 'active'
    JOIN scheduling.course_offerings target ON target.id = e.offering_id
                                 AND target.semester_id = changed.semester_id
    JOIN catalog.courses c ON c.id = target.course_id
    CROSS JOIN LATERAL policy.unmet_requirement_groups(NEW.student_id, c.id, target.semester_id) m
    WHERE changed.id = NEW.offering_id AND m.failure_code = 'P1012'
      AND (NEW.status = 'cancelled' OR e.id = NEW.id)
      AND EXISTS (
          SELECT 1 FROM catalog.course_requirements r
          WHERE r.course_id = c.id AND r.group_no = m.group_no
            AND r.requirement_type = 'corequisite'
            AND (NEW.status = 'active' OR r.related_course_id = changed.course_id)
      )
    ORDER BY c.code, m.group_no LIMIT 1;
    IF FOUND THEN
        RAISE EXCEPTION 'Môn % thiếu nhóm %. Cần %', problem.code,
            problem.group_no, problem.alternatives USING ERRCODE = 'P1012';
    END IF;
    RETURN NULL;
END $$;
-- +goose StatementEnd

CREATE CONSTRAINT TRIGGER enrollment_corequisites
AFTER INSERT OR UPDATE OF status ON registration.enrollments
DEFERRABLE INITIALLY IMMEDIATE
FOR EACH ROW WHEN (NEW.status IN ('active', 'cancelled'))
EXECUTE FUNCTION registration.enforce_corequisites();

-- Danh sách xử lý của phòng đào tạo. B vẫn giữ chỗ, thời khóa biểu và
-- tín chỉ trong khi chờ xử lý. Một dòng cho mỗi đăng ký và nhóm bị thiếu.
-- Xét lại mọi lựa chọn trong nhóm OR và điều kiện cùng kỳ. Danh sách tự
-- bỏ trường hợp đã có phương án thay thế, hoặc khi B không còn hiệu lực.
CREATE VIEW registration.corequisite_reviews AS
WITH impacted AS (
    SELECT b.id AS enrollment_id, b.student_id,b.section_id,b.lab_id,
           ob.semester_id,ob.course_id,r.group_no,
           array_agg(DISTINCT a.section_id ORDER BY a.section_id) AS cancelled_section_ids,
           max(a.cancelled_at) AS last_cancellation_at
    FROM registration.affected_enrollments a
    JOIN scheduling.course_offerings oa ON oa.id=a.offering_id
    JOIN catalog.course_requirements r ON r.related_course_id=oa.course_id AND r.requirement_type='corequisite'
    JOIN scheduling.course_offerings ob ON ob.course_id=r.course_id AND ob.semester_id=oa.semester_id
    JOIN registration.enrollments b ON b.offering_id=ob.id AND b.student_id=a.student_id
        AND b.status='active' AND b.registered_at<=a.cancelled_at
    GROUP BY b.id,b.student_id,b.section_id,b.lab_id,ob.semester_id,ob.course_id,r.group_no
)
SELECT i.*, g.alternatives AS missing_requirement
FROM impacted i
CROSS JOIN LATERAL policy.unmet_requirement_groups(i.student_id,i.course_id,i.semester_id) g
WHERE i.group_no=g.group_no AND g.failure_code='P1012';
COMMENT ON VIEW registration.corequisite_reviews IS
    'Đăng ký còn giữ chỗ, cần phòng đào tạo xử lý do lớp song hành bị trường hủy và không còn phương án thay thế.';

-- 5. Tách tín chỉ toàn khóa và tín chỉ học kỳ
-- Chỉ môn tự do đã đạt mới được cộng vào earned. Không phụ thuộc học kỳ.
-- pending là số tín chỉ ở các môn tự do đang học và chưa từng đạt.
-- +goose StatementBegin
CREATE FUNCTION policy.elective_usage(p_student bigint)
RETURNS TABLE (earned integer, pending integer) LANGUAGE sql STABLE
SET search_path = pg_catalog, pg_temp AS $$
    WITH passed AS (
        SELECT course_id, earned_credits, is_free_elective
        FROM academic.student_completed_courses WHERE student_id = p_student
    ), waiting AS (
        SELECT o.course_id, max(e.credits) AS credits
        FROM registration.enrollments e JOIN scheduling.course_offerings o ON o.id = e.offering_id
        WHERE e.student_id = p_student AND e.is_free_elective AND e.status = 'active'
          AND NOT EXISTS (SELECT 1 FROM passed p WHERE p.course_id = o.course_id)
        GROUP BY o.course_id
    )
    SELECT COALESCE((SELECT sum(earned_credits) FROM passed WHERE is_free_elective), 0)::integer,
           COALESCE((SELECT sum(credits) FROM waiting), 0)::integer
$$;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE FUNCTION policy.semester_usage(p_student bigint, p_semester bigint)
RETURNS integer LANGUAGE sql STABLE SET search_path = pg_catalog, pg_temp AS $$
    SELECT COALESCE(sum(e.credits),0)::integer
    FROM registration.enrollments e JOIN scheduling.course_offerings o ON o.id = e.offering_id
    WHERE e.student_id = p_student AND o.semester_id = p_semester
      AND e.status <> 'cancelled'
$$;
-- +goose StatementEnd

-- Báo cáo kiểm tra mức tối thiểu khi chốt đăng ký, kể cả sinh viên chưa chọn môn.
-- Mức tối thiểu thực tế không vượt mức tối đa cá nhân.
-- NULL nghĩa là học kỳ chưa cấu hình mức tối thiểu. Đối tượng xét mặc định là toàn trường.
-- +goose StatementBegin
CREATE FUNCTION policy.below_minimum(p_semester bigint)
RETURNS TABLE (student_id bigint, registered_credits integer, minimum_credits smallint)
LANGUAGE sql STABLE SET search_path = pg_catalog, pg_temp AS $$
    WITH totals AS (
        SELECT e.student_id, sum(e.credits)::integer AS credits
        FROM registration.enrollments e JOIN scheduling.course_offerings o ON o.id = e.offering_id
        WHERE o.semester_id = p_semester AND e.status <> 'cancelled'
        GROUP BY e.student_id
    )
    SELECT s.id, COALESCE(u.credits, 0), least(t.min_credits, policy.credit_limit(s.id, t.id))
    FROM academic.students s CROSS JOIN scheduling.semesters t LEFT JOIN totals u ON u.student_id = s.id
    WHERE t.id = p_semester
      AND COALESCE(u.credits, 0) < least(t.min_credits, policy.credit_limit(s.id, t.id))
      AND t.min_credits IS NOT NULL
$$;
-- +goose StatementEnd

-- Hạn mức áp dụng toàn khóa. Tổng tín chỉ đã đạt luôn được tính trên toàn
-- bộ lịch sử của sinh viên. Mỗi học kỳ tham chiếu phiên bản dùng khi xét yêu cầu.
CREATE TABLE policy.policy_versions (
    code text PRIMARY KEY CHECK (btrim(code)<>''),
    elective_limit smallint NOT NULL CHECK (elective_limit>=0),
    reserve_pending boolean NOT NULL,
    created_at timestamptz NOT NULL DEFAULT clock_timestamp()
);
INSERT INTO policy.policy_versions(code,elective_limit,reserve_pending) VALUES ('v1',9,true);
ALTER TABLE scheduling.semesters ADD COLUMN policy_code text NOT NULL DEFAULT 'v1' REFERENCES policy.policy_versions(code);
COMMENT ON TABLE policy.policy_versions IS
   'Tạo phiên bản mới khi đổi chính sách. Không sửa quy định của các kỳ đã áp dụng.';

-- Điểm tích hợp bộ máy luật. Đầu vào là sinh viên và môn được mở trong kỳ.
-- Kết quả có mã, lý do, phân loại tín chỉ và phiên bản quy định.
-- Quy tắc song hành vẫn phải xét trạng thái cuối giao dịch. Khóa, số chỗ,
-- xung đột lịch và cập nhật ghi danh là trách nhiệm của giao dịch PostgreSQL.
-- +goose StatementBegin
CREATE FUNCTION policy.evaluate_registration_policy(p_student bigint, p_offering bigint)
RETURNS TABLE (allowed boolean, result_code text, detail text,
               is_free_elective boolean, policy_code text)
LANGUAGE plpgsql STABLE SET search_path = pg_catalog, pg_temp AS $$
DECLARE
    target record;
    missing record;
    v_limit integer;
    v_usage record;
BEGIN
    SELECT o.course_id,o.semester_id,c.code,c.is_common,c.credits,s.major_id,
           pv.elective_limit,pv.reserve_pending,pv.code AS version_code
      INTO STRICT target
    FROM scheduling.course_offerings o JOIN catalog.courses c ON c.id=o.course_id
    JOIN scheduling.semesters t ON t.id=o.semester_id JOIN policy.policy_versions pv ON pv.code=t.policy_code
    CROSS JOIN academic.students s WHERE o.id=p_offering AND s.id=p_student;
    policy_code:=target.version_code;
    allowed:=false;
    is_free_elective:=false;
    SELECT g.* INTO missing FROM policy.unmet_requirement_groups(p_student,target.course_id,target.semester_id) g
    WHERE g.failure_code<>'P1012' ORDER BY g.group_no LIMIT 1;
    IF FOUND THEN
        result_code:=missing.failure_code;
        detail:=format('Môn %s thiếu nhóm %s. Cần %s',target.code,missing.group_no,missing.alternatives);
        RETURN NEXT; RETURN;
    END IF;
    v_limit:=policy.credit_limit(p_student,target.semester_id);
    IF policy.semester_usage(p_student,target.semester_id)+target.credits>v_limit THEN
        result_code:='P1009'; detail:=format('Vượt mức %s tín chỉ học kỳ',v_limit);
        RETURN NEXT; RETURN;
    END IF;
    IF NOT target.is_common AND NOT EXISTS
        (SELECT 1 FROM catalog.course_majors WHERE course_id=target.course_id) THEN
        result_code:='P1010'; detail:='Môn chưa được phân loại theo ngành';
        RETURN NEXT; RETURN;
    END IF;
    is_free_elective:=NOT target.is_common AND NOT EXISTS
        (SELECT 1 FROM catalog.course_majors WHERE course_id=target.course_id AND major_id=target.major_id);
    IF is_free_elective AND NOT EXISTS (
        SELECT 1 FROM academic.student_completed_courses
        WHERE student_id=p_student AND course_id=target.course_id
    ) AND NOT EXISTS (
        SELECT 1 FROM registration.enrollments e JOIN scheduling.course_offerings o ON o.id=e.offering_id
        WHERE e.student_id=p_student AND e.status='active' AND e.is_free_elective
          AND o.course_id=target.course_id
    ) THEN
        SELECT * INTO v_usage FROM policy.elective_usage(p_student);
        IF v_usage.earned + (CASE WHEN target.reserve_pending THEN v_usage.pending ELSE 0 END)
           + target.credits > target.elective_limit THEN
            result_code:='P1011';
            detail:=format('Vượt hạn mức %s tín chỉ tự do toàn khóa',target.elective_limit);
            RETURN NEXT; RETURN;
        END IF;
    END IF;
    allowed:=true; result_code:='00000'; detail:='Đủ điều kiện xét theo chính sách';
    RETURN NEXT;
END $$;
-- +goose StatementEnd

-- 6. Đăng ký và đổi tổ hợp dùng cùng quy tắc kiểm tra.
-- decide_section là hàm nội bộ. Dịch vụ gọi api.request_section.
-- +goose StatementBegin
CREATE FUNCTION registration.decide_section(p_student bigint,p_section bigint,p_lab bigint,p_existing bigint)
RETURNS bigint LANGUAGE plpgsql SET search_path = pg_catalog, pg_temp AS $$
DECLARE
    v_period       bigint;
    v_section      scheduling.sections%ROWTYPE;
    v_offering     scheduling.course_offerings%ROWTYPE;
    v_course       catalog.courses%ROWTYPE;
    v_old          registration.enrollments%ROWTYPE;
    v_lab_cap      smallint;
    v_lab_count    integer;
    v_free         boolean;
    v_id           bigint;
    v_decision     record;
BEGIN
    -- Khóa sinh viên trước. Nếu chuyển lớp thì khóa cả lớp cũ lẫn lớp
    -- mới theo thứ tự id, kể cả khi hai sinh viên đổi theo hai hướng ngược nhau.
    PERFORM id FROM academic.students WHERE id=p_student FOR UPDATE;
    IF NOT FOUND THEN RAISE EXCEPTION 'Không tìm thấy sinh viên' USING ERRCODE='P1023'; END IF;
    SELECT o.* INTO STRICT v_offering FROM scheduling.sections s
        JOIN scheduling.course_offerings o ON o.id=s.offering_id WHERE s.id=p_section;
    SELECT * INTO v_old FROM registration.enrollments
    WHERE student_id=p_student AND offering_id=v_offering.id AND status <> 'cancelled'
    FOR UPDATE;
    IF p_existing IS NOT NULL AND (v_old.id IS DISTINCT FROM p_existing OR v_old.status <> 'active') THEN
        RAISE EXCEPTION 'Chỉ đổi được đăng ký đang hoạt động của cùng sinh viên, môn và học kỳ'
            USING ERRCODE='P1018';
    END IF;
    IF v_old.id IS NOT NULL AND (
        v_old.status <> 'active' OR (p_existing IS NULL AND v_old.section_id <> p_section)
        OR (v_old.section_id=p_section AND v_old.lab_id IS NOT DISTINCT FROM p_lab)
    ) THEN
        RAISE EXCEPTION 'Đã đăng ký môn này trong học kỳ' USING ERRCODE='P1004';
    END IF;
    PERFORM id FROM scheduling.sections WHERE id IN (p_section,v_old.section_id) ORDER BY id FOR UPDATE;
    SELECT * INTO STRICT v_section FROM scheduling.sections
        WHERE id=p_section AND offering_id=v_offering.id;
    IF EXISTS (SELECT 1 FROM registration.section_cancellations WHERE section_id=p_section) THEN
        RAISE EXCEPTION 'Nhà trường đã hủy lớp và các nhóm thực hành đi kèm' USING ERRCODE='P1021';
    END IF;

    v_period := registration.active_period(v_offering.semester_id,
                    CASE WHEN v_old.id IS NULL THEN 'register' ELSE 'switch' END);
    SELECT * INTO STRICT v_course FROM catalog.courses WHERE id=v_offering.course_id;

    IF v_section.has_lab <> (p_lab IS NOT NULL) THEN
        RAISE EXCEPTION 'Lựa chọn không đúng cấu trúc lớp' USING ERRCODE = 'P1002';
    END IF;
    IF p_lab IS NOT NULL THEN
        SELECT capacity,current_enrollment INTO v_lab_cap,v_lab_count FROM scheduling.lab_sections
        WHERE section_id = p_section AND id = p_lab;
        IF NOT FOUND THEN
            RAISE EXCEPTION 'Nhóm thực hành không thuộc lớp chính' USING ERRCODE = 'P1003';
        END IF;
    END IF;

    IF v_old.section_id IS DISTINCT FROM p_section AND
       v_section.current_enrollment >= v_section.capacity THEN
        RAISE EXCEPTION 'Lớp chính đã đầy' USING ERRCODE='P1005';
    END IF;
    IF p_lab IS NOT NULL AND v_lab_count >= v_lab_cap THEN
        RAISE EXCEPTION 'Nhóm thực hành đã đầy' USING ERRCODE = 'P1006';
    END IF;

    -- Chỉ mở rộng lịch của lớp đích và những lớp sinh viên còn giữ chỗ.
    -- Trong cùng tổ hợp, một buổi trùng nếu bắt đầu trước mốc kết thúc
    -- muộn nhất của những buổi xếp trước nó. Cho phép hai buổi liền kề.
    IF EXISTS (
        WITH proposed AS MATERIALIZED (
            SELECT a.starts_at,a.ends_at FROM scheduling.actual_meetings a
            WHERE a.section_id=p_section AND (a.lab_id IS NULL OR a.lab_id=p_lab)
        ), busy AS MATERIALIZED (
            SELECT m.starts_at,m.ends_at FROM registration.enrollments e
            CROSS JOIN LATERAL (
                SELECT x.starts_at,x.ends_at FROM scheduling.actual_meetings x
                WHERE x.section_id=e.section_id AND (x.lab_id IS NULL OR x.lab_id=e.lab_id)
                OFFSET 0
            ) m
            WHERE e.student_id=p_student AND e.status='active' AND e.id IS DISTINCT FROM v_old.id
        )
        SELECT 1 FROM (
            SELECT starts_at, max(ends_at) OVER (
                ORDER BY starts_at,ends_at ROWS BETWEEN UNBOUNDED PRECEDING AND 1 PRECEDING
            ) AS last_end FROM proposed
        ) within_option WHERE starts_at<last_end
        UNION ALL
        SELECT 1 FROM proposed n JOIN busy b ON n.starts_at < b.ends_at AND b.starts_at < n.ends_at
    ) THEN RAISE EXCEPTION 'Trùng lịch học' USING ERRCODE='P1007';
    END IF;

    IF v_old.id IS NOT NULL THEN
        -- Không hủy đăng ký cũ. Một UPDATE duy nhất sau khi mọi kiểm tra đã đạt.
        UPDATE registration.enrollments SET section_id=p_section, lab_id=p_lab WHERE id=v_old.id;
        INSERT INTO audit.enrollment_history(enrollment_id, action, old_lab_id, new_lab_id,
                                       old_section_id,new_section_id,period_id)
        VALUES (v_old.id,CASE WHEN v_old.section_id=p_section THEN 'switch_lab'
                             ELSE 'switch_section' END, v_old.lab_id,p_lab,
                v_old.section_id,p_section,v_period);
        RETURN v_old.id;
    END IF;

    SELECT * INTO STRICT v_decision FROM policy.evaluate_registration_policy(p_student,v_offering.id);
    IF v_decision.allowed IS NOT TRUE THEN
        RAISE EXCEPTION '%',v_decision.detail USING ERRCODE=v_decision.result_code;
    END IF;
    v_free:=v_decision.is_free_elective;

    INSERT INTO registration.enrollments(student_id, offering_id, section_id, lab_id, credits, is_free_elective)
    VALUES (p_student, v_offering.id, p_section, p_lab, v_course.credits, v_free)
    RETURNING id INTO v_id;
    INSERT INTO audit.enrollment_history(enrollment_id,action,new_lab_id,new_section_id,period_id)
    VALUES (v_id,'register',p_lab,p_section,v_period);
    RETURN v_id;
END $$;
-- +goose StatementEnd

-- 7. Đăng ký trực tiếp. Một lượt chỉ có một kết quả cuối, không giữ
-- yêu cầu đã bị từ chối để cấp chỗ tự động về sau.
CREATE SEQUENCE audit.registration_turn_seq AS bigint CACHE 1;
CREATE TABLE audit.registration_receipts (
    turn_no          bigint PRIMARY KEY,
    received_at      timestamptz NOT NULL,
    decided_at       timestamptz NOT NULL DEFAULT clock_timestamp(),
    student_id       bigint NOT NULL REFERENCES academic.students(id),
    section_id       bigint NOT NULL REFERENCES scheduling.sections(id),
    requested_lab_id bigint,
    existing_id      bigint,
    enrollment_id    bigint REFERENCES registration.enrollments(id),
    accepted         boolean NOT NULL,
    result_code      text NOT NULL,
    detail           text NOT NULL,
    CHECK (accepted = (enrollment_id IS NOT NULL)),
    CHECK (accepted = (result_code='00000'))
);
ALTER TABLE audit.registration_receipts ADD COLUMN policy_code text REFERENCES policy.policy_versions(code);
CREATE INDEX receipts_by_section ON audit.registration_receipts(section_id,turn_no);
CREATE INDEX receipts_by_student ON audit.registration_receipts(student_id,turn_no);
COMMENT ON TABLE audit.registration_receipts IS
    'Biên nhận cho từng lần chọn hoặc đổi lớp, kể cả khi lớp đầy. Chỉ có kết quả cuối cùng.';
COMMENT ON COLUMN audit.registration_receipts.turn_no IS
    'Thứ tự tiếp nhận tại PostgreSQL. So sánh trong cùng môn được mở ở cùng kỳ. Có thể có khoảng trống nếu giao dịch hoàn tác.';

-- Hàm nội bộ, được api.request_section gọi trong một giao dịch ngắn READ COMMITTED.
-- Ưu tiên theo thứ tự tiếp nhận tại cổng của từng course_offering. Khóa trước
-- khi kiểm tra từng sinh viên để tránh yêu cầu đến sau vượt trong khi chờ
-- xử lý điều kiện của người trước. Các môn khác vẫn có thể đăng ký song song.
-- Yêu cầu bị từ chối cũng trả biên nhận và cần COMMIT để giữ vết.
-- Ví dụ SELECT * FROM registration.request_section(101, 201, 301);
-- +goose StatementBegin
CREATE FUNCTION registration.request_section(p_student bigint, p_section bigint,
                                p_lab bigint DEFAULT NULL, p_existing bigint DEFAULT NULL)
RETURNS audit.registration_receipts LANGUAGE plpgsql
SET search_path = pg_catalog, pg_temp AS $$
DECLARE
    v_turn bigint;
    v_policy text;
    v_admitted timestamptz;
    v_id bigint;
    v_code text := '00000';
    v_detail text := 'Thành công';
    receipt audit.registration_receipts%ROWTYPE;
BEGIN
    PERFORM o.id FROM scheduling.course_offerings o JOIN scheduling.sections s ON s.offering_id=o.id
        WHERE s.id=p_section FOR NO KEY UPDATE OF o;
    IF NOT FOUND THEN RAISE EXCEPTION 'Không tìm thấy lớp học phần' USING ERRCODE='P1020'; END IF;
    SELECT t.policy_code INTO STRICT v_policy FROM scheduling.sections s JOIN scheduling.course_offerings o ON o.id=s.offering_id
    JOIN scheduling.semesters t ON t.id=o.semester_id WHERE s.id=p_section FOR SHARE OF t;
    v_turn:=nextval('audit.registration_turn_seq');
    v_admitted:=clock_timestamp();
    BEGIN
        v_id:=registration.decide_section(p_student,p_section,p_lab,p_existing);
    EXCEPTION WHEN OTHERS THEN
        -- Chỉ chuyển lỗi nghiệp vụ thành kết quả. Mọi lỗi hệ thống vẫn được chuyển ra ngoài.
        IF SQLSTATE NOT LIKE 'P1___' THEN RAISE; END IF;
        GET STACKED DIAGNOSTICS v_code=RETURNED_SQLSTATE,v_detail=MESSAGE_TEXT;
        v_id:=NULL;
    END;
    INSERT INTO audit.registration_receipts(turn_no,received_at,student_id,section_id,
            requested_lab_id,existing_id,enrollment_id,accepted,result_code,detail,policy_code)
    VALUES (v_turn,v_admitted,p_student,p_section,p_lab,p_existing,v_id,
            v_id IS NOT NULL,v_code,v_detail,v_policy) RETURNING * INTO receipt;
    RETURN receipt;
END $$;
-- +goose StatementEnd

-- API cũ trả id và ném ngoại lệ khi bị từ chối. Nếu muốn lưu cả biên nhận
-- thất bại, hãy dùng request_section và commit cả kết quả accepted=false.
-- +goose StatementBegin
CREATE FUNCTION registration.apply_section(p_student bigint,p_section bigint,p_lab bigint,p_existing bigint)
RETURNS bigint LANGUAGE plpgsql SET search_path = pg_catalog, pg_temp AS $$
DECLARE
    r audit.registration_receipts%ROWTYPE;
BEGIN
    r:=registration.request_section(p_student,p_section,p_lab,p_existing);
    IF NOT r.accepted THEN
        RAISE EXCEPTION '%' ,r.detail USING ERRCODE=r.result_code;
    END IF;
    RETURN r.enrollment_id;
END $$;
-- +goose StatementEnd

-- Đăng ký mới. Để tương thích, gọi lại với cùng lớp chính và nhóm TH khác
-- vẫn là đổi nhóm. Để chuyển sang lớp chính khác phải dùng switch_section.
-- +goose StatementBegin
CREATE FUNCTION registration.register_section(p_student bigint, p_section bigint, p_lab bigint DEFAULT NULL)
RETURNS bigint LANGUAGE sql VOLATILE SET search_path = pg_catalog, pg_temp AS $$
    SELECT registration.apply_section(p_student,p_section,p_lab,NULL)
$$;
-- +goose StatementEnd

-- Đổi lớp hoặc nhóm trong cùng đợt mở môn. Yêu cầu mã đăng ký hiện tại.
-- +goose StatementBegin
CREATE FUNCTION registration.switch_section(p_student bigint, p_enrollment bigint, p_new_section bigint,
                               p_new_lab bigint DEFAULT NULL)
RETURNS bigint LANGUAGE plpgsql SET search_path = pg_catalog, pg_temp AS $$
BEGIN
    IF p_enrollment IS NULL THEN
        RAISE EXCEPTION 'Thiếu mã đăng ký cần đổi' USING ERRCODE='P1018';
    END IF;
    RETURN registration.apply_section(p_student,p_new_section,p_new_lab,p_enrollment);
END $$;
-- +goose StatementEnd

-- Hủy trong đợt đang mở. Giữ bản ghi để truy vết, trả cả hai chỗ.
-- +goose StatementBegin
CREATE FUNCTION registration.cancel_enrollment(p_student bigint, p_enrollment bigint)
RETURNS void LANGUAGE plpgsql SET search_path = pg_catalog, pg_temp AS $$
DECLARE
    v_old registration.enrollments%ROWTYPE;
    v_term bigint;
    v_period bigint;
BEGIN
    PERFORM 1 FROM academic.students WHERE id = p_student FOR UPDATE;
    SELECT * INTO STRICT v_old FROM registration.enrollments
    WHERE id = p_enrollment AND student_id = p_student AND status = 'active' FOR UPDATE;
    PERFORM 1 FROM scheduling.sections WHERE id = v_old.section_id FOR UPDATE;
    SELECT semester_id INTO STRICT v_term FROM scheduling.course_offerings WHERE id = v_old.offering_id;
    v_period:=registration.active_period(v_term,'cancel');
    UPDATE registration.enrollments SET status = 'cancelled' WHERE id = p_enrollment;
    INSERT INTO audit.enrollment_history(enrollment_id,action,old_lab_id,old_section_id,period_id)
    VALUES (p_enrollment,'cancel',v_old.lab_id,v_old.section_id,v_period);
END $$;
-- +goose StatementEnd

-- Dành cho luồng đồng bộ từ hệ thống đào tạo, tách khỏi quyền sinh viên.
-- Mỗi sự kiện chỉ cần cờ đã đạt. Cải thiện hoặc trượt lần sau vẫn giữ lần đạt cũ.
-- +goose StatementBegin
CREATE FUNCTION registration.close_enrollment(p_enrollment bigint, p_passed boolean)
RETURNS void LANGUAGE plpgsql SET search_path = pg_catalog, pg_temp AS $$
DECLARE
    v_old registration.enrollments%ROWTYPE;
    v_student bigint;
BEGIN
    IF p_passed IS NULL THEN RAISE EXCEPTION 'Chưa có kết quả đối soát'; END IF;
    SELECT student_id INTO STRICT v_student FROM registration.enrollments WHERE id = p_enrollment;
    PERFORM 1 FROM academic.students WHERE id = v_student FOR UPDATE;
    SELECT * INTO STRICT v_old FROM registration.enrollments
    WHERE id = p_enrollment AND status = 'active' FOR UPDATE;
    PERFORM 1 FROM scheduling.sections WHERE id = v_old.section_id FOR UPDATE;
    IF p_passed THEN
        INSERT INTO academic.student_completed_courses(student_id, course_id, earned_credits, is_free_elective)
        SELECT v_old.student_id, o.course_id, v_old.credits, v_old.is_free_elective
        FROM scheduling.course_offerings o WHERE o.id = v_old.offering_id
        ON CONFLICT (student_id, course_id) DO NOTHING;
    END IF;
    UPDATE registration.enrollments SET status = 'closed' WHERE id = p_enrollment;
    INSERT INTO audit.enrollment_history(enrollment_id,action,old_lab_id,old_section_id)
    VALUES (p_enrollment,'close',v_old.lab_id,v_old.section_id);
END $$;
-- +goose StatementEnd

-- 8. Chỉ phòng đào tạo gọi hàm xác nhận. Tham số thứ hai là mã cán bộ được
-- lấy từ phiên đăng nhập của dịch vụ, không nhận mã do sinh viên nhập.
-- SELECT * FROM scheduling.underfilled_sections WHERE semester_id=5;
-- SELECT registration.cancel_underfilled_section(201, 'PDT-01');
-- +goose StatementBegin
CREATE FUNCTION registration.cancel_underfilled_section(p_section bigint,p_confirmed_by text,
                        p_reason text DEFAULT 'Không đủ sĩ số tối thiểu')
RETURNS integer LANGUAGE plpgsql SET search_path = pg_catalog, pg_temp AS $$
DECLARE
    row_info scheduling.section_overview%ROWTYPE;
    affected integer;
BEGIN
    -- Cùng điểm tiếp nhận với yêu cầu đăng ký. Xếp khóa sinh viên theo id
    -- trước khi khóa lớp để thống nhất thứ tự với thao tác tự hủy và đối soát.
    PERFORM o.id FROM scheduling.course_offerings o JOIN scheduling.sections s ON s.offering_id=o.id
    WHERE s.id=p_section FOR NO KEY UPDATE OF o;
    IF NOT FOUND THEN RAISE EXCEPTION 'Không tìm thấy lớp học phần' USING ERRCODE='P1020'; END IF;
    PERFORM st.id FROM academic.students st JOIN registration.enrollments e ON e.student_id=st.id
        WHERE e.section_id=p_section AND e.status='active' ORDER BY st.id FOR UPDATE OF st;
    PERFORM id FROM scheduling.sections WHERE id=p_section FOR UPDATE;
    SELECT * INTO STRICT row_info FROM scheduling.section_overview WHERE section_id=p_section;
    IF row_info.cancelled_at IS NOT NULL THEN
        RAISE EXCEPTION 'Lớp đã được hủy' USING ERRCODE='P1021';
    END IF;
    IF NOT row_info.underfilled THEN
        RAISE EXCEPTION 'Lớp không còn thuộc diện thiếu sĩ số hoặc đã đối soát kết quả'
            USING ERRCODE='P1022';
    END IF;
    -- Ghi nhận đúng sĩ số ở thời điểm xác nhận, kể cả khi chưa có sinh viên.
    INSERT INTO registration.section_cancellations(section_id,confirmed_by,reason,minimum_at_review,size_at_review)
        VALUES(p_section,btrim(p_confirmed_by),btrim(p_reason),row_info.min_enrollment,row_info.active_count);
    WITH removed AS (
        UPDATE registration.enrollments SET status='cancelled'
            WHERE section_id=p_section AND status='active'
            RETURNING id,section_id,lab_id
    )
    INSERT INTO audit.enrollment_history(enrollment_id,action,old_section_id,old_lab_id)
        SELECT id,'school_cancel',section_id,lab_id FROM removed;
    GET DIAGNOSTICS affected=ROW_COUNT;
    IF affected<>row_info.active_count THEN
        RAISE EXCEPTION 'Sĩ số vừa thay đổi. Vui lòng kiểm tra lại' USING ERRCODE='40001';
    END IF;
    RETURN affected;
END $$;
-- +goose StatementEnd
REVOKE EXECUTE ON FUNCTION registration.cancel_underfilled_section(bigint,text,text) FROM PUBLIC;
COMMENT ON FUNCTION registration.cancel_underfilled_section(bigint,text,text) IS
    'Hàm nội bộ. Dịch vụ dùng api.cancel_underfilled để kiểm tra quyền phòng đào tạo.';

RESET search_path;

-- +goose Down
SET LOCAL search_path = pg_catalog, pg_temp;

DROP FUNCTION IF EXISTS registration.cancel_underfilled_section(bigint, text, text);
DROP FUNCTION IF EXISTS registration.close_enrollment(bigint, boolean);
DROP FUNCTION IF EXISTS registration.cancel_enrollment(bigint, bigint);
DROP FUNCTION IF EXISTS registration.switch_section(bigint, bigint, bigint, bigint);
DROP FUNCTION IF EXISTS registration.register_section(bigint, bigint, bigint);
DROP FUNCTION IF EXISTS registration.apply_section(bigint, bigint, bigint, bigint);
DROP FUNCTION IF EXISTS registration.request_section(bigint, bigint, bigint, bigint);
DROP TABLE IF EXISTS audit.registration_receipts;
DROP SEQUENCE IF EXISTS audit.registration_turn_seq;
DROP FUNCTION IF EXISTS registration.decide_section(bigint, bigint, bigint, bigint);
DROP FUNCTION IF EXISTS policy.evaluate_registration_policy(bigint, bigint);
ALTER TABLE scheduling.semesters DROP COLUMN IF EXISTS policy_code;
DROP TABLE IF EXISTS policy.policy_versions;
DROP FUNCTION IF EXISTS policy.below_minimum(bigint);
DROP FUNCTION IF EXISTS policy.semester_usage(bigint, bigint);
DROP FUNCTION IF EXISTS policy.elective_usage(bigint);
DROP VIEW IF EXISTS registration.corequisite_reviews;
DROP TRIGGER IF EXISTS enrollment_corequisites ON registration.enrollments;
DROP FUNCTION IF EXISTS registration.enforce_corequisites();
DROP FUNCTION IF EXISTS policy.unmet_recommendations(bigint, bigint);
DROP FUNCTION IF EXISTS policy.unmet_requirement_groups(bigint, bigint, bigint);
DROP TABLE IF EXISTS academic.imported_course_attempts;

RESET search_path;
