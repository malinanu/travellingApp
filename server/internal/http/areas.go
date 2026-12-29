package httpapi

// Areas manager (Settings > Areas in the admin). The destinations table
// (destinations.go) is the one list of areas:
//
//   - the app's trip destinations, Core Engine areas (aliases, signature
//     tags, best months) and weather picker (showInWeather), all from
//     GET /api/v1/destinations;
//   - through each area's regionId, the regions rows that ads targeting,
//     geo analytics and content use. Saving an area upserts that row's
//     name and coordinates (syncAreaRegion), and ad serving resolves a
//     traveller's region from the same rows (nearestAdRegionID), so a new
//     area can be targeted without a release;
//   - the weather scheduler warms the weather picker's areas too
//     (weatherPickerPoints, used by weather_scheduler.go).

import (
	"context"
	"encoding/json"
	"log"
	"time"

	"github.com/spotto/server/internal/cache"
	"github.com/spotto/server/internal/domain"
	"github.com/spotto/server/internal/geo"
	"github.com/spotto/server/internal/rkeys"
	"github.com/spotto/server/internal/store/postgres"
)

const (
	PermAreasView   = "areas.view"
	PermAreasManage = "areas.manage"

	regionsCacheTTL = 5 * time.Minute
)

// areasFeature is the Access control entry for the areas manager. Admins
// with settings.view / settings.edit keep the access they had.
var areasFeature = domain.CommandCenterFeature{
	ID:          "areas",
	Name:        "Areas & Weather Locations",
	Description: "The areas the app knows (trip destinations, Core Engine areas, weather picker) and the regions ads and geo analytics use.",
	Category:    "operations",
	Icon:        "Compass",
	SubPermissions: []domain.CommandCenterPermission{
		{ID: PermAreasView, FeatureID: "areas", Name: "View areas", Description: "See every area, switched-off ones included", Risk: "low"},
		{ID: PermAreasManage, FeatureID: "areas", Name: "Manage areas", Description: "Add areas, fix coordinates, seasons and tags, and choose which show in the weather picker", Risk: "medium"},
	},
}

func init() {
	// Appended here rather than edited into admin_access_control.go so the
	// catalogue file stays untouched by feature work.
	MasterCommandCenterFeatures = append(MasterCommandCenterFeatures, areasFeature)
}

func regionsCacheKey() string { return rkeys.K("regions", "all") }

// cachedRegions returns the regions rows from c when it holds a good copy,
// else from load, writing the result back with a jittered TTL. Cache errors
// fall through to load, so Redis is never required. c may be nil.
func cachedRegions(ctx context.Context, c cache.Store, load func(context.Context) ([]domain.Region, error)) ([]domain.Region, error) {
	key := regionsCacheKey()
	if c != nil {
		if raw, ok, err := c.Get(ctx, key); err == nil && ok {
			var cached []domain.Region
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
		if raw, err := json.Marshal(list); err == nil {
			_ = c.Set(ctx, key, raw, cache.TTLWithJitter(regionsCacheTTL, 0.15))
		}
	}
	return list, nil
}

// nearestRegionIDIn is the id of the closest region in list (within
// regionMaxKm), else the bundled list's nearest (geo.NearestRegion) so a
// database with no regions rows keeps the old behaviour.
func nearestRegionIDIn(list []domain.Region, lat, lng float64) string {
	if i := nearestRegion(list, lat, lng); i >= 0 {
		return list[i].ID
	}
	return geo.NearestRegion(lat, lng).ID
}

// nearestAdRegionID is the region a traveller at lat/lng is in for ads
// targeting: the closest regions row, the same list the campaign editor
// offers. On a store error it falls back to the bundled list.
func (s *Server) nearestAdRegionID(ctx context.Context, lat, lng float64) string {
	list, err := cachedRegions(ctx, s.Cache, s.Store.Regions)
	if err != nil {
		log.Printf("areas: load regions for ads: %v", err)
		list = nil
	}
	return nearestRegionIDIn(list, lat, lng)
}

// regionTakenByOtherArea returns a message when another area already links
// to d's region (one area per region), else "".
func (s *Server) regionTakenByOtherArea(ctx context.Context, d domain.Destination) string {
	all, err := s.Store.ListDestinations(ctx, true)
	if err != nil {
		return "" // the unique index still guards the write
	}
	return regionTakenMessage(all, d)
}

func regionTakenMessage(all []domain.Destination, d domain.Destination) string {
	for _, o := range all {
		if o.ID != d.ID && o.RegionID == d.RegionID {
			return "The ads and analytics region \"" + d.RegionID + "\" is already used by " + o.Name + ". Pick another region or leave it as the area's own."
		}
	}
	return ""
}

// syncAreaRegion copies a saved area's name and coordinates onto its
// regions row (creating it), then drops the cached regions list. A failure
// is logged, not returned: the area itself saved.
func (s *Server) syncAreaRegion(ctx context.Context, d domain.Destination) {
	if err := s.Store.SyncDestinationRegion(ctx, d); err != nil {
		log.Printf("areas: sync region %s for area %s: %v", d.RegionID, d.ID, err)
	}
	if s.Cache != nil {
		if err := s.Cache.Del(ctx, regionsCacheKey()); err != nil {
			log.Printf("areas: drop regions cache after syncing area %s (old list stays until it expires): %v", d.ID, err)
		}
	}
}

// weatherPickerPoints are the coordinates of the active areas shown in the
// app's weather picker.
func weatherPickerPoints(list []domain.Destination) []postgres.CellCoord {
	out := make([]postgres.CellCoord, 0, len(list))
	for _, d := range list {
		if d.Active && d.ShowInWeather {
			out = append(out, postgres.CellCoord{Lat: d.Lat, Lng: d.Lng})
		}
	}
	return out
}
