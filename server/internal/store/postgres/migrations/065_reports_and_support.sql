-- Traveller content reports (places, reviews, photos) and vendor-to-admin
-- support tickets / questions inbox.

CREATE TABLE IF NOT EXISTS content_reports (
    id              TEXT PRIMARY KEY,
    target_type     TEXT NOT NULL CHECK (target_type IN ('place', 'review', 'photo')),
    target_id       TEXT NOT NULL,
    place_id        TEXT NOT NULL DEFAULT '',
    reporter_id     TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    reason          TEXT NOT NULL CHECK (reason IN ('wrong_info', 'closed', 'inappropriate', 'spam')),
    details         TEXT NOT NULL DEFAULT '',
    status          TEXT NOT NULL DEFAULT 'open' CHECK (status IN ('open', 'resolved', 'dismissed')),
    resolved_by     TEXT REFERENCES users(id) ON DELETE SET NULL,
    resolution_note TEXT NOT NULL DEFAULT '',
    resolved_at     TIMESTAMPTZ,
    created_at      TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX IF NOT EXISTS content_reports_status_idx
    ON content_reports (status, created_at DESC);

CREATE TABLE IF NOT EXISTS support_tickets (
    id          TEXT PRIMARY KEY,
    vendor_id   TEXT REFERENCES vendors(id) ON DELETE SET NULL,
    user_id     TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    subject     TEXT NOT NULL,
    message     TEXT NOT NULL,
    status      TEXT NOT NULL DEFAULT 'open' CHECK (status IN ('open', 'answered', 'closed')),
    admin_reply TEXT NOT NULL DEFAULT '',
    replied_by  TEXT REFERENCES users(id) ON DELETE SET NULL,
    replied_at  TIMESTAMPTZ,
    created_at  TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at  TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX IF NOT EXISTS support_tickets_status_idx
    ON support_tickets (status, updated_at DESC);
CREATE INDEX IF NOT EXISTS support_tickets_vendor_idx
    ON support_tickets (vendor_id, updated_at DESC);
