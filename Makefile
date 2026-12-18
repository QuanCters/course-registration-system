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
# Integration targets TEST_DB (default course_registration_test);
# load targets LOAD_DB (default course_registration_load). Never alias one to the other.
TEST_DB ?= course_registration_test
TEST_OWNER_DSN ?= postgres://reg_owner:reg_owner@$(POSTGRES_HOST):$(POSTGRES_PORT)/$(TEST_DB)?sslmode=$(POSTGRES_SSLMODE)
TEST_API_DSN ?= postgres://reg_app:reg_app@$(POSTGRES_HOST):$(POSTGRES_PORT)/$(TEST_DB)?sslmode=$(POSTGRES_SSLMODE)
TEST_AUTH_DSN ?= postgres://reg_auth:reg_auth@$(POSTGRES_HOST):$(POSTGRES_PORT)/$(TEST_DB)?sslmode=$(POSTGRES_SSLMODE)

LOAD_DB ?= course_registration_load
LOAD_OWNER_DSN ?= postgres://reg_owner:reg_owner@$(POSTGRES_HOST):$(POSTGRES_PORT)/$(LOAD_DB)?sslmode=$(POSTGRES_SSLMODE)
LOAD_API_DSN ?= postgres://reg_app:reg_app@$(POSTGRES_HOST):$(POSTGRES_PORT)/$(LOAD_DB)?sslmode=$(POSTGRES_SSLMODE)
LOAD_AUTH_DSN ?= postgres://reg_auth:reg_auth@$(POSTGRES_HOST):$(POSTGRES_PORT)/$(LOAD_DB)?sslmode=$(POSTGRES_SSLMODE)

define guard_isolated_db
	@case "$(1)" in ""|*[!a-zA-Z0-9_]*|postgres|template0|template1) echo "invalid $(2): $(1)" && exit 1;; esac
	@[ "$(1)" != "$(POSTGRES_DB)" ] || (echo "$(2) must not equal POSTGRES_DB ($(POSTGRES_DB))" && exit 1)
	@[ "$(1)" != "$(3)" ] || (echo "$(2) must not equal $(4) ($(3))" && exit 1)
	@for dsn in $(5); do \
		dsn_db="$$(printf '%s' "$$dsn" | sed -nE 's|^postgres(ql)?://[^/]*/([^?]+).*|\2|p')"; \
		if [ -z "$$dsn_db" ] || [ "$$dsn_db" != "$(1)" ]; then \
			echo "$(6) targets database '$${dsn_db:-<empty>}', expected $(1)" && exit 1; \
		fi; \
	done
endef

.PHONY: run build test test-race test-compile-all test-sql test-integration test-load vet fmt fmt-check docs-check check tidy db-up db-down db-bootstrap db-dev-seed db-test-reset db-test-migrate db-test-roundtrip db-load-reset db-load-migrate db-load-seed sqlc migrate-up migrate-down migrate-status migrate-create web-install web-check web-e2e bench-bff

run:
	go run ./cmd/api

build:
	go build -o bin/api ./cmd/api

test:
	go test ./...

test-race:
	go test -race -count=1 ./...

test-compile-all:
	go test -tags=integration,load -run='^$$' ./...

test-sql:
	$(call guard_isolated_db,$(TEST_DB),TEST_DB,$(LOAD_DB),LOAD_DB,$(TEST_OWNER_DSN),TEST_OWNER_DSN)
	psql -v ON_ERROR_STOP=1 "$(TEST_OWNER_DSN)" -f db/tests/03_kiem_thu.sql

test-integration:
	$(call guard_isolated_db,$(TEST_DB),TEST_DB,$(LOAD_DB),LOAD_DB,$(TEST_OWNER_DSN) $(TEST_API_DSN) $(TEST_AUTH_DSN),TEST_*_DSN)
	DATABASE_URL="$(TEST_API_DSN)" AUTH_DATABASE_URL="$(TEST_AUTH_DSN)" TEST_OWNER_DSN="$(TEST_OWNER_DSN)" TEST_API_DSN="$(TEST_API_DSN)" TEST_AUTH_DSN="$(TEST_AUTH_DSN)" go test -tags integration -count=1 ./...

test-load:
	$(call guard_isolated_db,$(LOAD_DB),LOAD_DB,$(TEST_DB),TEST_DB,$(LOAD_OWNER_DSN) $(LOAD_API_DSN) $(LOAD_AUTH_DSN),LOAD_*_DSN)
	TEST_OWNER_DSN="$(LOAD_OWNER_DSN)" TEST_API_DSN="$(LOAD_API_DSN)" TEST_AUTH_DSN="$(LOAD_AUTH_DSN)" go test -tags load -count=1 -v ./internal/server/...

vet:
	go vet ./...

fmt:
	gofmt -w cmd internal

fmt-check:
	@unformatted="$$(gofmt -l cmd internal)"; \
	if [ -n "$$unformatted" ]; then \
		echo "Unformatted Go files:"; \
		echo "$$unformatted"; \
		exit 1; \
	fi

docs-check:
	python3 scripts/check_docs.py

check: fmt-check vet docs-check test-race test-compile-all build

tidy:
	go mod tidy

db-up:
	docker compose -f docker/compose.local.yaml up -d --wait

db-down:
	docker compose -f docker/compose.local.yaml down

db-bootstrap:
	psql -v ON_ERROR_STOP=1 "$(BOOTSTRAP_DATABASE_URL)" -f db/init/01_create_roles.sql

db-dev-seed:
	@dsn_db="$$(printf '%s' "$(MIGRATION_DATABASE_URL)" | sed -nE 's|^postgres(ql)?://[^/]*/([^?]+).*|\2|p')"; \
	if [ -z "$$dsn_db" ] || [ "$$dsn_db" = "$(TEST_DB)" ] || [ "$$dsn_db" = "$(LOAD_DB)" ]; then \
		echo "db-dev-seed refuses to target '$${dsn_db:-<empty>}'" && exit 1; \
	fi
	MIGRATION_DATABASE_URL="$(MIGRATION_DATABASE_URL)" go run ./cmd/manage seed-dev

db-test-reset:
	$(call guard_isolated_db,$(TEST_DB),TEST_DB,$(LOAD_DB),LOAD_DB,$(TEST_OWNER_DSN),TEST_OWNER_DSN)
	psql -v ON_ERROR_STOP=1 "$(BOOTSTRAP_ADMIN_URL)" -c "DROP DATABASE IF EXISTS \"$(TEST_DB)\" WITH (FORCE);"
	psql -v ON_ERROR_STOP=1 "$(BOOTSTRAP_ADMIN_URL)" -c "CREATE DATABASE \"$(TEST_DB)\";"
	psql -v ON_ERROR_STOP=1 "postgres://$(POSTGRES_USER):$(POSTGRES_PASSWORD)@$(POSTGRES_HOST):$(POSTGRES_PORT)/$(TEST_DB)?sslmode=$(POSTGRES_SSLMODE)" -f db/init/01_create_roles.sql
	@if ls db/migrations/*.sql >/dev/null 2>&1; then goose -dir db/migrations postgres "$(TEST_OWNER_DSN)" up; fi

db-test-migrate:
	$(call guard_isolated_db,$(TEST_DB),TEST_DB,$(LOAD_DB),LOAD_DB,$(TEST_OWNER_DSN),TEST_OWNER_DSN)
	goose -dir db/migrations postgres "$(TEST_OWNER_DSN)" up

db-test-roundtrip:
	$(call guard_isolated_db,$(TEST_DB),TEST_DB,$(LOAD_DB),LOAD_DB,$(TEST_OWNER_DSN),TEST_OWNER_DSN)
	goose -dir db/migrations postgres "$(TEST_OWNER_DSN)" up
	goose -dir db/migrations postgres "$(TEST_OWNER_DSN)" down-to 0
	goose -dir db/migrations postgres "$(TEST_OWNER_DSN)" up
	goose -dir db/migrations postgres "$(TEST_OWNER_DSN)" status

db-load-reset:
	$(call guard_isolated_db,$(LOAD_DB),LOAD_DB,$(TEST_DB),TEST_DB,$(LOAD_OWNER_DSN),LOAD_OWNER_DSN)
	psql -v ON_ERROR_STOP=1 "$(BOOTSTRAP_ADMIN_URL)" -c "DROP DATABASE IF EXISTS \"$(LOAD_DB)\" WITH (FORCE);"
	psql -v ON_ERROR_STOP=1 "$(BOOTSTRAP_ADMIN_URL)" -c "CREATE DATABASE \"$(LOAD_DB)\";"
	psql -v ON_ERROR_STOP=1 "postgres://$(POSTGRES_USER):$(POSTGRES_PASSWORD)@$(POSTGRES_HOST):$(POSTGRES_PORT)/$(LOAD_DB)?sslmode=$(POSTGRES_SSLMODE)" -f db/init/01_create_roles.sql
	@if ls db/migrations/*.sql >/dev/null 2>&1; then goose -dir db/migrations postgres "$(LOAD_OWNER_DSN)" up; fi

db-load-migrate:
	$(call guard_isolated_db,$(LOAD_DB),LOAD_DB,$(TEST_DB),TEST_DB,$(LOAD_OWNER_DSN),LOAD_OWNER_DSN)
	goose -dir db/migrations postgres "$(LOAD_OWNER_DSN)" up

db-load-seed:
	$(call guard_isolated_db,$(LOAD_DB),LOAD_DB,$(TEST_DB),TEST_DB,$(LOAD_OWNER_DSN),LOAD_OWNER_DSN)
	psql -v ON_ERROR_STOP=1 "$(LOAD_OWNER_DSN)" -f db/fixtures/seed.sql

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

web-install:
	pnpm --dir web install --frozen-lockfile

web-check:
	pnpm --dir web lint && pnpm --dir web typecheck && pnpm --dir web test && pnpm --dir web build

web-e2e:
	bash scripts/run_web_e2e.sh

bench-bff:
	bash scripts/run_web_e2e.sh --bench
