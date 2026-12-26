package httpapi

// Unit tests for areas.go (and the areas fields on destinations) that need
// no database.

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/spotto/server/internal/cache"
	"github.com/spotto/server/internal/domain"
	"github.com/spotto/server/internal/rkeys"
	"github.com/spotto/server/internal/store/postgres"
)

var testRegions = []domain.Region{
	{ID: "colombo", Name: "Colombo", Lat: 6.9271, Lng: 79.8612},
	{ID: "mount-lavinia", Name: "Mount Lavinia", Lat: 6.8344, Lng: 79.8654},
	{ID: "kandy", Name: "Kandy", Lat: 7.2906, Lng: 80.6337},
}

func TestNearestRegionIDInUsesTheDatabaseList(t *testing.T) {
	// Dehiwala: nearer Mount Lavinia (a region only the areas list has)
	// than Colombo.
	if got := nearestRegionIDIn(testRegions, 6.85, 79.866); got != "mount-lavinia" {
		t.Fatalf("got %q, want mount-lavinia", got)
	}
	if got := nearestRegionIDIn(testRegions, 7.30, 80.64); got != "kandy" {
		t.Fatalf("got %q, want kandy", got)
	}
}

func TestNearestRegionIDInFallsBackToBundledList(t *testing.T) {
	// No rows (a database the seed never ran on): the bundled list answers.
	if got := nearestRegionIDIn(nil, 6.0535, 80.2210); got != "galle" {
		t.Fatalf("got %q, want galle from the bundled list", got)
	}
}

func TestCachedRegionsFallsBackToPostgresWhenRedisFails(t *testing.T) {
	calls := 0
	load := func(context.Context) ([]domain.Region, error) { calls++; return testRegions, nil }
	got, err := cachedRegions(context.Background(), &destBrokenCache{}, load)
	if err != nil || len(got) != 3 || calls != 1 {
		t.Fatalf("got %v, %v, calls=%d", got, err, calls)
	}
}

func TestCachedRegionsServesFromCacheWithPositiveTTL(t *testing.T) {
	ctx := context.Background()
	c := &destTTLCache{MemoryStore: cache.NewMemoryStore()}
	calls := 0
	load := func(context.Context) ([]domain.Region, error) { calls++; return testRegions, nil }
	for range 3 {
		if _, err := cachedRegions(ctx, c, load); err != nil {
			t.Fatal(err)
		}
	}
	if calls != 1 {
		t.Fatalf("loaded %d times, want 1", calls)
	}
	if len(c.ttls) != 1 || c.ttls[0] <= 0 || c.ttls[0] > regionsCacheTTL*2 {
		t.Fatalf("ttls %v", c.ttls)
	}
	if !strings.HasPrefix(regionsCacheKey(), rkeys.K("")) {
		t.Fatalf("key %q is not built with rkeys", regionsCacheKey())
	}
	if err := c.Del(ctx, regionsCacheKey()); err != nil {
		t.Fatal(err)
	}
	if _, err := cachedRegions(ctx, c, load); err != nil || calls != 2 {
		t.Fatalf("after Del: calls=%d err=%v", calls, err)
	}
}

func TestCachedRegionsReportsPostgresErrors(t *testing.T) {
	boom := errors.New("db down")
	_, err := cachedRegions(context.Background(), nil, func(context.Context) ([]domain.Region, error) { return nil, boom })
	if !errors.Is(err, boom) {
		t.Fatalf("got %v", err)
	}
}

func TestRegionTakenMessage(t *testing.T) {
	all := []domain.Destination{
		{ID: "nuwara-eliya", Name: "Nuwara Eliya", RegionID: "nuwara"},
		{ID: "ella", Name: "Ella", RegionID: "ella"},
	}
	if msg := regionTakenMessage(all, domain.Destination{ID: "haputale", RegionID: "nuwara"}); !strings.Contains(msg, "Nuwara Eliya") {
		t.Fatalf("taken region not reported: %q", msg)
	}
	if msg := regionTakenMessage(all, domain.Destination{ID: "nuwara-eliya", RegionID: "nuwara"}); msg != "" {
		t.Fatalf("an area's own region reported as taken: %q", msg)
	}
	if msg := regionTakenMessage(all, domain.Destination{ID: "haputale", RegionID: "haputale"}); msg != "" {
		t.Fatalf("free region reported as taken: %q", msg)
	}
}

func TestWeatherPickerPointsAndMerge(t *testing.T) {
	list := []domain.Destination{
		{ID: "galle", Lat: 6.0535, Lng: 80.2210, Active: true, ShowInWeather: true},
		{ID: "haputale", Lat: 6.7689, Lng: 80.9597, Active: true, ShowInWeather: false},
		{ID: "old", Lat: 9.0, Lng: 80.0, Active: false, ShowInWeather: true},
		{ID: "unawatuna", Lat: 6.0174, Lng: 80.2483, Active: true, ShowInWeather: true},
	}
	pts := weatherPickerPoints(list)
	if len(pts) != 2 {
		t.Fatalf("points %v: want galle and unawatuna only", pts)
	}
	vendor := []postgres.CellCoord{{Lat: 6.0, Lng: 80.2}}
	merged := mergeWeatherCells(vendor, pts)
	// Galle and Unawatuna share the vendor's cache cell (6.0,80.2).
	if len(merged) != 1 {
		t.Fatalf("merged %v: want one cell", merged)
	}
	merged = mergeWeatherCells(nil, []postgres.CellCoord{{Lat: 7.29, Lng: 80.63}, {Lat: 9.66, Lng: 80.03}})
	if len(merged) != 2 {
		t.Fatalf("merged %v", merged)
	}
}

func TestAreaFieldsNormalizeAndValidate(t *testing.T) {
	d := domain.Destination{
		ID: "knuckles", Name: "Knuckles", Region: "hill_country", Lat: 7.4, Lng: 80.8, RadiusKm: 15,
		Aliases: []string{" Riverston ", "riverston", ""}, SignatureTags: []string{"Hiking", "eco-lodge"},
	}
	d.Normalize()
	if d.RegionID != "knuckles" {
		t.Fatalf("region id should default to the area id, got %q", d.RegionID)
	}
	if len(d.Aliases) != 1 || d.Aliases[0] != "riverston" || d.SignatureTags[0] != "hiking" {
		t.Fatalf("not normalized: %+v", d)
	}
	if msg := d.Validate(nil); msg != "" {
		t.Fatalf("valid area rejected: %s", msg)
	}
	bad := d
	bad.SignatureTags = []string{"no spaces allowed"}
	if bad.Validate(nil) == "" {
		t.Fatal("bad signature tag accepted")
	}
	bad = d
	bad.RegionID = "Not OK!"
	if bad.Validate(nil) == "" {
		t.Fatal("bad region id accepted")
	}
	bad = d
	bad.Aliases = []string{strings.Repeat("a", 41)}
	if bad.Validate(nil) == "" {
		t.Fatal("long alias accepted")
	}
}

func TestDestinationInputKeepsAreaFieldsWhenLeftOut(t *testing.T) {
	before := domain.Destination{
		ID: "galle", Name: "Galle", Region: "south_coast", Lat: 6.05, Lng: 80.22, RadiusKm: 10, Active: true,
		Aliases: []string{"galle fort"}, SignatureTags: []string{"walkable"}, ShowInWeather: true, RegionID: "galle",
	}
	// An older admin page sends none of the new fields.
	got := destinationInput{Name: "Galle", Region: "south_coast", Lat: 6.05, Lng: 80.22, RadiusKm: 10}.apply(before)
	if len(got.Aliases) != 1 || len(got.SignatureTags) != 1 || !got.ShowInWeather || got.RegionID != "galle" {
		t.Fatalf("area fields lost: %+v", got)
	}
	off := false
	got = destinationInput{
		Name: "Galle", Region: "south_coast", Lat: 6.05, Lng: 80.22, RadiusKm: 10,
		Aliases: []string{}, SignatureTags: []string{"surf"}, ShowInWeather: &off, RegionID: "galle_fort",
	}.apply(before)
	if len(got.Aliases) != 0 || got.SignatureTags[0] != "surf" || got.ShowInWeather || got.RegionID != "galle_fort" {
		t.Fatalf("area fields not applied: %+v", got)
	}
}

func TestAreasPermissionInCatalogue(t *testing.T) {
	for _, f := range MasterCommandCenterFeatures {
		if f.ID == "areas" {
			if len(f.SubPermissions) != 2 || f.SubPermissions[1].ID != PermAreasManage {
				t.Fatalf("%+v", f)
			}
			return
		}
	}
	t.Fatal("areas feature missing from the Access control catalogue")
}
