package domain

import (
	"testing"
	"time"
)

func colombo(day, hhmm string) time.Time {
	t, err := time.ParseInLocation("2006-01-02 15:04", day+" "+hhmm, ColomboTZ)
	if err != nil {
		panic(err)
	}
	return t
}

func TestParseClock(t *testing.T) {
	for s, want := range map[string]int{"00:00": 0, "14:00": 840, "9:05": 545, "23:59": 1439} {
		if got, ok := ParseClock(s); !ok || got != want {
			t.Errorf("ParseClock(%q) = %d, %v; want %d", s, got, ok, want)
		}
	}
	for _, s := range []string{"", "24:00", "12:60", "1400", "ab:cd", "12:5"} {
		if _, ok := ParseClock(s); ok {
			t.Errorf("ParseClock(%q) should fail", s)
		}
	}
}

func TestDealWindowAfternoon(t *testing.T) {
	o := Offer{DailyStart: "14:00", DailyEnd: "17:00"}
	cases := []struct {
		at string
		in bool
	}{{"13:59", false}, {"14:00", true}, {"16:59", true}, {"17:00", false}, {"23:00", false}}
	for _, c := range cases {
		w := o.WindowAt(colombo("2026-12-27", c.at))
		if (w != nil) != c.in {
			t.Fatalf("at %s: in window = %v, want %v", c.at, w != nil, c.in)
		}
		if w != nil && (!w.Start.Equal(colombo("2026-12-27", "14:00")) || !w.End.Equal(colombo("2026-12-27", "17:00"))) {
			t.Fatalf("at %s: window %v", c.at, w)
		}
	}
	if got := o.CouponExpiry(colombo("2026-12-27", "15:00")); got == nil || !got.Equal(colombo("2026-12-27", "17:00")) {
		t.Fatalf("expiry %v, want 17:00", got)
	}
	if got := o.NextWindowStart(colombo("2026-12-27", "10:00")); got == nil || !got.Equal(colombo("2026-12-27", "14:00")) {
		t.Fatalf("next start %v, want today 14:00", got)
	}
	if got := o.NextWindowStart(colombo("2026-12-27", "18:00")); got == nil || !got.Equal(colombo("2026-12-28", "14:00")) {
		t.Fatalf("next start %v, want tomorrow 14:00", got)
	}
	if got := o.DailyWindowLabel(); got != "2:00 PM - 5:00 PM" {
		t.Fatalf("label %q", got)
	}
}

func TestDealWindowPastMidnight(t *testing.T) {
	o := Offer{DailyStart: "20:00", DailyEnd: "02:00", Limit: 5, LimitPer: LimitPerDay}
	late := colombo("2026-12-27", "23:30")
	early := colombo("2026-12-28", "01:30")
	w1, w2 := o.WindowAt(late), o.WindowAt(early)
	if w1 == nil || w2 == nil || !w1.Start.Equal(w2.Start) {
		t.Fatalf("23:30 and 01:30 should share one window: %v %v", w1, w2)
	}
	if !w1.End.Equal(colombo("2026-12-28", "02:00")) {
		t.Fatalf("window end %v", w1.End)
	}
	if o.WindowAt(colombo("2026-12-28", "02:00")) != nil || o.WindowAt(colombo("2026-12-28", "12:00")) != nil {
		t.Fatal("outside the night window")
	}
	p1, p2 := o.CouponPeriodStart(late), o.CouponPeriodStart(early)
	if p1 == nil || p2 == nil || !p1.Equal(*p2) || !p1.Equal(colombo("2026-12-27", "20:00")) {
		t.Fatalf("one night's coupons share a period: %v %v", p1, p2)
	}
}

func TestDealWindowClippedBySchedule(t *testing.T) {
	starts, ends := colombo("2026-12-27", "15:00"), colombo("2026-12-29", "16:00")
	o := Offer{DailyStart: "14:00", DailyEnd: "17:00", StartsAt: &starts, EndsAt: &ends, Limit: 10, LimitPer: LimitPerDay}
	if o.WindowAt(colombo("2026-12-27", "14:30")) != nil {
		t.Fatal("before the deal starts")
	}
	w := o.WindowAt(colombo("2026-12-27", "15:30"))
	if w == nil || !w.Start.Equal(starts) {
		t.Fatalf("window should start with the deal: %v", w)
	}
	// The per-day period is the day's window start, not the clipped start.
	if p := o.CouponPeriodStart(colombo("2026-12-27", "15:30")); p == nil || !p.Equal(colombo("2026-12-27", "14:00")) {
		t.Fatalf("period %v", p)
	}
	// The last day's window ends with the deal.
	if got := o.CouponExpiry(colombo("2026-12-29", "15:00")); got == nil || !got.Equal(ends) {
		t.Fatalf("expiry %v, want the deal's end", got)
	}
	if got := o.NextWindowStart(colombo("2026-12-29", "16:30")); got != nil {
		t.Fatalf("no window after the deal ends, got %v", got)
	}
	if got := o.NextWindowStart(colombo("2026-12-27", "10:00")); got == nil || !got.Equal(starts) {
		t.Fatalf("first window opens with the deal, got %v", got)
	}
}

func TestDealWindowAllDay(t *testing.T) {
	ends := colombo("2026-12-30", "00:00")
	o := Offer{EndsAt: &ends}
	if w := o.WindowAt(colombo("2026-12-27", "03:00")); w == nil || !w.End.Equal(ends) {
		t.Fatalf("all-day deal runs until its end: %v", w)
	}
	if (Offer{}).CouponExpiry(time.Now()) != nil {
		t.Fatal("an open-ended deal's coupon has no expiry")
	}
	if (Offer{Limit: 3}).CouponPeriodStart(time.Now()) != nil {
		t.Fatal("a total limit has no period")
	}
	p := (Offer{Limit: 3, LimitPer: LimitPerDay}).CouponPeriodStart(colombo("2026-12-27", "18:00"))
	if p == nil || !p.Equal(colombo("2026-12-27", "00:00")) {
		t.Fatalf("an all-day per-day limit counts from midnight: %v", p)
	}
}
