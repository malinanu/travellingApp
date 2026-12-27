package matching

import (
	"fmt"
	"math"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/spotto/server/internal/taxonomy"
)

// The day planner: a tourist's day at one stop, as a few time slots
// (morning, lunch, afternoon, sunset, dinner), each with the top places for
// that time from the one matching engine. No place shows twice in a day,
// and places already in the trip are left out.

// SlotDef is one slot of the day template.
type SlotDef struct {
	ID   string `json:"id"`   // slot_morning
	Time string `json:"time"` // "09:00", Sri Lanka time
	// Occasions are what the slot can be, best first.
	Occasions []string `json:"occasions"`
	// Paces are the trip paces that get this slot by default.
	Paces []string `json:"paces"`
}

// VisitorConfig is the visitor side of matching that staff can tune,
// stored in platform_settings under VisitorSettingsKey.
type VisitorConfig struct {
	// Enabled switches visitor scoring on. Off, the day planner still
	// plans slots, scored the locals' way.
	Enabled bool           `json:"enabled"`
	Weights VisitorWeights `json:"weights"`
	// DistanceHalfLifeKm: the distance-from-base points halve every this
	// many km.
	DistanceHalfLifeKm float64 `json:"distanceHalfLifeKm"`
	// RadiusStepsKm is how far from the base a trip day looks, widening
	// like the locals' search radius. Visitors travel further.
	RadiusStepsKm []float64 `json:"radiusStepsKm"`
	// PicksPerSlot is how many places each slot offers.
	PicksPerSlot int `json:"picksPerSlot"`
	// LastSlotMinutes is the time the day's last slot has (the others run
	// until the next slot).
	LastSlotMinutes int       `json:"lastSlotMinutes"`
	Slots           []SlotDef `json:"slots"`
	// PickedTagCount is how many of the picked places' top tags a trip
	// day boosts (Weights.Picked). 0 = the default.
	PickedTagCount int `json:"pickedTagCount"`
}

// VisitorSettingsKey is the platform_settings key of the visitor config.
const VisitorSettingsKey = "matching_visitor"

// VisitorDefaults are the visitor config until staff change it.
func VisitorDefaults() VisitorConfig {
	all := []string{PaceRelaxed, PaceBalanced, PacePacked}
	return VisitorConfig{
		Enabled: true,
		Weights: VisitorWeights{
			Highlight: 10, BestTime: 6, VisitLength: 5, Season: 4,
			Interest: 8, Avoid: 20, NoRepeat: 6, DistanceFromBase: 6,
			Picked: 4,
		},
		DistanceHalfLifeKm: 10,
		RadiusStepsKm:      []float64{10, 25, 40},
		PicksPerSlot:       3,
		LastSlotMinutes:    120,
		PickedTagCount:     6,
		Slots: []SlotDef{
			{ID: "slot_early", Time: "06:30", Occasions: []string{"occ_wildlife", "occ_viewpoint", "occ_nature_hike"}, Paces: []string{PacePacked}},
			{ID: "slot_morning", Time: "09:00", Occasions: []string{"occ_sightseeing", "occ_heritage", "occ_nature_hike", "occ_wildlife", "occ_viewpoint", "occ_surf", "occ_beach_day"}, Paces: all},
			{ID: "slot_lunch", Time: "12:30", Occasions: []string{"occ_lunch_long", "occ_lunch_quick"}, Paces: all},
			{ID: "slot_afternoon", Time: "15:00", Occasions: []string{"occ_sightseeing", "occ_beach_day", "occ_market", "occ_tea_country", "occ_wellness", "occ_coffee"}, Paces: []string{PaceBalanced, PacePacked}},
			{ID: "slot_sunset", Time: "17:45", Occasions: []string{"occ_sunset", "occ_viewpoint", "occ_beach_day"}, Paces: all},
			{ID: "slot_dinner", Time: "19:30", Occasions: []string{"occ_dinner", "occ_date_night", "occ_family_meal", "occ_culture_show"}, Paces: all},
		},
	}
}

// slotMinutes parses a slot's "HH:MM".
func slotMinutes(s string) (int, bool) {
	h, m, ok := strings.Cut(s, ":")
	if !ok || len(h) != 2 || len(m) != 2 {
		return 0, false
	}
	hh, err1 := strconv.Atoi(h)
	mm, err2 := strconv.Atoi(m)
	if err1 != nil || err2 != nil || hh < 0 || hh > 23 || mm < 0 || mm > 59 {
		return 0, false
	}
	return hh*60 + mm, true
}

// Validate checks a visitor config staff want to save. Messages are safe
// to show.
func (c VisitorConfig) Validate() error {
	for name, w := range map[string]float64{
		"Highlight": c.Weights.Highlight, "Best time": c.Weights.BestTime, "Visit length": c.Weights.VisitLength,
		"Season": c.Weights.Season, "Interest": c.Weights.Interest, "Avoid": c.Weights.Avoid,
		"No repeat": c.Weights.NoRepeat, "Distance from base": c.Weights.DistanceFromBase,
		"Picked": c.Weights.Picked,
	} {
		if math.IsNaN(w) || w < 0 || w > 30 {
			return fmt.Errorf("%s points must be between 0 and 30", name)
		}
	}
	if math.IsNaN(c.DistanceHalfLifeKm) || c.DistanceHalfLifeKm < 1 || c.DistanceHalfLifeKm > 100 {
		return fmt.Errorf("distance half-life must be between 1 and 100 km")
	}
	if len(c.RadiusStepsKm) == 0 || len(c.RadiusStepsKm) > 5 {
		return fmt.Errorf("give 1 to 5 search radius steps")
	}
	for i, r := range c.RadiusStepsKm {
		if math.IsNaN(r) || r < 0.5 || r > 50 {
			return fmt.Errorf("each search radius must be between 0.5 and 50 km")
		}
		if i > 0 && r <= c.RadiusStepsKm[i-1] {
			return fmt.Errorf("search radius steps must get wider, smallest first")
		}
	}
	if c.PicksPerSlot < 1 || c.PicksPerSlot > 5 {
		return fmt.Errorf("places per slot must be between 1 and 5")
	}
	if c.LastSlotMinutes < 30 || c.LastSlotMinutes > 360 {
		return fmt.Errorf("last slot minutes must be between 30 and 360")
	}
	if c.PickedTagCount < 0 || c.PickedTagCount > 20 {
		return fmt.Errorf("picked tag count must be between 0 and 20")
	}
	if len(c.Slots) == 0 || len(c.Slots) > 8 {
		return fmt.Errorf("give 1 to 8 slots")
	}
	seen := map[string]bool{}
	last := -1
	paces := map[string]bool{}
	for _, s := range c.Slots {
		if !strings.HasPrefix(s.ID, "slot_") || len(s.ID) > 40 || len(s.ID) < 6 {
			return fmt.Errorf("slot ids start with slot_ (like slot_morning)")
		}
		if seen[s.ID] {
			return fmt.Errorf("slot %s is listed twice", s.ID)
		}
		seen[s.ID] = true
		m, ok := slotMinutes(s.Time)
		if !ok {
			return fmt.Errorf("slot %s needs a time like 09:00", s.ID)
		}
		if m <= last {
			return fmt.Errorf("slots must be in time order, earliest first")
		}
		last = m
		if len(s.Occasions) == 0 || len(s.Occasions) > 12 {
			return fmt.Errorf("slot %s needs 1 to 12 occasions", s.ID)
		}
		for i, o := range s.Occasions {
			if taxonomy.Kind(o) != taxonomy.KindOccasion || len(o) > 40 || slices.Contains(s.Occasions[:i], o) {
				return fmt.Errorf("slot %s has a bad or repeated occasion %q", s.ID, o)
			}
		}
		if len(s.Paces) == 0 {
			return fmt.Errorf("slot %s needs at least one pace", s.ID)
		}
		for _, p := range s.Paces {
			if p != PaceRelaxed && p != PaceBalanced && p != PacePacked {
				return fmt.Errorf("slot %s has an unknown pace %q", s.ID, p)
			}
			paces[p] = true
		}
	}
	for _, p := range []string{PaceRelaxed, PaceBalanced, PacePacked} {
		if !paces[p] {
			return fmt.Errorf("the %s pace needs at least one slot", p)
		}
	}
	return nil
}

// Normalize fills what an older stored config lacks from the defaults; a
// config that still doesn't validate falls back to the defaults.
func (c VisitorConfig) Normalize() VisitorConfig {
	d := VisitorDefaults()
	if c.Weights == (VisitorWeights{}) {
		c.Weights = d.Weights
	}
	if c.DistanceHalfLifeKm == 0 {
		c.DistanceHalfLifeKm = d.DistanceHalfLifeKm
	}
	if len(c.RadiusStepsKm) == 0 {
		c.RadiusStepsKm = d.RadiusStepsKm
	}
	c.RadiusStepsKm = append([]float64(nil), c.RadiusStepsKm...)
	sort.Float64s(c.RadiusStepsKm)
	if c.PicksPerSlot == 0 {
		c.PicksPerSlot = d.PicksPerSlot
	}
	if c.LastSlotMinutes == 0 {
		c.LastSlotMinutes = d.LastSlotMinutes
	}
	if len(c.Slots) == 0 {
		c.Slots = d.Slots
	}
	if c.PickedTagCount == 0 {
		c.PickedTagCount = d.PickedTagCount
	}
	if c.Validate() != nil {
		return d
	}
	return c
}

// SlotsFor is the day's slots: the ones asked for (in template order), or
// else the template's slots for the pace (balanced when none is given).
func (c VisitorConfig) SlotsFor(pace string, requested []string) []SlotDef {
	out := []SlotDef{}
	if len(requested) > 0 {
		for _, s := range c.Slots {
			if slices.Contains(requested, s.ID) {
				out = append(out, s)
			}
		}
		return out
	}
	if pace != PaceRelaxed && pace != PacePacked {
		pace = PaceBalanced
	}
	for _, s := range c.Slots {
		if slices.Contains(s.Paces, pace) {
			out = append(out, s)
		}
	}
	return out
}

// HasSlot reports whether the template has a slot with this id.
func (c VisitorConfig) HasSlot(id string) bool {
	return slices.ContainsFunc(c.Slots, func(s SlotDef) bool { return s.ID == id })
}

// DayPlanInput is one day to plan.
type DayPlanInput struct {
	Trip TripContext
	// Slots limits the day to these slot ids; empty = the pace's slots.
	Slots []string
	// RadiusKm caps how far from the base to look (0 = the config's).
	RadiusKm float64
	// Rain reports rain at a time of the day; nil when the day is outside
	// the forecast.
	Rain func(t time.Time) bool
}

// Pick is one place offered for a slot, with the occasion it was matched
// for.
type Pick struct {
	Result
	Occasion string `json:"occasion"`
}

// SlotPlan is one planned slot.
type SlotPlan struct {
	Slot string    `json:"slot"`
	Time string    `json:"time"`
	At   time.Time `json:"at"`
	// Occasion is what the slot turned out as: the top pick's occasion,
	// or the slot's first when nothing matched.
	Occasion string `json:"occasion"`
	Picks    []Pick `json:"picks"`
	Rain     bool   `json:"rain"`
}

// varietyOccasions are the main occasions the no-repeat points look at:
// the visitor ones and the locals' outings, not meals (every restaurant is
// a dinner place).
func varietyOccasion(id string) bool {
	return slices.Contains(VisitorOccasions, id) || id == "occ_activity" || id == "occ_sunset"
}

// tripRadiusSteps are the visitor radius steps, capped at maxKm when given.
func tripRadiusSteps(steps []float64, maxKm float64) []float64 {
	if maxKm <= 0 {
		return steps
	}
	maxKm = math.Min(50, math.Max(0.5, maxKm))
	out := []float64{}
	for _, r := range steps {
		if r < maxKm {
			out = append(out, r)
		}
	}
	return append(out, maxKm)
}

// PlanDay plans one trip day: for each slot it resolves the moment at the
// slot's time on the day, runs the engine for each of the slot's
// occasions, and keeps the best places not already used earlier in the
// day or excluded by the trip.
func PlanDay(cands []Candidate, in DayPlanInput, p Profile, cfg Config, vcfg VisitorConfig) []SlotPlan {
	vcfg = vcfg.Normalize()
	cfg = cfg.Normalize()
	p = p.withLearning(cfg.Learning)
	cfg.RadiusStepsKm = tripRadiusSteps(vcfg.RadiusStepsKm, in.RadiusKm)
	if cfg.MaxResults < vcfg.PicksPerSlot {
		cfg.MaxResults = vcfg.PicksPerSlot
	}

	tc := in.Trip
	tc.Weights = vcfg.Weights
	tc.DistanceHalfLifeKm = vcfg.DistanceHalfLifeKm
	tc.Disabled = !vcfg.Enabled

	base := TripCandidates(cands, tc.ExcludePlaceIDs)
	byID := make(map[string]*Candidate, len(base))
	for i := range base {
		byID[base[i].PlaceID] = &base[i]
	}

	day := tc.Date.In(taxonomy.Colombo())
	slots := vcfg.SlotsFor(tc.Pace, in.Slots)
	used := map[string]bool{}
	usedOcc := []string{}
	out := make([]SlotPlan, 0, len(slots))
	for i, s := range slots {
		mins, _ := slotMinutes(s.Time)
		at := time.Date(day.Year(), day.Month(), day.Day(), mins/60, mins%60, 0, 0, taxonomy.Colombo())
		window := vcfg.LastSlotMinutes
		if i+1 < len(slots) {
			if next, ok := slotMinutes(slots[i+1].Time); ok {
				window = next - mins
			}
		}
		tc.Slot, tc.SlotMinutes, tc.UsedOccasions = s.ID, window, slices.Clone(usedOcc)

		pool := make([]Candidate, 0, len(base))
		for _, c := range base {
			if !used[c.PlaceID] {
				pool = append(pool, c)
			}
		}
		rain := in.Rain != nil && in.Rain(at)

		best := map[string]Pick{}
		rank := map[string]int{} // slot-occasion index of the best run
		for oi, occ := range s.Occasions {
			res := Run(pool, TripInput(tc, at, occ, rain), p, cfg)
			for _, r := range res.Results {
				if cur, ok := best[r.PlaceID]; ok && cur.MatchPercent >= r.MatchPercent {
					continue
				}
				best[r.PlaceID] = Pick{Result: r, Occasion: occ}
				rank[r.PlaceID] = oi
			}
		}
		picks := make([]Pick, 0, len(best))
		for _, pk := range best {
			picks = append(picks, pk)
		}
		sort.Slice(picks, func(a, b int) bool {
			pa, pb := picks[a], picks[b]
			if pa.MatchPercent != pb.MatchPercent {
				return pa.MatchPercent > pb.MatchPercent
			}
			if pa.DistanceKm != pb.DistanceKm {
				return pa.DistanceKm < pb.DistanceKm
			}
			if rank[pa.PlaceID] != rank[pb.PlaceID] {
				return rank[pa.PlaceID] < rank[pb.PlaceID]
			}
			return pa.PlaceID < pb.PlaceID
		})
		if len(picks) > vcfg.PicksPerSlot {
			picks = picks[:vcfg.PicksPerSlot]
		}

		sp := SlotPlan{Slot: s.ID, Time: s.Time, At: at, Picks: picks, Rain: rain}
		if len(picks) > 0 {
			sp.Occasion = picks[0].Occasion
		} else if len(s.Occasions) > 0 {
			sp.Occasion = s.Occasions[0]
		}
		for _, pk := range picks {
			used[pk.PlaceID] = true
			if occ := mainOccasionOf(byID[pk.PlaceID], pk.Result); varietyOccasion(occ) && !slices.Contains(usedOcc, occ) {
				usedOcc = append(usedOcc, occ)
			}
		}
		out = append(out, sp)
	}
	return out
}

// NearestSlot is the id of the template slot whose time is closest to
// minutes since midnight (the earlier one on a tie); "" with no slots.
func (c VisitorConfig) NearestSlot(minutes int) string {
	best, gap := "", -1
	for _, s := range c.Slots {
		m, ok := slotMinutes(s.Time)
		if !ok {
			continue
		}
		d := m - minutes
		if d < 0 {
			d = -d
		}
		if gap < 0 || d < gap {
			best, gap = s.ID, d
		}
	}
	return best
}
