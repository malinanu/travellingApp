package domain

import "strings"

// Default event and gallery allowances per tier, used when an admin hasn't
// set them in the package catalogue (or the catalogue predates them). The
// free tier stays generous for small independent vendors; admins change
// any of these in the package builder.
var (
	defaultActiveEvents  = map[string]int{"starter": 3, "growth": 15, "pro": -1}
	defaultGalleryPhotos = map[string]int{"starter": 15, "growth": 40, "pro": -1}
)

// DefaultActiveEvents is the tier's default cap on upcoming published
// events (-1 unlimited). Unknown tiers get the starter allowance.
func DefaultActiveEvents(slug string) int {
	if n, ok := defaultActiveEvents[strings.ToLower(strings.TrimSpace(slug))]; ok {
		return n
	}
	return defaultActiveEvents["starter"]
}

// DefaultGalleryPhotos is the tier's default cap on gallery photos (-1
// unlimited). Unknown tiers get the starter allowance.
func DefaultGalleryPhotos(slug string) int {
	if n, ok := defaultGalleryPhotos[strings.ToLower(strings.TrimSpace(slug))]; ok {
		return n
	}
	return defaultGalleryPhotos["starter"]
}

// EventsLimit is the package's cap on upcoming published events.
func (p VendorPackage) EventsLimit() int {
	if p.ActiveEvents != nil {
		return *p.ActiveEvents
	}
	return DefaultActiveEvents(p.Slug)
}

// GalleryLimit is the package's cap on gallery photos.
func (p VendorPackage) GalleryLimit() int {
	if p.GalleryPhotos != nil {
		return *p.GalleryPhotos
	}
	return DefaultGalleryPhotos(p.Slug)
}

// FillPackageLimitDefaults sets any unset event/gallery allowance to its
// tier default, so the admin package builder always shows a real number.
// A value below -1 is treated as unlimited (-1).
func FillPackageLimitDefaults(cfg *PackagesConfig) {
	for i := range cfg.Packages {
		p := &cfg.Packages[i]
		ev, gal := p.EventsLimit(), p.GalleryLimit()
		if ev < -1 {
			ev = -1
		}
		if gal < -1 {
			gal = -1
		}
		p.ActiveEvents, p.GalleryPhotos = &ev, &gal
	}
}
