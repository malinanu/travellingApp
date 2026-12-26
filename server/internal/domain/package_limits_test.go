package domain

import "testing"

func TestPackageLimitDefaults(t *testing.T) {
	cfg := DefaultPackagesConfig()
	want := map[string][2]int{"starter": {3, 15}, "growth": {15, 40}, "pro": {-1, -1}}
	for _, p := range cfg.Packages {
		w := want[p.Slug]
		if p.ActiveEvents == nil || p.GalleryPhotos == nil {
			t.Fatalf("%s: defaults not filled", p.Slug)
		}
		if *p.ActiveEvents != w[0] || *p.GalleryPhotos != w[1] {
			t.Errorf("%s: got events=%d photos=%d, want %v", p.Slug, *p.ActiveEvents, *p.GalleryPhotos, w)
		}
	}
	if DefaultActiveEvents("mystery") != 3 || DefaultGalleryPhotos("") != 15 {
		t.Errorf("unknown tiers should get the starter allowance")
	}
}

func TestPackageLimitsFromCatalogue(t *testing.T) {
	zero, big, below := 0, 99, -7
	cfg := PackagesConfig{Packages: []VendorPackage{
		{Slug: "starter", ActiveEvents: &zero},                     // admin set 0; photos unset
		{Slug: "growth", GalleryPhotos: &big},                      // events unset
		{Slug: "pro", ActiveEvents: &below, GalleryPhotos: &below}, // garbage below -1
	}}
	if got := cfg.Packages[0].EventsLimit(); got != 0 {
		t.Errorf("admin-set 0 must stay 0, got %d", got)
	}
	if got := cfg.Packages[0].GalleryLimit(); got != 15 {
		t.Errorf("unset starter photos: want default 15, got %d", got)
	}
	if got := cfg.Packages[1].EventsLimit(); got != 15 {
		t.Errorf("unset growth events: want default 15, got %d", got)
	}
	FillPackageLimitDefaults(&cfg)
	if *cfg.Packages[1].GalleryPhotos != 99 || *cfg.Packages[1].ActiveEvents != 15 {
		t.Errorf("fill changed a set value or missed an unset one: %+v", cfg.Packages[1])
	}
	if *cfg.Packages[2].ActiveEvents != -1 || *cfg.Packages[2].GalleryPhotos != -1 {
		t.Errorf("values below -1 should clamp to unlimited")
	}
}
