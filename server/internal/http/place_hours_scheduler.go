package httpapi

import (
	"context"
	"encoding/json"
	"log"
	"time"
)

// placeHoursInterval is how often vendor places' "hours" and "openNow" are
// recomputed. Both are stored on the place when the vendor edits their
// profile, so without this a place would stay "Open" after closing time and
// keep yesterday's hours until the vendor next saved something.
const placeHoursInterval = 5 * time.Minute

// StartPlaceHoursScheduler keeps vendor places' today-hours and open-now
// flag current. Blocks until ctx is cancelled; call with `go`.
func (s *Server) StartPlaceHoursScheduler(ctx context.Context) {
	s.RefreshPlaceHours(ctx, time.Now())
	ticker := time.NewTicker(placeHoursInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			s.RefreshPlaceHours(ctx, time.Now())
		}
	}
}

// RefreshPlaceHours recomputes hours/openNow for every vendor place at `now`
// and writes the ones that changed. It returns how many were updated.
// Exported for tests.
func (s *Server) RefreshPlaceHours(ctx context.Context, now time.Time) int {
	places, err := s.Store.VendorPlaceProfiles(ctx)
	if err != nil {
		log.Printf("place hours: list: %v", err)
		return 0
	}
	updated := 0
	for _, p := range places {
		var profile vendorProfileDoc
		if err := json.Unmarshal(orEmpty(p.Profile), &profile); err != nil {
			continue
		}
		hours, open := todayHoursAndOpenNow(profile, now)
		if hours == p.Hours && open == p.OpenNow {
			continue
		}
		if err := s.Store.SetPlaceOpenState(ctx, p.PlaceID, hours, open); err != nil {
			log.Printf("place hours: place=%s: %v", p.PlaceID, err)
			continue
		}
		updated++
	}
	return updated
}
