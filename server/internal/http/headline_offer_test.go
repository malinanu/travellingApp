package httpapi

import (
	"testing"
	"time"

	"github.com/spotto/server/internal/domain"
)

func TestPickHeadlineOfferFallsBackToSoonestScheduled(t *testing.T) {
	now := time.Now()
	soon, later, past := now.Add(time.Hour), now.Add(48*time.Hour), now.Add(-time.Hour)
	offers := []domain.Offer{
		{ID: "draft", Status: domain.OfferDraft},
		{ID: "later", Status: domain.OfferScheduled, StartsAt: &later},
		{ID: "soon", Status: domain.OfferScheduled, StartsAt: &soon},
		{ID: "stale", Status: domain.OfferScheduled, StartsAt: &past},
		{ID: "ended", Status: domain.OfferEnded},
	}
	if got := pickHeadlineOffer(offers); got == nil || got.ID != "soon" {
		t.Fatalf("want the soonest scheduled offer, got %+v", got)
	}
	offers = append(offers, domain.Offer{ID: "live", Status: domain.OfferLive})
	if got := pickHeadlineOffer(offers); got == nil || got.ID != "live" {
		t.Fatalf("a live offer must win over scheduled ones, got %+v", got)
	}
	if got := pickHeadlineOffer([]domain.Offer{{ID: "d", Status: domain.OfferDraft}}); got != nil {
		t.Fatalf("want nil with nothing live or upcoming, got %+v", got)
	}
}

func TestOfferClaimableNow(t *testing.T) {
	now := time.Now()
	future, past := now.Add(time.Hour), now.Add(-time.Hour)
	cases := []struct {
		name string
		o    domain.Offer
		ok   bool
	}{
		{"live open-ended", domain.Offer{Status: domain.OfferLive}, true},
		{"ending", domain.Offer{Status: domain.OfferEnding}, true},
		{"live before its window", domain.Offer{Status: domain.OfferLive, StartsAt: &future}, false},
		{"live after its window", domain.Offer{Status: domain.OfferLive, EndsAt: &past}, false},
		{"scheduled", domain.Offer{Status: domain.OfferScheduled, StartsAt: &future}, false},
		{"draft", domain.Offer{Status: domain.OfferDraft}, false},
		{"ended", domain.Offer{Status: domain.OfferEnded}, false},
	}
	for _, c := range cases {
		if got := offerClaimableNow(c.o, now) == ""; got != c.ok {
			t.Errorf("%s: claimable=%v, want %v", c.name, got, c.ok)
		}
	}
}
