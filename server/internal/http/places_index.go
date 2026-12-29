package httpapi

import (
	"fmt"
	"log"
	"math"
	"net/http"
	"strconv"
	"strings"

	"github.com/spotto/server/internal/geo"
	"github.com/spotto/server/internal/store/postgres"
)

// GET /places reads only the page it returns, nearest first, from the
// places geo index (migration 212), so a request costs about the same at
// 20,000 spots or a million. The app pages through it (limit/offset) for
// the spot list and asks for map tiles (GET /places/tile) for the map.
//
// A request that filters by category or text, or sorts by vibe, looks
// through the nearest PlacesFilterCandidates spots and then runs the full
// in-memory pipeline (placesPipeline) on just those.

// placesLimit is the page size for this request: the caller's limit, or
// PlacesPageSize when it sends none, capped at PlacesMaxLimit. Zero means
// no limit (every spot), which only happens when both settings are zero.
func (s *Server) placesLimit(r *http.Request) int {
	limit := s.PlacesPageSize
	if v, err := strconv.Atoi(r.URL.Query().Get("limit")); err == nil && v > 0 {
		limit = v
	}
	if s.PlacesMaxLimit > 0 && (limit <= 0 || limit > s.PlacesMaxLimit) {
		limit = s.PlacesMaxLimit
	}
	return limit
}

func placesOffset(r *http.Request) int {
	if v, err := strconv.Atoi(r.URL.Query().Get("offset")); err == nil && v > 0 {
		return v
	}
	return 0
}

func (s *Server) handlePlaces(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	q := r.URL.Query()

	lat, latErr := strconv.ParseFloat(q.Get("lat"), 64)
	lng, lngErr := strconv.ParseFloat(q.Get("lng"), 64)
	if (latErr != nil || lngErr != nil) && s.DefaultLocationMirissa {
		lat, lng = 5.9483, 80.4552
		latErr, lngErr = nil, nil
	}
	hasLoc := latErr == nil && lngErr == nil && !math.IsNaN(lat) && !math.IsNaN(lng)
	maxDistStr := q.Get("maxDistanceKm")
	if maxDistStr == "" {
		maxDistStr = q.Get("radiusKm")
	}
	maxDist, err := strconv.ParseFloat(maxDistStr, 64)
	if err != nil || maxDist <= 0 || !hasLoc {
		maxDist = 0
	}

	filtered := strings.TrimSpace(q.Get("category")) != "" || strings.TrimSpace(q.Get("search")) != "" ||
		strings.TrimSpace(q.Get("q")) != "" || strings.EqualFold(q.Get("sort"), "vibe")
	if filtered {
		places, err := s.Store.PlacesNear(ctx, postgres.PlacesNearQuery{
			HasLoc: hasLoc, Lat: lat, Lng: lng, MaxKm: maxDist,
			Limit: s.PlacesFilterCandidates, WithEmbedding: true,
		})
		if err != nil {
			storeErr(w, err)
			return
		}
		s.placesPipeline(w, r, places, s.placesJSON(ctx, places))
		return
	}

	if hasLoc {
		s.recordPresence(r, lat, lng)
	}
	page, err := s.Store.PlacesNear(ctx, postgres.PlacesNearQuery{
		HasLoc: hasLoc, Lat: lat, Lng: lng, MaxKm: maxDist,
		Offset: placesOffset(r), Limit: s.placesLimit(r),
	})
	if err != nil {
		storeErr(w, err)
		return
	}
	out := s.placesJSON(ctx, page)
	if hasLoc {
		for _, m := range out {
			setPlaceDistance(m, lat, lng)
		}
	}

	// The sponsored slot goes to the first paid spots of the whole list, not
	// of this page, so work it out over every paid spot (there are few, and
	// the sponsored index finds them) and carry the result onto the page.
	paid, err := s.Store.PlacesNear(ctx, postgres.PlacesNearQuery{
		HasLoc: hasLoc, Lat: lat, Lng: lng, MaxKm: maxDist, SponsoredOnly: true,
	})
	if err != nil {
		// Best-effort: the page still shows, just without a sponsored slot.
		log.Printf("places: load sponsored places failed, page sent without a sponsored slot: %v", err)
	}
	if err == nil && len(paid) > 0 {
		paidMaps := s.placesJSON(ctx, paid)
		if hasLoc {
			for _, m := range paidMaps {
				setPlaceDistance(m, lat, lng)
			}
		}
		ApplySponsoredSlot(paidMaps, s.sponsoredSlotConfig(ctx))
		byID := make(map[string]map[string]any, len(paidMaps))
		for _, m := range paidMaps {
			if id, _ := m["id"].(string); id != "" {
				byID[id] = m
			}
		}
		for i, m := range out {
			if id, _ := m["id"].(string); byID[id] != nil {
				out[i] = byID[id]
			}
		}
	} else {
		ApplySponsoredSlot(out, s.sponsoredSlotConfig(ctx))
	}

	writeJSONWithETag(w, r, http.StatusOK, out)
}

// setPlaceDistance adds the distance fields the app shows, for a place that
// has a position.
func setPlaceDistance(m map[string]any, lat, lng float64) {
	pLat, ok1 := m["lat"].(float64)
	pLng, ok2 := m["lng"].(float64)
	if !ok1 || !ok2 || (pLat == 0 && pLng == 0) {
		return
	}
	d := geo.HaversineKm(lat, lng, pLat, pLng)
	m["distance"] = fmt.Sprintf("%.1f km away", d)
	m["distanceKm"] = d
}

// handlePlacesTile serves GET /places/tile?z=&x=&y=: the spots for one map
// tile, in the same z/x/y scheme Google Maps uses. The tile is cut into a
// grid and each grid cell gives one spot, so a tile holds at most
// MapTileLimit spots spread over it: zoomed out the map shows a few spots
// per area, and zooming in asks for smaller tiles with more detail. The
// same tile is the same for everyone, so the app keeps tiles it has seen.
func (s *Server) handlePlacesTile(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	z, errZ := strconv.Atoi(q.Get("z"))
	x, errX := strconv.Atoi(q.Get("x"))
	y, errY := strconv.Atoi(q.Get("y"))
	if errZ != nil || errX != nil || errY != nil || z < 0 || z > 22 {
		writeErr(w, http.StatusBadRequest, "Send the map tile as whole numbers z (0-22), x and y.")
		return
	}
	n := 1 << z
	if x < 0 || y < 0 || x >= n || y >= n {
		writeErr(w, http.StatusBadRequest, "That map tile is outside the map.")
		return
	}
	minLat, minLng, maxLat, maxLng := tileBounds(z, x, y)
	grid := 1
	if s.MapTileLimit > 0 {
		grid = int(math.Sqrt(float64(s.MapTileLimit)))
	} else {
		grid = 8
	}
	if grid < 1 {
		grid = 1
	}
	places, err := s.Store.PlacesInTile(r.Context(), minLat, minLng, maxLat, maxLng, grid)
	if err != nil {
		storeErr(w, err)
		return
	}
	out := s.placesJSON(r.Context(), places)
	ApplySponsoredSlot(out, s.sponsoredSlotConfig(r.Context()))
	w.Header().Set("Cache-Control", "private, max-age=60")
	writeJSONWithETag(w, r, http.StatusOK, out)
}

// tileBounds is the lat/lng box of Web Mercator tile z/x/y.
func tileBounds(z, x, y int) (minLat, minLng, maxLat, maxLng float64) {
	n := math.Exp2(float64(z))
	minLng = float64(x)/n*360 - 180
	maxLng = float64(x+1)/n*360 - 180
	maxLat = mercatorLat(math.Pi * (1 - 2*float64(y)/n))
	minLat = mercatorLat(math.Pi * (1 - 2*float64(y+1)/n))
	return
}

func mercatorLat(v float64) float64 {
	return math.Atan(math.Sinh(v)) * 180 / math.Pi
}
