package domain

// Deals 5/8: three numbers for each deal and each month, kept apart and
// never added together:
//
//   - Claimed: coupons claimed. A claim alone is not a visit.
//   - CustomerConfirmed: coupons whose customer answered "Did you use this
//     deal?" yes (Deals 4/8). The customer's word, not a visit we saw.
//   - StaffScanned: coupons the vendor's staff scanned at the counter
//     (Deals 3/8). The only number that counts as a visit.
//
// All three are counted by the month the coupon was claimed (Sri Lanka
// time): a coupon expires at the end of its deal's hours on the day it's
// claimed, so that is the month of the visit, and the two visit numbers
// can never be more than the claims they come from.

// DealNumbers is one deal's (or vendor's) numbers for one month.
type DealNumbers struct {
	Claimed           int `json:"claimed"`
	CustomerConfirmed int `json:"customerConfirmed"`
	StaffScanned      int `json:"staffScanned"`
}

// Add adds o field by field (for totals across deals; the three numbers
// themselves are never summed together).
func (n DealNumbers) Add(o DealNumbers) DealNumbers {
	return DealNumbers{Claimed: n.Claimed + o.Claimed, CustomerConfirmed: n.CustomerConfirmed + o.CustomerConfirmed,
		StaffScanned: n.StaffScanned + o.StaffScanned}
}

// ScanRate is StaffScanned as a percent of Claimed, rounded down; nil with
// no claims.
func (n DealNumbers) ScanRate() *int {
	if n.Claimed <= 0 {
		return nil
	}
	r := n.StaffScanned * 100 / n.Claimed
	return &r
}

// DealMonthNumbers is one deal's numbers in one month ("2026-12").
type DealMonthNumbers struct {
	VendorID   string `json:"vendorId"`
	OfferID    string `json:"offerId"`
	OfferTitle string `json:"offerTitle"`
	Month      string `json:"month"`
	DealNumbers
}
