-- What the daily payment reconciliation (scheduled task payment_reconcile)
-- found: booking payments, purchases and vendor plan checkouts left
-- pending, and paid plans whose renewal never arrived, checked against the
-- gateway. The job never charges or refunds anyone; it only corrects local
-- state the gateway confirms and leaves everything else here, with the
-- action to take, for the finance team (admin Finance > Payment issues).
--
-- One open row per subject and problem: a later run that finds the same
-- thing again only moves last_seen_at. A row is resolved by an admin, by
-- the job when it fixed the subject itself (resolved_by = 'system'), or
-- when the subject is no longer stuck.
CREATE TABLE IF NOT EXISTS payment_recon_flags (
    id                 TEXT PRIMARY KEY,
    -- booking_payment | purchase | billing_order | subscription_renewal | gateway
    subject_kind       TEXT NOT NULL,
    subject_id         TEXT NOT NULL,
    -- paid_not_recorded, amount_mismatch, approved_not_captured, ...
    problem            TEXT NOT NULL,
    gateway            TEXT NOT NULL DEFAULT '',
    vendor_id          TEXT NOT NULL DEFAULT '',
    -- What a person recognises it by: a booking code, a purchase or plan.
    subject_label      TEXT NOT NULL DEFAULT '',
    local_status       TEXT NOT NULL DEFAULT '',
    gateway_status     TEXT NOT NULL DEFAULT '',
    gateway_payment_id TEXT NOT NULL DEFAULT '',
    amount_minor       BIGINT NOT NULL DEFAULT 0,
    currency           TEXT NOT NULL DEFAULT '',
    detail             TEXT NOT NULL DEFAULT '',
    action             TEXT NOT NULL DEFAULT '',
    -- When the subject got stuck: the checkout's creation, or the plan's
    -- period end for a missed renewal.
    stuck_since        TIMESTAMPTZ,
    first_seen_at      TIMESTAMPTZ NOT NULL DEFAULT now(),
    last_seen_at       TIMESTAMPTZ NOT NULL DEFAULT now(),
    resolved_at        TIMESTAMPTZ,
    resolved_by        TEXT NOT NULL DEFAULT '',
    resolution         TEXT NOT NULL DEFAULT ''
);
CREATE UNIQUE INDEX IF NOT EXISTS payment_recon_flags_open_idx
    ON payment_recon_flags (subject_kind, subject_id, problem) WHERE resolved_at IS NULL;
CREATE INDEX IF NOT EXISTS payment_recon_flags_recent_idx
    ON payment_recon_flags (resolved_at DESC NULLS FIRST, last_seen_at DESC);
