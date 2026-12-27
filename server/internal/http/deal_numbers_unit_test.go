package httpapi

import (
	"slices"
	"testing"
	"time"

	"github.com/spotto/server/internal/domain"
)

func TestDealScanAlert(t *testing.T) {
	a := dealScanAlert{RatePercent: 30, MinClaims: 10}
	for _, c := range []struct {
		n    domain.DealNumbers
		want bool
	}{
		{domain.DealNumbers{Claimed: 10, StaffScanned: 2}, true},
		{domain.DealNumbers{Claimed: 10, StaffScanned: 3}, false},      // exactly 30%
		{domain.DealNumbers{Claimed: 9, StaffScanned: 0}, false},       // too few claims
		{domain.DealNumbers{Claimed: 20, CustomerConfirmed: 20}, true}, // customers' word isn't a scan
		{domain.DealNumbers{}, false},
	} {
		if got := a.flagged(c.n); got != c.want {
			t.Errorf("flagged(%+v) = %v, want %v", c.n, got, c.want)
		}
	}
	if r := (domain.DealNumbers{Claimed: 3, StaffScanned: 2}).ScanRate(); r == nil || *r != 66 {
		t.Errorf("rate = %v", r)
	}
	if (domain.DealNumbers{}).ScanRate() != nil {
		t.Error("rate with no claims should be nil")
	}
}

func TestDealMonths(t *testing.T) {
	now := time.Date(2027, 1, 1, 0, 30, 0, 0, domain.ColomboTZ) // just into January in Sri Lanka
	months, from, to := dealMonths(now, 3)
	if !slices.Equal(months, []string{"2026-11", "2026-12", "2027-01"}) {
		t.Errorf("months = %v", months)
	}
	if !from.Equal(time.Date(2026, 11, 1, 0, 0, 0, 0, domain.ColomboTZ)) || !to.Equal(time.Date(2027, 2, 1, 0, 0, 0, 0, domain.ColomboTZ)) {
		t.Errorf("range %v - %v", from, to)
	}
}

// Every deal gets every month (zeros where nothing happened); totals add
// each number on its own.
func TestVendorDealNumbersFrom(t *testing.T) {
	months := []string{"2026-11", "2026-12"}
	res := vendorDealNumbersFrom(months, []domain.DealMonthNumbers{
		{VendorID: "v", OfferID: "b", OfferTitle: "Beta", Month: "2026-12", DealNumbers: domain.DealNumbers{Claimed: 4, CustomerConfirmed: 1, StaffScanned: 2}},
		{VendorID: "v", OfferID: "a", OfferTitle: "alpha", Month: "2026-11", DealNumbers: domain.DealNumbers{Claimed: 1}},
		{VendorID: "v", OfferID: "a", OfferTitle: "alpha", Month: "2026-12", DealNumbers: domain.DealNumbers{Claimed: 2, StaffScanned: 2}},
		{VendorID: "v", OfferID: "a", OfferTitle: "alpha", Month: "2026-10", DealNumbers: domain.DealNumbers{Claimed: 9}}, // outside
	})
	if len(res.Deals) != 2 || res.Deals[0].OfferID != "a" || len(res.Deals[1].Months) != 2 || res.Deals[1].Months[0].Claimed != 0 {
		t.Fatalf("deals = %+v", res.Deals)
	}
	if tot := res.Totals[1].DealNumbers; tot != (domain.DealNumbers{Claimed: 6, CustomerConfirmed: 1, StaffScanned: 4}) {
		t.Errorf("December totals = %+v", tot)
	}
	if res.Totals[0].Claimed != 1 {
		t.Errorf("November totals = %+v", res.Totals[0])
	}
}
