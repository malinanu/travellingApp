package httpapi

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/go-chi/chi/v5"

	"github.com/spotto/server/internal/auth"
	"github.com/spotto/server/internal/domain"
	"github.com/spotto/server/internal/matching"
)

// Core engine event logging and vendor vibe correction (spec section 10).
//
// Events: the app posts what only it sees (match impressions with their
// match %, occasion chip changes, Just-now overrides, "Something else"
// queries, prompts shown / accepted / dismissed) to POST /me/engine-events.
// The server logs the rest where they happen: saves, reservations, QR
// redeems, post-visit answers, and drawer opens and directions taps from
// POST /analytics/events. Nothing is stored for travellers with "Usage
// analytics" off (the store checks).
//
// Vibe correction: matching uses each vendor mode's energy corrected by
// guests' post-visit answers (matching.GuestVibe, admin-settable on the
// matching settings).

// Limits on POST /me/engine-events, each settable by env.
const (
	engineEventsMaxBatchDefault = 100  // ENGINE_EVENTS_MAX_BATCH
	engineEventsMaxTextDefault  = 300  // ENGINE_EVENTS_MAX_TEXT (characters of a typed or spoken query)
	engineEventsMaxDataDefault  = 2048 // ENGINE_EVENTS_MAX_DATA_BYTES (one event's data, as JSON)
)

func engineEventsMaxBatch() int {
	return envIntInRange("ENGINE_EVENTS_MAX_BATCH", engineEventsMaxBatchDefault, 1, 500)
}

func engineEventsMaxText() int {
	return envIntInRange("ENGINE_EVENTS_MAX_TEXT", engineEventsMaxTextDefault, 20, 2000)
}

func engineEventsMaxData() int {
	return envIntInRange("ENGINE_EVENTS_MAX_DATA_BYTES", engineEventsMaxDataDefault, 256, 16384)
}

func (s *Server) registerEngineEventRoutes(r chi.Router) {
	r.Post("/me/engine-events", s.handlePostEngineEvents)
}

type engineEventIn struct {
	Kind         string         `json:"kind"`
	PlaceID      string         `json:"placeId"`
	MatchPercent *int           `json:"matchPercent"`
	At           time.Time      `json:"at"`
	Data         map[string]any `json:"data"`
}

// cleanEngineEvent checks one app event at now. ok is false for an event
// to drop (unknown kind, bad place, out of time, data too big).
// dwellMaxMinutes is the longest stay the API takes at all (two days); the
// taste job ignores stays over its own admin-set limit.
const dwellMaxMinutes = 2880

func cleanEngineEvent(in engineEventIn, now time.Time, maxText, maxData int) (domain.EngineEvent, bool) {
	if !domain.EngineClientKinds[in.Kind] {
		return domain.EngineEvent{}, false
	}
	place := strings.TrimSpace(in.PlaceID)
	if len(place) > 128 || ((in.Kind == domain.EngineImpression || in.Kind == domain.EngineDwell || in.Kind == domain.EnginePass) && place == "") {
		return domain.EngineEvent{}, false
	}
	at := in.At
	if at.IsZero() {
		at = now
	}
	if at.After(now.Add(5*time.Minute)) || now.Sub(at) > eventMaxAge {
		return domain.EngineEvent{}, false
	}
	e := domain.EngineEvent{Kind: in.Kind, PlaceID: place, At: at, Data: map[string]any{}}
	if in.MatchPercent != nil && *in.MatchPercent >= 0 && *in.MatchPercent <= 100 {
		p := *in.MatchPercent
		e.MatchPercent = &p
	}
	if in.Kind == domain.EnginePass {
		// A pass keeps only the place.
		return e, true
	}
	if in.Kind == domain.EngineDwell {
		// A stay keeps only its length in whole minutes: no times, no
		// coordinates, nothing else the app might add.
		m, ok := in.Data["minutes"].(float64)
		if !ok || m < 1 || m > dwellMaxMinutes || m != m {
			return domain.EngineEvent{}, false
		}
		e.Data = map[string]any{"minutes": int(m)}
		return e, true
	}
	for k, v := range in.Data {
		if k == "" || len(k) > 40 {
			continue
		}
		if str, ok := v.(string); ok && utf8.RuneCountInString(str) > maxText {
			v = string([]rune(str)[:maxText])
		}
		e.Data[k] = v
	}
	if b, err := json.Marshal(e.Data); err != nil || len(b) > maxData {
		return domain.EngineEvent{}, false
	}
	return e, true
}

// handlePostEngineEvents: POST /me/engine-events {events: [...]}. Bad
// events are dropped, not failed, so one stale event can't block a batch.
// Answers how many were stored (0 with usage analytics off).
func (s *Server) handlePostEngineEvents(w http.ResponseWriter, r *http.Request) {
	c := auth.FromContext(r.Context())
	if !s.analyticsLimit.allowInc("engine:" + c.Subject) {
		writeTooManyRequests(w)
		return
	}
	var req struct {
		Events []engineEventIn `json:"events"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	if limit := engineEventsMaxBatch(); len(req.Events) > limit {
		writeErr(w, http.StatusRequestEntityTooLarge, fmt.Sprintf("Send at most %d events per request.", limit))
		return
	}
	now := time.Now()
	maxText, maxData := engineEventsMaxText(), engineEventsMaxData()
	events := make([]domain.EngineEvent, 0, len(req.Events))
	for _, in := range req.Events {
		if e, ok := cleanEngineEvent(in, now, maxText, maxData); ok {
			events = append(events, e)
		}
	}
	n, err := s.Store.InsertEngineEvents(r.Context(), c.Subject, events)
	if err != nil {
		storeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]int64{"accepted": n})
}

// logEngineEvents stores events the server saw for userID. Best effort: a
// failure is logged and never fails the request that caused it.
func (s *Server) logEngineEvents(ctx context.Context, userID string, events ...domain.EngineEvent) {
	if userID == "" || len(events) == 0 {
		return
	}
	now := time.Now()
	for i := range events {
		if events[i].At.IsZero() {
			events[i].At = now
		}
	}
	if _, err := s.Store.InsertEngineEvents(context.WithoutCancel(ctx), userID, events); err != nil {
		log.Printf("engine events: save %d event(s) kind=%s user=%s: %v", len(events), events[0].Kind, userID, err)
	}
}

// engineKindOfPlaceEvent maps the vendor analytics events that are also
// engine events.
var engineKindOfPlaceEvent = map[string]string{
	"profile_view": domain.EngineOpenVendor,
	"directions":   domain.EngineDirectionsTap,
}

// logEngineFromPlaceEvents logs drawer opens and directions taps from a
// POST /analytics/events batch, so the app reports them only once.
func (s *Server) logEngineFromPlaceEvents(ctx context.Context, userID string, events []domain.PlaceEvent) {
	var out []domain.EngineEvent
	for _, e := range events {
		if kind, ok := engineKindOfPlaceEvent[e.Kind]; ok {
			out = append(out, domain.EngineEvent{Kind: kind, PlaceID: e.PlaceID, At: e.At,
				Data: map[string]any{"source": e.Source}})
		}
	}
	s.logEngineEvents(ctx, userID, out...)
}

// logVisitFeedbackEvent logs an answered post-visit card.
func (s *Server) logVisitFeedbackEvent(ctx context.Context, fb domain.VisitFeedback) {
	if fb.Dismissed {
		return
	}
	data := map[string]any{"visitKind": fb.VisitKind}
	if fb.VibeAnswer != nil {
		data["vibe"] = *fb.VibeAnswer
	}
	if fb.WouldReturn != nil {
		data["wouldReturn"] = *fb.WouldReturn
	}
	if fb.Rating != nil {
		data["rating"] = *fb.Rating
	}
	e := domain.EngineEvent{Kind: domain.EngineFeedbackSubmitted, PlaceID: fb.PlaceID, Data: data, At: fb.CreatedAt}
	if fb.VendorID != nil {
		e.VendorID = *fb.VendorID
	}
	if fb.ModeID != nil {
		e.ModeID = *fb.ModeID
	}
	s.logEngineEvents(ctx, fb.UserID, e)
}

// applyGuestVibe sets each candidate's guest-corrected energies from the
// post-visit answers about its vendor: per mode, and for the opening-hours
// fallback the answers given while the vendor had no mode on. A failure
// leaves the vendors' own values.
func (s *Server) applyGuestVibe(ctx context.Context, cands []matching.Candidate) {
	var vendorIDs []string
	for _, c := range cands {
		if c.VendorID != "" {
			vendorIDs = append(vendorIDs, c.VendorID)
		}
	}
	if len(vendorIDs) == 0 {
		return
	}
	stats, err := s.Store.GuestVibeStats(ctx, vendorIDs)
	if err != nil {
		log.Printf("match: load guest vibe stats for %d vendors, using vendor values: %v", len(vendorIDs), err)
		return
	}
	if len(stats) == 0 {
		return
	}
	cfg, err := s.Store.MatchSettings(ctx)
	if err != nil {
		log.Printf("match: load match settings for guest vibe, using defaults: %v", err)
		cfg = matching.Defaults()
	}
	g := cfg.GuestVibe
	for i := range cands {
		c := &cands[i]
		byMode := stats[c.VendorID]
		if len(byMode) == 0 {
			continue
		}
		for _, m := range c.Modes {
			if st, ok := byMode[m.ID]; ok && st.Answers > 0 {
				if c.GuestEnergy == nil {
					c.GuestEnergy = map[string]float64{}
				}
				c.GuestEnergy[m.ID] = g.Energy(float64(m.Energy), st.Sum/float64(st.Answers), st.Answers)
			}
		}
		if st, ok := byMode[""]; ok && st.Answers > 0 && c.Fallback != nil {
			fb := *c.Fallback
			fb.Energy = g.Energy(fb.Energy, st.Sum/float64(st.Answers), st.Answers)
			c.Fallback = &fb
		}
	}
}

// guestVibeMinAnswers is the admin-set number of answers before the
// guest-reported vibe is shown and used.
func (s *Server) guestVibeMinAnswers(ctx context.Context) int {
	cfg, err := s.Store.MatchSettings(ctx)
	if err != nil {
		return matching.DefaultGuestVibe().MinAnswers
	}
	return cfg.GuestVibe.MinAnswers
}
