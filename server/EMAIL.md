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

## Retention

The `email_retention` task (daily) clears bodies after 30 days, since they
hold reset links and personal details, and deletes log rows after a year.

## Settings

| Env var                 | What it does |
|-------------------------|--------------|
| `EMAIL_PROVIDER`        | `resend`, `smtp` or `log`. Empty: resend if `RESEND_API_KEY` is set, else smtp if `SMTP_HOST`/`SMTP_PORT` are set, else log. |
| `RESEND_API_KEY`        | Resend API key (sending access only). |
| `RESEND_WEBHOOK_SECRET` | Signing secret (`whsec_...`) of the Resend webhook. Unset turns `/webhooks/resend` off (404). |
| `SMTP_HOST` … `SMTP_PASS` | Any SMTP relay. Port 465 uses implicit TLS, others STARTTLS. |
| `EMAIL_FROM`            | `Spotto <no-reply@mail.spotto.app>` once the sending domain is verified. |
| `EMAIL_REPLY_TO`        | Where replies go, e.g. `support@spotto.app`. |
| `EMAIL_OPS_INBOX`       | Gets new vendor support tickets, as well as every super-admin. |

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
