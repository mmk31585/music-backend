#!/usr/bin/env bash

set -e

# Load variables from the project root .env (if present) so POSTGRES_URL /
# POSTGRES_URL_NON_POOLING and other config are available without exporting them.
SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
ROOT_ENV="$(dirname "$SCRIPT_DIR")/.env"
if [ -f "$ROOT_ENV" ]; then
  set -a
  # shellcheck disable=SC1091
  . "$ROOT_ENV"
  set +a
fi

export PATH="$(go env GOPATH)/bin:$PATH"

if [ -z "$POSTGRES_URL" ]; then
  export POSTGRES_URL="postgres://ava_user:ava_pass@127.0.0.1:5432/ava_db?sslmode=disable"
fi

# Prefer the direct (non-pooled) URL for migrations — pgbouncer can choke on DDL.
# Fall back to the pooled URL, then to a localhost default.
if [ -z "$POSTGRES_URL_NON_POOLING" ]; then
  export POSTGRES_URL_NON_POOLING="$POSTGRES_URL"
fi
if [ -z "$POSTGRES_URL_NON_POOLING" ]; then
  export POSTGRES_URL_NON_POOLING="postgres://muse:muse@localhost:5432/muse?sslmode=disable"
fi

export POSTGRES_URL="$POSTGRES_URL_NON_POOLING"

# Extract DB name from URL and build a URL to the 'postgres' maintenance database.
# URL format: postgres://user:pass@host:port/dbname?params
BASE="${POSTGRES_URL%%\?*}"          # postgres://muse:muse@127.0.0.1:5432/muse
QUERY="${POSTGRES_URL#$BASE}"       # ?sslmode=disable
DB_NAME="${BASE##*/}"               # muse
POSTGRES_ADMIN_URL="${BASE%/*}/postgres${QUERY}"   # .../postgres?sslmode=disable

# Create the database if it doesn't exist
psql "$POSTGRES_ADMIN_URL" -tAc "SELECT 1 FROM pg_database WHERE datname='$DB_NAME'" | grep -q 1 || \
  psql "$POSTGRES_ADMIN_URL" -c "CREATE DATABASE $DB_NAME"

goose -dir migrations postgres "$POSTGRES_URL" "$1"