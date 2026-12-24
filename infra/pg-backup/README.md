# Postgres backups to Cloudflare R2

`pg-backup` is a small container that backs up the Spotto database every
night, keeps 30 daily, 12 weekly and 12 monthly copies in a private R2
bucket, and once a week restores the newest backup into a throwaway Postgres
inside the container to prove it comes back with every row. Each run pings a
monitor, so a missed or failed backup reaches you instead of failing quietly.

## What it does

- **Nightly backup** at `BACKUP_TIME` (UTC; default 20:30 = 02:00 in Sri Lanka).
  It opens one read-only snapshot, counts the rows in every table inside that
  snapshot, and runs `pg_dump --snapshot` from the same snapshot, so the counts
  describe exactly what's in the dump. The dump is encrypted with
  [age](https://age-encryption.org) before it leaves the server, checked by
  reading its table of contents back, and uploaded with a `manifest.json`
  (sha256, size, server version, row count per table).
- **Retention**: `daily/` keeps 30 days, `weekly/` keeps the Sunday copy for 84
  days, `monthly/` keeps the copy from the 1st for 365 days. Old copies are
  pruned only after a backup succeeds, so a broken job never eats the history.
- **Weekly restore test** (default Saturday 22:00 UTC = Sunday 03:30 in Sri
  Lanka): downloads the newest backup, checks the sha256, decrypts it, starts a
  private Postgres in the container (no network listener), restores into it,
  and compares the row count of every table with the manifest. Any missing
  table or count difference fails the test. It never touches the live database.
- **Restore for real** (`pg-backup restore`) only restores into an empty
  database and refuses the live `DATABASE_URL`, so a mistyped command can't
  overwrite production. You then point the API at the restored database.

## One-time setup (needs Malin's Cloudflare and server access)

1. **Bucket**: in Cloudflare R2, create a bucket just for this, e.g.
   `spotto-db-backups` (not the media bucket). Optional but recommended: add a
   bucket lock rule (R2 > bucket > Settings > Bucket lock) for `postgres/` with
   a 7-day retention, so even a leaked key can't delete the last week.
2. **API token**: R2 > Manage API tokens > Create, permission *Object Read &
   Write*, scoped to that one bucket. Note the access key id, the secret, and
   your Cloudflare account id.
3. **Encryption key**: on your own machine run `age-keygen -o spotto-backup.key`.
   The `# public key: age1...` line is `BACKUP_AGE_RECIPIENTS`. The whole
   `AGE-SECRET-KEY-...` line is `BACKUP_AGE_IDENTITY`. **Store the key file in
   your password manager too**: without it no backup can be read.
4. **Database role** (read-only), on the production Postgres:
   ```sql
   CREATE ROLE spotto_backup LOGIN PASSWORD '<strong password>';
   GRANT pg_read_all_data TO spotto_backup;
   ```
5. **Monitor**: create two checks at healthchecks.io (free) or any monitor that
   takes heartbeat URLs: one with a daily period and 2 h grace for backups, one
   with a weekly period and 6 h grace for the restore test. Point their alerts
   at your email or phone. A check that stops hearing from us alerts on its own.
6. **Deploy**: in Portainer, add a stack from `infra/pg-backup/docker-compose.yml`
   with these variables:

   | Variable | Value |
   | --- | --- |
   | `BACKUP_DATABASE_URL` | `postgres://spotto_backup:<pw>@<host>:5432/spotto?sslmode=require` |
   | `BACKUP_R2_ACCOUNT_ID` | Cloudflare account id |
   | `BACKUP_R2_ACCESS_KEY_ID` / `BACKUP_R2_SECRET_ACCESS_KEY` | from step 2 |
   | `BACKUP_R2_BUCKET` | `spotto-db-backups` |
   | `BACKUP_AGE_RECIPIENTS` | public key from step 3 (several, space separated, are fine) |
   | `BACKUP_AGE_IDENTITY` | secret key from step 3 (the restore test needs it) |
   | `BACKUP_PING_URL` / `RESTORE_TEST_PING_URL` | the two check URLs from step 5 |

   Optional: `BACKUP_TIME`, `RESTORE_TEST_TIME`, `RESTORE_TEST_WEEKDAY` (1 =
   Monday … 7 = Sunday), `BACKUP_KEEP_*_DAYS`, `BACKUP_PREFIX`
   (default `postgres/spotto`).
7. **Prove it once by hand**, right after deploying:
   ```bash
   docker exec spotto-pg-backup pg-backup backup
   docker exec spotto-pg-backup pg-backup restore-test
   docker exec spotto-pg-backup pg-backup list
   ```
   The restore test should end with `restore test passed` and the monitor
   checks should turn green.
8. **Show it in the admin panel** (optional): in Healthchecks, Settings > API
   Access, create a **read-only** API key. On the API (not this container),
   set `HEALTHCHECKS_API_KEY` to it and `BACKUP_HEALTHCHECK` /
   `RESTORE_TEST_HEALTHCHECK` to the two checks' UUIDs or ping URLs
   (`HEALTHCHECKS_API_URL` only if you self-host Healthchecks). Admin >
   System health then shows when each last ran and whether it's on schedule.
   A read-only key can't change or pause checks, so a leak only shows their
   status.

The image's Postgres client must be at least the server's major version.
It's built for 16 (`PG_MAJOR` build arg); if production moves to 17, bump it.

## Restoring after an incident

1. Create a new, empty database (same server or a new one), e.g. `spotto_restored`.
2. Pick the backup: `docker exec spotto-pg-backup pg-backup list`.
3. Restore (use a role that can create extensions in it; the `postgres` superuser is simplest):
   ```bash
   docker exec spotto-pg-backup pg-backup restore latest \
     --target 'postgres://postgres:<pw>@<host>:5432/spotto_restored' --yes
   ```
   Or give a key such as `daily/spotto-20270105T203000Z.dump.age`. It checks
   the sha256 first and compares every table's row count after.
4. Stop the API, set `DATABASE_URL` to the restored database, start the API.
   Migrations newer than the backup run on start as usual.

Data written after the backup was taken is lost (at most about a day with
nightly backups). If that's too much later on, the next step is WAL
archiving (wal-g) for point-in-time recovery; a managed Postgres with PITR
also covers it.

## Testing the scripts

`test/run-local.sh` runs the whole thing against a real Postgres with a local
folder standing in for R2: backup, manifest counts, weekly copy, pruning,
monitor pings, restore test pass and fail cases, a corrupted file, encryption
with and without the key, and the restore guards. CI runs it on every change
under `infra/pg-backup/`.

```bash
ADMIN_URL=postgres://postgres:<pw>@localhost:5432/postgres infra/pg-backup/test/run-local.sh
```
