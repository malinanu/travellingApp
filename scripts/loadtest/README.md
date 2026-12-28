# Spotto load test (100,000 registered users)

These scripts load test the API paths that the mobile app, the vendor panel
and the admin panel call, against a local copy of the stack filled with
synthetic data at a 100,000-user scale.

**Never point these scripts at the live server.** A live run waits for
Malin's yes. They also never call PayHere, PayPal, text.lk, Resend or Gemini:
the test API runs with those keys unset, so those features stay off.

## What "100,000 users" means here

- 100,000 registered travellers, 2,000 vendors (every 10th one pending),
  20,000 spots, 300,000 reviews, 200,000 claims and 2 million analytics
  events over 90 days.
- Peak load is 5% of registered users active at once: **5,000 active users**.
- An active user opens one screen every 5 to 15 seconds (10 s on average),
  so 5,000 active users is about **500 screens a second**. A screen is one
  to five API calls, the same ones the app makes.
- Users: 97% travellers, 2.5% vendors, 0.5% admins.

Traveller screens, in the app's own call order:

| Screen | Share | Calls |
|---|---|---|
| App open | 10% | /config, /me, /places (no limit, as the app's first load does), /api/v1/discovery, /ads |
| Scroll the spot list | 20% | /places?offset&limit=30 |
| Spot detail | 25% | /places/{id}, /places/{id}/reviews |
| Match | 12% | POST /api/v1/match |
| Search | 10% | /search |
| Quest, trip, trips, saved | 20% | /me/quest, /me/trip, /me/trips, /me/saved-places |
| Analytics | 3% | POST /analytics/events |

Vendor screens: dashboard, business, offers, redemptions. Admin screens:
analytics, metrics overview, vendors, users search, places, finance,
growth.

## Running it

```sh
# 1. A throwaway local database (the script refuses anything not on
#    localhost, or a name without "load" or "test" in it).
export DATABASE_URL=postgres://postgres:...@localhost:5432/spotto_load?sslmode=disable
scripts/loadtest/reset-db.sh            # USERS=100000 SPOTS=20000 ... to change sizes

# 2. Tokens for the synthetic accounts (refuses APP_ENV=production).
cd server && go run ./cmd/loadtoken -out /tmp/spotto-tokens.json && cd ..

# 3. Start the API against that database, with APP_ENV=development and no
#    payment, SMS, email or Gemini keys set.

# 4. Run k6 (k6 v1.x).
TOKENS_FILE=/tmp/spotto-tokens.json PROFILE=smoke k6 run scripts/loadtest/spotto.js
TOKENS_FILE=/tmp/spotto-tokens.json PROFILE=peak ACTIVE=5000 DURATION=10m k6 run scripts/loadtest/spotto.js
TOKENS_FILE=/tmp/spotto-tokens.json PROFILE=ramp RAMP_TO=80 RAMP_STEP=40s k6 run scripts/loadtest/spotto.js
```

Settings (all env): `BASE_URL`, `PROFILE` (smoke, peak, ramp), `ACTIVE`,
`DURATION`, `THINK_MIN`/`THINK_MAX` (seconds between screens),
`RAMP_TO` (screens a second at the top of the ramp; active users are about
10 times this), `RAMP_STEP`, `MAX_VUS`, `TRAVELLER_PCT`, `VENDOR_PCT`,
`SUMMARY_FILE` (writes the per-endpoint table as markdown).

Each account sends its own `X-Forwarded-For` address from 10.x.x.x, so the
per-IP rate limit (60 a minute by default) acts per user, as it does for
real phones.

## Results, 28 Dec 2026

Test box: 4 vCPU, 15 GB RAM, no swap. The API, Postgres 16 and Redis shared
3 cores and k6 had the 4th. One API process, default pool of 25 database
connections, places cache 30 s. **This is not the Oracle VM**, so read the
numbers as where things break and in what order, not as exact capacity.

**The current API handles about 200 active users (about 2,000 people using
the app in a busy hour) before screens slow past half a second, and stops
at about 300 active users. 5,000 active users is about 15 to 25 times
beyond that.**

- 100 active users: everything works, p95 826 ms over all calls. Slowest:
  first load of /places 1.03 s, /admin/growth 4.15 s, match 384 ms,
  /places scroll 236 ms, search 153 ms. All else under 110 ms.
  ([table](results/peak-100-active.md))
- 200 active users: no failures, but p95 1.46 s and p99 2.95 s.
- About 300 active users (about 30 screens and 60 calls a second): /places
  and match stop answering and time out at 30 s, 73% of those calls fail.
  Other endpoints still answer in under a second.
  ([table](results/ramp-to-800-active.md))
- 5,000 active users: the test box ran out of memory before reaching it.

Postgres was never the limit: it had 1 to 3 queries running at any time.

### Where it breaks first

Every `/places` call and every match call goes through `placesList`, which
holds one lock while it copies all 20,000 spots, and the app's first
`/places` call returns every spot (24.7 MB of JSON, 1.2 MB gzipped). Then
each call works out the distance to all 20,000 spots and sorts them all,
even when it only returns 30.

So calls queue behind that lock. When I moved the copy outside the lock to
test it, the calls stopped queueing but the API's memory went from 0.5 GB
to 10 GB in about a minute and the kernel killed it. The lock was only
hiding the real limit: each call builds a copy of every spot in memory.
I did not keep that change.

### What to change, biggest effect first

1. **Stop the app loading every spot on open.** Send a page (the app
   already scrolls 30 at a time) or the spots in the map's view. Give the
   server a default and a maximum page size from env or admin settings,
   not hard-coded.
2. **Filter by distance before building the list.** Keep spots in a
   spatial index (PostGIS or a lat/lng grid in memory) and only copy and
   sort the ones near the user, so a call costs the same at 20,000 or
   100,000 spots. Match should take its candidates from the same filter.
3. **Stop copying the whole cached list per call.** Copy only the spots
   the call returns. Then the lock can go.
4. **/admin/growth takes 4 seconds** at 2 million events. Pre-aggregate
   by day (a nightly or River job) or add the indexes its query needs.
5. **/admin/vendors returns every vendor** (1.3 MB). Page it.
6. **Every signed-in call runs one database query** to check the token
   version. Cache that in Redis or memory for a few seconds.
7. Log a sample of successful requests instead of every one.
8. Then raise `DB_MAX_CONNS` and `PLACES_CACHE_SECONDS` if needed. A
   second API replica only after jobs move off the API.

After 1 to 3, run this again, then run it once against the live server
with Malin's yes.
