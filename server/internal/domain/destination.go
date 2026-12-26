package domain

import (
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"
)

// Destination is one place a visitor can base themselves on a trip
// (Kandy, Ella, Mirissa, ...). Rows live in the destinations table
// (migration 141), seeded from the app's bundled catalog
// (app/lib/data/catalog/sri_lanka_areas.dart), and admins edit them. The
// ID is the app's hyphen id and trip stops store it, so it never changes;
// destinations are deactivated rather than deleted.
type Destination struct {
	ID         string    `json:"id"`
	Name       string    `json:"name"`
	Region     string    `json:"region"`
	Lat        float64   `json:"lat"`
	Lng        float64   `json:"lng"`
	RadiusKm   float64   `json:"radiusKm"`
	BestMonths []int     `json:"bestMonths"`
	Tags       []string  `json:"tags"`
	AreaIDs    []string  `json:"areaIds"`
	Blurb      string    `json:"blurb"`
	ImageURL   string    `json:"imageUrl"`
	Sort       int       `json:"sort"`
	Active     bool      `json:"active"`
	UpdatedAt  time.Time `json:"updatedAt"`
	// Areas manager (migration 185). Aliases are other names the app
	// resolves to the area; SignatureTags are the Core Engine's taxonomy
	// tags; ShowInWeather lists it in the app's weather picker; RegionID is
	// the regions.id used for ads targeting, geo analytics and content.
	Aliases       []string `json:"aliases"`
	SignatureTags []string `json:"signatureTags"`
	ShowInWeather bool     `json:"showInWeather"`
	RegionID      string   `json:"regionId"`
}

// DestinationRegions are the travel regions a destination belongs to. They
// match the app's SriLankaRegion wire names.
var DestinationRegions = []string{
	"west_coast", "south_coast", "hill_country", "cultural_triangle",
	"east_coast", "north", "wildlife_south_east",
}

var (
	destinationIDRe  = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,47}$`)
	destinationTagRe = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,31}$`)
	regionIDRe       = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,47}$`)
)

// ValidDestinationID reports whether id is a usable destination id:
// lowercase letters, digits and hyphens, at most 48 characters.
func ValidDestinationID(id string) bool { return destinationIDRe.MatchString(id) }

// Normalize trims text, lowercases and de-duplicates tags and area ids, and
// sorts and de-duplicates months.
func (d *Destination) Normalize() {
	d.ID = strings.TrimSpace(strings.ToLower(d.ID))
	d.Name = strings.TrimSpace(d.Name)
	d.Region = strings.TrimSpace(strings.ToLower(d.Region))
	d.Blurb = strings.TrimSpace(d.Blurb)
	d.ImageURL = strings.TrimSpace(d.ImageURL)
	d.Tags = normalizeIDList(d.Tags)
	d.AreaIDs = normalizeIDList(d.AreaIDs)
	d.Aliases = normalizeIDList(d.Aliases)
	d.SignatureTags = normalizeIDList(d.SignatureTags)
	d.RegionID = strings.TrimSpace(strings.ToLower(d.RegionID))
	if d.RegionID == "" {
		d.RegionID = d.ID
	}
	months := []int{}
	for _, m := range d.BestMonths {
		if !slices.Contains(months, m) {
			months = append(months, m)
		}
	}
	slices.Sort(months)
	d.BestMonths = months
}

func normalizeIDList(in []string) []string {
	out := []string{}
	for _, s := range in {
		s = strings.TrimSpace(strings.ToLower(s))
		if s != "" && !slices.Contains(out, s) {
			out = append(out, s)
		}
	}
	return out
}

// Validate returns a message for the admin when d can't be saved, or "".
// knownArea reports whether an area id exists in the taxonomy; nil skips
// that check.
func (d Destination) Validate(knownArea func(string) bool) string {
	switch {
	case !ValidDestinationID(d.ID):
		return "The ID can use lowercase letters, numbers and hyphens (up to 48), starting with a letter or number."
	case d.Name == "" || len([]rune(d.Name)) > 80:
		return "Enter a name (up to 80 characters)."
	case !slices.Contains(DestinationRegions, d.Region):
		return "Choose a region."
	case d.Lat < 5.5 || d.Lat > 10.0 || d.Lng < 79.3 || d.Lng > 82.1:
		return "The location must be in Sri Lanka."
	case d.RadiusKm < 0.5 || d.RadiusKm > 100:
		return "The radius must be between 0.5 and 100 km."
	case len([]rune(d.Blurb)) > 300:
		return "Keep the description under 300 characters."
	case len(d.Tags) > 20:
		return "Use at most 20 tags."
	case len(d.AreaIDs) > 40:
		return "Use at most 40 area IDs."
	case len(d.Aliases) > 20:
		return "Use at most 20 other names."
	case len(d.SignatureTags) > 20:
		return "Use at most 20 signature tags."
	case !regionIDRe.MatchString(d.RegionID):
		return "The ads and analytics region ID can use lowercase letters, numbers, hyphens and underscores (up to 48)."
	}
	for _, a := range d.Aliases {
		if len([]rune(a)) > 40 {
			return "Keep each other name under 40 characters."
		}
	}
	for _, t := range d.SignatureTags {
		if !destinationTagRe.MatchString(t) {
			return "Signature tags use lowercase letters, numbers, hyphens and underscores (up to 32)."
		}
	}
	for _, m := range d.BestMonths {
		if m < 1 || m > 12 {
			return "Best months must be between 1 (January) and 12 (December)."
		}
	}
	for _, t := range d.Tags {
		if !destinationTagRe.MatchString(t) {
			return "Tags use lowercase letters, numbers, hyphens and underscores (up to 32)."
		}
	}
	if knownArea != nil {
		for _, a := range d.AreaIDs {
			if !knownArea(a) {
				return "Unknown area ID \"" + a + "\". Use the area IDs from the shared tag list."
			}
		}
	}
	if d.ImageURL != "" {
		u, err := url.Parse(d.ImageURL)
		if err != nil || u.Scheme != "https" || u.Host == "" || len(d.ImageURL) > 500 {
			return "The image link must be an https:// address."
		}
	}
	return ""
}

// InSeason reports whether month (1-12) is one of the destination's best
// months. A destination with no best months is in season all year.
func (d Destination) InSeason(month int) bool {
	return len(d.BestMonths) == 0 || slices.Contains(d.BestMonths, month)
}
