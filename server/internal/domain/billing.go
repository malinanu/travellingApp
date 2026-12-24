package domain

import "time"

// Billing intervals for vendor packages.
const (
	IntervalMonthly  = "monthly"
	IntervalSixMonth = "six_month" // the seasonal package: one charge covers six months
	IntervalYearly   = "yearly"
)

// ValidInterval reports whether interval is a billing interval packages can
// be sold on.
func ValidInterval(interval string) bool {
	switch interval {
	case IntervalMonthly, IntervalSixMonth, IntervalYearly:
		return true
	}
	return false
}

// IntervalMonths is how many months one billing interval covers.
func IntervalMonths(interval string) int {
	switch interval {
	case IntervalYearly:
		return 12
	case IntervalSixMonth:
		return 6
	}
	return 1
}

// IntervalLabel is how emails, invoices and checkout items name the period:
// "monthly", "every 6 months", "yearly".
func IntervalLabel(interval string) string {
	switch interval {
	case IntervalYearly:
		return "yearly"
	case IntervalSixMonth:
		return "every 6 months"
	}
	return "monthly"
}

// IntervalNoun is the period one charge covers: "month", "6 months", "year".
func IntervalNoun(interval string) string {
	switch interval {
	case IntervalYearly:
		return "year"
	case IntervalSixMonth:
		return "6 months"
	}
	return "month"
}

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
	return s.Amount / IntervalMonths(s.Interval)
}

// AddInterval moves t forward by one billing interval.
//
// Six months is calendar months clamped to the end of the target month, so
// a period that starts on 31 August ends on 28 (or 29) February rather than
// spilling into March. Monthly and yearly keep Go's AddDate behaviour, as
// before.
func AddInterval(t time.Time, interval string) time.Time {
	switch interval {
	case IntervalYearly:
		return t.AddDate(1, 0, 0)
	case IntervalSixMonth:
		return addMonthsClamped(t, 6)
	}
	return t.AddDate(0, 1, 0)
}

// addMonthsClamped adds n calendar months to t, keeping the day of month
// unless the target month is shorter, in which case it uses its last day.
func addMonthsClamped(t time.Time, n int) time.Time {
	y, m, d := t.Date()
	firstOfTarget := time.Date(y, m+time.Month(n), 1, 0, 0, 0, 0, t.Location())
	lastDay := firstOfTarget.AddDate(0, 1, -1).Day()
	if d > lastDay {
		d = lastDay
	}
	hh, mm, ss := t.Clock()
	return time.Date(firstOfTarget.Year(), firstOfTarget.Month(), d, hh, mm, ss, t.Nanosecond(), t.Location())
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
