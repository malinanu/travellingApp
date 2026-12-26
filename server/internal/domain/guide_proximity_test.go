package domain

import "testing"

func TestGuideProximitySettingsDefaults(t *testing.T) {
	got := AppConfig{}.GuideProximitySettings()
	want := AppGuideProximity{PlaceRadiusMeters: 300, RegionRadiusMeters: 800, MaxWatched: 5, CooldownHours: 24}
	if got != want {
		t.Fatalf("defaults = %+v, want %+v", got, want)
	}
	// Out-of-range saved values (e.g. edited by hand) read as defaults.
	got = AppConfig{GuideProximity: AppGuideProximity{PlaceRadiusMeters: 10, RegionRadiusMeters: 1200, MaxWatched: 50, CooldownHours: 2}}.GuideProximitySettings()
	want = AppGuideProximity{PlaceRadiusMeters: 300, RegionRadiusMeters: 1200, MaxWatched: 5, CooldownHours: 2}
	if got != want {
		t.Fatalf("clamped = %+v, want %+v", got, want)
	}
}

func TestValidateGuideProximity(t *testing.T) {
	g := AppGuideProximity{PlaceRadiusMeters: 150}
	if msg := ValidateGuideProximity(&g); msg != "" {
		t.Fatalf("valid: %q", msg)
	}
	if g.PlaceRadiusMeters != 150 || g.RegionRadiusMeters != GuideRegionRadiusDefault || g.MaxWatched != GuideMaxWatchedDefault || g.CooldownHours != GuideCooldownDefault {
		t.Fatalf("zeros not filled: %+v", g)
	}
	for name, bad := range map[string]AppGuideProximity{
		"place":    {PlaceRadiusMeters: 49},
		"region":   {RegionRadiusMeters: 5001},
		"watched":  {MaxWatched: 11},
		"cooldown": {CooldownHours: -1},
	} {
		if msg := ValidateGuideProximity(&bad); msg == "" {
			t.Errorf("%s: want an error", name)
		}
	}
}
