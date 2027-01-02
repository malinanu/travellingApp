package matching

import (
	"fmt"
	"math"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/spotto/server/internal/taxonomy"
)

// Match labels (spec section 8, "Labels, order and reasons").
const (
	LabelGreat   = "great_match"
	LabelGood    = "good_match"
	LabelWorth   = "worth_a_look"
	LabelClosest = "closest_option"
)

// Label thresholds. Under WorthALookMin a place is hidden unless fewer
// than MinShown places would show; it is then a "Closest option".
const (
	GreatMatchMin = 85
	GoodMatchMin  = 70
	WorthALookMin = 55
	MinShown      = 3
	// MaxReasonTexts is the most reason chips a card shows.
	MaxReasonTexts = 3
)

// LabelText is the wording the app shows for each label.
var LabelText = map[string]string{
	LabelGreat:   "Great match",
	LabelGood:    "Good match",
	LabelWorth:   "Worth a look",
	LabelClosest: "Closest option",
}

// LabelFor is the label for a match %: Closest option under 55.
func LabelFor(pct int) string {
	switch {
	case pct >= GreatMatchMin:
		return LabelGreat
	case pct >= GoodMatchMin:
		return LabelGood
	case pct >= WorthALookMin:
		return LabelWorth
	}
	return LabelClosest
}

// applyLabels labels results (sorted best first), drops those under 55
// unless fewer than MinShown would show, and tops the list up to MinShown
// with the best of them, labelled Closest option. relaxed are the places
// that only passed because the budget filter was relaxed; they are always
// a Closest option.
func applyLabels(results []Result, relaxed map[string]bool) []Result {
	out := make([]Result, 0, len(results))
	var under []Result
	for _, r := range results {
		r.Label = LabelFor(r.MatchPercent)
		if relaxed[r.PlaceID] {
			r.Label = LabelClosest
		}
		if r.MatchPercent < WorthALookMin {
			under = append(under, r)
			continue
		}
		out = append(out, r)
	}
	for _, r := range under {
		if len(out) >= MinShown {
			break
		}
		out = append(out, r)
	}
	for i := range out {
		out[i].LabelText = LabelText[out[i].Label]
		out[i].ReasonTexts = ReasonTexts(out[i])
	}
	return out
}

// ReasonTexts are the card's reason chips: up to 3 of the result's
// reasons, in the spec's priority order and wording. Distance is always
// there, so every card has at least one.
func ReasonTexts(r Result) []string {
	out := []string{}
	for _, rs := range r.Reasons {
		if len(out) >= MaxReasonTexts {
			break
		}
		if t := reasonText(r, rs); t != "" {
			out = append(out, t)
		}
	}
	return out
}

func reasonText(r Result, rs Reason) string {
	switch rs.Kind {
	case ReasonMustHave:
		return taxonomy.Label(rs.Tag)
	case ReasonDeal:
		if r.Deal == nil {
			return ""
		}
		return dealText(*r.Deal, r.at)
	case ReasonOccasion:
		if l := taxonomy.Label(rs.Tag); l != "" {
			return "Great for " + lowerFirst(l)
		}
	case ReasonVibe:
		return fmt.Sprintf("Your vibe: %s, %s", energyWord(r.Mode.Energy), crowdWord(r.Mode.Crowd))
	case ReasonTravellers:
		return "Loved by travellers like you"
	case ReasonDistance:
		return fmt.Sprintf("%d min away", rs.Minutes)
	}
	return ""
}

// dealText: "15% off till 7 pm", "Rs 1,000 off", or the deal's title for a
// free item or bundle. "till" is added when the deal ends the same day.
func dealText(d Deal, at time.Time) string {
	var what string
	switch {
	case d.Percent > 0:
		what = trimNum(d.Percent) + "% off"
	case d.Amount > 0:
		what = "Rs " + thousands(int(math.Round(d.Amount))) + " off"
	default:
		what = strings.TrimSpace(d.Title)
	}
	if what == "" {
		return ""
	}
	if d.EndsAt != nil && !at.IsZero() {
		end := d.EndsAt.In(taxonomy.Colombo())
		start := at.In(taxonomy.Colombo())
		if end.YearDay() == start.YearDay() && end.Year() == start.Year() {
			what += " till " + clock12(end)
		}
	}
	return what
}

// Slider words for the vibe reason (the U8 bands; crowd as a crowd).
func energyWord(v float64) string {
	switch {
	case v <= 2:
		return "calm"
	case v <= 3.5:
		return "easy buzz"
	}
	return "lively"
}

func crowdWord(v float64) string {
	switch {
	case v <= 2:
		return "local crowd"
	case v <= 3.5:
		return "mixed crowd"
	}
	return "international crowd"
}

// clock12: "7 pm", "7:30 pm", "12 am".
func clock12(t time.Time) string {
	h, m := t.Hour(), t.Minute()
	suffix := "am"
	if h >= 12 {
		suffix = "pm"
	}
	h %= 12
	if h == 0 {
		h = 12
	}
	if m == 0 {
		return fmt.Sprintf("%d %s", h, suffix)
	}
	return fmt.Sprintf("%d:%02d %s", h, m, suffix)
}

func trimNum(f float64) string {
	if f == math.Trunc(f) {
		return fmt.Sprintf("%d", int(f))
	}
	return strings.TrimRight(strings.TrimRight(fmt.Sprintf("%.1f", f), "0"), ".")
}

func thousands(n int) string {
	s := fmt.Sprintf("%d", n)
	for i := len(s) - 3; i > 0; i -= 3 {
		s = s[:i] + "," + s[i:]
	}
	return s
}

func lowerFirst(s string) string {
	r, size := utf8.DecodeRuneInString(s)
	return string(unicode.ToLower(r)) + s[size:]
}
