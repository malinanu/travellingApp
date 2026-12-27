// Package matchprofile turns a user's onboarding answers (U1–U7, Matching &
// Onboarding Spec section 4) into the UserProfile the matching engine uses
// (spec section 2). It is the one place the slider formula, the skip
// defaults and the profile completion live; the API computes them on every
// save and the app mirrors the slider formula only to word the U8 summary.
//
// The raw answers are kept next to the computed profile so "My vibe" can
// reopen the questions with the user's picks, and so a later answer to one
// question recomputes everything that depends on it.
package matchprofile

import (
	"errors"
	"fmt"
	"math"
	"slices"
	"strings"
	"time"

	"github.com/spotto/server/internal/taxonomy"
)

// Question IDs, one per onboarding screen that asks something. U4 and U6
// have parts that are answered or skipped on their own.
const (
	QArea       = "U1"
	QCompany    = "U2"
	QPhotos     = "U3"
	QThisOrThat = "U4"
	QBudget     = "U5"
	QFood       = "U6"
	QInterests  = "U7"

	QWorkArea   = "U1.work"
	QEnergyPair = "U4.energy"
	QStylePair  = "U4.style"
	QCrowdPair  = "U4.crowd"
	QDietary    = "U6.dietary"
	QAlcohol    = "U6.alcohol"
)

// Defaults for anything skipped (spec section 2 and the "User skipped all
// of onboarding" edge case).
const (
	DefaultSlider     = 3.0
	DefaultBudgetTier = 2
	DefaultCompany    = "comp_friends"
	DefaultAlcohol    = "sometimes"
	// DefaultHomeArea is used when U1 has no answer and no device location
	// was sent (the API never stores a profile without a home area).
	DefaultHomeArea = "area_colombo_03"
	// MaxCompany is U2's "Pick up to 3".
	MaxCompany = 3
)

// Who the profile is for (the first onboarding question, "Are you living in
// Sri Lanka or visiting?"). Locals get day-to-day matching around their
// home area; visitors are on a trip, so they need no home area and U1 does
// not count towards their completion.
const (
	KindLocal   = "local"
	KindVisitor = "visitor"
	// VisitDateLayout is visit_until's format.
	VisitDateLayout = "2006-01-02"
)

// Affinity steps from spec section 4, "How the answers become the profile".
const (
	PhotoTagStep     = 0.25
	InterestAffinity = 0.8
	MaxAffinity      = 1.0
)

// This-or-that answers (U4). Left is 1, right is 5, Both is 3.
const (
	PairLeft  = "left"
	PairRight = "right"
	PairBoth  = "both"
)

// Alcohol answers (U6 part 2).
var alcoholAnswers = []string{"yes", "sometimes", "no"}

// Sliders in the order the spec lists them.
var Sliders = []string{"energy", "style", "crowd"}

// ThisOrThat holds the three U4 pairs; nil means the pair was not answered.
type ThisOrThat struct {
	Energy *string `json:"energy,omitempty"`
	Style  *string `json:"style,omitempty"`
	Crowd  *string `json:"crowd,omitempty"`
}

func (t ThisOrThat) get(slider string) *string {
	switch slider {
	case "energy":
		return t.Energy
	case "style":
		return t.Style
	case "crowd":
		return t.Crowd
	}
	return nil
}

// Answers are the user's own onboarding answers. A nil field was never
// answered (or was skipped); a pointer to an empty list is an answer of
// "none" (no dietary needs, no interests).
type Answers struct {
	HomeArea   *string    `json:"home_area,omitempty"`
	WorkArea   *string    `json:"work_area,omitempty"` // "" = works from home / no work area
	Company    *[]string  `json:"company,omitempty"`   // comp_*, in the order tapped
	PhotoTiles *[]string  `json:"photo_tiles,omitempty"`
	ThisOrThat ThisOrThat `json:"this_or_that"`
	BudgetTier *int       `json:"budget_tier,omitempty"`
	Dietary    *[]string  `json:"dietary,omitempty"`
	Alcohol    *string    `json:"alcohol,omitempty"`
	Interests  *[]string  `json:"interests,omitempty"` // U7 chip IDs (int_*)
}

// Profile is the spec's UserProfile plus what onboarding needs to show and
// reopen it. Every tag field holds taxonomy IDs.
type Profile struct {
	// UserKind is KindLocal or KindVisitor. VisitUntil is a visitor's last
	// day in Sri Lanka (YYYY-MM-DD), nil when not given and always for locals.
	UserKind          string             `json:"user_kind"`
	VisitUntil        *string            `json:"visit_until"`
	HomeArea          string             `json:"home_area"`
	HomeAreaDefaulted bool               `json:"home_area_defaulted"`
	WorkArea          *string            `json:"work_area"`
	UsualCompany      []string           `json:"usual_company"`
	DefaultCompany    string             `json:"default_company"`
	Energy            float64            `json:"energy"`
	Style             float64            `json:"style"`
	Crowd             float64            `json:"crowd"`
	Affinity          map[string]float64 `json:"affinity"`         // from onboarding
	LearnedAffinity   map[string]float64 `json:"learned_affinity"` // from behaviour later (section 10)
	// SliderDrift and OccasionPicks are learned from behaviour too
	// (matching/learning.go): drift of energy / style / crowd, and time
	// block -> occasion -> picks. Written only by the engine_learning job,
	// never by a profile save.
	SliderDrift       map[string]float64            `json:"learned_sliders,omitempty"`
	OccasionPicks     map[string]map[string]float64 `json:"-"`
	BudgetTier        int                           `json:"budget_tier"`
	Dietary           []string                      `json:"dietary"`
	Alcohol           string                        `json:"alcohol"`
	Values            []string                      `json:"values"`
	MustHaves         []string                      `json:"must_haves"`
	ProfileCompletion int                           `json:"profile_completion"`
	SkippedQuestions  []string                      `json:"skipped_questions"`
	Answers           Answers                       `json:"answers"`
}

// LatLng is a device position, used only to default the home area.
type LatLng struct {
	Lat float64 `json:"lat"`
	Lng float64 `json:"lng"`
}

// Update is one PUT /me/match-profile: any subset of answers. Fields left
// out keep their stored value; a question listed in Skipped goes back to
// its default.
type Update struct {
	Answers   Answers   `json:"answers"`
	Skipped   []string  `json:"skipped_questions"`
	MustHaves *[]string `json:"must_haves"`
	Location  *LatLng   `json:"location"`
	// UserKind sets local or visitor; nil keeps the stored kind (local for
	// a new profile).
	UserKind *string `json:"user_kind"`
	// VisitUntil sets a visitor's last day (YYYY-MM-DD); "" clears it, nil
	// keeps it. Ignored (cleared) when the profile is a local's.
	VisitUntil *string `json:"visit_until"`
	// Complete marks onboarding finished (sets onboarding_completed_at the
	// first time).
	Complete bool `json:"complete"`
}

// ErrInvalid wraps every validation error; the message is safe to show.
var ErrInvalid = errors.New("invalid match profile")

func invalid(format string, a ...any) error {
	return fmt.Errorf("%w: %s", ErrInvalid, fmt.Sprintf(format, a...))
}

// Apply merges u into the stored answers and must-haves of prev (nil for
// a user with no profile yet) and returns the recomputed profile. Unknown
// list IDs are dropped (taxonomy.FilterKnown); a bad single value (an
// unknown area, a budget outside 1–4, an unknown pair answer) is an error.
func Apply(prev *Profile, u Update) (Profile, error) {
	var a Answers
	var must []string
	var learned map[string]float64
	kind, until := KindLocal, (*string)(nil)
	if prev != nil {
		a = prev.Answers
		must = prev.MustHaves
		learned = prev.LearnedAffinity
		if prev.UserKind != "" {
			kind = prev.UserKind
		}
		until = prev.VisitUntil
	}
	if u.UserKind != nil {
		k := strings.TrimSpace(*u.UserKind)
		if k != KindLocal && k != KindVisitor {
			return Profile{}, invalid("user_kind must be local or visitor")
		}
		kind = k
	}
	if u.VisitUntil != nil {
		v := strings.TrimSpace(*u.VisitUntil)
		if v == "" {
			until = nil
		} else {
			d, err := time.Parse(VisitDateLayout, v)
			if err != nil {
				return Profile{}, invalid("visit_until must be a date like 2027-01-31")
			}
			s := d.Format(VisitDateLayout)
			until = &s
		}
	}
	if kind != KindVisitor {
		until = nil
	}

	// Skips first, so an answer in the same request wins over its skip.
	for _, q := range u.Skipped {
		clearAnswer(&a, strings.TrimSpace(q))
	}
	if err := mergeAnswers(&a, u.Answers); err != nil {
		return Profile{}, err
	}
	if u.MustHaves != nil {
		must = filterKind(*u.MustHaves, taxonomy.KindFact)
	}

	fallback := DefaultHomeArea
	switch {
	case u.Location != nil && validLatLng(*u.Location):
		if near, _ := taxonomy.NearestArea(u.Location.Lat, u.Location.Lng); near.ID != "" {
			fallback = near.ID
		}
	case prev != nil && prev.HomeAreaDefaulted && prev.HomeArea != "":
		fallback = prev.HomeArea
	}
	p := Build(a, fallback)
	p.UserKind, p.VisitUntil = kind, until
	p.ProfileCompletion, p.SkippedQuestions = CompletionFor(kind, a)
	p.MustHaves = nonNil(must)
	p.LearnedAffinity = learned
	if p.LearnedAffinity == nil {
		p.LearnedAffinity = map[string]float64{}
	}
	return p, nil
}

// Defaults is the profile of someone who skipped everything (or has not
// onboarded yet).
func Defaults() Profile {
	p := Build(Answers{}, DefaultHomeArea)
	p.MustHaves = []string{}
	p.LearnedAffinity = map[string]float64{}
	return p
}

func validLatLng(l LatLng) bool {
	return l.Lat >= -90 && l.Lat <= 90 && l.Lng >= -180 && l.Lng <= 180 && !(l.Lat == 0 && l.Lng == 0)
}

func clearAnswer(a *Answers, q string) {
	switch q {
	case QArea:
		a.HomeArea, a.WorkArea = nil, nil
	case QWorkArea:
		a.WorkArea = nil
	case QCompany:
		a.Company = nil
	case QPhotos:
		a.PhotoTiles = nil
	case QThisOrThat:
		a.ThisOrThat = ThisOrThat{}
	case QEnergyPair:
		a.ThisOrThat.Energy = nil
	case QStylePair:
		a.ThisOrThat.Style = nil
	case QCrowdPair:
		a.ThisOrThat.Crowd = nil
	case QBudget:
		a.BudgetTier = nil
	case QFood:
		a.Dietary, a.Alcohol = nil, nil
	case QDietary:
		a.Dietary = nil
	case QAlcohol:
		a.Alcohol = nil
	case QInterests:
		a.Interests = nil
	}
}

func mergeAnswers(a *Answers, in Answers) error {
	if in.HomeArea != nil {
		id := strings.TrimSpace(*in.HomeArea)
		if _, ok := taxonomy.Area(id); !ok {
			return invalid("unknown home_area %q", id)
		}
		a.HomeArea = &id
	}
	if in.WorkArea != nil {
		id := strings.TrimSpace(*in.WorkArea)
		if id != "" {
			if _, ok := taxonomy.Area(id); !ok {
				return invalid("unknown work_area %q", id)
			}
		}
		a.WorkArea = &id
	}
	if in.Company != nil {
		c := filterKind(*in.Company, taxonomy.KindCompany)
		if len(c) > MaxCompany {
			c = c[:MaxCompany]
		}
		a.Company = &c
	}
	if in.PhotoTiles != nil {
		t := filterTiles(*in.PhotoTiles)
		a.PhotoTiles = &t
	}
	for _, s := range Sliders {
		v := in.ThisOrThat.get(s)
		if v == nil {
			continue
		}
		ans := strings.TrimSpace(*v)
		if _, ok := PairValue(ans); !ok {
			return invalid("unknown this_or_that.%s answer %q (want left, right or both)", s, ans)
		}
		switch s {
		case "energy":
			a.ThisOrThat.Energy = &ans
		case "style":
			a.ThisOrThat.Style = &ans
		case "crowd":
			a.ThisOrThat.Crowd = &ans
		}
	}
	if in.BudgetTier != nil {
		if *in.BudgetTier < 1 || *in.BudgetTier > 4 {
			return invalid("budget_tier must be 1 to 4")
		}
		b := *in.BudgetTier
		a.BudgetTier = &b
	}
	if in.Dietary != nil {
		d := filterKind(*in.Dietary, taxonomy.KindDietary)
		a.Dietary = &d
	}
	if in.Alcohol != nil {
		v := strings.TrimSpace(*in.Alcohol)
		if !slices.Contains(alcoholAnswers, v) {
			return invalid("alcohol must be yes, sometimes or no")
		}
		a.Alcohol = &v
	}
	if in.Interests != nil {
		i := filterChips(*in.Interests)
		a.Interests = &i
	}
	return nil
}

// filterKind keeps known IDs of one kind (taxonomy.FilterKnown, then the
// prefix check so a comp_ list can't carry a feat_ ID).
func filterKind(ids []string, kind string) []string {
	out := []string{}
	for _, id := range taxonomy.FilterKnown(ids) {
		if taxonomy.Kind(id) == kind {
			out = append(out, id)
		}
	}
	return out
}

func filterTiles(ids []string) []string {
	known := map[string]bool{}
	for _, t := range taxonomy.Get().PhotoTiles {
		known[t.ID] = true
	}
	return filterSet(ids, known)
}

func filterChips(ids []string) []string {
	known := map[string]bool{}
	for _, c := range taxonomy.Get().InterestChips {
		known[c.ID] = true
	}
	return filterSet(ids, known)
}

func filterSet(ids []string, known map[string]bool) []string {
	out := []string{}
	seen := map[string]bool{}
	for _, id := range ids {
		id = strings.TrimSpace(id)
		if known[id] && !seen[id] {
			seen[id] = true
			out = append(out, id)
		}
	}
	return out
}

// PairValue is the slider value of a U4 answer: left 1, right 5, Both 3.
func PairValue(answer string) (float64, bool) {
	switch answer {
	case PairLeft:
		return 1, true
	case PairRight:
		return 5, true
	case PairBoth:
		return 3, true
	}
	return 0, false
}

// SliderValue is the spec's slider formula: with both answers,
// 0.6 × this-or-that + 0.4 × photo average; with one, that one; with
// neither, 3.0. Rounded to one decimal (the U8 words are set in tenths)
// and clamped to 1.0–5.0.
func SliderValue(thisOrThat, photoAvg *float64) float64 {
	var v float64
	switch {
	case thisOrThat != nil && photoAvg != nil:
		v = 0.6**thisOrThat + 0.4**photoAvg
	case thisOrThat != nil:
		v = *thisOrThat
	case photoAvg != nil:
		v = *photoAvg
	default:
		v = DefaultSlider
	}
	v = math.Round(v*10) / 10
	return math.Max(1, math.Min(5, v))
}

// PhotoAverage is the average of one slider over the picked tiles, nil if
// none of them is a known tile.
func PhotoAverage(slider string, tileIDs []string) *float64 {
	tiles := map[string]taxonomy.PhotoTile{}
	for _, t := range taxonomy.Get().PhotoTiles {
		tiles[t.ID] = t
	}
	var sum float64
	n := 0
	for _, id := range tileIDs {
		t, ok := tiles[id]
		if !ok {
			continue
		}
		switch slider {
		case "energy":
			sum += t.Energy
		case "style":
			sum += t.Style
		case "crowd":
			sum += t.Crowd
		default:
			continue
		}
		n++
	}
	if n == 0 {
		return nil
	}
	avg := sum / float64(n)
	return &avg
}

// Build computes a local's profile from answers alone, using fallbackArea
// when U1 has no answer. MustHaves and LearnedAffinity are left empty for
// the caller; Apply sets the user kind and its completion.
func Build(a Answers, fallbackArea string) Profile {
	p := Profile{Answers: a, UserKind: KindLocal}

	if a.HomeArea != nil && *a.HomeArea != "" {
		p.HomeArea = *a.HomeArea
	} else {
		p.HomeArea, p.HomeAreaDefaulted = fallbackArea, true
	}
	if a.WorkArea != nil && *a.WorkArea != "" {
		w := *a.WorkArea
		p.WorkArea = &w
	}

	p.UsualCompany = []string{DefaultCompany}
	if a.Company != nil && len(*a.Company) > 0 {
		p.UsualCompany = slices.Clone(*a.Company)
	}
	p.DefaultCompany = p.UsualCompany[0]

	var tiles []string
	if a.PhotoTiles != nil {
		tiles = *a.PhotoTiles
	}
	values := map[string]float64{}
	for _, s := range Sliders {
		var tot *float64
		if ans := a.ThisOrThat.get(s); ans != nil {
			if v, ok := PairValue(*ans); ok {
				tot = &v
			}
		}
		values[s] = SliderValue(tot, PhotoAverage(s, tiles))
	}
	p.Energy, p.Style, p.Crowd = values["energy"], values["style"], values["crowd"]

	p.Affinity, p.Values = affinityAndValues(a)

	p.BudgetTier = DefaultBudgetTier
	if a.BudgetTier != nil {
		p.BudgetTier = *a.BudgetTier
	}
	p.Dietary = []string{}
	if a.Dietary != nil {
		p.Dietary = slices.Clone(*a.Dietary)
	}
	p.Alcohol = DefaultAlcohol
	if a.Alcohol != nil {
		p.Alcohol = *a.Alcohol
	}

	p.ProfileCompletion, p.SkippedQuestions = Completion(a)
	p.MustHaves = []string{}
	p.LearnedAffinity = map[string]float64{}
	return p
}

// affinityAndValues applies steps 2–4 of "How the answers become the
// profile": +0.25 per tag on a picked tile (cap 1.0), then at least 0.8 for
// every tag a U7 chip sets, and the val_* tags of the chips as values.
func affinityAndValues(a Answers) (map[string]float64, []string) {
	aff := map[string]float64{}
	if a.PhotoTiles != nil {
		tiles := map[string]taxonomy.PhotoTile{}
		for _, t := range taxonomy.Get().PhotoTiles {
			tiles[t.ID] = t
		}
		for _, id := range *a.PhotoTiles {
			for _, tag := range tiles[id].Tags {
				aff[tag] = math.Min(MaxAffinity, aff[tag]+PhotoTagStep)
			}
		}
	}
	values := []string{}
	if a.Interests != nil {
		chips := map[string]taxonomy.InterestChip{}
		for _, c := range taxonomy.Get().InterestChips {
			chips[c.ID] = c
		}
		for _, id := range *a.Interests {
			for _, tag := range chips[id].Tags {
				aff[tag] = math.Max(aff[tag], InterestAffinity)
				if taxonomy.Kind(tag) == taxonomy.KindValue && !slices.Contains(values, tag) {
					values = append(values, tag)
				}
			}
		}
	}
	return aff, values
}

// Completion is how much of onboarding was answered (0–100) and which
// questions were not. The seven questions U1–U7 weigh the same; U4 counts
// each of its three pairs as a third and U6 its two parts as halves. The
// optional work area does not count. A question with no part answered is
// listed by its own ID (U4); a partly answered one by its missing parts
// (U4.style).
func Completion(a Answers) (int, []string) { return CompletionFor(KindLocal, a) }

// CompletionFor is Completion for a user kind. A visitor needs no home
// area, so U1 is left out: their six other questions weigh the same and U1
// is never listed as skipped (so "Finish your vibe" never asks it).
func CompletionFor(kind string, a Answers) (int, []string) {
	skipped := []string{}
	score := 0.0
	whole := func(id string, answered bool) {
		if answered {
			score++
		} else {
			skipped = append(skipped, id)
		}
	}
	parts := func(id string, ids []string, answered []bool) {
		n := 0
		for _, ok := range answered {
			if ok {
				n++
			}
		}
		if n == 0 {
			skipped = append(skipped, id)
			return
		}
		score += float64(n) / float64(len(answered))
		for i, ok := range answered {
			if !ok {
				skipped = append(skipped, ids[i])
			}
		}
	}
	questions := 7.0
	if kind == KindVisitor {
		questions = 6
	} else {
		whole(QArea, a.HomeArea != nil && *a.HomeArea != "")
	}
	whole(QCompany, a.Company != nil && len(*a.Company) > 0)
	whole(QPhotos, a.PhotoTiles != nil && len(*a.PhotoTiles) > 0)
	t := a.ThisOrThat
	parts(QThisOrThat, []string{QEnergyPair, QStylePair, QCrowdPair}, []bool{t.Energy != nil, t.Style != nil, t.Crowd != nil})
	whole(QBudget, a.BudgetTier != nil)
	parts(QFood, []string{QDietary, QAlcohol}, []bool{a.Dietary != nil, a.Alcohol != nil})
	whole(QInterests, a.Interests != nil)
	return int(math.Round(score / questions * 100)), skipped
}

// SliderWord is the U8 summary word for a slider value.
func SliderWord(slider string, v float64) string { return taxonomy.SliderWordFor(slider, v) }

func nonNil(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}
