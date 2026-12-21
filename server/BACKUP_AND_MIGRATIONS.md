# Spotto Production Database Backup & Migration Safety Guide

This document outlines the backup strategy, disaster recovery procedures, and zero-downtime database migration guidelines for the Spotto PostgreSQL infrastructure.

---

## 1. Backups

Backups run in the `pg-backup` container (`infra/pg-backup/`), deployed as its
own Portainer stack. Setup steps, env vars and the disaster-recovery runbook
are in [`infra/pg-backup/README.md`](../infra/pg-backup/README.md).

- **Nightly** `pg_dump` at 02:00 Sri Lanka time (20:30 UTC), age-encrypted,
  uploaded to a private Cloudflare R2 bucket with a manifest of row counts.
- **Retention**: 30 daily, 12 weekly (Sunday), 12 monthly (1st) copies.
- **Weekly restore test**: the newest backup is restored into a throwaway
  Postgres inside the container and every table's row count is compared with
  the manifest. A failure, or a missed run, alerts through the monitor.
- **RPO** about 24 hours (nightly dumps; there is no WAL archiving yet).
  **RTO** is the restore time of one dump plus repointing `DATABASE_URL`;
  the weekly restore test logs the restore time.

Take a backup by hand before any risky change:

```bash
docker exec spotto-pg-backup pg-backup backup
```

## 2. Restore

Restore only into a new, empty database, then repoint the API:

```bash
docker exec spotto-pg-backup pg-backup list
docker exec spotto-pg-backup pg-backup restore latest \
  --target 'postgres://postgres:<pw>@<host>:5432/spotto_restored' --yes
```

The command refuses the live `DATABASE_URL` and any database that already has
tables, checks the backup's sha256 first, and compares row counts after.

---

## 3. Migration Safety Guidelines

### Schema Migration Execution
Migrations are executed via `server/internal/store/postgres/migrations/` on server startup inside an explicit transaction block:

1. **Transactional Migrations**: Always wrap schema alterations in `BEGIN;` ... `COMMIT;`.
2. **Backward-Compatible Alterations**:
   - Adding columns: Always specify `NULL` or provide a non-locking default (`DEFAULT ...`).
   - Renaming columns: Use a two-phase process (add new column -> dual write -> backfill -> drop old column).
   - Creating indexes: Use `CREATE INDEX CONCURRENTLY` in production to prevent table lockups during high traffic.
3. **Rollback Verification**: Every migration file MUST have a corresponding rollback test in `store_test.go`.
