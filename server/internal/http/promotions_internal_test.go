package httpapi

import (
	"testing"
	"time"

	"github.com/spotto/server/internal/domain"
)

// A boosted place wins the sponsored slot over an earlier sponsored one,
// but only while its boost lasts.
func TestSponsoredSlotPrefersLiveBoost(t *testing.T) {
	now := time.Now()
	mk := func(until time.Time) []map[string]any {
		return []map[string]any{
			{"id": "p1"},
			{"id": "p2", "isSponsored": true},
			{"id": "p3", "isSponsored": true, "isBoosted": true, "boostedUntil": until.UTC().Format(time.RFC3339)},
		}
	}
	live := mk(now.Add(time.Hour))
	applySponsoredSlotAt(live, domain.SponsoredSlotConfig{Slots: 1}, now)
	if live[2]["sponsoredSlot"] != true || live[1]["sponsoredSlot"] != nil {
		t.Fatalf("live boost should win: %v", live)
	}
	stale := mk(now.Add(-time.Hour))
	applySponsoredSlotAt(stale, domain.SponsoredSlotConfig{Slots: 1}, now)
	if stale[1]["sponsoredSlot"] != true || stale[2]["sponsoredSlot"] != nil {
		t.Fatalf("expired boost should not win: %v", stale)
	}
}

func TestRemainingPromotions(t *testing.T) {
	for _, c := range []struct{ inc, used, want int }{{0, 0, 0}, {2, 0, 2}, {2, 1, 1}, {2, 3, 0}, {-1, 9, -1}} {
		if got := remainingPromotions(c.inc, c.used); got != c.want {
			t.Errorf("remaining(%d,%d) = %d, want %d", c.inc, c.used, got, c.want)
		}
	}
}

func TestAnalyticsLevelFromFeatures(t *testing.T) {
	cases := map[string][]string{
		AnalyticsNone:  {"feat_offers"},
		AnalyticsBasic: {"feat_analytics_basic"},
		AnalyticsFull:  {"feat_analytics_basic", "feat_analytics_full"},
	}
	for want, ids := range cases {
		if got := analyticsLevel(ids); got != want {
			t.Errorf("%v: got %s, want %s", ids, got, want)
		}
	}
	// A catalogue an admin built before this change used the heatmap
	// feature for advanced analytics; it still counts as full.
	if got := analyticsLevel([]string{"feat_geo_heatmap"}); got != AnalyticsFull {
		t.Errorf("legacy heatmap: got %s", got)
	}
}
