package domain

import (
	"testing"
	"time"
)

func TestEvalDealsAccess(t *testing.T) {
	cfg := DealsSettingsDefaults() // 30 visits a month, 6 months
	now := time.Date(2027, 3, 10, 12, 0, 0, 0, ColomboTZ)
	ago := func(months int) *time.Time { t := now.AddDate(0, -months, 0); return &t }

	t.Run("before the first deal it is free and the months haven't started", func(t *testing.T) {
		a := EvalDealsAccess(FreePeriodState{}, cfg, 0, false, now)
		if !a.InFreePeriod || !a.CanOfferDeals || a.Status != DealsNotStarted || a.FreeEndsAt != nil {
			t.Fatalf("got %+v", a)
		}
	})
	t.Run("inside both limits it is free, ending six months after the first deal", func(t *testing.T) {
		first := ago(2)
		a := EvalDealsAccess(FreePeriodState{FirstDealAt: first}, cfg, 29, false, now)
		want := FreePeriodMonthsEnd(*first, 6)
		if !a.InFreePeriod || !a.CanOfferDeals || a.Status != DealsFree || a.FreeEndsAt == nil || !a.FreeEndsAt.Equal(want) {
			t.Fatalf("got %+v, want end %v", a, want)
		}
	})
	t.Run("visits reached first end it, months still left", func(t *testing.T) {
		a := EvalDealsAccess(FreePeriodState{FirstDealAt: ago(1)}, cfg, 30, false, now)
		if a.InFreePeriod || a.CanOfferDeals || a.EndReason != FreePeriodEndVisits || a.Status != DealsNeedsSubscription {
			t.Fatalf("got %+v", a)
		}
	})
	t.Run("months run out first end it, visits still under", func(t *testing.T) {
		first := ago(6)
		a := EvalDealsAccess(FreePeriodState{FirstDealAt: first}, cfg, 3, false, now)
		if a.InFreePeriod || a.CanOfferDeals || a.EndReason != FreePeriodEndMonths || !a.EndedAt.Equal(FreePeriodMonthsEnd(*first, 6)) {
			t.Fatalf("got %+v", a)
		}
	})
	t.Run("an ended free period stays ended in a new month with no visits", func(t *testing.T) {
		ended := ago(1)
		a := EvalDealsAccess(FreePeriodState{FirstDealAt: ago(2), EndedAt: ended, EndReason: FreePeriodEndVisits}, cfg, 0, false, now)
		if a.InFreePeriod || a.CanOfferDeals || !a.EndedAt.Equal(*ended) {
			t.Fatalf("got %+v", a)
		}
	})
	t.Run("a subscription lets the vendor offer deals after the free period", func(t *testing.T) {
		a := EvalDealsAccess(FreePeriodState{FirstDealAt: ago(8)}, cfg, 0, true, now)
		if a.InFreePeriod || !a.CanOfferDeals || a.Status != DealsSubscribed {
			t.Fatalf("got %+v", a)
		}
	})
	t.Run("admin-set limits apply", func(t *testing.T) {
		small := cfg
		small.FreeVisitsPerMonth, small.FreeMonths = 5, 1
		if a := EvalDealsAccess(FreePeriodState{FirstDealAt: ago(0)}, small, 5, false, now); a.CanOfferDeals {
			t.Fatalf("5 visits of 5: %+v", a)
		}
		if a := EvalDealsAccess(FreePeriodState{FirstDealAt: ago(1)}, small, 0, false, now); a.CanOfferDeals {
			t.Fatalf("one month of one: %+v", a)
		}
	})
}

func TestFreePeriodHeadsUp(t *testing.T) {
	cfg := DealsSettingsDefaults() // heads-up at 5 visits or 14 days left
	now := time.Date(2027, 3, 10, 12, 0, 0, 0, ColomboTZ)
	first := now.AddDate(0, -2, 0)
	a := EvalDealsAccess(FreePeriodState{FirstDealAt: &first}, cfg, 24, false, now)
	if got := FreePeriodHeadsUp(a, cfg, now); got != "" {
		t.Fatalf("24 visits: %q", got)
	}
	a = EvalDealsAccess(FreePeriodState{FirstDealAt: &first}, cfg, 25, false, now)
	if got := FreePeriodHeadsUp(a, cfg, now); got != "visits" {
		t.Fatalf("25 visits: %q", got)
	}
	late := now.AddDate(0, -6, 10)
	a = EvalDealsAccess(FreePeriodState{FirstDealAt: &late}, cfg, 0, false, now)
	if got := FreePeriodHeadsUp(a, cfg, now); got != "days" {
		t.Fatalf("10 days left: %q (%+v)", got, a)
	}
	off := cfg
	off.WarnVisitsLeft, off.WarnDaysLeft = 0, 0
	if got := FreePeriodHeadsUp(a, off, now); got != "" {
		t.Fatalf("heads-ups off: %q", got)
	}
}

func TestDealsSettingsValidate(t *testing.T) {
	if err := DealsSettingsDefaults().Validate(); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []DealsSettings{
		{FreeVisitsPerMonth: 0, FreeMonths: 6},
		{FreeVisitsPerMonth: 30, FreeMonths: 0},
		{FreeVisitsPerMonth: 30, FreeMonths: 6, WarnVisitsLeft: 30},
		{FreeVisitsPerMonth: 30, FreeMonths: 6, WarnDaysLeft: -1},
		{FreeVisitsPerMonth: 30, FreeMonths: 6, OpenEndedDealDays: 400},
	} {
		if bad.Validate() == nil {
			t.Errorf("%+v should be refused", bad)
		}
	}
}
