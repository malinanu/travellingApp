package payments

import (
	"context"
	"errors"
	"time"
)

// LookupStatus is what a gateway's own records say about one checkout,
// as the payment reconciliation reads them. A lookup only reads: it never
// captures, charges or refunds.
type LookupStatus string

const (
	// LookupPaid: the money was taken.
	LookupPaid LookupStatus = "paid"
	// LookupNotPaid: no payment was taken (never started, abandoned,
	// expired, cancelled or failed).
	LookupNotPaid LookupStatus = "not_paid"
	// LookupApproved: the buyer approved but the money was never captured.
	LookupApproved LookupStatus = "approved"
	// LookupPending: the gateway still reports the payment as in progress.
	LookupPending LookupStatus = "pending"
	// LookupRefunded: taken, then given back (in full or in part).
	LookupRefunded LookupStatus = "refunded"
	// LookupChargeback: taken, then pulled back by the bank or PayPal.
	LookupChargeback LookupStatus = "chargeback"
	// LookupUnknown: a status this code doesn't know; a person must look.
	LookupUnknown LookupStatus = "unknown"
)

// LookupPayment is one payment the gateway holds for a checkout. A
// recurring plan's checkout holds one per renewal.
type LookupPayment struct {
	GatewayPaymentID string
	Status           LookupStatus
	// RawStatus is the gateway's own word for it ("RECEIVED", "COMPLETED").
	RawStatus   string
	AmountMinor int64
	Currency    string
	At          time.Time
}

// LookupResult is the gateway's view of one checkout.
type LookupResult struct {
	// Status sums the checkout up: LookupPaid when any payment was taken
	// and kept, else the most telling of the rest.
	Status    LookupStatus
	RawStatus string
	Payments  []LookupPayment
}

// Paid returns the first payment the gateway reports as taken and kept.
func (r LookupResult) Paid() (LookupPayment, bool) {
	for _, p := range r.Payments {
		if p.Status == LookupPaid {
			return p, true
		}
	}
	return LookupPayment{}, false
}

// StatusLooker is a gateway that can report a checkout's state on demand.
// ref is whatever that gateway looks checkouts up by: Spotto's order id
// for PayHere, PayPal's own order id for PayPal.
type StatusLooker interface {
	LookupOrder(ctx context.Context, ref string) (LookupResult, error)
}

// ErrLookupUnavailable means the gateway's lookup API can't be used right
// now: its credentials aren't set, or the gateway refused them.
var ErrLookupUnavailable = errors.New("gateway status lookup unavailable")
