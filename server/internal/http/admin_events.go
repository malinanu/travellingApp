package httpapi

import (
	"context"
	"errors"
	"fmt"
	"log"
	"math"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/riverqueue/river"

	"github.com/spotto/server/internal/auth"
	"github.com/spotto/server/internal/bgjobs"
	"github.com/spotto/server/internal/domain"
	"github.com/spotto/server/internal/store/postgres"
)

// Admin event editing and traveller event saves (ClickUp z8v9xnp428).
//
// Admins can edit every field of an event (community or vendor), delete
// drafts, and every admin event action is audit-logged. When a published,
// upcoming event's time or venue changes, or it is cancelled, everyone who
// saved it gets a push.

const (
	// eventSaverPage is how many savers are read and queued per round trip.
	eventSaverPage = 1000
)

// eventMaxTagsSetting caps how many tags one event may carry
// (EVENT_MAX_TAGS, default 10).
func eventMaxTagsSetting() int { return envIntInRange("EVENT_MAX_TAGS", 10, 1, 50) }

// eventSavedListLimitSetting caps the "my saved events" list
// (EVENT_SAVED_LIST_LIMIT, default 100).
func eventSavedListLimitSetting() int {
	return envIntInRange("EVENT_SAVED_LIST_LIMIT", 100, 1, 500)
}

// registerAdminEventEditRoutes mounts PUT/DELETE /admin/events/{id}.
func (s *Server) registerAdminEventEditRoutes(r chi.Router) {
	r.With(s.RequireAdminPermission("content.publish")).Put("/admin/events/{id}", s.handleAdminUpdateEvent)
	r.With(s.RequireAdminPermission("content.publish")).Delete("/admin/events/{id}", s.handleAdminDeleteEvent)
}

// registerEventSaveRoutes mounts the signed-in traveller's event saves.
func (s *Server) registerEventSaveRoutes(r chi.Router) {
	r.Get("/me/saved-events", s.handleListSavedEvents)
	r.Post("/events/{id}/save", s.handleSaveEvent)
	r.Delete("/events/{id}/save", s.handleUnsaveEvent)
}

// normalizeEventTags trims, lower-cases and de-duplicates tags, keeping
// their order. It reports an error past max tags or for an over-long tag.
func normalizeEventTags(in []string, max int) ([]string, error) {
	out := []string{}
	seen := map[string]bool{}
	for _, t := range in {
		t = strings.ToLower(strings.TrimSpace(t))
		if t == "" || seen[t] {
			continue
		}
		if len([]rune(t)) > 40 {
			return nil, fmt.Errorf("The tag %q is longer than 40 characters. Please shorten it.", t)
		}
		seen[t] = true
		out = append(out, t)
	}
	if len(out) > max {
		return nil, fmt.Errorf("An event can have at most %d tags.", max)
	}
	return out, nil
}

// validTicketURL accepts an empty link or an absolute http(s) URL.
func validTicketURL(raw string) bool {
	if raw == "" {
		return true
	}
	u, err := url.Parse(raw)
	return err == nil && (u.Scheme == "https" || u.Scheme == "http") && u.Host != ""
}

func sameCoord(a, b float64) bool { return math.Abs(a-b) < 1e-6 }

func sameEnd(a, b *time.Time) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return a.Equal(*b)
}

// eventChangeNotice says what savers should be told about an edit, or
// returns "" when nothing they care about changed. Only published events
// that haven't finished yet notify anyone.
func eventChangeNotice(before, after domain.Event, now time.Time) string {
	if before.Status != domain.EventPublished {
		return ""
	}
	end := after.StartsAt
	if after.EndsAt != nil {
		end = *after.EndsAt
	}
	if before.EndsAt != nil && before.EndsAt.After(end) {
		end = *before.EndsAt
	}
	if before.StartsAt.After(end) {
		end = before.StartsAt
	}
	if end.Before(now) {
		return ""
	}
	if after.Status == domain.EventCancelled {
		return "This event has been cancelled."
	}
	if after.Status != domain.EventPublished {
		return ""
	}
	timeChanged := !before.StartsAt.Equal(after.StartsAt) || !sameEnd(before.EndsAt, after.EndsAt)
	venueChanged := before.VenueName != after.VenueName || before.PlaceID != after.PlaceID ||
		!sameCoord(before.Lat, after.Lat) || !sameCoord(before.Lng, after.Lng)
	var parts []string
	if timeChanged {
		parts = append(parts, "New time: "+after.StartsAt.In(sriLankaZone).Format("Mon 2 Jan, 3:04 PM"))
	}
	if venueChanged {
		venue := after.VenueName
		if venue == "" {
			venue = "see the event for details"
		}
		parts = append(parts, "New venue: "+venue)
	}
	return strings.Join(parts, ". ")
}

// notifyEventSavers queues one push per traveller who saved the event.
// Each push is its own River job, so one bad device can't hold up the rest.
func (s *Server) notifyEventSavers(ctx context.Context, ev domain.Event, body string) int {
	if body == "" {
		return 0
	}
	title := "Update: " + ev.Title
	if ev.Status == domain.EventCancelled {
		title = "Cancelled: " + ev.Title
	}
	data := map[string]string{"type": "event_changed", "eventId": ev.ID}
	total := 0
	after := ""
	for {
		ids, err := s.Store.EventSaverIDs(ctx, ev.ID, after, eventSaverPage)
		if err != nil {
			// The edit itself already succeeded; a missed notice is logged.
			log.Printf("events: load savers of event=%s to notify (%d notified so far): %v", ev.ID, total, err)
			return total
		}
		if len(ids) == 0 {
			return total
		}
		params := make([]river.InsertManyParams, 0, len(ids))
		for _, uid := range ids {
			params = append(params, river.InsertManyParams{Args: bgjobs.UserPush{
				UserID: uid, Title: title, Body: body, Data: data,
			}})
		}
		s.enqueueMany(ctx, params)
		total += len(ids)
		if len(ids) < eventSaverPage {
			return total
		}
		after = ids[len(ids)-1]
	}
}

type adminEventEditReq struct {
	eventUpsertReq
	TicketURL string   `json:"ticketUrl"`
	Tags      []string `json:"tags"`
	Featured  *bool    `json:"featured"`
}

// applyAdminEventEdit builds the edited event from the request. Every
// editable field is replaced (the admin form always sends the whole
// event); status, featured and isCommunity are kept when not sent.
func applyAdminEventEdit(existing domain.Event, req adminEventEditReq, maxTags int) (domain.Event, string) {
	ev := existing
	ev.Title = strings.TrimSpace(req.Title)
	if ev.Title == "" {
		return ev, "Please give the event a title."
	}
	startsAt, endsAt, errMsg := parseEventTimes(req.StartsAt, req.EndsAt)
	if errMsg != "" {
		return ev, errMsg
	}
	ev.StartsAt, ev.EndsAt = startsAt, endsAt
	if req.PriceMinor < 0 {
		return ev, "The price can't be negative."
	}
	ticket := strings.TrimSpace(req.TicketURL)
	if !validTicketURL(ticket) {
		return ev, "The ticket link must start with http:// or https://."
	}
	tags, err := normalizeEventTags(req.Tags, maxTags)
	if err != nil {
		return ev, err.Error()
	}
	ev.Description = strings.TrimSpace(req.Description)
	if c := strings.TrimSpace(req.Category); c != "" {
		ev.Category = c
	}
	ev.PlaceID = strings.TrimSpace(req.PlaceID)
	ev.RecurrenceRule = strings.TrimSpace(req.RecurrenceRule)
	ev.PriceMinor = req.PriceMinor
	if c := strings.TrimSpace(req.Currency); c != "" {
		ev.Currency = c
	}
	ev.CoverURL = strings.TrimSpace(req.CoverURL)
	ev.Lat, ev.Lng = req.Lat, req.Lng
	ev.RegionID = strings.TrimSpace(req.RegionID)
	ev.VenueName = strings.TrimSpace(req.VenueName)
	ev.TicketURL = ticket
	ev.Tags = tags
	if req.Featured != nil {
		ev.Featured = *req.Featured
	}
	if st := domain.EventStatus(strings.TrimSpace(req.Status)); st != "" {
		switch st {
		case domain.EventDraft, domain.EventPublished, domain.EventCancelled:
			ev.Status = st
		default:
			return ev, "The status must be draft, published or cancelled."
		}
	}
	return ev, ""
}

// eventEditDiff lists the fields an edit changed, for the audit log.
func eventEditDiff(before, after domain.Event) map[string]any {
	changed := map[string]any{}
	add := func(name string, b, a any) { changed[name] = map[string]any{"from": b, "to": a} }
	if before.Title != after.Title {
		add("title", before.Title, after.Title)
	}
	if before.Description != after.Description {
		changed["description"] = "changed"
	}
	if before.Category != after.Category {
		add("category", before.Category, after.Category)
	}
	if !before.StartsAt.Equal(after.StartsAt) {
		add("startsAt", before.StartsAt, after.StartsAt)
	}
	if !sameEnd(before.EndsAt, after.EndsAt) {
		add("endsAt", before.EndsAt, after.EndsAt)
	}
	if before.RecurrenceRule != after.RecurrenceRule {
		add("recurrenceRule", before.RecurrenceRule, after.RecurrenceRule)
	}
	if before.PriceMinor != after.PriceMinor || before.Currency != after.Currency {
		add("price", fmt.Sprintf("%d %s", before.PriceMinor, before.Currency), fmt.Sprintf("%d %s", after.PriceMinor, after.Currency))
	}
	if before.CoverURL != after.CoverURL {
		add("coverUrl", before.CoverURL, after.CoverURL)
	}
	if before.Status != after.Status {
		add("status", before.Status, after.Status)
	}
	if before.PlaceID != after.PlaceID {
		add("placeId", before.PlaceID, after.PlaceID)
	}
	if before.VenueName != after.VenueName {
		add("venueName", before.VenueName, after.VenueName)
	}
	if !sameCoord(before.Lat, after.Lat) || !sameCoord(before.Lng, after.Lng) {
		add("location", []float64{before.Lat, before.Lng}, []float64{after.Lat, after.Lng})
	}
	if before.RegionID != after.RegionID {
		add("regionId", before.RegionID, after.RegionID)
	}
	if before.TicketURL != after.TicketURL {
		add("ticketUrl", before.TicketURL, after.TicketURL)
	}
	if strings.Join(before.Tags, ",") != strings.Join(after.Tags, ",") {
		add("tags", before.Tags, after.Tags)
	}
	if before.Featured != after.Featured {
		add("featured", before.Featured, after.Featured)
	}
	return changed
}

// validateEventPlace checks a linked place exists. It writes the error.
func (s *Server) validateEventPlace(w http.ResponseWriter, r *http.Request, placeID string) bool {
	if placeID == "" {
		return true
	}
	if _, err := s.Store.PlaceByID(r.Context(), placeID); err != nil {
		if errors.Is(err, postgres.ErrNotFound) {
			writeErr(w, http.StatusBadRequest, "The place for this event couldn't be found.")
			return false
		}
		storeErr(w, err)
		return false
	}
	return true
}

// handleAdminUpdateEvent is PUT /admin/events/{id}.
func (s *Server) handleAdminUpdateEvent(w http.ResponseWriter, r *http.Request) {
	existing, err := s.Store.EventByID(r.Context(), chi.URLParam(r, "id"))
	if err != nil {
		storeErr(w, err)
		return
	}
	var req adminEventEditReq
	if !readJSON(w, r, &req) {
		return
	}
	ev, errMsg := applyAdminEventEdit(existing, req, eventMaxTagsSetting())
	if errMsg != "" {
		writeErr(w, http.StatusBadRequest, errMsg)
		return
	}
	if ev.PlaceID != existing.PlaceID && !s.validateEventPlace(w, r, ev.PlaceID) {
		return
	}
	updated, err := s.Store.UpdateEvent(r.Context(), ev)
	if err != nil {
		storeErr(w, err)
		return
	}
	notified := s.notifyEventSavers(r.Context(), updated, eventChangeNotice(existing, updated, time.Now()))
	s.logAdminAction(r.Context(), "event.update", "event", updated.ID, map[string]any{
		"changed": eventEditDiff(existing, updated), "saversNotified": notified,
	})
	writeJSON(w, http.StatusOK, updated)
}

// handleAdminDeleteEvent is DELETE /admin/events/{id}; drafts only, so a
// published event's saves and shared links are never lost by accident.
func (s *Server) handleAdminDeleteEvent(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	existing, err := s.Store.EventByID(r.Context(), id)
	if err != nil {
		storeErr(w, err)
		return
	}
	if existing.Status != domain.EventDraft {
		writeErr(w, http.StatusConflict, "Only draft events can be deleted. Cancel a published event instead.")
		return
	}
	if err := s.Store.DeleteDraftEvent(r.Context(), id); err != nil {
		if errors.Is(err, postgres.ErrNotFound) {
			writeErr(w, http.StatusConflict, "Only draft events can be deleted.")
			return
		}
		storeErr(w, err)
		return
	}
	s.logAdminAction(r.Context(), "event.delete", "event", id, map[string]any{"title": existing.Title})
	w.WriteHeader(http.StatusNoContent)
}

// handleSaveEvent is POST /events/{id}/save: published events only.
func (s *Server) handleSaveEvent(w http.ResponseWriter, r *http.Request) {
	c := auth.FromContext(r.Context())
	ev, err := s.Store.EventByID(r.Context(), chi.URLParam(r, "id"))
	if err != nil {
		storeErr(w, err)
		return
	}
	if ev.Status != domain.EventPublished {
		writeErr(w, http.StatusNotFound, "That event couldn't be found.")
		return
	}
	if err := s.Store.SaveEvent(r.Context(), c.Subject, ev.ID); err != nil {
		storeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"saved": true})
}

// handleUnsaveEvent is DELETE /events/{id}/save.
func (s *Server) handleUnsaveEvent(w http.ResponseWriter, r *http.Request) {
	c := auth.FromContext(r.Context())
	if err := s.Store.UnsaveEvent(r.Context(), c.Subject, chi.URLParam(r, "id")); err != nil {
		storeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"saved": false})
}

// handleListSavedEvents is GET /me/saved-events: the traveller's saved,
// still-published events, newest save first.
func (s *Server) handleListSavedEvents(w http.ResponseWriter, r *http.Request) {
	c := auth.FromContext(r.Context())
	events, err := s.Store.SavedEvents(r.Context(), c.Subject, eventSavedListLimitSetting())
	if err != nil {
		storeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, events)
}
