-- Email broadcast composer (email plan E14): admin-written announcements
-- and newsletters sent to an opt-in audience.
--
-- email_broadcasts is one email an admin writes: its copy blocks, who it
-- goes to (audience: travellers, vendors or newsletter subscribers, with
-- filters) and when. The worker's email_broadcasts task picks up due
-- broadcasts, takes a snapshot of the audience into
-- email_broadcast_recipients, then queues a throttled batch of emails each
-- minute through the normal email pipeline (email_messages + River).
--
-- Status: draft -> scheduled -> sending -> sent, or draft -> cancelled,
-- scheduled -> draft (unscheduled), sending -> stopped (the rest is not
-- sent).
CREATE TABLE IF NOT EXISTS email_broadcasts (
    id            TEXT PRIMARY KEY,
    subject       TEXT NOT NULL,
    preheader     TEXT NOT NULL DEFAULT '',
    title         TEXT NOT NULL DEFAULT '',
    body          TEXT NOT NULL DEFAULT '',
    button_label  TEXT NOT NULL DEFAULT '',
    button_url    TEXT NOT NULL DEFAULT '',
    note          TEXT NOT NULL DEFAULT '',
    audience      JSONB NOT NULL DEFAULT '{}',
    status        TEXT NOT NULL DEFAULT 'draft'
        CHECK (status IN ('draft', 'scheduled', 'sending', 'sent', 'stopped', 'cancelled')),
    scheduled_at  TIMESTAMPTZ,
    started_at    TIMESTAMPTZ,
    finished_at   TIMESTAMPTZ,
    recipients    INT NOT NULL DEFAULT 0,
    -- The send clock: the next email is queued to go out no earlier than
    -- this, so the pace holds however often the worker's task runs.
    next_send_at  TIMESTAMPTZ,
    error         TEXT NOT NULL DEFAULT '',
    created_by    TEXT REFERENCES users(id) ON DELETE SET NULL,
    created_at    TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at    TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS email_broadcasts_created_idx ON email_broadcasts (created_at DESC);
CREATE INDEX IF NOT EXISTS email_broadcasts_due_idx ON email_broadcasts (scheduled_at)
    WHERE status IN ('scheduled', 'sending');

-- Who a broadcast went to. recipient_key is 'u:<user id>' or 'l:<lead id>'
-- (a newsletter subscriber). No address is kept here: it is read from the
-- user or the lead when the email is queued, and deleting the account or
-- the lead removes the row. email_id is the email log row once queued
-- (no foreign key: the log is pruned after a year). skipped_reason is set
-- instead when the person can no longer get it by then (account no longer
-- active, unsubscribed from the newsletter). unsubscribed_at is set when
-- the person used this broadcast's unsubscribe link.
CREATE TABLE IF NOT EXISTS email_broadcast_recipients (
    broadcast_id    TEXT NOT NULL REFERENCES email_broadcasts(id) ON DELETE CASCADE,
    recipient_key   TEXT NOT NULL,
    user_id         TEXT REFERENCES users(id) ON DELETE CASCADE,
    lead_id         TEXT REFERENCES public_leads(id) ON DELETE CASCADE,
    email_id        TEXT,
    queued_at       TIMESTAMPTZ,
    skipped_reason  TEXT,
    unsubscribed_at TIMESTAMPTZ,
    PRIMARY KEY (broadcast_id, recipient_key),
    CHECK ((user_id IS NULL) <> (lead_id IS NULL))
);
CREATE INDEX IF NOT EXISTS email_broadcast_recipients_pending_idx
    ON email_broadcast_recipients (broadcast_id) WHERE email_id IS NULL AND skipped_reason IS NULL;

-- Newsletter subscribers only count once confirmed and until they
-- unsubscribe. The same columns are added by the website leads page (E13)
-- and the double opt-in (E12); IF NOT EXISTS keeps whichever lands first.
ALTER TABLE public_leads ADD COLUMN IF NOT EXISTS confirmed_at TIMESTAMPTZ;
ALTER TABLE public_leads ADD COLUMN IF NOT EXISTS unsubscribed_at TIMESTAMPTZ;
ALTER TABLE public_leads ADD COLUMN IF NOT EXISTS unsubscribe_source TEXT NOT NULL DEFAULT '';
CREATE INDEX IF NOT EXISTS public_leads_newsletter_email_idx
    ON public_leads (lower(email)) WHERE kind = 'newsletter';
