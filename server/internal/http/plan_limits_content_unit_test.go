package httpapi

import (
	"testing"
	"time"

	"github.com/spotto/server/internal/domain"
)

func TestEventCountsTowardLimit(t *testing.T) {
	now := time.Date(2027, 1, 10, 12, 0, 0, 0, time.UTC)
	past, future := now.Add(-48*time.Hour), now.Add(48*time.Hour)
	endLater := now.Add(time.Hour)
	cases := []struct {
		name string
		ev   domain.Event
		want bool
	}{
		{"draft upcoming", domain.Event{Status: domain.EventDraft, StartsAt: future}, false},
		{"cancelled upcoming", domain.Event{Status: domain.EventCancelled, StartsAt: future}, false},
		{"published upcoming", domain.Event{Status: domain.EventPublished, StartsAt: future}, true},
		{"published past", domain.Event{Status: domain.EventPublished, StartsAt: past}, false},
		{"published running now", domain.Event{Status: domain.EventPublished, StartsAt: past, EndsAt: &endLater}, true},
		{"published recurring from the past", domain.Event{Status: domain.EventPublished, StartsAt: past, RecurrenceRule: "FREQ=WEEKLY"}, true},
	}
	for _, c := range cases {
		if got := eventCountsTowardLimit(c.ev, now); got != c.want {
			t.Errorf("%s: got %v, want %v", c.name, got, c.want)
		}
	}
}

func TestEntitlementsContentLimits(t *testing.T) {
	cfg := domain.DefaultPackagesConfig()
	starter := ResolveEntitlementsForPackages("starter", cfg)
	if starter.PromoReel || starter.ActiveEventsLimit != 3 || starter.GalleryPhotosLimit != 15 {
		t.Errorf("starter: %+v", starter)
	}
	growth := ResolveEntitlementsForPackages("growth", cfg)
	if !growth.PromoReel || growth.ActiveEventsLimit != 15 || growth.GalleryPhotosLimit != 40 {
		t.Errorf("growth: %+v", growth)
	}
	pro := ResolveEntitlementsForPackages("pro", cfg)
	if !pro.PromoReel || pro.ActiveEventsLimit != -1 || pro.GalleryPhotosLimit != -1 {
		t.Errorf("pro: %+v", pro)
	}
	// An admin who removes the promo reel feature from Growth turns it off.
	for i := range cfg.Packages {
		if cfg.Packages[i].Slug == "growth" {
			var keep []domain.PackageFeature
			for _, f := range cfg.Packages[i].Features {
				if f.ID != featPromoReel {
					keep = append(keep, f)
				}
			}
			cfg.Packages[i].Features = keep
		}
	}
	if ResolveEntitlementsForPackages("growth", cfg).PromoReel {
		t.Errorf("growth without feat_promo_reel should not get the promo reel")
	}
}
