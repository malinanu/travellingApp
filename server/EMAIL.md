# Email

Every email the API sends goes through one pipeline:

1. The request (or a scheduled task) calls `queueEmail` with a catalogue key
   (`internal/http/email_catalog.go`). That writes a row to `email_messages`
   and queues a River job `email.message` carrying only the row's id, in one
   transaction.
2. The worker (`cmd/worker`) picks the job up, checks `email_suppressions`,
   sends through the configured provider and records the result on the row.
   Failures retry with backoff (10 attempts, about 3 hours). A message the
   provider refuses outright (bad address) is marked `failed` and not retried.
3. Resend calls `POST /webhooks/resend` as the email is delivered, delayed,
   bounced or marked as spam. The row moves on (never backwards), and a hard
   bounce or a complaint adds the address to the suppression list.

A few emails whose result the admin needs on screen (vendor account setup,
operator setup links) are sent in the request with `sendEmailNow`; they are
logged the same way.

## Suppression

| Reason        | Blocks                                       |
|---------------|----------------------------------------------|
| `hard_bounce` | every email                                  |
| `manual`      | every email                                  |
| `complaint`   | everything except security email (password reset, sign-in changes, setup links) |

## One-click unsubscribe

Notification and marketing email to a known user carries RFC 8058 headers:

    List-Unsubscribe: <https://PUBLIC_API_URL/unsubscribe/one-click?token=...>
    List-Unsubscribe-Post: List-Unsubscribe=One-Click

The token is the user id and category, signed with a key derived from
`JWT_SECRET`, so it needs no database lookup and can't be moved to another
user or category. Gmail's and Apple Mail's unsubscribe button POSTs to the
link; opening it in a browser (GET) only shows a page with an Unsubscribe
button, so link scanners can't unsubscribe anyone. The opt-out goes in
`email_unsubscribes`, and the worker then marks that user's mail of that
category `suppressed` ("recipient unsubscribed") instead of sending it.
Security and transactional email never carries the headers and is never
skipped. The headers need an `https://` `PUBLIC_API_URL`; without one they
are left off.

## Email preferences

Each optional email belongs to one topic, and one switch turns it off
(`email_preferences.go`):

| Topic | Who | Emails | Stored in |
|---|---|---|---|
| `notification` | traveller ("Updates by email"), vendor ("Booking emails") | optional mail without its own toggle, e.g. vendor new / cancelled booking | `email_unsubscribes` |
| `marketing` | traveller ("News and offers") | marketing mail to travellers | `email_unsubscribes` |
| `payouts`, `weekly_report` | vendor | `vendor.payout_paid`, `vendor.weekly_report` | `users.notify_*` (the portal's toggles) |
| `growth_tips` | vendor | marketing mail to vendors | `users.notify_growth_tips` |
| `redemptions`, `reviews` | vendor | none yet; map them in `emailKindTopic` when those emails exist | `users.notify_*` |

The List-Unsubscribe token names the topic, so a weekly report's link turns
off only the weekly report (and the portal shows it off). The worker checks
the topic at send time. The unsubscribe confirmation page has an **Undo**
button (POST `action=resubscribe`).

Optional email also gets visible footer links, added when the email is
queued: "Unsubscribe from these emails" (the one-click page) and "Email
preferences" (`GET/POST /email-preferences?token=...`, a page of switches
that needs no sign-in, only the token from any of the user's optional
emails). The app (Privacy page) and the vendor portal (account page) use
`GET /me/email-prefs` and `PUT /me/email-prefs {"key": "...", "on": bool}`.

## Retention

The `email_retention` task (daily) clears bodies after 30 days, since they
hold reset links and personal details, and deletes log rows after a year.

## Admin page

Command Center > Emails (`/emails`) needs the `email.view` permission
(feature "Email Log & Suppression List" in Admin access):

- Email log: search by recipient, email type, status and date; open one
  to see it as sent (shown in a sandboxed frame), its delivery status and
  bounce reason; export the filtered log as CSV (no bodies).
- Suppression list: see blocked addresses and why.

`email.manage` adds resending an email and adding or removing addresses on
the suppression list (removal needs a reason). Opening an email, exports,
resends and list changes go in the admin audit log.

Security emails (reset and setup links, PINs) are listed but never shown
or resent, and their bodies are dropped from the log as soon as the send
finishes, so nobody can read a live link back out of the database.

## Templates (editable wording)

The Templates tab on the Emails page changes the wording of the emails in
`internal/http/email_templates.go` without a deploy. Each email's layout,
links, codes and tables stay in code; the text around them is a set of
named blocks (subject, inbox preview, heading, main text, button label,
small print, footer, and per-case blocks such as "main text when the
business cancelled"). Blocks may use the email's placeholders
(`{brand}`, `{business}`, `{service}`, ...); typed links and unknown
placeholders are refused, and a subject can only use the placeholders its
default has.

- `email.view` (or `email.templates`) can look and preview with made-up data.
- `email.templates` can save, send a test to their own address (capped per
  hour), reset to the default wording and restore an older version.

Every save, reset and restore adds a row to `email_template_versions`
(only blocks that differ from the default are stored, so an untouched
block follows the code). Saves, resets, restores and test sends go in the
admin audit log with the text before and after. Two admins saving at once
can't overwrite each other: the second gets "reload to see their version".
The API and the worker re-read the wording every `EMAIL_COPY_CACHE_SECONDS`.

To make another email editable: add a definition to `email_templates.go`
and build its body with `copyOf(...).T/P` instead of literal text.

## Vendor and ops emails

`internal/http/email_vendor_ops.go` holds the vendor lifecycle emails and
the ops alerts:

- Sign-up: the owner gets "application received", the ops inbox gets the
  new application.
- Approve, request changes, decline, suspend, reinstate and the emergency
  takedown each email the owner. The admin's note (`{"reason": ...}` on
  the status endpoints, up to 500 characters) goes in the email and the
  audit log. An email goes only when the status actually changed, so a
  double click sends one.
- A confirmed booking and a traveller's cancellation email the owner.
- An offer takedown emails the owner with the reason.
- A payout marked paid emails the owner, unless they turned payout
  notifications off. The remittance PDF comes later.
- A website contact message goes to the ops inbox.

## Traveller and security emails

`internal/http/email_traveller.go`:

- **Confirm your email.** A password sign-up (any role) and an email
  change mail a link to the new address. It opens
  `PUBLIC_API_URL/verify-email?token=...`, a page with a Confirm button;
  the GET alone confirms nothing, because mail scanners open links by
  themselves. Apps can also POST the token to `/auth/verify-email`, and
  ask for a new link with `POST /me/email/verification` (one a minute).
  Links last 48 hours, only the newest works, and a link only confirms the
  account while its email is still the address the link went to.
  Google and Apple sign-ins count as confirmed when the provider vouches
  for the account's address. `emailVerified` is on the user; nothing is
  blocked on it yet. Existing accounts start unconfirmed. With
  `PUBLIC_API_URL` unset no link is sent (logged).
- **Booking cancelled** goes to the traveller for every cancellation,
  their own included, and says who cancelled and what happens to the
  money: refunded, being refunded (gateway can't do it at once), too late
  for a refund under the policy, or nothing charged.
- **Refund sent** goes when the gateway pays a refund that wasn't already
  in a cancellation email (a duplicate payment, a booking that sold out
  while they paid, a retried or stuck refund), or when finance marks a
  manual refund done.
- **Receipt** for paid content, once per purchase.
- **Account deleted** goes to the address of an account deleted from the
  app. An admin deleting an account sends nothing.

`@spotto.dev` addresses (seed and demo accounts) and Apple's stand-in
address get none of these.

## Settings

| Env var                 | What it does |
|-------------------------|--------------|
| `EMAIL_PROVIDER`        | `resend`, `smtp` or `log`. Empty: resend if `RESEND_API_KEY` is set, else smtp if `SMTP_HOST`/`SMTP_PORT` are set, else log. |
| `RESEND_API_KEY`        | Resend API key (sending access only). |
| `RESEND_WEBHOOK_SECRET` | Signing secret (`whsec_...`) of the Resend webhook. Unset turns `/webhooks/resend` off (404). |
| `SMTP_HOST` … `SMTP_PASS` | Any SMTP relay. Port 465 uses implicit TLS, others STARTTLS. |
| `EMAIL_FROM`            | `Spotto <no-reply@mail.spotto.app>` once the sending domain is verified. |
| `EMAIL_REPLY_TO`        | Where replies go, e.g. `support@spotto.app`. |
| `EMAIL_OPS_INBOX`       | Gets new vendor support tickets (as well as every super-admin), new vendor applications and website contact messages (only the inbox; every super-admin when it isn't set). |
| `EMAIL_COPY_CACHE_SECONDS` | How long each process keeps the edited email wording before reading it again. Default 60. |
| `EMAIL_TEMPLATE_TEST_SENDS_PER_HOUR` | Template test emails each admin may send per hour. Default 10. |
| `PUBLIC_API_URL`        | This API's public address. The confirm-your-email and traveller password-reset links open pages here, and so does the one-click unsubscribe link (needs `https://`). |
| `EMAIL_UNSUBSCRIBE_MAILTO` | Optional. Adds `<mailto:ADDRESS?subject=unsubscribe>` to `List-Unsubscribe`. Leave empty unless someone handles that inbox; the https link works alone. |

With no provider, emails are logged and their rows marked `skipped`.

## Resend setup

1. Verify the sending subdomain (`mail.spotto.app`) in Resend: add the SPF,
   DKIM and DMARC records it lists to DNS.
2. Create an API key with sending access and set `RESEND_API_KEY` on the API
   and the worker.
3. Add a webhook pointing at `https://<api host>/webhooks/resend` for the
   `email.sent`, `email.delivered`, `email.delivery_delayed`,
   `email.bounced`, `email.complained` and `email.failed` events, and set its
   signing secret as `RESEND_WEBHOOK_SECRET` on the API.
