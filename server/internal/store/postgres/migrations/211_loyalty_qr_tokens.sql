-- Deals 8/8: the personal QR a traveller shows to get a loyalty stamp.
-- Each token works once and only until expires_at (minutes), and asking
-- for a new one retires the old, so a screenshot or a shared QR is no use.
-- Only a SHA-256 of the token is kept.
CREATE TABLE IF NOT EXISTS loyalty_qr_tokens (
    token_hash   TEXT PRIMARY KEY,
    traveller_id TEXT NOT NULL,
    vendor_id    TEXT NOT NULL REFERENCES vendors(id) ON DELETE CASCADE,
    expires_at   TIMESTAMPTZ NOT NULL,
    used_at      TIMESTAMPTZ,
    created_at   TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS loyalty_qr_tokens_owner_idx ON loyalty_qr_tokens (traveller_id, vendor_id);
CREATE INDEX IF NOT EXISTS loyalty_qr_tokens_expiry_idx ON loyalty_qr_tokens (expires_at);
