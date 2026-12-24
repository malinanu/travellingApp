package domain

import "time"

// Place event kinds, as stored in place_events.kind (055_vendor_analytics).
const (
	PlaceEventImpression  = "impression"   // a pin or list card was on screen
	PlaceEventProfileView = "profile_view" // the business drawer was opened
	PlaceEventDirections  = "directions"
	PlaceEventCall        = "call"
	PlaceEventWebsite     = "website"
	PlaceEventSocial      = "social"
	PlaceEventOfferView   = "offer_view"
)

// PlaceEventKinds is every kind the ingest endpoint accepts from the app.
// offer_view is deliberately absent: it is written server-side by
// POST /offers/{id}/view so it can't be double counted from two paths.
var PlaceEventKinds = map[string]bool{
	PlaceEventImpression: true, PlaceEventProfileView: true, PlaceEventDirections: true,
	PlaceEventCall: true, PlaceEventWebsite: true, PlaceEventSocial: true,
}

// PlaceEventSources matches the place_events.source CHECK constraint.
var PlaceEventSources = map[string]bool{
	"": true, "map": true, "list": true, "search": true, "guide": true,
	"trip": true, "link": true, "drawer": true,
}

// PlaceEvent is one traveller interaction with a place.
type PlaceEvent struct {
	PlaceID string
	Kind    string
	Source  string
	UserID  string // stored only if the user has usage analytics on
	At      time.Time
}

// VendorDay is one vendor's activity on one Asia/Colombo calendar day.
type VendorDay struct {
	Day          time.Time
	Impressions  int
	ProfileViews int
	Directions   int
	Calls        int
	Websites     int
	Socials      int
	OfferViews   int
	Claims       int
	Redemptions  int
	Bookings     int
	Checkins     int
}

// Interactions is every tap that shows intent to visit.
func (d VendorDay) Interactions() int { return d.Directions + d.Calls + d.Websites + d.Socials }

// VendorPeriod sums VendorDay rows.
func VendorPeriod(days []VendorDay) VendorDay {
	var t VendorDay
	for _, d := range days {
		t.Impressions += d.Impressions
		t.ProfileViews += d.ProfileViews
		t.Directions += d.Directions
		t.Calls += d.Calls
		t.Websites += d.Websites
		t.Socials += d.Socials
		t.OfferViews += d.OfferViews
		t.Claims += d.Claims
		t.Redemptions += d.Redemptions
		t.Bookings += d.Bookings
		t.Checkins += d.Checkins
	}
	return t
}

// FlashReach is how many travellers were near a vendor today.
type FlashReach struct {
	InRange int
	Nomads  int
	Surfers int
	// Reachable is how many of them have flash sale pushes switched on.
	Reachable int
}

// ColomboTZ is the zone every vendor-facing day and hour is reported in.
// Falls back to a fixed +05:30 when the host has no tzdata.
var ColomboTZ = func() *time.Location {
	if loc, err := time.LoadLocation("Asia/Colombo"); err == nil {
		return loc
	}
	return time.FixedZone("Asia/Colombo", 5*3600+30*60)
}()
