-- Idempotent dev/CI role bootstrap for local PostgreSQL and isolated test databases.
-- Executed automatically on fresh container startup via /docker-entrypoint-initdb.d
-- and on demand via `make db-bootstrap`.

DO $$
BEGIN
    IF NOT EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'reg_owner') THEN
        CREATE ROLE reg_owner WITH LOGIN NOSUPERUSER NOCREATEDB NOCREATEROLE PASSWORD 'reg_owner';
    END IF;

    IF NOT EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'reg_app') THEN
        CREATE ROLE reg_app WITH LOGIN NOSUPERUSER NOCREATEDB NOCREATEROLE PASSWORD 'reg_app';
    END IF;

    IF NOT EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'reg_auth') THEN
        CREATE ROLE reg_auth WITH LOGIN NOSUPERUSER NOCREATEDB NOCREATEROLE PASSWORD 'reg_auth';
    END IF;

    EXECUTE format('GRANT CREATE ON DATABASE %I TO reg_owner', current_database());
END
$$;

REVOKE CREATE ON SCHEMA public FROM PUBLIC;
GRANT USAGE, CREATE ON SCHEMA public TO reg_owner;
