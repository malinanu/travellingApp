-- Vendor "People passing by" (internal/passersby).
--
-- 'pass': a traveller with "Learn my taste" on came near one of the places
-- their phone watches (a nearby-alert geofence) and left within a few
-- minutes. Like 'dwell' (migration 216) it holds no position, trail or
-- time of arrival: only the place. Both are kept only with "Learn my
-- taste" on, deleted when it's turned off or reset, and expire under the
-- dwell_events retention policy (RETENTION_DWELL_EVENTS_DAYS).
--
-- Vendors and admins only ever see counts of different travellers, and
-- only when at least the admin's minimum (passers_by.minPeople, never
-- under 5) are behind a number.

ALTER TABLE engine_events DROP CONSTRAINT IF EXISTS engine_events_kind_check;
ALTER TABLE engine_events ADD CONSTRAINT engine_events_kind_check CHECK (kind IN (
    'impression', 'open_vendor', 'save', 'directions_tap',
    'reservation', 'qr_redeem', 'chip_change', 'override_set',
    'override_removed', 'something_else_query', 'feedback_submitted',
    'prompt_shown', 'prompt_accepted', 'prompt_dismissed', 'dwell', 'pass'));

-- Retention and the reset delete stays by kind and age.
CREATE INDEX IF NOT EXISTS engine_events_stays_created_idx
    ON engine_events (created_at) WHERE kind IN ('dwell', 'pass');
-- The weekly counts read one vendor's stays for a week.
CREATE INDEX IF NOT EXISTS engine_events_vendor_stays_idx
    ON engine_events (vendor_id, created_at) WHERE kind IN ('dwell', 'pass') AND vendor_id IS NOT NULL;
