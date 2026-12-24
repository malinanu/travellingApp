# Monitoring: crashes, errors, uptime and System health

Four pieces, each off until its account or key is set. None of them needs a
code change to switch on.

| What | Catches | Where it shows | Switch |
|---|---|---|---|
| Sentry (API) | Panics and 5xx responses in the Go API | Sentry project, email/Slack alerts | `SENTRY_DSN` on the API |
| Firebase Crashlytics (app) | Crashes and uncaught errors in the Flutter app | Firebase console > Crashlytics | Release builds, on by default |
| Uptime monitor | API, admin, vendor portal, website down or slow | The monitor's alerts | External account |
| Admin > System health | Live state of this API instance | `/system` in the admin panel | `system.health` permission |

## 1. Sentry for the API

1. Create a Sentry project (platform: Go). The free Developer plan is enough
   for launch. Copy its DSN.
2. Set on the API service (Portainer stack variables):
   - `SENTRY_DSN` the DSN.
   - `SENTRY_ENVIRONMENT` `production` (defaults to `APP_ENV`).
   - `SENTRY_TRACES_SAMPLE_RATE` `0` for errors only, or e.g. `0.05` to trace
     5% of requests for performance.
3. The API container only gets variables listed in `docker-compose.yml`, so add
   these three lines to the `api` service's `environment:` block (or to the
   shared `x-spotto-env` block once the River worker change lands):

   ```yaml
   SENTRY_DSN: ${SENTRY_DSN:-}
   SENTRY_ENVIRONMENT: ${SENTRY_ENVIRONMENT:-}
   SENTRY_TRACES_SAMPLE_RATE: ${SENTRY_TRACES_SAMPLE_RATE:-0}
   ```
4. Redeploy. The log line `sentry: error reporting on` confirms it; System
   health shows "Error reporting: on".
5. In Sentry, add an alert rule: "A new issue is created" and "Number of events
   > 20 in 5 minutes", sent to your email.

What is sent: the error, stack trace, route pattern (`/v1/places/{id}`), HTTP
method, status, request id, release and environment. What is stripped before
sending: cookies, Authorization and every other header except user-agent,
content type and request id; query strings; request bodies; user ids, emails
and IP addresses. The release is the git commit, stamped into the image by the
`GIT_SHA` build argument in CI.

## 2. Crashlytics for the app

The app already sends crashes from release builds; it is off in debug builds
and in any build made with `--dart-define=CRASH_REPORTING=false`. No user id or
email is attached.

1. Firebase console > the Spotto project > Crashlytics > Enable (once per
   platform, Android and iOS).
2. Install a release build and force a crash once (or wait for a real one);
   the dashboard appears after the first report arrives.
3. Alerts: Firebase console > Project settings > Integrations, or Crashlytics >
   the bell icon, for "new fatal issue" and "regressed issue" emails.

Follow-ups, not needed to receive crashes:
- Android native stack traces stay obfuscated (R8) until the Crashlytics Gradle
  plugin uploads mapping files. Dart stack traces are readable as long as the
  release is built without `--obfuscate`. Add the plugin once it supports the
  Android Gradle Plugin version in use (9.x).
- iOS: add the "upload dSYMs" Run Script build phase in Xcode
  (`${PODS_ROOT}/FirebaseCrashlytics/run`) so native iOS crashes are
  symbolicated.

## 3. Uptime monitoring

Use an external service so it still alerts when the server itself is down.
UptimeRobot (free: 50 monitors, 5-minute checks) or Better Stack (free: 10
monitors, 3-minute checks) both work. Create these HTTP(S) monitors, alerting
to your email and phone:

| Monitor | URL | Expect |
|---|---|---|
| API ready | `https://<api domain>/readyz` | 200; checks the database too |
| API alive | `https://<api domain>/healthz` | 200 |
| Admin panel | `https://<admin domain>/` | 200 |
| Vendor portal | `https://<vendor domain>/` | 200 |
| Website | `https://<website domain>/` | 200 |
| CMS | `https://<cms domain>/admin` | 200 |

Use `/readyz` for paging (it fails when Postgres is unreachable) and keep
`/healthz` as the "process is up" signal. Both are excluded from the request
stats on the System health page so monitors don't skew them.

Backups have their own heartbeat monitors (healthchecks.io, see
`infra/pg-backup/README.md`): `BACKUP_PING_URL` and `RESTORE_TEST_PING_URL`.

## 4. System health page (admin)

Admin panel > Settings > System health (`/system`), for admins with the
`system.health` permission (grant it under People & access > Admin access; super
admins have it already). It shows, for the API instance that answered:

- Overall status (ok, degraded, down) and checks for the database (latency,
  connection use), cache (Redis or in-memory), API error rate and error
  reporting.
- Requests, failed share, p50/p95/p99 response time and a per-minute chart for
  the last 15 minutes, plus the last 25 failed requests with their request id.
- Postgres version, size, connections, pool use and latest migration.
- Build commit, uptime, Go runtime, and which outside services are configured
  (yes/no only, never the keys).

Request stats are kept in memory per API instance and reset on restart. Run
one API instance until the River worker change ships, so this is the whole
picture. Background job health is added with the River worker.

## 5. Container logs

Every container in `docker-compose.yml`, `infra/pg-backup` and
`infra/redis-central` logs to Docker's json-file driver, stored on the host
under `/var/lib/docker/containers/<id>/<id>-json.log` (read them with
`docker logs <container>` or Portainer > Containers > Logs). Each container
keeps at most `LOG_MAX_FILE` files of `LOG_MAX_SIZE` each, then drops the
oldest:

| Variable | Default | Meaning |
|---|---|---|
| `LOG_MAX_SIZE` | `10m` | Size of one log file before it rotates (`k`, `m` or `g`) |
| `LOG_MAX_FILE` | `5` | Number of log files kept per container |

Change them as stack variables in Portainer and redeploy the stack. Docker only
applies log settings when it recreates a container, so the cap starts after
that redeploy.
