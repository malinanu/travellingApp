-- Deals 8/8: travellers' loyalty cards and the stamps on them.
--
-- A traveller has at most one open card per vendor (collecting stamps or
-- with its reward waiting). Stamps needed and the reward are copied from
-- the program when the card starts, so a program change applies to the
-- next card. A reward is given once: the card moves from reward_ready to
-- redeemed in one conditional update.
CREATE TABLE IF NOT EXISTS loyalty_cards (
    id            TEXT PRIMARY KEY,
    vendor_id     TEXT NOT NULL REFERENCES vendors(id) ON DELETE CASCADE,
    traveller_id  TEXT NOT NULL,
    stamps        INT NOT NULL DEFAULT 0,
    stamps_needed INT NOT NULL,
    reward        TEXT NOT NULL,
    status        TEXT NOT NULL DEFAULT 'collecting'
                  CHECK (status IN ('collecting', 'reward_ready', 'redeemed')),
    started_at    TIMESTAMPTZ NOT NULL DEFAULT now(),
    last_stamp_at TIMESTAMPTZ,
    completed_at  TIMESTAMPTZ,
    redeemed_at   TIMESTAMPTZ,
    redeemed_by   TEXT
);
CREATE UNIQUE INDEX IF NOT EXISTS loyalty_cards_open_idx
    ON loyalty_cards (vendor_id, traveller_id) WHERE status <> 'redeemed';
CREATE INDEX IF NOT EXISTS loyalty_cards_traveller_idx ON loyalty_cards (traveller_id);
CREATE INDEX IF NOT EXISTS loyalty_cards_redeemed_idx ON loyalty_cards (vendor_id, redeemed_at) WHERE redeemed_at IS NOT NULL;

-- One row per stamp. visit_claim_id is the coupon the traveller used in
-- the same visit, if any: only then is the visit a visit for the free
-- period for deals, and it is counted once, through that coupon's scan.
CREATE TABLE IF NOT EXISTS loyalty_stamps (
    id             BIGSERIAL PRIMARY KEY,
    card_id        TEXT NOT NULL REFERENCES loyalty_cards(id) ON DELETE CASCADE,
    vendor_id      TEXT NOT NULL,
    traveller_id   TEXT NOT NULL,
    scanned_by     TEXT NOT NULL DEFAULT '',
    visit_claim_id TEXT,
    created_at     TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS loyalty_stamps_vendor_idx ON loyalty_stamps (vendor_id, created_at);
CREATE INDEX IF NOT EXISTS loyalty_stamps_traveller_idx ON loyalty_stamps (vendor_id, traveller_id, created_at DESC);
CREATE INDEX IF NOT EXISTS loyalty_stamps_visit_claim_idx ON loyalty_stamps (visit_claim_id) WHERE visit_claim_id IS NOT NULL;
