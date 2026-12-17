-- +goose Up
SET LOCAL search_path = pg_catalog, pg_temp;

-- +goose StatementBegin
DO $$
BEGIN
    IF NOT EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'reg_app')
       OR NOT EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'reg_auth') THEN
        RAISE EXCEPTION 'Required PostgreSQL roles reg_app and reg_auth must be bootstrapped before running migrations';
    END IF;
END
$$;
-- +goose StatementEnd

GRANT USAGE ON SCHEMA api TO reg_app, reg_auth;
GRANT EXECUTE ON FUNCTION api.login_material(text),
   api.open_session(bigint,bigint,bytea) TO reg_auth;
GRANT EXECUTE ON FUNCTION api.logout(bytea),
   api.request_section(bytea,bigint,bigint,bigint),
   api.cancel_enrollment(bytea,bigint),
   api.my_enrollments(bytea,bigint),
   api.class_options(bytea,bigint),
   api.underfilled(bytea,bigint),
   api.review_corequisites(bytea,bigint),
   api.cancel_underfilled(bytea,bigint,text),
   api.set_role(bytea,bigint,text,boolean) TO reg_app;

RESET search_path;

-- +goose Down
SET LOCAL search_path = pg_catalog, pg_temp;

REVOKE EXECUTE ON FUNCTION api.logout(bytea),
   api.request_section(bytea,bigint,bigint,bigint),
   api.cancel_enrollment(bytea,bigint),
   api.my_enrollments(bytea,bigint),
   api.class_options(bytea,bigint),
   api.underfilled(bytea,bigint),
   api.review_corequisites(bytea,bigint),
   api.cancel_underfilled(bytea,bigint,text),
   api.set_role(bytea,bigint,text,boolean) FROM reg_app;
REVOKE EXECUTE ON FUNCTION api.login_material(text),
   api.open_session(bigint,bigint,bytea) FROM reg_auth;
REVOKE USAGE ON SCHEMA api FROM reg_app, reg_auth;

RESET search_path;
