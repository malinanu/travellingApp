#!/usr/bin/env bash
# pg-backup: nightly Postgres dumps to Cloudflare R2, with retention tiers,
# a restore that refuses to touch the live database, and a restore test that
# proves the latest backup actually comes back with every row.
#
#   pg-backup run            scheduler (the container's default command)
#   pg-backup backup         take one backup now
#   pg-backup restore-test   restore the newest backup into a throwaway
#                            Postgres inside this container and compare it
#   pg-backup list           show what's stored
#   pg-backup restore KEY|latest --target URL --yes
#                            disaster recovery into an EMPTY database
#
# See infra/pg-backup/README.md for setup. Every setting is an env var.
set -Eeuo pipefail
umask 077

SELF=$(readlink -f "$0")
WORK=${BACKUP_WORK_DIR:-/tmp/pg-backup}
PREFIX=${BACKUP_PREFIX:-postgres/spotto}
NAME_PREFIX=${BACKUP_NAME_PREFIX:-spotto}
KEEP_DAILY_DAYS=${BACKUP_KEEP_DAILY_DAYS:-30}
KEEP_WEEKLY_DAYS=${BACKUP_KEEP_WEEKLY_DAYS:-84}
KEEP_MONTHLY_DAYS=${BACKUP_KEEP_MONTHLY_DAYS:-365}
WEEKLY_ON=${BACKUP_WEEKLY_ON:-7}        # ISO weekday kept as the weekly copy (7 = Sunday)
COMPRESS=${BACKUP_COMPRESS_LEVEL:-6}

# Debian keeps initdb and pg_ctl out of PATH; the postgres image adds them.
if ! command -v initdb >/dev/null 2>&1; then
  for d in $(ls -d /usr/lib/postgresql/*/bin 2>/dev/null | sort -V -r); do PATH="$PATH:$d"; break; done
fi

log() { printf '%s pg-backup: %s\n' "$(date -u +%FT%TZ)" "$*" >&2; }
die() { log "ERROR: $*"; exit 1; }

# ---------------------------------------------------------------------------
# Storage. BACKUP_REMOTE (any rclone path, e.g. a local folder) wins, which is
# what the tests use; otherwise the R2 bucket from BACKUP_R2_* is used.
# ---------------------------------------------------------------------------
setup_remote() {
  if [[ -n ${BACKUP_REMOTE:-} ]]; then
    ROOT="${BACKUP_REMOTE%/}/${PREFIX}"
    return
  fi
  local v
  for v in BACKUP_R2_ACCOUNT_ID BACKUP_R2_ACCESS_KEY_ID BACKUP_R2_SECRET_ACCESS_KEY BACKUP_R2_BUCKET; do
    [[ -n ${!v:-} ]] || die "$v is not set"
  done
  export RCLONE_CONFIG_R2_TYPE=s3
  export RCLONE_CONFIG_R2_PROVIDER=Cloudflare
  export RCLONE_CONFIG_R2_ACCESS_KEY_ID=$BACKUP_R2_ACCESS_KEY_ID
  export RCLONE_CONFIG_R2_SECRET_ACCESS_KEY=$BACKUP_R2_SECRET_ACCESS_KEY
  export RCLONE_CONFIG_R2_ENDPOINT="https://${BACKUP_R2_ACCOUNT_ID}.r2.cloudflarestorage.com"
  # A token scoped to one bucket can't list or create buckets.
  export RCLONE_CONFIG_R2_NO_CHECK_BUCKET=true
  ROOT="r2:${BACKUP_R2_BUCKET}/${PREFIX}"
}

rc() { rclone --config /dev/null --retries 5 --low-level-retries 10 "$@"; }

# Healthcheck pings (healthchecks.io style: URL, URL/start, URL/fail).
ping_url() {
  local url=$1 suffix=$2 body=${3:-}
  [[ -n $url ]] || return 0
  local target="$url$suffix"
  if [[ $suffix == /fail && -n ${BACKUP_PING_FAIL_URL:-} && $url == "${BACKUP_PING_URL:-}" ]]; then target=$BACKUP_PING_FAIL_URL; fi
  if [[ -n $body && -f $body ]]; then
    tail -c 10000 "$body" | curl -fsS -m 15 --retry 3 -o /dev/null --data-binary @- "$target" || log "ping to monitor failed"
  else
    curl -fsS -m 15 --retry 3 -o /dev/null "$target" || log "ping to monitor failed"
  fi
}

# Runs one job in its own process (so set -e holds inside it), tees its log,
# and tells the monitor how it went.
with_ping() {
  local url=$1 job=$2; shift 2
  mkdir -p "$WORK"
  local logf="$WORK/last-$job.log"
  ping_url "$url" /start
  if "$SELF" "$@" 2>&1 | tee "$logf" >&2; then
    ping_url "$url" "" "$logf"
  else
    local code=${PIPESTATUS[0]}
    ping_url "$url" /fail "$logf"
    return "$code"
  fi
}

# Row counts for every user table, as "schema.table|count" lines.
COUNT_SQL="SELECT n.nspname || '.' || c.relname,
  (xpath('/row/c/text()', query_to_xml(format('SELECT count(*) AS c FROM %I.%I', n.nspname, c.relname), false, true, '')))[1]::text
FROM pg_class c JOIN pg_namespace n ON n.oid = c.relnamespace
WHERE c.relkind IN ('r', 'p')
  AND n.nspname NOT IN ('pg_catalog', 'information_schema') AND n.nspname NOT LIKE 'pg_toast%'
  AND NOT EXISTS (SELECT 1 FROM pg_depend d WHERE d.classid = 'pg_class'::regclass AND d.objid = c.oid AND d.deptype = 'e')
ORDER BY 1;"

counts_to_json() { jq -Rn '[inputs | select(length > 0) | split("|") | {key: .[0], value: (.[1] | tonumber)}] | from_entries'; }

age_identity_file() {
  if [[ -n ${BACKUP_AGE_IDENTITY_FILE:-} ]]; then echo "$BACKUP_AGE_IDENTITY_FILE"; return; fi
  [[ -n ${BACKUP_AGE_IDENTITY:-} ]] || die "this backup is encrypted; set BACKUP_AGE_IDENTITY (the private key) to read it"
  local f="$WORK/age-identity.txt"
  printf '%s\n' "$BACKUP_AGE_IDENTITY" >"$f"
  echo "$f"
}

# ---------------------------------------------------------------------------
# backup
# ---------------------------------------------------------------------------
do_backup() {
  [[ -n ${DATABASE_URL:-} ]] || die "DATABASE_URL is not set"
  setup_remote
  mkdir -p "$WORK"
  local stamp; stamp=$(date -u +%Y%m%dT%H%M%SZ)
  local recipients=() r
  for r in ${BACKUP_AGE_RECIPIENTS:-}; do recipients+=(-r "$r"); done
  local ext=dump
  if ((${#recipients[@]})); then ext=dump.age; else log "WARNING: BACKUP_AGE_RECIPIENTS is empty, so this backup is stored unencrypted"; fi
  local base="${NAME_PREFIX}-${stamp}"
  local file="$WORK/$base.$ext" manifest="$WORK/$base.manifest.json"
  trap "rm -f '$file' '$manifest' '$WORK/age-identity.txt'" EXIT

  # Hold one REPEATABLE READ transaction open, export its snapshot, count rows
  # in it, and dump from the same snapshot. The counts then match the dump
  # exactly, which is what the restore test checks against.
  local errf="$WORK/psql.err"
  coproc PSQL { psql "$DATABASE_URL" -X -q -A -t -v ON_ERROR_STOP=1 2>"$errf"; }
  local to=${PSQL[1]} from=${PSQL[0]} snap line
  printf '%s\n' "BEGIN ISOLATION LEVEL REPEATABLE READ, READ ONLY;" "SELECT pg_export_snapshot();" >&"$to"
  read -r -t 60 snap <&"$from" || die "could not open a snapshot: $(cat "$errf" 2>/dev/null)"
  [[ $snap =~ ^[0-9A-F-]+$ ]] || die "unexpected snapshot id: $snap"
  printf '%s\n' "$COUNT_SQL" "SELECT '__END__';" >&"$to"
  local counts=()
  while read -r -t 3600 line <&"$from"; do
    [[ $line == __END__ ]] && break
    counts+=("$line")
  done
  [[ ${line:-} == __END__ ]] || die "row counts failed: $(cat "$errf" 2>/dev/null)"
  local server_version db_name
  printf '%s\n' "SHOW server_version;" "SELECT current_database();" >&"$to"
  read -r -t 60 server_version <&"$from"
  read -r -t 60 db_name <&"$from"

  log "dumping $db_name (Postgres $server_version, ${#counts[@]} tables) from snapshot $snap"
  local started=$SECONDS
  if ((${#recipients[@]})); then
    pg_dump --dbname="$DATABASE_URL" --snapshot="$snap" --format=custom --compress="$COMPRESS" --no-password \
      | age "${recipients[@]}" -o "$file"
  else
    pg_dump --dbname="$DATABASE_URL" --snapshot="$snap" --format=custom --compress="$COMPRESS" --no-password -f "$file"
  fi
  printf '%s\n' "COMMIT;" '\q' >&"$to"
  wait "$PSQL_PID" 2>/dev/null || true
  local took=$((SECONDS - started))

  # Read the archive's table of contents before calling it a backup.
  if [[ $ext == dump ]]; then
    pg_restore --list "$file" >/dev/null || die "the dump file can't be read back"
  elif [[ -n ${BACKUP_AGE_IDENTITY:-}${BACKUP_AGE_IDENTITY_FILE:-} ]]; then
    age -d -i "$(age_identity_file)" "$file" | pg_restore --list >/dev/null || die "the encrypted dump can't be read back"
  fi

  local size sha
  size=$(stat -c %s "$file")
  sha=$(sha256sum "$file" | cut -d' ' -f1)
  printf '%s\n' "${counts[@]}" | counts_to_json | jq \
    --arg file "$base.$ext" --arg sha "$sha" --argjson size "$size" --arg created "$(date -u +%FT%TZ)" \
    --arg db "$db_name" --arg version "$server_version" --argjson seconds "$took" \
    --argjson encrypted "$([[ $ext == dump.age ]] && echo true || echo false)" \
    '{file: $file, sha256: $sha, bytes: $size, created_at: $created, database: $db, server_version: $version,
      dump_seconds: $seconds, encrypted: $encrypted, tables: .}' >"$manifest"

  rc copyto "$file" "$ROOT/daily/$base.$ext"
  rc copyto "$manifest" "$ROOT/daily/$base.manifest.json"
  local tier
  for tier in weekly monthly; do
    if [[ $tier == weekly && $(date -u +%u) != "$WEEKLY_ON" ]]; then continue; fi
    if [[ $tier == monthly && $(date -u +%d) != 01 ]]; then continue; fi
    rc copyto "$ROOT/daily/$base.$ext" "$ROOT/$tier/$base.$ext"
    rc copyto "$ROOT/daily/$base.manifest.json" "$ROOT/$tier/$base.manifest.json"
    log "kept as the $tier copy"
  done

  # Only prune after a good backup, so a broken job never eats old copies.
  rc delete "$ROOT/daily" --min-age "${KEEP_DAILY_DAYS}d" || log "pruning daily failed"
  rc delete "$ROOT/weekly" --min-age "${KEEP_WEEKLY_DAYS}d" 2>/dev/null || true
  rc delete "$ROOT/monthly" --min-age "${KEEP_MONTHLY_DAYS}d" 2>/dev/null || true

  log "backup done: $base.$ext, $((size / 1024)) KiB, ${took}s, sha256 $sha"
}

# ---------------------------------------------------------------------------
# finding and fetching a backup
# ---------------------------------------------------------------------------
latest_key() {
  local tier=${1:-daily} name
  name=$(rc lsf "$ROOT/$tier" --files-only --include "${NAME_PREFIX}-*.dump" --include "${NAME_PREFIX}-*.dump.age" 2>/dev/null | sort | tail -n 1)
  [[ -n $name ]] || die "no backups found in $ROOT/$tier"
  echo "$tier/$name"
}

# fetch KEY -> sets DUMP (a plain custom-format dump on disk) and MANIFEST
fetch_backup() {
  local key=$1 name base
  name=${key##*/}
  base=${name%.age}; base=${base%.dump}
  mkdir -p "$WORK/fetch"
  rc copyto "$ROOT/$key" "$WORK/fetch/$name"
  MANIFEST="$WORK/fetch/$base.manifest.json"
  rc copyto "$ROOT/${key%/*}/$base.manifest.json" "$MANIFEST" || die "the manifest for $key is missing"
  local want got
  want=$(jq -r .sha256 "$MANIFEST")
  got=$(sha256sum "$WORK/fetch/$name" | cut -d' ' -f1)
  [[ $want == "$got" ]] || die "checksum mismatch for $key (manifest $want, file $got)"
  if [[ $name == *.age ]]; then
    DUMP="$WORK/fetch/$base.dump"
    age -d -i "$(age_identity_file)" -o "$DUMP" "$WORK/fetch/$name"
    rm -f "$WORK/fetch/$name"
  else
    DUMP="$WORK/fetch/$name"
  fi
}

# Compares live row counts against the manifest. Prints problems; returns 1 if any.
compare_counts() {
  local url=$1 actual
  actual=$(psql "$url" -X -q -A -t -v ON_ERROR_STOP=1 -c "$COUNT_SQL" | counts_to_json)
  jq -nr --argjson want "$(jq .tables "$MANIFEST")" --argjson got "$actual" '
    [ ($want | to_entries[] | select($got[.key] == null) | "missing table \(.key)"),
      ($want | to_entries[] | select($got[.key] != null and $got[.key] != .value) | "\(.key): backup had \(.value) rows, restore has \($got[.key])"),
      ($got | to_entries[] | select($want[.key] == null) | "unexpected table \(.key)") ] | .[]' >"$WORK/compare.txt"
  if [[ -s $WORK/compare.txt ]]; then cat "$WORK/compare.txt" >&2; return 1; fi
  log "all $(jq '.tables | length' "$MANIFEST") tables match the backup row for row ($(jq '[.tables[]] | add // 0' "$MANIFEST") rows)"
}

# ---------------------------------------------------------------------------
# restore test: throwaway Postgres in this container, never the live one
# ---------------------------------------------------------------------------
do_restore_test() {
  setup_remote
  [[ $(id -u) != 0 ]] || die "run the restore test as a non-root user (initdb refuses root)"
  mkdir -p "$WORK"
  local key=${1:-}
  [[ -n $key && $key != latest ]] || key=$(latest_key "${RESTORE_TEST_TIER:-daily}")
  # Globals, because the EXIT trap runs after this function's locals are gone.
  PGDATA_T="$WORK/restore-pgdata"; SOCK_T="$WORK/restore-sock"
  local pgdata=$PGDATA_T sock=$SOCK_T port=${RESTORE_TEST_PORT:-54329}
  cleanup() {
    pg_ctl -D "$PGDATA_T" stop -m immediate >/dev/null 2>&1 || true
    rm -rf "$PGDATA_T" "$SOCK_T" "$WORK/fetch" "$WORK/age-identity.txt"
  }
  trap cleanup EXIT
  cleanup
  log "restore test of $key"
  fetch_backup "$key"
  mkdir -p "$sock"
  initdb -D "$pgdata" -U postgres --auth=trust --encoding=UTF8 --locale=C.UTF-8 >/dev/null
  pg_ctl -D "$pgdata" -w -l "$WORK/restore-postgres.log" start \
    -o "-c listen_addresses='' -k $sock -p $port -c fsync=off -c full_page_writes=off -c synchronous_commit=off -c max_wal_size=4GB" >/dev/null
  local url="postgresql://postgres@/restore_test?host=$sock&port=$port"
  createdb -h "$sock" -p "$port" -U postgres restore_test
  local started=$SECONDS
  pg_restore --dbname="$url" --no-owner --no-acl --exit-on-error --jobs="${RESTORE_TEST_JOBS:-2}" "$DUMP"
  local took=$((SECONDS - started))
  compare_counts "$url" || die "restore test FAILED for $key"
  local migration
  migration=$(psql "$url" -X -q -A -t -c "SELECT max(name) FROM schema_migrations" 2>/dev/null || echo "n/a")
  log "restore test passed: $key restored in ${took}s, latest migration $migration, taken $(jq -r .created_at "$MANIFEST")"
}

# ---------------------------------------------------------------------------
# disaster recovery restore into an empty database
# ---------------------------------------------------------------------------
do_restore() {
  setup_remote
  local key="" target=${RESTORE_TARGET_URL:-} yes=0
  while (($#)); do
    case $1 in
      --target) target=$2; shift 2 ;;
      --yes) yes=1; shift ;;
      *) key=$1; shift ;;
    esac
  done
  [[ -n $target ]] || die "give the database to restore into with --target URL"
  [[ $target != "${DATABASE_URL:-}" ]] || die "the target is the live DATABASE_URL; restore into a new empty database and switch over instead"
  [[ -n $key && $key != latest ]] || key=$(latest_key daily)
  local tables
  tables=$(psql "$target" -X -q -A -t -v ON_ERROR_STOP=1 -c \
    "SELECT count(*) FROM pg_class c JOIN pg_namespace n ON n.oid = c.relnamespace WHERE c.relkind IN ('r','p') AND n.nspname NOT IN ('pg_catalog','information_schema') AND n.nspname NOT LIKE 'pg_toast%'")
  [[ $tables == 0 ]] || die "the target database already has $tables tables; restore only into an empty database"
  if ((!yes)); then
    log "would restore $key into the target database; add --yes to go ahead"
    exit 2
  fi
  mkdir -p "$WORK"
  trap 'rm -rf "$WORK/fetch" "$WORK/age-identity.txt"' EXIT
  fetch_backup "$key"
  log "restoring $key (taken $(jq -r .created_at "$MANIFEST"))"
  pg_restore --dbname="$target" --no-owner --no-acl --exit-on-error --jobs="${RESTORE_JOBS:-4}" "$DUMP"
  compare_counts "$target" || die "restore finished but row counts differ from the backup"
  log "restore done; point DATABASE_URL at the restored database when you're ready"
}

do_list() {
  setup_remote
  local tier
  for tier in daily weekly monthly; do
    echo "== $tier"
    rc lsl "$ROOT/$tier" --include "*.dump" --include "*.dump.age" 2>/dev/null | sort -k4 || true
  done
}

# ---------------------------------------------------------------------------
# scheduler: daily backup at BACKUP_TIME (UTC), weekly restore test
# ---------------------------------------------------------------------------
do_run() {
  local backup_at=${BACKUP_TIME:-02:00} test_at=${RESTORE_TEST_TIME:-04:00} test_day=${RESTORE_TEST_WEEKDAY:-7}
  [[ $backup_at =~ ^[0-2][0-9]:[0-5][0-9]$ && $test_at =~ ^[0-2][0-9]:[0-5][0-9]$ ]] || die "BACKUP_TIME and RESTORE_TEST_TIME must look like 02:00"
  setup_remote # fail fast on missing settings
  mkdir -p "$WORK"
  local today now last_backup="" last_test=""
  today=$(date -u +%F); now=$(date -u +%H:%M)
  # Don't fire straight away on a restart in the afternoon.
  if [[ ${BACKUP_ON_START:-0} != 1 && $now > $backup_at ]]; then last_backup=$today; fi
  if [[ $now > $test_at ]]; then last_test=$today; fi
  log "scheduler up: backup daily at $backup_at UTC, restore test on weekday $test_day at $test_at UTC, storing in $ROOT"
  while true; do
    touch "$WORK/scheduler.alive"
    today=$(date -u +%F); now=$(date -u +%H:%M)
    if [[ $last_backup != "$today" && ! $now < $backup_at ]]; then
      last_backup=$today
      with_ping "${BACKUP_PING_URL:-}" backup _backup || log "backup failed"
    fi
    if [[ $last_test != "$today" && $(date -u +%u) == "$test_day" && ! $now < $test_at ]]; then
      last_test=$today
      with_ping "${RESTORE_TEST_PING_URL:-}" restore-test _restore_test latest || log "restore test failed"
    fi
    sleep 20
  done
}

cmd=${1:-run}; shift || true
case $cmd in
  run) do_run ;;
  backup) with_ping "${BACKUP_PING_URL:-}" backup _backup ;;
  restore-test) with_ping "${RESTORE_TEST_PING_URL:-}" restore-test _restore_test "$@" ;;
  _backup) do_backup ;;
  _restore_test) do_restore_test "$@" ;;
  restore) do_restore "$@" ;;
  list) do_list ;;
  *) die "unknown command $cmd (run, backup, restore-test, restore, list)" ;;
esac
