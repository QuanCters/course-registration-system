-- +goose Up
SET LOCAL search_path = pg_catalog, pg_temp;

-- 9. Tài khoản nội bộ và phân quyền nhiều vai trò. Một tài khoản sinh viên
-- liên kết tối đa một hồ sơ. Tài khoản cán bộ không bắt buộc có hồ sơ sinh viên.
CREATE TABLE iam.users (
    id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    username text NOT NULL CHECK (username=btrim(username) AND username<>''),
    password_hash text NOT NULL CHECK (password_hash LIKE '$argon2id$%'),
    is_active boolean NOT NULL DEFAULT true,
    student_id bigint UNIQUE REFERENCES academic.students(id),
    lecturer_id bigint UNIQUE REFERENCES academic.lecturers(id),
    auth_version bigint NOT NULL DEFAULT 1,
    created_at timestamptz NOT NULL DEFAULT clock_timestamp()
);
CREATE UNIQUE INDEX users_normalized_login ON iam.users(lower(username));
COMMENT ON COLUMN iam.users.password_hash IS 'Chuỗi PHC Argon2id có salt riêng, do dịch vụ xác thực tạo.';

CREATE TABLE iam.roles (
    code text PRIMARY KEY,
    name text NOT NULL
);
CREATE TABLE iam.permissions (
    code text PRIMARY KEY,
    name text NOT NULL
);
CREATE TABLE iam.user_roles (
    user_id bigint NOT NULL REFERENCES iam.users(id) ON DELETE CASCADE,
    role_code text NOT NULL REFERENCES iam.roles(code),
    PRIMARY KEY(user_id,role_code)
);
CREATE TABLE iam.role_permissions (
    role_code text NOT NULL REFERENCES iam.roles(code) ON DELETE CASCADE,
    permission_code text NOT NULL REFERENCES iam.permissions(code),
    PRIMARY KEY(role_code,permission_code)
);
INSERT INTO iam.roles VALUES ('student','Sinh viên'),('registrar','Phòng đào tạo'),('admin','Quản trị tài khoản');
INSERT INTO iam.permissions VALUES
    ('enrollment.create','Đăng ký lớp cho chính mình'),
    ('enrollment.switch','Đổi lớp của chính mình'),
    ('enrollment.cancel','Hủy đăng ký của chính mình'),
    ('enrollment.read','Xem đăng ký của chính mình'),
    ('section.review','Xem danh sách lớp và điều kiện cần xử lý'),
    ('section.cancel','Xác nhận hủy lớp thiếu sĩ số'),
    ('users.manage','Quản lý vai trò của tài khoản');
INSERT INTO iam.role_permissions VALUES
    ('student','enrollment.create'),('student','enrollment.switch'),
    ('student','enrollment.cancel'),('student','enrollment.read'),
    ('registrar','section.review'),('registrar','section.cancel'),
    ('admin','users.manage');

-- Mã phiên ngẫu nhiên chỉ gửi về ứng dụng. DB nhận bản băm SHA-256 của mã phiên.
CREATE TABLE iam.user_sessions (
    token_digest bytea PRIMARY KEY CHECK (octet_length(token_digest)=32),
    user_id bigint NOT NULL REFERENCES iam.users(id) ON DELETE CASCADE,
    auth_version bigint NOT NULL,
    created_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    expires_at timestamptz NOT NULL,
    CHECK (expires_at>created_at)
);
CREATE INDEX sessions_user ON iam.user_sessions(user_id);
CREATE INDEX sessions_expiry ON iam.user_sessions(expires_at);

-- +goose StatementBegin
CREATE FUNCTION iam.bump_auth_version() RETURNS trigger
LANGUAGE plpgsql SET search_path = pg_catalog, pg_temp AS $$
BEGIN
    IF (OLD.password_hash,OLD.is_active,OLD.student_id,OLD.lecturer_id)
         IS DISTINCT FROM (NEW.password_hash,NEW.is_active,NEW.student_id,NEW.lecturer_id)
    THEN NEW.auth_version:=OLD.auth_version+1;
    ELSE NEW.auth_version:=OLD.auth_version;
    END IF;
    RETURN NEW;
END $$;
-- +goose StatementEnd
CREATE TRIGGER users_invalidate_sessions BEFORE UPDATE ON iam.users
FOR EACH ROW EXECUTE FUNCTION iam.bump_auth_version();

-- +goose StatementBegin
CREATE FUNCTION iam.require_actor(p_digest bytea,p_permission text)
RETURNS TABLE (actor_id bigint,profile_id bigint) LANGUAGE plpgsql STABLE
SET search_path = pg_catalog, pg_temp AS $$
BEGIN
    SELECT u.id,u.student_id INTO actor_id,profile_id FROM iam.user_sessions x
    JOIN iam.users u ON u.id=x.user_id AND u.auth_version=x.auth_version
    WHERE x.token_digest=p_digest AND x.expires_at>statement_timestamp() AND u.is_active;
    IF NOT FOUND THEN RAISE EXCEPTION 'Phiên đăng nhập không hợp lệ' USING ERRCODE='28000'; END IF;
    IF NOT EXISTS (SELECT 1 FROM iam.user_roles ur
           JOIN iam.role_permissions rp ON rp.role_code=ur.role_code
           WHERE ur.user_id=actor_id AND rp.permission_code=p_permission)
    THEN RAISE EXCEPTION 'Tài khoản không có quyền thực hiện thao tác' USING ERRCODE='42501'; END IF;
    RETURN NEXT;
END $$;
-- +goose StatementEnd

-- 10. Giao diện SQL cho backend tin cậy. Tài khoản PostgreSQL của ứng dụng
-- chỉ nhận USAGE trên api và EXECUTE những hàm cần dùng.
-- Dùng chủ schema riêng, không chạy backend bằng tài khoản chủ hay superuser.

-- Chỉ dịch vụ xác thực được gọi hai hàm dưới. Không trả dữ liệu băm ra HTTP.
-- +goose StatementBegin
CREATE FUNCTION api.login_material(p_username text)
RETURNS TABLE(user_id bigint,password_hash text,auth_version bigint)
LANGUAGE sql STABLE SECURITY DEFINER SET search_path = pg_catalog, pg_temp AS $$
    SELECT u.id,u.password_hash,u.auth_version FROM iam.users u
    WHERE lower(u.username)=lower(btrim(p_username)) AND u.is_active
$$;
-- +goose StatementEnd

-- Chỉ gọi sau khi dịch vụ đã kiểm tra Argon2id. Mặc định phiên có hạn 8 giờ.
-- +goose StatementBegin
CREATE FUNCTION api.open_session(p_user bigint,p_version bigint,p_digest bytea)
RETURNS timestamptz LANGUAGE plpgsql SECURITY DEFINER
SET search_path = pg_catalog, pg_temp AS $$
DECLARE expiry timestamptz;
BEGIN
    INSERT INTO iam.user_sessions(token_digest,user_id,auth_version,expires_at)
    SELECT p_digest,u.id,u.auth_version,clock_timestamp()+interval '8 hours'
    FROM iam.users u WHERE u.id=p_user AND u.auth_version=p_version AND u.is_active
    RETURNING expires_at INTO expiry;
    IF NOT FOUND THEN RAISE EXCEPTION 'Thông tin xác thực đã thay đổi' USING ERRCODE='28000'; END IF;
    RETURN expiry;
END $$;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE FUNCTION api.logout(p_digest bytea)
RETURNS void LANGUAGE sql SECURITY DEFINER SET search_path = pg_catalog, pg_temp AS $$
    DELETE FROM iam.user_sessions WHERE token_digest=p_digest
$$;
-- +goose StatementEnd

-- Không chấp nhận student_id từ nội dung yêu cầu. Đổi lớp phải gửi mã đăng ký.
-- +goose StatementBegin
CREATE FUNCTION api.request_section(p_digest bytea,p_section bigint,
                                p_lab bigint DEFAULT NULL,p_existing bigint DEFAULT NULL)
RETURNS TABLE(turn_no bigint,accepted boolean,result_code text,detail text,
              enrollment_id bigint,policy_code text)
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
    -- Chặn trường hợp API tương thích tự hiểu yêu cầu mới là đổi TH.
    -- Kiểm tra dưới cùng khóa của đợt mở môn, tránh thay đổi giữa hai lần đọc.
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
CREATE FUNCTION api.cancel_enrollment(p_digest bytea,p_enrollment bigint)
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

-- +goose StatementBegin
CREATE FUNCTION api.my_enrollments(p_digest bytea,p_semester bigint)
RETURNS TABLE (enrollment_id bigint,offering_id bigint,section_id bigint,lab_id bigint,credits smallint,status text)
LANGUAGE plpgsql STABLE SECURITY DEFINER SET search_path = pg_catalog, pg_temp AS $$
DECLARE actor record;
BEGIN
    SELECT * INTO STRICT actor FROM iam.require_actor(p_digest,'enrollment.read');
    IF actor.profile_id IS NULL THEN RAISE EXCEPTION 'Chưa có hồ sơ sinh viên' USING ERRCODE='42501'; END IF;
    RETURN QUERY SELECT e.id,e.offering_id,e.section_id,e.lab_id,e.credits,e.status
      FROM registration.enrollments e JOIN scheduling.course_offerings o ON o.id=e.offering_id
      WHERE e.student_id=actor.profile_id AND o.semester_id=p_semester ORDER BY e.id;
END $$;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE FUNCTION api.class_options(p_digest bytea,p_offering bigint)
RETURNS SETOF scheduling.registration_options LANGUAGE plpgsql STABLE SECURITY DEFINER
SET search_path = pg_catalog, pg_temp AS $$
BEGIN
    PERFORM 1 FROM iam.require_actor(p_digest,'enrollment.read');
    RETURN QUERY SELECT op.* FROM scheduling.registration_options op WHERE op.offering_id=p_offering
        ORDER BY op.section_code,op.lab_code;
END $$;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE FUNCTION api.underfilled(p_digest bytea,p_semester bigint)
RETURNS SETOF scheduling.underfilled_sections LANGUAGE plpgsql STABLE SECURITY DEFINER
SET search_path = pg_catalog, pg_temp AS $$
BEGIN
    PERFORM 1 FROM iam.require_actor(p_digest,'section.review');
    RETURN QUERY SELECT v.* FROM scheduling.underfilled_sections v WHERE v.semester_id=p_semester;
END $$;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE FUNCTION api.review_corequisites(p_digest bytea,p_semester bigint)
RETURNS SETOF registration.corequisite_reviews LANGUAGE plpgsql STABLE SECURITY DEFINER
SET search_path = pg_catalog, pg_temp AS $$
BEGIN
    PERFORM 1 FROM iam.require_actor(p_digest,'section.review');
    RETURN QUERY SELECT v.* FROM registration.corequisite_reviews v WHERE v.semester_id=p_semester;
END $$;
-- +goose StatementEnd

ALTER TABLE registration.section_cancellations ADD COLUMN confirmed_by_user_id bigint REFERENCES iam.users(id);
-- +goose StatementBegin
CREATE FUNCTION api.cancel_underfilled(p_digest bytea,p_section bigint,p_reason text)
RETURNS integer LANGUAGE plpgsql SECURITY DEFINER SET search_path = pg_catalog, pg_temp AS $$
DECLARE actor record; n integer;
BEGIN
    SELECT * INTO STRICT actor FROM iam.require_actor(p_digest,'section.cancel');
    n:=registration.cancel_underfilled_section(p_section,actor.actor_id::text,p_reason);
    UPDATE registration.section_cancellations SET confirmed_by_user_id=actor.actor_id WHERE section_id=p_section;
    RETURN n;
END $$;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE FUNCTION api.set_role(p_digest bytea,p_user bigint,p_role text,p_enabled boolean)
RETURNS void LANGUAGE plpgsql SECURITY DEFINER SET search_path = pg_catalog, pg_temp AS $$
BEGIN
    PERFORM 1 FROM iam.require_actor(p_digest,'users.manage');
    IF p_enabled IS TRUE THEN
        INSERT INTO iam.user_roles(user_id,role_code) VALUES (p_user,p_role) ON CONFLICT DO NOTHING;
    ELSIF p_enabled IS FALSE THEN
        DELETE FROM iam.user_roles WHERE user_id=p_user AND role_code=p_role;
    ELSE RAISE EXCEPTION 'Phải chỉ rõ cấp hay thu hồi quyền' USING ERRCODE='22004';
    END IF;
END $$;
-- +goose StatementEnd
-- Vai trò dịch vụ chỉ nhận quyền gọi từng hàm api qua gin/grants.sql.
REVOKE EXECUTE ON FUNCTION
    registration.seed_registration_periods(),
    registration.guard_registration_periods(),
    registration.active_period(bigint,text),
    policy.credit_limit(bigint,bigint),
    scheduling.validate_class_period(),
    scheduling.validate_weekly_schedule(),
    scheduling.validate_week_skip(),
    scheduling.guard_semester_weeks(),
    registration.sync_enrollment_count(),
    registration.reset_enrollment_counts(),
    policy.unmet_requirement_groups(bigint,bigint,bigint),
    policy.unmet_recommendations(bigint,bigint),
    registration.enforce_corequisites(),
    policy.elective_usage(bigint),
    policy.semester_usage(bigint,bigint),
    policy.below_minimum(bigint),
    policy.evaluate_registration_policy(bigint,bigint),
    registration.decide_section(bigint,bigint,bigint,bigint),
    registration.request_section(bigint,bigint,bigint,bigint),
    registration.apply_section(bigint,bigint,bigint,bigint),
    registration.register_section(bigint,bigint,bigint),
    registration.switch_section(bigint,bigint,bigint,bigint),
    registration.cancel_enrollment(bigint,bigint),
    registration.close_enrollment(bigint,boolean),
    registration.cancel_underfilled_section(bigint,text,text),
    iam.bump_auth_version(),
    iam.require_actor(bytea,text),
    api.login_material(text),
    api.open_session(bigint,bigint,bytea),
    api.logout(bytea),
    api.request_section(bytea,bigint,bigint,bigint),
    api.cancel_enrollment(bytea,bigint),
    api.my_enrollments(bytea,bigint),
    api.class_options(bytea,bigint),
    api.underfilled(bytea,bigint),
    api.review_corequisites(bytea,bigint),
    api.cancel_underfilled(bytea,bigint,text),
    api.set_role(bytea,bigint,text,boolean)
FROM PUBLIC;

RESET search_path;

-- +goose Down
SET LOCAL search_path = pg_catalog, pg_temp;

DROP FUNCTION IF EXISTS api.set_role(bytea, bigint, text, boolean);
DROP FUNCTION IF EXISTS api.cancel_underfilled(bytea, bigint, text);
ALTER TABLE registration.section_cancellations DROP COLUMN IF EXISTS confirmed_by_user_id;
DROP FUNCTION IF EXISTS api.review_corequisites(bytea, bigint);
DROP FUNCTION IF EXISTS api.underfilled(bytea, bigint);
DROP FUNCTION IF EXISTS api.class_options(bytea, bigint);
DROP FUNCTION IF EXISTS api.my_enrollments(bytea, bigint);
DROP FUNCTION IF EXISTS api.cancel_enrollment(bytea, bigint);
DROP FUNCTION IF EXISTS api.request_section(bytea, bigint, bigint, bigint);
DROP FUNCTION IF EXISTS api.logout(bytea);
DROP FUNCTION IF EXISTS api.open_session(bigint, bigint, bytea);
DROP FUNCTION IF EXISTS api.login_material(text);
DROP FUNCTION IF EXISTS iam.require_actor(bytea, text);
DROP TRIGGER IF EXISTS users_invalidate_sessions ON iam.users;
DROP FUNCTION IF EXISTS iam.bump_auth_version();
DROP TABLE IF EXISTS iam.user_sessions;
DROP TABLE IF EXISTS iam.role_permissions;
DROP TABLE IF EXISTS iam.user_roles;
DROP TABLE IF EXISTS iam.permissions;
DROP TABLE IF EXISTS iam.roles;
DROP TABLE IF EXISTS iam.users;

RESET search_path;
