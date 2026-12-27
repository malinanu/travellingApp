-- Deals 8/8: a vendor's digital loyalty card setup (domain/loyalty.go).
-- One card setup per vendor: how many stamps a card needs and the reward.
CREATE TABLE IF NOT EXISTS loyalty_programs (
    vendor_id     TEXT PRIMARY KEY REFERENCES vendors(id) ON DELETE CASCADE,
    stamps_needed INT NOT NULL CHECK (stamps_needed BETWEEN 2 AND 30),
    reward        TEXT NOT NULL,
    active        BOOLEAN NOT NULL DEFAULT true,
    updated_at    TIMESTAMPTZ NOT NULL DEFAULT now()
);
