package domain

import "fmt"

// AppGuideProximity tunes the prompt to play an audio guide when the
// traveller is at one of its places. The phone does the matching; these
// are only the distances and limits it uses. Zero means "not saved yet"
// and reads as the default.
type AppGuideProximity struct {
	// PlaceRadiusMeters: how close to one of the guide's places counts as
	// "at" it.
	PlaceRadiusMeters int `json:"placeRadiusMeters"`
	// RegionRadiusMeters: for a guide with no located places, how close to
	// its region's centre counts.
	RegionRadiusMeters int `json:"regionRadiusMeters"`
	// MaxWatched: how many of the nearest guides the phone watches for the
	// closed-app notification. They share the phone's region budget (iOS
	// 20) with saved places and trip stops.
	MaxWatched int `json:"maxWatched"`
	// CooldownHours: how long before a guide that was dismissed, played or
	// notified can prompt again.
	CooldownHours int `json:"cooldownHours"`
}

// Guide proximity defaults and the ranges an admin can save.
const (
	GuidePlaceRadiusDefault  = 300
	GuidePlaceRadiusMin      = 50
	GuidePlaceRadiusMax      = 2000
	GuideRegionRadiusDefault = 800
	GuideRegionRadiusMin     = 100
	GuideRegionRadiusMax     = 5000
	GuideMaxWatchedDefault   = 5
	GuideMaxWatchedMin       = 1
	GuideMaxWatchedMax       = 10
	GuideCooldownDefault     = 24
	GuideCooldownMin         = 1
	GuideCooldownMax         = 168
)

func inRangeOr(n, min, max, def int) int {
	if n < min || n > max {
		return def
	}
	return n
}

// GuideProximitySettings is the saved setting with each unset or
// out-of-range value replaced by its default.
func (c AppConfig) GuideProximitySettings() AppGuideProximity {
	g := c.GuideProximity
	return AppGuideProximity{
		PlaceRadiusMeters:  inRangeOr(g.PlaceRadiusMeters, GuidePlaceRadiusMin, GuidePlaceRadiusMax, GuidePlaceRadiusDefault),
		RegionRadiusMeters: inRangeOr(g.RegionRadiusMeters, GuideRegionRadiusMin, GuideRegionRadiusMax, GuideRegionRadiusDefault),
		MaxWatched:         inRangeOr(g.MaxWatched, GuideMaxWatchedMin, GuideMaxWatchedMax, GuideMaxWatchedDefault),
		CooldownHours:      inRangeOr(g.CooldownHours, GuideCooldownMin, GuideCooldownMax, GuideCooldownDefault),
	}
}

// DefaultGuideProximity is the setting before an admin saves one.
func DefaultGuideProximity() AppGuideProximity {
	return AppConfig{}.GuideProximitySettings()
}

// ValidateGuideProximity fills unset values with defaults (a panel that
// doesn't know the setting yet saves zeros) and returns a message for the
// first value out of range, or "".
func ValidateGuideProximity(g *AppGuideProximity) string {
	def := DefaultGuideProximity()
	fields := []struct {
		v        *int
		min, max int
		def      int
		msg      string
	}{
		{&g.PlaceRadiusMeters, GuidePlaceRadiusMin, GuidePlaceRadiusMax, def.PlaceRadiusMeters, "The audio guide place distance must be %d to %d metres"},
		{&g.RegionRadiusMeters, GuideRegionRadiusMin, GuideRegionRadiusMax, def.RegionRadiusMeters, "The audio guide area distance must be %d to %d metres"},
		{&g.MaxWatched, GuideMaxWatchedMin, GuideMaxWatchedMax, def.MaxWatched, "The phone can watch %d to %d audio guides"},
		{&g.CooldownHours, GuideCooldownMin, GuideCooldownMax, def.CooldownHours, "The audio guide prompt can repeat after %d to %d hours"},
	}
	for _, f := range fields {
		if *f.v == 0 {
			*f.v = f.def
		}
		if *f.v < f.min || *f.v > f.max {
			return fmt.Sprintf(f.msg, f.min, f.max)
		}
	}
	return ""
}
