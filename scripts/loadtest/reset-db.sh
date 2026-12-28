#!/usr/bin/env bash
# Rebuilds a throwaway load-test database from scratch: migrations + gendata,
# then scales it up with seed-scale.sql. Refuses to touch anything that
# isn't clearly a load-test database.
#   DATABASE_URL=postgres://postgres:pw@localhost:5432/spotto_load?sslmode=disable \
#   USERS=100000 VENDORS=2000 SPOTS=20000 scripts/loadtest/reset-db.sh
set -euo pipefail
: "${DATABASE_URL:?set DATABASE_URL to a throwaway database}"
case "$DATABASE_URL" in
  *localhost*|*127.0.0.1*) ;;
  *) echo "refusing: DATABASE_URL is not a local database" >&2; exit 1 ;;
esac
db=$(sed -E 's|.*/([^/?]+)(\?.*)?$|\1|' <<<"$DATABASE_URL")
case "$db" in *load*|*test*) ;; *) echo "refusing: database name '$db' must contain 'load' or 'test'" >&2; exit 1 ;; esac
admin_url=$(sed -E "s@/$db([?]|$)@/postgres\1@" <<<"$DATABASE_URL")
here=$(cd "$(dirname "$0")" && pwd)
psql "$admin_url" -q -c "DROP DATABASE IF EXISTS \"$db\"" -c "CREATE DATABASE \"$db\""
psql "$DATABASE_URL" -q -c "CREATE EXTENSION IF NOT EXISTS vector"
(cd "$here/../../server" && APP_ENV=development go run ./cmd/gendata)
psql "$DATABASE_URL" -q -v users="${USERS:-100000}" -v vendors="${VENDORS:-2000}" -v spots="${SPOTS:-20000}" \
  -v reviews="${REVIEWS:-300000}" -v events="${EVENTS:-2000000}" -v claims="${CLAIMS:-200000}" \
  -f "$here/seed-scale.sql"
