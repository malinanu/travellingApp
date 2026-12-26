-- Shared Support inbox (support_inbox.go): travellers open tickets from the
-- app next to the existing vendor tickets. A ticket gets an audience, a
-- category, an optional booking or place it is about, an assignee and an
-- SLA clock, and turns into a thread of messages (with staff-only internal
-- notes). Admins keep canned replies.
--
-- Status values stay as they were so the vendor portal keeps working; the
-- admin and app show them as open = "Open", answered = "Waiting on user",
-- closed = "Resolved".

ALTER TABLE support_tickets
    ADD COLUMN IF NOT EXISTS audience    TEXT NOT NULL DEFAULT 'vendor',
    ADD COLUMN IF NOT EXISTS category    TEXT NOT NULL DEFAULT 'other',
    ADD COLUMN IF NOT EXISTS booking_id  TEXT REFERENCES bookings(id) ON DELETE SET NULL,
    ADD COLUMN IF NOT EXISTS place_id    TEXT NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS assignee_id TEXT REFERENCES users(id) ON DELETE SET NULL,
    -- When the ticket started waiting on staff (opened, or the user wrote
    -- again); cleared by a staff reply. Drives the SLA highlight.
    ADD COLUMN IF NOT EXISTS awaiting_since TIMESTAMPTZ;

ALTER TABLE support_tickets DROP CONSTRAINT IF EXISTS support_tickets_audience_check;
ALTER TABLE support_tickets ADD CONSTRAINT support_tickets_audience_check
    CHECK (audience IN ('traveller', 'vendor'));
ALTER TABLE support_tickets DROP CONSTRAINT IF EXISTS support_tickets_category_check;
ALTER TABLE support_tickets ADD CONSTRAINT support_tickets_category_check
    CHECK (category IN ('booking', 'payment', 'account', 'place_info', 'other'));

UPDATE support_tickets SET awaiting_since = created_at
WHERE status = 'open' AND awaiting_since IS NULL;

CREATE INDEX IF NOT EXISTS support_tickets_inbox_idx
    ON support_tickets (audience, status, updated_at DESC);
CREATE INDEX IF NOT EXISTS support_tickets_user_audience_idx
    ON support_tickets (user_id, audience, updated_at DESC);
CREATE INDEX IF NOT EXISTS support_tickets_assignee_idx
    ON support_tickets (assignee_id) WHERE assignee_id IS NOT NULL;

CREATE TABLE IF NOT EXISTS support_ticket_messages (
    id             TEXT PRIMARY KEY,
    ticket_id      TEXT NOT NULL REFERENCES support_tickets(id) ON DELETE CASCADE,
    author_id      TEXT REFERENCES users(id) ON DELETE SET NULL,
    author_kind    TEXT NOT NULL CHECK (author_kind IN ('user', 'staff')),
    body           TEXT NOT NULL,
    -- Internal notes are staff-only: never shown to the user or sent out.
    internal       BOOLEAN NOT NULL DEFAULT false,
    attachment_url TEXT NOT NULL DEFAULT '',
    created_at     TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX IF NOT EXISTS support_ticket_messages_ticket_idx
    ON support_ticket_messages (ticket_id, created_at);

-- Existing tickets become threads: the question, then the reply if any.
INSERT INTO support_ticket_messages (id, ticket_id, author_id, author_kind, body, created_at)
SELECT 'tmsg_' || t.id || '_q', t.id, t.user_id, 'user', t.message, t.created_at
FROM support_tickets t
ON CONFLICT (id) DO NOTHING;

INSERT INTO support_ticket_messages (id, ticket_id, author_id, author_kind, body, created_at)
SELECT 'tmsg_' || t.id || '_r', t.id, t.replied_by, 'staff', t.admin_reply, COALESCE(t.replied_at, t.updated_at)
FROM support_tickets t
WHERE t.admin_reply <> ''
ON CONFLICT (id) DO NOTHING;

CREATE TABLE IF NOT EXISTS support_canned_replies (
    id         TEXT PRIMARY KEY,
    title      TEXT NOT NULL,
    body       TEXT NOT NULL,
    created_by TEXT REFERENCES users(id) ON DELETE SET NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
