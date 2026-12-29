package httpapi

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"math"
	"net/http"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/go-chi/chi/v5"

	"github.com/spotto/server/internal/auth"
	"github.com/spotto/server/internal/domain"
	"github.com/spotto/server/internal/geo"
	"github.com/spotto/server/internal/store/postgres"
)

// Trips on the server: a traveller's trips with their stops (where they
// stay), items (what they planned each day) and feedback (picks and skips
// of suggestions). Only the trip's owner can read or change it: the
// current trip's collaborators are names in the app's document, not
// accounts the server checks, so nobody else gets access. Another user's
// trip answers 404.
//
// GET/PUT /me/trip (the app's single trip planner) read and write the
// owner's current trip, keeping the whole app document.

// registerTripRoutes adds /me/trips. Call inside the traveller-only group.
func (s *Server) registerTripRoutes(r chi.Router) {
	r.Get("/me/trips", s.handleListUserTrips)
	r.Post("/me/trips", s.handleCreateUserTrip)
	r.Get("/me/trips/{id}", s.handleGetUserTrip)
	r.Put("/me/trips/{id}", s.handleUpdateUserTrip)
	r.Delete("/me/trips/{id}", s.handleDeleteUserTrip)
	r.Put("/me/trips/{id}/stops", s.handlePutTripStops)
	r.Post("/me/trips/{id}/items", s.handleAddTripItem)
	r.Patch("/me/trips/{id}/items/{itemId}", s.handleUpdateTripItem)
	r.Delete("/me/trips/{id}/items/{itemId}", s.handleDeleteTripItem)
	r.Post("/me/trips/{id}/feedback", s.handleAddTripFeedback)
	r.Get("/me/trips/{id}/events", s.handleTripDayEvents)
}

const (
	maxTripStops     = 60
	maxTripInterests = 20
	maxTripNameLen   = 120
	maxTripLabelLen  = 120
	maxTripCustomLen = 300
	maxTripRefLen    = 100
	// maxTripSpanDays bounds a trip's length (the day planner looks up to
	// 400 days ahead).
	maxTripSpanDays = 400
)

var (
	tripSlugRe   = regexp.MustCompile(`^[a-z0-9_]{1,40}$`)
	tripSlotRe   = regexp.MustCompile(`^[a-z0-9_]{0,40}$`)
	tripDestRe   = regexp.MustCompile(`^[a-z0-9-]{0,60}$`)
	tripStopIDRe = regexp.MustCompile(`^[A-Za-z0-9_-]{1,80}$`)
	tripParties  = map[string]bool{"": true, "solo": true, "couple": true, "family": true, "friends": true}
	tripPaces    = map[string]bool{"": true, "relaxed": true, "balanced": true, "packed": true}
	tripActions  = map[string]bool{"pick": true, "skip": true, "swap": true}
)

// tripSlotDefaultTimes is each day-planner slot's start (minutes since
// midnight), used when an item is added without a time.
var tripSlotDefaultTimes = map[string]int{
	"slot_early":     6*60 + 30,
	"slot_morning":   9 * 60,
	"slot_lunch":     12*60 + 30,
	"slot_afternoon": 15 * 60,
	"slot_sunset":    17*60 + 45,
	"slot_dinner":    19*60 + 30,
}

func parseTripDate(s string) (time.Time, bool) {
	t, err := time.Parse("2006-01-02", s)
	return t, err == nil
}

// validTripDates checks that start and end are dates (or empty) and that
// the range runs forward and isn't longer than maxTripSpanDays.
func validTripDates(start, end string) string {
	var st, en time.Time
	var ok bool
	if start != "" {
		if st, ok = parseTripDate(start); !ok {
			return "The start date must be a date like 2027-02-14."
		}
	}
	if end != "" {
		if en, ok = parseTripDate(end); !ok {
			return "The end date must be a date like 2027-02-14."
		}
	}
	if start != "" && end != "" {
		if en.Before(st) {
			return "The end date can't be before the start date."
		}
		if en.Sub(st) > maxTripSpanDays*24*time.Hour {
			return fmt.Sprintf("A trip can be up to %d days long.", maxTripSpanDays)
		}
	}
	return ""
}

// validateTripDetails checks a trip's own fields.
func validateTripDetails(t *domain.UserTrip) string {
	t.Name = strings.TrimSpace(t.Name)
	if utf8.RuneCountInString(t.Name) > maxTripNameLen {
		return fmt.Sprintf("The trip name is too long (%d characters at most).", maxTripNameLen)
	}
	t.StartDate, t.EndDate = strings.TrimSpace(t.StartDate), strings.TrimSpace(t.EndDate)
	if msg := validTripDates(t.StartDate, t.EndDate); msg != "" {
		return msg
	}
	if !tripParties[t.Party] {
		return "Choose who's going: solo, couple, family or friends."
	}
	if !tripPaces[t.Pace] {
		return "Choose a pace: relaxed, balanced or packed."
	}
	if t.BudgetTier != nil && (*t.BudgetTier < 1 || *t.BudgetTier > 4) {
		return "Choose a budget level from 1 to 4."
	}
	if len(t.Interests) > maxTripInterests {
		return fmt.Sprintf("Pick up to %d interests.", maxTripInterests)
	}
	seen := map[string]bool{}
	interests := make([]string, 0, len(t.Interests))
	for _, in := range t.Interests {
		in = strings.TrimSpace(in)
		if !tripSlugRe.MatchString(in) {
			return "One of the interests isn't valid. Please pick them from the list."
		}
		if !seen[in] {
			seen[in] = true
			interests = append(interests, in)
		}
	}
	t.Interests = interests
	return ""
}

// validateTripStops checks stops in place and gives each an id: one the
// trip already has is kept, anything else gets a new one (stop ids are
// unique across all trips).
func validateTripStops(stops []domain.TripStop, existing map[string]bool) string {
	if len(stops) > maxTripStops {
		return fmt.Sprintf("A trip can have up to %d stops.", maxTripStops)
	}
	used := map[string]bool{}
	for i := range stops {
		st := &stops[i]
		st.DestinationID = strings.ToLower(strings.TrimSpace(st.DestinationID))
		if !tripDestRe.MatchString(st.DestinationID) {
			return fmt.Sprintf("Stop %d: that destination isn't valid. Please pick one from the list.", i+1)
		}
		st.BaseLabel = strings.TrimSpace(st.BaseLabel)
		if utf8.RuneCountInString(st.BaseLabel) > maxTripLabelLen {
			return fmt.Sprintf("Stop %d: the place name is too long (%d characters at most).", i+1, maxTripLabelLen)
		}
		if st.DestinationID == "" && st.BaseLabel == "" {
			return fmt.Sprintf("Stop %d needs a destination or a place name.", i+1)
		}
		if (st.Lat == nil) != (st.Lng == nil) {
			return fmt.Sprintf("Stop %d: send both lat and lng, or neither.", i+1)
		}
		if st.Lat != nil && (math.IsNaN(*st.Lat) || *st.Lat < -90 || *st.Lat > 90 || math.IsNaN(*st.Lng) || *st.Lng < -180 || *st.Lng > 180) {
			return fmt.Sprintf("Stop %d: the location is out of range.", i+1)
		}
		st.StartDate, st.EndDate = strings.TrimSpace(st.StartDate), strings.TrimSpace(st.EndDate)
		if msg := validTripDates(st.StartDate, st.EndDate); msg != "" {
			return fmt.Sprintf("Stop %d: %s", i+1, msg)
		}
		if !existing[st.ID] || !tripStopIDRe.MatchString(st.ID) || used[st.ID] {
			st.ID = newID("tst")
		}
		used[st.ID] = true
	}
	return ""
}

// stopsEndDate is the latest stop end (or start) date, "" if none.
func stopsEndDate(stops []domain.TripStop) string {
	end := ""
	for _, st := range stops {
		for _, d := range []string{st.StartDate, st.EndDate} {
			if d > end {
				end = d
			}
		}
	}
	return end
}

// jsonObject reports whether raw is a JSON object.
func jsonObject(raw json.RawMessage) bool {
	trimmed := strings.TrimSpace(string(raw))
	return strings.HasPrefix(trimmed, "{") && json.Valid(raw)
}

func (s *Server) handleListUserTrips(w http.ResponseWriter, r *http.Request) {
	c := auth.FromContext(r.Context())
	trips, err := s.Store.ListUserTrips(r.Context(), c.Subject)
	if err != nil {
		storeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"trips": trips})
}

func (s *Server) handleGetUserTrip(w http.ResponseWriter, r *http.Request) {
	c := auth.FromContext(r.Context())
	t, err := s.Store.UserTripByID(r.Context(), c.Subject, chi.URLParam(r, "id"))
	if err != nil {
		storeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, t)
}

type createTripReq struct {
	Name       string            `json:"name"`
	StartDate  string            `json:"startDate"`
	EndDate    string            `json:"endDate"`
	Party      string            `json:"party"`
	Interests  []string          `json:"interests"`
	BudgetTier *int              `json:"budgetTier"`
	Pace       string            `json:"pace"`
	IsCurrent  bool              `json:"isCurrent"`
	Stops      []domain.TripStop `json:"stops"`
	Doc        json.RawMessage   `json:"doc"`
}

// handleCreateUserTrip adds a trip. It becomes the current trip only when
// isCurrent is true. A doc (the app's trip document) is kept as sent; it
// fills in the name, dates and stops the request leaves out.
func (s *Server) handleCreateUserTrip(w http.ResponseWriter, r *http.Request) {
	c := auth.FromContext(r.Context())
	var req createTripReq
	if !readJSON(w, r, &req) {
		return
	}
	if isJSONNull(req.Doc) {
		req.Doc = nil
	}
	if req.Doc != nil && !jsonObject(req.Doc) {
		writeErr(w, http.StatusBadRequest, "The trip plan must be a JSON object.")
		return
	}
	t := domain.UserTrip{
		ID: newID("trp"), OwnerID: c.Subject, Name: req.Name, StartDate: req.StartDate, EndDate: req.EndDate,
		Party: req.Party, Interests: req.Interests, BudgetTier: req.BudgetTier, Pace: req.Pace,
		IsCurrent: req.IsCurrent, Stops: req.Stops, Doc: req.Doc,
	}
	if t.Doc != nil {
		sum := postgres.SummarizeTripDoc(t.Doc)
		if strings.TrimSpace(t.Name) == "" {
			t.Name = sum.Name
		}
		if t.StartDate == "" && t.EndDate == "" {
			t.StartDate, t.EndDate = sum.StartDate, sum.EndDate
		}
	}
	if t.Stops == nil {
		t.Stops = []domain.TripStop{}
		if t.Doc != nil {
			t.Stops = postgres.DeriveTripStops(t.ID, t.Doc)
		}
	} else if msg := validateTripStops(t.Stops, nil); msg != "" {
		writeErr(w, http.StatusBadRequest, msg)
		return
	}
	if t.EndDate == "" && t.StartDate != "" {
		if end := stopsEndDate(t.Stops); end >= t.StartDate {
			t.EndDate = end
		}
	}
	if msg := validateTripDetails(&t); msg != "" {
		writeErr(w, http.StatusBadRequest, msg)
		return
	}
	if t.Name == "" {
		t.Name = "My trip"
	}
	out, err := s.Store.CreateUserTrip(r.Context(), t)
	if err != nil {
		storeErr(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, out)
}

func isJSONNull(raw json.RawMessage) bool {
	return len(raw) == 0 || strings.TrimSpace(string(raw)) == "null"
}

type updateTripReq struct {
	Name       *string         `json:"name"`
	StartDate  *string         `json:"startDate"`
	EndDate    *string         `json:"endDate"`
	Party      *string         `json:"party"`
	Interests  *[]string       `json:"interests"`
	BudgetTier *int            `json:"budgetTier"` // 0 clears it
	Pace       *string         `json:"pace"`
	IsCurrent  *bool           `json:"isCurrent"`
	Doc        json.RawMessage `json:"doc"`
}

// handleUpdateUserTrip changes the fields the request sends and leaves the
// rest. isCurrent true makes this the trip GET /me/trip shows. A doc
// replaces the stored document and, when it places any days, the stops.
func (s *Server) handleUpdateUserTrip(w http.ResponseWriter, r *http.Request) {
	c := auth.FromContext(r.Context())
	var req updateTripReq
	if !readJSON(w, r, &req) {
		return
	}
	t, err := s.Store.UserTripByID(r.Context(), c.Subject, chi.URLParam(r, "id"))
	if err != nil {
		storeErr(w, err)
		return
	}
	if req.Name != nil {
		t.Name = *req.Name
	}
	if req.StartDate != nil {
		t.StartDate = *req.StartDate
	}
	if req.EndDate != nil {
		t.EndDate = *req.EndDate
	}
	if req.Party != nil {
		t.Party = *req.Party
	}
	if req.Interests != nil {
		t.Interests = *req.Interests
	}
	if req.BudgetTier != nil {
		if *req.BudgetTier == 0 {
			t.BudgetTier = nil
		} else {
			t.BudgetTier = req.BudgetTier
		}
	}
	if req.Pace != nil {
		t.Pace = *req.Pace
	}
	if req.IsCurrent != nil {
		t.IsCurrent = *req.IsCurrent
	}
	var doc json.RawMessage
	var stops []domain.TripStop
	if !isJSONNull(req.Doc) {
		if !jsonObject(req.Doc) {
			writeErr(w, http.StatusBadRequest, "The trip plan must be a JSON object.")
			return
		}
		doc = req.Doc
		if derived := postgres.DeriveTripStops(t.ID, doc); len(derived) > 0 {
			stops = derived
		}
	}
	if msg := validateTripDetails(&t); msg != "" {
		writeErr(w, http.StatusBadRequest, msg)
		return
	}
	if t.Name == "" {
		t.Name = "My trip"
	}
	out, err := s.Store.UpdateUserTrip(r.Context(), t, doc, stops)
	if err != nil {
		storeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handleDeleteUserTrip(w http.ResponseWriter, r *http.Request) {
	c := auth.FromContext(r.Context())
	if err := s.Store.DeleteUserTrip(r.Context(), c.Subject, chi.URLParam(r, "id")); err != nil {
		storeErr(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// handlePutTripStops replaces the trip's stops with the list sent, in order.
func (s *Server) handlePutTripStops(w http.ResponseWriter, r *http.Request) {
	c := auth.FromContext(r.Context())
	var req struct {
		Stops []domain.TripStop `json:"stops"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	t, err := s.Store.UserTripByID(r.Context(), c.Subject, chi.URLParam(r, "id"))
	if err != nil {
		storeErr(w, err)
		return
	}
	existing := make(map[string]bool, len(t.Stops))
	for _, st := range t.Stops {
		existing[st.ID] = true
	}
	if req.Stops == nil {
		req.Stops = []domain.TripStop{}
	}
	if msg := validateTripStops(req.Stops, existing); msg != "" {
		writeErr(w, http.StatusBadRequest, msg)
		return
	}
	out, err := s.Store.ReplaceTripStops(r.Context(), c.Subject, t.ID, req.Stops)
	if err != nil {
		storeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

type addTripItemReq struct {
	Date      string `json:"date"`
	Slot      string `json:"slot"`
	Time      *int   `json:"time"`
	PlaceID   string `json:"placeId"`
	ContentID string `json:"contentId"`
	Custom    string `json:"custom"`
}

// validateTripItem checks a new item and fills its time from its slot when
// none was sent.
func validateTripItem(req addTripItemReq) (domain.TripItem, string) {
	it := domain.TripItem{
		Date: strings.TrimSpace(req.Date), Slot: strings.TrimSpace(req.Slot), Time: req.Time,
		PlaceID: strings.TrimSpace(req.PlaceID), ContentID: strings.TrimSpace(req.ContentID),
		Custom: strings.TrimSpace(req.Custom),
	}
	if _, ok := parseTripDate(it.Date); !ok {
		return it, "The date must be a date like 2027-02-14."
	}
	if !tripSlotRe.MatchString(it.Slot) {
		return it, "That time of day isn't valid. Please pick one from the list."
	}
	n := 0
	for _, v := range []string{it.PlaceID, it.ContentID, it.Custom} {
		if v != "" {
			n++
		}
	}
	if n != 1 {
		return it, "Add exactly one thing: a place, a guide or your own note."
	}
	if len(it.PlaceID) > maxTripRefLen || len(it.ContentID) > maxTripRefLen {
		return it, "That place or guide id isn't valid."
	}
	if utf8.RuneCountInString(it.Custom) > maxTripCustomLen {
		return it, fmt.Sprintf("Your note is too long (%d characters at most).", maxTripCustomLen)
	}
	if it.Time != nil && (*it.Time < 0 || *it.Time > 1439) {
		return it, "The time isn't valid. Please pick a time of day."
	}
	if it.Time == nil {
		if m, ok := tripSlotDefaultTimes[it.Slot]; ok {
			it.Time = &m
		}
	}
	return it, ""
}

func (s *Server) handleAddTripItem(w http.ResponseWriter, r *http.Request) {
	c := auth.FromContext(r.Context())
	var req addTripItemReq
	if !readJSON(w, r, &req) {
		return
	}
	it, msg := validateTripItem(req)
	if msg != "" {
		writeErr(w, http.StatusBadRequest, msg)
		return
	}
	it.ID = newID("tit")
	it.By = c.Subject
	out, err := s.Store.AddTripItem(r.Context(), c.Subject, chi.URLParam(r, "id"), it)
	if err != nil {
		storeErr(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, out)
}

// handleUpdateTripItem changes an item's time ("time": null clears it)
// and/or whether it was skipped.
func (s *Server) handleUpdateTripItem(w http.ResponseWriter, r *http.Request) {
	c := auth.FromContext(r.Context())
	var req map[string]json.RawMessage
	if !readJSON(w, r, &req) {
		return
	}
	var timeMin *int
	rawTime, setTime := req["time"]
	if setTime && !isJSONNull(rawTime) {
		var m int
		if json.Unmarshal(rawTime, &m) != nil || m < 0 || m > 1439 {
			writeErr(w, http.StatusBadRequest, "The time isn't valid. Please pick a time of day.")
			return
		}
		timeMin = &m
	}
	var skipped *bool
	if raw, ok := req["skipped"]; ok && !isJSONNull(raw) {
		var b bool
		if json.Unmarshal(raw, &b) != nil {
			writeErr(w, http.StatusBadRequest, "\"skipped\" must be true or false.")
			return
		}
		skipped = &b
	}
	if !setTime && skipped == nil {
		writeErr(w, http.StatusBadRequest, "Nothing to change: send a new time or mark it skipped.")
		return
	}
	out, err := s.Store.UpdateTripItem(r.Context(), c.Subject, chi.URLParam(r, "id"), chi.URLParam(r, "itemId"), setTime, timeMin, skipped)
	if err != nil {
		storeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handleDeleteTripItem(w http.ResponseWriter, r *http.Request) {
	c := auth.FromContext(r.Context())
	if err := s.Store.DeleteTripItem(r.Context(), c.Subject, chi.URLParam(r, "id"), chi.URLParam(r, "itemId")); err != nil {
		storeErr(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// handleAddTripFeedback records that the traveller picked, skipped or
// swapped a suggested place (the planner learns from these later).
func (s *Server) handleAddTripFeedback(w http.ResponseWriter, r *http.Request) {
	c := auth.FromContext(r.Context())
	var req struct {
		PlaceID string `json:"placeId"`
		Action  string `json:"action"`
		Slot    string `json:"slot"`
		Date    string `json:"date"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	fb := domain.TripFeedback{
		TripID: chi.URLParam(r, "id"), PlaceID: strings.TrimSpace(req.PlaceID), Action: strings.TrimSpace(req.Action),
		Slot: strings.TrimSpace(req.Slot), Date: strings.TrimSpace(req.Date),
	}
	switch {
	case fb.PlaceID == "" || len(fb.PlaceID) > maxTripRefLen:
		writeErr(w, http.StatusBadRequest, "Say which place this is about.")
		return
	case !tripActions[fb.Action]:
		writeErr(w, http.StatusBadRequest, "Choose pick, skip or swap.")
		return
	case !tripSlotRe.MatchString(fb.Slot):
		writeErr(w, http.StatusBadRequest, "That time of day isn't valid. Please pick one from the list.")
		return
	}
	if fb.Date != "" {
		if _, ok := parseTripDate(fb.Date); !ok {
			writeErr(w, http.StatusBadRequest, "The date must be a date like 2027-02-14.")
			return
		}
	}
	out, err := s.Store.AddTripFeedback(r.Context(), c.Subject, fb)
	if err != nil {
		storeErr(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, out)
}

// stopOnDate is the first stop whose dates cover date (YYYY-MM-DD).
func stopOnDate(stops []domain.TripStop, date string) *domain.TripStop {
	for i := range stops {
		st := &stops[i]
		if st.StartDate == "" {
			continue
		}
		end := st.EndDate
		if end == "" {
			end = st.StartDate
		}
		if st.StartDate <= date && date <= end {
			return st
		}
	}
	return nil
}

// tripStopCentre is the stop's own position, else its destination's centre.
func tripStopCentre(st *domain.TripStop) (lat, lng float64, ok bool) {
	if st.Lat != nil && st.Lng != nil {
		return *st.Lat, *st.Lng, true
	}
	return postgres.TripRegionCentre(st.DestinationID)
}

func latLngBox(lat, lng, radiusKm float64) postgres.LatLngBox {
	dLat := radiusKm / 111.0
	cos := math.Cos(lat * math.Pi / 180)
	if cos < 0.01 {
		cos = 0.01
	}
	dLng := radiusKm / (111.0 * cos)
	return postgres.LatLngBox{MinLat: lat - dLat, MaxLat: lat + dLat, MinLng: lng - dLng, MaxLng: lng + dLng}
}

// tripDayEvent is one thing on at a trip stop on a day: a dated event, a
// ticketed event or experience date, or a weekly experience running that
// day (Windows holds its times, nil when the vendor's hours decide).
type tripDayEvent struct {
	Kind         string                             `json:"kind"` // event | experience
	ID           string                             `json:"id"`
	ServiceID    string                             `json:"serviceId,omitempty"` // bookable through /bookings
	OccurrenceID string                             `json:"occurrenceId,omitempty"`
	Title        string                             `json:"title"`
	Description  string                             `json:"description,omitempty"`
	Category     string                             `json:"category,omitempty"`
	PlaceID      string                             `json:"placeId,omitempty"`
	VendorID     string                             `json:"vendorId,omitempty"`
	VenueName    string                             `json:"venueName,omitempty"`
	StartsAt     *time.Time                         `json:"startsAt,omitempty"`
	EndsAt       *time.Time                         `json:"endsAt,omitempty"`
	Windows      []domain.ServiceAvailabilityWindow `json:"windows,omitempty"`
	PriceMinor   int64                              `json:"priceMinor"`
	Currency     string                             `json:"currency,omitempty"`
	PriceLabel   string                             `json:"priceLabel,omitempty"`
	CoverURL     string                             `json:"coverUrl,omitempty"`
	Lat          float64                            `json:"lat"`
	Lng          float64                            `json:"lng"`
	DistanceKm   float64                            `json:"distanceKm"`
}

// weeklyServiceRunsOn reports whether a weekly-scheduled service runs on
// day (a Sri Lankan date), and its windows that day.
func weeklyServiceRunsOn(svc domain.BookableService, day time.Time) (bool, []domain.ServiceAvailabilityWindow) {
	date := day.Format("2006-01-02")
	for _, b := range svc.BlackoutDates {
		if b == date {
			return false, nil
		}
	}
	if svc.Availability == nil {
		return true, nil
	}
	windows := (*svc.Availability)[weekdayKey(day)]
	return len(windows) > 0, windows
}

// sortTripDayEvents puts dated things first by start time, then weekly
// ones nearest first.
func sortTripDayEvents(out []tripDayEvent) {
	sort.SliceStable(out, func(i, j int) bool {
		a, b := out[i], out[j]
		if (a.StartsAt == nil) != (b.StartsAt == nil) {
			return a.StartsAt != nil
		}
		if a.StartsAt != nil && !a.StartsAt.Equal(*b.StartsAt) {
			return a.StartsAt.Before(*b.StartsAt)
		}
		return a.DistanceKm < b.DistanceKm
	})
}

// handleTripDayEvents lists events and experiences on at the trip's stop on
// ?date=YYYY-MM-DD, within ?radiusKm= (default 25, at most 100) of it.
// Empty when no stop covers that date or the stop has no known position.
func (s *Server) handleTripDayEvents(w http.ResponseWriter, r *http.Request) {
	c := auth.FromContext(r.Context())
	date := strings.TrimSpace(r.URL.Query().Get("date"))
	day, err := time.ParseInLocation("2006-01-02", date, sriLankaLocation)
	if err != nil {
		writeErr(w, http.StatusBadRequest, "The date must be a date like 2027-02-14.")
		return
	}
	radius := 25.0
	if v, err := strconv.ParseFloat(r.URL.Query().Get("radiusKm"), 64); err == nil && v > 0 && v <= 100 {
		radius = v
	}
	t, err := s.Store.UserTripByID(r.Context(), c.Subject, chi.URLParam(r, "id"))
	if err != nil {
		storeErr(w, err)
		return
	}
	out := []tripDayEvent{}
	stop := stopOnDate(t.Stops, date)
	if stop == nil {
		writeJSON(w, http.StatusOK, map[string]any{"date": date, "stop": nil, "events": out})
		return
	}
	lat, lng, ok := tripStopCentre(stop)
	if !ok {
		writeJSON(w, http.StatusOK, map[string]any{"date": date, "stop": stop, "events": out})
		return
	}
	from, to := day, day.AddDate(0, 0, 1)
	box := latLngBox(lat, lng, radius)

	events, err := s.Store.PublishedEventsOverlapping(r.Context(), from, to, box, 100)
	if err != nil {
		storeErr(w, err)
		return
	}
	for _, ev := range events {
		d := geo.HaversineKm(lat, lng, ev.Lat, ev.Lng)
		if d > radius {
			continue
		}
		startsAt := ev.StartsAt
		out = append(out, tripDayEvent{
			Kind: "event", ID: ev.ID, Title: ev.Title, Description: ev.Description, Category: ev.Category,
			PlaceID: ev.PlaceID, VendorID: ev.VendorID, VenueName: ev.VenueName, StartsAt: &startsAt, EndsAt: ev.EndsAt,
			PriceMinor: ev.PriceMinor, Currency: ev.Currency, CoverURL: ev.CoverURL, Lat: ev.Lat, Lng: ev.Lng, DistanceKm: d,
		})
	}

	listings, err := s.Store.ExperienceListings(r.Context(), postgres.ExperienceFilter{Limit: 200, Box: &box})
	if err != nil {
		storeErr(w, err)
		return
	}
	byService := map[string]postgres.ExperienceListing{}
	var dated []string
	fromListing := func(l postgres.ExperienceListing, d float64) tripDayEvent {
		svc := l.Service
		kind := "experience"
		if svc.Type == domain.BookingTypeEvent {
			kind = "event"
		}
		return tripDayEvent{
			Kind: kind, ID: svc.ID, ServiceID: svc.ID, Title: svc.Name, Description: svc.Description, Category: l.Category,
			PlaceID: l.PlaceID, VendorID: l.VendorID, VenueName: l.VendorName, PriceMinor: svc.PriceMinor,
			Currency: svc.Currency, PriceLabel: svc.PriceLabel, Lat: l.Lat, Lng: l.Lng, DistanceKm: d,
		}
	}
	distances := map[string]float64{}
	for _, l := range listings {
		d := geo.HaversineKm(lat, lng, l.Lat, l.Lng)
		if d > radius {
			continue
		}
		if l.Service.Scheduling == domain.SchedulingOccurrences {
			byService[l.Service.ID] = l
			distances[l.Service.ID] = d
			dated = append(dated, l.Service.ID)
			continue
		}
		if runs, windows := weeklyServiceRunsOn(l.Service, day); runs {
			ev := fromListing(l, d)
			ev.Windows = windows
			out = append(out, ev)
		}
	}
	occurrences, err := s.Store.ScheduledOccurrencesBetween(r.Context(), dated, from, to)
	if err != nil {
		storeErr(w, err)
		return
	}
	for _, o := range occurrences {
		l, ok := byService[o.ServiceID]
		if !ok {
			continue
		}
		ev := fromListing(l, distances[o.ServiceID])
		startsAt, endsAt := o.StartAt, o.EndAt
		ev.OccurrenceID, ev.StartsAt, ev.EndsAt = o.ID, &startsAt, &endsAt
		out = append(out, ev)
	}
	sortTripDayEvents(out)
	writeJSON(w, http.StatusOK, map[string]any{"date": date, "stop": stop, "events": out})
}

// handleGetTrip returns the current trip's app document, or null.
func (s *Server) handleGetTrip(w http.ResponseWriter, r *http.Request) {
	c := auth.FromContext(r.Context())
	doc, err := s.Store.CurrentTripDoc(r.Context(), c.Subject)
	if err != nil {
		if errors.Is(err, postgres.ErrNotFound) {
			writeJSON(w, http.StatusOK, nil)
			return
		}
		storeErr(w, err)
		return
	}
	writeRawJSON(w, http.StatusOK, doc)
}

// handlePutTrip stores the whole trip document (Trip.toJson()) as the
// current trip, as sent: segments, inspirations and anything newer app
// builds add are kept. Its segments and day locations become the trip's
// stops.
func (s *Server) handlePutTrip(w http.ResponseWriter, r *http.Request) {
	c := auth.FromContext(r.Context())
	body, err := io.ReadAll(r.Body)
	if err != nil {
		var maxBytesErr *http.MaxBytesError
		if errors.As(err, &maxBytesErr) {
			writeErr(w, http.StatusRequestEntityTooLarge, "The trip is too big to save.")
			return
		}
		log.Printf("trips: read legacy trip body failed (user_id=%s): %v", c.Subject, err)
		writeErr(w, http.StatusBadRequest, "The trip couldn't be read. Please try again.")
		return
	}
	var legacy domain.Trip
	if !jsonObject(body) || json.Unmarshal(body, &legacy) != nil {
		writeErr(w, http.StatusBadRequest, "The request body isn't valid JSON.")
		return
	}
	if _, err := s.Store.SaveCurrentTripDoc(r.Context(), c.Subject, newID("trp"), body, legacy); err != nil {
		writeInternalErr(w, err, "save current trip user="+c.Subject)
		return
	}
	writeRawJSON(w, http.StatusOK, body)
}

func writeRawJSON(w http.ResponseWriter, status int, raw json.RawMessage) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_, _ = w.Write(raw)
}
