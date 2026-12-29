package postgres

import (
	"context"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/spotto/server/internal/domain"
)

// A vendor who pays two checkouts for the same plan at once (two tabs, or
// a double tap) keeps both months, ends with one live recurring plan, and
// PayHere's repeated notifications for a payment are applied once.
func TestSubscriptionPaidTwiceAtOnce(t *testing.T) {
	s := testStore(t)
	ctx := context.Background()
	v := promoVendor(t, s)
	user := v + "_owner"
	if _, err := s.Pool.Exec(ctx, `INSERT INTO users (id, email, name, password_hash, role, vendor_id) VALUES ($1, $1 || '@example.invalid', 'O', '', 'vendor', $2)`, user, v); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		c := context.Background()
		_, _ = s.Pool.Exec(c, `DELETE FROM payment_transactions WHERE vendor_id=$1`, v)
		_, _ = s.Pool.Exec(c, `DELETE FROM vendor_subscriptions WHERE vendor_id=$1`, v)
		_, _ = s.Pool.Exec(c, `DELETE FROM payment_orders WHERE vendor_id=$1`, v)
		_, _ = s.Pool.Exec(c, `DELETE FROM users WHERE id=$1`, user)
	})
	evs := make([]BillingPaymentEvent, 2)
	for i := range 2 {
		o := domain.PaymentOrder{OrderID: fmt.Sprintf("%s_o%d", v, i), Kind: domain.OrderVendorSubscription, VendorID: &v,
			UserID: &user, PackageSlug: "growth", Interval: domain.IntervalMonthly, AmountCents: 500000, Currency: "LKR"}
		if err := s.CreatePaymentOrder(ctx, o); err != nil {
			t.Fatal(err)
		}
		o.Status = "pending"
		evs[i] = BillingPaymentEvent{Order: o, ProviderPaymentID: fmt.Sprintf("%s_p%d", v, i),
			SubscriptionID: fmt.Sprintf("%s_s%d", v, i), StatusCode: 2, AmountCents: 500000, Currency: "LKR"}
	}
	now := time.Now()
	// Each payment's notification arrives three times, all at once.
	var wg sync.WaitGroup
	var mu sync.Mutex
	var errs []error
	activated, dup, cancels := 0, 0, 0
	for i := range 6 {
		wg.Add(1)
		go func(ev BillingPaymentEvent) {
			defer wg.Done()
			out, err := s.ApplySubscriptionPayment(ctx, ev, now)
			mu.Lock()
			defer mu.Unlock()
			if err != nil {
				errs = append(errs, err)
				return
			}
			if out.Activated {
				activated++
			}
			if out.Duplicate {
				dup++
			}
			if out.CancelSubscriptionID != "" {
				cancels++
			}
		}(evs[i%2])
	}
	wg.Wait()
	if len(errs) > 0 {
		t.Fatal(errs[0])
	}
	if activated != 2 || dup != 4 || cancels != 1 {
		t.Fatalf("activated=%d duplicates=%d cancels=%d, want 2, 4 and 1", activated, dup, cancels)
	}
	var rows int
	if err := s.Pool.QueryRow(ctx, `SELECT count(*) FROM payment_transactions WHERE vendor_id=$1`, v).Scan(&rows); err != nil || rows != 2 {
		t.Fatalf("ledger rows = %d (%v), want 2", rows, err)
	}
	sub, err := s.VendorSubscription(ctx, v)
	if err != nil {
		t.Fatal(err)
	}
	want := domain.AddInterval(domain.AddInterval(now, domain.IntervalMonthly), domain.IntervalMonthly)
	if sub.Status != domain.SubActive || sub.CurrentPeriodEnd == nil || sub.CurrentPeriodEnd.Sub(want).Abs() > time.Minute {
		t.Fatalf("plan: status %s, ends %v, want active until %v (both months kept)", sub.Status, sub.CurrentPeriodEnd, want)
	}
}
