package httpapi

import (
	"log"
	"net/http"
	"strconv"
	"strings"
	"unicode"

	"github.com/spotto/server/internal/auth"
	"github.com/spotto/server/internal/domain"
	"github.com/spotto/server/internal/store/postgres"
)

// searchIntentWords map words people add to a search ("Sigiriya audio
// guide", "Galle stories") to the content types they mean. They steer the
// ranking instead of having to match text.
var searchIntentWords = map[string][]string{
	"audio":       {domain.ContentAudio},
	"audioguide":  {domain.ContentAudio},
	"audiobook":   {domain.ContentAudio},
	"audiobooks":  {domain.ContentAudio},
	"listen":      {domain.ContentAudio},
	"podcast":     {domain.ContentAudio},
	"story":       {domain.ContentAudio, domain.ContentBlog},
	"stories":     {domain.ContentAudio, domain.ContentBlog},
	"history":     {domain.ContentAudio, domain.ContentBlog},
	"blog":        {domain.ContentBlog},
	"blogs":       {domain.ContentBlog},
	"article":     {domain.ContentBlog},
	"articles":    {domain.ContentBlog},
	"guide":       {domain.ContentAudio, domain.ContentGuide},
	"guides":      {domain.ContentAudio, domain.ContentGuide},
	"itinerary":   {domain.ContentItinerary},
	"itineraries": {domain.ContentItinerary},
	"tip":         {domain.ContentTip},
	"tips":        {domain.ContentTip},
}

// Filler words dropped from a search.
var searchStopWords = map[string]bool{"the": true, "a": true, "an": true, "of": true, "in": true, "at": true, "to": true, "for": true, "and": true, "about": true, "near": true, "me": true}

// parseSearch splits a query into the words to match and the content types
// it asked for.
func parseSearch(q string) (terms, types []string) {
	words := strings.FieldsFunc(strings.ToLower(q), func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) })
	seen := map[string]bool{}
	for _, w := range words {
		if t, ok := searchIntentWords[w]; ok {
			for _, ty := range t {
				if !seen[ty] {
					seen[ty] = true
					types = append(types, ty)
				}
			}
			continue
		}
		if searchStopWords[w] || len(w) < 2 {
			continue
		}
		terms = append(terms, w)
	}
	if len(terms) > 6 {
		terms = terms[:6]
	}
	return terms, types
}

// handleSearch is the app's one search box: places (ids, which the app
// already has loaded), live content with its price and whether the user
// owns it, and the parsed query so the app can label what it searched.
// Sponsored results come from GET /ads?placement=search.
func (s *Server) handleSearch(w http.ResponseWriter, r *http.Request) {
	c := auth.FromContext(r.Context())
	q := r.URL.Query()
	raw := strings.TrimSpace(q.Get("q"))
	if len(raw) > 100 {
		raw = raw[:100]
	}
	terms, types := parseSearch(raw)
	if len(terms) == 0 && len(types) == 0 {
		writeJSON(w, http.StatusOK, map[string]any{"places": []string{}, "placeItems": []map[string]any{}, "content": []domain.ContentItem{}, "terms": []string{}, "types": []string{}})
		return
	}
	cs := postgres.ContentSearch{Terms: terms, Types: types, Limit: 20}
	if lat, err := strconv.ParseFloat(q.Get("lat"), 64); err == nil {
		if lng, err := strconv.ParseFloat(q.Get("lng"), 64); err == nil && !(lat == 0 && lng == 0) {
			cs.Lat, cs.Lng = &lat, &lng
		}
	}
	content, err := s.Store.SearchContent(r.Context(), cs)
	if err != nil {
		storeErr(w, err)
		return
	}
	// "Sigiriya audio guide" is about content; places only when there are
	// words left to match.
	// Word matches first, then places found by meaning (search_ai.go),
	// which add nothing when AI search is off or fails.
	places := []string{}
	if len(terms) > 0 {
		if places, err = s.Store.SearchPlaceIDs(r.Context(), terms, 20, s.SearchCandidates); err != nil {
			storeErr(w, err)
			return
		}
		places = mergeSearchPlaces(places, s.searchPlacesByMeaning(r.Context(), terms, 20), 20)
	}
	// Counted for vendors' "What people look for" insights, without who
	// searched (see vendor_insights.go).
	s.logSearch(r.Context(), raw, cs.Lat, cs.Lng, places)
	if terms == nil {
		terms = []string{}
	}
	if types == nil {
		types = []string{}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"places":     places,
		"placeItems": s.searchPlaceItems(r, places),
		"content":    s.listContentForViewer(r.Context(), c, content),
		"terms":      terms,
		"types":      types,
	})
}

// searchPlaceItems is each found place in full, in the order found, as the
// spot list sends it. The app shows a place from here when it hasn't loaded
// that place's page of the spot list, which is most places once there are
// more than one page of them. "places" still carries the ids alone, for
// app versions that read only those.
func (s *Server) searchPlaceItems(r *http.Request, ids []string) []map[string]any {
	out := []map[string]any{}
	if len(ids) == 0 {
		return out
	}
	places, err := s.Store.PlacesByIDs(r.Context(), ids)
	if err != nil {
		log.Printf("search: load found places: %v", err)
		return out
	}
	vibes, err := s.Store.VibeAggregates(r.Context(), ids)
	if err != nil {
		log.Printf("search: load vibe aggregates for %d places failed, showing without vibes: %v", len(ids), err)
		vibes = nil // best-effort, as the spot list treats it
	}
	for _, p := range places {
		var vibe *domain.VibeAggregate
		if v, ok := vibes[p.ID]; ok {
			vibe = &v
		}
		out = append(out, s.placeJSONWithVibe(p, vibe))
	}
	return out
}
