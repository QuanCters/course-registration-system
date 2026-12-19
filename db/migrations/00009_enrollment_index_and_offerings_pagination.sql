-- +goose Up
SET LOCAL search_path = pg_catalog, pg_temp;

CREATE INDEX enrollments_student_offering_all
ON registration.enrollments (
    student_id,
    offering_id
);

-- +goose StatementBegin
CREATE OR REPLACE FUNCTION api.offerings(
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
            c.is_common
        FROM scheduling.course_offerings o
        JOIN catalog.courses c ON c.id = o.course_id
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
        CASE
            WHEN p.offering_id IS NULL THEN NULL::integer
            ELSE COALESCE(sec_agg.section_count, 0)::integer
        END AS section_count,
        CASE
            WHEN p.offering_id IS NULL THEN NULL::integer
            ELSE COALESCE(sec_agg.available_seats, 0)::integer
        END AS available_seats,
        cnt.total_count
    FROM (SELECT count(*)::bigint AS total_count FROM filtered) cnt
    LEFT JOIN paged p ON true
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
        WHERE p.offering_id IS NOT NULL
          AND s.offering_id = p.offering_id
          AND NOT EXISTS (
              SELECT 1 FROM registration.section_cancellations sc WHERE sc.section_id = s.id
          )
          AND (
              NOT s.has_lab
              OR EXISTS (SELECT 1 FROM scheduling.lab_sections l WHERE l.section_id = s.id)
          )
    ) sec_agg ON true
    ORDER BY p.course_code ASC NULLS LAST, p.offering_id ASC NULLS LAST;
END
$$;
-- +goose StatementEnd

RESET search_path;

-- +goose Down
SET LOCAL search_path = pg_catalog, pg_temp;

-- +goose StatementBegin
CREATE OR REPLACE FUNCTION api.offerings(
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

DROP INDEX IF EXISTS registration.enrollments_student_offering_all;

RESET search_path;
