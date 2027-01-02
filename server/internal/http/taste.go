package httpapi

// Taste profiles and traveller types (package taste; migration 216).
//
//   - GET/PUT/DELETE /me/taste-profile: what Spotto has learned about the
//     traveller ("Learn my taste" on or off, their usual taste, their mood
//     right now and their traveller type), turning learning on or off, and
//     wiping what was learned (Reset).
//   - GET/PUT /admin/settings/taste and GET /admin/traveller-types[/{id}]:
//     the tuning numbers, the types and each type's heat map.
//   - The taste_profiles River task (worker binary): learns from new
//     events, decays the usual taste weekly and works out the types and
//     heat maps every GroupEveryHours.
//   - runMatch adds taste and type points to suggestions (tasteBlend).
//
// Opt-in: only travellers with "Learn my taste" on (and usage analytics
// on, which the event log already needs) are learned about, and only from
// what they did after turning it on. Nothing runs while the admin switch
// (taste.Config.Enabled) is off.

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/spotto/server/internal/auth"
	"github.com/spotto/server/internal/matching"
	"github.com/spotto/server/internal/store/postgres"
	"github.com/spotto/server/internal/taste"
)

const (
	tasteTask     = "taste_profiles"
	tasteInterval = time.Hour
	tasteBatch    = 2000
	tasteBudget   = 20 * time.Minute
	tasteDecay    = 7 * 24 * time.Hour
	tasteSettle   = time.Minute
	// tasteHeatMapLimit caps the places the admin heat map returns.
	tasteHeatMapLimit = 1000
)

func (s *Server) registerTasteRoutes(r chi.Router) {
	r.Get("/me/taste-profile", s.handleGetTasteProfile)
	r.Put("/me/taste-profile", s.handlePutTasteProfile)
	r.Delete("/me/taste-profile", s.handleResetTasteProfile)
}

func (s *Server) registerTasteAdminRoutes(r chi.Router) {
	r.With(s.RequireAdminPermission("settings.view")).Get("/admin/settings/taste", s.handleAdminTasteSettings)
	r.With(s.RequireAdminPermission("settings.edit")).Put("/admin/settings/taste", s.handleAdminPutTasteSettings)
	r.With(s.RequireAdminPermission("settings.view")).Get("/admin/traveller-types", s.handleAdminTravellerTypes)
	r.With(s.RequireAdminPermission("settings.view")).Get("/admin/traveller-types/{id}/places", s.handleAdminTravellerTypePlaces)
}

// tasteLabels maps active Core Engine tag slugs to their labels; nil
// (every tag allowed) when the list can't be read.
func (s *Server) tasteLabels(ctx context.Context) (labels map[string]string, active map[string]bool) {
	tags, err := s.Store.ListCoreTags(ctx)
	if err != nil || len(tags) == 0 {
		return map[string]string{}, nil
	}
	labels, active = map[string]string{}, map[string]bool{}
	for _, t := range tags {
		labels[t.Slug] = t.Label
		if t.Active && t.MergedInto == "" {
			active[t.Slug] = true
		}
	}
	return labels, active
}

type tasteTagJSON struct {
	Slug  string  `json:"slug"`
	Label string  `json:"label"`
	Score float64 `json:"score"`
}

type tasteProfileJSON struct {
	On bool `json:"on"`
	// Active is whether Spotto uses taste at all right now (the admin
	// switch); the app can say "Learning starts soon" when it's off.
	Active bool           `json:"active"`
	Usual  []tasteTagJSON `json:"usual"`
	Mood   []tasteTagJSON `json:"mood"`
	Type   string         `json:"type,omitempty"`
}

func tagsJSON(m map[string]float64, labels map[string]string, n int) []tasteTagJSON {
	out := []tasteTagJSON{}
	for _, slug := range taste.Top(m, n) {
		l := labels[slug]
		if l == "" {
			l = strings.ReplaceAll(slug, "_", " ")
		}
		out = append(out, tasteTagJSON{Slug: slug, Label: l, Score: m[slug]})
	}
	return out
}

// handleGetTasteProfile: GET /me/taste-profile.
func (s *Server) handleGetTasteProfile(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	uid := auth.FromContext(ctx).Subject
	cfg, err := s.Store.TasteSettings(ctx)
	if err != nil {
		log.Printf("taste: read settings: %v (using defaults)", err)
	}
	on, err := s.Store.TasteLearning(ctx, uid)
	if err != nil {
		storeErr(w, err)
		return
	}
	out := tasteProfileJSON{On: on, Active: cfg.Enabled, Usual: []tasteTagJSON{}, Mood: []tasteTagJSON{}}
	if on {
		tc, err := s.Store.UserTasteContext(ctx, uid)
		if err != nil {
			storeErr(w, err)
			return
		}
		labels, active := s.tasteLabels(ctx)
		out.Usual = tagsJSON(cfg.Usual(tc.Interests, tc.Profile, active), labels, 5)
		mood := taste.Profile{Mood: tc.Profile.Mood, MoodAt: tc.Profile.MoodAt}
		cfg.FadeMood(&mood, time.Now())
		for k := range mood.Mood {
			if active != nil && !active[k] {
				delete(mood.Mood, k)
			}
		}
		out.Mood = tagsJSON(mood.Mood, labels, 3)
		out.Type = tc.TypeLabel
	}
	writeJSON(w, http.StatusOK, out)
}

// handlePutTasteProfile: PUT /me/taste-profile {"on": bool}. Turning it
// off deletes what was learned.
func (s *Server) handlePutTasteProfile(w http.ResponseWriter, r *http.Request) {
	var req struct {
		On *bool `json:"on"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	if req.On == nil {
		writeErr(w, http.StatusBadRequest, "Say whether to learn your taste (on true or false).")
		return
	}
	if err := s.Store.SetTasteLearning(r.Context(), auth.FromContext(r.Context()).Subject, *req.On); err != nil {
		storeErr(w, err)
		return
	}
	s.handleGetTasteProfile(w, r)
}

// handleResetTasteProfile: DELETE /me/taste-profile wipes what was learned
// and the stays recorded, and starts again from now.
func (s *Server) handleResetTasteProfile(w http.ResponseWriter, r *http.Request) {
	if err := s.Store.ResetTasteProfile(r.Context(), auth.FromContext(r.Context()).Subject); err != nil {
		storeErr(w, err)
		return
	}
	s.handleGetTasteProfile(w, r)
}

// handleAdminTasteSettings: GET /admin/settings/taste.
func (s *Server) handleAdminTasteSettings(w http.ResponseWriter, r *http.Request) {
	cfg, err := s.Store.TasteSettings(r.Context())
	if err != nil {
		storeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"settings": cfg, "defaults": taste.Defaults()})
}

// handleAdminPutTasteSettings: PUT /admin/settings/taste.
func (s *Server) handleAdminPutTasteSettings(w http.ResponseWriter, r *http.Request) {
	var cfg taste.Config
	if !readJSON(w, r, &cfg) {
		return
	}
	if err := cfg.Validate(); err != nil {
		writeErr(w, http.StatusBadRequest, strings.ToUpper(err.Error()[:1])+err.Error()[1:]+".")
		return
	}
	before, err := s.Store.TasteSettings(r.Context())
	if err != nil {
		storeErr(w, err)
		return
	}
	if err := s.Store.SetTasteSettings(r.Context(), cfg); err != nil {
		storeErr(w, err)
		return
	}
	s.logAdminAction(r.Context(), "settings.taste", "settings", taste.SettingsKey, map[string]any{"from": before, "to": cfg})
	s.handleAdminTasteSettings(w, r)
}

// handleAdminTravellerTypes: GET /admin/traveller-types. Counts only; no
// member is ever listed.
func (s *Server) handleAdminTravellerTypes(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	types, err := s.Store.TravellerTypes(ctx)
	if err != nil {
		storeErr(w, err)
		return
	}
	st, err := s.Store.TasteJobState(ctx)
	if err != nil {
		storeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"types": types, "lastGroupedAt": st.LastGroupedAt})
}

// handleAdminTravellerTypePlaces: GET /admin/traveller-types/{id}/places,
// the type's heat map (places with at least MinPlaceVisitors members).
func (s *Server) handleAdminTravellerTypePlaces(w http.ResponseWriter, r *http.Request) {
	places, err := s.Store.TravellerTypePlaces(r.Context(), chi.URLParam(r, "id"), tasteHeatMapLimit)
	if err != nil {
		storeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"places": places})
}

// tasteBlend adds the traveller's taste and type points to the
// candidates. It never fails a match: on any error it logs and leaves the
// candidates as they were.
func (s *Server) tasteBlend(ctx context.Context, userID string, cands []matching.Candidate, maps map[string]map[string]any) {
	if userID == "" || len(cands) == 0 {
		return
	}
	cfg, err := s.Store.TasteSettings(ctx)
	if err != nil || !cfg.Enabled {
		return
	}
	tc, err := s.Store.UserTasteContext(ctx, userID)
	if err != nil {
		if !errors.Is(err, postgres.ErrNotFound) {
			log.Printf("taste: read traveller context: %v", err)
		}
		return
	}
	if !tc.On {
		return
	}
	_, active := s.tasteLabels(ctx)
	now := cfg.Now(tc.Interests, tc.Profile, active, time.Now())
	ids := make([]string, len(cands))
	for i, c := range cands {
		ids[i] = c.PlaceID
	}
	loved, err := s.Store.TypePlaceScores(ctx, tc.TypeID, ids)
	if err != nil {
		log.Printf("taste: read type favourites: %v", err)
		loved = map[string]float64{}
	}
	for i := range cands {
		fit := taste.Fit(now, placeTags(maps[cands[i].PlaceID]))
		ts := loved[cands[i].PlaceID]
		cands[i].TastePoints = cfg.Points(fit, ts)
		cands[i].LovedByType = ts >= cfg.ReasonMinScore
	}
}

// placeTags reads a place JSON's "tags" (Core Engine tag slugs).
func placeTags(m map[string]any) []string {
	switch t := m["tags"].(type) {
	case []string:
		return t
	case []any:
		out := make([]string, 0, len(t))
		for _, v := range t {
			if s, ok := v.(string); ok {
				out = append(out, s)
			}
		}
		return out
	}
	return nil
}

func (s *Server) runTasteProfiles(ctx context.Context) error {
	_, err := s.RunTasteProfiles(ctx, time.Now())
	return err
}

// RunTasteProfiles is one pass of the taste_profiles task at now: weekly
// decay, learning from new events, and the grouping when it's due. It
// returns how many events it learned from.
func (s *Server) RunTasteProfiles(ctx context.Context, now time.Time) (int, error) {
	cfg, err := s.Store.TasteSettings(ctx)
	if err != nil {
		return 0, fmt.Errorf("taste: settings: %w", err)
	}
	if !cfg.Enabled {
		return 0, nil
	}
	st, err := s.Store.TasteJobState(ctx)
	if err != nil {
		return 0, fmt.Errorf("taste: state: %w", err)
	}
	if st.LastDecayAt == nil {
		if _, err := s.Store.DecayTaste(ctx, now, func(*taste.Profile) {}); err != nil {
			return 0, fmt.Errorf("taste: start decay clock: %w", err)
		}
	} else if now.Sub(*st.LastDecayAt) >= tasteDecay {
		n, err := s.Store.DecayTaste(ctx, now, cfg.DecayWeekly)
		if err != nil {
			return 0, fmt.Errorf("taste: decay: %w", err)
		}
		log.Printf("taste: weekly decay of %d profiles", n)
	}

	learned, cursor := 0, st.LastEventID
	deadline := time.Now().Add(tasteBudget)
	for time.Now().Before(deadline) {
		events, maxID, err := s.Store.TasteEventsAfter(ctx, cursor, now.Add(-tasteSettle), tasteBatch)
		if err != nil {
			return learned, fmt.Errorf("taste: read events: %w", err)
		}
		if maxID <= cursor {
			break
		}
		if _, err := s.Store.ApplyTasteEvents(ctx, events, maxID, cfg.Learn); err != nil {
			return learned, fmt.Errorf("taste: apply: %w", err)
		}
		learned += len(events)
		cursor = maxID
	}
	if learned > 0 {
		log.Printf("taste: learned from %d events", learned)
	}

	if st.LastGroupedAt == nil || now.Sub(*st.LastGroupedAt) >= time.Duration(cfg.GroupEveryHours)*time.Hour {
		if err := s.groupTravellers(ctx, cfg, now); err != nil {
			return learned, err
		}
	}
	return learned, nil
}

// groupTravellers works out the traveller types and their heat maps and
// stores them.
func (s *Server) groupTravellers(ctx context.Context, cfg taste.Config, now time.Time) error {
	labels, active := s.tasteLabels(ctx)
	rows, err := s.Store.TasteMembers(ctx)
	if err != nil {
		return fmt.Errorf("taste: read members: %w", err)
	}
	members := make([]taste.Member, len(rows))
	for i, m := range rows {
		members[i] = taste.Member{UserID: m.UserID, Taste: cfg.Usual(m.Interests, m.Profile, active)}
	}
	prevRows, err := s.Store.TravellerTypes(ctx)
	if err != nil {
		return fmt.Errorf("taste: read types: %w", err)
	}
	prev := make([]taste.Type, len(prevRows))
	for i, p := range prevRows {
		prev[i] = taste.Type{ID: p.ID, Centroid: p.Centroid}
	}
	types := cfg.Group(members, prev, labels, func() string { return newID("tt") })

	typeOf := map[string]string{}
	for _, t := range types {
		for _, m := range t.Members {
			typeOf[m.UserID] = t.ID
		}
	}
	var visits []taste.Visit
	if len(types) > 0 {
		since := now.AddDate(0, 0, -cfg.WindowDays)
		err = s.Store.TasteVisits(ctx, since, func(v taste.Visit) {
			if typeOf[v.UserID] != "" {
				visits = append(visits, v)
			}
		})
		if err != nil {
			return fmt.Errorf("taste: read visits: %w", err)
		}
	}
	heat := cfg.Heat(visits, typeOf)
	if err := s.Store.ReplaceTravellerTypes(ctx, types, heat, now); err != nil {
		return fmt.Errorf("taste: store types: %w", err)
	}
	log.Printf("taste: %d traveller types from %d travellers", len(types), len(members))
	return nil
}
