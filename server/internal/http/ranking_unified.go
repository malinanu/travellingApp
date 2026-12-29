package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"strconv"
	"strings"

	"github.com/go-chi/chi/v5"

	"github.com/spotto/server/internal/auth"
	"github.com/spotto/server/internal/domain"
	"github.com/spotto/server/internal/matching"
	"github.com/spotto/server/internal/matchprofile"
	"github.com/spotto/server/internal/recommend"
	"github.com/spotto/server/internal/store/postgres"
	"github.com/spotto/server/internal/taxonomy"
)

// One scoring path: the /places "vibe" sort, semantic search (/places/search)
// and the Local Guide's search_places order their places with the matching
// engine's Stage 3 score (matching.RankPlaces) and the same weights as
// /match. Staff can switch back to the old recommend ranking at
// /admin/settings/ranking (platform_settings "ranking_unified", default on).

// rankingConfig is the saved switch and search blend; the defaults (on) when
// it can't be read.
func (s *Server) rankingConfig(ctx context.Context) matching.RankingConfig {
	cfg, err := s.Store.RankingSettings(ctx)
	if err != nil {
		log.Printf("ranking: read settings: %v (using defaults)", err)
		return matching.RankingDefaults()
	}
	return cfg
}

// rankingProfile is the caller's match profile, or the defaults when they
// are signed out, have none, or it can't be read (a list never fails over
// the profile). used is "match_profile" or "defaults", as /match reports.
func (s *Server) rankingProfile(ctx context.Context) (matching.Profile, string) {
	if c := auth.FromContext(ctx); c != nil && c.Subject != "" {
		row, err := s.Store.MatchProfile(ctx, c.Subject)
		if err == nil {
			return matchingProfile(row.Profile), "match_profile"
		}
		if !errors.Is(err, postgres.ErrNotFound) {
			log.Printf("ranking: read match profile: %v (using defaults)", err)
		}
	}
	return matchingProfile(matchprofile.Defaults()), "defaults"
}

// engineRank scores these places with the engine. maps holds each place's
// traveller JSON by ID; a place missing from it is read from its own Data.
func (s *Server) engineRank(ctx context.Context, places []domain.Place, maps map[string]map[string]any, p matching.Profile, opt matching.RankOptions) ([]matching.Ranked, error) {
	cfg, err := s.Store.MatchSettings(ctx)
	if err != nil {
		log.Printf("ranking: read match settings: %v (using defaults)", err)
		cfg = matching.Defaults()
	}
	nearby := make([]matchNear, 0, len(places))
	for _, pl := range places {
		m := maps[pl.ID]
		if m == nil {
			m = placeDataMap(pl)
		}
		lat, _ := m["lat"].(float64)
		lng, _ := m["lng"].(float64)
		nearby = append(nearby, matchNear{p: pl, m: m, lat: lat, lng: lng})
	}
	cands, err := s.candidatesFor(ctx, nearby)
	if err != nil {
		return nil, err
	}
	return matching.RankPlaces(cands, p, cfg, opt), nil
}

// placeDataMap is a place's Data as a map with its category filled in, the
// part of the traveller JSON matching reads.
func placeDataMap(p domain.Place) map[string]any {
	m := map[string]any{}
	if err := json.Unmarshal(p.Data, &m); err != nil && len(p.Data) > 0 {
		log.Printf("ranking: place data can't be read, ranking it without (place_id=%s): %v", p.ID, err)
	}
	normalizePlaceCategory(m)
	return m
}

// rankingBoostTags: the styles/interests a list request names that are
// taxonomy tags (int_*, vibe tags, ...) count as this request's boost tags,
// as /match's boostTags do. Free-text styles ("nomad") are ignored.
func rankingBoostTags(r *http.Request) []string {
	var ids []string
	for _, k := range []string{"styles", "interests"} {
		if v := r.URL.Query().Get(k); v != "" {
			for _, id := range strings.Split(v, ",") {
				ids = append(ids, strings.TrimSpace(id))
			}
		}
	}
	return taxonomy.FilterKnown(ids)
}

// setEngineMatch adds the engine's match to a place's JSON. The old vibe
// badge fields carry the engine's % and label when the ranking is personal
// (a match profile or boost tags), so the app's existing badge shows it.
func setEngineMatch(m map[string]any, rk matching.Ranked, personal bool) {
	m["matchPercent"] = rk.MatchPercent
	m["matchLabel"] = rk.LabelText
	if personal {
		m["vibeMatchPercent"] = rk.MatchPercent
		if rk.MatchPercent >= 65 {
			m["vibeBadge"] = rk.LabelText
		}
	}
}

// unifiedVibeSort orders /places?sort=vibe with the engine. ok is false
// when the switch is off or ranking failed: the caller then uses the old
// vibe sort.
func (s *Server) unifiedVibeSort(r *http.Request, places []domain.Place, out []map[string]any, lat, lng float64, hasLoc bool, radiusKm float64) ([]map[string]any, bool) {
	ctx := r.Context()
	if !s.rankingConfig(ctx).Enabled {
		return nil, false
	}
	byID := make(map[string]domain.Place, len(places))
	for _, p := range places {
		byID[p.ID] = p
	}
	list := make([]domain.Place, 0, len(out))
	maps := make(map[string]map[string]any, len(out))
	var rest []map[string]any
	for _, m := range out {
		id, _ := m["id"].(string)
		p, ok := byID[id]
		if !ok {
			rest = append(rest, m)
			continue
		}
		list = append(list, p)
		maps[id] = m
	}
	profile, used := s.rankingProfile(ctx)
	boost := rankingBoostTags(r)
	ranked, err := s.engineRank(ctx, list, maps, profile, matching.RankOptions{
		Lat: lat, Lng: lng, HasLocation: hasLoc, RadiusKm: radiusKm,
		BoostTags: boost,
	})
	if err != nil {
		log.Printf("places: unified vibe sort: %v (using the old sort)", err)
		return nil, false
	}
	personal := used == "match_profile" || len(boost) > 0
	sorted := make([]map[string]any, 0, len(out))
	for _, rk := range ranked {
		m := maps[rk.PlaceID]
		setEngineMatch(m, rk, personal)
		sorted = append(sorted, m)
	}
	return append(sorted, rest...), true
}

// searchMaxResults is how many semantic search results come back, as before.
const searchMaxResults = 10

// unifiedSearch ranks semantic search results with the engine, keeping the
// query's vector relevance as part of the score. ok is false when the
// switch is off or ranking failed.
func (s *Server) unifiedSearch(r *http.Request, places []domain.Place, query []float64) ([]map[string]any, bool) {
	ctx := r.Context()
	rc := s.rankingConfig(ctx)
	if !rc.Enabled {
		return nil, false
	}
	rel := make(map[string]float64, len(places))
	for _, p := range places {
		if v, ok := matching.SemanticRelevance(query, p.Embedding); ok {
			rel[p.ID] = v
		}
	}
	opt := matching.RankOptions{Relevance: rel, RelevanceWeight: rc.SearchRelevanceWeight}
	lat, latErr := strconv.ParseFloat(r.URL.Query().Get("lat"), 64)
	lng, lngErr := strconv.ParseFloat(r.URL.Query().Get("lng"), 64)
	if latErr == nil && lngErr == nil && validLatLng(lat, lng) && (lat != 0 || lng != 0) {
		opt.Lat, opt.Lng, opt.HasLocation = lat, lng, true
	}
	boost := rankingBoostTags(r)
	opt.BoostTags = boost
	profile, used := s.rankingProfile(ctx)
	ranked, err := s.engineRank(ctx, places, nil, profile, opt)
	if err != nil {
		log.Printf("search places: unified ranking: %v (using the old ranking)", err)
		return nil, false
	}
	byID := make(map[string]domain.Place, len(places))
	for _, p := range places {
		byID[p.ID] = p
	}
	personal := used == "match_profile" || len(boost) > 0
	out := make([]map[string]any, 0, searchMaxResults)
	for i, rk := range ranked {
		if i >= searchMaxResults {
			break
		}
		if rk.Score <= rc.SearchMinScore {
			continue
		}
		m := s.placeJSON(ctx, byID[rk.PlaceID])
		m["semanticScore"] = rk.Score
		m["relevance"] = rk.Relevance
		m["matchReasons"] = rk.ReasonTexts
		setEngineMatch(m, rk, personal)
		out = append(out, m)
	}
	return out, true
}

// unifiedGuideOrder re-orders the Local Guide's search_places results with
// the engine. recommend.Rank still does the guide's filters (category,
// open now, price ceiling, ...) and writes the reasons the model is given;
// only the order and score change. Unchanged when the switch is off or
// ranking failed.
func (s *Server) unifiedGuideOrder(ctx context.Context, ranked []recommend.Scored, loc guideLocation, query []float64, weather string) []recommend.Scored {
	if len(ranked) < 2 {
		return ranked
	}
	rc := s.rankingConfig(ctx)
	if !rc.Enabled {
		return ranked
	}
	places := make([]domain.Place, len(ranked))
	byID := make(map[string]recommend.Scored, len(ranked))
	for i, sc := range ranked {
		places[i] = sc.Place
		byID[sc.Place.ID] = sc
	}
	opt := matching.RankOptions{
		Lat: loc.Lat, Lng: loc.Lng, HasLocation: loc.Known && (loc.Lat != 0 || loc.Lng != 0),
		Rain: weather == "rainy",
	}
	if len(query) > 0 {
		opt.Relevance = map[string]float64{}
		for _, p := range places {
			if v, ok := matching.SemanticRelevance(query, p.Embedding); ok {
				opt.Relevance[p.ID] = v
			}
		}
		opt.RelevanceWeight = rc.SearchRelevanceWeight
	}
	profile, _ := s.rankingProfile(ctx)
	order, err := s.engineRank(ctx, places, nil, profile, opt)
	if err != nil {
		log.Printf("guide: unified ranking: %v (using the old order)", err)
		return ranked
	}
	out := make([]recommend.Scored, 0, len(order))
	for _, rk := range order {
		sc := byID[rk.PlaceID]
		sc.Score = rk.Score
		out = append(out, sc)
	}
	return out
}

// Admin: the unified ranking switch and search blend.

type adminRankingSettings struct {
	Config   matching.RankingConfig `json:"config"`
	Defaults matching.RankingConfig `json:"defaults"`
}

// registerRankingAdminRoutes adds GET/PUT /admin/settings/ranking to the
// admin group (settings.view to read, settings.edit to change; writes are
// audit-logged).
func (s *Server) registerRankingAdminRoutes(r chi.Router) {
	r.With(s.RequireAdminPermission("settings.view")).Get("/admin/settings/ranking", s.handleAdminRankingSettings)
	r.With(s.RequireAdminPermission("settings.edit")).Put("/admin/settings/ranking", s.handleAdminPutRankingSettings)
}

// handleAdminRankingSettings: GET /admin/settings/ranking.
func (s *Server) handleAdminRankingSettings(w http.ResponseWriter, r *http.Request) {
	cfg, err := s.Store.RankingSettings(r.Context())
	if err != nil {
		storeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, adminRankingSettings{Config: cfg, Defaults: matching.RankingDefaults()})
}

// handleAdminPutRankingSettings: PUT /admin/settings/ranking.
func (s *Server) handleAdminPutRankingSettings(w http.ResponseWriter, r *http.Request) {
	// Keys left out of the body keep their defaults.
	cfg := matching.RankingDefaults()
	if !readJSON(w, r, &cfg) {
		return
	}
	if err := cfg.Validate(); err != nil {
		writeErr(w, http.StatusBadRequest, strings.ToUpper(err.Error()[:1])+err.Error()[1:]+".")
		return
	}
	before, err := s.Store.RankingSettings(r.Context())
	if err != nil {
		storeErr(w, err)
		return
	}
	if err := s.Store.SetRankingSettings(r.Context(), cfg); err != nil {
		storeErr(w, err)
		return
	}
	s.logAdminAction(r.Context(), "settings.ranking", "settings", matching.RankingSettingsKey, map[string]any{"from": before, "to": cfg})
	s.handleAdminRankingSettings(w, r)
}
