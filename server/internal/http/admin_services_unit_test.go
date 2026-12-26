package httpapi

import (
	"net/http/httptest"
	"testing"
	"time"

	"github.com/spotto/server/internal/domain"
	"github.com/spotto/server/internal/store/postgres"
)

func TestParseAdminServiceFilter(t *testing.T) {
	r := httptest.NewRequest("GET", "/admin/services?vendorId=v1&category=surf&area=Galle&status=taken_down&type=experience&q=whale&minPriceMinor=1000&maxPriceMinor=5000&hasBookings=false&limit=20&offset=40", nil)
	f, msg := parseAdminServiceFilter(r)
	if msg != "" {
		t.Fatalf("unexpected error: %s", msg)
	}
	if f.VendorID != "v1" || f.Category != "surf" || f.Area != "Galle" || f.Status != "taken_down" || f.Type != domain.BookingTypeExperience ||
		f.Query != "whale" || *f.MinPrice != 1000 || *f.MaxPrice != 5000 || f.HasBookings == nil || *f.HasBookings || f.Limit != 20 || f.Offset != 40 {
		t.Errorf("parsed: %+v", f)
	}
	for _, q := range []string{"status=gone", "type=spaceship", "minPriceMinor=-1", "maxPriceMinor=abc"} {
		if _, msg := parseAdminServiceFilter(httptest.NewRequest("GET", "/admin/services?"+q, nil)); msg == "" {
			t.Errorf("%s: want an error", q)
		}
	}
	if f, _ := parseAdminServiceFilter(httptest.NewRequest("GET", "/admin/services", nil)); f.HasBookings != nil || f.MinPrice != nil {
		t.Errorf("empty query should leave filters unset: %+v", f)
	}
}

func TestAdminServiceStatus(t *testing.T) {
	now := time.Now()
	cases := []struct {
		svc  domain.BookableService
		want string
	}{
		{domain.BookableService{Active: true}, postgres.AdminServiceLive},
		{domain.BookableService{}, postgres.AdminServicePaused},
		{domain.BookableService{ArchivedAt: &now}, postgres.AdminServiceArchived},
		{domain.BookableService{TakenDownAt: &now, ArchivedAt: &now}, postgres.AdminServiceTakenDown},
	}
	for _, c := range cases {
		if got := adminServiceStatus(c.svc); got != c.want {
			t.Errorf("%+v: got %s, want %s", c.svc, got, c.want)
		}
	}
}

func TestServiceTakenDownMailDetails(t *testing.T) {
	m := serviceTakenDownMail(liveEmailCopy, "Dawn whale watch", "Unsafe boat", 2, 3, "https://v.example/services")
	labels := map[string]string{}
	for _, d := range m.Details {
		labels[d.Label] = d.Value
	}
	if labels["Listing"] != "Dawn whale watch" || labels["Bookings cancelled and refunded in full"] != "3" || labels["Upcoming bookings that still stand"] != "2" {
		t.Errorf("details: %+v", m.Details)
	}
	if len(m.Intro) == 0 || m.Intro[len(m.Intro)-1] != "Unsafe boat" {
		t.Errorf("intro should end with the admin's note: %v", m.Intro)
	}
	if m := serviceTakenDownMail(liveEmailCopy, "x", "", 0, 0, ""); len(m.Details) != 1 {
		t.Errorf("no booking lines when there are none: %+v", m.Details)
	}
}
