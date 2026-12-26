-- Core engine event log (Matching & Onboarding Spec, section 10 "Event
-- logging"). What a traveller does with the matching engine, from day one,
-- so profiles and vendor vibes can learn from it later (affinity updates,
-- slider drift and decay are switched on once there is data).
--
-- One row per event, with who (user_id), where (place, vendor and the
-- vendor mode that was on at that moment) and when (created_at = when it
-- happened on the device or server; received_at = when it was stored).
--
-- Only kept for travellers with "Usage analytics" switched on
-- (users.usage_analytics): with it off, nothing is written at all, because
-- these rows are about one person rather than anonymous vendor counts.
--
-- kind:
--   impression            a match card or pin shown, with match_percent
--   open_vendor           place drawer opened (from place_events profile_view)
--   save                  place saved
--   directions_tap        directions tapped (from place_events directions)
--   reservation           a booking made
--   qr_redeem             a deal QR code redeemed by the vendor
--   chip_change           occasion chip changed (data: from, to)
--   override_set          a Just-now override set (data: source, fields...)
--   override_removed      a Just-now override removed (data: key or reason)
--   something_else_query  typed or spoken "Something else" (data: text, parsed)
--   feedback_submitted    the post-visit card answered (data: vibe, rating...)
--   prompt_shown / prompt_accepted / prompt_dismissed
--                         a prompt (data: prompt = post_visit_feedback,
--                         override_suggestion, ...)
CREATE TABLE IF NOT EXISTS engine_events (
    id            BIGSERIAL PRIMARY KEY,
    user_id       TEXT NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    kind          TEXT NOT NULL CHECK (kind IN (
                      'impression', 'open_vendor', 'save', 'directions_tap',
                      'reservation', 'qr_redeem', 'chip_change', 'override_set',
                      'override_removed', 'something_else_query', 'feedback_submitted',
                      'prompt_shown', 'prompt_accepted', 'prompt_dismissed')),
    place_id      TEXT NOT NULL DEFAULT '',
    vendor_id     TEXT REFERENCES vendors (id) ON DELETE SET NULL,
    mode_id       TEXT,
    match_percent SMALLINT CHECK (match_percent BETWEEN 0 AND 100),
    data          JSONB NOT NULL DEFAULT '{}'::jsonb,
    created_at    TIMESTAMPTZ NOT NULL DEFAULT now(),
    received_at   TIMESTAMPTZ NOT NULL DEFAULT now()
);

-- A traveller's history (learning, and deleting with the account).
CREATE INDEX IF NOT EXISTS engine_events_user_time_idx
    ON engine_events (user_id, created_at DESC);
-- Per vendor reports.
CREATE INDEX IF NOT EXISTS engine_events_vendor_time_idx
    ON engine_events (vendor_id, created_at) WHERE vendor_id IS NOT NULL;
-- Data retention prunes by age (RETENTION_ENGINE_EVENTS_DAYS).
CREATE INDEX IF NOT EXISTS engine_events_created_idx
    ON engine_events (created_at);
