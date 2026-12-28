package httpapi

// AI search for the app's search box (GET /search). The words people type
// still find places by name and description; on top of that, the query's
// meaning finds places that never use those words ("latte" finds cafes,
// "stretch" finds yoga studios), by comparing the query's Gemini embedding
// with each place's.
//
// Word matches come first, since a place whose name is what was typed is
// the one most people want, then places found by meaning. When AI search
// is off (no Gemini key, or SEARCH_AI=off), Gemini fails, or it answers too
// slowly, the search answers with word matches alone, as it always has.
//
// Settings, all optional:
//   SEARCH_AI                 "off" turns it off (default on when Gemini is set up)
//   SEARCH_AI_TIMEOUT         longest wait for Gemini (default 1500ms, 200ms to 10s)
//   SEARCH_AI_MIN_RELEVANCE   0 to 100: how close in meaning a place must be
//                             (default 75; 50 is unrelated, 100 identical)
//   SEARCH_AI_CANDIDATES      places compared by meaning (default 60, 10 to 500)
//   SEARCH_AI_CACHE_SECONDS   how long a query's embedding is kept (default 3600)

import (
	"context"
	"encoding/json"
	"log"
	"os"
	"sort"
	"strings"
	"time"

	"github.com/spotto/server/internal/cache"
	"github.com/spotto/server/internal/matching"
	"github.com/spotto/server/internal/rkeys"
)

const (
	searchAITimeoutDefault      = 1500 * time.Millisecond
	searchAIMinRelevanceDefault = 75
	searchAICandidatesDefault   = 60
	searchAICacheSecondsDefault = 3600
	// searchAIMinQueryLen skips meaning search for one or two letters
	// typed so far, which carry no meaning and would cost a Gemini call
	// on every keystroke.
	searchAIMinQueryLen = 3
)

// searchAIOn reports whether AI search can run for this server.
func (s *Server) searchAIOn() bool {
	if strings.EqualFold(strings.TrimSpace(os.Getenv("SEARCH_AI")), "off") {
		return false
	}
	return s.SearchEmbed != nil || s.GeminiAPIKey != ""
}

// searchEmbedQuery returns the query's embedding, from the cache when the
// same words were searched recently.
func (s *Server) searchEmbedQuery(ctx context.Context, q string) ([]float64, error) {
	key := rkeys.K("search_ai", "q", q)
	if s.Cache != nil {
		if raw, ok, err := s.Cache.Get(ctx, key); err == nil && ok {
			var v []float64
			if json.Unmarshal(raw, &v) == nil && len(v) > 0 {
				return v, nil
			}
		}
	}
	var vec []float64
	if s.SearchEmbed != nil {
		v, err := s.SearchEmbed(ctx, q)
		if err != nil {
			return nil, err
		}
		vec = v
	} else {
		vecs, err := s.aiEmbed(ctx, aiFeatureSearchEmbed, []string{q})
		if err != nil {
			return nil, err
		}
		if len(vecs) > 0 {
			vec = vecs[0]
		}
	}
	if len(vec) == 0 {
		return nil, nil
	}
	if s.Cache != nil {
		ttl := time.Duration(envIntInRange("SEARCH_AI_CACHE_SECONDS", searchAICacheSecondsDefault, 0, 7*24*3600)) * time.Second
		if ttl > 0 {
			if raw, err := json.Marshal(vec); err == nil {
				_ = s.Cache.Set(ctx, key, raw, cache.TTLWithJitter(ttl, 0.1))
			}
		}
	}
	return vec, nil
}

// searchPlacesByMeaning returns up to limit place ids whose meaning is
// close to the query, closest first, or nil when AI search is off, failed
// or ran out of time. It never fails the search: problems are logged.
func (s *Server) searchPlacesByMeaning(ctx context.Context, terms []string, limit int) []string {
	q := strings.Join(terms, " ")
	if !s.searchAIOn() || len([]rune(q)) < searchAIMinQueryLen || limit <= 0 {
		return nil
	}
	wait := envDurationBetween("SEARCH_AI_TIMEOUT", searchAITimeoutDefault, 200*time.Millisecond, 10*time.Second)
	ctx, cancel := context.WithTimeout(ctx, wait)
	defer cancel()

	vec, err := s.searchEmbedQuery(ctx, q)
	if err != nil || len(vec) == 0 {
		if err != nil {
			log.Printf("search: AI search unavailable, using word matches: %v", err)
		}
		return nil
	}
	candidates := envIntInRange("SEARCH_AI_CANDIDATES", searchAICandidatesDefault, 10, 500)
	places, err := s.Store.NearestPlaces(ctx, vec, 0, 0, nil, candidates)
	if err != nil {
		log.Printf("search: AI search lookup failed, using word matches: %v", err)
		return nil
	}
	min := float64(envIntInRange("SEARCH_AI_MIN_RELEVANCE", searchAIMinRelevanceDefault, 0, 100)) / 100
	type hit struct {
		id  string
		rel float64
	}
	hits := make([]hit, 0, len(places))
	for _, p := range places {
		if rel, ok := matching.SemanticRelevance(vec, p.Embedding); ok && rel >= min {
			hits = append(hits, hit{p.ID, rel})
		}
	}
	// NearestPlaces is already in order where pgvector is installed; sort
	// anyway, since without it the store returns places in no order.
	sort.SliceStable(hits, func(i, j int) bool { return hits[i].rel > hits[j].rel })
	if len(hits) > limit {
		hits = hits[:limit]
	}
	ids := make([]string, len(hits))
	for i, h := range hits {
		ids[i] = h.id
	}
	return ids
}

// mergeSearchPlaces puts word matches first, then places found by meaning
// that the words didn't find, at most limit in all.
func mergeSearchPlaces(words, meaning []string, limit int) []string {
	out := make([]string, 0, limit)
	seen := make(map[string]bool, len(words)+len(meaning))
	for _, list := range [][]string{words, meaning} {
		for _, id := range list {
			if len(out) >= limit {
				return out
			}
			if !seen[id] {
				seen[id] = true
				out = append(out, id)
			}
		}
	}
	return out
}
