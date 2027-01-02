# Deploying Spotto on Portainer

Five services — `api` (Go, container port `8881`, published on the host as
`8881` too), `vendor` (Next.js, :3000), `admin` (Next.js, :3001), `website`
(Nginx Alpine, :3002), and `cms` (Payload CMS 3.x, :3003) — defined in
`docker-compose.yml` at the repo root. GitHub Actions builds their images on
every push to `main` (`.github/workflows/docker-images.yml`) and publishes
them to GitHub Container Registry as `ghcr.io/malinanu/travellingapp-api`,
`-vendor`, `-admin`, `-website`, and `-cms`; the server only pulls them (see "Images are built by
GitHub" below). This stack does **not** run its own
Postgres; it connects to one you already have reachable from the Docker
host.

(The api's port was moved from 8080 → 18080 → 8881 as the deployment host's
port assignments evolved — host port 8080 is taken by another site on this
box. Host and container ports are now the same number, 8881, to keep things
simple; the `PORT` env var in `docker-compose.yml` and the `EXPOSE` line in
`server/Dockerfile` must be kept in sync if this ever changes again.)

## 1. One-time database setup

On whatever Postgres you're pointing at:

```sql
CREATE DATABASE spotto;
```

## 2. Push this repo to GitHub (if not already)

```powershell
git remote add origin https://github.com/malinanu/travellingApp.git
git branch -M main
git push -u origin main
```

## 3. Fill in your environment

Copy `.env.example` to `.env` and fill in real values — **you'll paste this
into Portainer's stack environment editor**, not commit it. If you're
mapping domains through CloudPanel (see step 4a below), use your real
subdomains here, over HTTPS, not the bare IP:

```
DATABASE_URL=postgres://postgres:<password>@<postgres-host>:5432/spotto?sslmode=disable
JWT_SECRET=<a long random string>
TOTP_ENCRYPTION_KEY=<output of: openssl rand -base64 32>
CORS_ORIGINS=https://spotto-vendor.yourdomain.com,https://spotto-admin.yourdomain.com
NEXT_PUBLIC_API_URL=https://spotto-api.yourdomain.com
NEXT_PUBLIC_VENDOR_URL=https://spotto-vendor.yourdomain.com
ADMIN_EMAIL=<your admin login email>
ADMIN_PASSWORD=<a long random password, 12+ characters>
APP_ENV=production    # development only for staging that needs the demo logins

# Optional — see .env.example for the full list (SMTP, Google OAuth, and
# the two vars below). Blank is fine; each feature just no-ops until filled in.
GOOGLE_CALENDAR_API_KEY=<your Google Cloud API key, Calendar API enabled>
NEXT_PUBLIC_GOOGLE_MAPS_API_KEY=<same key works, with Maps JS API + Places API also enabled>
GOOGLE_PLACES_API_KEY=<Google key with Places API (New) enabled, for the Inspiration Board; falls back to GOOGLE_CALENDAR_API_KEY>
```

`ADMIN_EMAIL`/`ADMIN_PASSWORD` define the admin login. The api creates
that account, or resets its role and password to match, on every start,
so change them here and redeploy to rotate. `APP_ENV=production` locks
every demo/import login (`*@spotto.dev`, except `ADMIN_EMAIL`) at boot
and makes `/app/seed` and `/app/gendata` refuse to run. It is the default
when `APP_ENV` is unset; set `development` only on a staging stack that
relies on the demo accounts.

All published ports bind to `127.0.0.1` by default (set `BIND_ADDR` to
change that), so the services are only reachable through the CloudPanel
reverse proxy in step 4a, over HTTPS. To test by bare IP before the proxy is
set up, set `BIND_ADDR=0.0.0.0` temporarily and remove it afterwards.

`TOTP_ENCRYPTION_KEY` must be exactly 32 raw bytes, base64-encoded — the api
container refuses to start without one (used to encrypt 2FA secrets at
rest).

Two different kinds of "optional" here, by how they take effect:
- **Build-time** (`NEXT_PUBLIC_API_URL`, `NEXT_PUBLIC_VENDOR_URL`,
  `NEXT_PUBLIC_GOOGLE_MAPS_API_KEY`): baked into the vendor/admin webapps'
  JS bundle when the image is built (Next.js public env vars aren't
  runtime-configurable). Since GitHub builds the images, these are set as
  **GitHub repository variables**, not in Portainer — see "Images are built
  by GitHub" below.
- **Runtime** (everything else — `GOOGLE_CALENDAR_API_KEY`, the SMTP vars,
  the Google OAuth vars, `NEXT_PUBLIC_VENDOR_URL` / `VENDOR_APP_URL`, `PUBLIC_API_URL`): read by the `api` container each
  time it starts — a plain restart after changing these is enough.

If your Postgres runs as another container on the same Docker host (not via
Portainer's own network), `<postgres-host>` can usually be that container's
name if it's on a shared Docker network, or `host.docker.internal` if it's
bound to the host's own port.

**Port check**: this stack publishes `8881` (api), `3000` (vendor), `3001`
(admin), `3002` (website), and `3003` (cms) on the host. If any of these ever collide with something else
already running on the box, change the host-side number in
`docker-compose.yml`'s `ports:` mapping (or set `WEBSITE_PORT=<port>` / `CMS_PORT=<port>` in Portainer env).

### Spot photos from Google

Spots with no photo of their own show a live Google photo with its
author's credit. The app asks for it only when a traveller opens the
spot's card, and nothing is cached by the app, the server or a CDN,
because Google's terms let Spotto keep place IDs only. As soon as the
vendor or the team uploads a photo (vendor portal or admin > Vendors >
Photos), that photo shows instead and Google is no longer asked.

```
GOOGLE_PHOTO_DAILY_CAP=500        # live photo lookups per UTC day; 0 = off
PURGE_SEED_GOOGLE_PHOTOS=off      # off | dry_run | delete (worker)
```

Spots whose vendor hasn't entered a phone or website show Call/Website
from Google. The number or site is looked up live only when a traveller
taps, and never stored, for the same reason. A vendor's own phone and
website always win.

```
GOOGLE_CONTACT_DAILY_CAP=500      # live phone/website lookups per UTC day; 0 = off
```

Each lookup is one Place Details (IDs only) call plus one Place Photos
call on `GOOGLE_PLACES_API_KEY`. In Google Cloud Console, also set a
per-day quota on Places API (New) > Place Photos close to the cap, and a
budget alert on the billing account, so a bug can't run up the bill.

The demo spots were seeded with photos copied from Google. Migration 217
hides them (status `google_copy`) but keeps the files. To remove them for
good, set `PURGE_SEED_GOOGLE_PHOTOS=dry_run` on the worker first and check
its log for the count, then `delete`. The worker deletes 500 every 6 hours
(admin > System > Jobs can run `seed_photo_purge` sooner) until none are left, then
only logs that it's done. Only files the seed import made are touched.

## 4. Deploy in Portainer

**Stacks → Add stack → Repository**:
- Repository URL: `https://github.com/malinanu/travellingApp.git`
- Compose path: `docker-compose.yml`
- Environment variables: paste the contents of your filled-in `.env`
  (one `KEY=value` per line, using Portainer's environment editor)
- **Deploy the stack**

This pulls the four images GitHub published and starts them.

### Audio guide transcripts

The `worker` writes a transcript of every audio guide a publisher uploads,
using Gemini. There is no separate service: it turns on by itself once
`GEMINI_API_KEY` is set, and with no key nothing is queued and Command
Center's **Try again** says transcripts aren't set up.

Each upload queues a `transcript.audio` job. The job reads the audio from
storage, sends it to Gemini and saves the lines for the publisher to check
in Command Center. MP3 and AAC are sent in pieces of about 10 minutes; M4A
over 15 minutes goes through Gemini's Files API, read in 10-minute windows.
Recordings over 8 hours or 256 MB are refused. A failed try is retried up
to 4 times, 10 minutes apart; failures and refusals show under
**System → Background jobs**.

The model is `gemini-3.5-flash-lite` unless `GEMINI_TRANSCRIBE_MODEL` says
otherwise. Rough cost per hour of audio (Gemini reads 32 tokens a second):

| Model | MP3 / AAC | 2-hour M4A |
|---|---|---|
| gemini-3.5-flash-lite (default) | about US$0.10–0.15 | about US$0.80 |
| gemini-3.8-flash (from Jan 1, 2027) | about US$0.40 | about US$3 |

M4A costs more because each window reads the whole file, so ask publishers
for MP3 for long audiobooks. If Sinhala or Tamil transcripts need many
corrections, try `GEMINI_TRANSCRIBE_MODEL=gemini-3.8-flash`. Every call is
counted on the Local Guide usage dashboard under the feature `transcript`.

The old `transcriber` container and `TRANSCRIBER_TOKEN` are gone: remove
the token from the stack environment. Transcripts it left queued or half
done are picked up by the worker within about 40 minutes.

## Images are built by GitHub

Building on the server (two Next.js builds and a Go build on a small arm64
host) kept failing on disk, memory or time, so `.github/workflows/docker-images.yml`
builds the images on GitHub instead — natively for amd64 and arm64 — on
every push to `main` that touches `server/`, `web/`, `website/` or the compose files,
and tags each `latest` and `sha-<short commit>`.

One-time setup:
1. **GitHub → repo Settings → Secrets and variables → Actions → Variables**:
   add `NEXT_PUBLIC_GOOGLE_MAPS_API_KEY`. `NEXT_PUBLIC_API_URL` and
   `NEXT_PUBLIC_VENDOR_URL` default to `https://spottoapi.threelogiq.com` and
   `https://spotto-vendor.threelogiq.com`; add them only to change those.
2. After the first run of the **Docker images** workflow, make the four
   `travellingapp-*` packages public (GitHub → your profile → Packages →
   package → Package settings → Change visibility) so Portainer can pull
   without a login. They contain nothing secret — the `NEXT_PUBLIC_*`
   values are public in the browser anyway, and every secret stays a
   runtime env var in Portainer.
3. Free the space the old on-server builds used:
   `docker builder prune -af && docker image prune -af`.

To deploy: wait for the workflow run on `main` to go green, then **Pull and
redeploy** the stack in Portainer. To roll back, set `SPOTTO_IMAGE_TAG` in
the stack's environment to an earlier `sha-…` tag and redeploy.

To build on a machine instead of pulling, add the override file:
`docker compose -f docker-compose.yml -f docker-compose.build.yml up -d --build`.

## 4a. Domain mapping via CloudPanel (reverse proxy)

CloudPanel runs its own Nginx directly on the host (ports 80/443) — it
isn't part of the Docker stack, so nothing above needs to change. Point
CloudPanel at the three local ports with one **Reverse Proxy** site per
subdomain:

For each of the three (repeat with the matching port):

| Subdomain | Reverse proxy target |
|---|---|
| `spotto-api.yourdomain.com` | `http://127.0.0.1:8881` |
| `spotto-vendor.yourdomain.com` | `http://127.0.0.1:3000` |
| `spotto-admin.yourdomain.com` | `http://127.0.0.1:3001` |
| `spotto.yourdomain.com` (website) | `http://127.0.0.1:3002` |
| `spotto-cms.yourdomain.com` (Payload CMS) | `http://127.0.0.1:3003` |

In CloudPanel: **Sites → Add Site → Reverse Proxy** → enter the domain →
set the reverse-proxy target to the `127.0.0.1:<port>` above → save → then
use CloudPanel's built-in **Let's Encrypt** button on that site to issue a
free SSL cert. Repeat for all three subdomains.

Point each subdomain's DNS (A record) at this server's IP before requesting
the certificate, same as any other CloudPanel site.

No websocket/long-lived-connection config is needed — this app only uses
short HTTP polling, not websockets, so CloudPanel's default reverse-proxy
settings work as-is.

Once all three subdomains resolve over HTTPS, go back to step 3 and make
sure `NEXT_PUBLIC_API_URL`/`CORS_ORIGINS` use those `https://` domains
(change the matching GitHub repository variable if it differs from the
default, then redeploy once the workflow has published new images).

## 5. Load demo or test data (first run only)

From Portainer's console for the `api` container, or via the CLI on the
host — two options, either wipes and reloads all tables:

```
docker compose run --rm api /app/seed
```
A small, fixed demo dataset — accounts `lena@spotto.dev`,
`vendor@driftwood.dev`, `admin@spotto.dev`, password `spotto123` for all.
Safe to re-run any time you want a clean, predictable demo state.

```
docker compose run --rm api /app/gendata
```
A larger, randomized dataset for manual testing (~40 travellers, ~18
vendors/places, ~250 reviews, offers, claims, groups, feed items, etc.) —
every run generates different names, businesses, and review text. Prints
a handful of ready-to-use sample logins (all sharing one password) to the
command output at the end, since the emails are random each run.

## 6. Verify

- `https://spotto-api.yourdomain.com/health` → `{"status":"ok"}`
- `https://spotto-vendor.yourdomain.com/login` → vendor portal
- `https://spotto-admin.yourdomain.com/login` → admin command center

(Or `http://<server-ip>:8881/health` etc. directly, before/without
CloudPanel in front — useful for isolating whether an issue is in the
container or in the reverse proxy.)

## Updating after a config change

- **Code change**: merge to `main`, wait for the **Docker images** workflow
  to finish, then **Pull and redeploy** the stack in Portainer.
- **`NEXT_PUBLIC_*` changed**: change the GitHub repository variable, re-run
  the **Docker images** workflow (Actions tab → Run workflow), then pull and
  redeploy.
- **`DATABASE_URL`/`JWT_SECRET`/`CORS_ORIGINS`/`GOOGLE_CALENDAR_API_KEY`/
  SMTP/Google-OAuth vars changed**: these are runtime env vars for `api`
  only — a restart is enough, e.g. `docker compose up -d`.

## Notes / limitations

- The stack itself has no TLS — that's handled by CloudPanel's reverse
  proxy + Let's Encrypt in front of it (see step 4a). If you skip CloudPanel
  and hit the ports directly, it's plain HTTP.
- Web auth tokens are kept in browser localStorage with client-side fetch —
  acceptable for a test deployment, not hardened for production (no
  cookie/CSRF story yet).

## Shared `redis-central` Cutover (Part A – Part C)

1. **Oracle VM (`redis-central` stack)**: Run `scripts/redis-central-setup.sh` (with `REDIS_PASSWORD` set) to audit the existing instance, prepare `/opt/redis-central/redis.conf` & transition `users.acl`, and deploy `infra/redis-central/docker-compose.yml` on `internal-services`.
2. **Spotto Portainer stack**: `docker-compose.yml` already attaches `api` and `worker` to the external `internal-services` network alongside `spotto`. Set:
   ```
   REDIS_HOST=redis-central
   REDIS_PORT=6379
   REDIS_USERNAME=spotto
   REDIS_PASSWORD=<generated spotto password>
   REDIS_DB=1
   ```
3. **Cutover**: Once `CLIENT LIST` shows `0` `user=default` connections across all services, change line 1 of `/opt/redis-central/users.acl` to `user default off` and run `ACL LOAD`.
