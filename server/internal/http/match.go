package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/spotto/server/internal/auth"
	"github.com/spotto/server/internal/domain"
	"github.com/spotto/server/internal/geo"
	"github.com/spotto/server/internal/matching"
	"github.com/spotto/server/internal/matchprofile"
	"github.com/spotto/server/internal/store/postgres"
	"github.com/spotto/server/internal/taxonomy"
	"github.com/spotto/server/internal/weather"
)

// The locals matching engine over HTTP (internal/matching): POST
// /api/v1/match scores the places around the user for the moment and
// returns the top results with a match %. Signed-in users are matched on
// their match profile (/me/match-profile); everyone else on the defaults.
// Staff tune the weights and search radius at /admin/settings/matching.

type matchRequest struct {
	Lat *float64 `json:"lat"`
	Lng *float64 `json:"lng"`
	// At is the target time (RFC 3339); empty = now.
	At         string   `json:"at"`
	Occasion   string   `json:"occasion"`
	Company    string   `json:"company"`
	BudgetTier int      `json:"budgetTier"`
	MustHave   []string `json:"mustHave"`
	BoostTags  []string `json:"boostTags"`
	// Just-now overrides from the app ("vegan tonight", "somewhere quiet"),
	// for this request only. Company and budgetTier above work the same way.
	Dietary []string `json:"dietary"`
	Energy  string   `json:"energy"` // "quiet" | "lively" | ""
}

type matchResultJSON struct {
	matching.Result
	Place map[string]any `json:"place"`
}

type matchResponse struct {
	Moment           matching.Moment   `json:"moment"`
	RadiusKm         float64           `json:"radiusKm"`
	Considered       int               `json:"considered"`
	Results          []matchResultJSON `json:"results"`
	ProfileUsed      string            `json:"profileUsed"` // "match_profile" | "defaults"
	FallbackModeName string            `json:"fallbackModeName"`
	// BudgetRelaxed: too few places, so the budget filter was relaxed by a
	// tier; those places are labelled Closest option.
	BudgetRelaxed bool `json:"budgetRelaxed"`
}

// Planning ahead is allowed up to a week; the past only by a few minutes
// (clock skew).
const (
	matchMaxAhead  = 7 * 24 * time.Hour
	matchMaxBehind = 10 * time.Minute
	// matchRainWindow: rain only counts when the target time is this close
	// (spec: skip the weather adjustment unless target_time is within 1 hour).
	matchRainWindow = time.Hour
	matchRainLookup = 1500 * time.Millisecond
)

// optionalAuth sets the caller's claims when a valid session token is sent
// and carries on signed out otherwise (a bad token is treated as none).
func (s *Server) optionalAuth(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := r.Header.Get("Authorization")
		if h == "" {
			next.ServeHTTP(w, r)
			return
		}
		c, err := s.Tokens.ParseBearer(h)
		if err != nil {
			next.ServeHTTP(w, r)
			return
		}
		version, live, err := s.Store.TokenState(r.Context(), c.Subject, c.SessionID)
		if err != nil && !errors.Is(err, postgres.ErrNotFound) {
			log.Printf("match: check session user=%s (answering as signed out): %v", c.Subject, err)
		}
		if err != nil || version != c.TokenVersion || !live {
			next.ServeHTTP(w, r)
			return
		}
		next.ServeHTTP(w, r.WithContext(auth.WithClaims(r.Context(), c)))
	})
}

func validMatchEnergy(e string) bool {
	return e == "" || e == matching.EnergyQuiet || e == matching.EnergyLively
}

// handleMatch: POST /api/v1/match.
func (s *Server) handleMatch(w http.ResponseWriter, r *http.Request) {
	var req matchRequest
	if !readJSON(w, r, &req) {
		return
	}
	ctx := r.Context()
	now := time.Now()
	target := now
	if req.At != "" {
		t, err := time.Parse(time.RFC3339, req.At)
		if err != nil {
			writeErr(w, http.StatusBadRequest, "The time must be a date and time like 2026-12-23T18:30:00+05:30.")
			return
		}
		if t.Before(now.Add(-matchMaxBehind)) || t.After(now.Add(matchMaxAhead)) {
			writeErr(w, http.StatusBadRequest, "Pick a time from now to a week ahead.")
			return
		}
		target = t
	}
	if (req.Lat == nil) != (req.Lng == nil) {
		writeErr(w, http.StatusBadRequest, "Send both lat and lng, or neither.")
		return
	}
	if req.Lat != nil && !validLatLng(*req.Lat, *req.Lng) {
		writeErr(w, http.StatusBadRequest, "That location is out of range. Check lat and lng.")
		return
	}
	if !validMatchEnergy(req.Energy) {
		writeErr(w, http.StatusBadRequest, "Energy must be quiet, lively or left empty.")
		return
	}

	resp, err := s.runMatch(ctx, req, target)
	if err != nil {
		storeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, resp)
}

// runMatch scores the places around req's location (or the profile's home
// area) for target and builds the response. req must already be validated.
// Voice search calls it too.
func (s *Server) runMatch(ctx context.Context, req matchRequest, target time.Time) (matchResponse, error) {
	now := time.Now()
	cfg, err := s.Store.MatchSettings(ctx)
	if err != nil {
		log.Printf("match: read settings: %v (using defaults)", err)
		cfg = matching.Defaults()
	}

	profile, used := matchprofile.Defaults(), "defaults"
	if c := auth.FromContext(ctx); c != nil && c.Subject != "" {
		row, err := s.Store.MatchProfile(ctx, c.Subject)
		switch {
		case err == nil:
			profile, used = row.Profile, "match_profile"
		case !errors.Is(err, postgres.ErrNotFound):
			return matchResponse{}, err
		}
	}

	in := matching.MomentInput{
		TargetTime: target,
		Occasion:   knownOfKind(req.Occasion, taxonomy.KindOccasion),
		Company:    knownOfKind(req.Company, taxonomy.KindCompany),
		MustHave:   filterOfKind(req.MustHave, taxonomy.KindFact),
		BoostTags:  taxonomy.FilterKnown(req.BoostTags),
		Dietary:    filterOfKind(req.Dietary, taxonomy.KindDietary),
	}
	if validMatchEnergy(req.Energy) {
		in.Energy = req.Energy
	}
	if req.BudgetTier >= 1 && req.BudgetTier <= 4 {
		in.BudgetTier = req.BudgetTier
	}
	if req.Lat != nil {
		in.Lat, in.Lng = *req.Lat, *req.Lng
	} else if a, ok := taxonomy.Area(profile.HomeArea); ok {
		in.Lat, in.Lng = a.Lat, a.Lng
	} else if a, ok := taxonomy.Area(matchprofile.DefaultHomeArea); ok {
		in.Lat, in.Lng = a.Lat, a.Lng
	}
	if cfg.WeatherEnabled && target.Sub(now).Abs() <= matchRainWindow {
		in.Rain = s.rainingNear(ctx, in.Lat, in.Lng)
	}

	cands, maps, err := s.matchCandidates(ctx, in.Lat, in.Lng, cfg.MaxRadiusKm())
	if err != nil {
		return matchResponse{}, fmt.Errorf("load match candidates: %w", err)
	}
	if c := auth.FromContext(ctx); c != nil {
		s.tasteBlend(ctx, c.Subject, cands, maps) // taste.go
	}
	out := matching.Run(cands, in, matchingProfile(profile), cfg)

	resp := matchResponse{
		Moment: out.Moment, RadiusKm: out.RadiusKm, Considered: out.Considered,
		Results: make([]matchResultJSON, 0, len(out.Results)), ProfileUsed: used,
		FallbackModeName: matching.FallbackModeName, BudgetRelaxed: out.BudgetRelaxed,
	}
	for _, res := range out.Results {
		place := maps[res.PlaceID]
		if place != nil {
			place["distanceKm"] = res.DistanceKm
		}
		resp.Results = append(resp.Results, matchResultJSON{Result: res, Place: place})
	}
	applySponsoredFloorToMatches(resp.Results, s.sponsoredSlotConfig(ctx))
	return resp, nil
}

func knownOfKind(id, kind string) string {
	id = strings.TrimSpace(id)
	if taxonomy.Kind(id) == kind && taxonomy.Has(id) {
		return id
	}
	return ""
}

func filterOfKind(ids []string, kind string) []string {
	out := []string{}
	for _, id := range taxonomy.FilterKnown(ids) {
		if taxonomy.Kind(id) == kind {
			out = append(out, id)
		}
	}
	return out
}

// matchingProfile is the part of a match profile matching reads.
func matchingProfile(p matchprofile.Profile) matching.Profile {
	return matching.Profile{
		Energy: p.Energy, Style: p.Style, Crowd: p.Crowd,
		Affinity: p.Affinity, LearnedAffinity: p.LearnedAffinity,
		BudgetTier: p.BudgetTier, Dietary: p.Dietary, Alcohol: p.Alcohol,
		Values: p.Values, DefaultCompany: p.DefaultCompany, MustHaves: p.MustHaves,
		SliderDrift: p.SliderDrift, OccasionPicks: p.OccasionPicks,
	}
}

// rainingNear reports rain now or within the hour at lat/lng, from the
// shared weather cache. Any failure counts as no rain.
func (s *Server) rainingNear(ctx context.Context, lat, lng float64) bool {
	if s.MatchRain != nil {
		return s.MatchRain(ctx, lat, lng)
	}
	ctx, cancel := context.WithTimeout(ctx, matchRainLookup)
	defer cancel()
	snap, _, err := s.getOrFetchWeather(ctx, lat, lng)
	if err != nil {
		log.Printf("match: weather lookup (assuming no rain): %v", err)
	}
	if err != nil || snap == nil {
		return false
	}
	return rainSoon(snap, time.Now())
}

func rainSoon(snap *weather.Snapshot, now time.Time) bool {
	if snap.Now.Condition == "rainy" {
		return true
	}
	for _, h := range snap.Hourly {
		if h.Time.After(now.Add(matchRainWindow)) {
			break
		}
		if !h.Time.Before(now.Add(-matchRainWindow)) && h.Condition == "rainy" {
			return true
		}
	}
	return false
}

// matchVendorProfile is what matching reads from a vendor's profile JSON.
type matchVendorProfile struct {
	vendorProfileDoc
	Facts          []string `json:"facts"`
	Cuisines       []string `json:"cuisines"`
	DietaryOptions []string `json:"dietaryOptions"`
	Values         []string `json:"values"`
	SpendPerPerson *int     `json:"spendPerPerson"`
}

// matchCandidates loads the nearest visible places within maxKm (straight
// line) of lat/lng, at most MatchMaxCandidates of them, as matching
// candidates, with its vendor's modes, facts,
// running deals and in-app ratings. It also returns the places'
// traveller JSON by place ID, for the response.
func (s *Server) matchCandidates(ctx context.Context, lat, lng, maxKm float64) ([]matching.Candidate, map[string]map[string]any, error) {
	// Only the nearest spots within maxKm, read from the geo index, so the
	// cost stays the same however many spots there are.
	places, err := s.Store.PlacesNear(ctx, postgres.PlacesNearQuery{
		HasLoc: true, Lat: lat, Lng: lng, MaxKm: maxKm,
		Limit: s.MatchMaxCandidates, WithEmbedding: true,
	})
	if err != nil {
		return nil, nil, err
	}
	maps := s.placesJSON(ctx, places)
	byID := make(map[string]map[string]any, len(maps))
	for _, m := range maps {
		if id, _ := m["id"].(string); id != "" {
			byID[id] = m
		}
	}

	var nearby []matchNear
	for _, p := range places {
		m := byID[p.ID]
		if m == nil {
			continue
		}
		pLat, ok1 := m["lat"].(float64)
		pLng, ok2 := m["lng"].(float64)
		if !ok1 || !ok2 || (pLat == 0 && pLng == 0) || geo.HaversineKm(lat, lng, pLat, pLng) > maxKm {
			continue
		}
		nearby = append(nearby, matchNear{p, m, pLat, pLng})
	}
	out, err := s.candidatesFor(ctx, nearby)
	if err != nil {
		return nil, nil, err
	}
	return out, byID, nil
}

// matchNear is one place to turn into a matching candidate: the place, its
// traveller JSON and its position (0, 0 when it has none).
type matchNear struct {
	p   domain.Place
	m   map[string]any
	lat float64
	lng float64
}

// candidatesFor builds matching candidates for these places, with their
// vendors' modes, facts, running deals and in-app ratings.
func (s *Server) candidatesFor(ctx context.Context, nearby []matchNear) ([]matching.Candidate, error) {
	vendorIDs, placeIDs := []string{}, []string{}
	for _, n := range nearby {
		placeIDs = append(placeIDs, n.p.ID)
		if n.p.VendorID != nil && *n.p.VendorID != "" {
			vendorIDs = append(vendorIDs, *n.p.VendorID)
		}
	}
	vendors, err := s.Store.VendorsByIDs(ctx, vendorIDs)
	if err != nil {
		return nil, err
	}
	modes, err := s.Store.VendorModesFor(ctx, vendorIDs)
	if err != nil {
		return nil, err
	}
	offers, err := s.Store.RunningOffersByVendors(ctx, vendorIDs)
	if err != nil {
		return nil, err
	}
	ratings, err := s.Store.PlaceRatingStats(ctx, placeIDs)
	if err != nil {
		return nil, err
	}
	verified, err := s.verifiedFacts(ctx, vendorIDs)
	if err != nil {
		return nil, err
	}

	out := make([]matching.Candidate, 0, len(nearby))
	for _, n := range nearby {
		category, _ := n.m["categoryId"].(string)
		c := matching.Candidate{PlaceID: n.p.ID, Name: n.p.Name, Lat: n.lat, Lng: n.lng, Live: true}
		if st, ok := ratings[n.p.ID]; ok {
			c.RatingSum, c.RatingCount = st.Sum, st.Count
		}
		spend := placeSpend(n.m)
		v, hasVendor := domain.Vendor{}, false
		if n.p.VendorID != nil && *n.p.VendorID != "" {
			v, hasVendor = vendors[*n.p.VendorID]
		}
		if hasVendor {
			c.VendorID = v.ID
			c.Live = v.Status == domain.VendorApproved
			var prof matchVendorProfile
			_ = json.Unmarshal(orEmpty(v.Profile), &prof)
			c.PlaceFacts = placeFactsFrom(prof)
			c.Cuisines = taxonomy.FilterKnown(prof.Cuisines)
			c.Dietary = taxonomy.FilterKnown(prof.DietaryOptions)
			c.Values = taxonomy.FilterKnown(prof.Values)
			c.Modes = modes[v.ID]
			c.VerifiedFacts = filterOfKind(verified[v.ID], taxonomy.KindFact)
			c.Deals = matchDeals(offers[v.ID])
			if prof.SpendPerPerson != nil && *prof.SpendPerPerson > 0 {
				spend = *prof.SpendPerPerson
			}
			doc := prof.vendorProfileDoc
			c.OpenAt = func(t time.Time) (bool, bool) {
				if !hasOpeningHours(doc) {
					return false, false
				}
				_, _, open := openWindowAt(doc, t)
				return open, true
			}
			if category == "" {
				category = v.Category
			}
		} else {
			c.PlaceFacts = placeDataFacts(n.m)
			openNow, known := n.m["openNow"].(bool)
			c.OpenAt = func(time.Time) (bool, bool) { return openNow, known }
		}
		fb := matching.FallbackMode(category, spend)
		c.Fallback = &fb
		out = append(out, c)
	}
	s.applyGuestVibe(ctx, out) // engine_events.go: post-visit vibe correction
	return out, nil
}

// verifiedFactStore is the field-verification read (vendor_fact_checks).
// It is looked up on the store rather than called directly so matching
// builds before field verification is merged; until then no fact is
// verified and every must-have removes every place.
type verifiedFactStore interface {
	VerifiedFactIDsByVendor(ctx context.Context, vendorIDs []string) (map[string][]string, error)
}

// verifiedFacts: the feat_* the field team verified, by vendor ID.
func (s *Server) verifiedFacts(ctx context.Context, vendorIDs []string) (map[string][]string, error) {
	if s.MatchVerifiedFacts != nil {
		return s.MatchVerifiedFacts(ctx, vendorIDs)
	}
	if vs, ok := any(s.Store).(verifiedFactStore); ok && len(vendorIDs) > 0 {
		return vs.VerifiedFactIDsByVendor(ctx, vendorIDs)
	}
	return nil, nil
}

func hasOpeningHours(doc vendorProfileDoc) bool {
	for _, d := range doc.Hours {
		if d.Closed || (d.Open != "" && d.Close != "") {
			return true
		}
	}
	return false
}

// placeFactsFrom: the vendor's place-level feat_* facts, plus Wi-Fi and sea
// view from their own profile fields.
func placeFactsFrom(p matchVendorProfile) []string {
	ids := append([]string{}, p.Facts...)
	if p.Wifi != nil && p.Wifi.Enabled {
		ids = append(ids, "feat_wifi")
	}
	if p.SeaView {
		ids = append(ids, "feat_sea_view")
	}
	return filterOfKind(ids, taxonomy.KindFact)
}

// placeDataFacts: what a place without a vendor tells about itself.
func placeDataFacts(m map[string]any) []string {
	var ids []string
	if b, _ := m["seaView"].(bool); b {
		ids = append(ids, "feat_sea_view")
	}
	if wifi, ok := m["wifi"].(map[string]any); ok {
		if score, _ := wifi["score"].(float64); score >= 3 {
			ids = append(ids, "feat_wifi")
		}
	}
	if b, _ := m["wheelchairAccessible"].(bool); b {
		ids = append(ids, "feat_wheelchair")
	}
	return filterOfKind(ids, taxonomy.KindFact)
}

// placeSpend is a place's numeric cost (LKR per person) when it has one.
func placeSpend(m map[string]any) int {
	if c, ok := m["cost"].(float64); ok && c > 0 {
		return int(c)
	}
	return 0
}

var firstNumber = regexp.MustCompile(`\d[\d,]*(\.\d+)?`)

// offerNumber reads the first number in an offer's value ("20% off" → 20,
// "Rs 1,000 off" → 1000).
func offerNumber(v string) float64 {
	n := firstNumber.FindString(v)
	if n == "" {
		return 0
	}
	f, _ := strconv.ParseFloat(strings.ReplaceAll(n, ",", ""), 64)
	return f
}

func matchDeals(offers []domain.Offer) []matching.Deal {
	out := make([]matching.Deal, 0, len(offers))
	for _, o := range offers {
		d := matching.Deal{ID: o.ID, Title: o.Title, Type: o.Type, StartsAt: o.StartsAt, EndsAt: o.EndsAt}
		switch o.Type {
		case "Percentage":
			d.Percent = offerNumber(o.Value)
		case "Amount":
			d.Amount = offerNumber(o.Value)
		}
		out = append(out, d)
	}
	return out
}

// Admin: the matching settings.

type adminMatchSettings struct {
	Config   matching.Config `json:"config"`
	Defaults matching.Config `json:"defaults"`
}

// handleAdminMatchSettings: GET /admin/settings/matching.
func (s *Server) handleAdminMatchSettings(w http.ResponseWriter, r *http.Request) {
	cfg, err := s.Store.MatchSettings(r.Context())
	if err != nil {
		storeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, adminMatchSettings{Config: cfg, Defaults: matching.Defaults()})
}

// handleAdminPutMatchSettings: PUT /admin/settings/matching (super-admins:
// it changes every user's results at once). The whole config is sent.
func (s *Server) handleAdminPutMatchSettings(w http.ResponseWriter, r *http.Request) {
	var cfg matching.Config
	if !readJSON(w, r, &cfg) {
		return
	}
	if err := cfg.Validate(); err != nil {
		writeErr(w, http.StatusBadRequest, asSentence(err.Error())) // validation text, written for the admin
		return
	}
	before, err := s.Store.MatchSettings(r.Context())
	if err != nil {
		storeErr(w, err)
		return
	}
	if err := s.Store.SetMatchSettings(r.Context(), cfg); err != nil {
		storeErr(w, err)
		return
	}
	s.logAdminAction(r.Context(), "settings.matching", "settings", matching.SettingsKey, map[string]any{"from": before, "to": cfg})
	s.handleAdminMatchSettings(w, r)
}
