package httpapi

// Sign-up (onboarding) options: the travel styles and interests a traveller
// picks in onboarding steps U1 and U2 and can change on their profile.
// Admins create, edit, reorder, archive and restore them; the app reads the
// active ones from GET /signup-options and keeps a bundled copy as its
// fallback. Slugs are what users.travel_style / users.interests store, so a
// slug never changes and options are archived, never deleted.

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/spotto/server/internal/cache"
	"github.com/spotto/server/internal/domain"
	"github.com/spotto/server/internal/rkeys"
	"github.com/spotto/server/internal/store/postgres"
)

const (
	signupOptionsCacheTTL = 60 * time.Second
	// The app may reuse a response this long before asking again (it sends
	// If-None-Match, so the re-check is a cheap 304).
	signupOptionsMaxAge = "public, max-age=300"

	PermSignupOptionsView   = "signup_options.view"
	PermSignupOptionsManage = "signup_options.manage"
)

func signupOptionsCacheKey() string { return rkeys.K("signup-options", "active") }

// signupOptionsResponse is the public payload. Archived options are left
// out; the app keeps showing labels for slugs it already knows.
type signupOptionsResponse struct {
	TravelStyles []domain.SignupOption `json:"travelStyles"`
	Interests    []domain.SignupOption `json:"interests"`
}

// adminSignupOptionsResponse adds archived options and what the editor
// needs to validate input before sending it.
type adminSignupOptionsResponse struct {
	TravelStyles       []domain.SignupOption `json:"travelStyles"`
	Interests          []domain.SignupOption `json:"interests"`
	InterestCategories []string              `json:"interestCategories"`
	Locales            []string              `json:"locales"`
}

func splitSignupOptions(all []domain.SignupOption) (styles, interests []domain.SignupOption) {
	styles, interests = []domain.SignupOption{}, []domain.SignupOption{}
	for _, o := range all {
		switch o.Kind {
		case domain.SignupTravelStyle:
			styles = append(styles, o)
		case domain.SignupInterest:
			interests = append(interests, o)
		}
	}
	return styles, interests
}

func (s *Server) invalidateSignupOptionsCache(ctx context.Context) {
	if s.Cache != nil {
		_ = s.Cache.Del(ctx, signupOptionsCacheKey())
	}
}

// handleSignupOptions serves the active options to the app. Public: the
// lists are shown before sign-in, on a first launch.
func (s *Server) handleSignupOptions(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", signupOptionsMaxAge)
	if s.Cache != nil {
		if raw, ok, err := s.Cache.Get(r.Context(), signupOptionsCacheKey()); err == nil && ok {
			var cached signupOptionsResponse
			if json.Unmarshal(raw, &cached) == nil {
				writeJSONWithETag(w, r, http.StatusOK, cached)
				return
			}
		}
	}
	all, err := s.Store.ListSignupOptions(r.Context(), false)
	if err != nil {
		storeErr(w, err)
		return
	}
	var resp signupOptionsResponse
	resp.TravelStyles, resp.Interests = splitSignupOptions(all)
	if s.Cache != nil {
		if raw, err := json.Marshal(resp); err == nil {
			_ = s.Cache.Set(r.Context(), signupOptionsCacheKey(), raw, cache.TTLWithJitter(signupOptionsCacheTTL, 0.15))
		}
	}
	writeJSONWithETag(w, r, http.StatusOK, resp)
}

func (s *Server) handleAdminSignupOptions(w http.ResponseWriter, r *http.Request) {
	all, err := s.Store.ListSignupOptions(r.Context(), true)
	if err != nil {
		storeErr(w, err)
		return
	}
	resp := adminSignupOptionsResponse{
		InterestCategories: domain.SignupInterestCategories,
		Locales:            domain.SignupOptionLocales,
	}
	resp.TravelStyles, resp.Interests = splitSignupOptions(all)
	writeJSON(w, http.StatusOK, resp)
}

// signupOptionInput is what the editor sends. Kind and slug are read on
// create only; on edits they come from the URL and can't change.
type signupOptionInput struct {
	Kind         domain.SignupOptionKind                   `json:"kind"`
	Slug         string                                    `json:"slug"`
	Label        string                                    `json:"label"`
	Blurb        string                                    `json:"blurb"`
	Icon         string                                    `json:"icon"`
	Category     string                                    `json:"category"`
	Translations map[string]domain.SignupOptionTranslation `json:"translations"`
}

func (in signupOptionInput) option() domain.SignupOption {
	o := domain.SignupOption{
		Kind: in.Kind, Slug: in.Slug, Label: in.Label, Blurb: in.Blurb,
		Icon: in.Icon, Category: in.Category, Translations: in.Translations,
	}
	o.Normalize()
	return o
}

func (s *Server) handleAdminCreateSignupOption(w http.ResponseWriter, r *http.Request) {
	var in signupOptionInput
	if !readJSON(w, r, &in) {
		return
	}
	if !domain.ValidSignupOptionKind(in.Kind) {
		writeErr(w, http.StatusBadRequest, "Choose whether this is a travel style or an interest.")
		return
	}
	o := in.option()
	if o.Slug == "" {
		o.Slug = domain.SlugifySignupLabel(o.Label)
	}
	if !domain.ValidSignupSlug(o.Slug) {
		writeErr(w, http.StatusBadRequest, "The ID can use lowercase letters, numbers and hyphens (up to 48), starting with a letter or number.")
		return
	}
	if msg := o.Validate(); msg != "" {
		writeErr(w, http.StatusBadRequest, msg)
		return
	}
	created, err := s.Store.CreateSignupOption(r.Context(), o)
	if err != nil {
		if postgres.IsUniqueViolation(err) {
			writeErr(w, http.StatusConflict, "An option with the ID \""+o.Slug+"\" already exists (it may be archived). Restore it or pick another ID.")
			return
		}
		storeErr(w, err)
		return
	}
	s.invalidateSignupOptionsCache(r.Context())
	s.logAdminAction(r.Context(), "signup_option.create", "signup_option", string(created.Kind)+":"+created.Slug, created)
	writeJSON(w, http.StatusCreated, created)
}

// signupOptionFromURL reads {kind} and {slug}, writing a 404 if the kind is
// unknown.
func signupOptionFromURL(w http.ResponseWriter, r *http.Request) (domain.SignupOptionKind, string, bool) {
	kind := domain.SignupOptionKind(chi.URLParam(r, "kind"))
	if !domain.ValidSignupOptionKind(kind) {
		writeErr(w, http.StatusNotFound, "The requested item could not be found.")
		return "", "", false
	}
	return kind, chi.URLParam(r, "slug"), true
}

func (s *Server) handleAdminUpdateSignupOption(w http.ResponseWriter, r *http.Request) {
	kind, slug, ok := signupOptionFromURL(w, r)
	if !ok {
		return
	}
	var in signupOptionInput
	if !readJSON(w, r, &in) {
		return
	}
	in.Kind, in.Slug = kind, slug
	o := in.option()
	if msg := o.Validate(); msg != "" {
		writeErr(w, http.StatusBadRequest, msg)
		return
	}
	before, err := s.Store.GetSignupOption(r.Context(), kind, slug)
	if err != nil {
		storeErr(w, err)
		return
	}
	updated, err := s.Store.UpdateSignupOption(r.Context(), o)
	if err != nil {
		storeErr(w, err)
		return
	}
	s.invalidateSignupOptionsCache(r.Context())
	s.logAdminAction(r.Context(), "signup_option.update", "signup_option", string(kind)+":"+slug,
		map[string]any{"before": before, "after": updated})
	writeJSON(w, http.StatusOK, updated)
}

func (s *Server) setSignupOptionActive(w http.ResponseWriter, r *http.Request, active bool) {
	kind, slug, ok := signupOptionFromURL(w, r)
	if !ok {
		return
	}
	if !active {
		// Onboarding makes the traveller pick at least one of each kind, so
		// archiving the last active one would leave sign-up stuck.
		all, err := s.Store.ListSignupOptions(r.Context(), false)
		if err != nil {
			storeErr(w, err)
			return
		}
		count, isActive := 0, false
		for _, o := range all {
			if o.Kind == kind {
				count++
				if o.Slug == slug {
					isActive = true
				}
			}
		}
		if isActive && count <= 1 {
			writeErr(w, http.StatusConflict, "Keep at least one active option: sign-up asks travellers to pick one.")
			return
		}
	}
	updated, err := s.Store.SetSignupOptionActive(r.Context(), kind, slug, active)
	if err != nil {
		storeErr(w, err)
		return
	}
	s.invalidateSignupOptionsCache(r.Context())
	action := "signup_option.archive"
	if active {
		action = "signup_option.restore"
	}
	s.logAdminAction(r.Context(), action, "signup_option", string(kind)+":"+slug, nil)
	writeJSON(w, http.StatusOK, updated)
}

func (s *Server) handleAdminArchiveSignupOption(w http.ResponseWriter, r *http.Request) {
	s.setSignupOptionActive(w, r, false)
}

func (s *Server) handleAdminRestoreSignupOption(w http.ResponseWriter, r *http.Request) {
	s.setSignupOptionActive(w, r, true)
}

func (s *Server) handleAdminReorderSignupOptions(w http.ResponseWriter, r *http.Request) {
	kind := domain.SignupOptionKind(chi.URLParam(r, "kind"))
	if !domain.ValidSignupOptionKind(kind) {
		writeErr(w, http.StatusNotFound, "The requested item could not be found.")
		return
	}
	var in struct {
		Slugs []string `json:"slugs"`
	}
	if !readJSON(w, r, &in) {
		return
	}
	if err := s.Store.ReorderSignupOptions(r.Context(), kind, in.Slugs); err != nil {
		if errors.Is(err, postgres.ErrSignupOrderMismatch) {
			writeErr(w, http.StatusConflict, "The list changed since you opened it. Reload and try again.")
			return
		}
		storeErr(w, err)
		return
	}
	s.invalidateSignupOptionsCache(r.Context())
	s.logAdminAction(r.Context(), "signup_option.reorder", "signup_option", string(kind), map[string]any{"slugs": in.Slugs})
	w.WriteHeader(http.StatusNoContent)
}
