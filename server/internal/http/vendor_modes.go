package httpapi

// Vendor modes (Matching & Onboarding Spec, section 6, V3–V10): a vendor
// describes each part of their day (a café in the morning, a bar at night)
// with its own hours, occasions, company, vibe, facts and spend, plus the
// place-level facts that hold all day. Vendors edit their own; staff can
// view and edit any vendor's from the admin vendor page. The app gets the
// complete modes on the place detail payload.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/spotto/server/internal/domain"
	"github.com/spotto/server/internal/store/postgres"
	"github.com/spotto/server/internal/vendormodes"
)

// vendorModeView is a mode as the portals and the app see it.
type vendorModeView struct {
	domain.VendorMode
	Complete  bool     `json:"complete"`
	Missing   []string `json:"missing"`
	ActiveNow bool     `json:"activeNow"`
}

func viewMode(m domain.VendorMode, now time.Time) vendorModeView {
	miss := vendormodes.Missing(m)
	if miss == nil {
		miss = []string{}
	}
	return vendorModeView{VendorMode: m, Complete: len(miss) == 0, Missing: miss, ActiveNow: vendormodes.ModeActiveAt(m, now)}
}

// vendorModesPayload is GET /vendor/modes and GET /admin/vendors/{id}/modes.
type vendorModesPayload struct {
	Modes       []vendorModeView        `json:"modes"`
	PlaceFacts  domain.VendorPlaceFacts `json:"placeFacts"`
	SubmittedAt *time.Time              `json:"submittedAt"`
	// ChangedSinceSubmit is true when a mode was saved after the last
	// "Submit for review" (or modes exist and were never submitted).
	ChangedSinceSubmit bool     `json:"changedSinceSubmit"`
	Warnings           []string `json:"warnings"`
}

// placeFactsFromProfile reads the place-level facts the vendor profile
// JSON holds (see domain.VendorPlaceFacts).
func placeFactsFromProfile(profile json.RawMessage) domain.VendorPlaceFacts {
	var f domain.VendorPlaceFacts
	_ = json.Unmarshal(orEmpty(profile), &f)
	clean, _ := vendormodes.NormalizePlaceFacts(f)
	return clean
}

// modeHours converts the profile's opening hours (keyed by full weekday
// name) to vendormodes.DayHours keyed "mon".."sun".
func modeHours(profile json.RawMessage) map[string]vendormodes.DayHours {
	var p vendorProfileDoc
	_ = json.Unmarshal(orEmpty(profile), &p)
	out := map[string]vendormodes.DayHours{}
	for full, h := range p.Hours {
		if len(full) < 3 {
			continue
		}
		if !h.Closed && (h.Open == "" || h.Close == "") {
			continue
		}
		out[strings.ToLower(full[:3])] = vendormodes.DayHours{Open: h.Open, Close: h.Close, Closed: h.Closed}
	}
	return out
}

func (s *Server) vendorModesPayload(ctx context.Context, v domain.Vendor) (vendorModesPayload, error) {
	modes, err := s.Store.VendorModes(ctx, v.ID)
	if err != nil {
		return vendorModesPayload{}, fmt.Errorf("load modes for vendor %s: %w", v.ID, err)
	}
	submitted, err := s.Store.VendorModesSubmittedAt(ctx, v.ID)
	if err != nil {
		return vendorModesPayload{}, fmt.Errorf("load modes submit time for vendor %s: %w", v.ID, err)
	}
	now := time.Now()
	hours := modeHours(v.Profile)
	out := vendorModesPayload{
		Modes:       make([]vendorModeView, 0, len(modes)),
		PlaceFacts:  placeFactsFromProfile(v.Profile),
		SubmittedAt: submitted,
		Warnings:    []string{},
	}
	for _, m := range modes {
		out.Modes = append(out.Modes, viewMode(m, now))
		out.Warnings = append(out.Warnings, vendormodes.HoursWarnings(m, hours)...)
		if submitted == nil || m.UpdatedAt.After(*submitted) {
			out.ChangedSinceSubmit = true
		}
	}
	return out, nil
}

// writeModeErr maps a validation error to 400 with its message, a stale
// reorder to 409, anything else to the usual store error.
func writeModeErr(w http.ResponseWriter, err error) {
	var ve *vendormodes.ValidationError
	if errors.As(err, &ve) {
		writeJSON(w, http.StatusBadRequest, ve)
		return
	}
	if errors.Is(err, postgres.ErrModeOrderMismatch) {
		writeErr(w, http.StatusConflict, "Your modes changed since you opened this page. Reload and try again.")
		return
	}
	storeErr(w, err)
}

// GET /vendor/modes
func (s *Server) handleVendorModes(w http.ResponseWriter, r *http.Request) {
	v, ok := s.requireVendor(w, r)
	if !ok {
		return
	}
	p, err := s.vendorModesPayload(r.Context(), v)
	if err != nil {
		storeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, p)
}

// requireModesWriter is the gate for mode and place-fact writes: the same
// as Business Profile writes (owner, or a manager with a profile grant;
// pending vendors may set up before approval).
func (s *Server) requireModesWriter(w http.ResponseWriter, r *http.Request) (domain.Vendor, bool) {
	v, ok := s.requireEditableVendor(w, r)
	if !ok {
		return v, false
	}
	if !s.requireBusinessProfileAccess(w, r, v) {
		return v, false
	}
	return v, true
}

func (s *Server) writeVendorModes(w http.ResponseWriter, r *http.Request, v domain.Vendor, status int) {
	p, err := s.vendorModesPayload(r.Context(), v)
	if err != nil {
		storeErr(w, err)
		return
	}
	writeJSON(w, status, p)
}

// POST /vendor/modes
func (s *Server) handleCreateVendorMode(w http.ResponseWriter, r *http.Request) {
	v, ok := s.requireModesWriter(w, r)
	if !ok {
		return
	}
	var in vendormodes.Input
	if !readJSON(w, r, &in) {
		return
	}
	m, err := vendormodes.Normalize(in)
	if err != nil {
		writeModeErr(w, err)
		return
	}
	m.ID, m.VendorID = newID("vmode"), v.ID
	if _, err := s.Store.SaveVendorMode(r.Context(), m); err != nil {
		writeModeErr(w, err)
		return
	}
	s.writeVendorModes(w, r, v, http.StatusCreated)
}

// PUT /vendor/modes/{id}
func (s *Server) handleUpdateVendorMode(w http.ResponseWriter, r *http.Request) {
	v, ok := s.requireModesWriter(w, r)
	if !ok {
		return
	}
	id := chi.URLParam(r, "id")
	if !s.vendorOwnsMode(w, r, v.ID, id) {
		return
	}
	var in vendormodes.Input
	if !readJSON(w, r, &in) {
		return
	}
	m, err := vendormodes.Normalize(in)
	if err != nil {
		writeModeErr(w, err)
		return
	}
	m.ID, m.VendorID = id, v.ID
	if _, err := s.Store.SaveVendorMode(r.Context(), m); err != nil {
		writeModeErr(w, err)
		return
	}
	s.writeVendorModes(w, r, v, http.StatusOK)
}

func (s *Server) vendorOwnsMode(w http.ResponseWriter, r *http.Request, vendorID, modeID string) bool {
	modes, err := s.Store.VendorModes(r.Context(), vendorID)
	if err != nil {
		storeErr(w, err)
		return false
	}
	for _, m := range modes {
		if m.ID == modeID {
			return true
		}
	}
	writeErr(w, http.StatusNotFound, "The requested item could not be found.")
	return false
}

// DELETE /vendor/modes/{id}
func (s *Server) handleDeleteVendorMode(w http.ResponseWriter, r *http.Request) {
	v, ok := s.requireModesWriter(w, r)
	if !ok {
		return
	}
	if err := s.Store.DeleteVendorMode(r.Context(), v.ID, chi.URLParam(r, "id")); err != nil {
		storeErr(w, err)
		return
	}
	s.writeVendorModes(w, r, v, http.StatusOK)
}

// PUT /vendor/modes/order {ids: [...]}
func (s *Server) handleReorderVendorModes(w http.ResponseWriter, r *http.Request) {
	v, ok := s.requireModesWriter(w, r)
	if !ok {
		return
	}
	var req struct {
		IDs []string `json:"ids"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	if _, err := s.Store.ReorderVendorModes(r.Context(), v.ID, req.IDs); err != nil {
		writeModeErr(w, err)
		return
	}
	s.writeVendorModes(w, r, v, http.StatusOK)
}

// PUT /vendor/place-facts: place-level facts, cuisines, dietary options
// and values (V6 place checklist, V7 cuisines and dietary).
func (s *Server) handlePutVendorPlaceFacts(w http.ResponseWriter, r *http.Request) {
	v, ok := s.requireModesWriter(w, r)
	if !ok {
		return
	}
	var in domain.VendorPlaceFacts
	if !readJSON(w, r, &in) {
		return
	}
	if !s.savePlaceFacts(w, r, &v, in) {
		return
	}
	s.writeVendorModes(w, r, v, http.StatusOK)
}

func (s *Server) savePlaceFacts(w http.ResponseWriter, r *http.Request, v *domain.Vendor, in domain.VendorPlaceFacts) bool {
	clean, err := vendormodes.NormalizePlaceFacts(in)
	if err != nil {
		writeModeErr(w, err)
		return false
	}
	profile, err := s.Store.UpdateVendorPlaceFacts(r.Context(), v.ID, clean)
	if err != nil {
		storeErr(w, err)
		return false
	}
	v.Profile = profile
	s.syncVendorPlaceBestEffort(r.Context(), *v)
	return true
}

// POST /vendor/modes/submit: V10 "Submit for review". Needs 1 to 3
// complete, non-overlapping modes. It records the time for the field team;
// the vendor's approval status is not changed, so a live place stays live.
func (s *Server) handleSubmitVendorModes(w http.ResponseWriter, r *http.Request) {
	v, ok := s.requireModesWriter(w, r)
	if !ok {
		return
	}
	modes, err := s.Store.VendorModes(r.Context(), v.ID)
	if err != nil {
		storeErr(w, err)
		return
	}
	if err := vendormodes.CheckSubmit(modes); err != nil {
		writeModeErr(w, err)
		return
	}
	if _, err := s.Store.MarkVendorModesSubmitted(r.Context(), v.ID); err != nil {
		storeErr(w, err)
		return
	}
	s.writeVendorModes(w, r, v, http.StatusOK)
}

// GET /admin/vendors/{id}/modes
func (s *Server) handleAdminVendorModes(w http.ResponseWriter, r *http.Request) {
	v, err := s.Store.VendorByID(r.Context(), chi.URLParam(r, "id"))
	if err != nil {
		storeErr(w, err)
		return
	}
	s.writeVendorModes(w, r, v, http.StatusOK)
}

// PUT /admin/vendors/{id}/modes: staff replace a vendor's modes (in the
// order given) and, when placeFacts is sent, the place-level facts. Modes
// keep their IDs when they send one the vendor already has.
func (s *Server) handleAdminPutVendorModes(w http.ResponseWriter, r *http.Request) {
	v, err := s.Store.VendorByID(r.Context(), chi.URLParam(r, "id"))
	if err != nil {
		storeErr(w, err)
		return
	}
	var req struct {
		Modes []struct {
			ID string `json:"id"`
			vendormodes.Input
		} `json:"modes"`
		PlaceFacts *domain.VendorPlaceFacts `json:"placeFacts"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	existing, err := s.Store.VendorModes(r.Context(), v.ID)
	if err != nil {
		storeErr(w, err)
		return
	}
	own := map[string]bool{}
	for _, e := range existing {
		own[e.ID] = true
	}
	modes := make([]domain.VendorMode, 0, len(req.Modes))
	used := map[string]bool{}
	for _, in := range req.Modes {
		m, err := vendormodes.Normalize(in.Input)
		if err != nil {
			writeModeErr(w, err)
			return
		}
		m.ID = in.ID
		if !own[m.ID] || used[m.ID] {
			m.ID = newID("vmode")
		}
		used[m.ID] = true
		m.VendorID = v.ID
		modes = append(modes, m)
	}
	if _, err := s.Store.ReplaceVendorModes(r.Context(), v.ID, modes); err != nil {
		writeModeErr(w, err)
		return
	}
	if req.PlaceFacts != nil && !s.savePlaceFacts(w, r, &v, *req.PlaceFacts) {
		return
	}
	s.logAdminAction(r.Context(), "vendor.modes_edit", "vendor", v.ID, map[string]any{
		"modes": len(modes), "placeFacts": req.PlaceFacts != nil,
	})
	s.writeVendorModes(w, r, v, http.StatusOK)
}

// placeModesJSON is the vendorModes list on the place detail payload:
// only complete modes (the ones matching can use), with activeNow in Sri
// Lanka time.
func (s *Server) placeModesJSON(ctx context.Context, vendorID string, now time.Time) ([]vendorModeView, error) {
	modes, err := s.Store.VendorModes(ctx, vendorID)
	if err != nil {
		return nil, fmt.Errorf("load modes for vendor %s: %w", vendorID, err)
	}
	out := []vendorModeView{}
	for _, m := range modes {
		if vendormodes.Complete(m) {
			out = append(out, viewMode(m, now))
		}
	}
	return out, nil
}
