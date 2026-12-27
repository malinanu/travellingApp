package domain

import (
	"strconv"
	"strings"
	"time"
)

// Deal coupon windows. A deal (Offer) can be limited to some hours each
// day, for example 14:00-17:00, on top of its StartsAt/EndsAt schedule.
// Times are Sri Lankan wall-clock times (ColomboTZ), like every other
// vendor-facing hour.

// Values of Offer.LimitPer.
const (
	LimitPerTotal = "total"
	LimitPerDay   = "day"
)

// ParseClock reads "HH:MM" (24-hour) as minutes after midnight.
func ParseClock(s string) (int, bool) {
	h, m, ok := strings.Cut(strings.TrimSpace(s), ":")
	if !ok || len(h) == 0 || len(h) > 2 || len(m) != 2 {
		return 0, false
	}
	hh, err1 := strconv.Atoi(h)
	mm, err2 := strconv.Atoi(m)
	if err1 != nil || err2 != nil || hh < 0 || hh > 23 || mm < 0 || mm > 59 {
		return 0, false
	}
	return hh*60 + mm, true
}

// HasDailyWindow reports whether o runs only between DailyStart and
// DailyEnd each day. Equal or unreadable times mean all day.
func (o Offer) HasDailyWindow() bool {
	s, ok1 := ParseClock(o.DailyStart)
	e, ok2 := ParseClock(o.DailyEnd)
	return ok1 && ok2 && s != e
}

// DealWindow is one stretch of time a deal can be claimed and used in.
type DealWindow struct {
	Start time.Time
	End   time.Time
}

// dailyOccurrence is the daily window that starts on the Sri Lankan
// calendar day of day.
func (o Offer) dailyOccurrence(day time.Time) DealWindow {
	s, _ := ParseClock(o.DailyStart)
	e, _ := ParseClock(o.DailyEnd)
	d := day.In(ColomboTZ)
	midnight := time.Date(d.Year(), d.Month(), d.Day(), 0, 0, 0, 0, ColomboTZ)
	start := midnight.Add(time.Duration(s) * time.Minute)
	end := midnight.Add(time.Duration(e) * time.Minute)
	if e <= s { // runs past midnight
		end = time.Date(d.Year(), d.Month(), d.Day()+1, 0, 0, 0, 0, ColomboTZ).Add(time.Duration(e) * time.Minute)
	}
	return DealWindow{Start: start, End: end}
}

// dailyOccurrenceAt is the daily window (unclipped by StartsAt/EndsAt)
// that now falls in. The window that started yesterday may still be
// running past midnight, so it looks at yesterday's and today's.
func (o Offer) dailyOccurrenceAt(now time.Time) (DealWindow, bool) {
	d := now.In(ColomboTZ)
	for _, back := range []int{1, 0} {
		cand := o.dailyOccurrence(time.Date(d.Year(), d.Month(), d.Day()-back, 12, 0, 0, 0, ColomboTZ))
		if !now.Before(cand.Start) && now.Before(cand.End) {
			return cand, true
		}
	}
	return DealWindow{}, false
}

// WindowAt returns the window o is in at now, clipped to StartsAt/EndsAt,
// or nil when now is outside every window. It only looks at time, not at
// the offer's status. A deal with no daily hours has one window, from
// StartsAt (or forever) to EndsAt (or forever, as a zero End).
func (o Offer) WindowAt(now time.Time) *DealWindow {
	if o.StartsAt != nil && now.Before(*o.StartsAt) {
		return nil
	}
	if o.EndsAt != nil && !now.Before(*o.EndsAt) {
		return nil
	}
	var w DealWindow
	if o.HasDailyWindow() {
		occ, ok := o.dailyOccurrenceAt(now)
		if !ok {
			return nil
		}
		w = occ
	}
	if o.StartsAt != nil && (w.Start.IsZero() || w.Start.Before(*o.StartsAt)) {
		w.Start = *o.StartsAt
	}
	if o.EndsAt != nil && (w.End.IsZero() || o.EndsAt.Before(w.End)) {
		w.End = *o.EndsAt
	}
	return &w
}

// NextWindowStart is when o's next daily window opens after now, or nil
// when it has no daily hours or none is left before EndsAt.
func (o Offer) NextWindowStart(now time.Time) *time.Time {
	if !o.HasDailyWindow() {
		return nil
	}
	d := now.In(ColomboTZ)
	for ahead := 0; ahead <= 1; ahead++ {
		cand := o.dailyOccurrence(time.Date(d.Year(), d.Month(), d.Day()+ahead, 12, 0, 0, 0, ColomboTZ))
		start := cand.Start
		if o.StartsAt != nil && start.Before(*o.StartsAt) {
			if !o.StartsAt.Before(cand.End) {
				continue
			}
			start = *o.StartsAt
		}
		if !start.After(now) {
			continue
		}
		if o.EndsAt != nil && !start.Before(*o.EndsAt) {
			return nil
		}
		return &start
	}
	return nil
}

// CouponExpiry is when a coupon claimed at now stops working: the end of
// the window it was claimed in. Nil means it lasts while the deal does.
func (o Offer) CouponExpiry(now time.Time) *time.Time {
	w := o.WindowAt(now)
	if w == nil || w.End.IsZero() {
		return nil
	}
	end := w.End
	return &end
}

// CouponPeriodStart is the start of the stretch o's limit counts over at
// now: nil for a total limit; for a per-day limit, the start of the day's
// window (or Sri Lankan midnight for a deal with no daily hours).
func (o Offer) CouponPeriodStart(now time.Time) *time.Time {
	if o.LimitPer != LimitPerDay || o.Limit <= 0 {
		return nil
	}
	if o.HasDailyWindow() {
		// The unclipped daily start, so every coupon of one day's window
		// shares a period even when StartsAt fell inside it.
		occ, ok := o.dailyOccurrenceAt(now)
		if !ok || o.WindowAt(now) == nil {
			return nil
		}
		return &occ.Start
	}
	d := now.In(ColomboTZ)
	midnight := time.Date(d.Year(), d.Month(), d.Day(), 0, 0, 0, 0, ColomboTZ)
	return &midnight
}

// DailyWindowLabel is "2:00 PM - 5:00 PM", or "" with no daily hours.
func (o Offer) DailyWindowLabel() string {
	if !o.HasDailyWindow() {
		return ""
	}
	s, _ := ParseClock(o.DailyStart)
	e, _ := ParseClock(o.DailyEnd)
	f := func(m int) string {
		return time.Date(2000, 1, 1, m/60, m%60, 0, 0, time.UTC).Format("3:04 PM")
	}
	return f(s) + " - " + f(e)
}
