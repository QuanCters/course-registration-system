DATABASE_URL ?= postgres://postgres:postgres@localhost:5432/course_registration?sslmode=disable

.PHONY: run build test test-integration vet fmt tidy db-up db-down sqlc migrate-up migrate-down migrate-status migrate-create

run:
	go run ./cmd/api

build:
	go build -o bin/api ./cmd/api

test:
	go test ./...

test-integration:
	go test -tags integration ./...

vet:
	go vet ./...

fmt:
	gofmt -w cmd internal

tidy:
	go mod tidy

db-up:
	docker compose up -d --wait

db-down:
	docker compose down

sqlc:
	sqlc generate

migrate-up:
	goose -dir db/migrations postgres "$(DATABASE_URL)" up

migrate-down:
	goose -dir db/migrations postgres "$(DATABASE_URL)" down

migrate-status:
	goose -dir db/migrations postgres "$(DATABASE_URL)" status

migrate-create:
	@test -n "$(name)" || (echo "usage: make migrate-create name=create_users" && exit 1)
	goose -dir db/migrations create "$(name)" sql
