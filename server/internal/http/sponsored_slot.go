package httpapi

import (
	"context"
	"log"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/spotto/server/internal/domain"
)

// Sponsored slot: paid places (Growth/Pro packages and promotions) are
// labelled and shown in their own slot, never moved up a ranked list. A
// relevance floor keeps low-quality or off-topic paid places out of the
// slot: those are served as ordinary, unlabelled places at the position
// they earned. Staff set the slot size, its place in the Spots feed and the
// floor at Ads > Sponsored slot (GET/PUT /admin/settings/sponsored-slot).

// sponsoredSlotTTL bounds how long a saved change takes to reach every API
// instance (the saving instance clears its copy at once).
const sponsoredSlotTTL = 30 * time.Second

type sponsoredSlotCache struct {
	mu  sync.Mutex
	at  time.Time
	cfg *domain.SponsoredSlotConfig
}

var sponsoredSlotCaches sync.Map // *Server -> *sponsoredSlotCache

func (s *Server) sponsoredSlotCache() *sponsoredSlotCache {
	c, _ := sponsoredSlotCaches.LoadOrStore(s, &sponsoredSlotCache{})
	return c.(*sponsoredSlotCache)
}

// sponsoredSlotConfig returns the saved config. On a database error it uses
// the last good copy, then the defaults, so /places never fails over it.
func (s *Server) sponsoredSlotConfig(ctx context.Context) domain.SponsoredSlotConfig {
	if s.Store == nil {
		return domain.SponsoredSlotDefaults()
	}
	c := s.sponsoredSlotCache()
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.cfg != nil && time.Since(c.at) < sponsoredSlotTTL {
		return *c.cfg
	}
	cfg, err := s.Store.SponsoredSlotSettings(ctx)
	if err != nil {
		log.Printf("sponsored slot: read settings: %v (using the last good copy or defaults)", err)
		if c.cfg != nil {
			return *c.cfg
		}
		return domain.SponsoredSlotDefaults()
	}
	c.cfg, c.at = &cfg, time.Now()
	return cfg
}

func (s *Server) invalidateSponsoredSlot() {
	c := s.sponsoredSlotCache()
	c.mu.Lock()
	c.cfg = nil
	c.mu.Unlock()
}

// publicSponsoredSlot is the part of the config the app needs, in GET
// /config's "app" block. The floor itself runs here, on /places and /match.
func publicSponsoredSlot(cfg domain.SponsoredSlotConfig) map[string]any {
	return map[string]any{"slots": cfg.Slots, "position": cfg.Position}
}

// placeIsSponsored reads a place's sponsored flag (isSponsored, or the older
// sponsored key).
func placeIsSponsored(m map[string]any) bool {
	if sp, _ := m["isSponsored"].(bool); sp {
		return true
	}
	sp, _ := m["sponsored"].(bool)
	return sp
}

// unsponsor serves a paid place as an ordinary one: no label, no slot.
func unsponsor(m map[string]any) {
	m["isSponsored"] = false
	m["sponsored"] = false
	delete(m, "sponsoredSlot")
	delete(m, "sponsoredSlotRank")
}

// sponsoredSignals reads what the floor needs from a place's JSON. match is
// the list's own match % for it (-1 when the list isn't ranked by match),
// which wins over any match % already on the map.
func sponsoredSignals(m map[string]any, match int) domain.SponsoredSignals {
	var s domain.SponsoredSignals
	if match >= 0 {
		s.HasMatch, s.MatchPercent = true, match
	} else if v, ok := asNumber(m["matchPercent"]); ok {
		s.HasMatch, s.MatchPercent = true, int(v)
	} else if v, ok := asNumber(m["vibeMatchPercent"]); ok {
		s.HasMatch, s.MatchPercent = true, int(v)
	}
	if v, ok := asNumber(m["distanceKm"]); ok {
		s.HasDistance, s.DistanceKm = true, v
	}
	// The rating source with the most reviews: the listed rating, or the
	// in-app guest rating.
	if r, ok := asNumber(m["rating"]); ok {
		if n, ok := asNumber(m["reviews"]); ok && n > 0 {
			s.Rating, s.Reviews = r, int(n)
		}
	}
	if avg, n, ok := guestRatingOf(m["guestRating"]); ok && n > s.Reviews {
		s.Rating, s.Reviews = avg, n
	}
	return s
}

// guestRatingOf reads a guestRating value, which is a domain.GuestRating
// when the list was built here and a JSON map when it came from Redis.
func guestRatingOf(v any) (avg float64, count int, ok bool) {
	switch g := v.(type) {
	case domain.GuestRating:
		return g.Avg, g.Count, g.Count > 0
	case *domain.GuestRating:
		if g != nil {
			return g.Avg, g.Count, g.Count > 0
		}
	case map[string]any:
		a, ok1 := asNumber(g["avg"])
		c, ok2 := asNumber(g["count"])
		if ok1 && ok2 && c > 0 {
			return a, int(c), true
		}
	}
	return 0, 0, false
}

func asNumber(v any) (float64, bool) {
	switch n := v.(type) {
	case float64:
		return n, true
	case float32:
		return float64(n), true
	case int:
		return float64(n), true
	case int64:
		return float64(n), true
	case int32:
		return float64(n), true
	}
	return 0, false
}

// ApplySponsoredSlot runs the relevance floor over a ranked list and leaves
// its order untouched. Paid places that pass keep their label, and the
// first cfg.Slots of them get sponsoredSlot=true and sponsoredSlotRank
// (1-based); paid places that fail are served as ordinary places. A place
// with a live profile boost (promotions.go) takes a slot ahead of other paid
// places; otherwise list order decides. Clients show labelled places in the
// separate slot, never inside the ranked list.
func ApplySponsoredSlot(out []map[string]any, cfg domain.SponsoredSlotConfig) {
	applySponsoredSlotAt(out, cfg, time.Now())
}

func applySponsoredSlotAt(out []map[string]any, cfg domain.SponsoredSlotConfig, now time.Time) {
	var boosted, rest []map[string]any
	for _, m := range out {
		if !placeIsSponsored(m) {
			continue
		}
		if ok, _ := cfg.SponsoredFloor(sponsoredSignals(m, -1)); !ok {
			unsponsor(m)
			continue
		}
		delete(m, "sponsoredSlot")
		delete(m, "sponsoredSlotRank")
		if placeBoostedAt(m, now) {
			boosted = append(boosted, m)
		} else {
			rest = append(rest, m)
		}
	}
	for i, m := range append(boosted, rest...) {
		if i >= cfg.Slots {
			break
		}
		m["sponsoredSlot"] = true
		m["sponsoredSlotRank"] = i + 1
	}
}

// placeBoostedAt reports whether the place doc carries a boost that hasn't
// run out, so a boost whose expiry job is late never outlives its days.
func placeBoostedAt(m map[string]any, now time.Time) bool {
	if b, _ := m["isBoosted"].(bool); !b {
		return false
	}
	until, _ := m["boostedUntil"].(string)
	t, err := time.Parse(time.RFC3339, until)
	return err == nil && t.After(now)
}

// applySponsoredFloorToMatches runs the floor over /match results, using
// each result's own match %. Order and scores are unchanged.
func applySponsoredFloorToMatches(results []matchResultJSON, cfg domain.SponsoredSlotConfig) {
	for _, res := range results {
		if res.Place == nil || !placeIsSponsored(res.Place) {
			continue
		}
		if ok, _ := cfg.SponsoredFloor(sponsoredSignals(res.Place, res.MatchPercent)); !ok {
			unsponsor(res.Place)
		}
	}
}

// registerSponsoredSlotAdminRoutes adds GET/PUT /admin/settings/sponsored-slot
// to the admin group (ads.view to read, ads.manage to change; writes are
// audit-logged).
func (s *Server) registerSponsoredSlotAdminRoutes(r chi.Router) {
	r.With(s.RequireAdminPermission(PermAdsView)).Get("/admin/settings/sponsored-slot", s.handleAdminSponsoredSlot)
	r.With(s.RequireAdminPermission(PermAdsManage)).Put("/admin/settings/sponsored-slot", s.handleAdminPutSponsoredSlot)
}

type adminSponsoredSlotSettings struct {
	Config   domain.SponsoredSlotConfig `json:"config"`
	Defaults domain.SponsoredSlotConfig `json:"defaults"`
}

// handleAdminSponsoredSlot: GET /admin/settings/sponsored-slot.
func (s *Server) handleAdminSponsoredSlot(w http.ResponseWriter, r *http.Request) {
	cfg, err := s.Store.SponsoredSlotSettings(r.Context())
	if err != nil {
		storeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, adminSponsoredSlotSettings{Config: cfg, Defaults: domain.SponsoredSlotDefaults()})
}

// handleAdminPutSponsoredSlot: PUT /admin/settings/sponsored-slot.
func (s *Server) handleAdminPutSponsoredSlot(w http.ResponseWriter, r *http.Request) {
	// Keys left out of the body keep their defaults.
	cfg := domain.SponsoredSlotDefaults()
	if !readJSON(w, r, &cfg) {
		return
	}
	if err := cfg.Validate(); err != nil {
		writeErr(w, http.StatusBadRequest, strings.ToUpper(err.Error()[:1])+err.Error()[1:]+".")
		return
	}
	before, err := s.Store.SponsoredSlotSettings(r.Context())
	if err != nil {
		storeErr(w, err)
		return
	}
	if err := s.Store.SetSponsoredSlotSettings(r.Context(), cfg); err != nil {
		storeErr(w, err)
		return
	}
	s.invalidateSponsoredSlot()
	s.logAdminAction(r.Context(), "settings.sponsored_slot", "settings", domain.SponsoredSlotSettingsKey, map[string]any{"from": before, "to": cfg})
	s.handleAdminSponsoredSlot(w, r)
}
