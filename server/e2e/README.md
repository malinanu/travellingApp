# End-to-end tests

These tests start the real `cmd/api` and `cmd/worker` binaries against a
throwaway Postgres database, then use Spotto the way people do, over HTTP:

| Flow | Test |
| --- | --- |
| Traveller sign-up, email check, sign-in, password reset, delete | `TestTravellerAccountLifecycle`, `TestTravellerSignUpValidation` |
| Vendor sign-up, admin approval, suspend, reinstate, reject | `TestVendorSignUpAndApproval` |
| Businesses approved before approval made their spot get one from their sign-up location; others are left alone | `TestApprovedBusinessesBackfilledOntoMap` |
| Deal published, claimed, scanned once, wrong-vendor and repeat scans | `TestDealClaimAndScan` |
| Loyalty card stamps, used and too-soon QR codes | `TestLoyaltyCard` |
| Plan checkout and PayHere payment (forged, underpaid, repeated notices) | `TestVendorPlanPayment` |
| Paid boosts, one after another and paid at the same moment | `TestPaidBoosts` |
| Booking paid with PayHere, seats running out, cancel | `TestBookingWithPayHere` |
| Booking paid in USD with PayPal, webhook, refund on cancel | `TestBookingWithPayPal` |
| Spot list, spot page, saved spots, suspended spot hidden | `TestBrowseSpots`, `TestPublicEndpoints` |
| Admin sign-in with 2FA, admin screens, role checks | `TestAdminConsole` (and the helpers) |
| AI search: spots ranked by meaning, not by words | `TestAISearch` |
| AI Local Guide chat: ask, follow up, come back, clear | `TestLocalGuideChat` |
| Admin and vendor panels in a browser: sign in, open every page, approve a business on the Vendors screen | `TestPanelScreens` (needs the panels running, below) |

The suite runs on every pull request that touches `server/` or `web/` (see
`.github/workflows/e2e.yml`). The app's own screens for the same flows
(Local Guide, Search) are tested in `app/test/screen_flows_test.dart`, which
runs with the app's other tests in the Android build.

## What is faked

Nothing leaves the machine. PayHere notices are signed in the test with a
made-up merchant secret. PayPal is a stand-in server inside the test
process (`internal/payments/paypal/paypaltest`). Gemini is a stand-in too
(`gemini_fake_test.go`, reached through `GEMINI_API_BASE_URL`): its
embeddings know a few topics (coffee, yoga, surfing, curry), so AI search
can be checked for ranking by meaning, and its chat answers with one fixed
line naming the topic. Email goes to a small SMTP inbox inside the test. Both binaries have their HTTP proxy pointed at a
closed port, so any call to a real outside service fails instead of going
out.

## Running it locally

You need Postgres 16 and Redis. Then, from `server/`:

```sh
go test -tags e2e -count=1 -v ./e2e/
```

Settings, all optional:

| Variable | Default | What it does |
| --- | --- | --- |
| `E2E_PG_ADMIN_URL` | `postgres://postgres:admin123@localhost:5432/postgres?sslmode=disable` | A user that can create and drop databases. Each run makes `spotto_e2e_<time>` and drops it at the end. |
| `E2E_REDIS_URL` | `redis://localhost:6379/9` | Must name a Redis database other than 0. The run deletes only `spotto:*` keys there, before it starts. |
| `E2E_KEEP_DB` | unset | Set to keep the database after the run, to look around. |
| `E2E_LOG_DIR` | a temp folder | Where the API and worker logs go. |
| `E2E_API_PORT` | a free port | Port for the API under test. |
| `E2E_ENV_<NAME>` | | Passes `NAME` to both binaries, e.g. `E2E_ENV_PLACES_CACHE_SECONDS=5`. |

Run one flow with `-run`, e.g. `-run TestBookingWithPayPal`.

## The panel screens

`TestPanelScreens` drives the real admin and vendor panels with Playwright
(`web/e2e/panel-flows.mjs`). It skips unless the panels are running, built
to call the API on a fixed port:

```sh
cd web && npm ci
NEXT_PUBLIC_API_URL=http://127.0.0.1:18080 npm run build -w admin
NEXT_PUBLIC_API_URL=http://127.0.0.1:18080 npm run build -w vendor
npx -w admin next start -p 3001 & npx -w vendor next start -p 3000 &
cd e2e && npm ci && npx playwright install chromium
cd ../../server
E2E_API_PORT=18080 E2E_ADMIN_URL=http://localhost:3001 E2E_VENDOR_URL=http://localhost:3000 \
  go test -tags e2e -count=1 -v -run TestPanelScreens ./e2e/
```

A page fails when the API answers it with a server error, the page throws,
it shows the panel's crash screen, or it sends the signed-in user back to
sign-in. Set `SHOTS_DIR` to keep a screenshot of every page.
