#!/usr/bin/env bash
# Part A & Part C helper for hardening redis-central on the Oracle Cloud prod VM.
# Run on the Oracle VM (never commit generated passwords or users.acl).
set -euo pipefail

AUDIT_FILE="audit-$(date +%Y%m%d).txt"

echo "=== A1. Auditing current redis-central (read-only) -> ${AUDIT_FILE} ==="
if [ -n "${REDIS_PASSWORD:-}" ]; then
  R="docker exec -i redis-central redis-cli --no-auth-warning -a ${REDIS_PASSWORD}"
else
  R="docker exec -i redis-central redis-cli --no-auth-warning"
fi

{
  echo "--- SERVER ---"
  $R INFO server | grep -E 'redis_version|os|uptime_in_days' || true
  echo "--- MEMORY ---"
  $R INFO memory | grep -E 'used_memory_human|used_memory_peak_human|maxmemory_human|maxmemory_policy|mem_fragmentation_ratio' || true
  echo "--- PERSISTENCE ---"
  $R INFO persistence | grep -E 'aof_enabled|rdb_last_save_time|rdb_last_bgsave_status' || true
  echo "--- KEYSPACE ---"
  $R INFO keyspace || true
  echo "--- POLICY ---"
  $R CONFIG GET maxmemory-policy || true
  echo "--- CLIENT LIST ---"
  $R CLIENT LIST || true
  echo "--- SLOWLOG ---"
  $R SLOWLOG GET 20 || true
  echo "--- KEY PATTERNS PER DB ---"
  for db in $(seq 0 15); do
    echo "== db$db"
    $R -n "$db" --scan --count 1000 | head -200 | sed -E 's/[:_][^:_]+$//' | sort | uniq -c | sort -rn | head -15 || true
  done
} > "${AUDIT_FILE}"
echo "Audit saved to ${AUDIT_FILE}."

echo "=== A3. Host prep ==="
echo 'vm.overcommit_memory = 1' | sudo tee /etc/sysctl.d/99-redis.conf >/dev/null
sudo sysctl --system >/dev/null
sudo mkdir -p /opt/redis-central
sudo chmod 750 /opt/redis-central

if [ ! -f /opt/redis-central/redis.conf ]; then
  SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
  sudo cp "${SCRIPT_DIR}/../infra/redis-central/redis.conf" /opt/redis-central/redis.conf
  echo "Copied /opt/redis-central/redis.conf"
fi

echo "=== A5. Generating transition /opt/redis-central/users.acl ==="
if [ -z "${REDIS_PASSWORD:-}" ]; then
  echo "Set REDIS_PASSWORD to the current redis-central password so <sha_current> can be computed."
  exit 1
fi
SHA_CURRENT=$(printf '%s' "${REDIS_PASSWORD}" | sha256sum | cut -d' ' -f1)

gen_pw() { openssl rand -hex 32; }
sha256_of() { printf '%s' "$1" | sha256sum | cut -d' ' -f1; }

PW_ADMIN=$(gen_pw)
PW_HEALTH=$(gen_pw)
PW_TRUNC=$(gen_pw)
PW_SPOTTO=$(gen_pw)

cat <<EOF | sudo tee /opt/redis-central/users.acl >/dev/null
user default on #${SHA_CURRENT} ~* &* +@all
user admin on #$(sha256_of "${PW_ADMIN}") ~* &* +@all
user healthcheck on #$(sha256_of "${PW_HEALTH}") resetkeys resetchannels -@all +ping +info
user trunc on #$(sha256_of "${PW_TRUNC}") resetkeys ~trunc:* resetchannels &trunc:* -@all +@read +@write +@keyspace +@string +@hash +@list +@set +@sortedset +@bitmap +@hyperloglog +@geo +@stream +@pubsub +@transaction +@scripting +@connection -@dangerous -@admin -script|flush -function|flush
user spotto on #$(sha256_of "${PW_SPOTTO}") resetkeys ~spotto:* resetchannels &spotto:* -@all +@read +@write +@keyspace +@string +@hash +@list +@set +@sortedset +@bitmap +@hyperloglog +@geo +@stream +@pubsub +@transaction +@scripting +@connection -@dangerous -@admin -script|flush -function|flush
EOF
sudo chmod 640 /opt/redis-central/users.acl

echo ""
echo "SAVE THESE PLAINTEXT PASSWORDS IN PORTAINER STACK ENVS (never commit):"
echo "  REDIS_ADMIN_PASSWORD=${PW_ADMIN}"
echo "  REDIS_HEALTHCHECK_PASSWORD=${PW_HEALTH}"
echo "  REDIS_TRUNC_PASSWORD=${PW_TRUNC}"
echo "  REDIS_SPOTTO_PASSWORD=${PW_SPOTTO}"
echo ""
echo "Next steps (Part C):"
echo "  1. Deploy infra/redis-central/docker-compose.yml in Portainer."
echo "  2. Update Spotto stack env: REDIS_HOST=redis-central, REDIS_PORT=6379, REDIS_USERNAME=spotto, REDIS_PASSWORD=<above>, REDIS_DB=1 (and attach internal-services network)."
echo "  3. Update sibling stacks (trunc, etc.), then verify 0 default clients:"
echo "     docker exec -i redis-central redis-cli --user admin --pass \"\$PW_ADMIN\" CLIENT LIST | grep -c 'user=default'"
echo "  4. Change 'user default on ...' -> 'user default off' in /opt/redis-central/users.acl and run ACL LOAD."
