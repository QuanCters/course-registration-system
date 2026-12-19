-- +goose Up
SET LOCAL search_path = pg_catalog, pg_temp;

ALTER TABLE audit.client_request_outcomes
    ADD COLUMN has_request_params boolean NOT NULL DEFAULT false,
    ADD COLUMN section_id bigint,
    ADD COLUMN lab_id bigint,
    ADD COLUMN existing_id bigint,
    ADD COLUMN target_enrollment_id bigint;

-- Backfill legacy 00008 request outcomes when source receipts or cancel target IDs exist.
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

COMMENT ON COLUMN audit.client_request_outcomes.has_request_params IS
    'True when original request parameters were captured (migration 00010+) or backfilled from receipts/enrollment_id; false preserves replay compatibility for un-backfillable legacy 00008 outcomes.';

DROP FUNCTION api.request_section(bytea, bigint, bigint, bigint, uuid);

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
    v_err_code text;
    v_err_detail text;
    v_has_ticket boolean := false;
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
                RAISE EXCEPTION 'Mã yêu cầu đã được sử dụng cho thao tác khác' USING ERRCODE='P1024';
            END IF;
            IF existing_outcome.has_request_params AND (
                existing_outcome.section_id IS DISTINCT FROM p_section OR
                existing_outcome.lab_id IS DISTINCT FROM p_lab OR
                existing_outcome.existing_id IS DISTINCT FROM p_existing
            ) THEN
                RAISE EXCEPTION 'Mã yêu cầu đã được sử dụng cho thao tác hoặc tham số khác' USING ERRCODE='P1024';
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

        BEGIN
            IF p_existing IS NULL THEN
                PERFORM o.id FROM scheduling.course_offerings o JOIN scheduling.sections s ON s.offering_id=o.id
                    WHERE s.id=p_section FOR NO KEY UPDATE OF o;
                IF EXISTS (SELECT 1 FROM registration.enrollments e WHERE e.student_id=principal.profile_id
                           AND e.section_id=p_section AND e.status='active' AND e.lab_id IS DISTINCT FROM p_lab)
                THEN RAISE EXCEPTION 'Đổi nhóm phải gửi mã đăng ký đang giữ' USING ERRCODE='P1018';
                END IF;
            END IF;

            ticket := registration.request_section(principal.profile_id, p_section, p_lab, p_existing);
            v_has_ticket := true;
        EXCEPTION WHEN OTHERS THEN
            IF SQLSTATE NOT LIKE 'P1___' THEN
                RAISE;
            END IF;
            GET STACKED DIAGNOSTICS v_err_code = RETURNED_SQLSTATE, v_err_detail = MESSAGE_TEXT;
            v_has_ticket := false;
        END;

        IF v_has_ticket THEN
            INSERT INTO audit.client_request_outcomes(
                student_id, request_id, operation, status, http_status,
                result_code, detail, turn_no, enrollment_id, policy_code,
                has_request_params, section_id, lab_id, existing_id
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
                ticket.policy_code,
                true,
                p_section,
                p_lab,
                p_existing
            );
            RETURN QUERY SELECT ticket.turn_no, ticket.accepted, ticket.result_code,
                                ticket.detail, ticket.enrollment_id, ticket.policy_code;
            RETURN;
        END IF;

        INSERT INTO audit.client_request_outcomes(
            student_id, request_id, operation, status, http_status,
            result_code, detail, turn_no, enrollment_id, policy_code,
            has_request_params, section_id, lab_id, existing_id
        )
        VALUES (
            principal.profile_id,
            p_request_id,
            'register',
            'rejected',
            409,
            v_err_code,
            v_err_detail,
            NULL,
            NULL,
            NULL,
            true,
            p_section,
            p_lab,
            p_existing
        );
        RETURN QUERY SELECT NULL::bigint, false, v_err_code, v_err_detail, NULL::bigint, NULL::text;
        RETURN;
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
    RETURN QUERY SELECT ticket.turn_no, ticket.accepted, ticket.result_code,
                        ticket.detail, ticket.enrollment_id, ticket.policy_code;
END $$;
-- +goose StatementEnd

DROP FUNCTION api.cancel_enrollment(bytea, bigint, uuid);

-- +goose StatementBegin
CREATE FUNCTION api.cancel_enrollment(
    p_digest bytea,
    p_enrollment bigint,
    p_request_id uuid DEFAULT NULL
)
RETURNS TABLE(accepted boolean, result_code text, detail text)
LANGUAGE plpgsql SECURITY DEFINER SET search_path = pg_catalog, pg_temp AS $$
DECLARE
    actor record;
    existing_outcome audit.client_request_outcomes%ROWTYPE;
    v_accepted boolean := true;
    v_err_code text := '00000';
    v_err_detail text := 'Thành công';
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
                RAISE EXCEPTION 'Mã yêu cầu đã được sử dụng cho thao tác khác' USING ERRCODE='P1024';
            END IF;
            IF existing_outcome.has_request_params AND
               existing_outcome.target_enrollment_id IS DISTINCT FROM p_enrollment THEN
                RAISE EXCEPTION 'Mã yêu cầu đã được sử dụng cho thao tác hoặc tham số khác' USING ERRCODE='P1024';
            END IF;
            RETURN QUERY SELECT
                (existing_outcome.status = 'completed'),
                existing_outcome.result_code,
                existing_outcome.detail;
            RETURN;
        END IF;

        BEGIN
            IF NOT EXISTS (
                SELECT 1 FROM registration.enrollments
                WHERE id = p_enrollment AND student_id = actor.profile_id AND status = 'active'
            ) THEN
                RAISE EXCEPTION 'Không có đăng ký phù hợp để hủy' USING ERRCODE = 'P1018';
            END IF;

            PERFORM registration.cancel_enrollment(actor.profile_id, p_enrollment);
        EXCEPTION
            WHEN no_data_found THEN
                v_accepted := false;
                v_err_code := 'P1018';
                v_err_detail := 'Đăng ký đã thay đổi';
            WHEN OTHERS THEN
                IF SQLSTATE NOT LIKE 'P1___' THEN
                    RAISE;
                END IF;
                GET STACKED DIAGNOSTICS v_err_code = RETURNED_SQLSTATE, v_err_detail = MESSAGE_TEXT;
                v_accepted := false;
        END;

        IF v_accepted THEN
            INSERT INTO audit.client_request_outcomes(
                student_id, request_id, operation, status, http_status,
                result_code, detail, enrollment_id,
                has_request_params, target_enrollment_id
            )
            VALUES (
                actor.profile_id,
                p_request_id,
                'cancel',
                'completed',
                204,
                '00000',
                'Thành công',
                p_enrollment,
                true,
                p_enrollment
            );
        ELSE
            INSERT INTO audit.client_request_outcomes(
                student_id, request_id, operation, status, http_status,
                result_code, detail, enrollment_id,
                has_request_params, target_enrollment_id
            )
            VALUES (
                actor.profile_id,
                p_request_id,
                'cancel',
                'rejected',
                409,
                v_err_code,
                v_err_detail,
                NULL,
                true,
                p_enrollment
            );
        END IF;

        RETURN QUERY SELECT v_accepted, v_err_code, v_err_detail;
        RETURN;
    END IF;

    BEGIN
        IF NOT EXISTS (SELECT 1 FROM registration.enrollments
             WHERE id=p_enrollment AND student_id=actor.profile_id AND status='active') THEN
            RAISE EXCEPTION 'Không có đăng ký phù hợp để hủy' USING ERRCODE='P1018';
        END IF;
        PERFORM registration.cancel_enrollment(actor.profile_id, p_enrollment);
    EXCEPTION WHEN no_data_found THEN
        RAISE EXCEPTION 'Đăng ký đã thay đổi' USING ERRCODE='P1018';
    END;

    RETURN QUERY SELECT true, '00000'::text, 'Thành công'::text;
END $$;
-- +goose StatementEnd

REVOKE EXECUTE ON FUNCTION
    api.request_section(bytea, bigint, bigint, bigint, uuid),
    api.cancel_enrollment(bytea, bigint, uuid)
FROM PUBLIC;

GRANT EXECUTE ON FUNCTION
    api.request_section(bytea, bigint, bigint, bigint, uuid),
    api.cancel_enrollment(bytea, bigint, uuid)
TO reg_app;

RESET search_path;

-- +goose Down
SET LOCAL search_path = pg_catalog, pg_temp;

REVOKE EXECUTE ON FUNCTION
    api.cancel_enrollment(bytea, bigint, uuid),
    api.request_section(bytea, bigint, bigint, bigint, uuid)
FROM reg_app;

DROP FUNCTION IF EXISTS api.cancel_enrollment(bytea, bigint, uuid);
DROP FUNCTION IF EXISTS api.request_section(bytea, bigint, bigint, bigint, uuid);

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

REVOKE EXECUTE ON FUNCTION
    api.request_section(bytea, bigint, bigint, bigint, uuid),
    api.cancel_enrollment(bytea, bigint, uuid)
FROM PUBLIC;

GRANT EXECUTE ON FUNCTION
    api.request_section(bytea, bigint, bigint, bigint, uuid),
    api.cancel_enrollment(bytea, bigint, uuid)
TO reg_app;

ALTER TABLE audit.client_request_outcomes
    DROP COLUMN IF EXISTS target_enrollment_id,
    DROP COLUMN IF EXISTS existing_id,
    DROP COLUMN IF EXISTS lab_id,
    DROP COLUMN IF EXISTS section_id,
    DROP COLUMN IF EXISTS has_request_params;

RESET search_path;
