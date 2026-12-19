-- +goose Up
SET LOCAL search_path = pg_catalog, pg_temp;

CREATE TABLE audit.client_request_outcomes (
    student_id    bigint NOT NULL REFERENCES academic.students(id) ON DELETE CASCADE,
    request_id    uuid NOT NULL,
    operation     text NOT NULL CHECK (operation IN ('register', 'cancel')),
    status        text NOT NULL CHECK (status IN ('completed', 'rejected')),
    http_status   smallint NOT NULL CHECK (http_status IN (200, 204, 409)),
    result_code   text NOT NULL,
    detail        text NOT NULL,
    turn_no       bigint,
    enrollment_id bigint,
    policy_code   text,
    created_at    timestamptz NOT NULL DEFAULT clock_timestamp(),
    PRIMARY KEY (student_id, request_id)
);

COMMENT ON TABLE audit.client_request_outcomes IS
    'Kết quả cuối cùng theo mã yêu cầu (request_id) của sinh viên để phục hồi sau mất kết nối mà không gửi lại thao tác ghi.';

DROP FUNCTION api.request_section(bytea, bigint, bigint, bigint);

-- +goose StatementBegin
CREATE FUNCTION api.request_section(
    p_digest bytea,
    p_section bigint,
    p_lab bigint DEFAULT NULL,
    p_existing bigint DEFAULT NULL,
    p_request_id uuid DEFAULT NULL
)
RETURNS TABLE(turn_no bigint, accepted boolean, result_code text, detail text,
              enrollment_id bigint, policy_code text)
LANGUAGE plpgsql SECURITY DEFINER SET search_path = pg_catalog, pg_temp AS $$
DECLARE
    principal record;
    ticket audit.registration_receipts%ROWTYPE;
    existing_outcome audit.client_request_outcomes%ROWTYPE;
BEGIN
    SELECT * INTO STRICT principal FROM iam.require_actor(p_digest,
        CASE WHEN p_existing IS NULL THEN 'enrollment.create' ELSE 'enrollment.switch' END);
    IF principal.profile_id IS NULL THEN
        RAISE EXCEPTION 'Tài khoản chưa có hồ sơ sinh viên' USING ERRCODE='42501';
    END IF;

    IF p_request_id IS NOT NULL THEN
        PERFORM pg_catalog.pg_advisory_xact_lock(
            pg_catalog.hashtext(principal.profile_id::text),
            pg_catalog.hashtext(p_request_id::text)
        );
        SELECT * INTO existing_outcome
        FROM audit.client_request_outcomes o
        WHERE o.student_id = principal.profile_id
          AND o.request_id = p_request_id;
        IF FOUND THEN
            IF existing_outcome.operation <> 'register' THEN
                RAISE EXCEPTION 'Mã yêu cầu đã được sử dụng cho thao tác khác' USING ERRCODE='22004';
            END IF;
            RETURN QUERY SELECT
                existing_outcome.turn_no,
                (existing_outcome.status = 'completed'),
                existing_outcome.result_code,
                existing_outcome.detail,
                existing_outcome.enrollment_id,
                existing_outcome.policy_code;
            RETURN;
        END IF;
    END IF;

    IF p_existing IS NULL THEN
        PERFORM o.id FROM scheduling.course_offerings o JOIN scheduling.sections s ON s.offering_id=o.id
            WHERE s.id=p_section FOR NO KEY UPDATE OF o;
        IF EXISTS (SELECT 1 FROM registration.enrollments e WHERE e.student_id=principal.profile_id
                   AND e.section_id=p_section AND e.status='active' AND e.lab_id IS DISTINCT FROM p_lab)
        THEN RAISE EXCEPTION 'Đổi nhóm phải gửi mã đăng ký đang giữ' USING ERRCODE='P1018';
        END IF;
    END IF;

    ticket := registration.request_section(principal.profile_id, p_section, p_lab, p_existing);

    IF p_request_id IS NOT NULL THEN
        INSERT INTO audit.client_request_outcomes(
            student_id, request_id, operation, status, http_status,
            result_code, detail, turn_no, enrollment_id, policy_code
        )
        VALUES (
            principal.profile_id,
            p_request_id,
            'register',
            CASE WHEN ticket.accepted THEN 'completed' ELSE 'rejected' END,
            CASE WHEN ticket.accepted THEN 200 ELSE 409 END,
            ticket.result_code,
            ticket.detail,
            ticket.turn_no,
            ticket.enrollment_id,
            ticket.policy_code
        );
    END IF;

    RETURN QUERY SELECT ticket.turn_no, ticket.accepted, ticket.result_code,
                        ticket.detail, ticket.enrollment_id, ticket.policy_code;
END $$;
-- +goose StatementEnd

DROP FUNCTION api.cancel_enrollment(bytea, bigint);

-- +goose StatementBegin
CREATE FUNCTION api.cancel_enrollment(
    p_digest bytea,
    p_enrollment bigint,
    p_request_id uuid DEFAULT NULL
)
RETURNS void LANGUAGE plpgsql SECURITY DEFINER SET search_path = pg_catalog, pg_temp AS $$
DECLARE
    actor record;
    existing_outcome audit.client_request_outcomes%ROWTYPE;
BEGIN
    SELECT * INTO STRICT actor FROM iam.require_actor(p_digest, 'enrollment.cancel');
    IF actor.profile_id IS NULL THEN
        RAISE EXCEPTION 'Không có đăng ký phù hợp để hủy' USING ERRCODE='P1018';
    END IF;

    IF p_request_id IS NOT NULL THEN
        PERFORM pg_catalog.pg_advisory_xact_lock(
            pg_catalog.hashtext(actor.profile_id::text),
            pg_catalog.hashtext(p_request_id::text)
        );
        SELECT * INTO existing_outcome
        FROM audit.client_request_outcomes o
        WHERE o.student_id = actor.profile_id
          AND o.request_id = p_request_id;
        IF FOUND THEN
            IF existing_outcome.operation <> 'cancel' THEN
                RAISE EXCEPTION 'Mã yêu cầu đã được sử dụng cho thao tác khác' USING ERRCODE='22004';
            END IF;
            RETURN;
        END IF;
    END IF;

    IF NOT EXISTS (SELECT 1 FROM registration.enrollments
         WHERE id=p_enrollment AND student_id=actor.profile_id AND status='active') THEN
        RAISE EXCEPTION 'Không có đăng ký phù hợp để hủy' USING ERRCODE='P1018';
    END IF;

    PERFORM registration.cancel_enrollment(actor.profile_id, p_enrollment);

    IF p_request_id IS NOT NULL THEN
        INSERT INTO audit.client_request_outcomes(
            student_id, request_id, operation, status, http_status,
            result_code, detail, enrollment_id
        )
        VALUES (
            actor.profile_id,
            p_request_id,
            'cancel',
            'completed',
            204,
            '00000',
            'Thành công',
            p_enrollment
        );
    END IF;
EXCEPTION WHEN no_data_found THEN
    RAISE EXCEPTION 'Đăng ký đã thay đổi' USING ERRCODE='P1018';
END $$;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE FUNCTION api.registration_request_status(p_digest bytea, p_request_id uuid)
RETURNS TABLE(
    found boolean,
    operation text,
    status text,
    http_status smallint,
    result_code text,
    detail text,
    turn_no bigint,
    enrollment_id bigint,
    policy_code text
)
LANGUAGE plpgsql STABLE SECURITY DEFINER SET search_path = pg_catalog, pg_temp AS $$
DECLARE
    actor record;
    v_row audit.client_request_outcomes%ROWTYPE;
BEGIN
    SELECT * INTO STRICT actor FROM iam.require_actor(p_digest, 'enrollment.read');
    IF actor.profile_id IS NULL THEN
        RAISE EXCEPTION 'Tài khoản chưa có hồ sơ sinh viên' USING ERRCODE='42501';
    END IF;
    IF p_request_id IS NULL THEN
        RAISE EXCEPTION 'Thiếu mã yêu cầu' USING ERRCODE='22004';
    END IF;

    SELECT * INTO v_row
    FROM audit.client_request_outcomes o
    WHERE o.student_id = actor.profile_id
      AND o.request_id = p_request_id;

    IF NOT FOUND THEN
        RETURN QUERY SELECT false, NULL::text, NULL::text, NULL::smallint, NULL::text, NULL::text, NULL::bigint, NULL::bigint, NULL::text;
        RETURN;
    END IF;

    RETURN QUERY SELECT true, v_row.operation, v_row.status, v_row.http_status,
                        v_row.result_code, v_row.detail, v_row.turn_no, v_row.enrollment_id, v_row.policy_code;
END $$;
-- +goose StatementEnd

REVOKE EXECUTE ON FUNCTION
    api.request_section(bytea, bigint, bigint, bigint, uuid),
    api.cancel_enrollment(bytea, bigint, uuid),
    api.registration_request_status(bytea, uuid)
FROM PUBLIC;

GRANT EXECUTE ON FUNCTION
    api.request_section(bytea, bigint, bigint, bigint, uuid),
    api.cancel_enrollment(bytea, bigint, uuid),
    api.registration_request_status(bytea, uuid)
TO reg_app;

RESET search_path;

-- +goose Down
SET LOCAL search_path = pg_catalog, pg_temp;

REVOKE EXECUTE ON FUNCTION
    api.registration_request_status(bytea, uuid),
    api.cancel_enrollment(bytea, bigint, uuid),
    api.request_section(bytea, bigint, bigint, bigint, uuid)
FROM reg_app;

DROP FUNCTION IF EXISTS api.registration_request_status(bytea, uuid);
DROP FUNCTION IF EXISTS api.cancel_enrollment(bytea, bigint, uuid);
DROP FUNCTION IF EXISTS api.request_section(bytea, bigint, bigint, bigint, uuid);

-- +goose StatementBegin
CREATE FUNCTION api.request_section(p_digest bytea, p_section bigint,
                                p_lab bigint DEFAULT NULL, p_existing bigint DEFAULT NULL)
RETURNS TABLE(turn_no bigint, accepted boolean, result_code text, detail text,
              enrollment_id bigint, policy_code text)
LANGUAGE plpgsql SECURITY DEFINER SET search_path = pg_catalog, pg_temp AS $$
DECLARE
    principal record;
    ticket audit.registration_receipts%ROWTYPE;
BEGIN
    SELECT * INTO STRICT principal FROM iam.require_actor(p_digest,
        CASE WHEN p_existing IS NULL THEN 'enrollment.create' ELSE 'enrollment.switch' END);
    IF principal.profile_id IS NULL THEN
        RAISE EXCEPTION 'Tài khoản chưa có hồ sơ sinh viên' USING ERRCODE='42501';
    END IF;
    IF p_existing IS NULL THEN
        PERFORM o.id FROM scheduling.course_offerings o JOIN scheduling.sections s ON s.offering_id=o.id
            WHERE s.id=p_section FOR NO KEY UPDATE OF o;
        IF EXISTS (SELECT 1 FROM registration.enrollments e WHERE e.student_id=principal.profile_id
                   AND e.section_id=p_section AND e.status='active' AND e.lab_id IS DISTINCT FROM p_lab)
        THEN RAISE EXCEPTION 'Đổi nhóm phải gửi mã đăng ký đang giữ' USING ERRCODE='P1018';
        END IF;
    END IF;
    ticket:=registration.request_section(principal.profile_id,p_section,p_lab,p_existing);
    RETURN QUERY SELECT ticket.turn_no,ticket.accepted,ticket.result_code,
                        ticket.detail,ticket.enrollment_id,ticket.policy_code;
END $$;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE FUNCTION api.cancel_enrollment(p_digest bytea, p_enrollment bigint)
RETURNS void LANGUAGE plpgsql SECURITY DEFINER SET search_path = pg_catalog, pg_temp AS $$
DECLARE actor record;
BEGIN
    SELECT * INTO STRICT actor FROM iam.require_actor(p_digest,'enrollment.cancel');
    IF actor.profile_id IS NULL OR NOT EXISTS (SELECT 1 FROM registration.enrollments
         WHERE id=p_enrollment AND student_id=actor.profile_id AND status='active') THEN
        RAISE EXCEPTION 'Không có đăng ký phù hợp để hủy' USING ERRCODE='P1018';
    END IF;
    PERFORM registration.cancel_enrollment(actor.profile_id,p_enrollment);
EXCEPTION WHEN no_data_found THEN
    RAISE EXCEPTION 'Đăng ký đã thay đổi' USING ERRCODE='P1018';
END $$;
-- +goose StatementEnd

REVOKE EXECUTE ON FUNCTION
    api.request_section(bytea, bigint, bigint, bigint),
    api.cancel_enrollment(bytea, bigint)
FROM PUBLIC;

GRANT EXECUTE ON FUNCTION
    api.request_section(bytea, bigint, bigint, bigint),
    api.cancel_enrollment(bytea, bigint)
TO reg_app;

DROP TABLE IF EXISTS audit.client_request_outcomes;

RESET search_path;
