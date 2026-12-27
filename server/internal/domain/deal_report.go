package domain

// Deals 7/8: the monthly deals report. Totals only, never a customer by
// name, and every breakdown that could point at one person is suppressed
// below a minimum count (SuppressCounts).

// DealReport is one vendor's deals for one month.
type DealReport struct {
	VendorID string `json:"vendorId"`
	// Month is "2026-12".
	Month string `json:"month"`
	// MinCount is the suppression minimum used: a breakdown count from 1
	// to MinCount-1 is shown as null ("fewer than MinCount").
	MinCount int `json:"minCount"`
	// Totals are the month's three numbers (DealNumbers: claimed, customer
	// says used, staff scanned), kept apart; Deals the same per deal.
	Totals DealNumbers        `json:"totals"`
	Deals  []DealMonthNumbers `json:"deals"`
	// Hours (0-23) and Weekdays (Monday first) bucket the staff-scanned
	// visits by when the scan happened, Sri Lanka time. nil = suppressed.
	Hours    []*int `json:"hours"`
	Weekdays []*int `json:"weekdays"`
	// NewCustomers had their first scanned visit at the vendor this month;
	// ReturningCustomers had one before. nil = suppressed.
	NewCustomers       *int `json:"newCustomers"`
	ReturningCustomers *int `json:"returningCustomers"`
}

// HasActivity is whether the month had any coupon at all.
func (r DealReport) HasActivity() bool { return r.Totals.Claimed > 0 }

// SuppressCounts hides counts from 1 to min-1 (nil), so a small number
// can't point at one customer. Zero stays (it points at nobody). When the
// group's total is shown elsewhere (totalShown) and exactly one count is
// hidden, it could be worked out by subtraction, so the next smallest
// non-zero count is hidden too.
func SuppressCounts(counts []int, min int, totalShown bool) []*int {
	out := make([]*int, len(counts))
	hidden := 0
	for i, c := range counts {
		if c > 0 && c < min {
			hidden++
			continue
		}
		v := c
		out[i] = &v
	}
	if totalShown && hidden == 1 {
		next := -1
		for i, c := range counts {
			if out[i] != nil && c > 0 && (next < 0 || c < counts[next]) {
				next = i
			}
		}
		if next >= 0 {
			out[next] = nil
		}
	}
	return out
}
