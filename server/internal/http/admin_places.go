package httpapi

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"strconv"
	"strings"

	"github.com/go-chi/chi/v5"

	"github.com/spotto/server/internal/domain"
	"github.com/spotto/server/internal/geo"
	"github.com/spotto/server/internal/store/postgres"
)

// Admin spot management (Spots page): list every place including hidden
// and merged ones, add a curated place, edit one, hide or show it, and
// merge a duplicate into the place that stays.
//
// A place linked to a business (vendor_id) takes its name, category,
// location, blurb and contact details from that business: syncVendorPlace
// rewrites them on every vendor save. So an edit to such a place is made
// on the vendor and then synced, and stays in place when the business
// edits something else later. A curated place (no vendor) is edited in
// its own data.

const (
	maxPlaceNameLen  = 120
	maxPlaceBlurbLen = 600
	maxPlaceTags     = 12
)

// placeEditRequest is the body of create and edit; nil fields are left as
// they are on edit.
type placeEditRequest struct {
	Name       *string   `json:"name"`
	CategoryID *string   `json:"categoryId"`
	Lat        *float64  `json:"lat"`
	Lng        *float64  `json:"lng"`
	Blurb      *string   `json:"blurb"`
	Address    *string   `json:"address"`
	Town       *string   `json:"town"`
	Phone      *string   `json:"phone"`
	Website    *string   `json:"website"`
	Tags       *[]string `json:"tags"`
	// Visit replaces the visit details (an empty object clears them).
	Visit  *domain.PlaceVisit `json:"visit"`
	Reason string             `json:"reason"`
}

// validate trims the request and returns a message for the first problem.
func (req *placeEditRequest) validate(creating bool) string {
	trim := func(p *string) {
		if p != nil {
			*p = strings.TrimSpace(*p)
		}
	}
	trim(req.Name)
	trim(req.CategoryID)
	trim(req.Blurb)
	trim(req.Address)
	trim(req.Town)
	trim(req.Phone)
	trim(req.Website)
	if creating {
		if req.Name == nil || *req.Name == "" {
			return "Give the spot a name."
		}
		if req.Lat == nil || req.Lng == nil {
			return "Set the spot's location (latitude and longitude)."
		}
		if req.CategoryID == nil || *req.CategoryID == "" {
			return "Pick a category."
		}
	}
	if req.Name != nil && (*req.Name == "" || len([]rune(*req.Name)) > maxPlaceNameLen) {
		return "The name must be 1 to 120 characters."
	}
	if req.CategoryID != nil && !domain.ValidCategoryID(*req.CategoryID) {
		return "Unknown category."
	}
	if (req.Lat == nil) != (req.Lng == nil) {
		return "Send latitude and longitude together."
	}
	if req.Lat != nil {
		if math.IsNaN(*req.Lat) || math.IsNaN(*req.Lng) || *req.Lat < -90 || *req.Lat > 90 || *req.Lng < -180 || *req.Lng > 180 || (*req.Lat == 0 && *req.Lng == 0) {
			return "That location isn't valid."
		}
	}
	if req.Blurb != nil && len([]rune(*req.Blurb)) > maxPlaceBlurbLen {
		return "The description must be 600 characters or fewer."
	}
	if req.Website != nil && *req.Website != "" && !strings.HasPrefix(*req.Website, "https://") && !strings.HasPrefix(*req.Website, "http://") {
		return "The website must start with https://."
	}
	if req.Tags != nil {
		clean := []string{}
		seen := map[string]bool{}
		for _, t := range *req.Tags {
			t = strings.ToLower(strings.TrimSpace(t))
			if t == "" || seen[t] {
				continue
			}
			if len([]rune(t)) > 40 {
				return "Each tag must be 40 characters or fewer."
			}
			seen[t] = true
			clean = append(clean, t)
		}
		if len(clean) > maxPlaceTags {
			return "Use 12 tags or fewer."
		}
		*req.Tags = clean
	}
	if req.Visit != nil {
		v, err := req.Visit.Clean()
		if err != nil {
			return "Visit details: " + strings.TrimSuffix(err.Error(), ".") + "."
		}
		*req.Visit = v
	}
	return ""
}

// changedFields names the fields a request sets, for the audit log.
func (req *placeEditRequest) changedFields() []string {
	out := []string{}
	add := func(set bool, name string) {
		if set {
			out = append(out, name)
		}
	}
	add(req.Name != nil, "name")
	add(req.CategoryID != nil, "category")
	add(req.Lat != nil, "location")
	add(req.Blurb != nil, "blurb")
	add(req.Address != nil, "address")
	add(req.Town != nil, "town")
	add(req.Phone != nil, "phone")
	add(req.Website != nil, "website")
	add(req.Tags != nil, "tags")
	add(req.Visit != nil, "visit")
	return out
}

func (s *Server) handleAdminPlaces(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	status := q.Get("status")
	switch status {
	case "", "visible", "hidden", "merged":
	default:
		writeErr(w, http.StatusBadRequest, "The status must be visible, hidden or merged.")
		return
	}
	limit, _ := strconv.Atoi(q.Get("limit"))
	offset, _ := strconv.Atoi(q.Get("offset"))
	places, total, err := s.Store.AdminPlaces(r.Context(), postgres.AdminPlaceFilter{
		Query: strings.TrimSpace(q.Get("q")), Status: status, Limit: limit, Offset: offset,
	})
	if err != nil {
		storeErr(w, fmt.Errorf("admin places list: %w", err))
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"places": places, "total": total})
}

func (s *Server) handleAdminPlace(w http.ResponseWriter, r *http.Request) {
	p, err := s.Store.AdminPlaceByID(r.Context(), chi.URLParam(r, "id"))
	if err != nil {
		storeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, p)
}

// handleAdminCreatePlace adds a curated place (no business behind it).
func (s *Server) handleAdminCreatePlace(w http.ResponseWriter, r *http.Request) {
	var req placeEditRequest
	if !readJSON(w, r, &req) {
		return
	}
	if msg := req.validate(true); msg != "" {
		writeErr(w, http.StatusBadRequest, msg)
		return
	}
	data := map[string]any{
		"lat": *req.Lat, "lng": *req.Lng,
		"source": "admin",
		"tags":   []string{},
		"contact": map[string]any{
			"phone": "", "website": "", "instagram": "", "facebook": "",
		},
	}
	applyCuratedPlaceEdit(data, &req)
	if req.Visit != nil && !req.Visit.IsZero() {
		data[domain.PlaceVisitDataKey] = req.Visit
	}
	raw, err := json.Marshal(data)
	if err != nil {
		writeInternalErr(w, fmt.Errorf("encode new place data: %w", err), "admin create place")
		return
	}
	p := domain.Place{ID: newID("plc"), Name: *req.Name, Data: raw}
	if err := s.Store.UpsertPlace(r.Context(), p); err != nil {
		storeErr(w, fmt.Errorf("admin create place=%s: %w", p.ID, err))
		return
	}
	s.invalidatePlaces(r.Context())
	s.logAdminAction(r.Context(), "place.create", "place", p.ID, map[string]any{"name": p.Name, "categoryId": *req.CategoryID})
	out, err := s.Store.AdminPlaceByID(r.Context(), p.ID)
	if err != nil {
		storeErr(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, out)
}

// applyCuratedPlaceEdit writes the request's fields into a curated place's
// data, keeping region and pin colour in step with location and category.
func applyCuratedPlaceEdit(data map[string]any, req *placeEditRequest) {
	if req.CategoryID != nil {
		data["categoryId"] = *req.CategoryID
		data["type"] = categoryLabel(*req.CategoryID)
		if c, ok := domain.CategoryByID(*req.CategoryID); ok {
			data["color"] = domain.PinColorForSegment(c.Segment)
		}
	}
	if req.Lat != nil {
		data["lat"], data["lng"] = *req.Lat, *req.Lng
		region := geo.NearestRegion(*req.Lat, *req.Lng)
		data["region"], data["regionId"] = region.Name, region.ID
	}
	if req.Blurb != nil {
		data["blurb"] = *req.Blurb
	}
	if req.Address != nil {
		data["address"] = *req.Address
	}
	if req.Town != nil {
		data["town"] = *req.Town
	}
	if req.Tags != nil {
		data["tags"] = *req.Tags
	}
	if req.Phone != nil || req.Website != nil {
		contact, _ := data["contact"].(map[string]any)
		if contact == nil {
			contact = map[string]any{}
		}
		if req.Phone != nil {
			contact["phone"] = *req.Phone
		}
		if req.Website != nil {
			contact["website"] = *req.Website
		}
		data["contact"] = contact
	}
}

// handleAdminEditPlace edits a place; see the file comment for how a
// business's place differs from a curated one.
func (s *Server) handleAdminEditPlace(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	id := chi.URLParam(r, "id")
	var req placeEditRequest
	if !readJSON(w, r, &req) {
		return
	}
	if msg := req.validate(false); msg != "" {
		writeErr(w, http.StatusBadRequest, msg)
		return
	}
	changed := req.changedFields()
	if len(changed) == 0 {
		writeErr(w, http.StatusBadRequest, "Nothing to change.")
		return
	}
	p, err := s.Store.AdminPlaceByID(ctx, id)
	if err != nil {
		storeErr(w, err)
		return
	}
	if p.MergedInto != nil {
		writeErr(w, http.StatusConflict, "This spot was merged into another one. Edit that spot instead.")
		return
	}

	// Visit details are the place's own (a business never sets them), so
	// they're saved on the place whoever it belongs to.
	onlyVisit := req.Visit != nil && len(changed) == 1
	switch {
	case onlyVisit:
		// Nothing else to change.
	case p.VendorID == nil:
		data := map[string]any{}
		if len(p.Data) > 0 {
			// Saving over data we couldn't read would wipe it.
			if err := json.Unmarshal(p.Data, &data); err != nil {
				writeInternalErr(w, fmt.Errorf("read stored data of place=%s: %w", id, err), "admin edit place")
				return
			}
		}
		applyCuratedPlaceEdit(data, &req)
		if err := s.Store.PatchPlaceData(ctx, id, req.Name, data); err != nil {
			storeErr(w, fmt.Errorf("admin edit place=%s: %w", id, err))
			return
		}
	default:
		if req.Tags != nil {
			writeErr(w, http.StatusBadRequest, "This spot's tags come from the business's amenities. Edit them on the business instead.")
			return
		}
		if err := s.editVendorPlace(r, *p.VendorID, id, &req); err != nil {
			storeErr(w, fmt.Errorf("admin edit vendor place=%s vendor=%s: %w", id, *p.VendorID, err))
			return
		}
	}
	if req.Visit != nil {
		if err := s.Store.SetPlaceVisit(ctx, id, *req.Visit); err != nil {
			storeErr(w, fmt.Errorf("admin edit place=%s visit: %w", id, err))
			return
		}
	}

	s.invalidatePlaces(ctx)
	meta := map[string]any{"changed": changed, "linkedBusiness": p.VendorID != nil}
	if reason := strings.TrimSpace(req.Reason); reason != "" {
		meta["reason"] = reason
	}
	s.logAdminAction(ctx, "place.edit", "place", id, meta)
	out, err := s.Store.AdminPlaceByID(ctx, id)
	if err != nil {
		storeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

// editVendorPlace applies an edit to the business behind a place, syncs
// the place from it, then sets the place-only fields (address, region).
func (s *Server) editVendorPlace(r *http.Request, vendorID, placeID string, req *placeEditRequest) error {
	ctx := r.Context()
	v, err := s.Store.VendorByID(ctx, vendorID)
	if err != nil {
		return fmt.Errorf("load vendor: %w", err)
	}
	if req.Name != nil {
		v.Name = *req.Name
	}
	if req.CategoryID != nil {
		v.Category = *req.CategoryID
	}
	if req.Lat != nil {
		v.Lat, v.Lng = *req.Lat, *req.Lng
	}
	if req.Town != nil {
		v.Town = *req.Town
	}
	if req.Blurb != nil || req.Phone != nil || req.Website != nil {
		profile := map[string]any{}
		if len(v.Profile) > 0 {
			// Saving over a profile we couldn't read would wipe it.
			if err := json.Unmarshal(v.Profile, &profile); err != nil {
				return fmt.Errorf("read vendor profile: %w", err)
			}
		}
		if profile == nil {
			profile = map[string]any{}
		}
		if req.Blurb != nil {
			profile["blurb"] = *req.Blurb
		}
		if req.Phone != nil || req.Website != nil {
			contact, _ := profile["contact"].(map[string]any)
			if contact == nil {
				contact = map[string]any{}
			}
			if req.Phone != nil {
				contact["phone"] = *req.Phone
			}
			if req.Website != nil {
				contact["website"] = *req.Website
			}
			profile["contact"] = contact
		}
		raw, err := json.Marshal(profile)
		if err != nil {
			return fmt.Errorf("encode vendor profile: %w", err)
		}
		v.Profile = raw
	}
	if err := s.Store.UpsertVendor(ctx, v); err != nil {
		return fmt.Errorf("save vendor: %w", err)
	}
	if err := s.syncVendorPlace(ctx, v); err != nil {
		return fmt.Errorf("sync vendor place: %w", err)
	}
	patch := map[string]any{}
	if req.Address != nil {
		patch["address"] = *req.Address
	}
	if req.Town != nil {
		patch["town"] = *req.Town
	}
	if req.Lat != nil {
		region := geo.NearestRegion(*req.Lat, *req.Lng)
		patch["region"], patch["regionId"] = region.Name, region.ID
	}
	return s.Store.PatchPlaceData(ctx, placeID, nil, patch)
}

// handleAdminSetPlaceHidden hides a spot from travellers ({reason}
// required) or shows it again. Nothing is deleted.
func (s *Server) handleAdminSetPlaceHidden(hidden bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ctx := r.Context()
		id := chi.URLParam(r, "id")
		var req struct {
			Reason string `json:"reason"`
		}
		if !readJSON(w, r, &req) {
			return
		}
		reason := strings.TrimSpace(req.Reason)
		if hidden && reason == "" {
			writeErr(w, http.StatusBadRequest, "Add a reason. It's saved in the audit log.")
			return
		}
		if err := s.Store.SetPlaceHidden(ctx, id, hidden, reason); err != nil {
			storeErr(w, err)
			return
		}
		s.invalidatePlaces(ctx)
		action := "place.show"
		if hidden {
			action = "place.hide"
		}
		s.logAdminAction(ctx, action, "place", id, map[string]any{"reason": reason})
		out, err := s.Store.AdminPlaceByID(ctx, id)
		if err != nil {
			storeErr(w, err)
			return
		}
		writeJSON(w, http.StatusOK, out)
	}
}

// handleAdminMergePlace merges the spot in the URL (a duplicate) into
// {intoId}: its reviews, photos, check-ins, saves and events move over and
// it disappears from the app. Old links to it open the surviving spot.
// A spot that belongs to a business with a real owner can't be merged
// away; the business has to be dealt with first.
func (s *Server) handleAdminMergePlace(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	fromID := chi.URLParam(r, "id")
	var req struct {
		IntoID string `json:"intoId"`
		Reason string `json:"reason"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	req.IntoID, req.Reason = strings.TrimSpace(req.IntoID), strings.TrimSpace(req.Reason)
	if req.IntoID == "" {
		writeErr(w, http.StatusBadRequest, "Pick the spot to keep.")
		return
	}
	if req.Reason == "" {
		writeErr(w, http.StatusBadRequest, "Add a reason. It's saved in the audit log.")
		return
	}
	from, err := s.Store.AdminPlaceByID(ctx, fromID)
	if err != nil {
		storeErr(w, err)
		return
	}
	if from.VendorID != nil {
		owned, err := s.Store.PlaceHasBusinessOwner(ctx, *from.VendorID)
		if err != nil {
			storeErr(w, err)
			return
		}
		if owned {
			writeErr(w, http.StatusConflict, "This spot belongs to a business with its own account, so it can't be merged away. Merge the other spot into this one instead, or deal with the business first.")
			return
		}
	}
	res, err := s.Store.MergePlaces(ctx, fromID, req.IntoID)
	if errors.Is(err, postgres.ErrMergeInvalid) {
		writeErr(w, http.StatusBadRequest, "Those two spots can't be merged. A spot can't be merged into itself or into a spot that was already merged.")
		return
	}
	if err != nil {
		storeErr(w, fmt.Errorf("admin merge place %s into %s: %w", fromID, req.IntoID, err))
		return
	}
	s.invalidatePlaces(ctx)
	s.logAdminAction(ctx, "place.merge", "place", fromID, map[string]any{
		"intoId": req.IntoID, "reason": req.Reason, "moved": res,
	})
	writeJSON(w, http.StatusOK, map[string]any{"mergedInto": req.IntoID, "moved": res})
}
