package paypal_test

import (
	"context"
	"testing"

	"github.com/spotto/server/internal/payments"
)

// LookupOrder only reads: it reports an approved order without capturing
// it, a captured one as paid, and an order PayPal doesn't know as unpaid.
func TestLookupOrder(t *testing.T) {
	g, srv := newGateway(t)
	ctx := context.Background()
	s := checkout(t, g, "pay_look", 1533)

	res, err := g.LookupOrder(ctx, s.GatewayRef)
	if err != nil || res.Status != payments.LookupNotPaid {
		t.Fatalf("unapproved order: %+v, %v", res, err)
	}
	srv.Approve(s.GatewayRef)
	res, err = g.LookupOrder(ctx, s.GatewayRef)
	if err != nil || res.Status != payments.LookupApproved {
		t.Fatalf("approved order: %+v, %v", res, err)
	}
	if srv.CaptureCalls != 0 {
		t.Fatalf("a lookup must never capture, got %d capture calls", srv.CaptureCalls)
	}
	ev, err := g.Capture(ctx, s.GatewayRef)
	if err != nil {
		t.Fatal(err)
	}
	res, err = g.LookupOrder(ctx, s.GatewayRef)
	p, ok := res.Paid()
	if err != nil || res.Status != payments.LookupPaid || !ok || p.GatewayPaymentID != ev.GatewayPaymentID ||
		p.AmountMinor != 1533 || p.Currency != "USD" || p.RawStatus != "COMPLETED" {
		t.Fatalf("captured order: %+v, %v", res, err)
	}
	res, err = g.LookupOrder(ctx, "NOSUCHORDER")
	if err != nil || res.Status != payments.LookupNotPaid {
		t.Fatalf("unknown order: %+v, %v", res, err)
	}
	if _, err := g.LookupOrder(ctx, "../x"); err == nil {
		t.Fatal("a ref with a path in it must be refused")
	}
}
