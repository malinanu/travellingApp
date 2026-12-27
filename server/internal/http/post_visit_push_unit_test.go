package httpapi

import (
	"testing"
	"time"

	"github.com/spotto/server/internal/domain"
	"github.com/spotto/server/internal/store/postgres"
)

// Quiet hours are Sri Lanka time and may run past midnight; "off" or a
// bad value never leaves pushes unguarded by accident.
func TestPostVisitQuietHours(t *testing.T) {
	sl := func(h, m int) time.Time { return time.Date(2027, 1, 6, h, m, 0, 0, domain.ColomboTZ) }
	q := postVisitQuietHours() // default 21:30-08:00
	for _, c := range []struct {
		t     time.Time
		quiet bool
	}{
		{sl(21, 29), false}, {sl(21, 30), true}, {sl(2, 0), true}, {sl(7, 59), true}, {sl(8, 0), false}, {sl(14, 0), false},
	} {
		if got := q.at(c.t); got != c.quiet {
			t.Errorf("default quiet at %s = %v, want %v", c.t.Format("15:04"), got, c.quiet)
		}
	}
	t.Setenv("POST_VISIT_PUSH_QUIET_HOURS", "13:00-15:00")
	if q := postVisitQuietHours(); !q.at(sl(14, 0)) || q.at(sl(22, 0)) {
		t.Errorf("13:00-15:00 = %+v", q)
	}
	t.Setenv("POST_VISIT_PUSH_QUIET_HOURS", "off")
	if q := postVisitQuietHours(); q.at(sl(2, 0)) {
		t.Errorf("off still quiet at 02:00")
	}
	t.Setenv("POST_VISIT_PUSH_QUIET_HOURS", "late-ish")
	if q := postVisitQuietHours(); !q.at(sl(23, 0)) {
		t.Errorf("a bad value should fall back to the default")
	}
}

// The delay and how late a push may still go are env-settable, in range.
func TestPostVisitPushTiming(t *testing.T) {
	if d, l := postVisitPushTiming(); d != 2*time.Hour || l != 14*time.Hour {
		t.Errorf("defaults = %v, %v", d, l)
	}
	t.Setenv("POST_VISIT_PUSH_DELAY_MINUTES", "90")
	t.Setenv("POST_VISIT_PUSH_MAX_LATE_MINUTES", "120")
	if d, l := postVisitPushTiming(); d != 90*time.Minute || l != 2*time.Hour {
		t.Errorf("set = %v, %v", d, l)
	}
}

// The push respects the traveller's push switches (category Bookings) and
// opens that visit's card.
func TestPostVisitPushFor(t *testing.T) {
	p := postVisitPushFor(postgres.DuePostVisitPush{UserID: "u1", VisitKind: "claim", VisitRef: "clm_1", PlaceID: "plc_1", Name: "Cafe One"})
	if p.Category != domain.PushCategoryBookings || p.UserID != "u1" || p.Title != "How was Cafe One?" {
		t.Errorf("push = %+v", p)
	}
	if p.Data["type"] != "visit_feedback" || p.Data["visitKind"] != "claim" || p.Data["visitRef"] != "clm_1" || p.Data["placeId"] != "plc_1" {
		t.Errorf("data = %v", p.Data)
	}
	if p := postVisitPushFor(postgres.DuePostVisitPush{UserID: "u1"}); p.Title != "How was your visit?" {
		t.Errorf("no name: %q", p.Title)
	}
}
