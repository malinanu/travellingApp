package httpapi

import "github.com/spotto/server/internal/store/postgres"

// guideSearchCandidatesDefault is how many spots the Local Guide's
// search_places tool ranks per call. GUIDE_SEARCH_CANDIDATES changes it.
const guideSearchCandidatesDefault = 200

func guideSearchCandidatesSetting() int {
	return envIntInRange("GUIDE_SEARCH_CANDIDATES", guideSearchCandidatesDefault, 20, 2000)
}

// guideNearQuery asks for the limit spots nearest loc (within maxKm when
// set). Without a known location the spots come in id order, still capped.
func guideNearQuery(loc guideLocation, maxKm *float64, limit int) postgres.PlacesNearQuery {
	q := postgres.PlacesNearQuery{Limit: limit}
	if loc.Known && (loc.Lat != 0 || loc.Lng != 0) {
		q.HasLoc, q.Lat, q.Lng = true, loc.Lat, loc.Lng
		if maxKm != nil && *maxKm > 0 {
			q.MaxKm = *maxKm
		}
	}
	return q
}
