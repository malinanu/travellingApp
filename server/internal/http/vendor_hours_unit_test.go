package httpapi

import (
	"encoding/json"
	"testing"
	"time"
)

// Pure (no DB) coverage of the open-now / booking-hours rules, including
// windows that cross midnight. Instants are fixed so these never depend on
// the wall clock.

// 2026-12-07 is a Monday; 2026-12-06 Sunday; 2026-12-08 Tuesday.
func slt(day, hour, min int) time.Time {
	return time.Date(2026, time.December, day, hour, min, 0, 0, sriLankaLocation)
}

func mustProfile(t *testing.T, raw string) vendorProfileDoc {
	t.Helper()
	var p vendorProfileDoc
	if err := json.Unmarshal([]byte(raw), &p); err != nil {
		t.Fatalf("unmarshal profile: %v", err)
	}
	return p
}

func TestOpenWindowFixtureWeekdays(t *testing.T) {
	if slt(7, 12, 0).Weekday() != time.Monday {
		t.Fatalf("fixture assumption broken: 2026-12-07 is %s", slt(7, 12, 0).Weekday())
	}
}

func TestTodayHoursAndOpenNow(t *testing.T) {
	sameDay := mustProfile(t, `{"hours":{"monday":{"open":"09:00","close":"17:00"}}}`)
	// Monday overnight; Sunday and Tuesday explicitly closed.
	overnight := mustProfile(t, `{"hours":{
		"sunday":{"closed":true},
		"monday":{"open":"22:00","close":"02:00"},
		"tuesday":{"closed":true}}}`)
	// Legacy single pair expands to every day: the exact CI failure window.
	legacy := mustProfile(t, `{"hours":{"open":"22:59","close":"00:59"}}`)
	allDay := mustProfile(t, `{"hours":{"monday":{"open":"00:00","close":"00:00"}}}`)
	holidayMon := mustProfile(t, `{"hours":{"monday":{"open":"22:00","close":"02:00"},"tuesday":{"open":"22:00","close":"02:00"}},
		"holidayOverrides":[{"date":"2026-12-07","name":"Poya","closed":true}]}`)
	holidayTue := mustProfile(t, `{"hours":{"monday":{"open":"22:00","close":"02:00"},"tuesday":{"open":"22:00","close":"02:00"}},
		"holidayOverrides":[{"date":"2026-12-08","name":"Poya","closed":true}]}`)

	cases := []struct {
		name      string
		profile   vendorProfileDoc
		at        time.Time
		wantHours string
		wantOpen  bool
	}{
		{"same-day before open", sameDay, slt(7, 8, 59), "9:00 AM – 5:00 PM", false},
		{"same-day at open", sameDay, slt(7, 9, 0), "9:00 AM – 5:00 PM", true},
		{"same-day last minute", sameDay, slt(7, 16, 59), "9:00 AM – 5:00 PM", true},
		{"same-day close is exclusive", sameDay, slt(7, 17, 0), "9:00 AM – 5:00 PM", false},

		{"overnight evening of its own day", overnight, slt(7, 23, 30), "10:00 PM – 2:00 AM", true},
		{"overnight spill into closed next day", overnight, slt(8, 1, 0), "10:00 PM – 2:00 AM", true},
		{"overnight spill ends at close", overnight, slt(8, 2, 0), "Closed today", false},
		{"no phantom spill from closed previous day", overnight, slt(7, 1, 0), "10:00 PM – 2:00 AM", false},

		{"CI case: 18:29 UTC is 23:59 Colombo", legacy, time.Date(2026, time.December, 7, 18, 29, 0, 0, time.UTC), "10:59 PM – 12:59 AM", true},
		{"legacy spill after midnight", legacy, slt(8, 0, 30), "10:59 PM – 12:59 AM", true},
		{"legacy closed after spill", legacy, slt(8, 1, 0), "10:59 PM – 12:59 AM", false},

		{"00:00-00:00 is open all day (start)", allDay, slt(7, 0, 0), "12:00 AM – 12:00 AM", true},
		{"00:00-00:00 is open all day (end)", allDay, slt(7, 23, 59), "12:00 AM – 12:00 AM", true},

		{"holiday closes its own evening", holidayMon, slt(7, 23, 30), "Closed today — Poya", false},
		{"holiday cancels its spill into next day", holidayMon, slt(8, 1, 0), "10:00 PM – 2:00 AM", false},
		{"holiday on spill day closes it", holidayTue, slt(8, 1, 0), "Closed today — Poya", false},
		{"unscheduled day", sameDay, slt(8, 12, 0), "", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			hours, open := todayHoursAndOpenNow(tc.profile, tc.at)
			if hours != tc.wantHours || open != tc.wantOpen {
				t.Errorf("at %s: got (%q, %v), want (%q, %v)", tc.at.In(sriLankaLocation).Format("Mon 15:04"), hours, open, tc.wantHours, tc.wantOpen)
			}
		})
	}
}

func TestCheckVendorOpen(t *testing.T) {
	overnight := mustProfile(t, `{"hours":{
		"sunday":{"closed":true},
		"monday":{"open":"22:00","close":"02:00"}},
		"holidayOverrides":[{"date":"2026-12-09","name":"Poya","closed":true}]}`)

	cases := []struct {
		name string
		at   time.Time
		want string // "" means allowed
	}{
		{"evening of the overnight day", slt(7, 23, 0), ""},
		{"spill into unscheduled next day", slt(8, 1, 0), ""},
		{"after the spill on an unscheduled day", slt(8, 3, 0), "The business is closed that day. Please pick another day."},
		{"no phantom spill from closed Sunday", slt(7, 1, 0), "That time is outside the business's opening hours. Please pick another time."},
		{"before opening", slt(7, 21, 0), "That time is outside the business's opening hours. Please pick another time."},
		{"holiday", slt(9, 12, 0), "The business is closed that day (Poya). Please pick another day."},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := checkVendorOpen(overnight, tc.at)
			got := ""
			if err != nil {
				got = err.Error()
			}
			if got != tc.want {
				t.Errorf("at %s: got %q, want %q", tc.at.Format("Mon 15:04"), got, tc.want)
			}
		})
	}
}
