package domain

import (
	"testing"
	"time"
)

func TestAddIntervalSixMonthClampsToMonthEnd(t *testing.T) {
	col := ColomboTZ
	cases := []struct {
		name  string
		start time.Time
		want  time.Time
	}{
		{"mid month", time.Date(2027, 1, 15, 10, 30, 0, 0, col), time.Date(2027, 7, 15, 10, 30, 0, 0, col)},
		{"31 Aug to end of Feb", time.Date(2026, 8, 31, 9, 0, 0, 0, col), time.Date(2027, 2, 28, 9, 0, 0, 0, col)},
		{"31 Aug to leap Feb", time.Date(2027, 8, 31, 9, 0, 0, 0, col), time.Date(2028, 2, 29, 9, 0, 0, 0, col)},
		{"31 Dec to 30 Jun", time.Date(2026, 12, 31, 23, 59, 0, 0, col), time.Date(2027, 6, 30, 23, 59, 0, 0, col)},
		{"31 Mar to 30 Sep", time.Date(2027, 3, 31, 0, 0, 0, 0, col), time.Date(2027, 9, 30, 0, 0, 0, 0, col)},
		{"crosses year", time.Date(2026, 10, 1, 0, 0, 0, 0, time.UTC), time.Date(2027, 4, 1, 0, 0, 0, 0, time.UTC)},
		{"28 Feb stays 28", time.Date(2027, 2, 28, 12, 0, 0, 0, col), time.Date(2027, 8, 28, 12, 0, 0, 0, col)},
	}
	for _, c := range cases {
		if got := AddInterval(c.start, IntervalSixMonth); !got.Equal(c.want) {
			t.Errorf("%s: AddInterval(%s) = %s, want %s", c.name, c.start, got, c.want)
		}
	}
	// Two renewals in a row from a clamped date keep going forward.
	end := AddInterval(AddInterval(time.Date(2026, 8, 31, 0, 0, 0, 0, col), IntervalSixMonth), IntervalSixMonth)
	if want := time.Date(2027, 8, 28, 0, 0, 0, 0, col); !end.Equal(want) {
		t.Errorf("two six-month periods from 31 Aug = %s, want %s", end, want)
	}
}

func TestAddIntervalMonthlyAndYearlyUnchanged(t *testing.T) {
	start := time.Date(2027, 1, 15, 0, 0, 0, 0, time.UTC)
	if got := AddInterval(start, IntervalMonthly); !got.Equal(time.Date(2027, 2, 15, 0, 0, 0, 0, time.UTC)) {
		t.Errorf("monthly = %s", got)
	}
	if got := AddInterval(start, IntervalYearly); !got.Equal(time.Date(2028, 1, 15, 0, 0, 0, 0, time.UTC)) {
		t.Errorf("yearly = %s", got)
	}
	if got := AddInterval(start, ""); !got.Equal(time.Date(2027, 2, 15, 0, 0, 0, 0, time.UTC)) {
		t.Errorf("empty interval should be monthly, got %s", got)
	}
}

func TestIntervalHelpers(t *testing.T) {
	for _, iv := range []string{IntervalMonthly, IntervalSixMonth, IntervalYearly} {
		if !ValidInterval(iv) {
			t.Errorf("%s should be valid", iv)
		}
	}
	for _, iv := range []string{"", "weekly", "6 Month", "semiannual"} {
		if ValidInterval(iv) {
			t.Errorf("%q should be invalid", iv)
		}
	}
	if IntervalMonths(IntervalSixMonth) != 6 || IntervalMonths(IntervalYearly) != 12 || IntervalMonths(IntervalMonthly) != 1 {
		t.Error("IntervalMonths wrong")
	}
	if IntervalLabel(IntervalSixMonth) != "every 6 months" || IntervalNoun(IntervalSixMonth) != "6 months" {
		t.Errorf("six-month label %q noun %q", IntervalLabel(IntervalSixMonth), IntervalNoun(IntervalSixMonth))
	}
	sub := VendorSubscription{Interval: IntervalSixMonth, Amount: 15000}
	if sub.MonthlyAmount() != 2500 {
		t.Errorf("six-month MRR = %d, want 2500", sub.MonthlyAmount())
	}
	sub = VendorSubscription{Interval: IntervalYearly, Amount: 29000}
	if sub.MonthlyAmount() != 2416 {
		t.Errorf("yearly MRR = %d, want 2416", sub.MonthlyAmount())
	}
}

func TestPackagePriceSelection(t *testing.T) {
	p := VendorPackage{MonthlyPrice: 2900, SixMonthPrice: 15000, YearlyPrice: 29000}
	if p.Price(IntervalMonthly) != 2900 || p.Price(IntervalSixMonth) != 15000 || p.Price(IntervalYearly) != 29000 {
		t.Errorf("prices: %d %d %d", p.Price(IntervalMonthly), p.Price(IntervalSixMonth), p.Price(IntervalYearly))
	}
	if !p.Offers(IntervalSixMonth) {
		t.Error("priced six-month should be offered")
	}
	if p.Offers("weekly") {
		t.Error("unknown interval offered")
	}
	p.SixMonthPrice = 0
	if p.Offers(IntervalSixMonth) {
		t.Error("unpriced six-month should not be offered")
	}
}

func TestDefaultPackagesHaveSixMonthOff(t *testing.T) {
	for _, p := range DefaultPackagesConfig().Packages {
		if p.SixMonthPrice != 0 || p.Offers(IntervalSixMonth) {
			t.Errorf("%s: six-month should be off by default, price %d", p.Slug, p.SixMonthPrice)
		}
	}
}
