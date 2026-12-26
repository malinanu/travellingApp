package httpapi

import (
	"net/http/httptest"
	"reflect"
	"testing"
	"time"

	"github.com/spotto/server/internal/store/postgres"
)

func TestParseMetricsQuery(t *testing.T) {
	// 2027-01-15 10:00 in Colombo.
	now := time.Date(2027, 1, 15, 4, 30, 0, 0, time.UTC)

	q, err := parseMetricsQuery(map[string][]string{}, now, 366)
	if err != nil {
		t.Fatal(err)
	}
	if got := q.To.Format("2006-01-02"); got != "2027-01-14" {
		t.Errorf("default to = %s, want yesterday 2027-01-14", got)
	}
	if q.days() != 28 || q.From.Format("2006-01-02") != "2026-12-18" {
		t.Errorf("default range %s..%s (%d days)", q.From.Format("2006-01-02"), q.To.Format("2006-01-02"), q.days())
	}
	if q.PrevTo.Format("2006-01-02") != "2026-12-17" || q.PrevFrom.Format("2006-01-02") != "2026-11-20" {
		t.Errorf("previous %s..%s", q.PrevFrom.Format("2006-01-02"), q.PrevTo.Format("2006-01-02"))
	}

	q, err = parseMetricsQuery(map[string][]string{"from": {"2027-01-01"}, "to": {"2027-01-07"}, "platform": {"iOS"}, "area": {"area_kandy"}}, now, 366)
	if err != nil {
		t.Fatal(err)
	}
	if q.days() != 7 || q.PrevFrom.Format("2006-01-02") != "2026-12-25" || q.Filter.Platform != "ios" || q.Filter.Area != "area_kandy" {
		t.Errorf("got %+v", q)
	}

	bad := []map[string][]string{
		{"from": {"2027-01-10"}, "to": {"2027-01-01"}},
		{"to": {"2027-01-16"}},
		{"from": {"01/01/2027"}},
		{"platform": {"web"}},
		{"segment": {"tourist"}},
		{"area": {"Kandy; DROP"}},
		{"from": {"2025-01-01"}, "to": {"2027-01-01"}},
	}
	for _, v := range bad {
		if _, err := parseMetricsQuery(v, now, 366); err == nil {
			t.Errorf("%v: want an error", v)
		}
	}
}

func TestActivityPlatform(t *testing.T) {
	cases := map[string]string{
		"iPhone15,2":                  "ios",
		"iPad13,1":                    "ios",
		"Spotto app (iOS)":            "ios",
		"Spotto app (android)":        "android",
		"Samsung SM-A515F":            "android",
		"Pixel 8":                     "android",
		"Spotto app (macOS)":          "unknown",
		"Mozilla/5.0 (Windows NT 10)": "unknown",
		"":                            "unknown",
	}
	for label, want := range cases {
		r := httptest.NewRequest("GET", "/me", nil)
		if label != "" {
			r.Header.Set("X-Spotto-Device", label)
		}
		if got := activityPlatform(r); got != want {
			t.Errorf("%q: got %s, want %s", label, got, want)
		}
	}
	r := httptest.NewRequest("GET", "/me", nil)
	r.Header.Set("X-Spotto-Platform", "iOS")
	r.Header.Set("X-Spotto-Device", "Samsung")
	if got := activityPlatform(r); got != "ios" {
		t.Errorf("explicit platform header: %s", got)
	}
}

func TestEmailLikePatterns(t *testing.T) {
	got := emailLikePatterns(" @Spotto.dev, .test ,*+qa@*,a_b%c@x.lk,,")
	want := []string{`%@spotto.dev`, `%.test`, `%+qa@%`, `%a\_b\%c@x.lk`}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}
	if got := emailLikePatterns(""); len(got) != 0 {
		t.Errorf("empty list: %q", got)
	}
}

func TestSummarizeActivity(t *testing.T) {
	days := []postgres.MetricsDay{
		{DAU: 2, WAU: 2, MAU: 4, NewUsers: 1},
		{DAU: 0, WAU: 2, MAU: 0},
		{DAU: 3, WAU: 5, MAU: 6, NewUsers: 2},
	}
	s := summarizeActivity(days)
	if s.AvgDAU != 1.7 || s.WAU != 5 || s.MAU != 6 || s.NewUsers != 3 {
		t.Errorf("got %+v", s)
	}
	// (2/4 + 3/6) / 2 days with MAU = 50%.
	if s.Stickiness != 50 {
		t.Errorf("stickiness %v", s.Stickiness)
	}
	if z := summarizeActivity(nil); z != (activitySummary{}) {
		t.Errorf("empty: %+v", z)
	}
}

func TestCohortAverages(t *testing.T) {
	got := cohortAverages([]postgres.MetricsCohort{
		{Size: 10, Retained: []int{10, 5, 2}},
		{Size: 30, Retained: []int{27, 9}},
		{Size: 0, Retained: []int{0}},
	})
	// week 0: 37/40, week 1: 14/40, week 2: 2/10.
	want := []float64{92.5, 35, 20}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}
}

func TestMetricsCSVCells(t *testing.T) {
	if got := tileCell("lkr", 123456); got != "1234.56" {
		t.Errorf("lkr %s", got)
	}
	if got := tileCell("count", 42); got != "42" {
		t.Errorf("count %s", got)
	}
	if got := tileCell("percent", 12.345); got != "12.3" {
		t.Errorf("percent %s", got)
	}
	if got := changePct(150, ptr(100)); got != "50.0" {
		t.Errorf("change %s", got)
	}
	if got := changePct(5, ptr(0)); got != "" {
		t.Errorf("change from 0 %s", got)
	}
	if got := changePct(5, nil); got != "" {
		t.Errorf("change without previous %s", got)
	}
}

func TestMarketplaceTakeRate(t *testing.T) {
	tiles := marketplaceTiles(postgres.MetricsMarketplace{GMVMinor: 200000, CommissionMinor: 20000}, postgres.MetricsMarketplace{})
	for _, tl := range tiles {
		if tl.ID == "take_rate" {
			if tl.Value != 10 || tl.Previous == nil || *tl.Previous != 0 {
				t.Errorf("take rate %v prev %v", tl.Value, tl.Previous)
			}
			return
		}
	}
	t.Fatal("no take_rate tile")
}

func TestActivitySeen(t *testing.T) {
	var a activitySeen
	if a.has("2027-01-01", "u1") {
		t.Fatal("empty set has u1")
	}
	a.add("2027-01-01", "u1")
	if !a.has("2027-01-01", "u1") || a.has("2027-01-01", "u2") {
		t.Fatal("same day lookups")
	}
	if a.has("2027-01-02", "u1") {
		t.Fatal("a new day starts empty")
	}
	a.add("2027-01-02", "u2")
	if a.has("2027-01-01", "u1") {
		t.Fatal("old day kept after the day changed")
	}
}
