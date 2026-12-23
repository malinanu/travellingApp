// Package overridememory remembers the "Just now" changes a user makes on
// the home screen and offers to make one permanent (Matching & Onboarding
// Spec, section 9, "Suggesting a permanent change"):
//
//   - The app reports which overrides were used in which session (a session
//     is an app open after at least 30 minutes idle).
//   - When the same override is used in 3 of the user's last 5 sessions, and
//     that field hasn't been declined in the last 30 days, the user is asked
//     once with a banner.
//   - "Yes, update" writes the value into the match profile; "No thanks"
//     snoozes that field for 30 days.
//
// Only overrides that have a home in the profile are tracked: budget tier,
// usual company, dietary needs and the energy slider.
package overridememory

import (
	"errors"
	"fmt"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/spotto/server/internal/matchprofile"
	"github.com/spotto/server/internal/taxonomy"
)

// Override keys: the profile fields a Just-now change can be made
// permanent in.
const (
	KeyBudgetTier = "budget_tier" // value "1".."4"
	KeyCompany    = "company"     // value comp_*
	KeyDietary    = "dietary"     // value diet_*
	KeyEnergy     = "energy"      // value EnergyQuiet or EnergyLively
)

// Energy override values. Made permanent they set the U4 energy pair
// (A quiet corner = left, A buzzing crowd = right).
const (
	EnergyQuiet  = "quiet"
	EnergyLively = "lively"
)

// Keys in a fixed order (tie-break and docs).
var Keys = []string{KeyBudgetTier, KeyCompany, KeyDietary, KeyEnergy}

// The rule's numbers (spec section 9).
const (
	WindowSessions = 5                   // look at the last 5 sessions
	MinSessions    = 3                   // used in at least 3 of them
	SnoozeFor      = 30 * 24 * time.Hour // "No thanks" = don't ask again for 30 days
	// MaxPerPost caps how many overrides one report may carry.
	MaxPerPost = 10
)

// ErrInvalid wraps every validation error; the message is safe to show.
var ErrInvalid = errors.New("invalid override")

func invalid(format string, a ...any) error {
	return fmt.Errorf("%w: %s", ErrInvalid, fmt.Sprintf(format, a...))
}

var sessionIDPattern = regexp.MustCompile(`^[A-Za-z0-9_-]{8,64}$`)

// ValidSessionID reports whether id looks like an app session id.
func ValidSessionID(id string) bool { return sessionIDPattern.MatchString(id) }

// Override is one field changed for now.
type Override struct {
	Key   string `json:"key"`
	Value string `json:"value"`
}

// Validate checks the key is tracked and the value is one it can hold, and
// returns the override trimmed.
func Validate(o Override) (Override, error) {
	o.Key, o.Value = strings.TrimSpace(o.Key), strings.TrimSpace(o.Value)
	switch o.Key {
	case KeyBudgetTier:
		n, err := strconv.Atoi(o.Value)
		if err != nil || n < 1 || n > 4 {
			return o, invalid("budget_tier must be 1 to 4")
		}
		o.Value = strconv.Itoa(n)
	case KeyCompany:
		if taxonomy.Kind(o.Value) != taxonomy.KindCompany || !taxonomy.Has(o.Value) {
			return o, invalid("unknown company %q", o.Value)
		}
	case KeyDietary:
		if taxonomy.Kind(o.Value) != taxonomy.KindDietary || !taxonomy.Has(o.Value) {
			return o, invalid("unknown dietary %q", o.Value)
		}
	case KeyEnergy:
		if o.Value != EnergyQuiet && o.Value != EnergyLively {
			return o, invalid("energy must be quiet or lively")
		}
	default:
		return o, invalid("unknown override key %q", o.Key)
	}
	return o, nil
}

// Event is a stored override_events row. Key "" is the marker the app
// sends when a session starts, so sessions without an override still
// count towards "the last 5".
type Event struct {
	SessionID string
	Key       string
	Value     string
	At        time.Time
}

// Suggestion is the banner's content.
type Suggestion struct {
	Key   string `json:"key"`
	Value string `json:"value"`
	// Current is the profile's value now, so the app can word the banner
	// ("treating yourself" when the budget goes up).
	Current string `json:"current"`
	// Sessions is how many of the last Of sessions used it.
	Sessions int `json:"sessions"`
	Of       int `json:"of"`
}

// InProfile reports whether the profile already holds o, in which case it
// is nothing to suggest.
func InProfile(p matchprofile.Profile, o Override) bool {
	switch o.Key {
	case KeyBudgetTier:
		return strconv.Itoa(p.BudgetTier) == o.Value
	case KeyCompany:
		return p.DefaultCompany == o.Value
	case KeyDietary:
		return slices.Contains(p.Dietary, o.Value)
	case KeyEnergy:
		// The U8 words (1–2 Calm, 3.6–5 Lively), or the U4 pair already
		// answered that way (photos can keep the slider in the middle,
		// and an accepted suggestion must not come back).
		pair := p.Answers.ThisOrThat.Energy
		if o.Value == EnergyQuiet {
			return p.Energy <= 2.0 || (pair != nil && *pair == matchprofile.PairLeft)
		}
		return p.Energy >= 3.6 || (pair != nil && *pair == matchprofile.PairRight)
	}
	return false
}

// Current is the profile's value for key, as the banner words it.
func Current(p matchprofile.Profile, key string) string {
	switch key {
	case KeyBudgetTier:
		return strconv.Itoa(p.BudgetTier)
	case KeyCompany:
		return p.DefaultCompany
	case KeyDietary:
		return strings.Join(p.Dietary, ",")
	case KeyEnergy:
		return strconv.FormatFloat(p.Energy, 'f', 1, 64)
	}
	return ""
}

// LastSessions returns the ids of the user's newest n sessions, newest
// first, ordered by when each session started (its first event).
func LastSessions(events []Event, n int) []string {
	started := map[string]time.Time{}
	for _, e := range events {
		if t, ok := started[e.SessionID]; !ok || e.At.Before(t) {
			started[e.SessionID] = e.At
		}
	}
	ids := make([]string, 0, len(started))
	for id := range started {
		ids = append(ids, id)
	}
	sort.Slice(ids, func(i, j int) bool {
		a, b := started[ids[i]], started[ids[j]]
		if !a.Equal(b) {
			return a.After(b)
		}
		return ids[i] > ids[j]
	})
	if len(ids) > n {
		ids = ids[:n]
	}
	return ids
}

// Suggest applies the rule: the override used in at least MinSessions of
// the last WindowSessions sessions, whose field isn't snoozed at now and
// whose value the profile doesn't already hold. With several, the one used
// in the most sessions wins, then the one used most recently, then Keys
// order. nil when there is nothing to ask.
func Suggest(events []Event, p matchprofile.Profile, snoozedUntil map[string]time.Time, now time.Time) *Suggestion {
	window := LastSessions(events, WindowSessions)
	in := make(map[string]bool, len(window))
	for _, id := range window {
		in[id] = true
	}
	type tally struct {
		sessions map[string]bool
		last     time.Time
	}
	counts := map[Override]*tally{}
	for _, e := range events {
		if e.Key == "" || !in[e.SessionID] {
			continue
		}
		o, err := Validate(Override{Key: e.Key, Value: e.Value})
		if err != nil {
			continue // a value dropped from the taxonomy since
		}
		t := counts[o]
		if t == nil {
			t = &tally{sessions: map[string]bool{}}
			counts[o] = t
		}
		t.sessions[e.SessionID] = true
		if e.At.After(t.last) {
			t.last = e.At
		}
	}
	var best *Override
	var bestT *tally
	for o, t := range counts {
		if len(t.sessions) < MinSessions {
			continue
		}
		if until, ok := snoozedUntil[o.Key]; ok && now.Before(until) {
			continue
		}
		if InProfile(p, o) {
			continue
		}
		o := o
		if best == nil || better(o, t.last, len(t.sessions), *best, bestT.last, len(bestT.sessions)) {
			best, bestT = &o, t
		}
	}
	if best == nil {
		return nil
	}
	return &Suggestion{
		Key:      best.Key,
		Value:    best.Value,
		Current:  Current(p, best.Key),
		Sessions: len(bestT.sessions),
		Of:       len(window),
	}
}

func better(a Override, aLast time.Time, aN int, b Override, bLast time.Time, bN int) bool {
	if aN != bN {
		return aN > bN
	}
	if !aLast.Equal(bLast) {
		return aLast.After(bLast)
	}
	ai, bi := slices.Index(Keys, a.Key), slices.Index(Keys, b.Key)
	if ai != bi {
		return ai < bi
	}
	return a.Value < b.Value
}

// AcceptUpdate is the match-profile update that makes o the user's usual
// (prev nil for a user with no profile yet):
//
//   - budget_tier: the U5 answer.
//   - company: moved to the front of the U2 answer (the default for new
//     sessions), keeping at most 3.
//   - dietary: added to the U6 food answer.
//   - energy: the U4 energy pair, left for quiet, right for lively.
func AcceptUpdate(prev *matchprofile.Profile, o Override) (matchprofile.Update, error) {
	o, err := Validate(o)
	if err != nil {
		return matchprofile.Update{}, err
	}
	var a matchprofile.Answers
	if prev != nil {
		a = prev.Answers
	}
	var u matchprofile.Update
	switch o.Key {
	case KeyBudgetTier:
		n, _ := strconv.Atoi(o.Value)
		u.Answers.BudgetTier = &n
	case KeyCompany:
		c := []string{o.Value}
		if a.Company != nil {
			for _, id := range *a.Company {
				if id != o.Value {
					c = append(c, id)
				}
			}
		}
		if len(c) > matchprofile.MaxCompany {
			c = c[:matchprofile.MaxCompany]
		}
		u.Answers.Company = &c
	case KeyDietary:
		d := []string{}
		if a.Dietary != nil {
			d = append(d, *a.Dietary...)
		}
		if !slices.Contains(d, o.Value) {
			d = append(d, o.Value)
		}
		u.Answers.Dietary = &d
	case KeyEnergy:
		v := matchprofile.PairLeft
		if o.Value == EnergyLively {
			v = matchprofile.PairRight
		}
		u.Answers.ThisOrThat.Energy = &v
	}
	return u, nil
}
