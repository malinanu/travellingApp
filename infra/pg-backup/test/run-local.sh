#!/usr/bin/env bash
# End-to-end test of pg-backup against a real Postgres, storing "R2" in a
# local folder. Needs psql/pg_dump/pg_restore/initdb, rclone, age and jq on
# PATH, and must run as a non-root user (initdb refuses root).
#
#   ADMIN_URL=postgres://postgres:pw@localhost:5432/postgres infra/pg-backup/test/run-local.sh
set -Eeuo pipefail
here=$(cd "$(dirname "$0")" && pwd)
pgb="$here/../pg-backup.sh"
ADMIN_URL=${ADMIN_URL:?set ADMIN_URL to a superuser connection on a test server}
tmp=$(mktemp -d)
src_db=pgbackup_src_$$ dst_db=pgbackup_dst_$$
base_url=${ADMIN_URL%/*}
SRC="$base_url/$src_db" DST="$base_url/$dst_db"
pings="$tmp/pings.txt"
cleanup() {
  [[ -n ${ping_pid:-} ]] && kill "$ping_pid" 2>/dev/null || true
  psql "$ADMIN_URL" -X -q -c "DROP DATABASE IF EXISTS $src_db" -c "DROP DATABASE IF EXISTS $dst_db" >/dev/null 2>&1 || true
  rm -rf "$tmp"
}
trap cleanup EXIT
pass() { echo "PASS: $*"; }
fail() { echo "FAIL: $*" >&2; exit 1; }

# A tiny monitor that records which URLs were pinged.
python3 - "$pings" >/dev/null 2>&1 <<'PY' &
import sys, http.server
out = sys.argv[1]
class H(http.server.BaseHTTPRequestHandler):
    def _hit(self):
        n = int(self.headers.get('Content-Length') or 0)
        if n: self.rfile.read(n)
        open(out, 'a').write(self.path + '\n'); self.send_response(200); self.end_headers()
    do_GET = do_POST = _hit
    def log_message(self, *a): pass
http.server.HTTPServer(('127.0.0.1', 18765), H).serve_forever()
PY
ping_pid=$!
sleep 1

psql "$ADMIN_URL" -X -q -c "CREATE DATABASE $src_db" -c "CREATE DATABASE $dst_db"
psql "$SRC" -X -q -v ON_ERROR_STOP=1 <<'SQL'
CREATE EXTENSION IF NOT EXISTS pg_trgm;
CREATE TABLE schema_migrations (name text PRIMARY KEY, applied_at timestamptz NOT NULL DEFAULT now());
INSERT INTO schema_migrations (name) VALUES ('001_init.sql'), ('002_more.sql');
CREATE TABLE users (id bigserial PRIMARY KEY, email text UNIQUE NOT NULL, profile jsonb, created_at timestamptz DEFAULT now());
INSERT INTO users (email, profile) SELECT 'u' || g || '@example.com', jsonb_build_object('n', g) FROM generate_series(1, 5000) g;
CREATE INDEX users_email_trgm ON users USING gin (email gin_trgm_ops);
CREATE TABLE events (id bigserial, at date NOT NULL, title text) PARTITION BY RANGE (at);
CREATE TABLE events_2026 PARTITION OF events FOR VALUES FROM ('2026-01-01') TO ('2027-01-01');
INSERT INTO events (at, title) SELECT DATE '2026-01-01' + (g % 300), 'event ' || g FROM generate_series(1, 700) g;
CREATE TABLE "Odd Name" (x int);
CREATE TABLE empty_table (x int);
SQL

export BACKUP_REMOTE="$tmp/remote" BACKUP_WORK_DIR="$tmp/work" DATABASE_URL="$SRC"
export BACKUP_PING_URL="http://127.0.0.1:18765/backup" RESTORE_TEST_PING_URL="http://127.0.0.1:18765/restore"
export BACKUP_WEEKLY_ON=$(date -u +%u)

# 1. Plain backup, a weekly copy, old files pruned, monitor pinged.
mkdir -p "$tmp/remote/postgres/spotto/daily"
touch -d '40 days ago' "$tmp/remote/postgres/spotto/daily/spotto-20200101T000000Z.dump"
"$pgb" backup >/dev/null 2>"$tmp/out.log" || { cat "$tmp/out.log"; fail "backup"; }
n=$(ls "$tmp/remote/postgres/spotto/daily" | grep -c '\.dump$')
[[ $n == 1 ]] || fail "expected 1 daily dump after pruning, found $n"
ls "$tmp/remote/postgres/spotto/weekly/"*.dump >/dev/null || fail "weekly copy missing"
grep -qx /backup/start "$pings" && grep -qx /backup "$pings" || fail "monitor not pinged on backup"
m=$(ls "$tmp/remote/postgres/spotto/daily/"*.manifest.json)
[[ $(jq '.tables["public.users"]' "$m") == 5000 && $(jq '.tables["public.events_2026"]' "$m") == 700 && $(jq '.tables["public.Odd Name"]' "$m") == 0 ]] || fail "manifest counts wrong: $(jq -c .tables "$m")"
pass "backup, manifest counts, weekly copy, 40-day-old file pruned, monitor pinged"

# 2. Restore test passes and checks every table.
"$pgb" restore-test >/dev/null 2>"$tmp/out.log" || { cat "$tmp/out.log"; fail "restore test"; }
grep -q "restore test passed" "$tmp/out.log" && grep -qx /restore "$pings" || fail "restore test didn't report success"
pass "restore test: $(grep -o 'all .* rows)' "$tmp/out.log")"

# 3. A manifest that disagrees with the dump makes the restore test fail and ping /fail.
jq '.tables["public.users"] = 5001' "$m" >"$m.tmp" && mv "$m.tmp" "$m"
if "$pgb" restore-test >/dev/null 2>"$tmp/out.log"; then fail "restore test passed on a bad manifest"; fi
grep -q "backup had 5001 rows, restore has 5000" "$tmp/out.log" && grep -qx /restore/fail "$pings" || fail "mismatch not reported"
pass "restore test catches a row count mismatch and pings /fail"

# 4. A corrupted file is caught by the checksum.
d=$(ls "$tmp/remote/postgres/spotto/daily/"*.dump)
jq '.tables["public.users"] = 5000' "$m" >"$m.tmp" && mv "$m.tmp" "$m"
printf 'x' >>"$d"
if "$pgb" restore-test >/dev/null 2>"$tmp/out.log"; then fail "restore test passed on a corrupt file"; fi
grep -q "checksum mismatch" "$tmp/out.log" || fail "corruption not reported"
rm -f "$tmp/remote/postgres/spotto/daily/"*
pass "corrupted backup caught by checksum"

# 5. Encrypted backups: unreadable without the key, restore test passes with it.
age-keygen -o "$tmp/key.txt" 2>/dev/null
export BACKUP_AGE_RECIPIENTS=$(age-keygen -y "$tmp/key.txt")
psql "$SRC" -X -q -c "INSERT INTO users (email) VALUES ('late@example.com')"
"$pgb" backup >/dev/null 2>"$tmp/out.log" || { cat "$tmp/out.log"; fail "encrypted backup"; }
e=$(ls "$tmp/remote/postgres/spotto/daily/"*.dump.age)
head -c 22 "$e" | grep -q "age-encryption.org" || fail "file isn't age-encrypted"
if "$pgb" restore-test >/dev/null 2>"$tmp/out.log"; then fail "restore test read an encrypted file without the key"; fi
export BACKUP_AGE_IDENTITY_FILE="$tmp/key.txt"
"$pgb" restore-test >/dev/null 2>"$tmp/out.log" || { cat "$tmp/out.log"; fail "encrypted restore test"; }
pass "encrypted backup: refused without the key, restore test passes with it (5001 users)"

# 6. Disaster recovery restore: refuses the live database and non-empty targets, then restores.
if "$pgb" restore latest --target "$SRC" --yes >/dev/null 2>"$tmp/out.log"; then fail "restore into the live database was allowed"; fi
grep -q "live DATABASE_URL" "$tmp/out.log" || fail "live-database guard message missing"
if "$pgb" restore latest --target "$DST" >/dev/null 2>"$tmp/out.log"; then fail "restore ran without --yes"; fi
"$pgb" restore latest --target "$DST" --yes >/dev/null 2>"$tmp/out.log" || { cat "$tmp/out.log"; fail "restore"; }
[[ $(psql "$DST" -X -A -t -c "SELECT count(*) FROM users") == 5001 ]] || fail "restored users count wrong"
if "$pgb" restore latest --target "$DST" --yes >/dev/null 2>"$tmp/out.log"; then fail "restore into a non-empty database was allowed"; fi
grep -q "already has" "$tmp/out.log" || fail "non-empty guard message missing"
pass "restore: guards hold, data comes back into an empty database"

echo "ALL PASSED"
