package domain

import "time"

// Billing intervals for vendor packages.
const (
	IntervalMonthly = "monthly"
	IntervalYearly  = "yearly"
)

// Vendor subscription statuses (vendor_subscriptions.status).
const (
	SubPending   = "pending"   // checkout started, nothing paid yet
	SubActive    = "active"    // paid up to CurrentPeriodEnd
	SubPastDue   = "past_due"  // a renewal failed; in the grace period
	SubCancelled = "cancelled" // won't renew; active until CurrentPeriodEnd
	SubExpired   = "expired"   // ended; vendor is on the free package
)

// Payment order kinds (payment_orders.kind).
const (
	OrderVendorSubscription = "vendor_subscription"
	OrderCardPreapproval    = "card_preapproval"
)

// BillingGracePeriod is how long a vendor keeps a paid plan after a failed
// renewal before being moved to the free package.
const BillingGracePeriod = 7 * 24 * time.Hour

// VendorSubscription is a vendor's paid plan. A vendor with no row is on
// the free package.
type VendorSubscription struct {
	VendorID              string     `json:"vendorId"`
	PackageSlug           string     `json:"packageSlug"`
	Interval              string     `json:"interval"`
	Status                string     `json:"status"`
	Amount                int        `json:"amount"` // whole rupees per interval
	Currency              string     `json:"currency"`
	Provider              string     `json:"provider"` // payhere | manual
	PayHereSubscriptionID *string    `json:"-"`
	CurrentPeriodEnd      *time.Time `json:"currentPeriodEnd,omitempty"`
	CancelAtPeriodEnd     bool       `json:"cancelAtPeriodEnd"`
	LastPaymentFailedAt   *time.Time `json:"lastPaymentFailedAt,omitempty"`
	CreatedAt             time.Time  `json:"createdAt"`
	UpdatedAt             time.Time  `json:"updatedAt"`
}

// MonthlyAmount is the plan's monthly-equivalent price, for MRR.
func (s VendorSubscription) MonthlyAmount() int {
	if s.Interval == IntervalYearly {
		return s.Amount / 12
	}
	return s.Amount
}

// AddInterval moves t forward by one billing interval.
func AddInterval(t time.Time, interval string) time.Time {
	if interval == IntervalYearly {
		return t.AddDate(1, 0, 0)
	}
	return t.AddDate(0, 1, 0)
}

// PaymentOrder is one checkout or card-saving attempt, matched to PayHere's
// notify callback by OrderID.
type PaymentOrder struct {
	OrderID     string    `json:"orderId"`
	Kind        string    `json:"kind"`
	VendorID    *string   `json:"vendorId,omitempty"`
	UserID      *string   `json:"userId,omitempty"`
	PackageSlug string    `json:"packageSlug,omitempty"`
	Interval    string    `json:"interval,omitempty"`
	AmountCents int64     `json:"amountCents"`
	Currency    string    `json:"currency"`
	Status      string    `json:"status"` // pending, paid, failed, cancelled
	CreatedAt   time.Time `json:"createdAt"`
}
