-- name: OpenSession :one
SELECT api.open_session(
    sqlc.arg(user_id)::bigint,
    sqlc.arg(auth_version)::bigint,
    sqlc.arg(token_digest)::bytea
) AS expires_at;

-- name: Logout :exec
SELECT api.logout(sqlc.arg(token_digest)::bytea);

-- name: CancelEnrollment :exec
SELECT api.cancel_enrollment(
    sqlc.arg(token_digest)::bytea,
    sqlc.arg(enrollment_id)::bigint,
    sqlc.narg(request_id)::uuid
);

-- name: ClassOptions :many
SELECT
    offering_id,
    section_id,
    section_code,
    lab_id,
    lab_code,
    section_capacity,
    lab_capacity,
    section_enrollment,
    lab_enrollment,
    section_remaining,
    lab_remaining,
    available_seats
FROM api.class_options(
    sqlc.arg(token_digest)::bytea,
    sqlc.arg(offering_id)::bigint
);

-- name: UnderfilledSections :many
SELECT
    section_id,
    section_code,
    offering_id,
    semester_id,
    course_id,
    capacity,
    min_enrollment,
    active_count,
    remaining_seats,
    cancelled_at,
    has_results,
    underfilled,
    missing_count
FROM api.underfilled(
    sqlc.arg(token_digest)::bytea,
    sqlc.arg(semester_id)::bigint
);

-- name: ReviewCorequisites :many
SELECT
    enrollment_id,
    student_id,
    section_id,
    lab_id,
    semester_id,
    course_id,
    group_no,
    cancelled_section_ids,
    last_cancellation_at,
    missing_requirement
FROM api.review_corequisites(
    sqlc.arg(token_digest)::bytea,
    sqlc.arg(semester_id)::bigint
);

-- name: CancelUnderfilled :one
SELECT api.cancel_underfilled(
    sqlc.arg(token_digest)::bytea,
    sqlc.arg(section_id)::bigint,
    sqlc.arg(reason)::text
) AS cancelled_count;

-- name: SetRole :exec
SELECT api.set_role(
    sqlc.arg(token_digest)::bytea,
    sqlc.arg(user_id)::bigint,
    sqlc.arg(role_code)::text,
    sqlc.arg(enabled)::boolean
);

-- name: CreateUser :one
SELECT api.create_user(
    sqlc.arg(token_digest)::bytea,
    sqlc.arg(username)::text,
    sqlc.arg(password_hash)::text,
    sqlc.narg(student_id)::bigint
) AS user_id;

-- name: LinkUserStudent :exec
SELECT api.link_user_student(
    sqlc.arg(token_digest)::bytea,
    sqlc.arg(user_id)::bigint,
    sqlc.narg(student_id)::bigint
);
