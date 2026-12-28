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

## Results after the fixes, 28 Dec 2026 (500,000 spots)

The fixes (paging, map tiles, spots read from a spatial index, the growth
chart's indexes, the search index) are in their own PR. This run used the
same box, with the test copy grown to **500,000 spots**, about the number
of places Google Maps lists in Sri Lanka, so the app is tested at the size
it will reach. Seed it with `seed-scale.sql` after `reset-db.sh`.

`PAGED=1` (the default) plays the app after the fix: one page on open, map
tiles on the map. `PAGED=0` plays the old app.

| Load | Before (20,000 spots) | After (500,000 spots) |
|---|---|---|
| 100 active users | p95 826 ms, spot list first load 1.03 s | p95 37 ms, spot list 25 ms, map tile 26 ms |
| Ramp to 800 active | 18% of calls failed, spot list and match timed out | 0 failed, p95 34 ms |
| Ramp to 2,500 active | not tried | 0 failed, p95 192 ms; the box is close to full at the top |
| Ramp to 5,000 active | not tried | overloads this 4-core box (k6, API and Postgres share it): calls time out and the API grows to 3.5 GB while they wait |

Response time no longer grows with the number of spots: a page, a tile
and a match read only the spots they return. Search was the one call that
did grow: it read all 500,000 spots (2 to 4 s) until migration 214 gave it
a trigram index (6 ms now). `/admin/growth` is still 1.6 to 1.9 s at 2
million events; it is called rarely, by admins.

Files: `results/500k-*.md`.

## Payments and QR scans at the same moment

`payments-qr.js` runs, all at once, the paths where two things happening
together could charge twice, activate twice or lose a payment:

- **Vendor sign-up and package payment:** new vendors register, start a
  checkout and pay. One in ten registers twice with the same email at the
  same moment, one in five pays two checkouts at once (two tabs), and
  every payment notification arrives three times at once, as gateways
  retry.
- **Boosts:** a vendor buys two boosts and both payments land together.
- **Bookings:** travellers race for slots that hold 3; one in ten pays two
  checkouts for the same booking at once.
- **Deal QR:** two staff phones scan the same coupon at the same moment.
- **Loyalty QR:** two staff phones scan the same loyalty QR together.

No gateway is called. Checkouts are only created on the API; the script
then plays PayHere's part by posting the signed notification itself, with
a made-up merchant ID and secret that the test API is started with. Start
the API with outbound HTTP pointed nowhere (`HTTPS_PROXY=http://127.0.0.1:9`)
and with PayPal, text.lk, Resend, Firebase and Gemini keys unset.

```sh
psql "$DATABASE_URL" -f scripts/loadtest/payments-prep.sql
PAYHERE_MERCHANT_ID=LOADTEST01 PAYHERE_MERCHANT_SECRET=<same made-up secret as the API> \
  TOKENS_FILE=/tmp/spotto-tokens.json k6 run scripts/loadtest/payments-qr.js
psql "$DATABASE_URL" -v since="'<start time, UTC>'" -f scripts/loadtest/payments-verify.sql
```

Rates (per second): `SIGNUP_RATE` (2), `BOOST_RATE` (2), `BOOK_RATE` (10),
`QR_RATE` (20), `LOYALTY_RATE` (10); `DURATION` (3m); booking slots
`BOOK_SERVICES` (20), `BOOK_DAYS` (2), `BOOK_HOURS` (3).

**Result (3 minutes):** 360 vendors signed up and paid (71 paid twice at
once), 668 boosts, 1,800 booking attempts for 126 seats, 1,397 coupons and
1,638 loyalty scans. No call failed with a server error, and every
database check reads 0: no plan lost or activated twice, no ledger row
twice, no boosts overlapping, no slot over capacity, every double-paid
booking refunded once, no coupon or loyalty QR used twice, no same-email
sign-up twice. Details: `results/payments-qr-3min.md`.

Three bugs it found, fixed in the fixes PR:

1. **Two boosts paid at the same moment ran side by side,** so a vendor
   paid for 14 days and got 7.
2. **A vendor who paid two checkouts for the same plan at once kept only
   one month.**
3. **PayHere's notifications were turned away at busy times.** They come
   from a few PayHere servers, and they shared the app's per-address
   limit, so past that limit in a minute a paid plan stayed unpaid until
   the daily reconcile job. On the first short run 7 of 21 paid plans
   stayed inactive. Gateway and provider notifications now have their own
   limit (`WEBHOOK_RATE_LIMIT_PER_MIN`, default 3000).

One edge is left, by design: a vendor who opens two checkouts at once is
charged twice. They now keep both months, and the older recurring plan
at PayHere is cancelled.
