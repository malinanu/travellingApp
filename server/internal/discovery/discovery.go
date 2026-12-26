// Package discovery holds the app's discovery merchandising: the "What's
// the plan today?" options, the quick searches on the search screen and the
// Local Guide's prompt chips (plain and rainy-day). Each slot starts from
// the built-in items below, which mirror the app's bundled fallback; an
// admin can relabel, reorder, hide, schedule and area-target them, and add
// new ones (table discovery_items, migration 184). A row replaces the
// built-in item with the same key or adds a new one, so no rows means the
// built-in lists.
package discovery

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf8"
)

// Slots.
const (
	SlotTodaysPlan       = "todays_plan"
	SlotSearchSuggestion = "search_suggestion"
	SlotGuidePrompt      = "guide_prompt"
	SlotGuidePromptRainy = "guide_prompt_rainy"
)

// Slots in the order the admin page shows them.
var Slots = []string{SlotTodaysPlan, SlotSearchSuggestion, SlotGuidePrompt, SlotGuidePromptRainy}

// ValidSlot reports whether s is a slot.
func ValidSlot(s string) bool { return slices.Contains(Slots, s) }

// Limits on what an admin can enter.
const (
	MaxKeyLen      = 48
	MaxLabelLen    = 40  // a chip
	MaxPromptLen   = 120 // a guide prompt is a whole question
	MaxSubtitleLen = 80
	MaxQueryLen    = 120
	MaxTags        = 8
	MaxTagLen      = 30
	MaxAreas       = 20
)

// Languages the app ships besides English; translations use these codes.
var Languages = []string{"si", "nl", "de", "fr", "ru"}

// Icons the app knows (app/lib/data/catalog/discovery.dart maps each one to
// a Material icon). An unknown or empty icon shows the default sparkle.
var Icons = []string{
	"auto_awesome", "local_bar", "favorite", "family", "cafe", "music", "explore",
	"headphones", "stories", "route", "lightbulb", "landscape", "fort", "temple",
	"terrain", "celebration", "beach", "restaurant", "nightlife", "spa", "hiking",
	"park", "shopping", "event", "star", "offer", "sunny", "rainy", "festival",
	"sailing", "surfing", "work", "chat",
}

var keyRE = regexp.MustCompile(`^[a-z0-9]+(_[a-z0-9]+)*$`)
var tagRE = regexp.MustCompile(`^[\p{L}\p{N}][\p{L}\p{N} '&-]*$`)

// ValidKey reports whether k can be an item key.
func ValidKey(k string) bool { return len(k) <= MaxKeyLen && keyRE.MatchString(k) }

// KeyFromLabel makes a key from a label ("Poya day temples" ->
// "poya_day_temples"), "" when nothing usable is left.
func KeyFromLabel(label string) string {
	var b strings.Builder
	under := false
	for _, r := range strings.ToLower(label) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
			under = false
		} else if b.Len() > 0 && !under {
			b.WriteByte('_')
			under = true
		}
	}
	k := strings.TrimRight(b.String(), "_")
	if len(k) > MaxKeyLen {
		k = strings.TrimRight(k[:MaxKeyLen], "_")
	}
	return k
}

// Translation is one language's wording of an item.
type Translation struct {
	Label    string `json:"label"`
	Subtitle string `json:"subtitle,omitempty"`
}

// Item is one entry of a slot as stored (and as the admin edits it).
type Item struct {
	Slot     string `json:"slot"`
	Key      string `json:"key"`
	Label    string `json:"label"`
	Subtitle string `json:"subtitle"`
	Icon     string `json:"icon"`
	// Query is what a search suggestion searches for, or the phrase a
	// typed Today's-plan option runs; empty means the label.
	Query string `json:"query"`
	// Moment is the built-in Today's-plan option whose matching an option
	// reuses (todays_plan only; empty for a typed option).
	Moment string `json:"moment"`
	// Tags are extra keywords a typed Today's-plan option adds to its
	// phrase for matching.
	Tags      []string `json:"tags"`
	SortOrder int      `json:"sortOrder"`
	// StartsOn / EndsOn bound the days the item shows (inclusive,
	// "2006-01-02" in the discovery time zone); empty is open-ended.
	StartsOn     string                 `json:"startsOn"`
	EndsOn       string                 `json:"endsOn"`
	Areas        []string               `json:"areas"`
	Translations map[string]Translation `json:"translations"`
	Hidden       bool                   `json:"hidden"`
}

// Merged is an item of the merged list, with where it came from: BuiltIn
// items ship with the app, Edited ones have a stored row (every added item
// does).
type Merged struct {
	Item
	BuiltIn bool `json:"builtIn"`
	Edited  bool `json:"edited"`
}

const dateLayout = "2006-01-02"

func builtin(slot string, sort int, key, label, subtitle, icon, query, moment string) Item {
	return Item{Slot: slot, Key: key, Label: label, Subtitle: subtitle, Icon: icon, Query: query, Moment: moment,
		SortOrder: sort, Tags: []string{}, Areas: []string{}, Translations: map[string]Translation{}}
}

// builtIns mirrors the app's bundled lists (todays_plan.dart,
// search_screen.dart, guide_screen.dart).
var builtIns = func() map[string][]Item {
	p, s, g, r := SlotTodaysPlan, SlotSearchSuggestion, SlotGuidePrompt, SlotGuidePromptRainy
	return map[string][]Item{
		p: {
			builtin(p, 10, "drinks_friends", "Drinks with friends", "Bars, cocktails and live music", "local_bar", "", "drinks_friends"),
			builtin(p, 20, "dinner_date", "Dinner date", "Romantic tables, sea views and sunsets", "favorite", "", "dinner_date"),
			builtin(p, 30, "family_dinner", "Family dinner", "Relaxed places the whole family enjoys", "family", "", "family_dinner"),
			builtin(p, 40, "coffee_work", "Coffee & work", "Quiet cafés with good Wi-Fi", "cafe", "", "coffee_work"),
			builtin(p, 50, "live_music", "Live music & events", "What's on near you tonight", "music", "", "live_music"),
			builtin(p, 60, "explore", "Explore & sights", "Temples, viewpoints and hidden gems", "explore", "", "explore"),
		},
		s: {
			builtin(s, 10, "audio_guides", "Audio guides", "", "headphones", "audio guides", ""),
			builtin(s, 20, "stories", "Stories", "", "stories", "stories", ""),
			builtin(s, 30, "itineraries", "Itineraries", "", "route", "itinerary", ""),
			builtin(s, 40, "tips", "Tips", "", "lightbulb", "tips", ""),
			builtin(s, 50, "sigiriya", "Sigiriya", "", "landscape", "Sigiriya", ""),
			builtin(s, 60, "galle", "Galle", "", "fort", "Galle", ""),
			builtin(s, 70, "kandy", "Kandy", "", "temple", "Kandy", ""),
			builtin(s, 80, "ella", "Ella", "", "terrain", "Ella", ""),
		},
		g: {
			builtin(g, 10, "dinner_tonight", "Where's good for dinner near me tonight?", "", "", "", ""),
			builtin(g, 20, "sunset_tonight", "Where's the move for sunset tonight?", "", "", "", ""),
			builtin(g, 30, "deals_now", "Any deals on right now?", "", "", "", ""),
			builtin(g, 40, "plan_trip", "Help me plan a trip", "", "", "", ""),
		},
		r: {
			builtin(r, 10, "rain_things", "What's good to do in the rain?", "", "", "", ""),
			builtin(r, 20, "work_sea_view", "Where can I work today with a sea view?", "", "", "", ""),
			builtin(r, 30, "deals_now", "Any deals on right now?", "", "", "", ""),
			builtin(r, 40, "plan_trip", "Help me plan a trip", "", "", "", ""),
		},
	}
}()

// BuiltIn returns the built-in item of slot with key.
func BuiltIn(slot, key string) (Item, bool) {
	i := slices.IndexFunc(builtIns[slot], func(it Item) bool { return it.Key == key })
	if i < 0 {
		return Item{}, false
	}
	return cloneItem(builtIns[slot][i]), true
}

// PlanMoments are the built-in Today's-plan options an option can reuse.
func PlanMoments() []Item {
	out := make([]Item, 0, len(builtIns[SlotTodaysPlan]))
	for _, it := range builtIns[SlotTodaysPlan] {
		out = append(out, cloneItem(it))
	}
	return out
}

func cloneItem(it Item) Item {
	it.Tags = append([]string{}, it.Tags...)
	it.Areas = append([]string{}, it.Areas...)
	tr := make(map[string]Translation, len(it.Translations))
	for k, v := range it.Translations {
		tr[k] = v
	}
	it.Translations = tr
	return it
}

// Merge lays the stored rows over the built-in items: one list per slot,
// hidden items included, in sort order (then key).
func Merge(rows []Item) map[string][]Merged {
	out := make(map[string][]Merged, len(Slots))
	for _, slot := range Slots {
		list := []Merged{}
		for _, b := range builtIns[slot] {
			list = append(list, Merged{Item: cloneItem(b), BuiltIn: true})
		}
		for _, r := range rows {
			if r.Slot != slot {
				continue
			}
			r = cloneItem(r)
			if i := slices.IndexFunc(list, func(m Merged) bool { return m.Key == r.Key }); i >= 0 {
				list[i] = Merged{Item: r, BuiltIn: list[i].BuiltIn, Edited: true}
			} else {
				list = append(list, Merged{Item: r, Edited: true})
			}
		}
		slices.SortStableFunc(list, func(a, b Merged) int {
			if a.SortOrder != b.SortOrder {
				return a.SortOrder - b.SortOrder
			}
			return strings.Compare(a.Key, b.Key)
		})
		out[slot] = list
	}
	return out
}

// LabelLimit is the longest label slot allows.
func LabelLimit(slot string) int {
	if slot == SlotGuidePrompt || slot == SlotGuidePromptRainy {
		return MaxPromptLen
	}
	return MaxLabelLen
}

// Normalize trims every field and drops what doesn't apply to the slot.
func Normalize(it Item) Item {
	it.Key = strings.TrimSpace(it.Key)
	it.Label = strings.TrimSpace(it.Label)
	it.Subtitle = strings.TrimSpace(it.Subtitle)
	it.Icon = strings.TrimSpace(it.Icon)
	it.Query = strings.TrimSpace(it.Query)
	it.Moment = strings.TrimSpace(it.Moment)
	it.StartsOn = strings.TrimSpace(it.StartsOn)
	it.EndsOn = strings.TrimSpace(it.EndsOn)
	tags := []string{}
	for _, t := range it.Tags {
		if t = strings.ToLower(strings.TrimSpace(t)); t != "" && !slices.Contains(tags, t) {
			tags = append(tags, t)
		}
	}
	areas := []string{}
	for _, a := range it.Areas {
		if a = strings.TrimSpace(a); a != "" && !slices.Contains(areas, a) {
			areas = append(areas, a)
		}
	}
	tr := map[string]Translation{}
	for lang, t := range it.Translations {
		t.Label, t.Subtitle = strings.TrimSpace(t.Label), strings.TrimSpace(t.Subtitle)
		if t.Label == "" && t.Subtitle == "" {
			continue
		}
		tr[strings.ToLower(strings.TrimSpace(lang))] = t
	}
	switch it.Slot {
	case SlotTodaysPlan:
		if it.Moment != "" {
			// A plan that reuses a built-in one matches like it.
			it.Query, tags = "", []string{}
		}
	case SlotSearchSuggestion:
		it.Moment, tags = "", []string{}
	default: // guide prompts: the label is the question
		it.Subtitle, it.Query, it.Moment, tags = "", "", "", []string{}
		for lang, t := range tr {
			t.Subtitle = ""
			tr[lang] = t
		}
	}
	it.Tags, it.Areas, it.Translations = tags, areas, tr
	return it
}

// Validate checks a normalised item. knownArea says whether an area ID
// exists. The message reads as a sentence.
func Validate(it Item, knownArea func(string) bool) error {
	if !ValidSlot(it.Slot) {
		return fmt.Errorf("unknown slot %q", it.Slot)
	}
	if !ValidKey(it.Key) {
		return fmt.Errorf("the key must use lowercase letters, numbers and single underscores (up to %d characters)", MaxKeyLen)
	}
	if it.Label == "" {
		return fmt.Errorf("enter a label")
	}
	if n := LabelLimit(it.Slot); utf8.RuneCountInString(it.Label) > n {
		return fmt.Errorf("keep the label to %d characters", n)
	}
	if utf8.RuneCountInString(it.Subtitle) > MaxSubtitleLen {
		return fmt.Errorf("keep the subtitle to %d characters", MaxSubtitleLen)
	}
	if utf8.RuneCountInString(it.Query) > MaxQueryLen {
		return fmt.Errorf("keep the search phrase to %d characters", MaxQueryLen)
	}
	if it.Icon != "" && !slices.Contains(Icons, it.Icon) {
		return fmt.Errorf("unknown icon %q", it.Icon)
	}
	if it.Moment != "" {
		if it.Slot != SlotTodaysPlan {
			return fmt.Errorf("only Today's plan options can reuse a plan")
		}
		if _, ok := BuiltIn(SlotTodaysPlan, it.Moment); !ok {
			return fmt.Errorf("unknown plan %q", it.Moment)
		}
	}
	if b, ok := BuiltIn(it.Slot, it.Key); ok && it.Slot == SlotTodaysPlan && it.Moment != b.Moment {
		return fmt.Errorf("a built-in plan keeps its own matching")
	}
	if len(it.Tags) > MaxTags {
		return fmt.Errorf("use up to %d keywords", MaxTags)
	}
	for _, t := range it.Tags {
		if utf8.RuneCountInString(t) > MaxTagLen || !tagRE.MatchString(t) {
			return fmt.Errorf("keyword %q: use words of up to %d characters", t, MaxTagLen)
		}
	}
	var start, end time.Time
	var err error
	if it.StartsOn != "" {
		if start, err = time.Parse(dateLayout, it.StartsOn); err != nil {
			return fmt.Errorf("the start date must be a date")
		}
	}
	if it.EndsOn != "" {
		if end, err = time.Parse(dateLayout, it.EndsOn); err != nil {
			return fmt.Errorf("the end date must be a date")
		}
	}
	if !start.IsZero() && !end.IsZero() && end.Before(start) {
		return fmt.Errorf("the end date is before the start date")
	}
	if len(it.Areas) > MaxAreas {
		return fmt.Errorf("target up to %d areas", MaxAreas)
	}
	for _, a := range it.Areas {
		if knownArea == nil || !knownArea(a) {
			return fmt.Errorf("unknown area %q", a)
		}
	}
	for lang, t := range it.Translations {
		if !slices.Contains(Languages, lang) {
			return fmt.Errorf("unknown language %q", lang)
		}
		if t.Label == "" {
			return fmt.Errorf("the %s wording needs a label", lang)
		}
		if n := LabelLimit(it.Slot); utf8.RuneCountInString(t.Label) > n {
			return fmt.Errorf("keep the %s label to %d characters", lang, n)
		}
		if utf8.RuneCountInString(t.Subtitle) > MaxSubtitleLen {
			return fmt.Errorf("keep the %s subtitle to %d characters", lang, MaxSubtitleLen)
		}
	}
	return nil
}

// Window says where day ("2006-01-02") falls against the item's dates:
// -1 not started, 0 on, 1 ended.
func (it Item) Window(day string) int {
	if it.StartsOn != "" && day < it.StartsOn {
		return -1
	}
	if it.EndsOn != "" && day > it.EndsOn {
		return 1
	}
	return 0
}

// Scheduled reports whether the item has a date window.
func (it Item) Scheduled() bool { return it.StartsOn != "" || it.EndsOn != "" }

// Served reports whether the public list carries the item on today: not
// hidden, not ended (a day of slack, for devices a time zone behind), and
// starting within lookaheadDays, so a device that last fetched yesterday
// can still switch it on at midnight. The app does the exact date check.
func (it Item) Served(today time.Time, lookaheadDays int) bool {
	if it.Hidden {
		return false
	}
	if it.EndsOn != "" && it.EndsOn < today.AddDate(0, 0, -1).Format(dateLayout) {
		return false
	}
	if it.StartsOn != "" && it.StartsOn > today.AddDate(0, 0, lookaheadDays).Format(dateLayout) {
		return false
	}
	return true
}

// Day is t's calendar day in loc as "2006-01-02".
func Day(t time.Time, loc *time.Location) string { return t.In(loc).Format(dateLayout) }
