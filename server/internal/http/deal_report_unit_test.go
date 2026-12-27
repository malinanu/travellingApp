package httpapi

import (
	"strings"
	"testing"
	"time"

	"github.com/spotto/server/internal/domain"
)

// A paid plan counts while it's paid for: active or cancelled until the
// period ends, past due through the grace period.
func TestDealReportPaidUntil(t *testing.T) {
	now := time.Date(2026, 12, 2, 9, 0, 0, 0, time.UTC)
	end := func(d time.Duration) *time.Time { e := now.Add(d); return &e }
	for _, c := range []struct {
		sub  domain.VendorSubscription
		want bool
	}{
		{domain.VendorSubscription{Status: domain.SubActive, CurrentPeriodEnd: end(time.Hour)}, true},
		{domain.VendorSubscription{Status: domain.SubActive, CurrentPeriodEnd: end(-time.Hour)}, false},
		{domain.VendorSubscription{Status: domain.SubCancelled, CurrentPeriodEnd: end(24 * time.Hour)}, true},
		{domain.VendorSubscription{Status: domain.SubPastDue, CurrentPeriodEnd: end(-3 * 24 * time.Hour)}, true},
		{domain.VendorSubscription{Status: domain.SubPastDue, CurrentPeriodEnd: end(-8 * 24 * time.Hour)}, false},
		{domain.VendorSubscription{Status: domain.SubPending, CurrentPeriodEnd: end(time.Hour)}, false},
		{domain.VendorSubscription{Status: domain.SubExpired, CurrentPeriodEnd: end(time.Hour)}, false},
		{domain.VendorSubscription{Status: domain.SubActive}, false},
	} {
		if got := paidUntil(c.sub, now); got != c.want {
			t.Errorf("paidUntil(%s, end %v) = %v, want %v", c.sub.Status, c.sub.CurrentPeriodEnd, got, c.want)
		}
	}
}

func TestDealReportLines(t *testing.T) {
	if hourRange(0) != "12am–1am" || hourRange(11) != "11am–12pm" || hourRange(23) != "11pm–12am" || hourRange(18) != "6pm–7pm" {
		t.Errorf("hour ranges: %s %s %s %s", hourRange(0), hourRange(11), hourRange(23), hourRange(18))
	}
	rep := sampleDealReport()
	got := busiest(rep.Hours, hourRange, 3)
	if got != "6pm–7pm (11), 7pm–8pm (8), 12pm–1pm (6)" {
		t.Errorf("busiest hours = %q", got)
	}
	if busiest(make([]*int, 24), hourRange, 3) != "not enough visits to show" {
		t.Error("all suppressed should say so")
	}
	rep.Deals[0].OfferTitle = "=HYPERLINK(1)"
	csv := dealReportCSV(rep)
	if !strings.Contains(csv, `"'=HYPERLINK(1)",27,41,22`) || !strings.Contains(csv, "Tuesday,fewer than 3") {
		t.Errorf("csv:\n%s", csv)
	}
}
