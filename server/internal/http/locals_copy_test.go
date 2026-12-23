package httpapi

import (
	"strings"
	"testing"
	"time"

	"github.com/spotto/server/internal/domain"
)

// Launch is for locals in everyday life (scope 3A.1), so the emails and
// tips that tell a business who sees it say "people" or "guests", never
// "travellers".
func TestVendorCopySpeaksToLocals(t *testing.T) {
	v := domain.Vendor{ID: "v_1", Name: "Cafe Kottu"}
	b := domain.Booking{StartAt: time.Date(2026, 12, 24, 13, 0, 0, 0, time.UTC), PartySize: 2, Code: "AB12"}
	o := domain.Offer{Title: "Free iced coffee"}
	week := time.Date(2026, 12, 14, 0, 0, 0, 0, time.UTC)

	texts := map[string]string{
		"new booking":    vendorNewBookingEmailHTML(b, "Lunch table", "", "https://v.example/bookings"),
		"booking cancel": vendorBookingCancelledEmailHTML(b, "Lunch table", "https://v.example/bookings"),
		"offer takedown": offerTakenDownEmailHTML(o, "", "https://v.example/offers"),
		"weekly report":  vendorReportEmailHTML(v, weeklyReport{WeekStart: week}, "https://v.example/reports"),
		"tip no views":   weeklyReport{}.tip(),
		"tip default":    weeklyReport{LiveOffers: 1}.tip(),
	}
	for _, c := range []struct{ prev, next domain.VendorStatus }{
		{domain.VendorPending, domain.VendorApproved},
		{domain.VendorSuspended, domain.VendorApproved},
		{domain.VendorApproved, domain.VendorSuspended},
	} {
		e, ok := vendorStatusEmail(v, c.prev, c.next, "", "https://v.example")
		if !ok {
			t.Fatalf("%s → %s: no email", c.prev, c.next)
		}
		texts[string(c.prev)+"→"+string(c.next)] = e.Subject + " " + e.HTML
	}
	for name, s := range texts {
		if strings.Contains(strings.ToLower(s), "traveller") {
			t.Errorf("%s still says traveller: %q", name, s)
		}
	}
	if !strings.Contains(texts["new booking"], "A guest just booked Lunch table") {
		t.Errorf("new booking email should say a guest booked: %q", texts["new booking"])
	}
}
