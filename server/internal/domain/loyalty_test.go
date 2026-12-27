package domain

import (
	"strings"
	"testing"
	"time"
)

func TestLoyaltyProgramValidate(t *testing.T) {
	ok := LoyaltyProgram{StampsNeeded: 8, Reward: "  Free coffee "}
	if err := ok.Validate(); err != nil || ok.Reward != "Free coffee" {
		t.Fatalf("valid program: %v %q", err, ok.Reward)
	}
	for _, bad := range []LoyaltyProgram{
		{StampsNeeded: 1, Reward: "x"},
		{StampsNeeded: LoyaltyMaxStamps + 1, Reward: "x"},
		{StampsNeeded: 5, Reward: "   "},
		{StampsNeeded: 5, Reward: strings.Repeat("a", LoyaltyMaxRewardLen+1)},
	} {
		if bad.Validate() == nil {
			t.Errorf("%+v should be refused", bad)
		}
	}
}

func TestLoyaltyScanStep(t *testing.T) {
	now := time.Date(2027, 1, 10, 12, 0, 0, 0, time.UTC)
	gap := 30 * time.Minute
	recent, old := now.Add(-10*time.Minute), now.Add(-31*time.Minute)
	card := func(stamps, needed int, status string) *LoyaltyCard {
		return &LoyaltyCard{Stamps: stamps, StampsNeeded: needed, Status: status}
	}
	cases := []struct {
		name    string
		card    *LoyaltyCard
		last    *time.Time
		offered bool
		want    string
	}{
		{"first stamp on a new card", nil, nil, true, LoyaltyScanStamped},
		{"stamp", card(2, 5, LoyaltyCollecting), &old, true, LoyaltyScanStamped},
		{"last stamp fills the card", card(4, 5, LoyaltyCollecting), &old, true, LoyaltyScanRewardEarned},
		{"double scan in one visit", card(2, 5, LoyaltyCollecting), &recent, true, LoyaltyScanTooSoon},
		{"new card right after a reward", nil, &recent, true, LoyaltyScanTooSoon},
		{"reward waiting is given", card(5, 5, LoyaltyRewardReady), &recent, true, LoyaltyScanRewardGiven},
		{"reward is given even when the card is off", card(5, 5, LoyaltyRewardReady), &old, false, LoyaltyScanRewardGiven},
		{"no stamp while the card is off", card(2, 5, LoyaltyCollecting), &old, false, LoyaltyScanPaused},
	}
	for _, c := range cases {
		if got := LoyaltyScanStep(c.card, c.last, c.offered, gap, now); got != c.want {
			t.Errorf("%s: got %s, want %s", c.name, got, c.want)
		}
	}
}
