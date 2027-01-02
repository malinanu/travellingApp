package httpapi

// Live Google place photos. Google's Places terms let Spotto store a
// place's ID but not its photos, so a spot with no photo of its own (from
// the vendor or the team) gets a Google photo looked up fresh, only when a
// traveller opens its card. The answer is never cached anywhere: the
// response says no-store, the image address is Google's own short-lived
// one, and the app shows it from memory with the author's credit.

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/spotto/server/internal/googleplaces"
	"github.com/spotto/server/internal/rkeys"
)

// googlePhotoMaxWidth is the size asked of Google: wide enough for the
// spot card header on a tablet, small enough to load quickly.
const googlePhotoMaxWidth = 1000

// googlePhotoState holds the per-process fallback for the daily cap when
// Redis isn't there. Its zero value is ready to use.
type googlePhotoState struct {
	mu    sync.Mutex
	day   string
	count int64
}

func googlePhotoKey(day string) string { return rkeys.K("googlephoto", "day", day) } // same key takeDailyLookup builds

// takeGooglePhoto counts one live photo lookup against today's cap
// (GOOGLE_PHOTO_DAILY_CAP, UTC days, shared through Redis) and reports
// whether it may go ahead. A cap of 0 turns live Google photos off.
func (s *Server) takeGooglePhoto(ctx context.Context) bool {
	return s.takeDailyLookup(ctx, &s.googlePhotos, "googlephoto", s.GooglePhotoDailyCap)
}

// takeDailyLookup counts one paid Google lookup against a per-UTC-day
// cap, shared through Redis under spotto:<name>:day:<date>, with st as
// the per-process fallback when Redis isn't there. A limit of 0 or less
// lets nothing through.
func (s *Server) takeDailyLookup(ctx context.Context, st *googlePhotoState, name string, limit int) bool {
	if limit <= 0 {
		return false
	}
	day := time.Now().UTC().Format("2006-01-02")
	if s.Cache != nil && s.Cache.IsRedis() {
		cctx, cancel := context.WithTimeout(ctx, sharedStoreTimeout)
		n, err := s.Cache.IncrWithWindow(cctx, rkeys.K(name, "day", day), 26*time.Hour)
		cancel()
		if err == nil {
			return n <= int64(limit)
		}
	}
	st.mu.Lock()
	defer st.mu.Unlock()
	if st.day != day {
		st.day, st.count = day, 0
	}
	st.count++
	return st.count <= int64(limit)
}

// placeHasOwnPhoto reports whether a spot already shows a vendor or team
// photo, in which case Google's is never fetched.
func placeHasOwnPhoto(data map[string]any) bool {
	if c, _ := data["cover"].(string); strings.TrimSpace(c) != "" {
		return true
	}
	if g, _ := data["gallery"].([]any); len(g) > 0 {
		return true
	}
	return false
}

// handlePlaceGooglePhoto answers GET /places/{id}/google-photo, which the
// app calls only as the spot's card opens.
func (s *Server) handlePlaceGooglePhoto(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	p, err := s.Store.PlaceByID(r.Context(), chi.URLParam(r, "id"))
	if err != nil {
		storeErr(w, err)
		return
	}
	var data map[string]any
	_ = json.Unmarshal(p.Data, &data)
	if placeHasOwnPhoto(data) {
		writeErrCode(w, http.StatusNotFound, "has_own_photo", "This spot shows its own photos.")
		return
	}
	googleID, _ := data["sourceId"].(string)
	s.writeLiveGooglePhoto(w, r, googleID, "place "+p.ID)
}

func (s *Server) writeLiveGooglePhoto(w http.ResponseWriter, r *http.Request, googlePlaceID, what string) {
	if s.Places == nil || strings.TrimSpace(googlePlaceID) == "" {
		writeErrCode(w, http.StatusNotFound, "no_photo", "This place has no photo.")
		return
	}
	if !s.takeGooglePhoto(r.Context()) {
		log.Printf("google photo: daily cap reached (GOOGLE_PHOTO_DAILY_CAP=%d), skipped %s", s.GooglePhotoDailyCap, what)
		writeErrCode(w, http.StatusServiceUnavailable, "photo_limit", "Photos are taking a break. Please check back later.")
		return
	}
	photo, err := s.Places.PlacePhoto(r.Context(), googlePlaceID, googlePhotoMaxWidth)
	if errors.Is(err, googleplaces.ErrNoResult) {
		writeErrCode(w, http.StatusNotFound, "no_photo", "This place has no photo.")
		return
	}
	if err != nil {
		writeUpstreamErr(w, http.StatusBadGateway, err, "load live Google photo for "+what, "We couldn't load this photo right now. Please try again later.")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"url":     photo.URL,
		"width":   photo.Width,
		"height":  photo.Height,
		"authors": photo.Authors,
		// The app shows this next to the authors, as Google's terms ask
		// for Places content shown away from a Google map.
		"source": "Google Maps",
	})
}
