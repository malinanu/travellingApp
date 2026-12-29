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
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/spotto/server/internal/auth"
	"github.com/spotto/server/internal/domain"
	"github.com/spotto/server/internal/geo"
	"github.com/spotto/server/internal/placedetails"
	"github.com/spotto/server/internal/recommend"
	"github.com/spotto/server/internal/store/postgres"
	"github.com/spotto/server/internal/upstream"
	"github.com/spotto/server/internal/brand"
)

// normalizePlaceCategory fills in categoryId and the pin color for places
// stored before those fields were written (imported spots never carried
// them), so the app can show the right category icon on the map without a
// destructive re-import. Rows that already have a known categoryId keep it.
func normalizePlaceCategory(m map[string]any) {
	id, _ := m["categoryId"].(string)
	cat, ok := domain.CategoryByID(id)
	if !ok {
		cat, ok = domain.CategoryByID(domain.CategoryForPlaceData(m))
		if !ok {
			return
		}
		m["categoryId"] = cat.ID
	}
	if color, _ := m["color"].(string); color == "" || color == "teal" {
		m["color"] = domain.PinColorForSegment(cat.Segment)
	}
}

// placeJSON flattens Place.Data with id/name/vendorId for the Flutter model,
// plus the place's real current vibe aggregate â€” so the app never needs a
// hardcoded vibe seed even on a place's first load, before anyone in this
// session has checked in.
// logLookupErr logs a best-effort lookup that failed for a reason other
// than "there's nothing there"; the response goes on without that part.
func logLookupErr(what string, err error) {
	if err != nil && !errors.Is(err, postgres.ErrNotFound) {
		log.Printf("%s failed, response sent without it: %v", what, err)
	}
}

func (s *Server) placeJSON(ctx context.Context, p domain.Place) map[string]any {
	var vibe *domain.VibeAggregate
	if v, err := s.Store.VibeAggregate(ctx, p.ID); err == nil {
		vibe = &v
	} else {
		logLookupErr("place: load vibe aggregate (place_id="+p.ID+")", err)
	}
	return s.placeJSONWithVibe(p, vibe)
}

// placeJSONWithVibe is placeJSON with the vibe aggregate already loaded
// (nil = unknown, left out), so lists can fetch every aggregate at once.
func (s *Server) placeJSONWithVibe(p domain.Place, vibe *domain.VibeAggregate) map[string]any {
	m := map[string]any{}
	json.Unmarshal(p.Data, &m)
	delete(m, "apiKey")
	delete(m, "googleApiKey")
	delete(m, "key")
	delete(m, "secret")
	delete(m, "token")
	m["id"] = p.ID
	m["name"] = p.Name
	if p.VendorID != nil {
		m["vendorId"] = *p.VendorID
	}
	normalizePlaceCategory(m)
	if vibe != nil {
		m["vibe"] = *vibe
	}
	s.signMediaRefs(m)
	return m
}

// signMediaRefs walks an already-unmarshaled JSON value in place (maps and
// slices from encoding/json use shared backing storage, so mutating a
// nested map/slice found inside m is visible through m itself) and signs
// every string that looks like a stored "/media/raw/<key>" path â€” cover,
// gallery, promoVideo, nested menu item photos, and anything else future
// fields add, without needing to enumerate each field by name.
func (s *Server) signMediaRefs(v any) {
	switch t := v.(type) {
	case map[string]any:
		for k, child := range t {
			if str, ok := child.(string); ok {
				t[k] = s.signMediaPath(str)
			} else {
				s.signMediaRefs(child)
			}
		}
	case []any:
		for i, child := range t {
			if str, ok := child.(string); ok {
				t[i] = s.signMediaPath(str)
			} else {
				s.signMediaRefs(child)
			}
		}
	}
}

// placesPipeline filters, sorts and pages an already-loaded set of places
// for GET /places when the request filters by category or text or sorts by
// vibe (handlePlaces loads them; places_index.go). The plain nearest-first
// list never comes here: it reads only its page from the database.
func (s *Server) placesPipeline(w http.ResponseWriter, r *http.Request, places []domain.Place, placeMaps []map[string]any) {
	categoryFilter := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("category")))
	searchFilter := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("search")))
	if searchFilter == "" {
		searchFilter = strings.ToLower(strings.TrimSpace(r.URL.Query().Get("q")))
	}

	out := make([]map[string]any, 0, len(placeMaps))
	for _, m := range placeMaps {

		if categoryFilter != "" {
			pCat, _ := m["category"].(string)
			pSub, _ := m["subcategory"].(string)
			if !strings.EqualFold(pCat, categoryFilter) && !strings.EqualFold(pSub, categoryFilter) {
				continue
			}
		}

		if searchFilter != "" {
			pName, _ := m["name"].(string)
			pCat, _ := m["category"].(string)
			pDesc, _ := m["description"].(string)
			pTown, _ := m["town"].(string)
			match := strings.Contains(strings.ToLower(pName), searchFilter) ||
				strings.Contains(strings.ToLower(pCat), searchFilter) ||
				strings.Contains(strings.ToLower(pDesc), searchFilter) ||
				strings.Contains(strings.ToLower(pTown), searchFilter)
			if !match {
				continue
			}
		}

		out = append(out, m)
	}

	lat, latErr := strconv.ParseFloat(r.URL.Query().Get("lat"), 64)
	lng, lngErr := strconv.ParseFloat(r.URL.Query().Get("lng"), 64)
	if (latErr != nil || lngErr != nil) && s.DefaultLocationMirissa {
		lat, lng = 5.9483, 80.4552
		latErr, lngErr = nil, nil
	}
	maxDistStr := r.URL.Query().Get("maxDistanceKm")
	if maxDistStr == "" {
		maxDistStr = r.URL.Query().Get("radiusKm")
	}
	maxDist, maxDistErr := strconv.ParseFloat(maxDistStr, 64)

	if latErr == nil && lngErr == nil {
		s.recordPresence(r, lat, lng)
		type withDist struct {
			m    map[string]any
			dist float64
			has  bool
		}
		withDists := make([]withDist, 0, len(out))
		for _, m := range out {
			pLat, latOk := m["lat"].(float64)
			pLng, lngOk := m["lng"].(float64)
			wd := withDist{m: m}
			if latOk && lngOk && (pLat != 0 || pLng != 0) {
				wd.dist = geo.HaversineKm(lat, lng, pLat, pLng)
				wd.has = true
				if maxDistErr == nil && maxDist > 0 && wd.dist > maxDist {
					continue
				}
				m["distance"] = fmt.Sprintf("%.1f km away", wd.dist)
				m["distanceKm"] = wd.dist
			}
			withDists = append(withDists, wd)
		}
		sort.SliceStable(withDists, func(i, j int) bool {
			if withDists[i].has != withDists[j].has {
				return withDists[i].has
			}
			return withDists[i].dist < withDists[j].dist
		})
		out = make([]map[string]any, len(withDists))
		for i, wd := range withDists {
			out[i] = wd.m
		}
	}

	vibeSort := strings.EqualFold(r.URL.Query().Get("sort"), "vibe")
	if vibeSort {
		radiusKm := 0.0
		if maxDistErr == nil && maxDist > 0 {
			radiusKm = maxDist
		}
		if sorted, ok := s.unifiedVibeSort(r, places, out, lat, lng, latErr == nil && lngErr == nil && (lat != 0 || lng != 0), radiusKm); ok {
			out, vibeSort = sorted, false
		}
	}
	if vibeSort {
		c := auth.FromContext(r.Context())
		var travelStyles, interests []string
		if c.Subject != "" {
			if u, err := s.Store.UserByID(r.Context(), c.Subject); err == nil {
				travelStyles = u.TravelStyle
				interests = u.Interests
			} else {
				logLookupErr("places: load traveller's styles for sorting (user_id="+c.Subject+")", err)
			}
		}
		if sParam := r.URL.Query().Get("styles"); sParam != "" {
			travelStyles = strings.Split(sParam, ",")
		}
		if iParam := r.URL.Query().Get("interests"); iParam != "" {
			interests = strings.Split(iParam, ",")
		}
		placesByID := make(map[string]domain.Place, len(places))
		for _, p := range places {
			placesByID[p.ID] = p
		}
		type withVibe struct {
			m     map[string]any
			score int
		}
		withVibes := make([]withVibe, 0, len(out))
		for _, m := range out {
			id, _ := m["id"].(string)
			score := 70
			if p, ok := placesByID[id]; ok {
				vm := recommend.CalculateVibeMatch(p, travelStyles, interests)
				score = vm.Percentage
				if len(travelStyles) > 0 || len(interests) > 0 {
					m["vibeMatchPercent"] = vm.Percentage
					if vm.Percentage >= 65 {
						m["vibeBadge"] = vm.BadgeLabel
					}
				}
			}
			withVibes = append(withVibes, withVibe{m: m, score: score})
		}
		sort.SliceStable(withVibes, func(i, j int) bool {
			return withVibes[i].score > withVibes[j].score
		})
		out = make([]map[string]any, len(withVibes))
		for i, wv := range withVibes {
			out[i] = wv.m
		}
	}

	// Label the paid places that pass the relevance floor for the sponsored
	// slot (sponsored_slot.go). The list itself stays in organic order:
	// sponsorship never moves a place up a ranked list; clients show the slot
	// apart from it (build spec section 8).
	ApplySponsoredSlot(out, s.sponsoredSlotConfig(r.Context()))

	if offsetStr := r.URL.Query().Get("offset"); offsetStr != "" {
		if offset, err := strconv.Atoi(offsetStr); err == nil && offset > 0 {
			if offset >= len(out) {
				out = []map[string]any{}
			} else {
				out = out[offset:]
			}
		}
	}
	if limit := s.placesLimit(r); limit > 0 && limit < len(out) {
		out = out[:limit]
	}

	writeJSONWithETag(w, r, http.StatusOK, out)
}

func (s *Server) handleSearchPlaces(w http.ResponseWriter, r *http.Request) {
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	if q == "" {
		writeErr(w, http.StatusBadRequest, "Type something to search for.")
		return
	}

	if s.GeminiAPIKey == "" {
		writeErr(w, http.StatusServiceUnavailable, "Smart search isn't available right now. Try the regular search instead.")
		return
	}

	emb, err := s.aiEmbed(r.Context(), aiFeatureSearchEmbed, []string{q})
	if err != nil || len(emb) == 0 {
		if err == nil {
			err = errors.New("embedding service returned no vector")
		}
		writeUpstreamErr(w, http.StatusBadGateway, err, "search places: embed query", "Smart search isn't working right now. Please try again in a moment, or use the regular search.")
		return
	}

	places, err := s.Store.NearestPlaces(r.Context(), emb[0], 0, 0, nil, 200)
	if err != nil {
		storeErr(w, err)
		return
	}

	c := auth.FromContext(r.Context())
	var travelStyles, interests []string
	if c.Subject != "" {
		if u, err := s.Store.UserByID(r.Context(), c.Subject); err == nil {
			travelStyles = u.TravelStyle
			interests = u.Interests
		} else {
			logLookupErr("search places: load traveller's styles for sorting (user_id="+c.Subject+")", err)
		}
	}
	if sParam := r.URL.Query().Get("styles"); sParam != "" {
		travelStyles = strings.Split(sParam, ",")
	}
	if iParam := r.URL.Query().Get("interests"); iParam != "" {
		interests = strings.Split(iParam, ",")
	}

	if out, ok := s.unifiedSearch(r, places, emb[0]); ok {
		writeJSON(w, http.StatusOK, out)
		return
	}

	prefs := recommend.Preferences{
		TravelStyles:   travelStyles,
		Interests:      interests,

		QueryEmbedding: emb[0],
	}

	scored := recommend.Rank(places, prefs, "")
	
	limit := 10
	if len(scored) < limit {
		limit = len(scored)
	}
	
	out := make([]map[string]any, 0, limit)
	for i := 0; i < limit; i++ {
		// Only include places with a positive semantic match (> 0.5)
		if scored[i].Score <= 0.5 {
			continue
		}
		m := s.placeJSON(r.Context(), scored[i].Place)
		m["semanticScore"] = scored[i].Score
		m["matchReasons"] = scored[i].Reasons
		if scored[i].VibeMatch.Percentage >= 65 && (len(travelStyles) > 0 || len(interests) > 0) {
			m["vibeMatchPercent"] = scored[i].VibeMatch.Percentage
			m["vibeBadge"] = scored[i].VibeMatch.BadgeLabel
		}
		if scored[i].VibeSummary != "" {
			m["vibeSummary"] = scored[i].VibeSummary
		}
		out = append(out, m)
	}

	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handlePlace(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	p, err := s.Store.PlaceByID(r.Context(), id)
	mergedFrom := ""
	if errors.Is(err, postgres.ErrNotFound) {
		// An admin merged this duplicate into another spot: old links,
		// saved trips and shares open the spot that stayed.
		if target, terr := s.Store.MergedPlaceTarget(r.Context(), id); terr == nil {
			p, err = s.Store.PlaceByID(r.Context(), target)
			mergedFrom = id
		} else {
			logLookupErr("place: look up merged place (place_id="+id+")", terr)
		}
	}
	if err != nil {
		storeErr(w, err)
		return
	}
	m := s.placeJSON(r.Context(), p)
	if mergedFrom != "" {
		m["mergedFrom"] = mergedFrom
	}
	// Only the single-place fetch looks up the caller's own latest vibe
	// check-in, not the bulk handlePlaces list above â€” same "don't N+1 the
	// list" reasoning as enrichWithPlaceDetails below.
	if mine, err := s.Store.MyLatestVibeCheckin(r.Context(), p.ID, auth.FromContext(r.Context()).Subject); err == nil {
		m["myVibe"] = mine
	} else {
		logLookupErr("place: load my vibe check-in (place_id="+p.ID+")", err)
	}
	if subs, err := s.Store.PlaceSubRatings(r.Context(), p.ID); err == nil && len(subs) > 0 {
		m["subRatings"] = subs
	} else {
		logLookupErr("place: load sub-ratings (place_id="+p.ID+")", err)
	}
	if g, err := s.Store.GuestRatings(r.Context(), []string{p.ID}); err == nil {
		if gr, ok := g[p.ID]; ok {
			m["guestRating"] = gr
		}
	} else {
		logLookupErr("place: load guest rating (place_id="+p.ID+")", err)
	}
	// A vendor's complete modes (vendor_modes.go), with activeNow in Sri
	// Lanka time. Places without a vendor, or vendors who haven't set
	// modes up yet, get an empty list.
	m["vendorModes"] = []vendorModeView{}
	if p.VendorID != nil {
		if modes, err := s.placeModesJSON(r.Context(), *p.VendorID, time.Now()); err == nil {
			m["vendorModes"] = modes
		} else {
			logLookupErr("place: load vendor modes (place_id="+p.ID+")", err)
		}
	}
	// Only the single-place fetch enriches with live Places details, not
	// the bulk handlePlaces list above â€” Google bills per Details call, so
	// this only runs for the one place a traveller actually opened.
	s.enrichWithPlaceDetails(r.Context(), m)
	writeJSON(w, http.StatusOK, m)
}

// enrichWithPlaceDetails backfills phone/website/wheelchairAccessible/
// priceLevel from a live (cached) Google Places Details lookup â€” only for
// places actually imported from Google (data.source == "google_places"
// with a data.sourceId), and only into fields that are still empty/zero,
// so a curated business's real vendor-entered contact info can never be
// clobbered. Best-effort: any failure (no API key configured, Google
// error, etc.) just leaves the place as-is instead of failing the request.
func (s *Server) enrichWithPlaceDetails(ctx context.Context, m map[string]any) {
	if s.GooglePlacesAPIKey == "" {
		return
	}
	if source, _ := m["source"].(string); source != "google_places" {
		return
	}
	sourceID, _ := m["sourceId"].(string)
	if sourceID == "" {
		return
	}

	details, err := s.getOrFetchPlaceDetails(ctx, sourceID)
	if err != nil {
		log.Printf("placedetails: fetch failed, place shown without live details (google_place_id=%s): %v", sourceID, err)
		return
	}

	contact, _ := m["contact"].(map[string]any)
	if contact == nil {
		contact = map[string]any{}
	}
	if phone, _ := contact["phone"].(string); phone == "" && details.Phone != "" {
		contact["phone"] = details.Phone
	}
	if website, _ := contact["website"].(string); website == "" && details.Website != "" {
		contact["website"] = details.Website
	}
	if len(contact) > 0 {
		m["contact"] = contact
	}

	if details.WheelchairAccessible != nil {
		m["wheelchairAccessible"] = *details.WheelchairAccessible
	}
	if priceLevel, _ := m["priceLevel"].(string); priceLevel == "" && details.PriceLevel != "" {
		m["priceLevel"] = details.PriceLevel
	}
}

// getOrFetchPlaceDetails is the three-tier cache path for Places Details:
// in-memory cache, then the Postgres-backed cache (survives a process
// restart, e.g. every deploy), and only then a real paid Google call â€”
// mirrors getOrFetchWeather in weather.go.
func (s *Server) getOrFetchPlaceDetails(ctx context.Context, googlePlaceID string) (*placedetails.Details, error) {
	if cached, ok := s.PlaceDetailsCache.Get(googlePlaceID); ok {
		return cached, nil
	}

	if raw, ok, err := s.Store.GetPlaceDetailsCache(ctx, googlePlaceID); err != nil {
		log.Printf("placedetails: read persisted cache for %s: %v", googlePlaceID, err)
	} else if ok {
		var cached placedetails.Details
		if err := json.Unmarshal(raw, &cached); err == nil {
			s.PlaceDetailsCache.Set(googlePlaceID, &cached)
			return &cached, nil
		} else {
			log.Printf("placedetails: persisted cache for %s can't be read, fetching fresh: %v", googlePlaceID, err)
		}
	}

	fresh, err := placedetails.Fetch(ctx, s.GooglePlacesAPIKey, googlePlaceID)
	if err != nil {
		// ScrubURL: a Places request can carry the API key in its URL.
		return nil, fmt.Errorf("fetch google place details: %w", upstream.ScrubURL(err))
	}
	s.PlaceDetailsCache.Set(googlePlaceID, fresh)
	if raw, err := json.Marshal(fresh); err != nil {
		log.Printf("placedetails: marshal cache for %s: %v", googlePlaceID, err)
	} else if err := s.Store.SetPlaceDetailsCache(ctx, googlePlaceID, raw, time.Now().Add(placedetails.TTL)); err != nil {
		log.Printf("placedetails: persist cache for %s: %v", googlePlaceID, err)
	}
	return fresh, nil
}

// handlePlacePhotos returns the traveller-contributed photos for a place
// (media owned by the place with role "contrib") â€” kept off the main /places
// payload to avoid an N+1, fetched lazily by the place detail sheet.
func (s *Server) handlePlacePhotos(w http.ResponseWriter, r *http.Request) {
	all, err := s.Store.MediaByOwner(r.Context(), "place", chi.URLParam(r, "id"))
	if err != nil {
		storeErr(w, err)
		return
	}
	out := []domain.Media{}
	for _, m := range all {
		if m.Role == "contrib" {
			out = append(out, m)
		}
	}
	writeJSON(w, http.StatusOK, s.signMediaList(out))
}

// handleOfferView records one real traveller impression of an offer's deal
// card â€” called once per render (not per rebuild) from the Flutter app.
func (s *Server) handleOfferView(w http.ResponseWriter, r *http.Request) {
	offerID := chi.URLParam(r, "id")
	if err := s.Store.IncrementOfferViews(r.Context(), offerID); err != nil {
		storeErr(w, err)
		return
	}
	// offers.views is an all-time counter; the event gives the view a date
	// for the vendor's weekly numbers. Best effort: the count above already
	// succeeded, so a failure here shouldn't fail the request.
	if err := s.Store.RecordOfferView(r.Context(), offerID, auth.FromContext(r.Context()).Subject); err != nil {
		log.Printf("offer view: record view event failed (offer_id=%s): %v", offerID, err)
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// vibeCheckinGeofenceMeters bounds how close a traveller must be to a place
// to rate its vibe. This is collected for future vibe-based recommendation
// analytics â€” a rating submitted from anywhere would poison that, so it's
// enforced here server-side, not just hidden client-side.
const vibeCheckinGeofenceMeters = 150.0

// vibeCheckinCooldown is the minimum gap between one traveller's check-ins
// for the same place â€” check-ins are otherwise unlimited (see
// handleVibeCheckin's doc comment), so without this a traveller standing at
// a place could resubmit every request and effectively overwrite the
// aggregate at will.
const vibeCheckinCooldown = 15 * time.Minute

// handleVibeCheckin records one traveller's vibe snapshot for a place.
// Within vibeCheckinCooldown (15 minutes), subsequent ratings update the active
// check-in row so travellers can refine ratings across dimensions without 429 lockouts.
// Outside the cooldown window, a new check-in row is inserted for the new visit.
func (s *Server) handleVibeCheckin(w http.ResponseWriter, r *http.Request) {
	c := auth.FromContext(r.Context())
	placeID := chi.URLParam(r, "id")
	var req struct {
		Productive int     `json:"productive"`
		Loud       int     `json:"loud"`
		Crowded    int     `json:"crowded"`
		Lat        float64 `json:"lat"`
		Lng        float64 `json:"lng"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	// 0 stays valid — the "not yet rated" sentinel for whichever dimension
	// wasn't part of this particular tap (see VibeCheckInsNotifier.rate());
	// 1-5 are the real ratings.
	if req.Productive < 0 || req.Productive > 5 || req.Loud < 0 || req.Loud > 5 || req.Crowded < 0 || req.Crowded > 5 {
		writeErr(w, http.StatusBadRequest, "Each vibe rating must be from 0 to 5.")
		return
	}
	place, err := s.Store.PlaceByID(r.Context(), placeID)
	if err != nil {
		storeErr(w, err)
		return
	}
	var loc struct {
		Lat float64 `json:"lat"`
		Lng float64 `json:"lng"`
	}
	if err := json.Unmarshal(place.Data, &loc); err != nil && len(place.Data) > 0 {
		log.Printf("vibe check-in: place data can't be read, distance check skipped (place_id=%s): %v", placeID, err)
	}
	if s.IsProduction && (loc.Lat != 0 || loc.Lng != 0) && geo.HaversineKm(req.Lat, req.Lng, loc.Lat, loc.Lng)*1000 > vibeCheckinGeofenceMeters {
		writeErr(w, http.StatusForbidden, "You're too far from this place to rate its vibe. Try again when you're there.")
		return
	}
	vibeCheckin, err := s.Store.UpsertVibeCheckin(r.Context(), placeID, c.Subject, req.Productive, req.Loud, req.Crowded, vibeCheckinCooldown)
	if err != nil {
		writeInternalErr(w, err, "vibe check-in: save place="+placeID)
		return
	}
	vibe, err := s.Store.VibeAggregate(r.Context(), placeID)
	if err != nil {
		writeInternalErr(w, err, "vibe check-in: load aggregate place="+placeID)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"placeId": placeID,
		"vibe":    vibe,
		"myVibe":  vibeCheckin,
	})
}

func (s *Server) handlePlaceReviews(w http.ResponseWriter, r *http.Request) {
	reviews, err := s.Store.ReviewsByPlace(r.Context(), chi.URLParam(r, "id"))
	if err != nil {
		storeErr(w, err)
		return
	}
	if reviews == nil {
		reviews = []domain.Review{}
	}
	// Attach each review's photos in one batch query.
	ids := make([]string, len(reviews))
	for i, rv := range reviews {
		ids[i] = rv.ID
	}
	photos, err := s.Store.ReviewPhotos(r.Context(), ids)
	logLookupErr("place reviews: load review photos", err)
	if err == nil {
		for i := range reviews {
			list := photos[reviews[i].ID]
			for j := range list {
				list[j].URL = s.signMediaPath(list[j].URL)
				if list[j].ThumbKey != "" && s.Media != nil {
					list[j].ThumbURL = s.signMediaPath(s.Media.PublicURL(list[j].ThumbKey))
				}
			}
			reviews[i].Photos = list
		}
	}
	writeJSON(w, http.StatusOK, reviews)
}

func isSafeSubRatingKey(k string) bool {
	if len(k) == 0 || len(k) > 32 || k[0] < 'a' || k[0] > 'z' {
		return false
	}
	for i := 1; i < len(k); i++ {
		c := k[i]
		if !((c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == '_') {
			return false
		}
	}
	return true
}

// handleCreateReview is idempotent per traveller+place (submitting again
// edits your existing review). Ratings of 1-2 count against the vendor for
// the admin map's red-flag threshold.
func (s *Server) handleCreateReview(w http.ResponseWriter, r *http.Request) {
	c := auth.FromContext(r.Context())
	placeID := chi.URLParam(r, "id")
	var req struct {
		Rating     int            `json:"rating"`
		SubRatings map[string]int `json:"subRatings"`
		Text       string         `json:"text"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	if req.Rating < 1 || req.Rating > 5 {
		writeErr(w, http.StatusBadRequest, "Choose a rating from 1 to 5 stars.")
		return
	}
	var cleanSub map[string]int
	if len(req.SubRatings) > 10 {
		writeErr(w, http.StatusBadRequest, "Too many extra ratings (10 at most).")
		return
	}
	if len(req.SubRatings) > 0 {
		cleanSub = make(map[string]int, len(req.SubRatings))
		for k, val := range req.SubRatings {
			key := strings.ToLower(strings.TrimSpace(k))
			if len(key) == 0 || len(key) > 32 || !isSafeSubRatingKey(key) || val < 1 || val > 5 {
				writeErr(w, http.StatusBadRequest, "One of the extra ratings isn't valid. Each one needs a 1 to 5 star rating.")
				return
			}
			cleanSub[key] = val
		}
	}
	req.Text = sanitizeText(req.Text, 2000)
	if !validateTextLength(w, "Review text", req.Text, 2000) {
		return
	}
	place, err := s.Store.PlaceByID(r.Context(), placeID)
	if err != nil {
		storeErr(w, err)
		return
	}
	review := domain.Review{
		ID:          newID("rev"),
		PlaceID:     place.ID,
		VendorID:    place.VendorID,
		TravellerID: c.Subject,
		Rating:      req.Rating,
		SubRatings:  cleanSub,
		Text:        req.Text,
		CreatedAt:   time.Now(),
	}
	if err := s.Store.UpsertReview(r.Context(), review); err != nil {
		writeInternalErr(w, err, "save review place="+placeID)
		return
	}
	if place.VendorID != nil {
		if err := s.TriggerReviewNotification(context.WithoutCancel(r.Context()), *place.VendorID, "A guest", req.Rating); err != nil {
			log.Printf("review: vendor notification failed (vendor_id=%s place_id=%s): %v", *place.VendorID, placeID, err)
		}
	}
	// On edit, ON CONFLICT kept the original row's id â€” return the real
	// stored id so the client attaches photos to the right review.
	if id, err := s.Store.ReviewIDForTravellerPlace(r.Context(), c.Subject, placeID); err == nil {
		review.ID = id
	} else {
		logLookupErr("review: load stored review id (place_id="+placeID+")", err)
	}
	if place.VendorID != nil { // email_lifecycle_send.go: once per review, edits send nothing
		s.emailVendorNewReview(context.WithoutCancel(r.Context()), *place.VendorID, review.ID, req.Rating, req.Text)
	}
	writeJSON(w, http.StatusCreated, review)
}

func (s *Server) handleCheckin(w http.ResponseWriter, r *http.Request) {
	c := auth.FromContext(r.Context())
	var req struct {
		PlaceID string `json:"placeId"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	if req.PlaceID == "" {
		writeErr(w, http.StatusBadRequest, "Say which place you're checking in to.")
		return
	}
	if err := s.Store.AddCheckin(r.Context(), req.PlaceID, c.Subject); err != nil {
		writeInternalErr(w, err, "check-in: save place="+req.PlaceID)
		return
	}
	// The updated quest comes back with the check-in, and this is where a
	// completion gets recorded the moment the goal is reached.
	quest, _, err := s.questStatus(r.Context(), c.Subject)
	if err != nil {
		log.Printf("check-in: load quest status failed, check-in saved without quest (user_id=%s): %v", c.Subject, err)
		writeJSON(w, http.StatusCreated, map[string]any{"status": "ok"})
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"status": "ok", "quest": quest})
}

func (s *Server) handleGetQuest(w http.ResponseWriter, r *http.Request) {
	c := auth.FromContext(r.Context())
	quest, _, err := s.questStatus(r.Context(), c.Subject)
	if err != nil {
		writeInternalErr(w, err, "get quest user="+c.Subject)
		return
	}
	writeJSON(w, http.StatusOK, quest)
}

// The quest used on a day nothing is scheduled. Kept in step with the
// backfill in migration 037_quest_completions.sql.
const (
	fallbackQuestGoal   = 5
	fallbackQuestReward = "Mystery Reward"
)

// questDayUTC is the quest day for t ('YYYY-MM-DD', UTC) and when it began.
func questDayUTC(t time.Time) (string, time.Time) {
	u := t.UTC()
	start := time.Date(u.Year(), u.Month(), u.Day(), 0, 0, 0, 0, time.UTC)
	return start.Format("2006-01-02"), start
}

// questStatus is a traveller's quest for today, as the server records it.
// The first time their progress reaches the goal it saves a
// quest_completions row, so admins and the day's sponsor can see who
// finished — "complete" is never left to the client to decide. The schedule
// is nil on a day with no sponsored quest.
func (s *Server) questStatus(ctx context.Context, travellerID string) (domain.DailyQuest, *domain.QuestSchedule, error) {
	today, dayStart := questDayUTC(time.Now())
	progress, err := s.Store.GetDailyQuestProgress(ctx, travellerID, dayStart)
	if err != nil {
		return domain.DailyQuest{}, nil, fmt.Errorf("quest progress: %w", err)
	}
	var schedule *domain.QuestSchedule
	sched, err := s.Store.GetQuestSchedule(ctx, today)
	switch {
	case err == nil:
		schedule = &sched
	case !errors.Is(err, postgres.ErrNotFound):
		return domain.DailyQuest{}, nil, fmt.Errorf("quest schedule %s: %w", today, err)
	}

	quest := domain.DailyQuest{
		Goal:              fallbackQuestGoal,
		Progress:          progress,
		RewardDescription: fallbackQuestReward,
		SponsorName:       brand.Name,
		SponsorID:         "system",
		Date:              today,
	}
	var vendorID *string
	if schedule != nil {
		quest.Goal = schedule.Goal
		quest.RewardDescription = schedule.RewardDescription
		quest.SponsorName = schedule.SponsorName
		quest.SponsorID = schedule.VendorID
		vendorID = &schedule.VendorID
	}
	quest.IsComplete = progress >= quest.Goal
	if !quest.IsComplete {
		return quest, schedule, nil
	}

	completedAt, err := s.Store.RecordQuestCompletion(ctx, domain.QuestCompletion{
		TravellerID: travellerID, Date: today, VendorID: vendorID,
		Goal: quest.Goal, RewardDescription: quest.RewardDescription,
	})
	if err != nil {
		return domain.DailyQuest{}, nil, fmt.Errorf("record quest completion: %w", err)
	}
	quest.CompletedAt = &completedAt
	if quest.RedeemedAt, err = s.Store.QuestClaimedAt(ctx, travellerID, today); err != nil {
		return domain.DailyQuest{}, nil, fmt.Errorf("quest claim lookup: %w", err)
	}
	return quest, schedule, nil
}

// handleCreateClaim issues a unique single-use SPOTTO code, one per
// traveller per deal (re-claiming returns the existing unused code; see
// Store.ClaimOnce). A deal's coupon limit and hours are enforced here.
func (s *Server) handleCreateClaim(w http.ResponseWriter, r *http.Request) {
	c := auth.FromContext(r.Context())
	var req struct {
		PlaceID    string `json:"placeId"`
		OfferID    string `json:"offerId,omitempty"`
		OfferLabel string `json:"offerLabel"`
		OfferValue string `json:"offerValue"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	if req.PlaceID == "" {
		writeErr(w, http.StatusBadRequest, "Say which place the deal is at.")
		return
	}

	place, err := s.Store.PlaceByID(r.Context(), req.PlaceID)
	if err != nil {
		storeErr(w, err)
		return
	}

	now := time.Now()
	claim := domain.Claim{
		ID:          newID("clm"),
		PlaceID:     place.ID,
		OfferLabel:  req.OfferLabel,
		OfferValue:  req.OfferValue,
		VendorID:    place.VendorID,
		TravellerID: c.Subject,
		Status:      domain.ClaimClaimed,
		ClaimedAt:   now,
	}
	offerLimit := 0
	// Resolve offerId defensively â€” never fail the claim over a bad/stale
	// id; offerLabel/offerValue keep working exactly as before this field
	// existed either way.
	if req.OfferID != "" {
		o, err := s.Store.OfferByID(r.Context(), req.OfferID)
		logLookupErr("claim: load offer (offer_id="+req.OfferID+")", err)
		if err == nil &&
			place.VendorID != nil && o.VendorID == *place.VendorID {
			// A known offer has to be on now: a scheduled deal can't be
			// claimed early, nor an ended one late.
			// Daily hours count too (a 2-5 PM deal can't be claimed at 6).
			if problem := offerClaimableNow(o, now); problem != "" {
				writeJSON(w, http.StatusConflict, map[string]string{"error": problem, "code": "offer_not_live"})
				return
			}
			// A reserve-to-unlock deal comes with a booking of its
			// service, not from a direct claim.
			if offerUnlocksWithBooking(o) {
				writeJSON(w, http.StatusConflict, map[string]string{
					"error":     "Reserve to unlock this deal. You'll get the code with your booking.",
					"code":      "reservation_required",
					"serviceId": *o.ServiceID,
				})
				return
			}
			claim.OfferID = &o.ID
			// The coupon stops working when this window ends, and a
			// per-day limit counts this day's window only.
			claim.ExpiresAt = o.CouponExpiry(now)
			claim.PeriodStart = o.CouponPeriodStart(now)
			offerLimit = o.Limit
		}
	}
	// The checks above are a fast path. ClaimOnce repeats them under a lock
	// so parallel taps get one code and the offer's limit holds. Retry only
	// on the rare code collision (unique index on code).
	for range 5 {
		claim.Code = newClaimCode()
		claim.Token = newCouponToken()
		got, created, err := s.Store.ClaimOnce(r.Context(), claim, offerLimit)
		switch {
		case err == nil && created:
			if place.VendorID != nil {
				if err := s.TriggerClaimNotification(context.WithoutCancel(r.Context()), *place.VendorID, "A guest", req.OfferLabel); err != nil {
					log.Printf("claim: vendor notification failed (vendor_id=%s place_id=%s): %v", *place.VendorID, place.ID, err)
				}
			}
			got.PlaceName = place.Name
			writeJSON(w, http.StatusCreated, couponFor(got, now))
			return
		case err == nil:
			writeJSON(w, http.StatusOK, couponFor(got, now))
			return
		case errors.Is(err, postgres.ErrClaimRedeemed):
			if claim.OfferID != nil {
				writeErr(w, http.StatusBadRequest, "You've already used this deal.")
			} else {
				writeErr(w, http.StatusBadRequest, "You've already redeemed an offer at this spot.")
			}
			return
		case errors.Is(err, postgres.ErrOfferLimitReached):
			if claim.PeriodStart != nil {
				writeErrCode(w, http.StatusBadRequest, "coupons_gone", "Today's coupons for this deal are all taken. Try again tomorrow.")
			} else {
				writeErrCode(w, http.StatusBadRequest, "coupons_gone", "This deal has reached its claim limit.")
			}
			return
		case !postgres.IsUniqueViolation(err):
			storeErr(w, err)
			return
		}
	}
	writeInternalErr(w, errors.New("5 claim code collisions in a row"), "claim: allocate coupon code place="+place.ID)
}

func (s *Server) handleMyClaims(w http.ResponseWriter, r *http.Request) {
	c := auth.FromContext(r.Context())
	claims, err := s.Store.ClaimsByTraveller(r.Context(), c.Subject)
	if err != nil {
		storeErr(w, err)
		return
	}
	// A deal code from a booking that was cancelled, expired or marked a
	// no-show no longer works, so it isn't shown.
	dead, err := s.Store.DeadBookingClaimIDs(r.Context(), c.Subject)
	if err != nil {
		storeErr(w, err)
		return
	}
	now := time.Now()
	active := make([]travellerCoupon, 0, len(claims))
	for _, clm := range claims {
		// A coupon past the end of its window no longer works (the
		// offer_schedules job marks it expired within a minute).
		if clm.ExpiresAt != nil && !now.Before(*clm.ExpiresAt) {
			continue
		}
		if clm.Status == domain.ClaimClaimed && !dead[clm.ID] {
			active = append(active, couponFor(clm, now))
		}
	}
	writeJSON(w, http.StatusOK, active)
}

// travellerCoupon is a claimed coupon as its own traveller sees it: the
// claim plus the QR token only they are sent, with status "expired" once
// its window has ended (before the scheduler gets to it).
type travellerCoupon struct {
	domain.Claim
	Token string `json:"token,omitempty"`
}

func couponFor(c domain.Claim, now time.Time) travellerCoupon {
	if c.Status == domain.ClaimClaimed && c.ExpiresAt != nil && !now.Before(*c.ExpiresAt) {
		c.Status = domain.ClaimExpired
	}
	return travellerCoupon{Claim: c, Token: c.Token}
}

// handleMyClaim is one of the caller's own coupons, for the coupon screen
// to see when staff have scanned it (status "redeemed": confirmed).
func (s *Server) handleMyClaim(w http.ResponseWriter, r *http.Request) {
	c := auth.FromContext(r.Context())
	clm, err := s.Store.ClaimByID(r.Context(), chi.URLParam(r, "id"))
	if err != nil && !errors.Is(err, postgres.ErrNotFound) {
		writeInternalErr(w, err, "load my coupon "+chi.URLParam(r, "id"))
		return
	}
	if err != nil || clm.TravellerID != c.Subject {
		writeErr(w, http.StatusNotFound, "That coupon couldn't be found.")
		return
	}
	writeJSON(w, http.StatusOK, couponFor(clm, time.Now()))
}

func (s *Server) handleClaimStatus(w http.ResponseWriter, r *http.Request) {
	code := chi.URLParam(r, "code")
	code = strings.ToUpper(strings.TrimSpace(code))
	if code == "" {
		writeErr(w, http.StatusBadRequest, "Enter the coupon code.")
		return
	}
	claim, err := s.Store.ClaimByCode(r.Context(), code)
	if errors.Is(err, postgres.ErrNotFound) {
		writeErr(w, http.StatusNotFound, "That coupon code wasn't found. Check it and try again.")
		return
	}
	if err != nil {
		storeErr(w, err)
		return
	}
	status := claim.Status
	if status == domain.ClaimClaimed && claim.ExpiresAt != nil && !time.Now().Before(*claim.ExpiresAt) {
		status = domain.ClaimExpired
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"code":       claim.Code,
		"status":     status,
		"redeemedAt": claim.RedeemedAt,
		"expiresAt":  claim.ExpiresAt,
	})
}

// groupMember is the resolved-profile shape the trip-invite sheet and
// group map markers need â€” never expose the full domain.User (password
// hash, TOTP fields). Lat/Lng are only set when the member has opted into
// share_location AND reported a position in the last 15 minutes, and only
// for members who listed the caller back (see handleGetGroup).
type groupMember struct {
	ID    string   `json:"id"`
	Name  string   `json:"name"`
	Email string   `json:"email"`
	Lat   *float64 `json:"lat,omitempty"`
	Lng   *float64 `json:"lng,omitempty"`
}

// groupResp adds resolved member profiles alongside the raw memberIds, so
// the app doesn't need a separate round trip (or fake local contacts) to
// show who's actually in the group.
type groupResp struct {
	domain.Group
	Members []groupMember `json:"members"`
}

func (s *Server) handleGetGroup(w http.ResponseWriter, r *http.Request) {
	c := auth.FromContext(r.Context())
	g, err := s.Store.GroupByOwner(r.Context(), c.Subject)
	if errors.Is(err, postgres.ErrNotFound) {
		writeJSON(w, http.StatusOK, nil)
		return
	}
	if err != nil {
		storeErr(w, err)
		return
	}
	users, err := s.Store.UsersByIDs(r.Context(), g.MemberIDs)
	if err != nil {
		writeInternalErr(w, err, "group: load members owner="+g.OwnerID)
		return
	}
	// Anyone can list anyone in their group, so a member's email and live
	// position are only shared when they listed the caller back and kept
	// "visible to group" on. Otherwise the caller sees just the name, which
	// the nearby list already showed them.
	mutual, err := s.Store.GroupMutualMembers(r.Context(), c.Subject, g.MemberIDs)
	if err != nil {
		writeInternalErr(w, err, "group: load mutual members owner="+g.OwnerID)
		return
	}
	members := make([]groupMember, 0, len(users))
	for _, u := range users {
		m := groupMember{ID: u.ID, Name: u.Name}
		if mutual[u.ID] && u.VisibleToGroup {
			m.Email = u.Email
			fresh := u.LocationUpdatedAt != nil && time.Since(*u.LocationUpdatedAt) < 15*time.Minute
			if u.ShareLocation && fresh {
				m.Lat, m.Lng = u.Lat, u.Lng
			}
		}
		members = append(members, m)
	}
	writeJSON(w, http.StatusOK, groupResp{Group: g, Members: members})
}

// handlePutGroup saves the caller's group. The code keys the live-location
// socket, so a code another group already uses (older app builds gave
// everyone the same sample code) or an empty one is swapped for a fresh
// one, which the response carries back to the app.
func (s *Server) handlePutGroup(w http.ResponseWriter, r *http.Request) {
	c := auth.FromContext(r.Context())
	var g domain.Group
	if !readJSON(w, r, &g) {
		return
	}
	g.OwnerID = c.Subject
	scrubSampleGroup(&g)
	for attempt := 0; ; attempt++ {
		taken := g.Code == ""
		if !taken {
			var err error
			if taken, err = s.Store.GroupCodeTaken(r.Context(), g.Code, g.OwnerID); err != nil {
				writeInternalErr(w, err, "group: check code taken owner="+g.OwnerID)
				return
			}
		}
		if taken {
			g.Code = newGroupCode()
		}
		err := s.Store.UpsertGroup(r.Context(), g)
		if err == nil {
			break
		}
		// Another group took the same code between the check and the
		// write — try once more with a new one.
		if !postgres.IsUniqueViolation(err) || attempt > 0 {
			writeInternalErr(w, err, "group: save owner="+g.OwnerID)
			return
		}
		g.Code = ""
	}
	writeJSON(w, http.StatusOK, g)
}

// Older app builds still send their made-up sample group (see migration
// 047): its name, its shared code and its pretend members.
var sampleGroupMembers = map[string]bool{"mia": true, "theo": true, "ines": true, "kai": true, "sofia": true, "noah": true}

func scrubSampleGroup(g *domain.Group) {
	if g.Code == "WLG-4K2" {
		g.Code = ""
	}
	if g.Name == "Weligama Crew" {
		g.Name = brand.Name + " Crew"
	}
	members := make([]string, 0, len(g.MemberIDs))
	for _, id := range g.MemberIDs {
		if !sampleGroupMembers[id] {
			members = append(members, id)
		}
	}
	g.MemberIDs = members
}

// handleUpdateMyLocation records the caller's current position for the
// nearby-travellers feature. Requires share_location to already be on
// (via PUT /me/privacy) â€” reporting a position you haven't consented to
// share would defeat the point of the toggle.
func (s *Server) handleUpdateMyLocation(w http.ResponseWriter, r *http.Request) {
	c := auth.FromContext(r.Context())
	u, err := s.Store.UserByID(r.Context(), c.Subject)
	if err != nil {
		storeErr(w, err)
		return
	}
	if !u.ShareLocation {
		writeErrCode(w, http.StatusForbidden, "location_sharing_off", "Turn on location sharing in your privacy settings first.")
		return
	}
	var req struct {
		Lat float64 `json:"lat"`
		Lng float64 `json:"lng"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	if req.Lat < -90 || req.Lat > 90 || req.Lng < -180 || req.Lng > 180 {
		writeErr(w, http.StatusBadRequest, "The location is out of range (lat -90 to 90, lng -180 to 180).")
		return
	}
	if err := s.Store.UpdateUserLocation(r.Context(), u.ID, req.Lat, req.Lng); err != nil {
		writeInternalErr(w, err, "update my location user="+u.ID)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// handleNearbyTravellers requires the caller to be opted in AND have a
// recent position of their own â€” seeing others without being visible
// yourself would be a one-way surveillance pattern this deliberately avoids.
func (s *Server) handleNearbyTravellers(w http.ResponseWriter, r *http.Request) {
	c := auth.FromContext(r.Context())
	u, err := s.Store.UserByID(r.Context(), c.Subject)
	if err != nil {
		storeErr(w, err)
		return
	}
	if !u.ShareLocation || u.Lat == nil || u.Lng == nil {
		writeErrCode(w, http.StatusForbidden, "location_sharing_off", "Turn on location sharing and share your position first to see who's nearby.")
		return
	}
	radiusKm := 5.0
	if v := r.URL.Query().Get("radiusKm"); v != "" {
		if parsed, err := strconv.ParseFloat(v, 64); err == nil && parsed > 0 {
			radiusKm = parsed
		}
	}
	if radiusKm > 50 {
		radiusKm = 50 // don't let this become a whole-country query
	}
	nearby, err := s.Store.NearbyTravellers(r.Context(), u.ID, *u.Lat, *u.Lng, radiusKm)
	if err != nil {
		writeInternalErr(w, err, "nearby travellers user="+u.ID)
		return
	}
	writeJSON(w, http.StatusOK, nearby)
}

// handleListTrips returns all saved trips for the authenticated traveler.
func (s *Server) handleListTrips(w http.ResponseWriter, r *http.Request) {
	c := auth.FromContext(r.Context())
	trips, err := s.Store.TripsByOwner(r.Context(), c.Subject)
	if err != nil {
		storeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, trips)
}

// handleSaveTrip saves or updates a traveler's trip itinerary.
func (s *Server) handleSaveTrip(w http.ResponseWriter, r *http.Request) {
	c := auth.FromContext(r.Context())
	var trip domain.Trip
	if !readJSON(w, r, &trip) {
		return
	}
	trip.OwnerID = c.Subject
	trip.UpdatedAt = time.Now().UTC()
	if err := s.Store.UpsertTrip(r.Context(), trip); err != nil {
		storeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, trip)
}
