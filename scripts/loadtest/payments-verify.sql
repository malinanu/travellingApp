-- Checks the database after scripts/loadtest/payments-qr.js. Every "must
-- be 0" line should read 0. Pass the run's start time:
--   psql "$DATABASE_URL" -v since="'2026-12-28 15:40:00+00'" -f scripts/loadtest/payments-verify.sql
\pset footer off
\pset tuples_only on
SELECT 'Vendor plans paid: ' || count(DISTINCT vendor_id) || ' vendors, ' || count(*) || ' orders'
  FROM payment_orders WHERE kind = 'vendor_subscription' AND status = 'paid' AND created_at >= :since;
SELECT 'Must be 0, a paid vendor whose plan is not active: ' || count(*)
  FROM (SELECT DISTINCT vendor_id FROM payment_orders WHERE kind = 'vendor_subscription' AND status = 'paid' AND created_at >= :since) o
  LEFT JOIN vendor_subscriptions s ON s.vendor_id = o.vendor_id
 WHERE s.status IS DISTINCT FROM 'active';
SELECT 'Must be 0, a payment written to the ledger twice: ' || count(*)
  FROM (SELECT provider_payment_id, status_code FROM payment_transactions
         WHERE created_at >= :since AND provider_payment_id IS NOT NULL
         GROUP BY 1, 2 HAVING count(*) > 1) d;
SELECT 'Must be 0, an order activated more than once: ' || count(*)
  FROM (SELECT payload->'data'->>'orderId' FROM outbox_events
         WHERE payload->>'type' = 'subscription.activated' AND created_at >= :since
         GROUP BY 1 HAVING count(*) > 1) d;
SELECT 'Must be 0, a booking confirmed more than once: ' || count(*)
  FROM (SELECT event_key FROM outbox_events
         WHERE payload->>'type' = 'booking.confirmed' AND created_at >= :since
         GROUP BY 1 HAVING count(*) > 1) d;
SELECT 'Must be 0, a vendor who paid two months at once but got fewer than 2 months: ' || count(*)
  FROM (SELECT vendor_id, min(created_at) AS first FROM payment_orders
         WHERE kind = 'vendor_subscription' AND status = 'paid' AND created_at >= :since
         GROUP BY 1 HAVING count(*) = 2) o
  JOIN vendor_subscriptions s USING (vendor_id)
 WHERE s.current_period_end < o.first + interval '2 months' - interval '1 day';
SELECT 'Boosts paid: ' || count(*) FROM vendor_boosts WHERE source = 'paid' AND status = 'active' AND created_at >= :since;
SELECT 'Must be 0, paid boosts of one vendor running at the same time: ' || count(*)
  FROM vendor_boosts a JOIN vendor_boosts b
    ON a.vendor_id = b.vendor_id AND a.id < b.id AND a.starts_at < b.ends_at AND b.starts_at < a.ends_at
 WHERE a.status = 'active' AND b.status = 'active' AND b.created_at >= :since;
SELECT 'Bookings: ' || count(*) FILTER (WHERE status = 'confirmed') || ' confirmed, '
       || count(*) FILTER (WHERE status = 'awaiting_payment') || ' awaiting payment'
  FROM bookings WHERE created_at >= :since;
SELECT 'Must be 0, a slot booked past its capacity: ' || count(*)
  FROM (SELECT b.service_id, b.start_at, count(*) AS n, max(s.capacity) AS cap
          FROM bookings b JOIN bookable_services s ON s.id = b.service_id
         WHERE b.created_at >= :since AND b.status IN ('confirmed', 'awaiting_payment')
         GROUP BY 1, 2) x
 WHERE n > cap;
SELECT 'Bookings paid twice at once: ' || count(*) || ', each refunded once: '
       || count(*) FILTER (WHERE refunds = 1)
  FROM (SELECT b.id, (SELECT count(*) FROM refunds r WHERE r.booking_id = b.id AND r.reason = 'duplicate payment') AS refunds
          FROM bookings b
         WHERE b.created_at >= :since
           AND (SELECT count(*) FROM payments p WHERE p.booking_id = b.id AND p.status = 'succeeded') > 1) x;
SELECT 'Must be 0, a booking charged twice and not refunded: ' || count(*)
  FROM bookings b
 WHERE b.created_at >= :since
   AND (SELECT count(*) FROM payments p WHERE p.booking_id = b.id AND p.status = 'succeeded')
       > 1 + (SELECT count(*) FROM refunds r WHERE r.booking_id = b.id AND r.reason = 'duplicate payment');
SELECT 'Coupons: ' || count(*) || ' claimed, ' || count(*) FILTER (WHERE status = 'redeemed') || ' redeemed'
  FROM claims WHERE claimed_at >= :since;
SELECT 'Must be 0, a deal with more coupons than its limit: ' || count(*)
  FROM offers o
 WHERE o.id LIKE 'lt\_o\_%' AND o.lim > 0 AND o.limit_per = 'total'
   AND (SELECT count(*) FROM claims c WHERE c.offer_id = o.id AND c.claimed_at >= :since) > 0
   AND (SELECT count(*) FROM claims c WHERE c.offer_id = o.id) > o.lim;
SELECT 'Loyalty QR codes issued: ' || count(*) || ', used: ' || count(used_at)
  FROM loyalty_qr_tokens WHERE created_at >= :since;
