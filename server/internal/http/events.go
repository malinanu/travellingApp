package httpapi

import (
	"encoding/json"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/spotto/server/internal/auth"
	"github.com/spotto/server/internal/domain"
	"github.com/spotto/server/internal/geo"
	"github.com/spotto/server/internal/store/postgres"
)

type eventUpsertReq struct {
	Title          string  `json:"title"`
	Description    string  `json:"description"`
	Category       string  `json:"category"`
	PlaceID        string  `json:"placeId"`
	StartsAt       string  `json:"startsAt"`
	EndsAt         string  `json:"endsAt"`
	RecurrenceRule string  `json:"recurrenceRule"`
	PriceMinor     int64   `json:"priceMinor"`
	Currency       string  `json:"currency"`
	CoverURL       string  `json:"coverUrl"`
	Status         string  `json:"status"`
	Lat            float64 `json:"lat"`
	Lng            float64 `json:"lng"`
	RegionID       string  `json:"regionId"`
	VenueName      string  `json:"venueName"`
}

func parseEventTimes(startsStr, endsStr string) (time.Time, *time.Time, string) {
	startsAt, err := time.Parse(time.RFC3339, strings.TrimSpace(startsStr))
	if err != nil {
		return time.Time{}, nil, "Please give the start time as a date and time like 2026-12-23T18:30:00+05:30."
	}
	var endsAt *time.Time
	if strings.TrimSpace(endsStr) != "" {
		t, err := time.Parse(time.RFC3339, strings.TrimSpace(endsStr))
		if err != nil {
			return time.Time{}, nil, "Please give the end time as a date and time like 2026-12-23T21:00:00+05:30."
		}
		if t.Before(startsAt) {
			return time.Time{}, nil, "The event must end after it starts."
		}
		endsAt = &t
	}
	return startsAt, endsAt, ""
}

// handlePublicEvents returns published upcoming events, filtered by optional
// category, region, placeId, query (q), tag, from/to dates, and lat/lng/radiusKm.
func (s *Server) handlePublicEvents(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	from := time.Now().Add(-2 * time.Hour)
	if raw := strings.TrimSpace(q.Get("from")); raw != "" {
		if t, err := time.Parse(time.RFC3339, raw); err == nil {
			from = t
		}
	}
	var to *time.Time
	if raw := strings.TrimSpace(q.Get("to")); raw != "" {
		if t, err := time.Parse(time.RFC3339, raw); err == nil {
			to = &t
		}
	}
	events, err := s.Store.ListEvents(r.Context(), postgres.EventFilter{
		Status:   domain.EventPublished,
		Category: strings.TrimSpace(q.Get("category")),
		RegionID: strings.TrimSpace(q.Get("region")),
		PlaceID:  strings.TrimSpace(q.Get("placeId")),
		Query:    strings.TrimSpace(q.Get("q")),
		Tag:      strings.TrimSpace(q.Get("tag")),
		From:     &from,
		To:       to,
		Limit:    100,
	})
	if err != nil {
		storeErr(w, err)
		return
	}
	lat, errLat := strconv.ParseFloat(q.Get("lat"), 64)
	lng, errLng := strconv.ParseFloat(q.Get("lng"), 64)
	if errLat == nil && errLng == nil {
		radius := 100.0
		if v, err := strconv.ParseFloat(q.Get("radiusKm"), 64); err == nil && v > 0 && v <= 500 {
			radius = v
		}
		within := make([]domain.Event, 0, len(events))
		for _, ev := range events {
			if ev.Lat == 0 && ev.Lng == 0 {
				within = append(within, ev)
				continue
			}
			d := geo.HaversineKm(lat, lng, ev.Lat, ev.Lng)
			if d <= radius {
				ev.DistanceKm = &d
				within = append(within, ev)
			}
		}
		sort.SliceStable(within, func(i, j int) bool {
			if within[i].DistanceKm == nil && within[j].DistanceKm == nil {
				return within[i].StartsAt.Before(within[j].StartsAt)
			}
			if within[i].DistanceKm == nil {
				return false
			}
			if within[j].DistanceKm == nil {
				return true
			}
			return *within[i].DistanceKm < *within[j].DistanceKm
		})
		events = within
	}
	writeJSONWithETag(w, r, http.StatusOK, events)
}

// handlePlaceEvents returns upcoming published events linked to a place.
func (s *Server) handlePlaceEvents(w http.ResponseWriter, r *http.Request) {
	placeID := chi.URLParam(r, "id")
	from := time.Now().Add(-2 * time.Hour)
	events, err := s.Store.ListEvents(r.Context(), postgres.EventFilter{
		Status:  domain.EventPublished,
		PlaceID: placeID,
		From:    &from,
		Limit:   50,
	})
	if err != nil {
		storeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, events)
}

func (s *Server) handleVendorListEvents(w http.ResponseWriter, r *http.Request) {
	v, ok := s.requireVendor(w, r)
	if !ok {
		return
	}
	events, err := s.Store.ListVendorEvents(r.Context(), v.ID)
	if err != nil {
		storeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, events)
}

func (s *Server) handleVendorCreateEvent(w http.ResponseWriter, r *http.Request) {
	v, ok := s.requireVendor(w, r)
	if !ok {
		return
	}
	var req eventUpsertReq
	if !readJSON(w, r, &req) {
		return
	}
	title := strings.TrimSpace(req.Title)
	if title == "" {
		writeErr(w, http.StatusBadRequest, "Please give the event a title.")
		return
	}
	startsAt, endsAt, errMsg := parseEventTimes(req.StartsAt, req.EndsAt)
	if errMsg != "" {
		writeErr(w, http.StatusBadRequest, errMsg)
		return
	}
	status := domain.EventDraft
	if req.Status == string(domain.EventPublished) {
		status = domain.EventPublished
	}
	placeID := strings.TrimSpace(req.PlaceID)
	lat, lng, regionID, venueName := req.Lat, req.Lng, req.RegionID, req.VenueName
	if lat == 0 && lng == 0 {
		lat, lng = v.Lat, v.Lng
	}
	if regionID == "" && v.RegionID != nil {
		regionID = *v.RegionID
	}
	if venueName == "" {
		venueName = v.Name
	}
	c := auth.FromContext(r.Context())
	newEv := domain.Event{
		ID:             newID("evt_"),
		VendorID:       v.ID,
		PlaceID:        placeID,
		Title:          title,
		Description:    strings.TrimSpace(req.Description),
		Category:       strings.TrimSpace(req.Category),
		StartsAt:       startsAt,
		EndsAt:         endsAt,
		RecurrenceRule: strings.TrimSpace(req.RecurrenceRule),
		PriceMinor:     req.PriceMinor,
		Currency:       strings.TrimSpace(req.Currency),
		CoverURL:       strings.TrimSpace(req.CoverURL),
		Status:         status,
		Lat:            lat,
		Lng:            lng,
		RegionID:       regionID,
		VenueName:      venueName,
		CreatedBy:      c.Subject,
	}
	if !s.eventWithinPlan(w, r, v, newEv, "") {
		return
	}
	ev, err := s.Store.CreateEvent(r.Context(), newEv)
	if err != nil {
		storeErr(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, ev)
}

func (s *Server) handleVendorUpdateEvent(w http.ResponseWriter, r *http.Request) {
	v, ok := s.requireVendor(w, r)
	if !ok {
		return
	}
	existing, err := s.Store.EventByID(r.Context(), chi.URLParam(r, "id"))
	if err != nil {
		storeErr(w, err)
		return
	}
	if existing.VendorID != v.ID {
		writeErr(w, http.StatusNotFound, "That event couldn't be found.")
		return
	}
	before := existing
	var raw json.RawMessage
	if !readJSON(w, r, &raw) {
		return
	}
	var req eventUpsertReq
	sent := map[string]json.RawMessage{}
	if err := json.Unmarshal(raw, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "The request body isn't valid JSON.")
		return
	}
	_ = json.Unmarshal(raw, &sent)
	// Only an edit that makes the event take a plan slot (publishing a
	// draft, moving a past event forward) is checked, so a vendor over
	// their allowance after a downgrade can still fix a typo.
	wasCounting := eventCountsTowardLimit(existing, time.Now())
	if t := strings.TrimSpace(req.Title); t != "" {
		existing.Title = t
	}
	if req.Description != "" {
		existing.Description = strings.TrimSpace(req.Description)
	}
	if req.Category != "" {
		existing.Category = strings.TrimSpace(req.Category)
	}
	if req.StartsAt != "" {
		startsAt, endsAt, errMsg := parseEventTimes(req.StartsAt, req.EndsAt)
		if errMsg != "" {
			writeErr(w, http.StatusBadRequest, errMsg)
			return
		}
		existing.StartsAt = startsAt
		existing.EndsAt = endsAt
	}
	// A field the request leaves out keeps its value, so a body that only
	// flips status (the Publish / Unpublish toggle) can't wipe the price or
	// the repeat rule. Sending "" or 0 still clears them on purpose.
	if _, ok := sent["recurrenceRule"]; ok {
		existing.RecurrenceRule = strings.TrimSpace(req.RecurrenceRule)
	}
	if _, ok := sent["priceMinor"]; ok {
		if req.PriceMinor < 0 {
			writeErr(w, http.StatusBadRequest, "The ticket price can't be negative.")
			return
		}
		existing.PriceMinor = req.PriceMinor
	}
	if req.Currency != "" {
		existing.Currency = strings.TrimSpace(req.Currency)
	}
	if req.CoverURL != "" {
		existing.CoverURL = strings.TrimSpace(req.CoverURL)
	}
	switch domain.EventStatus(req.Status) {
	case domain.EventDraft, domain.EventPublished, domain.EventCancelled:
		existing.Status = domain.EventStatus(req.Status)
	}
	if req.VenueName != "" {
		existing.VenueName = strings.TrimSpace(req.VenueName)
	}
	if !wasCounting && !s.eventWithinPlan(w, r, v, existing, existing.ID) {
		return
	}
	updated, err := s.Store.UpdateEvent(r.Context(), existing)
	if err != nil {
		storeErr(w, err)
		return
	}
	s.notifyEventSavers(r.Context(), updated, eventChangeNotice(before, updated, time.Now()))
	writeJSON(w, http.StatusOK, updated)
}

func (s *Server) handleVendorDeleteEvent(w http.ResponseWriter, r *http.Request) {
	v, ok := s.requireVendor(w, r)
	if !ok {
		return
	}
	if err := s.Store.DeleteVendorEvent(r.Context(), v.ID, chi.URLParam(r, "id")); err != nil {
		storeErr(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleAdminListEvents(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	events, err := s.Store.ListEvents(r.Context(), postgres.EventFilter{
		Status:   domain.EventStatus(strings.TrimSpace(q.Get("status"))),
		Category: strings.TrimSpace(q.Get("category")),
		RegionID: strings.TrimSpace(q.Get("region")),
		Query:    strings.TrimSpace(q.Get("q")),
		Tag:      strings.TrimSpace(q.Get("tag")),
		Limit:    200,
	})
	if err != nil {
		storeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, events)
}

func (s *Server) handleAdminCreateEvent(w http.ResponseWriter, r *http.Request) {
	var req adminEventEditReq
	if !readJSON(w, r, &req) {
		return
	}
	// New events are published unless the admin asks for a draft.
	if req.Status != string(domain.EventDraft) {
		req.Status = string(domain.EventPublished)
	}
	ev, errMsg := applyAdminEventEdit(domain.Event{Category: "general", Currency: "LKR", IsCommunity: true}, req, eventMaxTagsSetting())
	if errMsg != "" {
		writeErr(w, http.StatusBadRequest, errMsg)
		return
	}
	if !s.validateEventPlace(w, r, ev.PlaceID) {
		return
	}
	c := auth.FromContext(r.Context())
	ev.ID = newID("evt_")
	ev.CreatedBy = c.Subject
	created, err := s.Store.CreateEvent(r.Context(), ev)
	if err != nil {
		storeErr(w, err)
		return
	}
	s.logAdminAction(r.Context(), "event.create", "event", created.ID, map[string]any{
		"title": created.Title, "status": created.Status, "startsAt": created.StartsAt,
	})
	writeJSON(w, http.StatusCreated, created)
}

func (s *Server) handleAdminSetEventStatus(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Status string `json:"status"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	st := domain.EventStatus(strings.TrimSpace(req.Status))
	if st != domain.EventDraft && st != domain.EventPublished && st != domain.EventCancelled {
		writeErr(w, http.StatusBadRequest, "Status must be draft, published or cancelled.")
		return
	}
	before, err := s.Store.EventByID(r.Context(), chi.URLParam(r, "id"))
	if err != nil {
		storeErr(w, err)
		return
	}
	ev, err := s.Store.SetEventStatus(r.Context(), before.ID, st)
	if err != nil {
		storeErr(w, err)
		return
	}
	notified := s.notifyEventSavers(r.Context(), ev, eventChangeNotice(before, ev, time.Now()))
	s.logAdminAction(r.Context(), "event.status", "event", ev.ID, map[string]any{
		"from": before.Status, "to": ev.Status, "saversNotified": notified,
	})
	writeJSON(w, http.StatusOK, ev)
}
