-- Six-month seasonal package (scope 14.2): vendors can pay once for six
-- months, renewed by PayHere every "6 Month". Prices live in the
-- vendor_packages platform setting (sixMonthPrice, 0 = not offered), so
-- only the interval check on vendor_subscriptions needs to change.
-- payment_orders.billing_interval has no check.
ALTER TABLE vendor_subscriptions DROP CONSTRAINT IF EXISTS vendor_subscriptions_billing_interval_check;
ALTER TABLE vendor_subscriptions ADD CONSTRAINT vendor_subscriptions_billing_interval_check
    CHECK (billing_interval IN ('monthly','six_month','yearly'));
