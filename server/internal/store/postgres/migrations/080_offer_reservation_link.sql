-- 080_offer_reservation_link.sql
-- Reserve-to-unlock deals. A reservation-required offer can name the
-- bookable service it unlocks with; the traveller then gets the deal by
-- booking that service (optionally inside the offer's starts_at/ends_at
-- window) and the deal's claim code is issued once the booking is
-- confirmed. booking_offers records which offer a booking was made for and
-- the claim it produced.

ALTER TABLE offers ADD COLUMN IF NOT EXISTS service_id TEXT
    REFERENCES bookable_services(id) ON DELETE SET NULL;

CREATE TABLE IF NOT EXISTS booking_offers (
    booking_id TEXT PRIMARY KEY REFERENCES bookings(id) ON DELETE CASCADE,
    offer_id   TEXT NOT NULL REFERENCES offers(id) ON DELETE CASCADE,
    claim_id   TEXT REFERENCES claims(id) ON DELETE SET NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX IF NOT EXISTS booking_offers_offer_idx ON booking_offers (offer_id);
CREATE UNIQUE INDEX IF NOT EXISTS booking_offers_claim_idx ON booking_offers (claim_id) WHERE claim_id IS NOT NULL;
