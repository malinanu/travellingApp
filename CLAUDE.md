# Spotto Repository Rules

## Redis rules (`redis-central` shared Oracle prod)

- **ACL User**: `spotto` (`REDIS_USERNAME=spotto`, `REDIS_PASSWORD` in Portainer env)
- **Key Prefix**: `spotto:` — **always** build keys with `rkeys.K(...)` (`server/internal/rkeys`); never write raw string Redis keys.
- **Database**: `1` (`REDIS_DB=1`)
- **TTL Rule**: Every cache write (`Cache.Set`) must specify a positive TTL (`ttl > 0`). Add jitter (`cache.TTLWithJitter`) to hot cache keys (`places:all`, `categories:all`) to avoid stampedes. Currently Spotto stores **no** durable/no-TTL keys in Redis (sessions, bookings, outbox, and tokens live in Postgres).
- **Forbidden Commands**: Never use `KEYS`, `FLUSHDB`, `FLUSHALL`, `CONFIG`, `DEBUG`, `MONITOR`, or `SHUTDOWN`. Use `SCAN` + `UNLINK` or versioned/TTL keys instead.
- **Failure Behaviour**: Cache reads/writes fall back to Postgres on Redis errors; rate limiters fall back to per-instance in-memory windows (`ratelimit.go`) rather than returning 500s.
- **Tests**: Run `go test ./internal/rkeys/... ./internal/cache/... ./internal/config/...` (enforces `spotto:` prefix via `cache.EnforceKeyPrefix` and positive TTLs).
