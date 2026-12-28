-- Gets the load-test vendors ready for scripts/loadtest/payments-qr.js:
-- opening hours (bookings need them), a loyalty card, and deals that are
-- on all day. Test copy only; it touches only the lt_ rows seed-scale.sql
-- made.
\set ON_ERROR_STOP on
UPDATE vendors
   SET profile = coalesce(profile, '{}'::jsonb) || jsonb_build_object('hours',
       (SELECT jsonb_object_agg(d, jsonb_build_object('open', '00:00', 'close', '00:00'))
          FROM unnest(array['monday','tuesday','wednesday','thursday','friday','saturday','sunday']) d))
 WHERE id LIKE 'lt\_v\_%';

INSERT INTO loyalty_programs (vendor_id, stamps_needed, reward, active, updated_at)
SELECT v.id, 5, 'Free coffee', true, now()
  FROM vendors v
 WHERE v.id LIKE 'lt\_v\_%' AND v.status = 'approved'
   AND NOT EXISTS (SELECT 1 FROM loyalty_programs l WHERE l.vendor_id = v.id);

-- Deals run all day, every day, with the seeded coupon limits kept, so the
-- test can check a limit holds when many travellers claim at once.
UPDATE offers SET start_at = '', end_at = '', starts_at = NULL, ends_at = NULL,
       daily_start = '', daily_end = '', status = 'live', taken_down_at = NULL
 WHERE id LIKE 'lt\_o\_%';
