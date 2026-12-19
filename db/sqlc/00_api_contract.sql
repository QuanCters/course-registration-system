-- Codegen contract ONLY for sqlc (`sqlc generate`).
-- NEVER execute this file against PostgreSQL; `db/migrations/` holds the authoritative schema.

CREATE SCHEMA scheduling;
CREATE SCHEMA registration;
CREATE SCHEMA api;

-- Models the column names, types, and nullability of view `scheduling.registration_options`.
CREATE TABLE scheduling.registration_options (
    offering_id        bigint NOT NULL,
    section_id         bigint NOT NULL,
    section_code       text NOT NULL,
    lab_id             bigint,
    lab_code           text,
    section_capacity   smallint NOT NULL,
    lab_capacity       smallint,
    section_enrollment integer NOT NULL,
    lab_enrollment     integer,
    section_remaining  integer NOT NULL,
    lab_remaining      integer,
    available_seats    integer NOT NULL
);

-- Models the column names, types, and nullability of view `scheduling.underfilled_sections`.
CREATE TABLE scheduling.underfilled_sections (
    section_id      bigint NOT NULL,
    section_code    text NOT NULL,
    offering_id     bigint NOT NULL,
    semester_id     bigint NOT NULL,
    course_id       bigint NOT NULL,
    capacity        smallint NOT NULL,
    min_enrollment  smallint,
    active_count    integer NOT NULL,
    remaining_seats integer NOT NULL,
    cancelled_at    timestamptz,
    has_results     boolean NOT NULL,
    underfilled     boolean NOT NULL,
    missing_count   integer NOT NULL
);

-- Models the column names, types, and nullability of view `registration.corequisite_reviews`.
CREATE TABLE registration.corequisite_reviews (
    enrollment_id         bigint NOT NULL,
    student_id            bigint NOT NULL,
    section_id            bigint NOT NULL,
    lab_id                bigint,
    semester_id           bigint NOT NULL,
    course_id             bigint NOT NULL,
    group_no              integer NOT NULL,
    cancelled_section_ids bigint[] NOT NULL,
    last_cancellation_at  timestamptz NOT NULL,
    missing_requirement   text NOT NULL
);

CREATE FUNCTION api.open_session(p_user bigint, p_version bigint, p_digest bytea)
RETURNS timestamptz
LANGUAGE sql
AS $$ SELECT clock_timestamp() $$;

CREATE FUNCTION api.logout(p_digest bytea)
RETURNS void
LANGUAGE sql
AS $$ SELECT NULL::void $$;

CREATE FUNCTION api.cancel_enrollment(p_digest bytea, p_enrollment bigint, p_request_id uuid)
RETURNS void
LANGUAGE sql
AS $$ SELECT NULL::void $$;

CREATE FUNCTION api.class_options(p_digest bytea, p_offering bigint)
RETURNS SETOF scheduling.registration_options
LANGUAGE sql
AS $$ SELECT * FROM scheduling.registration_options $$;

CREATE FUNCTION api.underfilled(p_digest bytea, p_semester bigint)
RETURNS SETOF scheduling.underfilled_sections
LANGUAGE sql
AS $$ SELECT * FROM scheduling.underfilled_sections $$;

CREATE FUNCTION api.review_corequisites(p_digest bytea, p_semester bigint)
RETURNS SETOF registration.corequisite_reviews
LANGUAGE sql
AS $$ SELECT * FROM registration.corequisite_reviews $$;

CREATE FUNCTION api.cancel_underfilled(p_digest bytea, p_section bigint, p_reason text)
RETURNS integer
LANGUAGE sql
AS $$ SELECT 0 $$;

CREATE FUNCTION api.set_role(p_digest bytea, p_user bigint, p_role text, p_enabled boolean)
RETURNS void
LANGUAGE sql
AS $$ SELECT NULL::void $$;

CREATE FUNCTION api.create_user(p_digest bytea, p_username text, p_password_hash text, p_student_id bigint)
RETURNS bigint
LANGUAGE sql
AS $$ SELECT 0::bigint $$;

CREATE FUNCTION api.link_user_student(p_digest bytea, p_user_id bigint, p_student_id bigint)
RETURNS void
LANGUAGE sql
AS $$ SELECT NULL::void $$;
