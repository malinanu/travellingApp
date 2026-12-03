# Skipped: Apple Sign-In (2026-07-18); billing since built with PayHere

## Why this exists

During the vendor-portal design-parity pass (Shell, Dashboard, Account,
Login/Auth rebuilt to match `Prototype/design/`), the design mockups call
for two features this app doesn't have real backend support for: Apple
Sign-In and payment-processor-backed billing management. Everything else
gated on missing backend infra was built for real in this pass — a real
SMTP mailer (`server/internal/mail`), email-delivered team invites with a
new "manager" role, a real forgot/reset-password flow, and real Google
OAuth sign-in (`server/internal/http/oauth.go`). These two were not, for
the reasons below, and are documented here instead per the repo's
existing `handover.md` precedent — copy either section into a task when
you're ready to build it, or use it as a spec.

---

## 1. Apple Sign-In

**Design reference:** `Prototype/design/VendorAuth.jsx`'s `VSocial`
component renders a Google button and an Apple button side-by-side on the
login screen. This pass built and wired the Google button for real
(`GET /auth/google/login` / `/auth/google/callback` in
`server/internal/http/oauth.go`); the Apple button is not rendered at all
in the rebuilt `web/vendor/app/login/page.tsx` — a visibly present but
non-functional button would be worse than an absent one.

**Why it wasn't built:** Unlike Google OAuth (a free Google Cloud client
ID/secret is all that's needed), "Sign in with Apple" requires:
- An active **Apple Developer Program membership** (currently $99/year,
  paid, tied to a real Apple ID/organization) — there's no free tier.
- A registered **Services ID** and **App ID** in the Apple Developer
  portal, with "Sign in with Apple" capability enabled and the exact
  redirect URL registered.
- A **private key** (downloaded once, .p8 file) plus its **Key ID** and
  your **Team ID**, used to mint a short-lived signed JWT as the OAuth
  "client secret" on every token exchange (Apple's client-secret format is
  itself a JWT you generate — there's no static secret string like
  Google's).
- The client-secret JWT expires (max 6 months) and must be regenerated
  and redeployed periodically, which is an ongoing operational task, not
  a one-time setup.

None of this can be provisioned by an agent — it requires the account
owner to enroll in and pay for the Apple Developer Program and generate
credentials through Apple's own portal.

**To build it later:** once you have the Team ID/Key ID/private key and
Services ID, the shape mirrors `oauth.go`'s Google implementation almost
exactly (`golang.org/x/oauth2` supports a generic `oauth2.Config`, though
you'll need a small helper to mint the JWT client secret from the .p8 key
using `golang-jwt/jwt` — already a dependency here). Add
`APPLE_TEAM_ID`/`APPLE_KEY_ID`/`APPLE_PRIVATE_KEY`/`APPLE_CLIENT_ID` env
vars alongside the existing `GOOGLE_*` ones in `server/internal/config`,
add `handleAppleLogin`/`handleAppleCallback` following `oauth.go`'s
pattern (including routing through the same `authCodeStore` one-time
exchange), and add the button back to the login page's social row
(`GoogleG`/social button markup is already there to copy).

---

## 2. Vendor billing: now built with PayHere (2026-12)

**Status: built.** The fake checkout described here earlier (a "succeeded"
USD transaction with no processor) is gone. Vendor plans are billed with
PayHere recurring payments:

- One LKR price list (`server/internal/domain/packages.go`, editable in the
  admin package builder): Free, Growth Rs. 2,900/month, Pro Rs. 5,900/month,
  yearly at 10x monthly.
- `server/internal/payhere`: checkout signing, notify signature checks,
  subscription cancellation.
- `server/internal/http/billing.go`: `/vendor/billing`,
  `/vendor/billing/checkout` (returns a signed form for PayHere),
  `/vendor/billing/cancel`, and the public `/payments/payhere/notify`
  callback. Plans change only on a verified callback for an order we
  created, with the amount we asked for, idempotent on PayHere's
  payment_id.
- `billing_scheduler.go` moves lapsed plans back to Free (7-day grace after
  a failed renewal).
- Traveller saved cards are PayHere tokens only (Preapproval API); the old
  endpoint that took raw card numbers was removed.

**Still needs the business owner** (nothing an agent can do):
- A PayHere merchant account with **Recurring Billing** enabled, and the
  vendor portal's domain added under Integrations (its secret is
  `PAYHERE_MERCHANT_SECRET`).
- The mobile app's package name whitelisted under Integrations (its secret
  is `PAYHERE_APP_MERCHANT_SECRET`).
- A PayHere **Business App** with Subscription Manager access
  (`PAYHERE_APP_ID` / `PAYHERE_APP_SECRET`) so vendors can cancel online;
  without it, cancel answers 503 and the team cancels in the PayHere
  dashboard.
- `PUBLIC_API_URL` must be the public HTTPS API URL, since PayHere calls it.

**Not built yet:** charging saved cards for bookings (PayHere Charging API)
and enforcing package limits (offers per package, featured placement); both
are separate ClickUp tasks.
