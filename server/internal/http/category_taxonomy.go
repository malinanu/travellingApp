package httpapi

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/spotto/server/internal/cache"
	"github.com/spotto/server/internal/domain"
	"github.com/spotto/server/internal/rkeys"
	"github.com/spotto/server/internal/store/postgres"
)

// Categories as the single source: segments and review sub-rating
// questions are data (migration 183). GET /categories lists categories
// (each with its segment label, review questions, sort and active flag);
// GET /categories/meta lists the segments and the question catalogue that
// the admin, vendor portal and app group and label them with.

const categoryMetaCacheTTL = 60 * time.Second

// maxCategoryReviewDimensions matches the review endpoint's cap on
// sub-ratings per review (traveller.go).
const maxCategoryReviewDimensions = 10

var segmentIDPattern = regexp.MustCompile(`^[a-z][a-z0-9_]{1,39}$`)

type categoryMeta struct {
	Segments         []domain.VendorSegmentInfo `json:"segments"`
	ReviewDimensions []domain.ReviewDimension   `json:"reviewDimensions"`
	VibeDimensions   []string                   `json:"vibeDimensions"`
	PinTones         []string                   `json:"pinTones"`
}

func (s *Server) registerCategoryMetaRoute(r chi.Router) {
	r.Get("/categories/meta", s.handleCategoryMeta)
}

func (s *Server) registerAdminCategorySegmentRoutes(r chi.Router) {
	r.With(s.RequireAdminPermission("categories.manage")).Post("/admin/category-segments", s.handleAdminCreateCategorySegment)
	r.With(s.RequireAdminPermission("categories.manage")).Put("/admin/category-segments/{id}", s.handleAdminUpdateCategorySegment)
}

func (s *Server) loadCategoryMeta(ctx context.Context) (categoryMeta, error) {
	segs, err := s.Store.GetVendorSegments(ctx)
	if err != nil {
		return categoryMeta{}, fmt.Errorf("category meta: load segments: %w", err)
	}
	dims, err := s.Store.GetReviewDimensions(ctx)
	if err != nil {
		return categoryMeta{}, fmt.Errorf("category meta: load review dimensions: %w", err)
	}
	return categoryMeta{Segments: segs, ReviewDimensions: dims, VibeDimensions: domain.VibeDimensions, PinTones: domain.PinTones}, nil
}

func (s *Server) handleCategoryMeta(w http.ResponseWriter, r *http.Request) {
	key := rkeys.K("categories", "meta")
	if s.Cache != nil {
		if raw, ok, err := s.Cache.Get(r.Context(), key); err == nil && ok {
			var cached categoryMeta
			if json.Unmarshal(raw, &cached) == nil {
				writeJSONWithETag(w, r, http.StatusOK, cached)
				return
			}
		}
	}
	meta, err := s.loadCategoryMeta(r.Context())
	if err != nil {
		storeErr(w, err)
		return
	}
	if s.Cache != nil {
		if raw, err := json.Marshal(meta); err == nil {
			_ = s.Cache.Set(r.Context(), key, raw, cache.TTLWithJitter(categoryMetaCacheTTL, 0.15))
		}
	}
	writeJSONWithETag(w, r, http.StatusOK, meta)
}

// validateCategoryTaxonomy checks a category's segment, vibe and review
// questions against the stored lists, and normalises the lists (trimmed,
// de-duplicated, in the order given). It returns a message for a 400 or "".
func (s *Server) validateCategoryTaxonomy(ctx context.Context, c *domain.VendorCategory) (string, error) {
	meta, err := s.loadCategoryMeta(ctx)
	if err != nil {
		return "", err
	}
	return checkCategoryTaxonomy(c, meta.Segments, meta.ReviewDimensions), nil
}

func checkCategoryTaxonomy(c *domain.VendorCategory, segs []domain.VendorSegmentInfo, dims []domain.ReviewDimension) string {
	known := false
	for _, sg := range segs {
		if sg.ID == c.Segment {
			known = true
			break
		}
	}
	if !known {
		return "Please pick a segment from the list."
	}
	vibe, ok := cleanIDList(c.RelevantVibeDimensions, domain.ValidVibeDimension)
	if !ok {
		return "One of the vibe dimensions isn't one we know. Please pick them from the list."
	}
	c.RelevantVibeDimensions = vibe
	if c.ReviewDimensions != nil {
		dimOK := func(id string) bool {
			for _, d := range dims {
				if d.ID == id {
					return true
				}
			}
			return false
		}
		review, ok := cleanIDList(c.ReviewDimensions, dimOK)
		if !ok {
			return "One of the review questions isn't one we know. Please pick them from the list."
		}
		if len(review) > maxCategoryReviewDimensions {
			return fmt.Sprintf("A category can have at most %d review questions.", maxCategoryReviewDimensions)
		}
		c.ReviewDimensions = review
	}
	if c.Sort < -9999 || c.Sort > 9999 {
		return "The sort order must be between -9999 and 9999."
	}
	return ""
}

// cleanIDList trims and de-duplicates ids, keeping order; false if any id
// fails valid.
func cleanIDList(ids []string, valid func(string) bool) ([]string, bool) {
	out := make([]string, 0, len(ids))
	seen := map[string]bool{}
	for _, id := range ids {
		id = strings.TrimSpace(id)
		if id == "" || seen[id] {
			continue
		}
		if !valid(id) {
			return nil, false
		}
		seen[id] = true
		out = append(out, id)
	}
	return out, true
}

type segmentRequest struct {
	ID          string `json:"id"`
	Label       string `json:"label"`
	PinTone     string `json:"pinTone"`
	Sort        int    `json:"sort"`
	Onboardable *bool  `json:"onboardable"`
	Active      *bool  `json:"active"`
}

// segmentFromRequest validates a segment write. existing is the stored
// segment on an update (nil on create) and supplies omitted switches.
func segmentFromRequest(req segmentRequest, existing *domain.VendorSegmentInfo) (domain.VendorSegmentInfo, string) {
	sg := domain.VendorSegmentInfo{
		ID:          domain.VendorSegment(strings.TrimSpace(req.ID)),
		Label:       strings.TrimSpace(req.Label),
		PinTone:     strings.TrimSpace(req.PinTone),
		Sort:        req.Sort,
		Onboardable: true,
		Active:      true,
	}
	if existing != nil {
		sg.Onboardable, sg.Active = existing.Onboardable, existing.Active
		if sg.PinTone == "" {
			sg.PinTone = existing.PinTone
		}
	}
	if req.Onboardable != nil {
		sg.Onboardable = *req.Onboardable
	}
	if req.Active != nil {
		sg.Active = *req.Active
	}
	if sg.PinTone == "" {
		sg.PinTone = "teal"
	}
	switch {
	case !segmentIDPattern.MatchString(string(sg.ID)):
		return sg, "The ID must be 2 to 40 lowercase letters, digits or underscores, starting with a letter."
	case sg.Label == "" || len(sg.Label) > 60:
		return sg, "Please give a label of up to 60 characters."
	case !domain.ValidPinTone(sg.PinTone):
		return sg, "Please pick a pin colour from the list."
	case sg.Sort < -9999 || sg.Sort > 9999:
		return sg, "The sort order must be between -9999 and 9999."
	}
	return sg, ""
}

func (s *Server) handleAdminCreateCategorySegment(w http.ResponseWriter, r *http.Request) {
	var req segmentRequest
	if !readJSON(w, r, &req) {
		return
	}
	sg, msg := segmentFromRequest(req, nil)
	if msg != "" {
		writeErr(w, http.StatusBadRequest, msg)
		return
	}
	if err := s.Store.CreateVendorSegment(r.Context(), sg); err != nil {
		if postgres.IsUniqueViolation(err) {
			writeErr(w, http.StatusConflict, "A segment with this ID already exists.")
			return
		}
		storeErr(w, err)
		return
	}
	domain.PutVendorSegment(sg)
	s.invalidateCategoriesCache(r.Context())
	s.logAdminAction(r.Context(), "category_segment.create", "category_segment", string(sg.ID), sg)
	writeJSON(w, http.StatusCreated, sg)
}

func (s *Server) handleAdminUpdateCategorySegment(w http.ResponseWriter, r *http.Request) {
	var req segmentRequest
	if !readJSON(w, r, &req) {
		return
	}
	req.ID = chi.URLParam(r, "id")
	segs, err := s.Store.GetVendorSegments(r.Context())
	if err != nil {
		storeErr(w, err)
		return
	}
	var existing *domain.VendorSegmentInfo
	for i := range segs {
		if string(segs[i].ID) == req.ID {
			existing = &segs[i]
			break
		}
	}
	if existing == nil {
		writeErr(w, http.StatusNotFound, "That segment couldn't be found.")
		return
	}
	sg, msg := segmentFromRequest(req, existing)
	if msg != "" {
		writeErr(w, http.StatusBadRequest, msg)
		return
	}
	if err := s.Store.UpdateVendorSegment(r.Context(), sg); err != nil {
		storeErr(w, err)
		return
	}
	domain.PutVendorSegment(sg)
	// Categories carry their segment's label and sort.
	if cats, err := s.Store.GetVendorCategories(r.Context()); err == nil {
		domain.InitVendorCategories(cats)
	}
	s.invalidateCategoriesCache(r.Context())
	s.logAdminAction(r.Context(), "category_segment.update", "category_segment", string(sg.ID), map[string]any{"before": existing, "after": sg})
	writeJSON(w, http.StatusOK, sg)
}
