package httpapi

import (
	"context"
	"log"

	"github.com/spotto/server/internal/domain"
	"github.com/spotto/server/internal/rkeys"
)

// placesJSON serialises these places for travellers, fetching their vibe
// aggregates and Spotto ratings in one query each rather than one per place.
func (s *Server) placesJSON(ctx context.Context, places []domain.Place) []map[string]any {
	ids := make([]string, len(places))
	for i, p := range places {
		ids[i] = p.ID
	}
	vibes, err := s.Store.VibeAggregates(ctx, ids)
	if err != nil {
		// Best-effort, as placeJSON treats a vibe error: the list still
		// shows, just without vibes.
		log.Printf("places: load vibe aggregates for %d places failed: %v", len(ids), err)
		vibes = nil
	}
	// Spotto's own ratings (reviews + post-visit card stars), best-effort.
	ratings, err := s.Store.GuestRatings(ctx, ids)
	if err != nil {
		log.Printf("places: load guest ratings for %d places failed: %v", len(ids), err)
		ratings = nil
	}
	out := make([]map[string]any, len(places))
	for i, p := range places {
		var vibe *domain.VibeAggregate
		if v, ok := vibes[p.ID]; ok {
			vibe = &v
		}
		out[i] = s.placeJSONWithVibe(p, vibe)
		if g, ok := ratings[p.ID]; ok {
			out[i]["guestRating"] = g
		}
	}
	return out
}

// invalidatePlaces drops the Redis copy of the old whole-list cache. The
// list and map tiles now read the database on each request, so an admin's
// change shows at once; this only clears a key left by an older release.
func (s *Server) invalidatePlaces(ctx context.Context) {
	if s.Cache != nil {
		_ = s.Cache.Del(ctx, rkeys.K("places", "all"))
	}
}
