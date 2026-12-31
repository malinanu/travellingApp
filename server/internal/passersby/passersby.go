// Package passersby works out the vendor "People passing by" insight: how
// many travellers came near a business in a week, how many stopped in, the
// traveller type that passes most, and an offer idea that fits that type
// and the business's category.
//
// Where the numbers come from: travellers with "Learn my taste" on (and
// Nearby alerts on) report, for the places their phone watches (saved
// places, trip stops, today's plan), a "pass" when they came near and left
// within a few minutes and a "dwell" with the minutes they stayed
// (migrations 216 and 218). Nothing else about a person is used, and no
// business or admin ever sees one person: every count is shown only when
// at least MinPeople different travellers are behind it.
package passersby

import (
	"fmt"
	"sort"
	"strings"
)

// SettingsKey is the platform_settings key the config is stored under.
const SettingsKey = "passers_by"

// Analytics levels, the same names as the vendor package's analytics level
// (httpapi.AnalyticsNone/Basic/Full). Which packages have which level is
// set in the admin Package Builder.
const (
	LevelNone  = "none"
	LevelBasic = "basic"
	LevelFull  = "full"
)

// FloorPeople is the smallest MinPeople an admin may set, so a count can
// never point to one or two people.
const FloorPeople = 5

// Idea is one offer idea. Tag is a Core Engine tag slug ("" for any type).
// For is a vendor segment (food_and_drink, things_to_do, shopping,
// services, brand) or a category id, "" for any business. Text may use
// {type} for the traveller type's name.
type Idea struct {
	Tag  string `json:"tag"`
	For  string `json:"for"`
	Text string `json:"text"`
}

// Config is the admin's settings (Admin > Passers-by).
type Config struct {
	// Enabled turns the insight on for vendors and in the weekly email.
	Enabled bool `json:"enabled"`
	// CountLevel is the analytics level a plan needs to see the counts;
	// OfferLevel the level it needs for the traveller type and offer idea.
	CountLevel string `json:"countLevel"`
	OfferLevel string `json:"offerLevel"`
	// MinPeople: the fewest different travellers behind any number shown.
	MinPeople int `json:"minPeople"`
	// WindowDays is how far back the vendor Reports page looks.
	WindowDays int `json:"windowDays"`
	// VisitMinMinutes: a stay this long or longer counts as stopping in.
	VisitMinMinutes int `json:"visitMinMinutes"`
	// Ideas are the offer ideas, picked by the top type's tags and the
	// business's category (PickIdea).
	Ideas []Idea `json:"ideas"`
}

const maxIdeas = 300

// Defaults: on, counts with basic analytics (Growth), the type and offer
// idea with full analytics (Pro), 10 people, the last 7 days, 5 minutes.
func Defaults() Config {
	return Config{
		Enabled: true, CountLevel: LevelBasic, OfferLevel: LevelFull,
		MinPeople: 10, WindowDays: 7, VisitMinMinutes: 5, Ideas: DefaultIdeas(),
	}
}

// Validate says what's wrong with an admin's settings, in plain words.
func (c Config) Validate() error {
	level := map[string]bool{LevelNone: true, LevelBasic: true, LevelFull: true}
	if !level[c.CountLevel] || !level[c.OfferLevel] {
		return fmt.Errorf("pick which analytics level sees the counts and the offer ideas")
	}
	rank := map[string]int{LevelNone: 0, LevelBasic: 1, LevelFull: 2}
	if rank[c.OfferLevel] < rank[c.CountLevel] {
		return fmt.Errorf("offer ideas can't need a lower plan than the counts they come with")
	}
	if c.MinPeople < FloorPeople || c.MinPeople > 10000 {
		return fmt.Errorf("the fewest people behind a number must be between %d and 10000", FloorPeople)
	}
	if c.WindowDays < 1 || c.WindowDays > 90 {
		return fmt.Errorf("the Reports page can look back 1 to 90 days")
	}
	if c.VisitMinMinutes < 1 || c.VisitMinMinutes > 600 {
		return fmt.Errorf("the shortest stay that counts as stopping in must be between 1 and 600 minutes")
	}
	if len(c.Ideas) > maxIdeas {
		return fmt.Errorf("keep the offer ideas to %d or fewer", maxIdeas)
	}
	for i, idea := range c.Ideas {
		t := strings.TrimSpace(idea.Text)
		if t == "" {
			return fmt.Errorf("offer idea %d has no text", i+1)
		}
		if len([]rune(t)) > 200 {
			return fmt.Errorf("offer idea %d is longer than 200 characters", i+1)
		}
	}
	return nil
}

// Clean trims the ideas and lower-cases their tag and category.
func (c Config) Clean() Config {
	ideas := make([]Idea, 0, len(c.Ideas))
	for _, idea := range c.Ideas {
		ideas = append(ideas, Idea{
			Tag:  strings.ToLower(strings.TrimSpace(idea.Tag)),
			For:  strings.ToLower(strings.TrimSpace(idea.For)),
			Text: strings.TrimSpace(idea.Text),
		})
	}
	c.Ideas = ideas
	return c
}

// Normalize returns c when it's valid and the defaults otherwise, so a
// broken saved value can't switch the k-anonymity minimum off.
func (c Config) Normalize() Config {
	c = c.Clean()
	if c.Validate() != nil {
		return Defaults()
	}
	return c
}

// TypeCount is how many different travellers of one traveller type came
// near the business.
type TypeCount struct {
	ID      string
	Label   string
	TopTags []string
	People  int
}

// Counts are a business's raw numbers for a period, before the minimum is
// applied. Types is most people first.
type Counts struct {
	PassedBy  int
	StoppedIn int
	Types     []TypeCount
}

// TopType is the traveller type that passes most.
type TopType struct {
	Label    string `json:"label"`
	SharePct int    `json:"sharePct"`
}

// Offer is the suggested offer for the top type.
type Offer struct {
	Text      string `json:"text"`
	TypeLabel string `json:"typeLabel"`
}

// Result is what a vendor or admin sees. A count is nil when fewer than
// MinPeople are behind it.
type Result struct {
	PassedBy  *int     `json:"passedBy"`
	StoppedIn *int     `json:"stoppedIn"`
	TopType   *TopType `json:"topType"`
	Offer     *Offer   `json:"offer"`
}

// Build applies the minimum to counts and, when withOffer, picks the top
// type and an offer idea for a business in category (its segment is
// segment).
func (c Config) Build(counts Counts, category, segment string, withOffer bool) Result {
	var r Result
	if counts.PassedBy < c.MinPeople {
		return r
	}
	n := counts.PassedBy
	r.PassedBy = &n
	if counts.StoppedIn >= c.MinPeople {
		v := counts.StoppedIn
		r.StoppedIn = &v
	}
	if !withOffer || len(counts.Types) == 0 {
		return r
	}
	types := append([]TypeCount(nil), counts.Types...)
	sort.SliceStable(types, func(i, j int) bool { return types[i].People > types[j].People })
	top := types[0]
	if top.People < c.MinPeople || strings.TrimSpace(top.Label) == "" {
		return r
	}
	share := top.People * 100 / n
	if share > 100 {
		share = 100
	}
	r.TopType = &TopType{Label: top.Label, SharePct: share}
	if text := PickIdea(c.Ideas, top.TopTags, category, segment); text != "" {
		r.Offer = &Offer{Text: strings.ReplaceAll(text, "{type}", top.Label), TypeLabel: top.Label}
	}
	return r
}

// PickIdea finds the idea that fits best: for one of the type's tags (in
// the type's order) and this category, then that tag and this segment,
// then that tag for any business; failing every tag, an idea for any type
// with the same order. "" when nothing fits.
func PickIdea(ideas []Idea, tags []string, category, segment string) string {
	category, segment = strings.ToLower(category), strings.ToLower(segment)
	fits := func(tag, forWhom string) string {
		for _, idea := range ideas {
			if idea.Tag == tag && idea.For == forWhom && idea.Text != "" {
				return idea.Text
			}
		}
		return ""
	}
	var order []string
	for _, k := range []string{category, segment} {
		if k != "" && (len(order) == 0 || order[0] != k) {
			order = append(order, k)
		}
	}
	order = append(order, "")
	for _, tag := range append(append([]string(nil), tags...), "") {
		for _, forWhom := range order {
			if t := fits(strings.ToLower(tag), forWhom); t != "" {
				return t
			}
		}
	}
	return ""
}
