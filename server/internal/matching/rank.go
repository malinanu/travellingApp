package matching

import (
	"fmt"
	"math"
	"slices"
	"sort"
	"time"

	"github.com/spotto/server/internal/vendormodes"
)

// One scoring path for every place list. /match runs the whole of section 8
// (Run); other lists (the /places "vibe" sort, semantic search, the Local
// Guide's search_places) already chose their places and only need them put
// in order. RankPlaces scores such a list with the same Stage 3 Score and
// the same Config as /match, without removing anything: those lists keep
// their own filters.

// RankingSettingsKey is the platform_settings key of RankingConfig.
const RankingSettingsKey = "ranking_unified"

// RankingConfig switches the other rankers onto the engine and sets how
// semantic search blends vector relevance with the engine score. Staff edit
// it at /admin/settings/ranking.
type RankingConfig struct {
	// Enabled: the /places vibe sort, semantic search and the Local Guide
	// rank with RankPlaces. Off = the old recommend ranking.
	Enabled bool `json:"enabled"`
	// SearchRelevanceWeight is the share of a search result's final score
	// that comes from how close its text is to the query (0–1); the rest is
	// the engine score. Keeps search results about what was searched.
	SearchRelevanceWeight float64 `json:"searchRelevanceWeight"`
	// SearchMinScore: search results whose final score (0–1) is at or under
	// this are left out, like the old "> 0.5" cut.
	SearchMinScore float64 `json:"searchMinScore"`
}

// RankingDefaults: on, 0.6 relevance + 0.4 engine, cut at 0.5.
func RankingDefaults() RankingConfig {
	return RankingConfig{Enabled: true, SearchRelevanceWeight: 0.6, SearchMinScore: 0.5}
}

// Validate checks a config staff want to save. Messages are safe to show.
func (c RankingConfig) Validate() error {
	if math.IsNaN(c.SearchRelevanceWeight) || c.SearchRelevanceWeight < 0 || c.SearchRelevanceWeight > 1 {
		return fmt.Errorf("search relevance weight must be between 0 and 1")
	}
	if math.IsNaN(c.SearchMinScore) || c.SearchMinScore < 0 || c.SearchMinScore >= 1 {
		return fmt.Errorf("search minimum score must be from 0 up to (not including) 1")
	}
	return nil
}

// RankOptions is everything about one list ranking besides the places, the
// profile and the engine config.
type RankOptions struct {
	// Lat/Lng is where distance is measured from; HasLocation false leaves
	// the distance part out (every place scores as if distance didn't
	// count).
	Lat, Lng    float64
	HasLocation bool
	// RadiusKm is the R in D = 1 − distance/R; 0 = the engine's widest
	// search radius.
	RadiusKm float64
	// Moment, when set, is scored exactly as /match scores it (occasion
	// fit included). Nil = no moment: the occasion part is left out.
	Moment *MomentInput
	// At is the time used to pick each place's active mode when Moment is
	// nil; zero = now.
	At time.Time
	// Rain and BoostTags count when Moment is nil (Moment carries its own).
	Rain      bool
	BoostTags []string
	// Relevance is an optional 0–1 relevance per place ID (semantic
	// search). When set, the final score is RelevanceWeight × relevance +
	// (1 − RelevanceWeight) × engine score; places missing from it count
	// as 0.5.
	Relevance       map[string]float64
	RelevanceWeight float64
}

// Ranked is one place of a ranked list.
type Ranked struct {
	Result
	// Score is the sort key, 0–1: MatchPercent/100, or the blend with
	// Relevance.
	Score     float64 `json:"score"`
	Relevance float64 `json:"relevance,omitempty"`
	// DistanceKnown is false when the place or the user has no location.
	DistanceKnown bool `json:"distanceKnown"`
}

// neutralRelevance is the relevance of a place with none given.
const neutralRelevance = 0.5

// RankPlaces scores every candidate with Stage 3 (Score) and returns them
// best first. Nothing is removed and no radius widening happens. Parts that
// can't be told for this list (occasion without a moment, distance without
// a location) are left out and the match % is rescaled over the remaining
// weights, so the order equals Score's whenever both parts are present.
// Ties are broken by distance, then place ID, so the order is stable.
func RankPlaces(cands []Candidate, p Profile, cfg Config, opt RankOptions) []Ranked {
	cfg = cfg.Normalize()
	p = p.withLearning(cfg.Learning)
	in := MomentInput{TargetTime: opt.At, Rain: opt.Rain, BoostTags: opt.BoostTags}
	if opt.Moment != nil {
		in = *opt.Moment
	}
	if in.TargetTime.IsZero() {
		in.TargetTime = time.Now()
	}
	in.Lat, in.Lng = opt.Lat, opt.Lng
	m := ResolveMoment(in, p, cfg)
	if opt.Moment == nil {
		m.Selected = ""
	}
	radius := opt.RadiusKm
	if radius <= 0 {
		radius = cfg.MaxRadiusKm()
	}

	out := make([]Ranked, 0, len(cands))
	for i := range cands {
		c := &cands[i]
		a := Active{Candidate: c, Mode: rankMode(c, m.TargetTime)}
		known := opt.HasLocation && (c.Lat != 0 || c.Lng != 0)
		r := radius
		if known {
			a.DistanceKm = haversineKm(m.Lat, m.Lng, c.Lat, c.Lng) * cfg.RoadFactor
		} else {
			r = 0
		}
		res := Score(a, m, p, cfg, r)
		if m.Selected == "" || !known {
			res.MatchPercent = rankPercent(res.Parts, cfg, m.Selected != "", known)
		}
		res.Reasons = rankReasons(res.Reasons, a, m, known)
		res.Label = LabelFor(res.MatchPercent)
		res.LabelText = LabelText[res.Label]
		res.ReasonTexts = ReasonTexts(res)

		rk := Ranked{Result: res, Score: float64(res.MatchPercent) / 100, DistanceKnown: known}
		if opt.Relevance != nil {
			rel, ok := opt.Relevance[c.PlaceID]
			if !ok {
				rel = neutralRelevance
			}
			rel = math.Max(0, math.Min(1, rel))
			w := math.Max(0, math.Min(1, opt.RelevanceWeight))
			rk.Relevance = rel
			rk.Score = w*rel + (1-w)*rk.Score
		}
		out = append(out, rk)
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Score != out[j].Score {
			return out[i].Score > out[j].Score
		}
		if out[i].DistanceKnown != out[j].DistanceKnown {
			return out[i].DistanceKnown
		}
		if out[i].DistanceKm != out[j].DistanceKm {
			return out[i].DistanceKm < out[j].DistanceKm
		}
		return out[i].PlaceID < out[j].PlaceID
	})
	return out
}

// rankMode is the mode a listed place is scored on: its active vendor mode
// at t, else its first complete mode (a list isn't about one moment, so a
// closed place still ranks), else its opening-hours fallback.
func rankMode(c *Candidate, t time.Time) Mode {
	if hasCompleteMode(c.Modes) {
		if vm, ok := vendormodes.ActiveMode(c.Modes, t); ok {
			return c.modeFrom(vm)
		}
		for _, vm := range c.Modes {
			if vendormodes.Complete(vm) {
				return c.modeFrom(vm)
			}
		}
	}
	if c.Fallback != nil {
		return *c.Fallback
	}
	return FallbackMode("", 0)
}

// rankPercent is Score's match % with the occasion and/or distance parts
// left out and the remaining weights scaled back up to 100. (With both parts
// in play RankPlaces keeps Score's own MatchPercent.)
func rankPercent(parts Parts, cfg Config, hasOccasion, hasDistance bool) int {
	w := cfg.Weights
	sumW := w.Vibe + w.Value + w.Quality
	sum := w.Vibe*parts.V + w.Value*parts.P + w.Quality*parts.Q
	if hasOccasion {
		sumW += w.Occasion
		sum += w.Occasion * parts.O
	}
	if hasDistance {
		sumW += w.Distance
		sum += w.Distance * parts.D
	}
	raw := parts.W
	if sumW > 0 {
		scale := w.Sum() / sumW
		raw += 100 * sum * scale
	}
	return max(0, min(100, int(math.Round(raw))))
}

// rankReasons drops the reasons a list can't back up: a must-have the place
// doesn't verifiably have (lists don't filter on must-haves) and the travel
// time when the distance is unknown.
func rankReasons(in []Reason, a Active, m Moment, distanceKnown bool) []Reason {
	return slices.DeleteFunc(slices.Clone(in), func(r Reason) bool {
		switch r.Kind {
		case ReasonMustHave:
			return !HasVerifiedFact(a, m, r.Tag)
		case ReasonDistance:
			return !distanceKnown
		}
		return false
	})
}

// SemanticRelevance is the cosine similarity of two embeddings mapped from
// −1…1 to 0…1, the same scale semantic search has always used. ok is false
// when either side is missing.
func SemanticRelevance(a, b []float64) (float64, bool) {
	n := min(len(a), len(b))
	if n == 0 {
		return neutralRelevance, false
	}
	var dot, ma, mb float64
	for i := range n {
		dot += a[i] * b[i]
		ma += a[i] * a[i]
		mb += b[i] * b[i]
	}
	if ma == 0 || mb == 0 {
		return neutralRelevance, false
	}
	return (dot/(math.Sqrt(ma)*math.Sqrt(mb)) + 1) / 2, true
}
