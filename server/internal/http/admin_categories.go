package httpapi

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/spotto/server/internal/cache"
	"github.com/spotto/server/internal/domain"
	"github.com/spotto/server/internal/rkeys"
)

const categoriesCacheTTL = 60 * time.Second

func (s *Server) invalidateCategoriesCache(ctx context.Context) {
	if s.Cache != nil {
		_ = s.Cache.Del(ctx, rkeys.K("categories", "all"))
		_ = s.Cache.Del(ctx, rkeys.K("categories", "meta"))
	}
}

// reloadCategories refreshes the in-memory category list after a write, so
// it carries the stored segment label and sort; on a read error it keeps
// the given category in place instead.
func (s *Server) reloadCategories(ctx context.Context, fallback domain.VendorCategory) {
	if cats, err := s.Store.GetVendorCategories(ctx); err == nil {
		domain.InitVendorCategories(cats)
		return
	}
	domain.AddVendorCategory(fallback)
}

func (s *Server) handleAdminCategories(w http.ResponseWriter, r *http.Request) {
	if s.Cache != nil {
		if raw, ok, err := s.Cache.Get(r.Context(), rkeys.K("categories", "all")); err == nil && ok {
			var cached []domain.VendorCategory
			if json.Unmarshal(raw, &cached) == nil {
				writeJSONWithETag(w, r, http.StatusOK, cached)
				return
			}
		}
	}
	cats, err := s.Store.GetVendorCategories(r.Context())
	if err != nil {
		storeErr(w, err)
		return
	}
	if cats == nil {
		cats = []domain.VendorCategory{}
	}
	if s.Cache != nil {
		if raw, err := json.Marshal(cats); err == nil {
			_ = s.Cache.Set(r.Context(), rkeys.K("categories", "all"), raw, cache.TTLWithJitter(categoriesCacheTTL, 0.15))
		}
	}
	writeJSONWithETag(w, r, http.StatusOK, cats)
}

func (s *Server) handleAdminCreateCategory(w http.ResponseWriter, r *http.Request) {
	var req domain.VendorCategory
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid json")
		return
	}

	req.ID = strings.TrimSpace(req.ID)
	if req.ID == "" || req.Label == "" || req.Segment == "" || req.Icon == "" {
		writeErr(w, http.StatusBadRequest, "missing required fields (id, label, segment, icon)")
		return
	}
	if msg := validateCategoryBookingTypes(req); msg != "" {
		writeErr(w, http.StatusBadRequest, msg)
		return
	}
	if req.ReviewDimensions == nil {
		req.ReviewDimensions = append([]string(nil), domain.DefaultReviewDimensions...)
	}
	if msg, err := s.validateCategoryTaxonomy(r.Context(), &req); err != nil {
		storeErr(w, err)
		return
	} else if msg != "" {
		writeErr(w, http.StatusBadRequest, msg)
		return
	}

	if err := s.Store.CreateVendorCategory(r.Context(), req); err != nil {
		storeErr(w, err)
		return
	}

	// Update in-memory cache
	s.reloadCategories(r.Context(), req)
	s.invalidateCategoriesCache(r.Context())
	s.logAdminAction(r.Context(), "category.create", "categories", req.ID, map[string]any{
		"segment": req.Segment, "reviewDimensions": req.ReviewDimensions, "active": !req.Inactive,
	})

	writeJSON(w, http.StatusCreated, req)
}

func (s *Server) handleAdminUpdateCategory(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	var req domain.VendorCategory
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid json")
		return
	}

	req.ID = id // ensure ID matches URL
	if req.Label == "" || req.Segment == "" || req.Icon == "" {
		writeErr(w, http.StatusBadRequest, "missing required fields (label, segment, icon)")
		return
	}
	if msg := validateCategoryBookingTypes(req); msg != "" {
		writeErr(w, http.StatusBadRequest, msg)
		return
	}
	// An older client that doesn't send the review questions keeps them.
	if req.ReviewDimensions == nil {
		if cur, ok := domain.CategoryByID(id); ok && cur.ID == id {
			req.ReviewDimensions = cur.ReviewDimensions
		}
		if req.ReviewDimensions == nil {
			req.ReviewDimensions = []string{}
		}
	}
	if msg, err := s.validateCategoryTaxonomy(r.Context(), &req); err != nil {
		storeErr(w, err)
		return
	} else if msg != "" {
		writeErr(w, http.StatusBadRequest, msg)
		return
	}

	if err := s.Store.UpdateVendorCategoryRecord(r.Context(), req); err != nil {
		storeErr(w, err)
		return
	}

	// Update in-memory cache
	s.reloadCategories(r.Context(), req)
	s.invalidateCategoriesCache(r.Context())

	writeJSON(w, http.StatusOK, req)
}

func (s *Server) handleAdminDeleteCategory(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	if err := s.Store.DeleteVendorCategory(r.Context(), id); err != nil {
		// If it fails due to FK constraint (vendors depend on it), storeErr will return a generic error or 500,
		// but ideally we could check for pq.Error with code 23503. For simplicity, storeErr is fine.
		storeErr(w, err)
		return
	}

	// Update in-memory cache
	domain.RemoveVendorCategory(id)
	s.invalidateCategoriesCache(r.Context())

	w.WriteHeader(http.StatusNoContent)
}

// validateCategoryBookingTypes checks a category's booking types are known
// and that its main type is among those it allows.
func validateCategoryBookingTypes(c domain.VendorCategory) string {
	if c.BookingType != "" && !domain.ValidBookingType(c.BookingType) {
		return "unknown bookingType"
	}
	for _, t := range c.AllowedBookingTypes {
		if !domain.ValidBookingType(t) {
			return "unknown booking type in allowedBookingTypes"
		}
	}
	if c.BookingType == "" && len(c.AllowedBookingTypes) > 0 {
		return "set a main bookingType for a bookable category"
	}
	return ""
}
