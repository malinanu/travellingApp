# End-to-end tests

These tests start the real `cmd/api` and `cmd/worker` binaries against a
throwaway Postgres database, then use Spotto the way people do, over HTTP:

| Flow | Test |
| --- | --- |
| Traveller sign-up, email check, sign-in, password reset, delete | `TestTravellerAccountLifecycle`, `TestTravellerSignUpValidation` |
| Vendor sign-up, admin approval, suspend, reinstate, reject | `TestVendorSignUpAndApproval` |
| Deal published, claimed, scanned once, wrong-vendor and repeat scans | `TestDealClaimAndScan` |
| Loyalty card stamps, used and too-soon QR codes | `TestLoyaltyCard` |
| Plan checkout and PayHere payment (forged, underpaid, repeated notices) | `TestVendorPlanPayment` |
| Paid boosts, one after another and paid at the same moment | `TestPaidBoosts` |
| Booking paid with PayHere, seats running out, cancel | `TestBookingWithPayHere` |
| Booking paid in USD with PayPal, webhook, refund on cancel | `TestBookingWithPayPal` |
| Spot list, spot page, saved spots, suspended spot hidden | `TestBrowseSpots`, `TestPublicEndpoints` |
| Admin sign-in with 2FA, admin screens, role checks | `TestAdminConsole` (and the helpers) |

The suite runs on every pull request that touches `server/` (see
`.github/workflows/e2e.yml`).

## What is faked

Nothing leaves the machine. PayHere notices are signed in the test with a
made-up merchant secret. PayPal is a stand-in server inside the test
process (`internal/payments/paypal/paypaltest`). Email goes to a small SMTP
inbox inside the test. Both binaries have their HTTP proxy pointed at a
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
