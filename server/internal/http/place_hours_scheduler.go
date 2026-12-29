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

// RefreshPlaceHours recomputes hours/openNow for every vendor place at `now`
// and writes the ones that changed. It returns how many were updated.
// Exported for tests.
func (s *Server) RefreshPlaceHours(ctx context.Context, now time.Time) int {
	places, err := s.Store.VendorPlaceProfiles(ctx)
	if err != nil {
		log.Printf("place hours: list vendor places failed: %v", err)
		return 0
	}
	updated, unreadable := 0, 0
	firstBad := ""
	for _, p := range places {
		var profile vendorProfileDoc
		if err := json.Unmarshal(orEmpty(p.Profile), &profile); err != nil {
			if unreadable == 0 {
				firstBad = p.PlaceID + ": " + err.Error()
			}
			unreadable++
			continue
		}
		hours, open := todayHoursAndOpenNow(profile, now)
		if hours == p.Hours && open == p.OpenNow {
			continue
		}
		if err := s.Store.SetPlaceOpenState(ctx, p.PlaceID, hours, open); err != nil {
			log.Printf("place hours: save open state failed (place_id=%s): %v", p.PlaceID, err)
			continue
		}
		updated++
	}
	if unreadable > 0 {
		// One line per run, not one per place: this runs every few minutes.
		log.Printf("place hours: skipped %d places whose vendor profile can't be read (first place_id=%s)", unreadable, firstBad)
	}
	return updated
}
