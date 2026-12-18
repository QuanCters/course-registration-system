-- +goose Up
SET LOCAL search_path = pg_catalog, pg_temp;

INSERT INTO iam.permissions(code, name)
VALUES ('catalog.read', 'Xem danh mục học kỳ và môn học mở')
ON CONFLICT (code) DO NOTHING;

INSERT INTO iam.role_permissions(role_code, permission_code)
VALUES
    ('student', 'catalog.read'),
    ('registrar', 'catalog.read'),
    ('admin', 'catalog.read')
ON CONFLICT DO NOTHING;

-- +goose StatementBegin
CREATE FUNCTION api.create_user(
    p_digest bytea,
    p_username text,
    p_password_hash text,
    p_student_id bigint DEFAULT NULL
)
RETURNS bigint
LANGUAGE plpgsql
SECURITY DEFINER
SET search_path = pg_catalog, pg_temp
AS $$
DECLARE
    v_username text;
    v_user_id bigint;
BEGIN
    PERFORM 1 FROM iam.require_actor(p_digest, 'users.manage');

    v_username := btrim(coalesce(p_username, ''));
    IF v_username = '' OR p_password_hash IS NULL OR p_password_hash NOT LIKE '$argon2id$%' THEN
        RAISE EXCEPTION 'Tên đăng nhập và mật khẩu Argon2id không hợp lệ' USING ERRCODE = '22004';
    END IF;

    INSERT INTO iam.users(username, password_hash, student_id)
    VALUES (v_username, p_password_hash, p_student_id)
    RETURNING id INTO v_user_id;

    RETURN v_user_id;
END
$$;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE FUNCTION api.link_user_student(
    p_digest bytea,
    p_user_id bigint,
    p_student_id bigint
)
RETURNS void
LANGUAGE plpgsql
SECURITY DEFINER
SET search_path = pg_catalog, pg_temp
AS $$
BEGIN
    PERFORM 1 FROM iam.require_actor(p_digest, 'users.manage');

    UPDATE iam.users
    SET student_id = p_student_id
    WHERE id = p_user_id;

    IF NOT FOUND THEN
        RAISE EXCEPTION 'Không tìm thấy tài khoản' USING ERRCODE = 'P0002';
    END IF;
END
$$;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE FUNCTION api.me(p_digest bytea)
RETURNS TABLE (
    user_id bigint,
    username text,
    student_id bigint,
    student_code text,
    full_name text,
    major_code text,
    major_name text,
    roles text[],
    permissions text[]
)
LANGUAGE plpgsql
STABLE
SECURITY DEFINER
SET search_path = pg_catalog, pg_temp
AS $$
DECLARE
    v_user iam.users%ROWTYPE;
BEGIN
    SELECT u.* INTO v_user
    FROM iam.user_sessions x
    JOIN iam.users u ON u.id = x.user_id AND u.auth_version = x.auth_version
    WHERE x.token_digest = p_digest
      AND x.expires_at > statement_timestamp()
      AND u.is_active;

    IF NOT FOUND THEN
        RAISE EXCEPTION 'Phiên đăng nhập không hợp lệ' USING ERRCODE = '28000';
    END IF;

    RETURN QUERY
    SELECT
        u.id,
        u.username,
        u.student_id,
        st.student_code,
        st.full_name,
        mj.code,
        mj.name,
        COALESCE(
            (SELECT array_agg(DISTINCT ur.role_code ORDER BY ur.role_code)
             FROM iam.user_roles ur
             WHERE ur.user_id = u.id),
            ARRAY[]::text[]
        ),
        COALESCE(
            (SELECT array_agg(DISTINCT rp.permission_code ORDER BY rp.permission_code)
             FROM iam.user_roles ur
             JOIN iam.role_permissions rp ON rp.role_code = ur.role_code
             WHERE ur.user_id = u.id),
            ARRAY[]::text[]
        )
    FROM iam.users u
    LEFT JOIN academic.students st ON st.id = u.student_id
    LEFT JOIN academic.majors mj ON mj.id = st.major_id
    WHERE u.id = v_user.id;
END
$$;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE FUNCTION api.semesters(p_digest bytea)
RETURNS TABLE (
    semester_id bigint,
    code text,
    default_max_credits smallint,
    min_credits smallint,
    academic_year_start smallint,
    term_no smallint,
    term_type text,
    week1_monday date,
    teaching_weeks smallint,
    effective_credit_limit smallint,
    active_period_id bigint,
    active_phase text,
    active_opens_at timestamptz,
    active_closes_at timestamptz,
    can_register boolean,
    can_switch boolean,
    can_cancel boolean,
    periods_json jsonb
)
LANGUAGE plpgsql
STABLE
SECURITY DEFINER
SET search_path = pg_catalog, pg_temp
AS $$
DECLARE
    actor record;
    v_now timestamptz := clock_timestamp();
BEGIN
    SELECT * INTO STRICT actor FROM iam.require_actor(p_digest, 'catalog.read');

    RETURN QUERY
    SELECT
        t.id,
        t.code,
        t.default_max_credits,
        t.min_credits,
        t.academic_year_start,
        t.term_no,
        t.term_type,
        t.week1_monday,
        t.teaching_weeks,
        CASE
            WHEN actor.profile_id IS NOT NULL THEN policy.credit_limit(actor.profile_id, t.id)
            ELSE NULL::smallint
        END,
        ap.active_period_id,
        ap.active_phase,
        ap.active_opens_at,
        ap.active_closes_at,
        coalesce(ap.can_register, false),
        coalesce(ap.can_switch, false),
        coalesce(ap.can_cancel, false),
        COALESCE(
            (SELECT jsonb_agg(
                jsonb_build_object(
                    'period_id', w.id,
                    'phase', w.phase::text,
                    'opens_at', w.opens_at,
                    'closes_at', w.closes_at,
                    'can_register', pp.can_register,
                    'can_switch', pp.can_switch,
                    'can_cancel', pp.can_cancel
                )
                ORDER BY w.phase
            )
            FROM registration.registration_periods w
            JOIN policy.phase_permissions pp ON pp.phase = w.phase
            WHERE w.semester_id = t.id),
            '[]'::jsonb
        )
    FROM scheduling.semesters t
    LEFT JOIN LATERAL (
        SELECT
            w.id AS active_period_id,
            w.phase::text AS active_phase,
            w.opens_at AS active_opens_at,
            w.closes_at AS active_closes_at,
            pp.can_register,
            pp.can_switch,
            pp.can_cancel
        FROM registration.registration_periods w
        JOIN policy.phase_permissions pp ON pp.phase = w.phase
        WHERE w.semester_id = t.id
          AND w.opens_at <= v_now
          AND v_now < w.closes_at
        LIMIT 1
    ) ap ON true
    ORDER BY t.academic_year_start DESC NULLS LAST, t.term_no DESC NULLS LAST, t.id DESC;
END
$$;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE FUNCTION api.offerings(
    p_digest bytea,
    p_semester bigint,
    p_query text,
    p_limit integer,
    p_offset integer
)
RETURNS TABLE (
    offering_id bigint,
    semester_id bigint,
    course_id bigint,
    course_code text,
    course_name text,
    credits smallint,
    is_common boolean,
    section_count integer,
    available_seats integer,
    total_count bigint
)
LANGUAGE plpgsql
STABLE
SECURITY DEFINER
SET search_path = pg_catalog, pg_temp
AS $$
DECLARE
    v_query text;
    v_pattern text;
    v_limit integer;
    v_offset integer;
BEGIN
    PERFORM 1 FROM iam.require_actor(p_digest, 'catalog.read');

    IF NOT EXISTS (SELECT 1 FROM scheduling.semesters s WHERE s.id = p_semester) THEN
        RAISE EXCEPTION 'Không tìm thấy học kỳ' USING ERRCODE = 'P0002';
    END IF;

    v_query := btrim(coalesce(p_query, ''));
    v_pattern := '%' || replace(replace(replace(v_query, '\', '\\'), '%', '\%'), '_', '\_') || '%';
    v_limit := greatest(1, least(coalesce(p_limit, 20), 100));
    v_offset := greatest(0, coalesce(p_offset, 0));

    RETURN QUERY
    WITH filtered AS (
        SELECT
            o.id AS offering_id,
            o.semester_id,
            c.id AS course_id,
            c.code AS course_code,
            c.name AS course_name,
            c.credits,
            c.is_common,
            COALESCE(sec_agg.section_count, 0)::integer AS section_count,
            COALESCE(sec_agg.available_seats, 0)::integer AS available_seats
        FROM scheduling.course_offerings o
        JOIN catalog.courses c ON c.id = o.course_id
        LEFT JOIN LATERAL (
            SELECT
                count(*)::integer AS section_count,
                COALESCE(sum(
                    CASE
                        WHEN NOT s.has_lab THEN greatest(s.capacity - s.current_enrollment, 0)
                        ELSE least(
                            greatest(s.capacity - s.current_enrollment, 0),
                            COALESCE(
                                (SELECT sum(greatest(l.capacity - l.current_enrollment, 0))
                                 FROM scheduling.lab_sections l
                                 WHERE l.section_id = s.id),
                                0
                            )
                        )
                    END
                ), 0)::integer AS available_seats
            FROM scheduling.sections s
            WHERE s.offering_id = o.id
              AND NOT EXISTS (
                  SELECT 1 FROM registration.section_cancellations sc WHERE sc.section_id = s.id
              )
              AND (
                  NOT s.has_lab
                  OR EXISTS (SELECT 1 FROM scheduling.lab_sections l WHERE l.section_id = s.id)
              )
        ) sec_agg ON true
        WHERE o.semester_id = p_semester
          AND (v_query = '' OR c.code ILIKE v_pattern ESCAPE '\' OR c.name ILIKE v_pattern ESCAPE '\')
    ),
    paged AS (
        SELECT f.*
        FROM filtered f
        ORDER BY f.course_code ASC, f.offering_id ASC
        LIMIT v_limit OFFSET v_offset
    )
    SELECT
        p.offering_id,
        p.semester_id,
        p.course_id,
        p.course_code,
        p.course_name,
        p.credits,
        p.is_common,
        p.section_count,
        p.available_seats,
        cnt.total_count
    FROM (SELECT count(*)::bigint AS total_count FROM filtered) cnt
    LEFT JOIN paged p ON true
    ORDER BY p.course_code ASC NULLS LAST, p.offering_id ASC NULLS LAST;
END
$$;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE FUNCTION api.my_enrollment_details(p_digest bytea, p_semester bigint)
RETURNS TABLE (
    enrollment_id bigint,
    offering_id bigint,
    course_id bigint,
    course_code text,
    course_name text,
    section_id bigint,
    section_code text,
    lab_id bigint,
    lab_code text,
    credits smallint,
    status text
)
LANGUAGE plpgsql
STABLE
SECURITY DEFINER
SET search_path = pg_catalog, pg_temp
AS $$
DECLARE
    actor record;
BEGIN
    SELECT * INTO STRICT actor FROM iam.require_actor(p_digest, 'enrollment.read');
    IF actor.profile_id IS NULL THEN
        RAISE EXCEPTION 'Chưa có hồ sơ sinh viên' USING ERRCODE = '42501';
    END IF;

    RETURN QUERY
    SELECT
        e.id,
        e.offering_id,
        c.id,
        c.code,
        c.name,
        e.section_id,
        s.code,
        e.lab_id,
        l.code,
        e.credits,
        e.status
    FROM registration.enrollments e
    JOIN scheduling.course_offerings o ON o.id = e.offering_id
    JOIN catalog.courses c ON c.id = o.course_id
    JOIN scheduling.sections s ON s.id = e.section_id
    LEFT JOIN scheduling.lab_sections l ON l.id = e.lab_id
    WHERE e.student_id = actor.profile_id
      AND o.semester_id = p_semester
    ORDER BY e.id;
END
$$;
-- +goose StatementEnd

REVOKE EXECUTE ON FUNCTION
    api.create_user(bytea, text, text, bigint),
    api.link_user_student(bytea, bigint, bigint),
    api.me(bytea),
    api.semesters(bytea),
    api.offerings(bytea, bigint, text, integer, integer),
    api.my_enrollment_details(bytea, bigint)
FROM PUBLIC;

GRANT EXECUTE ON FUNCTION
    api.create_user(bytea, text, text, bigint),
    api.link_user_student(bytea, bigint, bigint),
    api.me(bytea),
    api.semesters(bytea),
    api.offerings(bytea, bigint, text, integer, integer),
    api.my_enrollment_details(bytea, bigint)
TO reg_app;

RESET search_path;

-- +goose Down
SET LOCAL search_path = pg_catalog, pg_temp;

REVOKE EXECUTE ON FUNCTION
    api.my_enrollment_details(bytea, bigint),
    api.offerings(bytea, bigint, text, integer, integer),
    api.semesters(bytea),
    api.me(bytea),
    api.link_user_student(bytea, bigint, bigint),
    api.create_user(bytea, text, text, bigint)
FROM reg_app;

DROP FUNCTION IF EXISTS api.my_enrollment_details(bytea, bigint);
DROP FUNCTION IF EXISTS api.offerings(bytea, bigint, text, integer, integer);
DROP FUNCTION IF EXISTS api.semesters(bytea);
DROP FUNCTION IF EXISTS api.me(bytea);
DROP FUNCTION IF EXISTS api.link_user_student(bytea, bigint, bigint);
DROP FUNCTION IF EXISTS api.create_user(bytea, text, text, bigint);

DELETE FROM iam.role_permissions WHERE permission_code = 'catalog.read';
DELETE FROM iam.permissions WHERE code = 'catalog.read';

RESET search_path;
