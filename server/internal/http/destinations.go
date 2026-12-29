package httpapi

// Trip destinations and trip ideas (tourist trip layer, piece B).
//
//   GET  /api/v1/destinations   public: the active destinations, Redis-cached
//   POST /api/v1/trip-ideas     public: up to 3 suggested routes (tripideas)
//   GET/POST/PUT/DELETE /admin/destinations  admin editor (Settings > Areas)
//
// Destinations are also the app's areas: its Core Engine (aliases,
// signature tags), its weather picker (showInWeather) and, through
// regionId, the regions ads targeting and geo analytics use (areas.go).
//
// Destinations are seeded from the app's bundled catalog (migration 141)
// and the app keeps that list as its offline fallback. IDs are stored on
// trip stops, so they never change and DELETE only deactivates.

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/spotto/server/internal/cache"
	"github.com/spotto/server/internal/domain"
	"github.com/spotto/server/internal/rkeys"
	"github.com/spotto/server/internal/store/postgres"
	"github.com/spotto/server/internal/taxonomy"
	"github.com/spotto/server/internal/tripideas"
)

const (
	destinationsCacheTTL = 5 * time.Minute
	// The app may reuse a response this long before asking again (it sends
	// If-None-Match, so the re-check is a cheap 304).
	destinationsMaxAge = "public, max-age=300"

	PermDestinationsView = "settings.view"
	PermDestinationsEdit = "settings.edit"
)

func destinationsCacheKey() string { return rkeys.K("destinations", "active") }

// registerDestinationRoutes adds the public routes.
func (s *Server) registerDestinationRoutes(r chi.Router) {
	r.With(publicCORS).Get("/api/v1/destinations", s.handleDestinations)
	r.Post("/api/v1/trip-ideas", s.handleTripIdeas)
}

// registerAdminDestinationRoutes adds the editor's routes; call it inside
// the admin group (signed-in admin with 2FA, writes audited).
func (s *Server) registerAdminDestinationRoutes(r chi.Router) {
	view := s.RequireAdminPermission(PermDestinationsView, PermDestinationsEdit, PermAreasView, PermAreasManage)
	edit := s.RequireAdminPermission(PermDestinationsEdit, PermAreasManage)
	r.With(view).Get("/admin/destinations", s.handleAdminDestinations)
	r.With(edit).Post("/admin/destinations", s.handleAdminCreateDestination)
	r.With(edit).Put("/admin/destinations/{id}", s.handleAdminUpdateDestination)
	r.With(edit).Delete("/admin/destinations/{id}", s.handleAdminDeleteDestination)
}

// publicDestination is the app-facing shape (no active flag or timestamps).
type publicDestination struct {
	ID         string   `json:"id"`
	Name       string   `json:"name"`
	Region     string   `json:"region"`
	Lat        float64  `json:"lat"`
	Lng        float64  `json:"lng"`
	RadiusKm   float64  `json:"radiusKm"`
	BestMonths []int    `json:"bestMonths"`
	Tags       []string `json:"tags"`
	AreaIDs    []string `json:"areaIds"`
	Blurb      string   `json:"blurb"`
	ImageURL   string   `json:"imageUrl"`
	Sort       int      `json:"sort"`
	// Areas manager: other names, Core Engine tags, weather picker.
	Aliases       []string `json:"aliases"`
	SignatureTags []string `json:"signatureTags"`
	ShowInWeather bool     `json:"showInWeather"`
}

type destinationsResponse struct {
	Destinations []publicDestination `json:"destinations"`
}

func toPublicDestinations(in []domain.Destination) []publicDestination {
	out := make([]publicDestination, 0, len(in))
	for _, d := range in {
		out = append(out, publicDestination{
			ID: d.ID, Name: d.Name, Region: d.Region, Lat: d.Lat, Lng: d.Lng, RadiusKm: d.RadiusKm,
			BestMonths: d.BestMonths, Tags: d.Tags, AreaIDs: d.AreaIDs, Blurb: d.Blurb, ImageURL: d.ImageURL, Sort: d.Sort,
			Aliases: d.Aliases, SignatureTags: d.SignatureTags, ShowInWeather: d.ShowInWeather,
		})
	}
	return out
}

// cachedDestinations returns the active destinations from c when it holds
// a good copy, else from load, writing the result back with a jittered
// TTL. Any cache error (Redis down, bad entry) falls through to load, so
// Redis is never required. c may be nil.
func cachedDestinations(ctx context.Context, c cache.Store, load func(context.Context) ([]domain.Destination, error)) ([]domain.Destination, error) {
	key := destinationsCacheKey()
	if c != nil {
		if raw, ok, err := c.Get(ctx, key); err == nil && ok {
			var cached []domain.Destination
			if json.Unmarshal(raw, &cached) == nil {
				return cached, nil
			}
		}
	}
	list, err := load(ctx)
	if err != nil {
		return nil, err
	}
	if c != nil {
		if raw, err := json.Marshal(list); err != nil {
			log.Printf("destinations cache: encode list: %v (not cached)", err)
		} else if err := c.Set(ctx, key, raw, cache.TTLWithJitter(destinationsCacheTTL, 0.15)); err != nil {
			log.Printf("destinations cache: save key=%s: %v", key, err)
		}
	}
	return list, nil
}

func (s *Server) activeDestinations(ctx context.Context) ([]domain.Destination, error) {
	return cachedDestinations(ctx, s.Cache, func(ctx context.Context) ([]domain.Destination, error) {
		return s.Store.ListDestinations(ctx, false)
	})
}

func (s *Server) invalidateDestinationsCache(ctx context.Context) {
	if s.Cache != nil {
		if err := s.Cache.Del(ctx, destinationsCacheKey()); err != nil {
			log.Printf("destinations cache: clear: %v (old list may show until it expires)", err)
		}
	}
}

func (s *Server) handleDestinations(w http.ResponseWriter, r *http.Request) {
	list, err := s.activeDestinations(r.Context())
	if err != nil {
		storeErr(w, err)
		return
	}
	w.Header().Set("Cache-Control", destinationsMaxAge)
	writeJSONWithETag(w, r, http.StatusOK, destinationsResponse{Destinations: toPublicDestinations(list)})
}

type tripIdeasResponse struct {
	Routes []tripideas.Route `json:"routes"`
}

// validateTripIdeasRequest returns a message for the caller, or "".
// known reports whether a destination id is active.
func validateTripIdeasRequest(req tripideas.Request, known func(string) bool) string {
	switch {
	case req.Days < 1 || req.Days > tripideas.MaxDays:
		return fmt.Sprintf("Days must be between 1 and %d.", tripideas.MaxDays)
	case req.Month < 0 || req.Month > 12:
		return "Month must be between 1 and 12 (or left out)."
	case len(req.Interests) > 30:
		return "Pick at most 30 interests."
	}
	if id := strings.TrimSpace(req.StartDestinationID); id != "" && !known(strings.ToLower(id)) {
		return "We don't know that starting place. Pick one from the list."
	}
	return ""
}

func (s *Server) handleTripIdeas(w http.ResponseWriter, r *http.Request) {
	var req tripideas.Request
	if !readJSON(w, r, &req) {
		return
	}
	list, err := s.activeDestinations(r.Context())
	if err != nil {
		storeErr(w, err)
		return
	}
	known := func(id string) bool {
		for _, d := range list {
			if d.ID == id {
				return true
			}
		}
		return false
	}
	if msg := validateTripIdeasRequest(req, known); msg != "" {
		writeErr(w, http.StatusBadRequest, msg)
		return
	}
	writeJSON(w, http.StatusOK, tripIdeasResponse{Routes: tripideas.Suggest(list, req)})
}

// ---- admin ----

type adminDestinationsResponse struct {
	Destinations []domain.Destination `json:"destinations"`
	Regions      []string             `json:"regions"`
	// AdRegions are the regions rows (ads targeting, geo analytics) an
	// area can be linked to.
	AdRegions []adRegionOption `json:"adRegions"`
}

type adRegionOption struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

func (s *Server) handleAdminDestinations(w http.ResponseWriter, r *http.Request) {
	list, err := s.Store.ListDestinations(r.Context(), true)
	if err != nil {
		storeErr(w, err)
		return
	}
	regions, err := s.Store.Regions(r.Context())
	if err != nil {
		storeErr(w, err)
		return
	}
	opts := make([]adRegionOption, 0, len(regions))
	for _, rg := range regions {
		opts = append(opts, adRegionOption{ID: rg.ID, Name: rg.Name})
	}
	writeJSON(w, http.StatusOK, adminDestinationsResponse{Destinations: list, Regions: domain.DestinationRegions, AdRegions: opts})
}

// destinationInput is what the editor sends. ID is read on create only.
// Sort and Active left out keep their current value (on create: end of
// the list, active).
type destinationInput struct {
	ID         string   `json:"id"`
	Name       string   `json:"name"`
	Region     string   `json:"region"`
	Lat        float64  `json:"lat"`
	Lng        float64  `json:"lng"`
	RadiusKm   float64  `json:"radiusKm"`
	BestMonths []int    `json:"bestMonths"`
	Tags       []string `json:"tags"`
	AreaIDs    []string `json:"areaIds"`
	Blurb      string   `json:"blurb"`
	ImageURL   string   `json:"imageUrl"`
	Sort       *int     `json:"sort"`
	Active     *bool    `json:"active"`
	// Areas manager fields. Left out (null) they keep their current value
	// (on create: none, shown in the weather picker, region = the id).
	Aliases       []string `json:"aliases"`
	SignatureTags []string `json:"signatureTags"`
	ShowInWeather *bool    `json:"showInWeather"`
	RegionID      string   `json:"regionId"`
}

func (in destinationInput) apply(d domain.Destination) domain.Destination {
	d.Name, d.Region, d.Lat, d.Lng, d.RadiusKm = in.Name, in.Region, in.Lat, in.Lng, in.RadiusKm
	d.BestMonths, d.Tags, d.AreaIDs, d.Blurb, d.ImageURL = in.BestMonths, in.Tags, in.AreaIDs, in.Blurb, in.ImageURL
	if in.Sort != nil {
		d.Sort = *in.Sort
	}
	if in.Active != nil {
		d.Active = *in.Active
	}
	if in.Aliases != nil {
		d.Aliases = in.Aliases
	}
	if in.SignatureTags != nil {
		d.SignatureTags = in.SignatureTags
	}
	if in.ShowInWeather != nil {
		d.ShowInWeather = *in.ShowInWeather
	}
	if strings.TrimSpace(in.RegionID) != "" {
		d.RegionID = in.RegionID
	}
	d.Normalize()
	return d
}

func knownTaxonomyArea(id string) bool {
	_, ok := taxonomy.Area(id)
	return ok
}

func (s *Server) handleAdminCreateDestination(w http.ResponseWriter, r *http.Request) {
	var in destinationInput
	if !readJSON(w, r, &in) {
		return
	}
	d := in.apply(domain.Destination{ID: in.ID, Active: true, ShowInWeather: true})
	if msg := d.Validate(knownTaxonomyArea); msg != "" {
		writeErr(w, http.StatusBadRequest, msg)
		return
	}
	if msg := s.regionTakenByOtherArea(r.Context(), d); msg != "" {
		writeErr(w, http.StatusConflict, msg)
		return
	}
	created, err := s.Store.CreateDestination(r.Context(), d)
	if err != nil {
		if postgres.IsUniqueViolation(err) {
			writeErr(w, http.StatusConflict, "A destination with the ID \""+d.ID+"\" already exists (it may be inactive). Edit it instead.")
			return
		}
		storeErr(w, err)
		return
	}
	s.syncAreaRegion(r.Context(), created)
	s.invalidateDestinationsCache(r.Context())
	s.logAdminAction(r.Context(), "destination.create", "destination", created.ID, created)
	writeJSON(w, http.StatusCreated, created)
}

func (s *Server) handleAdminUpdateDestination(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	var in destinationInput
	if !readJSON(w, r, &in) {
		return
	}
	before, err := s.Store.GetDestination(r.Context(), id)
	if err != nil {
		storeErr(w, err)
		return
	}
	d := in.apply(before)
	if msg := d.Validate(knownTaxonomyArea); msg != "" {
		writeErr(w, http.StatusBadRequest, msg)
		return
	}
	if msg := s.regionTakenByOtherArea(r.Context(), d); msg != "" {
		writeErr(w, http.StatusConflict, msg)
		return
	}
	updated, err := s.Store.UpdateDestination(r.Context(), d)
	if err != nil {
		if postgres.IsUniqueViolation(err) {
			writeErr(w, http.StatusConflict, "Another area already uses the region \""+d.RegionID+"\".")
			return
		}
		storeErr(w, err)
		return
	}
	s.syncAreaRegion(r.Context(), updated)
	s.invalidateDestinationsCache(r.Context())
	s.logAdminAction(r.Context(), "destination.update", "destination", id, map[string]any{"before": before, "after": updated})
	writeJSON(w, http.StatusOK, updated)
}

// handleAdminDeleteDestination deactivates: trip stops keep the id, so the
// row stays and can be switched back on from the editor.
func (s *Server) handleAdminDeleteDestination(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	updated, err := s.Store.DeactivateDestination(r.Context(), id)
	if err != nil {
		storeErr(w, err)
		return
	}
	s.invalidateDestinationsCache(r.Context())
	s.logAdminAction(r.Context(), "destination.deactivate", "destination", id, nil)
	writeJSON(w, http.StatusOK, updated)
}
