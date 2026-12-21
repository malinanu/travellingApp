# Nightly Postgres backups to Cloudflare R2, plus a weekly restore test.
#
# Based on the pgvector image so the restore test can bring up a throwaway
# Postgres with every extension Spotto uses (pg_trgm ships in contrib,
# vector comes from pgvector). PG_MAJOR must be at least the production
# server's major version, because pg_dump refuses newer servers.
ARG PG_MAJOR=16
FROM pgvector/pgvector:pg${PG_MAJOR}

RUN apt-get update \
 && apt-get install -y --no-install-recommends rclone age curl jq ca-certificates \
 && rm -rf /var/lib/apt/lists/*

COPY pg-backup.sh /usr/local/bin/pg-backup
RUN chmod 0755 /usr/local/bin/pg-backup \
 && mkdir -p /var/lib/pg-backup && chown postgres:postgres /var/lib/pg-backup

# Scratch space for the dump being uploaded and the restore test's throwaway
# database. Mount a volume here; it needs room for about 3x one dump.
ENV BACKUP_WORK_DIR=/var/lib/pg-backup TZ=UTC
VOLUME /var/lib/pg-backup

# The restore test runs Postgres as this user, never as root.
USER postgres
WORKDIR /var/lib/pg-backup

# Healthy while the scheduler loop is ticking.
HEALTHCHECK --interval=5m --timeout=10s --start-period=1m \
  CMD find "$BACKUP_WORK_DIR/scheduler.alive" -mmin -3 2>/dev/null | grep -q .

ENTRYPOINT ["pg-backup"]
CMD ["run"]
