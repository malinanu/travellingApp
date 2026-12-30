// Package matching is the locals matching engine (Matching & Onboarding
// Spec, section 7 "Moment prediction" and section 8 "Matching algorithm"):
// it predicts the occasion for the moment, builds candidates (live places
// with a mode on now and still on 45 minutes later, within R km, widening
// 5 → 10 → 20), removes what breaks a hard rule, and scores the rest out
// of 100 with 100 × (0.35 O + 0.25 V + 0.15 D + 0.15 P + 0.10 Q) + W.
//
// It has no database or HTTP code: internal/http loads the candidates and
// the user's match profile and calls Run. Weights, radius steps and the
// other numbers come from Config, which staff edit on the admin home page.
package matching

import (
	"math"
	"slices"
	"sort"
	"time"

	"github.com/spotto/server/internal/domain"
	"github.com/spotto/server/internal/holidays"
	"github.com/spotto/server/internal/taxonomy"
	"github.com/spotto/server/internal/vendormodes"
)

// FallbackModeName names the mode a place gets when it has no vendor modes
// yet: it runs on the place's opening hours, with occasions guessed from
// the place's category, middle sliders and no company list. That keeps the
// places already on the map (imported, or vendors who haven't set up modes)
// in results until their vendors describe them.
const FallbackModeName = "Opening hours"

// Mode is the part of a place's day being matched (spec "VendorMode").
type Mode struct {
	ID        string   `json:"id"`
	Name      string   `json:"name"`
	Occasions []string `json:"occasions"` // ranked, best first
	Company   []string `json:"company"`
	Energy    float64  `json:"energy"`
	Style     float64  `json:"style"`
	Crowd     float64  `json:"crowd"`
	VibeTags  []string `json:"vibeTags"`
	ModeFacts []string `json:"modeFacts"`
	// BudgetTier is 1–4, 0 when the place gave no spend.
	BudgetTier int  `json:"budgetTier"`
	SpendLKR   int  `json:"-"`
	Fallback   bool `json:"fallback"`
}

// modeFrom is ModeFrom with c's guest-corrected energy applied.
func (c *Candidate) modeFrom(vm domain.VendorMode) Mode {
	m := ModeFrom(vm)
	if e, ok := c.GuestEnergy[vm.ID]; ok {
		m.Energy = e
	}
	return m
}

// ModeFrom turns a stored vendor mode into a matching mode.
func ModeFrom(m domain.VendorMode) Mode {
	return Mode{
		ID: m.ID, Name: m.Name,
		Occasions: m.Occasions, Company: m.Company,
		Energy: float64(m.Energy), Style: float64(m.Style), Crowd: float64(m.Crowd),
		VibeTags: m.VibeTags, ModeFacts: m.ModeFacts,
		BudgetTier: m.BudgetTier, SpendLKR: m.SpendPerPersonLKR,
	}
}

// Deal is a vendor offer, as matching needs it.
type Deal struct {
	ID       string     `json:"id"`
	Title    string     `json:"title"`
	Type     string     `json:"type"` // Percentage | Amount | Freebie | Bundle
	Percent  float64    `json:"percent,omitempty"`
	Amount   float64    `json:"amount,omitempty"` // LKR off, for Amount deals
	StartsAt *time.Time `json:"startsAt,omitempty"`
	EndsAt   *time.Time `json:"endsAt,omitempty"`
}

// TimeLimitedMaxHours: a deal with both a start and an end that runs this
// long or less counts as time-limited (a happy hour). Offers only have
// start and end timestamps today, not daily hours.
const TimeLimitedMaxHours = 12

// RunningAt reports whether the deal is on at t.
func (d Deal) RunningAt(t time.Time) bool {
	if d.StartsAt != nil && t.Before(*d.StartsAt) {
		return false
	}
	if d.EndsAt != nil && !t.Before(*d.EndsAt) {
		return false
	}
	return true
}

// TimeLimited reports whether the deal is a happy hour.
func (d Deal) TimeLimited() bool {
	return d.StartsAt != nil && d.EndsAt != nil && d.EndsAt.Sub(*d.StartsAt) <= TimeLimitedMaxHours*time.Hour
}

// OffPercent is how much the deal takes off, 0–100: the percent for a
// percentage deal, or the amount as a share of the mode's spend per person.
// 0 when it can't be told (a free item, or no spend).
func (d Deal) OffPercent(spendLKR int) float64 {
	switch d.Type {
	case "Percentage":
		return d.Percent
	case "Amount":
		if spendLKR > 0 && d.Amount > 0 {
			return 100 * d.Amount / float64(spendLKR)
		}
	}
	return 0
}

// Candidate is one place that may be matched, with everything scoring
// reads. Exactly one of Modes or Fallback is used: a place whose vendor
// has a complete mode is matched on its modes; any other place uses
// Fallback and OpenAt.
type Candidate struct {
	PlaceID  string  `json:"placeId"`
	VendorID string  `json:"vendorId,omitempty"`
	Name     string  `json:"name"`
	Lat      float64 `json:"lat"`
	Lng      float64 `json:"lng"`
	// Live is false for a vendor that isn't approved (pending, suspended).
	// A place with no vendor is live.
	Live     bool                `json:"live"`
	Modes    []domain.VendorMode `json:"-"`
	Fallback *Mode               `json:"-"`
	// OpenAt reports the opening hours of a place on Fallback. known is
	// false when the place has no hours at all; it then counts as open.
	OpenAt func(t time.Time) (open, known bool) `json:"-"`

	PlaceFacts []string `json:"-"` // feat_* at place level, as claimed
	// VerifiedFacts are the feat_* the field team checked on this vendor,
	// place or mode level. Only these satisfy a must-have, and only while
	// the place or the active mode still claims them.
	VerifiedFacts []string `json:"-"`
	Cuisines      []string `json:"-"`
	Dietary       []string `json:"-"`
	Values        []string `json:"-"`
	Deals         []Deal   `json:"-"`

	RatingSum   float64 `json:"-"`
	RatingCount int     `json:"-"`

	// GuestEnergy is the energy to match on per vendor mode ID, where
	// guests' post-visit answers have corrected the vendor's own value
	// (GuestVibe.Energy). Modes not in it use the vendor's value.
	GuestEnergy map[string]float64 `json:"-"`

	// Visit is the place's tourist visit data (places.data "visit"); read
	// only when the request carries a trip (trip.go).
	Visit *PlaceVisit `json:"-"`

	// TastePoints are the points the traveller's learned taste and their
	// traveller type's favourites add (taste package; 0 with it off or
	// for a traveller who hasn't opted in). LovedByType gives the
	// "Loved by travellers like you" chip.
	TastePoints float64 `json:"-"`
	LovedByType bool    `json:"-"`
}

// MomentInput is one request: what the app sends and what the server knows
// about the user. Empty fields fall back as the spec says.
type MomentInput struct {
	TargetTime time.Time
	Lat, Lng   float64
	// Occasion is the chip the user picked; empty = the first predicted.
	Occasion string
	// Trip is set for a visitor's trip day (trip.go); nil for locals,
	// whose scoring it never changes.
	Trip *TripContext
	// Company overrides the profile's default company for now.
	Company string
	// BudgetTier is a Just-now budget override (0 = none).
	BudgetTier int
	MustHave   []string
	// BoostTags get affinity at least 0.8 for this session only.
	BoostTags []string
	// Dietary is a Just-now dietary need ("vegan tonight"), added to the
	// profile's for this request only.
	Dietary []string
	// Energy is a Just-now energy override: EnergyQuiet, EnergyLively or
	// empty for the profile's own.
	Energy string
	// Rain: raining now or forecast within the hour at the user's location.
	Rain bool
}

// Profile is the part of the user's match profile matching reads.
type Profile struct {
	Energy, Style, Crowd float64
	Affinity             map[string]float64
	LearnedAffinity      map[string]float64
	BudgetTier           int
	Dietary              []string
	Alcohol              string
	Values               []string
	DefaultCompany       string
	MustHaves            []string
	// SliderDrift is learned drift of energy / style / crowd, and
	// OccasionPicks is time block -> occasion -> (decayed) picks. Both,
	// like LearnedAffinity, are used only with Config.Learning on.
	SliderDrift   map[string]float64
	OccasionPicks map[string]map[string]float64

	learningApplied bool
}

// Moment is the resolved moment (spec "Moment").
type Moment struct {
	TargetTime time.Time `json:"targetTime"`
	TimeBlock  string    `json:"timeBlock"`
	DayType    string    `json:"dayType"`
	Poya       bool      `json:"poya"`
	Rain       bool      `json:"rain"`
	Lat        float64   `json:"lat"`
	Lng        float64   `json:"lng"`
	Predicted  []string  `json:"predictedOccasions"`
	Selected   string    `json:"selectedOccasion"`
	Company    string    `json:"company"`
	BudgetTier int       `json:"budgetTier"`
	MustHave   []string  `json:"mustHave"`
	// Dietary is the profile's needs plus any Just-now ones from the
	// request ("vegan tonight"); a Just-now need can only add a filter,
	// never lift one the profile has.
	Dietary  []string `json:"dietary"`
	affinity map[string]float64
}

// Effective affinity: onboarding plus learned (0..1; learned is empty
// with learning off, see withLearning), then this session's boost tags
// raised to at least 0.8.
func effectiveAffinity(p Profile, boost []string) map[string]float64 {
	out := map[string]float64{}
	for k, v := range p.Affinity {
		out[k] = v
	}
	for k, v := range p.LearnedAffinity {
		out[k] = math.Max(0, math.Min(1, out[k]+v))
	}
	for _, t := range boost {
		out[t] = math.Max(out[t], BoostAffinity)
	}
	return out
}

// BoostAffinity is the session affinity a boost tag gets ("+ Something
// else" boost_tags).
const BoostAffinity = 0.8

// ResolveMoment works out the time block, day type, Poya flag, predicted
// occasions and the selected one.
func ResolveMoment(in MomentInput, p Profile, cfg Config) Moment {
	p = p.withLearning(cfg.Learning)
	t := in.TargetTime
	m := Moment{
		TargetTime: t,
		TimeBlock:  taxonomy.TimeBlockAt(t),
		DayType:    DayType(t),
		Poya:       isPoya(t),
		Rain:       in.Rain && cfg.WeatherEnabled,
		Lat:        in.Lat, Lng: in.Lng,
		Company:    p.DefaultCompany,
		BudgetTier: p.BudgetTier,
		affinity:   effectiveAffinity(p, in.BoostTags),
	}
	if in.Company != "" {
		m.Company = in.Company
	}
	if m.Company == "" {
		m.Company = "comp_friends"
	}
	if in.BudgetTier >= 1 && in.BudgetTier <= 4 {
		m.BudgetTier = in.BudgetTier
	}
	if m.BudgetTier < 1 || m.BudgetTier > 4 {
		m.BudgetTier = 2
	}
	m.MustHave = mustHaves(p.MustHaves, in.MustHave)
	m.Dietary = dietary(p.Dietary, in.Dietary)
	m.Predicted = Predict(PredictInput{
		TimeBlock: m.TimeBlock, DayType: m.DayType, Company: m.Company,
		Affinity: m.affinity, Alcohol: p.Alcohol, Poya: m.Poya, Rain: m.Rain,
	})
	if cfg.Learning.Enabled {
		// Spec section 7 step 6: the user's own order for this time block.
		m.Predicted = cfg.Learning.PersonalOccasionOrder(m.Predicted, p.OccasionPicks[m.TimeBlock])
	}
	m.Selected = in.Occasion
	if m.Selected == "" && len(m.Predicted) > 0 {
		m.Selected = m.Predicted[0]
	}
	return m
}

// isPoya is a variable so tests can pin a date.
var isPoya = holidays.IsPoyaDay

func mustHaves(lists ...[]string) []string {
	out := []string{}
	for _, l := range lists {
		for _, id := range l {
			if taxonomy.Kind(id) == taxonomy.KindFact && !slices.Contains(out, id) {
				out = append(out, id)
			}
		}
	}
	return out
}

func dietary(lists ...[]string) []string {
	out := []string{}
	for _, ids := range lists {
		for _, id := range ids {
			if taxonomy.Kind(id) == taxonomy.KindDietary && !slices.Contains(out, id) {
				out = append(out, id)
			}
		}
	}
	return out
}

// Just-now energy overrides ("somewhere quiet", "somewhere lively") and the
// energy (1-5 scale) they stand in for this request. They sit inside the
// bands the "make it your usual?" check treats as quiet (<= 2) and lively
// (>= 3.6).
const (
	EnergyQuiet  = "quiet"
	EnergyLively = "lively"

	energyQuietValue  = 1.5
	energyLivelyValue = 4.5
)

// withJustNowEnergy is p with its energy replaced for this request when the
// moment asks for quiet or lively.
func withJustNowEnergy(p Profile, energy string) Profile {
	switch energy {
	case EnergyQuiet:
		p.Energy = energyQuietValue
	case EnergyLively:
		p.Energy = energyLivelyValue
	}
	return p
}

// Active is a candidate whose mode is on at the target time (Stage 1).
type Active struct {
	*Candidate
	Mode Mode
	// DistanceKm is the travel distance used for D: straight-line km ×
	// RoadFactor.
	DistanceKm float64
}

// StageOne returns the candidates that are live and have a mode on at the
// target time and still on StillOpenMinutes later, with the mode used.
// Distance is filled in, but the radius is applied in Stage 2.
func StageOne(cands []Candidate, m Moment, cfg Config) []Active {
	later := m.TargetTime.Add(time.Duration(cfg.StillOpenMinutes) * time.Minute)
	out := []Active{}
	for i := range cands {
		c := &cands[i]
		if !c.Live {
			continue
		}
		mode, ok := activeMode(c, m.TargetTime, later)
		if !ok {
			continue
		}
		out = append(out, Active{
			Candidate:  c,
			Mode:       mode,
			DistanceKm: haversineKm(m.Lat, m.Lng, c.Lat, c.Lng) * cfg.RoadFactor,
		})
	}
	return out
}

func activeMode(c *Candidate, now, later time.Time) (Mode, bool) {
	if hasCompleteMode(c.Modes) {
		vm, ok := vendormodes.ActiveMode(c.Modes, now)
		if !ok || !vendormodes.ModeActiveAt(vm, later) {
			return Mode{}, false
		}
		return c.modeFrom(vm), true
	}
	if c.Fallback == nil {
		return Mode{}, false
	}
	if c.OpenAt != nil {
		openNow, known := c.OpenAt(now)
		if known {
			openLater, _ := c.OpenAt(later)
			if !openNow || !openLater {
				return Mode{}, false
			}
		}
	}
	return *c.Fallback, true
}

// Stage 2 rules, in the order they are checked (spec section 8, Stage 2).
const (
	RuleDistance = "distance"
	RuleDietary  = "dietary"
	RuleMustHave = "must_have"
	RuleKids     = "kids"
	RulePoya     = "poya"
	RuleBudget   = "budget"
	RuleOccasion = "occasion"
)

// BudgetCeilingTiers: a mode this many tiers or more above the active tier
// is removed.
const BudgetCeilingTiers = 2

// poyaRemoved are the rank-1 occasions that take a mode out on Poya days.
var poyaRemoved = []string{"occ_drinks", "occ_after_work", "occ_party"}

// HardFilter is Stage 2 for one place at radius R: "" when the place
// passes, else the rule it breaks. Hard rules remove places; they never
// just lower the score.
func HardFilter(a Active, m Moment, radiusKm float64) string {
	return hardFilter(a, m, radiusKm, 0)
}

// hardFilter with the budget ceiling raised by budgetSlack tiers.
func hardFilter(a Active, m Moment, radiusKm float64, budgetSlack int) string {
	if a.DistanceKm > radiusKm {
		return RuleDistance
	}
	// 1. Every dietary need must be one the place says it can always serve.
	for _, d := range m.Dietary {
		if !slices.Contains(a.Dietary, d) {
			return RuleDietary
		}
	}
	// 2. Every must-have must be a verified fact on the place or the mode.
	for _, f := range m.MustHave {
		if !HasVerifiedFact(a, m, f) {
			return RuleMustHave
		}
	}
	// 3. No adults-only modes for families with kids.
	if m.Company == "comp_family_kids" && slices.Contains(factsAt(a, m), "feat_adults_only") {
		return RuleKids
	}
	// 4. Poya: no modes whose main occasion is drinking.
	if m.Poya && len(a.Mode.Occasions) > 0 && slices.Contains(poyaRemoved, a.Mode.Occasions[0]) {
		return RulePoya
	}
	// 5. Budget ceiling. A place with no spend (tier 0) is kept.
	if a.Mode.BudgetTier > 0 && a.Mode.BudgetTier >= m.BudgetTier+BudgetCeilingTiers+budgetSlack {
		return RuleBudget
	}
	// 6. The mode must offer the selected occasion or one next to it.
	if m.Selected != "" && occasionMatch(a.Mode.Occasions, m.Selected) == 0 {
		return RuleOccasion
	}
	return ""
}

// HasVerifiedFact reports whether a must-have holds for the place now: the
// field team verified it and the place or its active mode still claims it.
// feat_happy_hour is set by the app itself, so it holds whenever a
// time-limited deal is running. On Poya days feat_alcohol is false for
// everyone.
func HasVerifiedFact(a Active, m Moment, id string) bool {
	if id == "feat_happy_hour" && happyHourAt(a.Deals, m.TargetTime) {
		return true
	}
	return slices.Contains(a.VerifiedFacts, id) && slices.Contains(factsAt(a, m), id)
}

func happyHourAt(deals []Deal, t time.Time) bool {
	return slices.ContainsFunc(deals, func(d Deal) bool { return d.RunningAt(t) && d.TimeLimited() })
}

// Result is one scored place.
type Result struct {
	PlaceID      string   `json:"placeId"`
	VendorID     string   `json:"vendorId,omitempty"`
	Name         string   `json:"name"`
	MatchPercent int      `json:"matchPercent"`
	Mode         Mode     `json:"mode"`
	DistanceKm   float64  `json:"distanceKm"`
	Deal         *Deal    `json:"deal,omitempty"`
	Parts        Parts    `json:"parts"`
	Reasons      []Reason `json:"reasons"`
	// Label is great_match, good_match, worth_a_look or closest_option;
	// LabelText is its wording ("Great match").
	Label     string `json:"label"`
	LabelText string `json:"labelText"`
	// ReasonTexts are the card's reason chips (up to 3), best first.
	ReasonTexts []string `json:"reasonTexts"`
	at          time.Time

	// Visitor is the trip-only scoring (visitor.go); nil for locals.
	Visitor *VisitorParts `json:"visitor,omitempty"`
}

// Parts are the Stage 3 parts, each 0–1 except W (points).
type Parts struct {
	O, V, D, P, Q, W float64
	S, T             float64 // the two halves of V
	// X is what learned taste and traveller type added (Candidate.TastePoints).
	X             float64 `json:",omitempty"`
	OccasionMatch float64
	PriceFit      float64
	DealScore     float64
}

// Output is a full run.
type Output struct {
	Moment   Moment   `json:"moment"`
	RadiusKm float64  `json:"radiusKm"`
	Results  []Result `json:"results"`
	// Considered counts the places that passed Stage 2 before the cut to
	// MaxResults.
	Considered int `json:"considered"`
	// BudgetRelaxed: fewer than 3 places passed at the widest radius, so
	// the budget ceiling was relaxed by one tier; the places that only
	// passed that way are labelled Closest option.
	BudgetRelaxed bool `json:"budgetRelaxed"`
}

// Run is the whole of section 8 for one moment.
func Run(cands []Candidate, in MomentInput, p Profile, cfg Config) Output {
	cfg = cfg.Normalize()
	p = p.withLearning(cfg.Learning)
	p = withJustNowEnergy(p, in.Energy)
	m := ResolveMoment(in, p, cfg)
	active := StageOne(cands, m, cfg)

	var passed []Active
	radius := cfg.MaxRadiusKm()
	for _, r := range cfg.RadiusStepsKm {
		radius = r
		passed = filterAt(active, m, r, 0)
		if len(passed) >= cfg.MinCandidates {
			break
		}
	}
	// Very few places even at the widest radius: relax the budget ceiling
	// by one tier (never filters 1–4).
	relaxed := map[string]bool{}
	if radius == cfg.MaxRadiusKm() && len(passed) < MinShown {
		for _, a := range filterAt(active, m, radius, 1) {
			if hardFilter(a, m, radius, 0) != "" {
				relaxed[a.PlaceID] = true
				passed = append(passed, a)
			}
		}
	}

	results := make([]Result, 0, len(passed))
	for _, a := range passed {
		results = append(results, Score(a, m, p, cfg, radius))
	}
	if in.Trip != nil {
		in.Trip.score(results, passed, m) // visitor.go
	}
	sort.SliceStable(results, func(i, j int) bool {
		if results[i].MatchPercent != results[j].MatchPercent {
			return results[i].MatchPercent > results[j].MatchPercent
		}
		if results[i].DistanceKm != results[j].DistanceKm {
			return results[i].DistanceKm < results[j].DistanceKm
		}
		return results[i].PlaceID < results[j].PlaceID
	})
	out := Output{Moment: m, RadiusKm: radius, Considered: len(results), BudgetRelaxed: len(relaxed) > 0}
	results = applyLabels(results, relaxed)
	if len(results) > cfg.MaxResults {
		results = results[:cfg.MaxResults]
	}
	out.Results = results
	return out
}

func filterAt(active []Active, m Moment, radiusKm float64, budgetSlack int) []Active {
	out := []Active{}
	for _, a := range active {
		if hardFilter(a, m, radiusKm, budgetSlack) == "" {
			out = append(out, a)
		}
	}
	return out
}

// Score is Stage 3 for one place at radius R.
func Score(a Active, m Moment, p Profile, cfg Config, radiusKm float64) Result {
	parts := Parts{}
	mode := a.Mode

	// O · occasion fit.
	parts.OccasionMatch = occasionMatch(mode.Occasions, m.Selected)
	companyFactor := 0.8
	if slices.Contains(mode.Company, m.Company) {
		companyFactor = 1.0
	}
	parts.O = parts.OccasionMatch * companyFactor

	// V · vibe fit.
	parts.S = 1 - (math.Abs(p.Energy-mode.Energy)+math.Abs(p.Style-mode.Style)+math.Abs(p.Crowd-mode.Crowd))/12
	parts.T = taste(m.affinity, tagsOf(a, m))
	parts.V = 0.6*parts.S + 0.4*parts.T

	// D · distance.
	if radiusKm > 0 {
		parts.D = math.Max(0, 1-a.DistanceKm/radiusKm)
	}

	// P · value.
	parts.PriceFit = priceFit(mode.BudgetTier, m.BudgetTier)
	deal, dealScore := bestDeal(a.Deals, m.TargetTime, mode.SpendLKR)
	parts.DealScore = dealScore
	parts.P = 0.6*parts.PriceFit + 0.4*dealScore

	// Q · quality.
	parts.Q = Quality(a.RatingSum, a.RatingCount)

	// W · weather.
	if m.Rain {
		facts := factsAt(a, m)
		switch {
		case slices.Contains(facts, "feat_ac"):
			parts.W = cfg.WeatherPoints
		case slices.Contains(facts, "feat_outdoor"):
			parts.W = -cfg.WeatherPoints
		}
	}

	// X · learned taste and traveller type.
	parts.X = a.TastePoints

	w := cfg.Weights
	raw := 100*(w.Occasion*parts.O+w.Vibe*parts.V+w.Distance*parts.D+w.Value*parts.P+w.Quality*parts.Q) + parts.W + parts.X
	pct := int(math.Round(raw))
	pct = max(0, min(100, pct))

	r := Result{
		PlaceID: a.PlaceID, VendorID: a.VendorID, Name: a.Name,
		MatchPercent: pct, Mode: mode, DistanceKm: round1(a.DistanceKm),
		Deal: deal, Parts: parts,
	}
	r.Reasons = reasonsFor(r, m)
	if a.LovedByType {
		// Before the distance, which is always last.
		n := len(r.Reasons)
		r.Reasons = append(r.Reasons[:n-1:n-1], Reason{Kind: ReasonTravellers}, r.Reasons[n-1])
	}
	r.at = m.TargetTime
	return r
}

func round1(f float64) float64 { return math.Round(f*10) / 10 }

// occasionMatch: 1.0 if the selected occasion is the mode's rank 1, 0.9
// rank 2, 0.8 rank 3, 0.5 if only an adjacent occasion matches, else 0.
func occasionMatch(modeOccasions []string, selected string) float64 {
	if i := slices.Index(modeOccasions, selected); i >= 0 {
		return math.Max(0.8, 1.0-0.1*float64(i))
	}
	for _, adj := range taxonomy.AdjacentOccasions(selected) {
		if slices.Contains(modeOccasions, adj) {
			return 0.5
		}
	}
	return 0
}

// UnknownTierPriceFit is price_fit for a place that gave no spend: it
// scores like one tier above the user's.
const UnknownTierPriceFit = 0.5

func priceFit(modeTier, activeTier int) float64 {
	switch {
	case modeTier == 0:
		return UnknownTierPriceFit
	case modeTier <= activeTier:
		return 1.0
	case modeTier == activeTier+1:
		return 0.5
	}
	return 0
}

// StrongDealPercent: a running deal this big (or a happy hour) scores 1.0.
const StrongDealPercent = 20

// bestDeal picks the running deal with the highest score: 1.0 for ≥ 20% off
// or a happy hour, 0.5 for any other running deal, 0 for none.
func bestDeal(deals []Deal, t time.Time, spendLKR int) (*Deal, float64) {
	var best *Deal
	score := 0.0
	for i := range deals {
		d := deals[i]
		if !d.RunningAt(t) {
			continue
		}
		s := 0.5
		if d.TimeLimited() || d.OffPercent(spendLKR) >= StrongDealPercent {
			s = 1.0
		}
		if best == nil || s > score {
			dd := d
			best, score = &dd, s
		}
	}
	return best, score
}

// Rating prior: a new place counts as 10 ratings of 4.0.
const (
	priorRatings = 10
	priorRating  = 4.0
)

// Quality is Q: (10 × 4.0 + sum of ratings) / (10 + number of ratings),
// scaled from 1–5 to 0–1. No ratings gives 0.75.
func Quality(sum float64, count int) float64 {
	raw := (priorRatings*priorRating + sum) / float64(priorRatings+count)
	return math.Max(0, math.Min(1, (raw-1)/4))
}

// tagsOf lists every tag on the place and its active mode that taste reads:
// occasions, vibe tags, facts, cuisines and values.
func tagsOf(a Active, m Moment) []string {
	var out []string
	add := func(ids []string) {
		for _, id := range ids {
			if !slices.Contains(out, id) {
				out = append(out, id)
			}
		}
	}
	add(a.Mode.Occasions)
	add(a.Mode.VibeTags)
	add(factsAt(a, m))
	add(a.Cuisines)
	add(a.Values)
	return out
}

// factsAt is every fact the place and its active mode claim at the moment:
// on Poya days feat_alcohol counts as false for every place.
func factsAt(a Active, m Moment) []string {
	out := append(slices.Clone(a.PlaceFacts), a.Mode.ModeFacts...)
	if m.Poya {
		out = slices.DeleteFunc(out, func(id string) bool { return id == "feat_alcohol" })
	}
	return out
}

// taste is T: the average of the user's 3 highest affinities among the
// place's tags, counting 0 for missing places in the top 3.
func taste(aff map[string]float64, tags []string) float64 {
	vals := make([]float64, 0, len(tags))
	for _, t := range tags {
		if v := aff[t]; v > 0 {
			vals = append(vals, v)
		}
	}
	sort.Sort(sort.Reverse(sort.Float64Slice(vals)))
	sum := 0.0
	for i := 0; i < 3 && i < len(vals); i++ {
		sum += vals[i]
	}
	return sum / 3
}

// hasCompleteMode: a vendor is matched on its modes once at least one is
// complete; until then (none, or only half-done ones) it uses the
// opening-hours fallback.
func hasCompleteMode(modes []domain.VendorMode) bool {
	return slices.ContainsFunc(modes, vendormodes.Complete)
}

// haversineKm is the straight-line distance in km (internal/geo can't be
// imported here: it depends on the store, which reads matching's config).
func haversineKm(lat1, lng1, lat2, lng2 float64) float64 {
	const r = 6371.0
	rad := math.Pi / 180
	dLat := (lat2 - lat1) * rad
	dLng := (lng2 - lng1) * rad
	a := math.Sin(dLat/2)*math.Sin(dLat/2) +
		math.Cos(lat1*rad)*math.Cos(lat2*rad)*math.Sin(dLng/2)*math.Sin(dLng/2)
	return 2 * r * math.Asin(math.Sqrt(a))
}
