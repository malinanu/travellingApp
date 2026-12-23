-- Field team check before go-live (spec section 6, V10): staff visit the
-- business or call it on video, tick each fact the vendor claimed as
-- verified or not, approve the photos, and confirm spend per person against
-- the menu. Only facts marked verified here may be used as hard filters.

-- One row per vendor: how the check was done and whether it is finished.
CREATE TABLE IF NOT EXISTS vendor_field_checks (
    vendor_id              TEXT PRIMARY KEY REFERENCES vendors(id) ON DELETE CASCADE,
    method                 TEXT CHECK (method IN ('visit', 'video_call')),
    notes                  TEXT NOT NULL DEFAULT '',
    confirmed_spend_lkr    INTEGER CHECK (confirmed_spend_lkr IS NULL OR confirmed_spend_lkr > 0),
    spend_confirmed_by     TEXT,
    spend_confirmed_at     TIMESTAMPTZ,
    completed_by           TEXT,
    completed_at           TIMESTAMPTZ,
    updated_by             TEXT NOT NULL DEFAULT '',
    updated_at             TIMESTAMPTZ NOT NULL DEFAULT now()
);

-- One row per fact staff have decided on. No row = not checked yet.
CREATE TABLE IF NOT EXISTS vendor_fact_checks (
    vendor_id    TEXT NOT NULL REFERENCES vendors(id) ON DELETE CASCADE,
    fact_id      TEXT NOT NULL,
    verified     BOOLEAN NOT NULL,
    verified_by  TEXT NOT NULL,
    verified_at  TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (vendor_id, fact_id)
);

-- One row per vendor photo staff have reviewed. No row = not reviewed yet.
CREATE TABLE IF NOT EXISTS vendor_photo_checks (
    vendor_id    TEXT NOT NULL REFERENCES vendors(id) ON DELETE CASCADE,
    media_id     TEXT NOT NULL REFERENCES media(id) ON DELETE CASCADE,
    approved     BOOLEAN NOT NULL,
    checked_by   TEXT NOT NULL,
    checked_at   TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (vendor_id, media_id)
);
