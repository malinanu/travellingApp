-- Attraction import review queue (tourist trip layer, piece C).
--
-- The attraction import job (worker, internal/http/attraction_import.go)
-- asks Gemini to propose visit details (domain.PlaceVisit: highlight, best
-- time, visit length, entry price, visitor occasions, best months) for
-- places in visitor categories that have none. Each proposal waits here
-- until staff approve or reject it on the admin "Attraction review" page;
-- only an approved proposal is written into places.data->'visit'. Nothing
-- reaches the app before that.
--
-- At most one pending proposal per place. A rejected proposal stays as a
-- record and keeps the import from asking about that place again.
CREATE TABLE IF NOT EXISTS place_visit_proposals (
    id          BIGSERIAL PRIMARY KEY,
    place_id    TEXT NOT NULL REFERENCES places (id) ON DELETE CASCADE,
    proposal    JSONB NOT NULL,
    status      TEXT NOT NULL DEFAULT 'pending'
                CHECK (status IN ('pending', 'approved', 'rejected')),
    reviewed_by TEXT REFERENCES users (id) ON DELETE SET NULL,
    reviewed_at TIMESTAMPTZ,
    created_at  TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE UNIQUE INDEX IF NOT EXISTS place_visit_proposals_one_pending
    ON place_visit_proposals (place_id) WHERE status = 'pending';
CREATE INDEX IF NOT EXISTS place_visit_proposals_status_time
    ON place_visit_proposals (status, created_at DESC);
CREATE INDEX IF NOT EXISTS place_visit_proposals_place
    ON place_visit_proposals (place_id);
