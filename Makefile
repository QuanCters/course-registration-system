POSTGRES_HOST ?= localhost
POSTGRES_PORT ?= 5432
POSTGRES_USER ?= postgres
POSTGRES_PASSWORD ?= postgres
POSTGRES_DB ?= course_registration
POSTGRES_SSLMODE ?= disable

DATABASE_URL ?= postgres://reg_app:reg_app@$(POSTGRES_HOST):$(POSTGRES_PORT)/$(POSTGRES_DB)?sslmode=$(POSTGRES_SSLMODE)
AUTH_DATABASE_URL ?= postgres://reg_auth:reg_auth@$(POSTGRES_HOST):$(POSTGRES_PORT)/$(POSTGRES_DB)?sslmode=$(POSTGRES_SSLMODE)
MIGRATION_DATABASE_URL ?= postgres://reg_owner:reg_owner@$(POSTGRES_HOST):$(POSTGRES_PORT)/$(POSTGRES_DB)?sslmode=$(POSTGRES_SSLMODE)
BOOTSTRAP_DATABASE_URL ?= postgres://$(POSTGRES_USER):$(POSTGRES_PASSWORD)@$(POSTGRES_HOST):$(POSTGRES_PORT)/$(POSTGRES_DB)?sslmode=$(POSTGRES_SSLMODE)
BOOTSTRAP_ADMIN_URL ?= postgres://$(POSTGRES_USER):$(POSTGRES_PASSWORD)@$(POSTGRES_HOST):$(POSTGRES_PORT)/postgres?sslmode=$(POSTGRES_SSLMODE)

# Isolated database defaults for integration and load tests.
# Integration tests target TEST_DB (default course_registration_test);
# load benchmarks target LOAD_DB (default course_registration_load).
TEST_DB ?= course_registration_test
TEST_OWNER_DSN ?= postgres://reg_owner:reg_owner@$(POSTGRES_HOST):$(POSTGRES_PORT)/$(TEST_DB)?sslmode=$(POSTGRES_SSLMODE)
TEST_API_DSN ?= postgres://reg_app:reg_app@$(POSTGRES_HOST):$(POSTGRES_PORT)/$(TEST_DB)?sslmode=$(POSTGRES_SSLMODE)
TEST_AUTH_DSN ?= postgres://reg_auth:reg_auth@$(POSTGRES_HOST):$(POSTGRES_PORT)/$(TEST_DB)?sslmode=$(POSTGRES_SSLMODE)

LOAD_DB ?= course_registration_load
ifeq ($(origin TEST_OWNER_DSN),file)
LOAD_OWNER_DSN ?= postgres://reg_owner:reg_owner@$(POSTGRES_HOST):$(POSTGRES_PORT)/$(LOAD_DB)?sslmode=$(POSTGRES_SSLMODE)
else
LOAD_OWNER_DSN ?= $(TEST_OWNER_DSN)
endif
ifeq ($(origin TEST_API_DSN),file)
LOAD_API_DSN ?= postgres://reg_app:reg_app@$(POSTGRES_HOST):$(POSTGRES_PORT)/$(LOAD_DB)?sslmode=$(POSTGRES_SSLMODE)
else
LOAD_API_DSN ?= $(TEST_API_DSN)
endif
ifeq ($(origin TEST_AUTH_DSN),file)
LOAD_AUTH_DSN ?= postgres://reg_auth:reg_auth@$(POSTGRES_HOST):$(POSTGRES_PORT)/$(LOAD_DB)?sslmode=$(POSTGRES_SSLMODE)
else
LOAD_AUTH_DSN ?= $(TEST_AUTH_DSN)
endif

.PHONY: run build test test-integration test-load vet fmt tidy db-up db-down db-bootstrap db-test-reset sqlc migrate-up migrate-down migrate-status migrate-create

run:
	go run ./cmd/api

build:
	go build -o bin/api ./cmd/api

test:
	go test ./...

test-integration:
	DATABASE_URL="$(TEST_API_DSN)" AUTH_DATABASE_URL="$(TEST_AUTH_DSN)" TEST_OWNER_DSN="$(TEST_OWNER_DSN)" TEST_API_DSN="$(TEST_API_DSN)" TEST_AUTH_DSN="$(TEST_AUTH_DSN)" go test -tags integration -count=1 ./...

test-load:
	TEST_OWNER_DSN="$(LOAD_OWNER_DSN)" TEST_API_DSN="$(LOAD_API_DSN)" TEST_AUTH_DSN="$(LOAD_AUTH_DSN)" go test -tags load -count=1 -v ./internal/server/...

vet:
	go vet ./...

fmt:
	gofmt -w cmd internal

tidy:
	go mod tidy

db-up:
	docker compose -f docker/compose.local.yaml up -d --wait

db-down:
	docker compose -f docker/compose.local.yaml down

db-bootstrap:
	psql -v ON_ERROR_STOP=1 "$(BOOTSTRAP_DATABASE_URL)" -f db/init/01_create_roles.sql

db-test-reset:
	@case "$(TEST_DB)" in ""|*[!a-zA-Z0-9_]*) echo "invalid TEST_DB: $(TEST_DB)" && exit 1;; esac
	@[ "$(TEST_DB)" != "$(POSTGRES_DB)" ] || (echo "TEST_DB must not equal POSTGRES_DB" && exit 1)
	psql -v ON_ERROR_STOP=1 "$(BOOTSTRAP_ADMIN_URL)" -c "DROP DATABASE IF EXISTS \"$(TEST_DB)\" WITH (FORCE);"
	psql -v ON_ERROR_STOP=1 "$(BOOTSTRAP_ADMIN_URL)" -c "CREATE DATABASE \"$(TEST_DB)\";"
	psql -v ON_ERROR_STOP=1 "postgres://$(POSTGRES_USER):$(POSTGRES_PASSWORD)@$(POSTGRES_HOST):$(POSTGRES_PORT)/$(TEST_DB)?sslmode=$(POSTGRES_SSLMODE)" -f db/init/01_create_roles.sql
	@if ls db/migrations/*.sql >/dev/null 2>&1; then goose -dir db/migrations postgres "$(TEST_OWNER_DSN)" up; fi

sqlc:
	sqlc generate

migrate-up:
	goose -dir db/migrations postgres "$(MIGRATION_DATABASE_URL)" up

migrate-down:
	goose -dir db/migrations postgres "$(MIGRATION_DATABASE_URL)" down

migrate-status:
	goose -dir db/migrations postgres "$(MIGRATION_DATABASE_URL)" status

migrate-create:
	@test -n "$(name)" || (echo "usage: make migrate-create name=create_users" && exit 1)
	goose -dir db/migrations create "$(name)" sql
