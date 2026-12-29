package httpapi

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/spotto/server/internal/auth"
	"github.com/spotto/server/internal/domain"
	"github.com/spotto/server/internal/holidays"
	"github.com/spotto/server/internal/store/postgres"
	"github.com/spotto/server/internal/upstream"
	"github.com/spotto/server/internal/brand"
)

func (s *Server) handleVendorBusiness(w http.ResponseWriter, r *http.Request) {
	v, ok := s.requireVendor(w, r)
	if !ok {
		return
	}
	// Best-effort: a vendor with no synced place yet (never approved, or
	// syncVendorPlace hasn't run) just gets no vibe data rather than a
	// failed request â€” this is supplementary read-only info, not core to
	// the response.
	if place, err := s.Store.PlaceByVendorID(r.Context(), v.ID); err == nil {
		if vibe, err := s.Store.VibeAggregate(r.Context(), place.ID); err == nil {
			v.Vibe = &vibe
		} else {
			logLookupErr("vendor business: load vibe (vendor_id="+v.ID+" place_id="+place.ID+")", err)
		}
	} else {
		logLookupErr("vendor business: load place (vendor_id="+v.ID+")", err)
	}
	writeJSON(w, http.StatusOK, v)
}

// requireBusinessProfileAccess additionally gates Business Profile writes:
// owners (and legacy empty-VendorRole rows) always pass; managers need an
// active (redeemed, unrevoked, unexpired) profile grant; staff are always
// rejected. Call after requireEditableVendor/requireApprovedVendor, before
// any Business Profile mutation. GET /vendor/business intentionally stays
// open to all roles (see server.go) since the portal shell reads it on
// every page â€” only writes are gated here.
func (s *Server) requireBusinessProfileAccess(w http.ResponseWriter, r *http.Request, v domain.Vendor) bool {
	c := auth.FromContext(r.Context())
	if c.VendorRole == domain.VendorRoleOwner || c.VendorRole == "" {
		return true
	}
	if c.VendorRole == domain.VendorRoleManager {
		active, err := s.Store.ActiveVendorProfileGrant(r.Context(), v.ID, c.Subject)
		if err == nil && active {
			return true
		}
		if err != nil && !errors.Is(err, postgres.ErrNotFound) {
			writeInternalErr(w, err, "profile access: check grant vendor="+v.ID+" user="+c.Subject)
			return false
		}
	}
	writeErrCode(w, http.StatusForbidden, "profile_access_locked", "Ask the account owner for profile access to make this change.")
	return false
}

func (s *Server) handleUpdateVendorBusiness(w http.ResponseWriter, r *http.Request) {
	v, ok := s.requireEditableVendor(w, r)
	if !ok {
		return
	}
	if !s.requireBusinessProfileAccess(w, r, v) {
		return
	}
	var raw json.RawMessage
	if !readJSON(w, r, &raw) {
		return
	}
	profile, err := sanitizeVendorProfileWrite(raw, v.Profile)
	if err != nil {
		writeErr(w, http.StatusBadRequest, "The business profile must be a JSON object.")
		return
	}
	if err := s.Store.UpdateVendorProfile(r.Context(), v.ID, profile); err != nil {
		writeInternalErr(w, err, "save vendor profile vendor="+v.ID)
		return
	}
	v.Profile = profile
	s.syncVendorPlaceBestEffort(r.Context(), v)
	writeJSON(w, http.StatusOK, v)
}

// handleUpdateVendorIdentity corrects business name/town/map-pin location â€”
// these are otherwise set once at registration and never touched again.
func (s *Server) handleUpdateVendorIdentity(w http.ResponseWriter, r *http.Request) {
	v, ok := s.requireEditableVendor(w, r)
	if !ok {
		return
	}
	if !s.requireBusinessProfileAccess(w, r, v) {
		return
	}
	var req struct {
		Name string  `json:"name"`
		Town string  `json:"town"`
		Lat  float64 `json:"lat"`
		Lng  float64 `json:"lng"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	if req.Name == "" || req.Town == "" {
		writeErr(w, http.StatusBadRequest, "Enter your business name and town.")
		return
	}
	if err := s.Store.UpdateVendorIdentity(r.Context(), v.ID, req.Name, req.Town, req.Lat, req.Lng); err != nil {
		writeInternalErr(w, err, "save vendor name and town vendor="+v.ID)
		return
	}
	v.Name, v.Town, v.Lat, v.Lng = req.Name, req.Town, req.Lat, req.Lng
	s.syncVendorPlaceBestEffort(r.Context(), v)
	writeJSON(w, http.StatusOK, v)
}

// handleUpdateVendorBRCertNumber sets/edits the vendor's Business
// Registration certificate number â€” either a Gemini pre-fill the vendor
// confirmed as-is, or one they typed/corrected themselves. Any edit
// re-queues eROC verification (see Store.SetVendorBRCertNumber).
func (s *Server) handleUpdateVendorBRCertNumber(w http.ResponseWriter, r *http.Request) {
	v, ok := s.requireEditableVendor(w, r)
	if !ok {
		return
	}
	if !s.requireBusinessProfileAccess(w, r, v) {
		return
	}
	var req struct {
		CertNumber string `json:"certNumber"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	certNo := strings.ToUpper(strings.TrimSpace(req.CertNumber))
	if len(certNo) > 20 {
		writeErr(w, http.StatusBadRequest, "The certificate number is too long (20 characters at most).")
		return
	}
	if err := s.Store.SetVendorBRCertNumber(r.Context(), v.ID, certNo); err != nil {
		writeInternalErr(w, err, "save BR certificate number vendor="+v.ID)
		return
	}
	v.BRCertNumber, v.BRCertCompanyName, v.BRCertMessage, v.BRCertAttempts = certNo, "", "", 0
	v.BRCertVerifiedAt = nil
	if certNo == "" {
		v.BRCertVerifyStatus = domain.BRCertVerifyNone
	} else {
		v.BRCertVerifyStatus = domain.BRCertVerifyPending
	}
	writeJSON(w, http.StatusOK, v)
}

// handleUpdateVendorCategory changes the business type â€” separate from
// handleUpdateVendorBusiness since category is a top-level vendors column,
// not part of the profile JSON blob that endpoint replaces wholesale.
func (s *Server) handleUpdateVendorCategory(w http.ResponseWriter, r *http.Request) {
	v, ok := s.requireEditableVendor(w, r)
	if !ok {
		return
	}
	if !s.requireBusinessProfileAccess(w, r, v) {
		return
	}
	var req struct {
		Category string `json:"category"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	if req.Category == "" {
		writeErr(w, http.StatusBadRequest, "Choose a category for your business.")
		return
	}
	if !domain.ValidCategoryID(req.Category) {
		writeErr(w, http.StatusBadRequest, "That category isn't one of the options. Please pick one from the list.")
		return
	}
	if err := s.Store.UpdateVendorCategory(r.Context(), v.ID, req.Category); err != nil {
		writeInternalErr(w, err, "save vendor category vendor="+v.ID)
		return
	}
	v.Category = req.Category
	s.syncVendorPlaceBestEffort(r.Context(), v)
	writeJSON(w, http.StatusOK, v)
}

const holidayNoticeDays = 7

type upcomingHoliday struct {
	Date string `json:"date"` // "2006-01-02"
	Name string `json:"name"`
}

// handleUpcomingVendorHolidays lists public holidays within the notice
// window that this vendor hasn't yet recorded an open/closed decision for
// â€” gated to owner+manager (RequireVendorManagerOrAbove in server.go), not
// staff, and deliberately not behind requireBusinessProfileAccess since
// answering it is a narrow, lighter action than full profile edits.
func (s *Server) handleUpcomingVendorHolidays(w http.ResponseWriter, r *http.Request) {
	v, ok := s.requireVendor(w, r)
	if !ok {
		return
	}
	all, err := holidays.Upcoming(r.Context(), s.GoogleCalendarAPIKey, v.Country, holidayNoticeDays)
	if err != nil {
		writeUpstreamErr(w, http.StatusInternalServerError, upstream.ScrubURL(err), "load upcoming holidays vendor="+v.ID+" country="+v.Country, "Couldn't load upcoming holidays right now. Please try again in a moment.")
		return
	}
	var profile vendorProfileDoc
	if err := json.Unmarshal(orEmpty(v.Profile), &profile); err != nil {
		log.Printf("upcoming holidays: stored profile can't be read, showing no decisions (vendor_id=%s): %v", v.ID, err)
	}
	decided := make(map[string]bool, len(profile.HolidayOverrides))
	for _, ov := range profile.HolidayOverrides {
		decided[ov.Date] = true
	}

	out := make([]upcomingHoliday, 0, len(all))
	for _, h := range all {
		date := h.Date.Format("2006-01-02")
		if !decided[date] {
			out = append(out, upcomingHoliday{Date: date, Name: h.Name})
		}
	}
	writeJSON(w, http.StatusOK, out)
}

// handleVendorHolidayDecision records an owner/manager's open/closed
// decision for a specific date â€” a narrow read-modify-write on just the
// holidayOverrides field, reusing the existing full-profile store method
// rather than needing a dedicated one.
func (s *Server) handleVendorHolidayDecision(w http.ResponseWriter, r *http.Request) {
	v, ok := s.requireVendor(w, r)
	if !ok {
		return
	}
	var req struct {
		Date   string `json:"date"`
		Name   string `json:"name"`
		Closed bool   `json:"closed"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	if _, err := time.Parse("2006-01-02", req.Date); err != nil {
		writeErr(w, http.StatusBadRequest, "The date must be a date like 2027-02-14.")
		return
	}

	var data map[string]any
	if err := json.Unmarshal(orEmpty(v.Profile), &data); err != nil {
		// Saving on top of a profile we can't read would wipe it.
		writeInternalErr(w, err, "holiday override: read stored profile vendor="+v.ID)
		return
	}
	if data == nil {
		data = map[string]any{}
	}
	var profile vendorProfileDoc
	if err := json.Unmarshal(orEmpty(v.Profile), &profile); err != nil {
		// Partly filled is fine here: only the overrides are used.
		log.Printf("holiday override: stored profile only partly readable (vendor_id=%s): %v", v.ID, err)
	}

	overrides := make([]holidayOverrideDoc, 0, len(profile.HolidayOverrides)+1)
	for _, ov := range profile.HolidayOverrides {
		if ov.Date != req.Date {
			overrides = append(overrides, ov)
		}
	}
	overrides = append(overrides, holidayOverrideDoc{Date: req.Date, Name: req.Name, Closed: req.Closed})
	data["holidayOverrides"] = overrides

	updated, err := json.Marshal(data)
	if err != nil {
		writeInternalErr(w, err, "encode vendor profile with holiday override vendor="+v.ID)
		return
	}
	if err := s.Store.UpdateVendorProfile(r.Context(), v.ID, updated); err != nil {
		writeInternalErr(w, err, "save holiday override vendor="+v.ID)
		return
	}
	v.Profile = updated
	s.syncVendorPlaceBestEffort(r.Context(), v)
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

func (s *Server) handleVendorMenu(w http.ResponseWriter, r *http.Request) {
	v, ok := s.requireVendor(w, r)
	if !ok {
		return
	}
	writeJSON(w, http.StatusOK, json.RawMessage(orEmpty(v.Menu)))
}

func orEmpty(m json.RawMessage) []byte {
	if len(m) == 0 {
		return []byte(`{}`)
	}
	return m
}

func (s *Server) handleUpdateVendorMenu(w http.ResponseWriter, r *http.Request) {
	v, ok := s.requireEditableVendor(w, r)
	if !ok {
		return
	}
	var menu json.RawMessage
	if !readJSON(w, r, &menu) {
		return
	}
	if err := s.Store.UpdateVendorMenu(r.Context(), v.ID, menu); err != nil {
		writeInternalErr(w, err, "save vendor menu vendor="+v.ID)
		return
	}
	v.Menu = menu
	s.syncVendorPlaceBestEffort(r.Context(), v)
	writeJSON(w, http.StatusOK, menu)
}

func (s *Server) handleVendorOffers(w http.ResponseWriter, r *http.Request) {
	v, ok := s.requireVendor(w, r)
	if !ok {
		return
	}
	offers, err := s.Store.OffersByVendor(r.Context(), v.ID)
	if err != nil {
		storeErr(w, err)
		return
	}
	if offers == nil {
		offers = []domain.Offer{}
	}
	if err := s.Store.FillCouponsLeft(r.Context(), offers, time.Now()); err != nil {
		storeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, offers)
}

func (s *Server) handleCreateOffer(w http.ResponseWriter, r *http.Request) {
	v, ok := s.requireApprovedVendor(w, r)
	if !ok {
		return
	}
	var o domain.Offer
	if !readJSON(w, r, &o) {
		return
	}
	if o.Title == "" {
		writeErr(w, http.StatusBadRequest, "Give the offer a title.")
		return
	}
	if o.StartsAt != nil && o.EndsAt != nil && !o.EndsAt.After(*o.StartsAt) {
		writeErr(w, http.StatusBadRequest, "The offer's end time must be after its start time.")
		return
	}
	o.ID = newID("off")
	o.VendorID = v.ID
	if !s.normalizeOfferService(w, r, v.ID, &o) {
		return
	}
	if !normalizeOfferWindow(w, &o) {
		return
	}
	if o.Status == "" {
		o.Status = domain.OfferDraft
	}
	if !validOfferStatus(o.Status) {
		writeErr(w, http.StatusBadRequest, "That offer status isn't valid. Use draft, scheduled, live, ending or ended.")
		return
	}
	if o.StartsAt != nil && o.StartsAt.After(time.Now()) && o.Status == domain.OfferLive {
		o.Status = domain.OfferScheduled
	}
	if !s.dealPublishAllowed(w, r, v, o.Status, nil, o.EndsAt, true) {
		return
	}
	if !s.offerWithinLimit(w, r, v, o.Status, "") {
		return
	}
	if err := s.Store.UpsertOffer(r.Context(), o); err != nil {
		writeInternalErr(w, err, "save offer "+o.ID+" vendor="+v.ID)
		return
	}
	s.noteDealPublished(r.Context(), v.ID, o.Status)
	s.syncVendorPlaceBestEffort(r.Context(), v)
	writeJSON(w, http.StatusCreated, o)
}

func (s *Server) handleUpdateOffer(w http.ResponseWriter, r *http.Request) {
	v, ok := s.requireApprovedVendor(w, r)
	if !ok {
		return
	}
	existing, err := s.Store.OfferByID(r.Context(), chi.URLParam(r, "id"))
	if err != nil || existing.VendorID != v.ID {
		writeErr(w, http.StatusNotFound, "That offer couldn't be found.")
		return
	}
	var o domain.Offer
	if !readJSON(w, r, &o) {
		return
	}
	if o.StartsAt != nil && o.EndsAt != nil && !o.EndsAt.After(*o.StartsAt) {
		writeErr(w, http.StatusBadRequest, "The offer's end time must be after its start time.")
		return
	}
	o.ID = existing.ID
	o.VendorID = v.ID
	if !s.normalizeOfferService(w, r, v.ID, &o) {
		return
	}
	if !normalizeOfferWindow(w, &o) {
		return
	}
	if o.Status == "" {
		o.Status = existing.Status
	}
	if !validOfferStatus(o.Status) {
		writeErr(w, http.StatusBadRequest, "That offer status isn't valid. Use draft, scheduled, live, ending or ended.")
		return
	}
	if o.StartsAt != nil && o.StartsAt.After(time.Now()) && o.Status == domain.OfferLive {
		o.Status = domain.OfferScheduled
	}
	if !s.dealPublishAllowed(w, r, v, o.Status, &existing, o.EndsAt, true) {
		return
	}
	if !s.offerWithinLimit(w, r, v, o.Status, existing.ID) {
		return
	}
	if err := s.Store.UpsertOffer(r.Context(), o); err != nil {
		writeInternalErr(w, err, "save offer "+o.ID+" vendor="+v.ID)
		return
	}
	s.noteDealPublished(r.Context(), v.ID, o.Status)
	s.syncVendorPlaceBestEffort(r.Context(), v)
	writeJSON(w, http.StatusOK, o)
}

// offerCountsTowardLimit reports whether an offer in this status uses one of
// the plan's active-offer slots. Scheduled offers count too, so a vendor can't
// queue up more offers than their plan allows and have the scheduler publish
// them all later.
func offerCountsTowardLimit(st domain.OfferStatus) bool {
	return st == domain.OfferLive || st == domain.OfferEnding || st == domain.OfferScheduled
}

// offerWithinLimit enforces the plan's active-offer limit for an offer about
// to be saved in status st. excludeID is the offer being edited (it must not
// count against itself). It writes the error response and returns false when
// the offer may not be saved. A failed count is treated as a refusal rather
// than letting the offer through.
func (s *Server) offerWithinLimit(w http.ResponseWriter, r *http.Request, v domain.Vendor, st domain.OfferStatus, excludeID string) bool {
	if !offerCountsTowardLimit(st) {
		return true
	}
	ent := s.resolveVendorEntitlements(r.Context(), v)
	if ent.ActiveOffersLimit < 0 {
		return true
	}
	n, err := s.Store.CommittedOfferCount(r.Context(), v.ID, excludeID)
	if err != nil {
		writeInternalErr(w, err, "count committed offers vendor="+v.ID)
		return false
	}
	if n >= ent.ActiveOffersLimit {
		writeErr(w, http.StatusPaymentRequired, fmt.Sprintf("Your plan allows %d active offers and you've reached it. Pause one, or upgrade on the Subscription page to publish more.", ent.ActiveOffersLimit))
		return false
	}
	return true
}

// validOfferStatus is the allow-list for statuses a vendor may set.
func validOfferStatus(st domain.OfferStatus) bool {
	switch st {
	case domain.OfferDraft, domain.OfferScheduled, domain.OfferLive, domain.OfferEnding, domain.OfferEnded:
		return true
	}
	return false
}

func (s *Server) handleOfferStatus(w http.ResponseWriter, r *http.Request) {
	v, ok := s.requireApprovedVendor(w, r)
	if !ok {
		return
	}
	var req struct {
		Status domain.OfferStatus `json:"status"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	if !validOfferStatus(req.Status) {
		writeErr(w, http.StatusBadRequest, "That offer status isn't valid. Use draft, scheduled, live, ending or ended.")
		return
	}
	existing, err := s.Store.OfferByID(r.Context(), chi.URLParam(r, "id"))
	if err != nil || existing.VendorID != v.ID {
		writeErr(w, http.StatusNotFound, "That offer couldn't be found.")
		return
	}
	if !s.dealPublishAllowed(w, r, v, req.Status, &existing, nil, false) {
		return
	}
	if !s.offerWithinLimit(w, r, v, req.Status, chi.URLParam(r, "id")) {
		return
	}
	if err := s.Store.SetOfferStatus(r.Context(), chi.URLParam(r, "id"), v.ID, req.Status); err != nil {
		storeErr(w, err)
		return
	}
	s.noteDealPublished(r.Context(), v.ID, req.Status)
	s.syncVendorPlaceBestEffort(r.Context(), v)
	writeJSON(w, http.StatusOK, map[string]string{"status": string(req.Status)})
}

func (s *Server) handleDeleteOffer(w http.ResponseWriter, r *http.Request) {
	v, ok := s.requireApprovedVendor(w, r)
	if !ok {
		return
	}
	if err := s.Store.DeleteOffer(r.Context(), chi.URLParam(r, "id"), v.ID); err != nil {
		storeErr(w, err)
		return
	}
	s.syncVendorPlaceBestEffort(r.Context(), v)
	writeJSON(w, http.StatusOK, map[string]string{"status": "deleted"})
}

// handleOfferClaims lists the claim/redemption activity for one of the
// caller's own offers â€” drives the vendor portal's offer detail drawer.
func (s *Server) handleOfferClaims(w http.ResponseWriter, r *http.Request) {
	v, ok := s.requireVendor(w, r)
	if !ok {
		return
	}
	id := chi.URLParam(r, "id")
	offer, err := s.Store.OfferByID(r.Context(), id)
	if err != nil || offer.VendorID != v.ID {
		writeErr(w, http.StatusNotFound, "That offer couldn't be found.")
		return
	}
	claims, err := s.Store.ClaimsByOfferID(r.Context(), id)
	if err != nil {
		storeErr(w, err)
		return
	}
	if claims == nil {
		claims = []domain.Claim{}
	}
	writeJSON(w, http.StatusOK, claims)
}

// syncVendorPlaceBestEffort keeps the traveller-facing Place row's headline
// "deal" in sync with vendor v's most relevant live/ending offer, logging
// (not failing the request) on error â€” the primary offer CRUD operation
// already succeeded by the time this runs, and a sync hiccup shouldn't
// undo it from the caller's perspective.
func (s *Server) syncVendorPlaceBestEffort(ctx context.Context, v domain.Vendor) {
	if err := s.syncVendorPlace(ctx, v); err != nil {
		log.Printf("vendor place: sync to the map failed, will catch up on the next change or backfill (vendor_id=%s): %v", v.ID, err)
	}
}

// resyncVendorPlaceByID reloads vendor vendorID and resyncs its Place, for
// changes made outside the vendor's own edits (a plan starting or ending
// changes its sponsored placement). Errors are logged.
func (s *Server) resyncVendorPlaceByID(ctx context.Context, vendorID string) {
	v, err := s.Store.VendorByID(ctx, vendorID)
	if err != nil {
		log.Printf("vendor place: load vendor for map sync failed (vendor_id=%s): %v", vendorID, err)
		return
	}
	s.syncVendorPlaceBestEffort(ctx, v)
}

// vendorProfileDoc mirrors the vendor-facing VendorProfile shape
// (web/packages/shared/src/types.ts) stored as opaque JSON on Vendor.Profile.
type vendorProfileDoc struct {
	Wifi *struct {
		Enabled bool    `json:"enabled"`
		Score   float64 `json:"score"`
	} `json:"wifi"`
	BestTimes []string `json:"bestTimes"`
	SeaView   bool     `json:"seaView"`
	// Hours is keyed by lowercase weekday name ("monday".."sunday") â€” see
	// weekdayKey. A missing entry or one with Closed=true means the vendor
	// is closed that day. vendorHoursDoc's UnmarshalJSON transparently
	// migrates the pre-per-day {open,close} shape on read.
	Hours     vendorHoursDoc `json:"hours"`
	Amenities       []string `json:"amenities"`
	Blurb           string   `json:"blurb"`
	Special         string   `json:"special,omitempty"`
	PopularFor      string   `json:"popularFor,omitempty"`
	TargetCustomer  string   `json:"targetCustomer,omitempty"`
	PriceRange      string   `json:"priceRange,omitempty"`
	ReservationNote string   `json:"reservationNote,omitempty"`
	Contact         *struct {
		Phone     string `json:"phone"`
		Website   string `json:"website"`
		Instagram string `json:"instagram"`
		Facebook  string `json:"facebook"`
	} `json:"contact"`
	// HolidayOverrides records an owner/manager's explicit open/closed
	// decision for a specific date (see handleVendorHolidayDecision) â€” a
	// Closed:true entry for today always wins over the regular weekly
	// Hours schedule in syncVendorPlace.
	HolidayOverrides []holidayOverrideDoc `json:"holidayOverrides"`
}

type dayHoursDoc struct {
	Open   string `json:"open"`
	Close  string `json:"close"`
	Closed bool   `json:"closed"`
}

// vendorHoursDoc is keyed by lowercase weekday name. Its UnmarshalJSON
// transparently migrates the single {open, close} pair every vendor's
// hours were stored as before per-day hours existed: on read, if the
// per-day shape doesn't parse, it falls back to the legacy shape and
// expands it across all 7 days, so existing vendors don't silently show
// blank hours to travellers until they happen to resave via the new UI.
// Saves always write the new per-day shape (the vendor web app no longer
// produces the legacy one).
type vendorHoursDoc map[string]dayHoursDoc

func (h *vendorHoursDoc) UnmarshalJSON(b []byte) error {
	var perDay map[string]dayHoursDoc
	if err := json.Unmarshal(b, &perDay); err == nil {
		*h = perDay
		return nil
	}
	var legacy struct {
		Open  string `json:"open"`
		Close string `json:"close"`
	}
	if err := json.Unmarshal(b, &legacy); err != nil {
		return err
	}
	expanded := make(vendorHoursDoc, len(weekdayKeys))
	for _, k := range weekdayKeys {
		expanded[k] = dayHoursDoc{Open: legacy.Open, Close: legacy.Close}
	}
	*h = expanded
	return nil
}

type holidayOverrideDoc struct {
	Date   string `json:"date"` // "2006-01-02"
	Name   string `json:"name"`
	Closed bool   `json:"closed"`
}

// vendorMenuPresetDoc mirrors one MenuPreset from
// web/packages/shared/src/types.ts â€” a whole named menu the vendor can
// toggle live via vendorMenuDoc.ActivePresetID.
type vendorMenuPresetDoc struct {
	ID       string           `json:"id"`
	Name     string           `json:"name"`
	Sections []map[string]any `json:"sections"`
}

// vendorMenuDoc mirrors StoredMenuDoc â€” either the legacy bare
// {sections: [...]} shape any vendor who hasn't resaved since presets
// shipped may still have, or {presets: [...], activePresetId} once they
// have. Presets wins whenever non-empty; see effectiveMenuSections. The
// traveller-facing Place.Data.menu is always a bare array of the
// resolved/filtered sections, never this wrapped document.
type vendorMenuDoc struct {
	Sections       []map[string]any      `json:"sections"` // legacy-only, ignored once Presets is non-empty
	Presets        []vendorMenuPresetDoc `json:"presets"`
	ActivePresetID string                `json:"activePresetId"`
}

// availableToday implements MenuItem/MenuSection.availableDays' whitelist
// semantics: an absent or nil "availableDays" means unrestricted (always
// available); once present, only an explicit `true` for today's weekday
// key counts â€” an absent or `false` entry excludes it.
func availableToday(m map[string]any, today string) bool {
	raw, ok := m["availableDays"]
	if !ok || raw == nil {
		return true
	}
	days, ok := raw.(map[string]any)
	if !ok {
		return true
	}
	v, _ := days[today].(bool)
	return v
}

// effectiveMenuSections picks the preset travellers should currently see
// (the one matching ActivePresetID, falling back to the first preset if
// it matches none, or to the legacy bare Sections wrapped as an implicit
// single preset if there are no Presets at all), then filters out any
// section/item not available today, dropping a section left with zero
// items. Returns the same []map[string]any shape data["menu"] has always
// held in syncVendorPlace.
func effectiveMenuSections(doc vendorMenuDoc, now time.Time) []map[string]any {
	sections := doc.Sections
	if len(doc.Presets) > 0 {
		active := doc.Presets[0]
		for _, p := range doc.Presets {
			if p.ID == doc.ActivePresetID {
				active = p
				break
			}
		}
		sections = active.Sections
	}

	today := weekdayKey(now)
	out := make([]map[string]any, 0, len(sections))
	for _, sec := range sections {
		if !availableToday(sec, today) {
			continue
		}
		rawItems, _ := sec["items"].([]any)
		kept := make([]any, 0, len(rawItems))
		for _, ri := range rawItems {
			if item, ok := ri.(map[string]any); ok && availableToday(item, today) {
				kept = append(kept, item)
			}
		}
		if len(kept) == 0 {
			continue
		}
		sec["items"] = kept
		out = append(out, sec)
	}
	return out
}

// wifiSpeedLabel derives the two display strings the traveller app expects
// (speed/label) from the single 0-10 score a vendor sets â€” the vendor
// portal only collects a score, not free text, so this keeps both sides
// consistent with the score slider's own "Patchy â†” Blazing fast" labels.
func wifiSpeedLabel(score float64) string {
	switch {
	case score >= 8:
		return "Blazing fast"
	case score >= 5:
		return "Good"
	case score > 0:
		return "Patchy"
	default:
		return ""
	}
}

// categoryLabel resolves a vendor category id to its display label via the
// canonical domain.VendorCategories taxonomy (falling back through legacy
// aliases for rows written before migration 024). Unrecognized values pass
// through unchanged rather than erroring, same as before this taxonomy
// existed. Mirrors web/packages/shared/src/vendor-categories.ts and
// app/lib/data/vendor_categories.dart.
func categoryLabel(category string) string {
	if c, ok := domain.CategoryByID(category); ok {
		return c.Label
	}
	return category
}

// formatHourLabel renders a "HH:MM" 24h time (as produced by an
// &lt;input type="time"&gt;) as a traveller-friendly "3:04 PM" string.
// Returns the input unchanged if it doesn't parse.
func formatHourLabel(hhmm string) string {
	t, err := time.Parse("15:04", hhmm)
	if err != nil {
		return hhmm
	}
	return t.Format("3:04 PM")
}

var sriLankaLocation *time.Location

func init() {
	loc, err := time.LoadLocation("Asia/Colombo")
	if err == nil {
		sriLankaLocation = loc
	} else {
		sriLankaLocation = time.FixedZone("Asia/Colombo", 5*3600+1800)
	}
}

// weekdayKeys maps time.Weekday's Sunday=0 ordering to the lowercase
// keys vendorProfileDoc.Hours and the vendor web app both use.
var weekdayKeys = [...]string{"sunday", "monday", "tuesday", "wednesday", "thursday", "friday", "saturday"}

func weekdayKey(t time.Time) string { return weekdayKeys[t.Weekday()] }

// closedOverrideFor returns the Closed:true holiday override for date
// ("2006-01-02"), if the vendor recorded one.
func closedOverrideFor(profile vendorProfileDoc, date string) (holidayOverrideDoc, bool) {
	for _, ov := range profile.HolidayOverrides {
		if ov.Date == date && ov.Closed {
			return ov, true
		}
	}
	return holidayOverrideDoc{}, false
}

// hoursEntry returns the weekday's hours if they describe an actual opening
// (present, not marked closed, both times set).
func hoursEntry(profile vendorProfileDoc, t time.Time) (dayHoursDoc, bool) {
	day, ok := profile.Hours[weekdayKey(t)]
	if !ok || day.Closed || day.Open == "" || day.Close == "" {
		return dayHoursDoc{}, false
	}
	return day, true
}

// isOvernight reports whether a window runs past midnight into the next
// day. open == close counts as overnight, i.e. a full 24h shift, so
// "00:00–00:00" means open all day.
func isOvernight(day dayHoursDoc) bool { return day.Close <= day.Open }

// openWindowAt reports which shift, if any, has the vendor open at `at`
// (evaluated in Sri Lanka time). An overnight window belongs to the day it
// opens on: Monday 22:00–02:00 covers Monday 22:00–24:00 and Tuesday
// 00:00–02:00, regardless of Tuesday's own entry.
//
// A Closed:true holiday override for date D closes every instant whose
// local date is D, and also cancels D's own shift spilling into D+1 (that
// shift never opened).
func openWindowAt(profile vendorProfileDoc, at time.Time) (day dayHoursDoc, fromYesterday bool, ok bool) {
	at = at.In(sriLankaLocation)
	if _, closed := closedOverrideFor(profile, at.Format("2006-01-02")); closed {
		return dayHoursDoc{}, false, false
	}
	t := at.Format("15:04")
	if today, has := hoursEntry(profile, at); has {
		if isOvernight(today) {
			if t >= today.Open {
				return today, false, true
			}
		} else if t >= today.Open && t < today.Close {
			return today, false, true
		}
	}
	y := at.AddDate(0, 0, -1)
	if _, closed := closedOverrideFor(profile, y.Format("2006-01-02")); closed {
		return dayHoursDoc{}, false, false
	}
	if yday, has := hoursEntry(profile, y); has && isOvernight(yday) && t < yday.Close {
		return yday, true, true
	}
	return dayHoursDoc{}, false, false
}

// todayHoursAndOpenNow computes the traveller-facing "hours" display string
// and "openNow" bool for `now`'s date: a Closed:true holiday override for
// today always wins over the regular weekly schedule (see
// vendorProfileDoc.HolidayOverrides), otherwise today's weekday entry in
// Hours is used (or "closed today" if absent/marked closed). While
// yesterday's overnight shift is still running (e.g. 01:00 after a
// 22:00–02:00 day), the label shows that shift's window so the traveller
// doesn't see "Closed today" next to an open badge.
func todayHoursAndOpenNow(profile vendorProfileDoc, now time.Time) (string, bool) {
	if now.IsZero() {
		now = time.Now()
	}
	now = now.In(sriLankaLocation)
	if ov, closed := closedOverrideFor(profile, now.Format("2006-01-02")); closed {
		name := ov.Name
		if name == "" {
			name = "public holiday"
		}
		return "Closed today — " + name, false
	}
	label := func(d dayHoursDoc) string { return formatHourLabel(d.Open) + " – " + formatHourLabel(d.Close) }
	shift, fromYesterday, open := openWindowAt(profile, now)
	if open && fromYesterday {
		return label(shift), true
	}
	day, ok := hoursEntry(profile, now)
	if !ok {
		if raw, present := profile.Hours[weekdayKey(now)]; present && raw.Closed {
			return "Closed today", false
		}
		return "", false
	}
	return label(day), open
}

// syncVendorPlace mirrors vendor v's current profile â€” headline offer,
// Wi-Fi/sea-view/best-times/amenities/blurb/hours/contact, and menu â€” into
// the traveller-facing Place.Data, lazily creating a minimal Place if v
// doesn't have one yet (real, non-seeded vendors otherwise have no map
// presence at all). Vendor is the sole authoritative source for
// name/lat/lng/category now that all of them have a real update path, so
// this always overwrites those rather than only seeding them once.
func (s *Server) syncVendorPlace(ctx context.Context, v domain.Vendor) error {
	err := s.syncVendorPlaceOnce(ctx, v)
	if postgres.IsUniqueViolation(err) {
		// Two syncs of a vendor with no place yet (say, two payments
		// landing at once) both create one; the slower is refused by the
		// one-place-per-vendor index. Run it again over the place that won.
		err = s.syncVendorPlaceOnce(ctx, v)
	}
	return err
}

func (s *Server) syncVendorPlaceOnce(ctx context.Context, v domain.Vendor) error {
	offers, err := s.Store.OffersByVendor(ctx, v.ID)
	if err != nil {
		return fmt.Errorf("load offers: %w", err)
	}
	headline := pickHeadlineOffer(offers)

	place, err := s.Store.PlaceByVendorID(ctx, v.ID)
	if errors.Is(err, postgres.ErrNotFound) {
		place = domain.Place{ID: newID("plc"), VendorID: &v.ID, Data: json.RawMessage(`{}`)}
	} else if err != nil {
		return fmt.Errorf("load vendor place: %w", err)
	}
	place.Name = v.Name

	var data map[string]any
	if err := json.Unmarshal(orEmpty(place.Data), &data); err != nil {
		log.Printf("vendor place: stored place data can't be read, rebuilding it (vendor_id=%s place_id=%s): %v", v.ID, place.ID, err)
	}
	if data == nil {
		data = map[string]any{}
	}
	data["lat"] = v.Lat
	data["lng"] = v.Lng
	data["type"] = categoryLabel(v.Category)
	data["categoryId"] = v.Category
	if c, ok := domain.CategoryByID(v.Category); ok {
		data["color"] = domain.PinColorForSegment(c.Segment)
	}

	// Propagate the vendor's Google Place ID into the place's JSONB so
	// that enrichWithPlaceDetails (traveller.go) can look up live phone/
	// website/accessibility data for vendor-registered places, not just
	// the importsrilanka-seeded ones.
	if v.GooglePlaceID != nil && *v.GooglePlaceID != "" {
		data["source"] = "google_places"
		data["sourceId"] = *v.GooglePlaceID
	}

	if headline != nil {
		deal := map[string]any{
			"id":                  headline.ID,
			"active":              true,
			"label":               headline.Title,
			"tag":                 headline.Value,
			"reservationRequired": headline.ReservationRequired,
		}
		if offerUnlocksWithBooking(*headline) {
			deal["serviceId"] = *headline.ServiceID
		}
		if headline.Status == domain.OfferScheduled {
			// Nothing is on yet: show the next deal as coming up, not
			// claimable (active stays false so maps and filters skip it).
			deal["active"] = false
			deal["upcoming"] = true
		}
		if headline.Terms != "" {
			deal["terms"] = headline.Terms
		}
		if headline.Category != "" {
			deal["category"] = headline.Category
		}
		if headline.StartsAt != nil {
			deal["startsAt"] = headline.StartsAt.UTC().Format(time.RFC3339)
		}
		if headline.EndsAt != nil {
			deal["endsAt"] = headline.EndsAt.UTC().Format(time.RFC3339)
		}
		if headline.StartAt != "" {
			deal["start"] = headline.StartAt
		}
		if headline.EndAt != "" {
			deal["end"] = headline.EndAt
		}
		// Daily hours ("HH:MM", Sri Lankan time) and the coupon limit,
		// so the app can say when the deal runs and that coupons are
		// limited. How many are left is read live when claiming.
		if headline.HasDailyWindow() {
			deal["dailyStart"] = headline.DailyStart
			deal["dailyEnd"] = headline.DailyEnd
			deal["hours"] = headline.DailyWindowLabel()
		}
		if headline.Limit > 0 {
			deal["limit"] = headline.Limit
			deal["limitPer"] = headline.LimitPer
		}
		data["deal"] = deal
	} else {
		data["deal"] = map[string]any{"id": nil, "active": false, "label": "", "tag": ""}
	}

	ent := s.resolveVendorEntitlements(ctx, v)
	// A profile boost (included in the package or paid one-off) makes the
	// place sponsored for its days and puts it first among sponsored places.
	boostedUntil, err := s.Store.BoostedUntil(ctx, v.ID)
	if err != nil {
		log.Printf("vendor place: load boost failed, syncing as not boosted (vendor_id=%s): %v", v.ID, err)
		boostedUntil = nil
	}
	boosted := boostedUntil != nil
	data["isSponsored"] = ent.SponsoredSlot || boosted
	data["sponsored"] = ent.SponsoredSlot || boosted
	data["isBoosted"] = boosted
	if boosted {
		data["boostedUntil"] = boostedUntil.UTC().Format(time.RFC3339)
	} else {
		delete(data, "boostedUntil")
	}

	var profile vendorProfileDoc
	if err := json.Unmarshal(orEmpty(v.Profile), &profile); err != nil {
		log.Printf("vendor place: vendor profile can't be read, place synced without profile details (vendor_id=%s): %v", v.ID, err)
	}

	if profile.Wifi != nil && profile.Wifi.Enabled {
		data["wifi"] = map[string]any{
			"score": profile.Wifi.Score,
			"speed": wifiSpeedLabel(profile.Wifi.Score),
			"label": wifiSpeedLabel(profile.Wifi.Score),
		}
	} else {
		delete(data, "wifi")
	}
	data["seaView"] = profile.SeaView
	bestTimes := profile.BestTimes
	if bestTimes == nil {
		bestTimes = []string{}
	}
	data["bestTimes"] = bestTimes
	tags := profile.Amenities
	if tags == nil {
		tags = []string{}
	}
	data["tags"] = tags
	s.setPlaceVerification(ctx, v, tags, data)
	data["blurb"] = profile.Blurb
	setStoryField := func(key, val string) {
		val = strings.TrimSpace(val)
		if r := []rune(val); len(r) > 240 {
			val = string(r[:240])
		}
		if val != "" {
			data[key] = val
		} else {
			delete(data, key)
		}
	}
	setStoryField("special", profile.Special)
	setStoryField("popularFor", profile.PopularFor)
	setStoryField("targetCustomer", profile.TargetCustomer)
	setStoryField("priceRange", profile.PriceRange)
	setStoryField("reservationNote", profile.ReservationNote)
	if pr := strings.TrimSpace(profile.PriceRange); pr == "$" || pr == "$$" || pr == "$$$" {
		data["priceLevel"] = pr
	}

	data["hours"], data["openNow"] = todayHoursAndOpenNow(profile, time.Now())
	// Place-level facts, cuisines, dietary options and values the vendor
	// set in the modes flow (vendor_modes.go), as taxonomy IDs.
	data["placeFacts"] = placeFactsFromProfile(v.Profile)

	contact := map[string]any{"phone": "", "website": "", "instagram": "", "facebook": ""}
	if profile.Contact != nil {
		contact = map[string]any{
			"phone": profile.Contact.Phone, "website": profile.Contact.Website,
			"instagram": profile.Contact.Instagram, "facebook": profile.Contact.Facebook,
		}
	}
	data["contact"] = contact

	var menuDoc vendorMenuDoc
	if err := json.Unmarshal(orEmpty(v.Menu), &menuDoc); err != nil {
		log.Printf("vendor place: vendor menu can't be read, place synced without a menu (vendor_id=%s): %v", v.ID, err)
	}
	data["menu"] = effectiveMenuSections(menuDoc, time.Now())

	// Mirror the vendor's uploaded media into the traveller listing: a cover
	// image, the gallery, and a promo video (all public R2 URLs) â€” plus
	// each one's thumbnail/blur-placeholder pair alongside it (additive,
	// "cover"/"gallery" themselves are left exactly as-is for backward
	// compatibility). No signing needed here for the new fields:
	// signMediaRefs (traveller.go) already walks the whole unmarshaled
	// Place.Data JSON recursively and signs every "/media/raw/<key>" path
	// by structure, not by field name; coverMicro is a data: URI, not a
	// stored path, so signMediaPath leaves it untouched by its own
	// existing early-return.
	if mediaRows, mErr := s.Store.MediaByOwner(ctx, "vendor", v.ID); mErr == nil {
		gallery, galleryThumbs := []string{}, []string{}
		cover, coverThumb, coverMicro, promo := "", "", "", ""
		for _, m := range mediaRows {
			thumbPath := ""
			if m.ThumbKey != "" && s.Media != nil {
				thumbPath = s.Media.PublicURL(m.ThumbKey)
			}
			switch m.Role {
			case "cover":
				cover, coverThumb, coverMicro = m.URL, thumbPath, m.MicroThumb
			case "promo":
				promo = m.URL
			case "gallery":
				gallery = append(gallery, m.URL)
				galleryThumbs = append(galleryThumbs, thumbPath)
			}
		}
		if cover == "" && len(gallery) > 0 {
			cover, coverThumb = gallery[0], galleryThumbs[0]
		}
		data["cover"] = cover
		data["coverThumb"] = coverThumb
		data["coverMicro"] = coverMicro
		data["gallery"] = gallery
		data["galleryThumbs"] = galleryThumbs
		data["promoVideo"] = promo
	}

	place.Data, err = json.Marshal(data)
	if err != nil {
		return fmt.Errorf("encode place data: %w", err)
	}
	if err := s.Store.UpsertPlace(ctx, place); err != nil {
		return fmt.Errorf("save place %s: %w", place.ID, err)
	}
	return nil
}

// pickHeadlineOffer picks the single offer synced into Place.Data.deal â€”
// live beats ending, ties broken by most-recently-updated (offer IDs are
// random hex, not chronological). With nothing live it falls back to the
// soonest scheduled offer, shown as upcoming. Returns nil if there's
// neither.
func pickHeadlineOffer(offers []domain.Offer) *domain.Offer {
	if live := pickLiveOffer(offers); live != nil {
		return live
	}
	return pickUpcomingOffer(offers, time.Now())
}

// pickUpcomingOffer returns the scheduled offer that starts soonest after
// now, so the app can show what's coming when nothing is live.
func pickUpcomingOffer(offers []domain.Offer, now time.Time) *domain.Offer {
	var best *domain.Offer
	for i := range offers {
		o := &offers[i]
		if o.Status != domain.OfferScheduled || o.StartsAt == nil || !o.StartsAt.After(now) {
			continue
		}
		if best == nil || o.StartsAt.Before(*best.StartsAt) {
			best = o
		}
	}
	return best
}

// pickLiveOffer returns the vendor's most relevant live (or ending) offer.
func pickLiveOffer(offers []domain.Offer) *domain.Offer {
	var best *domain.Offer
	for i := range offers {
		o := &offers[i]
		if o.Status != domain.OfferLive && o.Status != domain.OfferEnding {
			continue
		}
		switch {
		case best == nil:
			best = o
		case o.Status == domain.OfferLive && best.Status == domain.OfferEnding:
			best = o
		case o.Status == best.Status && o.UpdatedAt.After(best.UpdatedAt):
			best = o
		}
	}
	return best
}

// handleValidate marks a claim redeemed. Responses mirror the prototype's
// validator states: valid / already_redeemed / wrong_vendor / unknown, plus
// expired (the coupon's window ended) and outside_window (the deal isn't
// running now, for example a 2-5 PM deal shown at 6).
func (s *Server) handleValidate(w http.ResponseWriter, r *http.Request) {
	v, ok := s.requireApprovedVendor(w, r)
	if !ok {
		return
	}
	var req struct {
		Code string `json:"code"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	code := strings.ToUpper(strings.TrimSpace(req.Code))
	if code == "" {
		writeErr(w, http.StatusBadRequest, "Enter the code to redeem.")
		return
	}
	// BOOK-XXXX vs SPOTTO-XXXX namespaces make the code type unambiguous â€”
	// no new scanner UI needed, see handleBookingCheckIn.
	if strings.HasPrefix(code, "BOOK-") {
		s.handleBookingCheckIn(w, r, v, code)
		return
	}
	if strings.HasPrefix(code, "QUEST-") {
		s.handleQuestValidate(w, r, v, code)
		return
	}
	// A traveller's personal loyalty card QR (loyalty.go).
	if strings.HasPrefix(code, loyaltyTokenPrefix) {
		s.validateLoyalty(w, r, v, code)
		return
	}

	s.validateCoupon(w, r, v, code)
}

func (s *Server) handleVendorRedemptions(w http.ResponseWriter, r *http.Request) {
	v, ok := s.requireVendor(w, r)
	if !ok {
		return
	}
	after := r.URL.Query().Get("after")
	claims, err := s.Store.RedemptionsByVendor(r.Context(), v.ID, &after)
	if err != nil {
		storeErr(w, err)
		return
	}
	if claims == nil {
		claims = []domain.Claim{}
	}
	writeJSON(w, http.StatusOK, claims)
}

func (s *Server) handleVendorNotifications(w http.ResponseWriter, r *http.Request) {
	v, ok := s.requireVendor(w, r)
	if !ok {
		return
	}
	notifs, err := s.Store.VendorNotifications(r.Context(), v.ID)
	if err != nil {
		storeErr(w, err)
		return
	}
	if notifs == nil {
		notifs = []domain.VendorNotification{}
	}
	for i := range notifs {
		if notifs[i].CreatedAt != nil {
			notifs[i].Time = vendorNotificationTime(*notifs[i].CreatedAt)
		}
	}
	writeJSON(w, http.StatusOK, notifs)
}

func (s *Server) handleVendorNotificationsRead(w http.ResponseWriter, r *http.Request) {
	v, ok := s.requireVendor(w, r)
	if !ok {
		return
	}
	if err := s.Store.MarkVendorNotificationsRead(r.Context(), v.ID); err != nil {
		writeInternalErr(w, err, "mark vendor notifications read vendor="+v.ID)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

// teamMember is the safe subset of domain.User exposed on the team list â€”
// never the full record (password hash, TOTP fields).
type teamMember struct {
	ID        string    `json:"id"`
	Name      string    `json:"name"`
	Email     string    `json:"email"`
	Role      string    `json:"vendorRole"`
	CreatedAt time.Time `json:"createdAt"`
}

type teamInvite struct {
	ID        string    `json:"id"`
	Code      string    `json:"code"`
	Email     string    `json:"email,omitempty"`
	Role      string    `json:"role"`
	CreatedAt time.Time `json:"createdAt"`
	ExpiresAt time.Time `json:"expiresAt"`
}

// handleVendorTeam lists current members (owner + staff) and still-pending
// invites â€” viewable by anyone on the team, not just the owner.
func (s *Server) handleVendorTeam(w http.ResponseWriter, r *http.Request) {
	v, ok := s.requireVendor(w, r)
	if !ok {
		return
	}
	users, err := s.Store.VendorTeamMembers(r.Context(), v.ID)
	if err != nil {
		writeInternalErr(w, err, "load vendor team vendor="+v.ID)
		return
	}
	members := make([]teamMember, 0, len(users))
	for _, u := range users {
		members = append(members, teamMember{ID: u.ID, Name: u.Name, Email: u.Email, Role: u.VendorRole, CreatedAt: u.CreatedAt})
	}
	invites, err := s.Store.VendorInvites(r.Context(), v.ID)
	if err != nil {
		writeInternalErr(w, err, "load vendor invites vendor="+v.ID)
		return
	}
	// Only the owner sees invite codes: a code is all it takes to join, so a
	// staff member reading a manager invite could promote themselves.
	c := auth.FromContext(r.Context())
	isOwner := c.VendorRole != domain.VendorRoleStaff && c.VendorRole != domain.VendorRoleManager
	pending := make([]teamInvite, 0, len(invites))
	for _, inv := range invites {
		code := inv.Code
		if !isOwner {
			code = ""
		}
		pending = append(pending, teamInvite{ID: inv.ID, Code: code, Email: inv.Email, Role: inv.Role, CreatedAt: inv.CreatedAt, ExpiresAt: inv.ExpiresAt})
	}
	writeJSON(w, http.StatusOK, map[string]any{"members": members, "invites": pending})
}

// inviteCodeAlphabet avoids visually-ambiguous characters (no 0/O/1/I),
// matching newClaimCode's convention for codes a human might retype.
const inviteCodeAlphabet = "ABCDEFGHJKLMNPQRSTUVWXYZ23456789"

func newInviteCode() string {
	b := make([]byte, 8)
	rand.Read(b)
	out := make([]byte, 8)
	for i, v := range b {
		out[i] = inviteCodeAlphabet[int(v)%len(inviteCodeAlphabet)]
	}
	return string(out)
}

// handleCreateVendorInvite generates a 7-day invite code for a new staff
// or manager member to join this vendor account. Owner-only (see
// server.go's RequireVendorOwner). If an email is given and the mailer is
// configured, the invite link is emailed to it â€” but the code/link is
// always returned to the caller too, so the invite still works as a
// copy-link if email isn't configured or delivery fails.
func (s *Server) handleCreateVendorInvite(w http.ResponseWriter, r *http.Request) {
	c := auth.FromContext(r.Context())
	v, ok := s.requireVendor(w, r)
	if !ok {
		return
	}
	var req struct {
		Email string `json:"email"`
		Role  string `json:"role"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	role := strings.TrimSpace(req.Role)
	if role == "" {
		role = domain.VendorRoleStaff
	}
	if role != domain.VendorRoleStaff && role != domain.VendorRoleManager {
		writeErr(w, http.StatusBadRequest, "Choose staff or manager as the role.")
		return
	}
	inv := domain.VendorInvite{
		ID:        newID("inv"),
		VendorID:  v.ID,
		Code:      newInviteCode(),
		Email:     strings.TrimSpace(req.Email),
		Role:      role,
		CreatedBy: c.Subject,
		CreatedAt: time.Now(),
		ExpiresAt: time.Now().Add(7 * 24 * time.Hour),
	}
	ent := s.resolveVendorEntitlements(r.Context(), v)
	if err := s.Store.CreateVendorInviteWithinSeats(r.Context(), inv, ent.TeamSeats); err != nil {
		if errors.Is(err, postgres.ErrSeatLimit) {
			writeErr(w, http.StatusPaymentRequired, fmt.Sprintf(
				"Your plan includes %d team seat%s and they're all taken (pending invites count). Remove someone, cancel an invite or upgrade your plan.",
				ent.TeamSeats, plural(ent.TeamSeats)))
			return
		}
		writeInternalErr(w, err, "create team invite vendor="+v.ID)
		return
	}
	if inv.Email != "" {
		link := s.VendorAppURL + "/join/" + inv.Code
		email, subject, body := inv.Email, "You've been invited to join "+v.Name+" on " + brand.Name, inviteEmailHTML(v.Name, role, inv.Code, link)
		_ = s.queueEmail(r.Context(), outEmail{Key: emailTeamInvite, To: email, Subject: subject, HTML: body})
	}
	writeJSON(w, http.StatusCreated, teamInvite{ID: inv.ID, Code: inv.Code, Email: inv.Email, Role: inv.Role, CreatedAt: inv.CreatedAt, ExpiresAt: inv.ExpiresAt})
}

// plural is "s" unless n is 1.
func plural(n int) string {
	if n == 1 {
		return ""
	}
	return "s"
}

// handleRemoveVendorTeamMember detaches a staff or manager member from
// the vendor account. Owner-only; RemoveVendorTeamMember itself also
// refuses to touch the owner's own row, so an owner account can't be
// removed this way.
func (s *Server) handleRemoveVendorTeamMember(w http.ResponseWriter, r *http.Request) {
	v, ok := s.requireVendor(w, r)
	if !ok {
		return
	}
	userID := chi.URLParam(r, "userId")
	if err := s.Store.RemoveVendorTeamMember(r.Context(), v.ID, userID); err != nil {
		storeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"removed": true})
}

// handleRevokeVendorInvite cancels a still-pending invite. Owner-only.
func (s *Server) handleRevokeVendorInvite(w http.ResponseWriter, r *http.Request) {
	v, ok := s.requireVendor(w, r)
	if !ok {
		return
	}
	id := chi.URLParam(r, "id")
	if err := s.Store.RevokeVendorInvite(r.Context(), id, v.ID); err != nil {
		storeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"revoked": true})
}

func (s *Server) handleGetSponsorship(w http.ResponseWriter, r *http.Request) {
	v, ok := s.requireVendor(w, r)
	if !ok {
		return
	}
	spons, err := s.Store.GetVendorSponsorship(r.Context(), v.ID)
	if errors.Is(err, postgres.ErrNotFound) {
		writeJSON(w, http.StatusOK, domain.VendorSponsorship{
			VendorID: v.ID,
			IsActive: false,
			Status:   "none",
		})
		return
	}
	if err != nil {
		storeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, spons)
}

func (s *Server) handleListSponsorships(w http.ResponseWriter, r *http.Request) {
	v, ok := s.requireVendor(w, r)
	if !ok {
		return
	}
	spons, err := s.Store.ListVendorSponsorships(r.Context(), v.ID)
	if err != nil {
		storeErr(w, err)
		return
	}
	if spons == nil {
		spons = []domain.VendorSponsorship{}
	}
	writeJSON(w, http.StatusOK, spons)
}

func (s *Server) handleCreateSponsorship(w http.ResponseWriter, r *http.Request) {
	v, ok := s.requireVendor(w, r)
	if !ok {
		return
	}
	var req struct {
		Title             string `json:"title"`
		RewardDescription string `json:"rewardDescription"`
		RewardLimit       int    `json:"rewardLimit"`
		IsActive          *bool  `json:"isActive"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	if strings.TrimSpace(req.RewardDescription) == "" {
		writeErr(w, http.StatusBadRequest, "Describe the reward first.")
		return
	}
	isActive := true
	if req.IsActive != nil {
		isActive = *req.IsActive
	}
	spons := domain.VendorSponsorship{
		ID:                newID("spon"),
		VendorID:          v.ID,
		Title:             strings.TrimSpace(req.Title),
		RewardDescription: strings.TrimSpace(req.RewardDescription),
		RewardLimit:       req.RewardLimit,
		IsActive:          isActive,
		Status:            "pending",
	}
	if err := s.Store.CreateVendorSponsorship(r.Context(), spons); err != nil {
		storeErr(w, err)
		return
	}
	if created, err := s.Store.GetVendorSponsorship(r.Context(), spons.ID); err == nil {
		spons = created
	} else {
		logLookupErr("sponsorship: reload created reward (id="+spons.ID+")", err)
	}
	writeJSON(w, http.StatusCreated, spons)
}

func (s *Server) handleUpdateSponsorship(w http.ResponseWriter, r *http.Request) {
	v, ok := s.requireVendor(w, r)
	if !ok {
		return
	}
	id := chi.URLParam(r, "id")
	if id == "" {
		writeErr(w, http.StatusBadRequest, "Choose which reward this is about.")
		return
	}
	var req struct {
		Title             string `json:"title"`
		RewardDescription string `json:"rewardDescription"`
		RewardLimit       int    `json:"rewardLimit"`
		IsActive          bool   `json:"isActive"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	if strings.TrimSpace(req.RewardDescription) == "" {
		writeErr(w, http.StatusBadRequest, "Describe the reward first.")
		return
	}
	spons := domain.VendorSponsorship{
		ID:                id,
		VendorID:          v.ID,
		Title:             strings.TrimSpace(req.Title),
		RewardDescription: strings.TrimSpace(req.RewardDescription),
		RewardLimit:       req.RewardLimit,
		IsActive:          req.IsActive,
	}
	if err := s.Store.UpdateVendorSponsorship(r.Context(), spons); err != nil {
		storeErr(w, err)
		return
	}
	if updated, err := s.Store.GetVendorSponsorship(r.Context(), id); err == nil {
		spons = updated
	} else {
		logLookupErr("sponsorship: reload updated reward (id="+id+")", err)
	}
	writeJSON(w, http.StatusOK, spons)
}

func (s *Server) handleDeleteSponsorship(w http.ResponseWriter, r *http.Request) {
	v, ok := s.requireVendor(w, r)
	if !ok {
		return
	}
	id := chi.URLParam(r, "id")
	if id == "" {
		writeErr(w, http.StatusBadRequest, "Choose which reward this is about.")
		return
	}
	if err := s.Store.DeleteVendorSponsorship(r.Context(), id, v.ID); err != nil {
		if strings.Contains(err.Error(), "scheduled") {
			writeErr(w, http.StatusBadRequest, err.Error())
			return
		}
		storeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "deleted"})
}

func (s *Server) handlePutSponsorship(w http.ResponseWriter, r *http.Request) {
	v, ok := s.requireVendor(w, r)
	if !ok {
		return
	}
	var req struct {
		ID                string `json:"id,omitempty"`
		Title             string `json:"title,omitempty"`
		RewardDescription string `json:"rewardDescription"`
		RewardLimit       int    `json:"rewardLimit"`
		IsActive          bool   `json:"isActive"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	if strings.TrimSpace(req.RewardDescription) == "" {
		writeErr(w, http.StatusBadRequest, "Describe the reward first.")
		return
	}
	spons := domain.VendorSponsorship{
		ID:                req.ID,
		VendorID:          v.ID,
		Title:             strings.TrimSpace(req.Title),
		RewardDescription: strings.TrimSpace(req.RewardDescription),
		RewardLimit:       req.RewardLimit,
		IsActive:          req.IsActive,
	}
	if err := s.Store.UpsertVendorSponsorship(r.Context(), &spons); err != nil {
		storeErr(w, err)
		return
	}
	if updated, err := s.Store.GetVendorSponsorship(r.Context(), spons.ID); err == nil {
		spons = updated
	} else {
		logLookupErr("sponsorship: reload saved reward (id="+spons.ID+")", err)
	}
	writeJSON(w, http.StatusOK, spons)
}

func (s *Server) handleVendorQuestSchedules(w http.ResponseWriter, r *http.Request) {
	v, ok := s.requireVendor(w, r)
	if !ok {
		return
	}
	scheds, err := s.Store.ListVendorQuestSchedules(r.Context(), v.ID)
	if err != nil {
		storeErr(w, err)
		return
	}
	if scheds == nil {
		scheds = []domain.QuestSchedule{}
	}
	writeJSON(w, http.StatusOK, scheds)
}

func (s *Server) handleQuestValidate(w http.ResponseWriter, r *http.Request, v domain.Vendor, code string) {
	travellerID := strings.TrimPrefix(code, "QUEST-")
	if travellerID == "" {
		writeJSON(w, http.StatusOK, map[string]any{"result": "unknown"})
		return
	}
	
	// Today's quest for this traveller, as the server records it (this also
	// saves the completion if it hadn't been yet).
	quest, schedule, err := s.questStatus(r.Context(), travellerID)
	if err != nil {
		log.Printf("quest validate: load quest status failed, answering unknown (vendor_id=%s user_id=%s): %v", v.ID, travellerID, err)
		writeJSON(w, http.StatusOK, map[string]any{"result": "unknown"})
		return
	}
	dateStr := quest.Date

	// Check if this vendor is scheduled for today
	if schedule == nil || schedule.VendorID != v.ID {
		writeJSON(w, http.StatusOK, map[string]any{"result": "unknown"})
		return
	}

	// Check if vendor has an active sponsorship
	var spons domain.VendorSponsorship
	if schedule.SponsorshipID != "" {
		spons, err = s.Store.GetVendorSponsorship(r.Context(), schedule.SponsorshipID)
	}
	if schedule.SponsorshipID == "" || err != nil || !spons.IsActive || spons.Status != "approved" {
		spons, err = s.Store.GetVendorSponsorship(r.Context(), v.ID)
	}
	if err != nil || !spons.IsActive || spons.Status != "approved" {
		writeJSON(w, http.StatusOK, map[string]any{"result": "unknown"})
		return
	}
	
	if !quest.IsComplete {
		writeJSON(w, http.StatusOK, map[string]any{"result": "unknown"}) // Progress not complete
		return
	}
	claim := domain.QuestClaim{
		ID:          newID("qcl"),
		TravellerID: travellerID,
		VendorID:    v.ID,
		Date:        dateStr,
	}
	
	err = s.Store.CreateQuestClaim(r.Context(), claim)
	if err != nil {
		// If duplicate claim
		if postgres.IsUniqueViolation(err) || strings.Contains(err.Error(), "duplicate key value violates unique constraint") ||
		   strings.Contains(err.Error(), "quest_claims_traveller_id_date_key") {
			writeJSON(w, http.StatusOK, map[string]any{
				"result": "already_redeemed",
			})
			return
		}
		storeErr(w, err)
		return
	}

	travellerName := "Guest"
	if u, err := s.Store.UserByID(r.Context(), travellerID); err == nil && strings.TrimSpace(u.Name) != "" {
		travellerName = u.Name
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"result": "valid",
		"claim": map[string]any{
			"travellerName": travellerName,
			"offerLabel":    spons.RewardDescription,
			"code":          code,
		},
	})
}

// handleVendorQuestCompletions lists who finished this vendor's sponsored
// quests in the last ?days= (default 30, max 90). Names only — vendors don't
// get travellers' contact details.
func (s *Server) handleVendorQuestCompletions(w http.ResponseWriter, r *http.Request) {
	v, ok := s.requireVendor(w, r)
	if !ok {
		return
	}
	days := 30
	if n, err := strconv.Atoi(r.URL.Query().Get("days")); err == nil && n > 0 && n <= 90 {
		days = n
	}
	since := time.Now().UTC().AddDate(0, 0, -(days - 1)).Format("2006-01-02")
	list, err := s.Store.ListQuestCompletions(r.Context(), domain.QuestCompletionFilter{
		VendorID: v.ID, Since: since, Limit: 200,
	})
	if err != nil {
		writeInternalErr(w, err, "vendor quest completions vendor="+v.ID)
		return
	}
	for i := range list {
		list[i].TravellerEmail = ""
		if strings.TrimSpace(list[i].TravellerName) == "" {
			list[i].TravellerName = "Guest"
		}
	}
	writeJSON(w, http.StatusOK, list)
}
