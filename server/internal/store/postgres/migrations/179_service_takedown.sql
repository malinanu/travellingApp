-- Admin oversight of bookable services (experiences, events, tables...).
--
-- An admin can take a service down: it stops being bookable or listed at
-- once, whatever the vendor does, until an admin reinstates it.
-- taken_down_at set = taken down. active is forced false while it is set
-- (see UpsertBookableService), and active_before_takedown remembers
-- whether the vendor had it switched on, so a reinstate puts it back the
-- way the vendor left it.
ALTER TABLE bookable_services
    ADD COLUMN IF NOT EXISTS taken_down_at TIMESTAMPTZ,
    ADD COLUMN IF NOT EXISTS takedown_reason TEXT NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS taken_down_by TEXT NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS active_before_takedown BOOLEAN;

CREATE INDEX IF NOT EXISTS bookable_services_taken_down_idx
    ON bookable_services (taken_down_at DESC) WHERE taken_down_at IS NOT NULL;
