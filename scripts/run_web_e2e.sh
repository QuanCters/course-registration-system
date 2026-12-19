#!/usr/bin/env bash
set -euo pipefail

MODE="${1:-e2e}"
POSTGRES_HOST="${POSTGRES_HOST:-localhost}"
POSTGRES_PORT="${POSTGRES_PORT:-5432}"
POSTGRES_USER="${POSTGRES_USER:-postgres}"
POSTGRES_PASSWORD="${POSTGRES_PASSWORD:-postgres}"
POSTGRES_DB="${POSTGRES_DB:-course_registration}"
POSTGRES_SSLMODE="${POSTGRES_SSLMODE:-disable}"
TEST_DB="${TEST_DB:-course_registration_test}"
LOAD_DB="${LOAD_DB:-course_registration_load}"
E2E_DB="${E2E_DB:-course_registration_e2e}"

E2E_API_PORT="${E2E_API_PORT:-18080}"
E2E_WEB_PORT="${E2E_WEB_PORT:-13000}"

case "$E2E_DB" in
  ""|*[!a-zA-Z0-9_]*|postgres|template0|template1)
    echo "invalid E2E_DB: $E2E_DB" >&2
    exit 1
    ;;
esac

if [ "$E2E_DB" = "$POSTGRES_DB" ] || [ "$E2E_DB" = "$TEST_DB" ] || [ "$E2E_DB" = "$LOAD_DB" ]; then
  echo "E2E_DB ($E2E_DB) must be isolated from POSTGRES_DB, TEST_DB, and LOAD_DB" >&2
  exit 1
fi

BOOTSTRAP_ADMIN_URL="postgres://${POSTGRES_USER}:${POSTGRES_PASSWORD}@${POSTGRES_HOST}:${POSTGRES_PORT}/postgres?sslmode=${POSTGRES_SSLMODE}"
E2E_BOOTSTRAP_URL="postgres://${POSTGRES_USER}:${POSTGRES_PASSWORD}@${POSTGRES_HOST}:${POSTGRES_PORT}/${E2E_DB}?sslmode=${POSTGRES_SSLMODE}"
E2E_OWNER_DSN="postgres://reg_owner:reg_owner@${POSTGRES_HOST}:${POSTGRES_PORT}/${E2E_DB}?sslmode=${POSTGRES_SSLMODE}"
E2E_API_DSN="postgres://reg_app:reg_app@${POSTGRES_HOST}:${POSTGRES_PORT}/${E2E_DB}?sslmode=${POSTGRES_SSLMODE}"
E2E_AUTH_DSN="postgres://reg_auth:reg_auth@${POSTGRES_HOST}:${POSTGRES_PORT}/${E2E_DB}?sslmode=${POSTGRES_SSLMODE}"

API_PID=""
WEB_PID=""
cleanup() {
  if [ -n "$WEB_PID" ]; then
    kill -TERM "$WEB_PID" 2>/dev/null || true
    wait "$WEB_PID" 2>/dev/null || true
  fi
  if [ -n "$API_PID" ]; then
    kill -TERM "$API_PID" 2>/dev/null || true
    wait "$API_PID" 2>/dev/null || true
  fi
}
trap cleanup EXIT

psql -v ON_ERROR_STOP=1 "$BOOTSTRAP_ADMIN_URL" -c "DROP DATABASE IF EXISTS \"${E2E_DB}\" WITH (FORCE);"
psql -v ON_ERROR_STOP=1 "$BOOTSTRAP_ADMIN_URL" -c "CREATE DATABASE \"${E2E_DB}\";"
psql -v ON_ERROR_STOP=1 "$E2E_BOOTSTRAP_URL" -f db/init/01_create_roles.sql
goose -dir db/migrations postgres "$E2E_OWNER_DSN" up
MIGRATION_DATABASE_URL="$E2E_OWNER_DSN" go run ./cmd/manage --allow-non-dev seed-dev

go build -o bin/api ./cmd/api
pnpm --dir web build
cp -R web/.next/static web/.next/standalone/.next/static
if [ -d web/public ]; then
  cp -R web/public web/.next/standalone/public
fi

PORT="$E2E_API_PORT" \
GIN_MODE=release \
DATABASE_URL="$E2E_API_DSN" \
AUTH_DATABASE_URL="$E2E_AUTH_DSN" \
LOGIN_RATE_LIMIT_RPS=100 \
LOGIN_RATE_LIMIT_BURST=200 \
TRUSTED_PROXY_CIDRS="127.0.0.1/32,::1/128" \
./bin/api &
API_PID=$!

for _ in $(seq 1 40); do
  if curl -sf "http://127.0.0.1:${E2E_API_PORT}/health" >/dev/null; then
    break
  fi
  sleep 0.25
done
curl -sf "http://127.0.0.1:${E2E_API_PORT}/health" >/dev/null

HOSTNAME=127.0.0.1 \
PORT="$E2E_WEB_PORT" \
GO_API_BASE_URL="http://127.0.0.1:${E2E_API_PORT}" \
APP_ORIGIN="http://127.0.0.1:${E2E_WEB_PORT}" \
AUTH_COOKIE_SECURE=false \
BFF_TRUST_PROXY=true \
node web/.next/standalone/server.js &
WEB_PID=$!

for _ in $(seq 1 40); do
  if curl -sf "http://127.0.0.1:${E2E_WEB_PORT}/login" >/dev/null; then
    break
  fi
  sleep 0.25
done
curl -sf "http://127.0.0.1:${E2E_WEB_PORT}/login" >/dev/null

if [ "$MODE" = "--bench" ]; then
  GO_URL="http://127.0.0.1:${E2E_API_PORT}" \
  BFF_URL="http://127.0.0.1:${E2E_WEB_PORT}" \
  APP_ORIGIN="http://127.0.0.1:${E2E_WEB_PORT}" \
  node scripts/bench_bff.mjs
else
  PLAYWRIGHT_BASE_URL="http://127.0.0.1:${E2E_WEB_PORT}" \
  pnpm --dir web test:e2e
fi
