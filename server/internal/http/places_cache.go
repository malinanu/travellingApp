package httpapi

import (
	"context"
	"encoding/json"
	"maps"
	"sync"
	"time"

	"github.com/spotto/server/internal/cache"
	"github.com/spotto/server/internal/domain"
	"github.com/spotto/server/internal/rkeys"
)

// placesCache keeps the built /places list (every visible place, already
// serialised with its vibe aggregate and signed media URLs) for a short TTL,
// so the busiest traveller endpoint doesn't reload and re-serialise every
// place on every request. Per-request work (filters, distance, vibe-match
// sort, sponsored slot) still runs on shallow copies of the cached maps.
//
// A vendor's edit shows in the list within one TTL; place detail
// (GET /places/{id}) is never cached. TTL 0 (the default in tests) disables it.
type placesCache struct {
	ttl time.Duration

	mu     sync.Mutex
	at     time.Time
	places []domain.Place
	maps   []map[string]any
}

// placesList returns every visible place and its JSON map. The maps are
// shallow copies: callers may set top-level keys but must not mutate nested
// values, which are shared with the cache.
func (s *Server) placesList(ctx context.Context) ([]domain.Place, []map[string]any, error) {
	c := s.placesCache
	if c == nil || c.ttl <= 0 {
		return s.buildPlacesList(ctx)
	}
	// Holding the lock while rebuilding makes concurrent misses wait for one
	// rebuild instead of all hitting the database at once.
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.maps == nil || time.Since(c.at) >= c.ttl {
		type cachedPlacesPayload struct {
			Places []domain.Place   `json:"places"`
			Maps   []map[string]any `json:"maps"`
		}
		if s.Cache != nil && s.Cache.IsRedis() {
			if raw, ok, err := s.Cache.Get(ctx, rkeys.K("places", "all")); err == nil && ok {
				var payload cachedPlacesPayload
				if json.Unmarshal(raw, &payload) == nil && payload.Maps != nil {
					c.places, c.maps, c.at = payload.Places, payload.Maps, time.Now()
				}
			}
		}
		if c.maps == nil || time.Since(c.at) >= c.ttl {
			places, ms, err := s.buildPlacesList(ctx)
			if err != nil {
				return nil, nil, err
			}
			c.places, c.maps, c.at = places, ms, time.Now()
			if s.Cache != nil && s.Cache.IsRedis() {
				if raw, err := json.Marshal(cachedPlacesPayload{Places: places, Maps: ms}); err == nil {
					_ = s.Cache.Set(ctx, rkeys.K("places", "all"), raw, cache.TTLWithJitter(c.ttl, 0.15))
				}
			}
		}
	}
	out := make([]map[string]any, len(c.maps))
	for i, m := range c.maps {
		out[i] = maps.Clone(m)
	}
	return c.places, out, nil
}

// buildPlacesList loads every visible place and serialises it, fetching all
// vibe aggregates in one query rather than one query per place.
func (s *Server) buildPlacesList(ctx context.Context) ([]domain.Place, []map[string]any, error) {
	places, err := s.Store.Places(ctx)
	if err != nil {
		return nil, nil, err
	}
	ids := make([]string, len(places))
	for i, p := range places {
		ids[i] = p.ID
	}
	vibes, err := s.Store.VibeAggregates(ctx, ids)
	if err != nil {
		vibes = nil // best-effort, as placeJSON treats a vibe error
	}
	// Spotto's own ratings (reviews + post-visit card stars), best-effort.
	ratings, err := s.Store.GuestRatings(ctx, ids)
	if err != nil {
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
	return places, out, nil
}

// invalidatePlaces drops the cached /places list here and in Redis, so an
// admin's change to a spot shows on the next request. Other API instances
// (if any) catch up within their own TTL.
func (s *Server) invalidatePlaces(ctx context.Context) {
	if c := s.placesCache; c != nil {
		c.mu.Lock()
		c.maps, c.places, c.at = nil, nil, time.Time{}
		c.mu.Unlock()
	}
	if s.Cache != nil {
		_ = s.Cache.Del(ctx, rkeys.K("places", "all"))
	}
}
