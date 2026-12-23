# WhatsApp setup guide

Spotto sends text messages through **text.lk SMS** today (Twilio for numbers
outside Sri Lanka). WhatsApp is built in beside SMS but stays **off** until you
add Meta's keys and a super-admin switches it on. SMS is always the default
and the backup: if WhatsApp is off, not configured, refused by Meta or the
person hasn't opted in, the message goes by SMS.

This guide covers what you do on Meta's side, the environment variables, the
webhook, the message templates, and the admin dashboard steps. Last checked
against Meta's docs on 21 Dec 2026.

---

## 1. Do you need a registered business?

**No, not to start.** Meta does not require business verification to use the
WhatsApp Cloud API. An unverified business portfolio can:

- add up to **2 business phone numbers**;
- message **250 unique people per rolling 24 hours** with templates
  (business-started messages). Replies inside the 24-hour window after a
  person messages you don't count against this;
- use Meta's free **test number** with relaxed limits while building.

Limits grow on their own. An unverified portfolio moves to 2,000 people a day
once it sends 2,000 good-quality template messages within 30 days, or once it
completes business verification. After that, limits rise automatically with
message quality and volume.

**What verification adds:** up to 20 phone numbers, up to 6,000 templates,
and eligibility for an Official Business Account (the green tick). It needs
legal business documents (for example a business registration certificate,
utility bill or tax document in the business's name) that match the details
you enter.

**Practical plan for Spotto:** start unverified. 250 people a day is enough
for phone verification codes at launch, and every code still has SMS as a
backup. Register the business and verify when volume or the display name
matters.

### Could not confirm

These were not confirmed from Meta's own pages, so check them in the
dashboard or with Meta support before relying on them:

- whether Meta will verify a **sole proprietor or an unregistered business**
  in Sri Lanka, and the exact document list it accepts for Sri Lanka;
- how many recipients the **test number** allows (commonly 5);
- the exact lifetime of the **temporary access token** (commonly 24 hours);
- whether a System User token can be set to **never expire** in your account
  (the option exists in Business settings, but availability varies);
- Meta's own **Sri Lanka price** per message (see section 7);
- anything else Sri Lanka specific (local rules on business messaging).

---

## 2. Meta side: accounts and keys

You need a Facebook account you can log in with. Nothing below costs money
until you send real template messages outside the test number.

1. **Create a Meta Business portfolio** at business.facebook.com (Business
   settings). Use Spotto's name. This is the "business" WhatsApp hangs off;
   it doesn't need to be verified yet.
2. **Create a Meta app** at developers.facebook.com → My Apps → Create app.
   Choose the **Business** type (or the "Connect with customers through
   WhatsApp" use case) and link it to the portfolio from step 1.
3. **Add WhatsApp to the app.** The dashboard creates a WhatsApp Business
   Account (WABA) and a free **test phone number**, and shows:
   - **Phone number ID** → `WHATSAPP_PHONE_NUMBER_ID`
   - **WhatsApp Business Account ID** (keep it for your notes; Spotto
     doesn't need it)
   - a **temporary access token** (expires within hours; fine for a first
     test only).
4. **Add your own phone as a test recipient** in the API setup page, and
   confirm the code WhatsApp sends you.
5. **Make a permanent token** (the temporary one stops working quickly):
   1. Business settings → Users → **System users** → Add. Give it the Admin
      role.
   2. **Assign assets**: add your app and your WhatsApp account, with full
      control.
   3. **Generate new token** for your app with these permissions:
      `whatsapp_business_messaging`, `whatsapp_business_management` and
      `business_management`. Pick the longest expiry offered (or never).
   4. Copy it once into your secret store → `WHATSAPP_ACCESS_TOKEN`.
6. **App secret**: App dashboard → App settings → Basic → App secret → Show.
   → `WHATSAPP_APP_SECRET`. Spotto uses it to check that webhook calls really
   come from Meta.
7. **Your real number (when ready)**: WhatsApp Manager → Phone numbers → Add
   phone number. The number must not be in use on the WhatsApp or WhatsApp
   Business app (or must be deleted from it first). Set a display name that
   matches Spotto; Meta reviews display names. Replace
   `WHATSAPP_PHONE_NUMBER_ID` with the new number's ID.
8. **Payment method**: WhatsApp Manager → add a card for billing before
   sending real template messages beyond the free test tier.

> Note: Meta is splitting the "WhatsApp Business Account" into a WhatsApp
> account and a Messaging account (generally available from 23 Sep 2026).
> Existing WABA IDs become Messaging account IDs, so screens may show the new
> names. The phone number ID and token work the same way.

---

## 3. Environment variables

Set these on the API service (Portainer stack env, or `server/.env` locally).
All are empty by default, which keeps WhatsApp off.

| Variable | What it is | Example |
| --- | --- | --- |
| `WHATSAPP_PHONE_NUMBER_ID` | Phone number ID from the API setup page | `109876543210987` |
| `WHATSAPP_ACCESS_TOKEN` | Permanent System User token (section 2, step 5) | `EAAG...` |
| `WHATSAPP_OTP_TEMPLATE` | Default approved template for phone codes. The admin dashboard can override it | `spotto_verify_code` |
| `WHATSAPP_OTP_TEMPLATE_LANG` | That template's language code | `en_US` |
| `WHATSAPP_API_VERSION` | Graph API version. Leave empty for the built-in `v25.0` (supported until 29 Jul 2028; v26.0 is the latest) | `v25.0` |
| `WHATSAPP_APP_SECRET` | App secret (section 2, step 6). Needed for the webhook | `a1b2c3...` |
| `WHATSAPP_WEBHOOK_VERIFY_TOKEN` | Any long random string you make up, typed again in Meta's webhook form | `openssl rand -hex 24` |

SMS stays as it is: `TEXTLK_API_TOKEN`, `TEXTLK_SENDER_ID`, and the
`TWILIO_*` variables for foreign numbers.

Keep the token and app secret out of git and chat. Restart the API after
changing them.

---

## 4. Webhook (delivery status and STOP/START)

Spotto's webhook is at:

```
https://<your API host>/webhooks/whatsapp
```

It needs a public HTTPS address with a valid certificate (the production API
host works; `localhost` does not).

1. Set `WHATSAPP_APP_SECRET` and `WHATSAPP_WEBHOOK_VERIFY_TOKEN` and deploy.
   Until both are set the endpoint answers 503, so Meta can't verify it.
2. App dashboard → WhatsApp → **Configuration** (under Use cases → Customize
   in the newer dashboard) → Webhook → **Edit**:
   - Callback URL: the address above
   - Verify token: the same value as `WHATSAPP_WEBHOOK_VERIFY_TOKEN`
   - Press **Verify and save**. Spotto echoes Meta's challenge if the token
     matches.
3. Under Webhook fields, **subscribe to `messages`**. That one field carries
   both delivery statuses and incoming messages.

What Spotto does with it:

- Checks the `X-Hub-Signature-256` header against the app secret and rejects
  anything that doesn't match.
- Updates each sent message's status (sent → delivered → read, or failed)
  in the `message_sends` table. A late update never moves a status
  backwards, and failed always wins.
- If someone replies **STOP** (or UNSUBSCRIBE, OPT OUT), it records an
  opt-out; **START** (or SUBSCRIBE, OPT IN) records an opt-in. Only a reply
  that is exactly one of those words counts.
- Meta retries failed webhook calls for up to 7 days, and repeated calls are
  safe.

The admin dashboard's **WhatsApp and SMS** panel shows "WhatsApp webhook: Set"
once both variables are present.

---

## 5. Message templates

WhatsApp only lets a business start a conversation with an **approved
template**. Create them in WhatsApp Manager → Message templates → Create.

### Phone verification codes (the one Spotto uses today)

- Category: **Authentication**
- Type: **One-time passcode**, delivery **Copy code**
- Name: lowercase letters, digits and underscores, for example
  `spotto_verify_code`
- Language: English (`en_US`), or add more languages under the same name
- Body is fixed by Meta: `{{1}} is your verification code.` You may turn on
  the security line ("For your security, do not share this code.") and an
  expiry note (1 to 90 minutes; Spotto codes last 10 minutes)
- Button: copy code (Meta adds it)

Review usually takes minutes and can take up to 24 hours. Once it shows
**Active**, put its name and language in `WHATSAPP_OTP_TEMPLATE` /
`WHATSAPP_OTP_TEMPLATE_LANG`, or in the admin dashboard (section 6).

Spotto sends the code as the body parameter and again as the copy-code
button's parameter, which is what Meta expects for this template type.

### Later message types (utility)

Booking confirmations and similar updates would use **Utility** templates
with body variables (`{{1}}`, `{{2}}`...). The sending code already supports
them (`SendWhatsAppTemplate` with body parameters); see section 8 to add one.
Don't put marketing content in utility templates; Meta re-categorises them.

---

## 6. Admin dashboard steps

Admin web → home page → **WhatsApp and SMS** panel. Everyone with
`settings.view` can see it; only super-admins can change it.

1. Check the status tiles: **WhatsApp keys: Set** and **WhatsApp webhook:
   Set**. If either says Not set, the env vars are missing on the API.
2. Tick **Send by WhatsApp** (the master switch). Off means everything goes
   by SMS, whatever the rows below say.
3. For **Phone verification codes**, choose **WhatsApp, SMS as backup**, and
   type the template name and language (leave empty to use the env default).
4. Save. The vendor portal's Account page now shows **Code on WhatsApp**
   next to **Code by SMS**. Before this, the WhatsApp button is hidden.
5. Watch **Last 24 hours** in the same panel for sent, delivered, read and
   failed counts per channel.

To switch WhatsApp off quickly, untick the master switch. Codes go by SMS
straight away; no deploy needed.

### Opt-in

Meta requires that people agree to get WhatsApp messages from Spotto, and that
the agreement names Spotto. Spotto keeps this per phone number in
`whatsapp_consents`:

- Phone verification codes don't need a stored opt-in, because the person
  presses "Code on WhatsApp" themselves.
- Any other message type only goes by WhatsApp to numbers that opted in
  (through `PUT /me/whatsapp-consent` from the apps, or by replying START).
  Everyone else gets SMS.
- A STOP reply always wins until they reply START.

The apps don't show an opt-in switch yet; add one (for example in the
traveller app's notification settings) before turning on WhatsApp for a type
that isn't user-requested.

---

## 7. Testing and pricing

**Test first with the test number:**

1. Set the four `WHATSAPP_*` key variables using the test number's ID and
   your token, with the template from section 5 (Meta also offers a
   pre-approved `hello_world` template, but it isn't an authentication
   template, so use your own for codes).
2. Add your phone as a test recipient.
3. Switch WhatsApp on in the admin panel and request a code from the vendor
   portal's Account page with your number.
4. Check the admin panel's last-24-hours counts move to delivered and read.
5. Reply STOP to the test number and check that the opt-out is recorded.

Outside production, if keys are missing, Spotto logs the code instead of
sending it, so local development works without Meta.

**Pricing:** Meta charges per delivered template message (since 1 Jul 2025),
by category and the recipient's country. Sri Lanka has been priced as its
own market since 1 Oct 2026, at lower rates than before. A Meta partner
(Gupshup) lists about **USD 0.002** per utility or authentication message for
Sri Lanka; Meta's own rate card could not be read, so check WhatsApp Manager →
Insights / Pricing before launch. Replies inside the 24-hour window after a
person messages Spotto are free for utility templates.

---

## 8. For developers: adding a message type

Code map:

- `server/internal/verifymsg` — the providers: Meta Cloud API, text.lk,
  Twilio. `SendWhatsAppTemplate` and `SendSMS`.
- `server/internal/messaging` — the routing rules (`Settings`, `Kinds`), the
  `Notifier` that picks WhatsApp or SMS with fallback, and the webhook parser.
- `server/internal/store/postgres/messaging.go` and migration
  `079_messaging.sql` — settings (`platform_settings` key `messaging`), the
  send log and opt-ins.
- `server/internal/http/messaging_http.go` — webhook, admin settings and
  opt-in endpoints.
- `web/admin/components/messaging-panel.tsx` — the admin panel.

To add, say, booking confirmations:

1. Add a `Kind` to `messaging.Kinds` with `UserRequested: false` and
   `TemplateCategory: "UTILITY"`. It appears in the admin panel by itself,
   defaulting to SMS.
2. Create and get approval for a utility template in WhatsApp Manager.
3. Where the event happens, call:

   ```go
   s.Messages.SendAsync(messaging.Message{
       Kind:           "booking_confirmed",
       Phone:          phone,
       SMSText:        "Spotto: your booking at ... is confirmed.",
       TemplateParams: []string{placeName, dateText},
   })
   ```

   The notifier checks the admin settings, keys, template and opt-in, tries
   WhatsApp, falls back to SMS, and logs every attempt.

`SendAsync` runs on the in-process job queue today through the `Enqueuer`
interface. When the River worker lands, implement `Enqueuer` with a River
insert (a `message_send` job whose worker calls `Notifier.Send`) and the
callers don't change.

---

## Sources

- Meta, WhatsApp Cloud API: developers.facebook.com/documentation/business-messaging/whatsapp/
  (get-started, access-tokens, messaging-limits, webhooks/create-webhook-endpoint,
  templates/authentication-templates/copy-code-button-authentication-templates,
  pricing, getting-opt-in, phone-numbers, display-names)
- WhatsApp Business policy: whatsappbusiness.com/policy/
- Graph API versions and support dates: developers.facebook.com/docs/graph-api/changelog
- Sri Lanka rate (partner figure, not Meta's): Gupshup WhatsApp pricing page
