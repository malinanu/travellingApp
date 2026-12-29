package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"sort"
	"strconv"

	"github.com/go-chi/chi/v5"

	"github.com/spotto/server/internal/auth"
	"github.com/spotto/server/internal/domain"
	"github.com/spotto/server/internal/store/postgres"
	"github.com/spotto/server/internal/verification"
)

// Field team check before go-live (spec section 6, V10). Staff visit or
// video-call the business, tick each fact the vendor claimed as verified
// or not, approve photos, and confirm spend per person against the menu.
// Going live still uses the normal approve action (vendorStatusHandler);
// this only records the check and whether it is complete.

// PermFieldVerify lets an admin record a field check (see
// MasterCommandCenterFeatures, "queue" feature).
const PermFieldVerify = "queue.verify_facts"

const fieldCheckNotesMax = 2000

// Fact and photo states on the admin screen.
const (
	checkVerified    = "verified"
	checkNotVerified = "not_verified"
	checkUnchecked   = "unchecked"
)

type fieldCheckFact struct {
	verification.Fact
	Status     string `json:"status"`
	VerifiedBy string `json:"verifiedBy,omitempty"`
	VerifiedAt string `json:"verifiedAt,omitempty"`
}

type fieldCheckPhoto struct {
	domain.Media
	Status    string `json:"status"` // approved | rejected | unchecked
	CheckedBy string `json:"checkedBy,omitempty"`
	CheckedAt string `json:"checkedAt,omitempty"`
}

type fieldCheckView struct {
	Check           domain.VendorFieldCheck `json:"check"`
	Facts           []fieldCheckFact        `json:"facts"`
	Photos          []fieldCheckPhoto       `json:"photos"`
	VendorSpend     map[string]any          `json:"vendorSpend"`
	Complete        bool                    `json:"complete"`
	Missing         []string                `json:"missing"`
	VerifiedFactIDs []string                `json:"verifiedFactIds"`
}

// isReviewablePhoto: the cover and gallery images travellers see.
func isReviewablePhoto(m domain.Media) bool {
	return m.Kind == "image" && (m.Role == "cover" || m.Role == "gallery")
}

// fieldCheckMissing lists what still has to be done before the check can
// be marked complete. Empty means ready.
func fieldCheckMissing(c domain.VendorFieldCheck, facts []fieldCheckFact, photos []fieldCheckPhoto) []string {
	missing := []string{}
	if c.Method == "" {
		missing = append(missing, "Pick how the check was done (visit or video call).")
	}
	open := 0
	for _, f := range facts {
		if f.Status == checkUnchecked {
			open++
		}
	}
	if open > 0 {
		missing = append(missing, countLabel(open, "fact", "facts")+" still to check.")
	}
	openPhotos, approved := 0, 0
	for _, p := range photos {
		switch p.Status {
		case checkUnchecked:
			openPhotos++
		case "approved":
			approved++
		}
	}
	if openPhotos > 0 {
		missing = append(missing, countLabel(openPhotos, "photo", "photos")+" still to review.")
	}
	if approved == 0 {
		missing = append(missing, "Approve at least one photo.")
	}
	if c.ConfirmedSpendLKR == nil {
		missing = append(missing, "Confirm spend per person against the menu.")
	}
	return missing
}

func countLabel(n int, one, many string) string {
	if n == 1 {
		return "1 " + one
	}
	return strconv.Itoa(n) + " " + many
}

func (s *Server) fieldCheckView(ctx context.Context, v domain.Vendor) (fieldCheckView, error) {
	check, err := s.Store.VendorFieldCheck(ctx, v.ID)
	if err != nil {
		return fieldCheckView{}, fmt.Errorf("field check view vendor=%s: load check: %w", v.ID, err)
	}
	factChecks, err := s.Store.VendorFactChecks(ctx, v.ID)
	if err != nil {
		return fieldCheckView{}, fmt.Errorf("field check view vendor=%s: load fact checks: %w", v.ID, err)
	}
	photoChecks, err := s.Store.VendorPhotoChecks(ctx, v.ID)
	if err != nil {
		return fieldCheckView{}, fmt.Errorf("field check view vendor=%s: load photo checks: %w", v.ID, err)
	}
	media, err := s.Store.MediaByOwner(ctx, "vendor", v.ID)
	if err != nil {
		return fieldCheckView{}, fmt.Errorf("field check view vendor=%s: load media: %w", v.ID, err)
	}

	decided := map[string]domain.VendorFactCheck{}
	var verifiedIDs []string
	for _, f := range factChecks {
		decided[f.FactID] = f
		if f.Verified {
			verifiedIDs = append(verifiedIDs, f.FactID)
		}
	}
	claimed := verification.ClaimedFacts(v.Profile)
	facts := make([]fieldCheckFact, 0, len(claimed))
	for _, f := range claimed {
		row := fieldCheckFact{Fact: f, Status: checkUnchecked}
		if d, ok := decided[f.ID]; ok {
			row.Status = checkNotVerified
			if d.Verified {
				row.Status = checkVerified
			}
			row.VerifiedBy = d.VerifiedBy
			row.VerifiedAt = d.VerifiedAt.UTC().Format("2006-01-02T15:04:05Z")
		}
		facts = append(facts, row)
	}

	photoDecided := map[string]domain.VendorPhotoCheck{}
	for _, p := range photoChecks {
		photoDecided[p.MediaID] = p
	}
	photos := []fieldCheckPhoto{}
	for _, m := range media {
		if !isReviewablePhoto(m) {
			continue
		}
		row := fieldCheckPhoto{Media: m, Status: checkUnchecked}
		if d, ok := photoDecided[m.ID]; ok {
			row.Status = "rejected"
			if d.Approved {
				row.Status = "approved"
			}
			row.CheckedBy = d.CheckedBy
			row.CheckedAt = d.CheckedAt.UTC().Format("2006-01-02T15:04:05Z")
		}
		photos = append(photos, row)
	}

	var spend struct {
		PriceRange     string `json:"priceRange"`
		SpendPerPerson *int   `json:"spendPerPerson"`
	}
	if err := json.Unmarshal(orEmpty(v.Profile), &spend); err != nil {
		log.Printf("field check view vendor=%s: read spend from profile (shown as empty): %v", v.ID, err)
	}
	vendorSpend := map[string]any{"priceRange": spend.PriceRange}
	if spend.SpendPerPerson != nil {
		vendorSpend["spendPerPerson"] = *spend.SpendPerPerson
	}

	missing := fieldCheckMissing(check, facts, photos)
	return fieldCheckView{
		Check:           check,
		Facts:           facts,
		Photos:          photos,
		VendorSpend:     vendorSpend,
		Complete:        check.CompletedAt != nil,
		Missing:         missing,
		VerifiedFactIDs: verification.VerifiedClaimed(claimed, verifiedIDs),
	}, nil
}

// handleAdminFieldCheck: GET /admin/vendors/{id}/field-verification.
func (s *Server) handleAdminFieldCheck(w http.ResponseWriter, r *http.Request) {
	v, err := s.Store.VendorByID(r.Context(), chi.URLParam(r, "id"))
	if err != nil {
		storeErr(w, err)
		return
	}
	view, err := s.fieldCheckView(r.Context(), v)
	if err != nil {
		storeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, view)
}

// fieldCheckActor names the staff member for verifiedBy fields: their
// email, else their user ID.
func (s *Server) fieldCheckActor(ctx context.Context) string {
	c := auth.FromContext(ctx)
	if c == nil {
		return ""
	}
	if u, err := s.Store.UserByID(ctx, c.Subject); err == nil && u.Email != "" {
		return u.Email
	}
	return c.Subject
}

// handleAdminUpdateFieldCheck: PATCH /admin/vendors/{id}/field-verification.
// Every field is optional; only the ones sent change. Facts must be ones
// the vendor claims, photos must be the vendor's own.
func (s *Server) handleAdminUpdateFieldCheck(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	var req struct {
		Method            *string         `json:"method"`
		Notes             *string         `json:"notes"`
		ConfirmedSpendLKR *int            `json:"confirmedSpendLkr"`
		Facts             map[string]bool `json:"facts"`
		Photos            map[string]bool `json:"photos"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	v, err := s.Store.VendorByID(r.Context(), id)
	if err != nil {
		storeErr(w, err)
		return
	}
	u := postgres.VendorFieldCheckUpdate{Facts: req.Facts, Photos: req.Photos}
	meta := map[string]any{}
	if req.Method != nil {
		m := domain.FieldCheckMethod(*req.Method)
		if m != "" && m != domain.FieldCheckVisit && m != domain.FieldCheckVideoCall {
			writeErr(w, http.StatusBadRequest, "Method must be visit or video_call.")
			return
		}
		u.Method = &m
		meta["method"] = string(m)
	}
	if req.Notes != nil {
		n := sanitizeText(*req.Notes, fieldCheckNotesMax)
		u.Notes = &n
		meta["notes"] = true
	}
	if req.ConfirmedSpendLKR != nil {
		if *req.ConfirmedSpendLKR < 0 || *req.ConfirmedSpendLKR > 10_000_000 {
			writeErr(w, http.StatusBadRequest, "Spend per person must be between 1 and 10,000,000 LKR, or 0 to clear it.")
			return
		}
		u.ConfirmedSpendLKR = req.ConfirmedSpendLKR
		meta["confirmedSpendLkr"] = *req.ConfirmedSpendLKR
	}
	if len(req.Facts) > 0 {
		claimed := map[string]bool{}
		for _, f := range verification.ClaimedFacts(v.Profile) {
			claimed[f.ID] = true
		}
		ids := make([]string, 0, len(req.Facts))
		for fid := range req.Facts {
			if !claimed[fid] {
				writeErr(w, http.StatusBadRequest, "That isn't a fact this business listed ("+fid+").")
				return
			}
			ids = append(ids, fid)
		}
		sort.Strings(ids)
		facts := map[string]bool{}
		for _, fid := range ids {
			facts[fid] = req.Facts[fid]
		}
		meta["facts"] = facts
	}
	if len(req.Photos) > 0 {
		meta["photos"] = req.Photos
	}
	if len(meta) == 0 {
		writeErr(w, http.StatusBadRequest, "Nothing to change.")
		return
	}
	if err := s.Store.UpdateVendorFieldCheck(r.Context(), id, s.fieldCheckActor(r.Context()), u); err != nil {
		if errors.Is(err, postgres.ErrNotFound) {
			writeErr(w, http.StatusNotFound, "That photo or business could not be found.")
			return
		}
		storeErr(w, err)
		return
	}
	s.logAdminAction(r.Context(), "vendor.field_check.update", "vendor", id, meta)
	s.refreshPlaceVerification(r.Context(), id)
	view, err := s.fieldCheckView(r.Context(), v)
	if err != nil {
		storeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, view)
}

// handleAdminCompleteFieldCheck: POST /admin/vendors/{id}/field-verification/complete
// marks the check done once nothing is missing (409 with the list
// otherwise). It does not change the vendor's status: approve does that.
func (s *Server) handleAdminCompleteFieldCheck(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	v, err := s.Store.VendorByID(r.Context(), id)
	if err != nil {
		storeErr(w, err)
		return
	}
	view, err := s.fieldCheckView(r.Context(), v)
	if err != nil {
		storeErr(w, err)
		return
	}
	if len(view.Missing) > 0 {
		writeJSON(w, http.StatusConflict, map[string]any{
			"error":     "The field check isn't finished yet.",
			"code":      "field_check_incomplete",
			"requestId": w.Header().Get(requestIDHeader),
			"missing":   view.Missing,
		})
		return
	}
	if err := s.Store.SetVendorFieldCheckComplete(r.Context(), id, s.fieldCheckActor(r.Context()), true); err != nil {
		storeErr(w, err)
		return
	}
	s.logAdminAction(r.Context(), "vendor.field_check.complete", "vendor", id, map[string]any{
		"method": string(view.Check.Method), "verifiedFacts": len(view.VerifiedFactIDs), "facts": len(view.Facts),
	})
	s.refreshPlaceVerification(r.Context(), id)
	s.fieldCheckRespond(w, r, id)
}

// handleAdminReopenFieldCheck: POST /admin/vendors/{id}/field-verification/reopen
// undoes a completed check, for when something has changed at the venue.
func (s *Server) handleAdminReopenFieldCheck(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	if _, err := s.Store.VendorByID(r.Context(), id); err != nil {
		storeErr(w, err)
		return
	}
	if err := s.Store.SetVendorFieldCheckComplete(r.Context(), id, s.fieldCheckActor(r.Context()), false); err != nil {
		storeErr(w, err)
		return
	}
	s.logAdminAction(r.Context(), "vendor.field_check.reopen", "vendor", id, nil)
	s.refreshPlaceVerification(r.Context(), id)
	s.fieldCheckRespond(w, r, id)
}

func (s *Server) fieldCheckRespond(w http.ResponseWriter, r *http.Request, id string) {
	v, err := s.Store.VendorByID(r.Context(), id)
	if err != nil {
		storeErr(w, err)
		return
	}
	view, err := s.fieldCheckView(r.Context(), v)
	if err != nil {
		storeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, view)
}

// VerifiedFactIDs returns the fact IDs of vendor v that the field team
// verified and the vendor still claims. Matching must use only these as
// hard filters; unverified facts are display-only (spec section 6).
func (s *Server) VerifiedFactIDs(ctx context.Context, v domain.Vendor) ([]string, error) {
	m, err := s.VerifiedFactIDsByVendor(ctx, []domain.Vendor{v})
	if err != nil {
		return nil, err
	}
	if ids := m[v.ID]; ids != nil {
		return ids, nil
	}
	return []string{}, nil
}

// VerifiedFactIDsByVendor is VerifiedFactIDs for many vendors in one query.
// Vendors with no verified facts are absent from the map.
func (s *Server) VerifiedFactIDsByVendor(ctx context.Context, vendors []domain.Vendor) (map[string][]string, error) {
	ids := make([]string, 0, len(vendors))
	for _, v := range vendors {
		ids = append(ids, v.ID)
	}
	stored, err := s.Store.VerifiedFactIDsByVendor(ctx, ids)
	if err != nil {
		return nil, fmt.Errorf("load verified facts for %d vendors: %w", len(ids), err)
	}
	out := map[string][]string{}
	for _, v := range vendors {
		if got := verification.VerifiedClaimed(verification.ClaimedFacts(v.Profile), stored[v.ID]); len(got) > 0 {
			out[v.ID] = got
		}
	}
	return out, nil
}

// setPlaceVerification writes the "Verified by Spotto" fields into a
// vendor's traveller-facing Place.Data (called from syncVendorPlace):
//   - verified: the field check is complete and the vendor is live
//   - verifiedFacts: fact IDs staff verified that the vendor still lists
//   - verifiedTags: the amenity tags among those, as shown in the app
//
// Best-effort: on a store error the place is left unverified.
func (s *Server) setPlaceVerification(ctx context.Context, v domain.Vendor, tags []string, data map[string]any) {
	verified := false
	facts := []string{}
	if done, err := s.Store.FieldVerifiedVendorIDs(ctx, []string{v.ID}); err == nil {
		verified = done[v.ID] && v.Status == domain.VendorApproved
	}
	if ids, err := s.VerifiedFactIDs(ctx, v); err == nil {
		facts = ids
	}
	data["verified"] = verified
	data["verifiedFacts"] = facts
	data["verifiedTags"] = verification.VerifiedTags(tags, facts)
}

// refreshPlaceVerification resyncs a vendor's place after its field check
// or status changes and drops the cached /places list, so the badge and
// fact ticks show on the next request.
// A vendor with no place yet is skipped: its place gets these fields when
// syncVendorPlace first creates it.
func (s *Server) refreshPlaceVerification(ctx context.Context, vendorID string) {
	if _, err := s.Store.PlaceByVendorID(ctx, vendorID); err != nil {
		if !errors.Is(err, postgres.ErrNotFound) {
			log.Printf("field check: refresh place vendor=%s: load place: %v", vendorID, err)
		}
		return
	}
	s.resyncVendorPlaceByID(ctx, vendorID)
	s.invalidatePlaces(ctx)
}
