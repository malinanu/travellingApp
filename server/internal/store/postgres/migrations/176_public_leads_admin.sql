-- Website leads page (Command Center > Website leads, ClickUp E13).
--
-- Contact messages get a follow-up status an admin sets by hand: new (not
-- looked at), replied, closed. Newsletter sign-ups get a confirmed time
-- (set by the double opt-in link once that exists; NULL = unconfirmed) and
-- an unsubscribed time. Old rows start as new / unconfirmed / subscribed.
ALTER TABLE public_leads
    ADD COLUMN IF NOT EXISTS status             TEXT NOT NULL DEFAULT 'new',
    ADD COLUMN IF NOT EXISTS status_changed_at  TIMESTAMPTZ,
    ADD COLUMN IF NOT EXISTS status_changed_by  TEXT NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS admin_note         TEXT NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS confirmed_at       TIMESTAMPTZ,
    ADD COLUMN IF NOT EXISTS unsubscribed_at    TIMESTAMPTZ,
    ADD COLUMN IF NOT EXISTS unsubscribe_source TEXT NOT NULL DEFAULT '';

ALTER TABLE public_leads DROP CONSTRAINT IF EXISTS public_leads_status_check;
ALTER TABLE public_leads ADD CONSTRAINT public_leads_status_check
    CHECK (status IN ('new', 'replied', 'closed'));

-- Contact inbox filtered by status, newest first.
CREATE INDEX IF NOT EXISTS public_leads_contact_status_idx
    ON public_leads (status, created_at DESC) WHERE kind = 'contact';
-- One subscriber per address: sign-up repeats and unsubscribes look it up.
CREATE INDEX IF NOT EXISTS public_leads_newsletter_email_idx
    ON public_leads (lower(email)) WHERE kind = 'newsletter';
