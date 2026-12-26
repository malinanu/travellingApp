package httpapi_test

import (
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/spotto/server/internal/domain"
)

// TestAdminServicesOversight covers the admin Experiences page: listing
// every service with booking counts, the detail, takedown (hidden at once,
// unbooked dates cancelled, bookings kept or cancelled, vendor emailed)
// and reinstate back to the vendor's own on/off choice.
func TestAdminServicesOversight(t *testing.T) {
	f, superTk, adminTk := financeFixture(t)
	adminID := "usr_admin_" + f.suffix
	must(t, f.store.SetAdminPermissions(f.ctx, adminID, []string{"services.view", "services.takedown"}))
	owner := "v_" + f.suffix + "@fixture.test"
	box := newMailbox(t, f.store, owner)
	t.Cleanup(func() {
		f.store.Pool.Exec(f.ctx, `DELETE FROM admin_audit_log WHERE target_type='service' AND metadata->>'vendorId'=$1`, f.vendor.ID)
	})

	// A weekly session with one upcoming booking.
	session := f.service(domain.BookableService{Name: "Spin class", Type: domain.BookingTypeSession, DurationMins: 60, Capacity: 10,
		PartySizeMin: 1, PartySizeMax: 4, PricingMode: domain.PricingFree})
	code, sb := doJSON(t, http.MethodPost, f.url("/bookings"), f.travATk, map[string]any{
		"placeId": f.placeID, "serviceId": session.ID, "startAt": slot(3), "partySize": 1})
	if code != http.StatusCreated {
		t.Fatalf("book session: %d %v", code, sb)
	}
	sessionBookingID := sb["id"].(string)

	// An experience on dated runs: one booked, one not.
	exp := f.service(domain.BookableService{Name: "Dawn whale watch", Type: domain.BookingTypeExperience,
		Scheduling: domain.SchedulingOccurrences, DurationMins: 120, Capacity: 10, CapacityUnit: domain.CapacityGuests,
		PartySizeMin: 1, PartySizeMax: 6, PricingMode: domain.PricingFree, PriceMinor: 250000})
	start := time.Now().Add(96 * time.Hour).Truncate(time.Hour)
	bookedOcc, freeOcc := "occ_b_"+f.suffix, "occ_f_"+f.suffix
	must(t, f.store.CreateOccurrence(f.ctx, domain.ServiceOccurrence{ID: bookedOcc, ServiceID: exp.ID, StartAt: start, EndAt: start.Add(2 * time.Hour)}))
	must(t, f.store.CreateOccurrence(f.ctx, domain.ServiceOccurrence{ID: freeOcc, ServiceID: exp.ID, StartAt: start.Add(48 * time.Hour), EndAt: start.Add(50 * time.Hour)}))
	code, eb := doJSON(t, http.MethodPost, f.url("/bookings"), f.travBTk, map[string]any{
		"serviceId": exp.ID, "occurrenceId": bookedOcc, "partySize": 2})
	if code != http.StatusCreated {
		t.Fatalf("book experience: %d %v", code, eb)
	}
	expBookingID := eb["id"].(string)

	list := func(tk, query string) (int, map[string]any) {
		return doJSON(t, http.MethodGet, f.url("/admin/services?vendorId="+f.vendor.ID+query), tk, nil)
	}
	items := func(out map[string]any) []map[string]any {
		var rows []map[string]any
		for _, it := range out["items"].([]any) {
			rows = append(rows, it.(map[string]any))
		}
		return rows
	}

	// The list: both services, each with its booking counts.
	code, out := list(adminTk, "")
	if code != http.StatusOK {
		t.Fatalf("list: %d %v", code, out)
	}
	rows := items(out)
	if len(rows) != 2 || out["total"].(float64) != 2 {
		t.Fatalf("want 2 services, got %v", out)
	}
	for _, r := range rows {
		if r["bookingsTotal"].(float64) != 1 || r["upcomingBookings"].(float64) != 1 || r["status"] != "live" || r["vendorName"] == "" {
			t.Errorf("row: %v", r)
		}
	}
	if _, out := list(adminTk, "&type=experience"); len(items(out)) != 1 {
		t.Errorf("type filter: %v", out)
	}
	if _, out := list(adminTk, "&hasBookings=false"); len(items(out)) != 0 {
		t.Errorf("hasBookings=false: %v", out)
	}
	if _, out := list(adminTk, "&minPriceMinor=100000"); len(items(out)) != 1 {
		t.Errorf("price filter: %v", out)
	}
	if _, out := list(adminTk, "&q=whale"); len(items(out)) != 1 {
		t.Errorf("search: %v", out)
	}
	if code, _ := list(adminTk, "&status=nope"); code != http.StatusBadRequest {
		t.Errorf("bad status: want 400, got %d", code)
	}

	// The detail shows the dates and the upcoming booking.
	code, det := doJSON(t, http.MethodGet, f.url("/admin/services/"+exp.ID), adminTk, nil)
	if code != http.StatusOK {
		t.Fatalf("detail: %d %v", code, det)
	}
	if occs := det["occurrences"].([]any); len(occs) != 2 || det["upcomingBookings"].(float64) != 1 || det["status"] != "live" {
		t.Errorf("detail: %v", det)
	}

	takedown := func(tk, id string, body any) (int, map[string]any) {
		return doJSON(t, http.MethodPost, f.url("/admin/services/"+id+"/takedown"), tk, body)
	}
	if code, _ := takedown(adminTk, exp.ID, map[string]any{"reason": " "}); code != http.StatusBadRequest {
		t.Errorf("no reason: want 400, got %d", code)
	}
	// Cancelling bookings needs bookings.manage, which this admin lacks.
	if code, _ := takedown(adminTk, exp.ID, map[string]any{"reason": "Unsafe boat", "cancelBookings": true}); code != http.StatusForbidden {
		t.Errorf("cancelBookings without bookings.manage: want 403, got %d", code)
	}

	// Takedown keeping bookings: the unbooked date goes, the booked one stays.
	code, out = takedown(adminTk, exp.ID, map[string]any{"reason": "Photos don't match the boat"})
	if code != http.StatusOK || out["occurrencesCancelled"].(float64) != 1 || out["bookingsKept"].(float64) != 1 || out["bookingsCancelled"].(float64) != 0 {
		t.Fatalf("takedown: %d %v", code, out)
	}
	if code, _ := takedown(adminTk, exp.ID, map[string]any{"reason": "again"}); code != http.StatusConflict {
		t.Errorf("second takedown: want 409, got %d", code)
	}
	occ, err := f.store.OccurrenceByID(f.ctx, freeOcc)
	must(t, err)
	if occ.Status != "cancelled" {
		t.Errorf("unbooked date should be cancelled, is %s", occ.Status)
	}
	if occ, _ := f.store.OccurrenceByID(f.ctx, bookedOcc); occ.Status != "scheduled" {
		t.Errorf("booked date should stay, is %s", occ.Status)
	}
	if b := f.bookingRow(t, expBookingID); b.Status != domain.BookingConfirmed {
		t.Errorf("existing booking should stand, is %s", b.Status)
	}

	// Travellers: gone from the list, and can't book it.
	_, exps := doJSONArray(t, http.MethodGet, f.url("/experiences"), f.travATk)
	for _, l := range exps {
		if l["service"].(map[string]any)["id"] == exp.ID {
			t.Error("a taken-down service must not be listed")
		}
	}
	if code, _ := doJSON(t, http.MethodPost, f.url("/bookings"), f.travATk, map[string]any{
		"serviceId": exp.ID, "occurrenceId": bookedOcc, "partySize": 1}); code == http.StatusCreated {
		t.Error("a taken-down service must not take bookings")
	}

	if got := box.bodies("vendor.service_taken_down", ""); len(got) != 1 || !svcMailHas(got[0], "Photos don't match the boat", "Dawn whale watch", "still stand") {
		t.Errorf("takedown email: %v", got)
	}
	if _, out := list(adminTk, "&status=taken_down"); len(items(out)) != 1 || out["counts"].(map[string]any)["taken_down"].(float64) != 1 {
		t.Errorf("taken_down tab: %v", out)
	}
	code, det = doJSON(t, http.MethodGet, f.url("/admin/services/"+exp.ID), adminTk, nil)
	if code != http.StatusOK || det["status"] != "taken_down" || det["takenDownBy"] == "" {
		t.Errorf("detail after takedown: %v", det)
	}

	// Reinstate: back on, as the vendor last chose.
	code, out = doJSON(t, http.MethodPost, f.url("/admin/services/"+exp.ID+"/reinstate"), adminTk, nil)
	if code != http.StatusOK || out["active"] != true || out["status"] != "live" {
		t.Fatalf("reinstate: %d %v", code, out)
	}
	if code, _ := doJSON(t, http.MethodPost, f.url("/admin/services/"+exp.ID+"/reinstate"), adminTk, nil); code != http.StatusConflict {
		t.Errorf("reinstating a live service: want 409, got %d", code)
	}
	if got := box.bodies("vendor.service_reinstated", ""); len(got) != 1 || !strings.Contains(got[0], "Dawn whale watch") {
		t.Errorf("reinstated email: %v", got)
	}

	// A paused service comes back paused.
	_, err = f.store.Pool.Exec(f.ctx, `UPDATE bookable_services SET active=false WHERE id=$1`, exp.ID)
	must(t, err)
	if code, _ := takedown(adminTk, exp.ID, map[string]any{"reason": "check"}); code != http.StatusOK {
		t.Fatalf("takedown paused: %d", code)
	}
	if _, out := doJSON(t, http.MethodPost, f.url("/admin/services/"+exp.ID+"/reinstate"), adminTk, nil); out["active"] != false || out["status"] != "paused" {
		t.Errorf("paused service should come back paused: %v", out)
	}

	// A super-admin (who holds bookings.manage) cancels the bookings too.
	code, out = takedown(superTk, session.ID, map[string]any{"reason": "Not a real class", "cancelBookings": true})
	if code != http.StatusOK || out["bookingsCancelled"].(float64) != 1 || out["bookingsKept"].(float64) != 0 {
		t.Fatalf("takedown with cancel: %d %v", code, out)
	}
	if b := f.bookingRow(t, sessionBookingID); b.Status != domain.BookingCancelled {
		t.Errorf("booking should be cancelled, is %s", b.Status)
	}
	if got := box.bodies("vendor.service_taken_down", ""); len(got) != 3 || !svcMailHas(got[2], "Not a real class", "cancelled and refunded") {
		t.Errorf("takedown-with-cancel email: %d", len(got))
	}

	// The vendor can edit it but can't switch it back on.
	code, upd := doJSON(t, http.MethodPut, f.url("/vendor/services/"+session.ID), f.vendorTk, map[string]any{
		"name": "Spin class (new bikes)", "type": "session", "durationMins": 60, "capacity": 10,
		"partySizeMin": 1, "partySizeMax": 4, "active": true})
	if code != http.StatusOK || upd["active"] != false || upd["takenDownAt"] == nil || upd["takedownReason"] != "Not a real class" {
		t.Errorf("vendor update while taken down: %d %v", code, upd)
	}
	if svc, _ := f.store.BookableServiceByID(f.ctx, session.ID); svc.Active || svc.Name != "Spin class (new bikes)" {
		t.Errorf("edit should save but stay off: %+v", svc)
	}

	var audited int
	must(t, f.store.Pool.QueryRow(f.ctx, `SELECT count(*) FROM admin_audit_log WHERE target_type='service' AND metadata->>'vendorId'=$1`, f.vendor.ID).Scan(&audited))
	if audited != 5 { // 3 takedowns + 2 reinstates
		t.Errorf("want 5 audit entries, got %d", audited)
	}

	// Without the permission, nothing.
	must(t, f.store.SetAdminPermissions(f.ctx, adminID, []string{}))
	for _, c := range []struct{ method, path string }{
		{http.MethodGet, "/admin/services"},
		{http.MethodGet, "/admin/services/" + exp.ID},
		{http.MethodPost, "/admin/services/" + exp.ID + "/takedown"},
		{http.MethodPost, "/admin/services/" + exp.ID + "/reinstate"},
	} {
		if code, _ := doJSON(t, c.method, f.url(c.path), adminTk, map[string]any{"reason": "x"}); code != http.StatusForbidden {
			t.Errorf("%s %s without permission: want 403, got %d", c.method, c.path, code)
		}
	}
}

// svcMailHas reports whether an email body contains every part.
func svcMailHas(body string, parts ...string) bool {
	for _, p := range parts {
		if !strings.Contains(body, p) {
			return false
		}
	}
	return true
}
