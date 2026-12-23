// Package tripideas suggests multi-stop Sri Lanka routes for a visitor
// (POST /api/v1/trip-ideas). It is rule-based and deterministic: a fixed
// set of well-known route templates (culture triangle + hill country +
// south coast, ancient cities + east coast, ...) is filled from the
// destinations table, then filtered and ranked by the travel month
// (destinations' best months), the visitor's interests (tag overlap) and
// the trip length (nights split 2-3 per stop). No model call is needed.
package tripideas

import (
	"fmt"
	"math"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/spotto/server/internal/domain"
)

// MaxRoutes is the most routes Suggest returns.
const MaxRoutes = 3

// MaxDays bounds the trip length a request may ask for.
const MaxDays = 90

// Request is what the visitor tells us. Month is 1-12, or 0 for "any
// month". Interests are visitor interest ids (int_beaches, ...) or plain
// destination tags (beach, surf, ...).
type Request struct {
	Days               int      `json:"days"`
	Month              int      `json:"month"`
	Interests          []string `json:"interests"`
	Party              string   `json:"party"`
	StartDestinationID string   `json:"startDestinationId"`
}

// Stop is one base on a route.
type Stop struct {
	DestinationID string `json:"destinationId"`
	Nights        int    `json:"nights"`
}

// Route is one suggested trip.
type Route struct {
	Title string `json:"title"`
	Stops []Stop `json:"stops"`
	Why   string `json:"why"`
}

type templateStop struct {
	id string
	// weight is how central the stop is to the route (higher is kept
	// first when the trip is too short for every stop).
	weight float64
}

type template struct {
	key   string
	title string
	stops []templateStop // in travel order
}

// templates are the routes we know work, in travel order. A stop whose
// destination is missing or inactive is skipped.
var templates = []template{
	{"classic", "Culture triangle, tea country and the south coast", []templateStop{
		{"sigiriya", 3}, {"dambulla", 1}, {"kandy", 3}, {"nuwara-eliya", 2}, {"ella", 3}, {"yala", 1}, {"mirissa", 2.5}, {"galle", 2},
	}},
	{"east", "Ancient cities and the east coast", []templateStop{
		{"anuradhapura", 1.5}, {"sigiriya", 3}, {"polonnaruwa", 2}, {"trincomalee", 3}, {"pasikuda", 1.5},
	}},
	{"hill_surf_east", "Hill country and Arugam Bay", []templateStop{
		{"kandy", 2.5}, {"nuwara-eliya", 2}, {"ella", 3}, {"arugam-bay", 3},
	}},
	{"south_beaches", "South coast beaches", []templateStop{
		{"bentota", 1.5}, {"hikkaduwa", 1}, {"galle", 3}, {"unawatuna", 2}, {"mirissa", 3}, {"tangalle", 2},
	}},
	{"south_surf", "South coast surf", []templateStop{
		{"hikkaduwa", 1.5}, {"weligama", 3}, {"ahangama", 2.5}, {"hiriketiya", 2.5},
	}},
	{"wildlife_south", "Safaris and the deep south", []templateStop{
		{"udawalawe", 2.5}, {"yala", 3}, {"tangalle", 1.5}, {"mirissa", 2},
	}},
	{"ancient_cities", "Ancient cities", []templateStop{
		{"anuradhapura", 3}, {"polonnaruwa", 2.5}, {"sigiriya", 3}, {"dambulla", 1.5}, {"kandy", 2},
	}},
	{"tea_country", "Tea country by train", []templateStop{
		{"kandy", 3}, {"nuwara-eliya", 3}, {"haputale", 2}, {"ella", 3}, {"badulla", 1},
	}},
	{"north_east", "Jaffna and the east", []templateStop{
		{"jaffna", 3}, {"trincomalee", 3}, {"pasikuda", 2}, {"batticaloa", 1},
	}},
	{"west_coast", "Colombo and the west coast", []templateStop{
		{"colombo", 3}, {"negombo", 1.5}, {"bentota", 2.5}, {"kalutara", 1},
	}},
}

// interestTags maps visitor interest ids (taxonomy interest_chips) to the
// destination tags that satisfy them.
var interestTags = map[string][]string{
	"int_heritage_temples":  {"heritage"},
	"int_wildlife":          {"wildlife"},
	"int_beaches":           {"beach"},
	"int_hiking":            {"hiking"},
	"int_surfing":           {"surf"},
	"int_tea_country":       {"tea", "hill_country"},
	"int_viewpoints":        {"viewpoints"},
	"int_markets":           {"markets"},
	"int_culture_shows":     {"culture"},
	"int_wellness_ayurveda": {"wellness"},
	"int_food_trails":       {"food"},
}

var interestWords = map[string]string{
	"int_heritage_temples":  "temples and heritage",
	"int_wildlife":          "wildlife",
	"int_beaches":           "beaches",
	"int_hiking":            "hiking",
	"int_surfing":           "surfing",
	"int_tea_country":       "tea country",
	"int_viewpoints":        "viewpoints",
	"int_markets":           "markets",
	"int_culture_shows":     "culture",
	"int_wellness_ayurveda": "wellness and Ayurveda",
	"int_food_trails":       "food",
}

// Nights is how many nights a trip of days days spends: one fewer than
// the days, at least one.
func Nights(days int) int {
	if days <= 1 {
		return 1
	}
	return days - 1
}

// StopCount is how many bases a trip of n nights gets: about 2 nights each
// (the extra night goes to a favourite stop, so 2-3 nights per stop).
func StopCount(nights int) int {
	if k := nights / 2; k > 1 {
		return k
	}
	return 1
}

// SplitNights shares nights across len(scores) stops as evenly as possible.
// Leftover nights go to the highest-scoring stops (earlier stops win ties).
func SplitNights(nights int, scores []float64) []int {
	k := len(scores)
	if k == 0 {
		return nil
	}
	out := make([]int, k)
	for i := range out {
		out[i] = nights / k
	}
	order := make([]int, k)
	for i := range order {
		order[i] = i
	}
	sort.SliceStable(order, func(a, b int) bool { return scores[order[a]] > scores[order[b]] })
	for i := 0; i < nights%k; i++ {
		out[order[i]]++
	}
	return out
}

// normalizedInterests lowercases, de-duplicates and keeps the interests we
// can match (known interest ids or plain tags).
func normalizedInterests(in []string) []string {
	out := []string{}
	for _, s := range in {
		s = strings.TrimSpace(strings.ToLower(s))
		if s == "" || slices.Contains(out, s) {
			continue
		}
		out = append(out, s)
	}
	return out
}

func tagsFor(interest string) []string {
	if t, ok := interestTags[interest]; ok {
		return t
	}
	return []string{interest}
}

func hasAnyTag(d domain.Destination, tags []string) bool {
	for _, t := range tags {
		if slices.Contains(d.Tags, t) {
			return true
		}
	}
	return false
}

func interestHits(d domain.Destination, interests []string) int {
	n := 0
	for _, in := range interests {
		if hasAnyTag(d, tagsFor(in)) {
			n++
		}
	}
	return n
}

type candidate struct {
	dest   domain.Destination
	index  int // position in the (oriented) template
	weight float64
	score  float64
	forced bool
}

type built struct {
	route     Route
	score     float64
	inSeason  bool
	order     int
	signature string
}

// Suggest returns up to MaxRoutes routes for req, built only from dests
// (inactive ones are ignored). The result is deterministic for the same
// input. It returns an empty slice, never nil.
func Suggest(dests []domain.Destination, req Request) []Route {
	byID := map[string]domain.Destination{}
	for _, d := range dests {
		if d.Active {
			byID[d.ID] = d
		}
	}
	days := req.Days
	if days < 1 {
		days = 1
	}
	if days > MaxDays {
		days = MaxDays
	}
	nights := Nights(days)
	interests := normalizedInterests(req.Interests)
	party := strings.ToLower(strings.TrimSpace(req.Party))
	start, hasStart := byID[strings.TrimSpace(strings.ToLower(req.StartDestinationID))]

	var all []built
	for ti, tpl := range templates {
		b, ok := buildRoute(tpl, ti, byID, nights, req.Month, interests, party, start, hasStart)
		if ok {
			all = append(all, b)
		}
	}
	sort.SliceStable(all, func(i, j int) bool {
		if all[i].score != all[j].score {
			return all[i].score > all[j].score
		}
		return all[i].order < all[j].order
	})

	// Routes mostly in season come first; out-of-season ones are used only
	// when nothing fits the month.
	pick := func(wantSeason bool, out []Route, seen map[string]bool) []Route {
		for _, b := range all {
			if len(out) >= MaxRoutes {
				break
			}
			if b.inSeason != wantSeason || seen[b.signature] {
				continue
			}
			seen[b.signature] = true
			out = append(out, b.route)
		}
		return out
	}
	seen := map[string]bool{}
	out := pick(true, []Route{}, seen)
	if len(out) == 0 {
		out = pick(false, out, seen)
	}
	return out
}

func buildRoute(tpl template, order int, byID map[string]domain.Destination, nights, month int,
	interests []string, party string, start domain.Destination, hasStart bool) (built, bool) {
	stops := slices.Clone(tpl.stops)
	// A start that's on the route comes first. If it's in the second half
	// the route is travelled backwards; the stops behind the start are
	// visited last, nearest first.
	startIdx := indexOf(stops, start.ID, hasStart)
	if startIdx >= 0 && startIdx*2 >= len(stops) {
		slices.Reverse(stops)
	}
	from := max(indexOf(stops, start.ID, hasStart), 0)

	var cands []candidate
	for i, s := range stops {
		d, ok := byID[s.id]
		if !ok {
			continue
		}
		index := i - from
		if i < from {
			index = len(stops) + (from - i)
		}
		c := candidate{dest: d, index: index, weight: s.weight}
		c.score = s.weight + float64(interestHits(d, interests))
		if month >= 1 && month <= 12 && d.InSeason(month) {
			c.score += 0.5
		}
		if hasStart && d.ID == start.ID {
			c.forced = true
		}
		cands = append(cands, c)
	}
	if len(cands) == 0 {
		return built{}, false
	}
	if hasStart && startIdx < 0 {
		// The start isn't on this route: begin there, then follow it.
		cands = append([]candidate{{dest: start, index: -1, weight: 1, score: 1, forced: true}}, cands...)
	}

	k := StopCount(nights)
	if k > len(cands) {
		k = len(cands)
	}
	var chosen []candidate
	var rest []candidate
	for _, c := range cands {
		if c.forced {
			chosen = append(chosen, c)
		} else {
			rest = append(rest, c)
		}
	}
	sort.SliceStable(rest, func(i, j int) bool {
		if rest[i].score != rest[j].score {
			return rest[i].score > rest[j].score
		}
		return rest[i].index < rest[j].index
	})
	for _, c := range rest {
		if len(chosen) >= k {
			break
		}
		chosen = append(chosen, c)
	}
	// Travel order, the start (if any) first.
	sort.SliceStable(chosen, func(i, j int) bool {
		if chosen[i].forced != chosen[j].forced {
			return chosen[i].forced
		}
		return chosen[i].index < chosen[j].index
	})

	scores := make([]float64, len(chosen))
	for i, c := range chosen {
		scores[i] = c.score
	}
	split := SplitNights(nights, scores)

	route := Route{Title: tpl.title, Stops: make([]Stop, len(chosen))}
	ids := make([]string, len(chosen))
	seasonal, weightSum := 0, 0.0
	for i, c := range chosen {
		route.Stops[i] = Stop{DestinationID: c.dest.ID, Nights: split[i]}
		ids[i] = c.dest.ID
		weightSum += c.weight
		if month < 1 || month > 12 || c.dest.InSeason(month) {
			seasonal++
		}
	}
	monthFit := float64(seasonal) / float64(len(chosen))

	var covered []string
	for _, in := range interests {
		for _, c := range chosen {
			if hasAnyTag(c.dest, tagsFor(in)) {
				covered = append(covered, in)
				break
			}
		}
	}
	interestFit := 0.0
	if len(interests) > 0 {
		interestFit = float64(len(covered)) / float64(len(interests))
	}

	score := 3*monthFit + 2*interestFit + 0.5*math.Min(weightSum/(3*float64(len(chosen))), 1)
	if hasStart && startIdx >= 0 {
		score += 0.5
	}
	switch party {
	case "family":
		if tpl.key == "south_surf" {
			score -= 0.75
		}
		if tpl.key == "wildlife_south" {
			score += 0.25
		}
	case "friends":
		if tpl.key == "south_surf" || tpl.key == "hill_surf_east" {
			score += 0.25
		}
	}

	route.Why = why(month, seasonal, len(chosen), covered, nights)
	return built{
		route:     route,
		score:     score,
		inSeason:  monthFit >= 0.5,
		order:     order,
		signature: strings.Join(ids, ","),
	}, true
}

func indexOf(stops []templateStop, id string, ok bool) int {
	if !ok {
		return -1
	}
	for i, s := range stops {
		if s.id == id {
			return i
		}
	}
	return -1
}

func why(month, seasonal, stops int, covered []string, nights int) string {
	var parts []string
	if month >= 1 && month <= 12 {
		m := time.Month(month).String()
		switch {
		case seasonal == stops && stops == 1:
			parts = append(parts, fmt.Sprintf("Dry season there in %s.", m))
		case seasonal == stops:
			parts = append(parts, fmt.Sprintf("Dry season at every stop in %s.", m))
		case seasonal == 0:
			parts = append(parts, fmt.Sprintf("Expect rain in %s.", m))
		default:
			parts = append(parts, fmt.Sprintf("Dry season at %d of %d stops in %s.", seasonal, stops, m))
		}
	}
	if len(covered) > 0 {
		words := make([]string, len(covered))
		for i, c := range covered {
			if w, ok := interestWords[c]; ok {
				words[i] = w
			} else {
				words[i] = strings.ReplaceAll(c, "_", " ")
			}
		}
		parts = append(parts, "Good for "+joinWords(words)+".")
	}
	if stops == 1 {
		parts = append(parts, fmt.Sprintf("%d %s in one place.", nights, plural(nights, "night")))
	} else {
		parts = append(parts, fmt.Sprintf("%d nights across %d stops.", nights, stops))
	}
	return strings.Join(parts, " ")
}

func plural(n int, word string) string {
	if n == 1 {
		return word
	}
	return word + "s"
}

func joinWords(w []string) string {
	switch len(w) {
	case 0:
		return ""
	case 1:
		return w[0]
	default:
		return strings.Join(w[:len(w)-1], ", ") + " and " + w[len(w)-1]
	}
}
