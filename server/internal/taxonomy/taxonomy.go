// Package taxonomy is Spotto's single source of truth for every tag,
// occasion, time block, budget tier and area ID (Matching & Onboarding
// Spec, section 3 and "Single source of truth"). The lists live in
// taxonomy.json, embedded at build time; the app and the web packages carry
// byte-for-byte copies (scripts/sync-taxonomy.sh, checked by
// TestCopiesMatchServer). Onboarding, the vendor portal, matching and
// analytics store these IDs, never labels.
//
// To add or change a tag, edit taxonomy.json, bump "version", run
// scripts/sync-taxonomy.sh and commit all three copies.
package taxonomy

import (
	"crypto/sha256"
	_ "embed"
	"encoding/json"
	"fmt"
	"math"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

//go:embed taxonomy.json
var raw []byte

// Kinds returned by Kind, one per ID prefix.
const (
	KindTimeBlock = "time_block" // tb_
	KindOccasion  = "occasion"   // occ_
	KindCompany   = "company"    // comp_
	KindVibe      = "vibe"       // vibe_
	KindFact      = "fact"       // feat_
	KindCuisine   = "cuisine"    // cui_
	KindDietary   = "dietary"    // diet_
	KindValue     = "value"      // val_
	KindTripFocus = "trip_focus" // trip_
	KindArea      = "area"       // area_
)

// Fact levels: a place fact holds for the whole venue, a mode fact only
// while that vendor mode is active.
const (
	LevelPlace = "place"
	LevelMode  = "mode"
)

// Item is an ID with its display label. VendorLabel, when set, is the
// wording the vendor portal uses for the same ID.
type Item struct {
	ID          string `json:"id"`
	Label       string `json:"label"`
	VendorLabel string `json:"vendor_label,omitempty"`
}

// TimeBlock is a named part of the day in Sri Lanka time. End may be
// earlier than Start when the block runs past midnight (tb_late).
type TimeBlock struct {
	ID    string `json:"id"`
	Label string `json:"label"`
	Start string `json:"start"` // "HH:MM"
	End   string `json:"end"`   // "HH:MM", exclusive
}

// AudienceVisitor marks occasions and interest chips meant for visitors
// planning a trip (sightseeing, beaches, tea country...). Entries without
// an audience are for everyone; the locals' onboarding leaves visitor
// chips out.
const AudienceVisitor = "visitor"

// Occasion is a chip users tap and vendors pick per mode.
type Occasion struct {
	ID                string   `json:"id"`
	Label             string   `json:"label"`
	Audience          string   `json:"audience,omitempty"`  // "" or AudienceVisitor
	AllowedTimeBlocks []string `json:"allowed_time_blocks"` // vendor side
	Adjacent          []string `json:"adjacent"`            // partial matches in scoring
}

// SliderWord is one U8 summary word and the slider range it covers.
type SliderWord struct {
	Min  float64 `json:"min"`
	Max  float64 `json:"max"`
	Word string  `json:"word"`
}

// Slider is one of the three 1–5 vibe sliders (energy, style, crowd).
// Labels are keyed by the slider value ("1", "3", "5").
type Slider struct {
	ID             string            `json:"id"`
	Min            int               `json:"min"`
	Max            int               `json:"max"`
	Default        float64           `json:"default"`
	Labels         map[string]string `json:"labels"`
	VendorQuestion string            `json:"vendor_question"`
	VendorLabels   map[string]string `json:"vendor_labels"`
	Summary        []SliderWord      `json:"summary"`
}

// Fact is a yes/no feature, verified by the field team. EventTag facts can
// also come from a vendor Event; Auto facts are set by the system (happy
// hour from a time-limited deal), not ticked by vendors.
type Fact struct {
	ID       string `json:"id"`
	Label    string `json:"label"`
	Level    string `json:"level"` // LevelPlace or LevelMode
	EventTag bool   `json:"event_tag,omitempty"`
	Auto     bool   `json:"auto,omitempty"`
}

// TripFocus is a phase-2 trip focus and the tags it boosts while a trip
// is active (affinity at least TripFocusBoostMin).
type TripFocus struct {
	ID          string   `json:"id"`
	Label       string   `json:"label"`
	Phase       int      `json:"phase"`
	BoostedTags []string `json:"boosted_tags"`
}

// BudgetTier is a spend-per-person band. MinLKR is inclusive and MaxLKR
// exclusive; the top tier has no MaxLKR.
type BudgetTier struct {
	Tier       int    `json:"tier"`
	Label      string `json:"label"`
	RangeLabel string `json:"range_label"`
	MinLKR     int    `json:"min_lkr"`
	MaxLKR     *int   `json:"max_lkr"`
}

// AreaDef is a named area with a centre point and radius.
type AreaDef struct {
	ID       string  `json:"id"`
	Name     string  `json:"name"`
	Lat      float64 `json:"lat"`
	Lng      float64 `json:"lng"`
	RadiusKm float64 `json:"radius_km"`
}

// PhotoTile is one of the U3 onboarding photos and the values a pick adds.
type PhotoTile struct {
	ID     string   `json:"id"`
	Shows  string   `json:"shows"`
	Image  *string  `json:"image"`
	Energy float64  `json:"energy"`
	Style  float64  `json:"style"`
	Crowd  float64  `json:"crowd"`
	Tags   []string `json:"tags"`
}

// InterestChip is a U7 onboarding chip and the tags it sets.
type InterestChip struct {
	ID       string   `json:"id"`
	Label    string   `json:"label"`
	Audience string   `json:"audience,omitempty"` // "" or AudienceVisitor
	Tags     []string `json:"tags"`
}

// Taxonomy is the parsed taxonomy.json.
type Taxonomy struct {
	Version           string         `json:"version"`
	Timezone          string         `json:"timezone"`
	Currency          string         `json:"currency"`
	TimeBlockFallback string         `json:"time_block_fallback"`
	TimeBlocks        []TimeBlock    `json:"time_blocks"`
	Occasions         []Occasion     `json:"occasions"`
	Company           []Item         `json:"company"`
	Sliders           []Slider       `json:"sliders"`
	VibeTags          []Item         `json:"vibe_tags"`
	Facts             []Fact         `json:"facts"`
	Cuisines          []Item         `json:"cuisines"`
	Dietary           []Item         `json:"dietary"`
	Values            []Item         `json:"values"`
	TripFocusBoostMin float64        `json:"trip_focus_boost_min"`
	TripFocus         []TripFocus    `json:"trip_focus"`
	BudgetTiers       []BudgetTier   `json:"budget_tiers"`
	Areas             []AreaDef      `json:"areas"`
	PhotoTiles        []PhotoTile    `json:"photo_tiles"`
	InterestChips     []InterestChip `json:"interest_chips"`

	// Lookups built once by Get.
	kinds     map[string]string
	labels    map[string]string
	occasions map[string]*Occasion
	facts     map[string]*Fact
	areas     map[string]*AreaDef
	sliders   map[string]*Slider
	blocks    []blockRange
}

type blockRange struct {
	id         string
	start, end int // minutes after midnight; end < start wraps
}

var (
	once sync.Once
	etag string // of raw
	// current is what Get and Served return: the embedded taxonomy, or the
	// embedded one with the admin's list overlay applied (overlay.go).
	current atomic.Pointer[served]
)

// served is one immutable version of the taxonomy and its public body.
type served struct {
	t    *Taxonomy
	body []byte
	etag string
}

func loadBase() {
	once.Do(func() {
		t, err := Parse(raw)
		if err != nil {
			panic("taxonomy: " + err.Error())
		}
		etag = bodyETag(raw)
		current.Store(&served{t: t, body: raw, etag: etag})
	})
}

func bodyETag(b []byte) string {
	sum := sha256.Sum256(b)
	return fmt.Sprintf(`"%x"`, sum[:16])
}

// Get returns the taxonomy in use: the embedded one, parsed on first use,
// with any admin list overlay applied (ApplyOverlay). It panics if the
// embedded file is invalid, which the package tests rule out. The value
// must not be modified; it is replaced, never changed, by ApplyOverlay.
func Get() *Taxonomy {
	loadBase()
	return current.Load().t
}

// Raw returns the embedded taxonomy.json exactly as shipped. Callers must
// not modify it. GET /api/v1/taxonomy serves Served, which equals Raw until
// an admin overlay exists.
func Raw() []byte { return raw }

// ETag is a strong ETag for Raw (quoted hex of its SHA-256).
func ETag() string {
	loadBase()
	return etag
}

// Served returns the public taxonomy document (hidden list items left out)
// and its strong ETag. Callers must not modify the body.
func Served() (body []byte, etag string) {
	loadBase()
	c := current.Load()
	return c.body, c.etag
}

// Parse decodes a taxonomy document and builds its lookups.
func Parse(b []byte) (*Taxonomy, error) {
	var t Taxonomy
	if err := json.Unmarshal(b, &t); err != nil {
		return nil, err
	}
	if err := t.index(); err != nil {
		return nil, err
	}
	return &t, nil
}

func (t *Taxonomy) index() error {
	t.kinds = map[string]string{}
	t.labels = map[string]string{}
	t.occasions = map[string]*Occasion{}
	t.facts = map[string]*Fact{}
	t.areas = map[string]*AreaDef{}
	t.sliders = map[string]*Slider{}
	add := func(id, label, kind string) error {
		if id == "" {
			return fmt.Errorf("empty id in %s list", kind)
		}
		if _, dup := t.kinds[id]; dup {
			return fmt.Errorf("duplicate id %q", id)
		}
		if got := Kind(id); got != kind {
			return fmt.Errorf("id %q is in the %s list but its prefix says %q", id, kind, got)
		}
		t.kinds[id] = kind
		t.labels[id] = label
		return nil
	}
	for _, b := range t.TimeBlocks {
		if err := add(b.ID, b.Label, KindTimeBlock); err != nil {
			return err
		}
		start, err1 := parseHHMM(b.Start)
		end, err2 := parseHHMM(b.End)
		if err1 != nil || err2 != nil {
			return fmt.Errorf("time block %s: bad start/end", b.ID)
		}
		t.blocks = append(t.blocks, blockRange{id: b.ID, start: start, end: end})
	}
	for i := range t.Occasions {
		o := &t.Occasions[i]
		if err := add(o.ID, o.Label, KindOccasion); err != nil {
			return err
		}
		t.occasions[o.ID] = o
	}
	for _, list := range []struct {
		items []Item
		kind  string
	}{
		{t.Company, KindCompany}, {t.VibeTags, KindVibe}, {t.Cuisines, KindCuisine},
		{t.Dietary, KindDietary}, {t.Values, KindValue},
	} {
		for _, it := range list.items {
			if err := add(it.ID, it.Label, list.kind); err != nil {
				return err
			}
		}
	}
	for i := range t.Facts {
		f := &t.Facts[i]
		if f.Level != LevelPlace && f.Level != LevelMode {
			return fmt.Errorf("fact %s: level %q", f.ID, f.Level)
		}
		if err := add(f.ID, f.Label, KindFact); err != nil {
			return err
		}
		t.facts[f.ID] = f
	}
	for _, f := range t.TripFocus {
		if err := add(f.ID, f.Label, KindTripFocus); err != nil {
			return err
		}
	}
	for i := range t.Areas {
		a := &t.Areas[i]
		if err := add(a.ID, a.Name, KindArea); err != nil {
			return err
		}
		t.areas[a.ID] = a
	}
	for i := range t.Sliders {
		t.sliders[t.Sliders[i].ID] = &t.Sliders[i]
	}
	if t.TimeBlockFallback != "" && t.kinds[t.TimeBlockFallback] != KindTimeBlock {
		return fmt.Errorf("time_block_fallback %q is not a time block", t.TimeBlockFallback)
	}
	return nil
}

func parseHHMM(s string) (int, error) {
	h, m, ok := strings.Cut(s, ":")
	if !ok {
		return 0, fmt.Errorf("bad time %q", s)
	}
	hh, err1 := strconv.Atoi(h)
	mm, err2 := strconv.Atoi(m)
	if err1 != nil || err2 != nil || hh < 0 || hh > 23 || mm < 0 || mm > 59 {
		return 0, fmt.Errorf("bad time %q", s)
	}
	return hh*60 + mm, nil
}

// Kind tells what an ID is from its prefix alone (tb_, occ_, comp_, vibe_,
// feat_, cui_, diet_, val_, trip_, area_); "" for anything else. Use Has to
// check the ID actually exists.
func Kind(id string) string {
	prefix, _, ok := strings.Cut(id, "_")
	if !ok {
		return ""
	}
	switch prefix {
	case "tb":
		return KindTimeBlock
	case "occ":
		return KindOccasion
	case "comp":
		return KindCompany
	case "vibe":
		return KindVibe
	case "feat":
		return KindFact
	case "cui":
		return KindCuisine
	case "diet":
		return KindDietary
	case "val":
		return KindValue
	case "trip":
		return KindTripFocus
	case "area":
		return KindArea
	}
	return ""
}

// Has reports whether id is in the taxonomy (any list, areas included).
func Has(id string) bool { _, ok := Get().kinds[id]; return ok }

// Label returns the display label for id, or "" if it is unknown.
func Label(id string) string { return Get().labels[id] }

// FilterKnown keeps the IDs that are in the taxonomy, in order, without
// duplicates. The spec drops unknown IDs (e.g. from the free-text parser)
// before use. It never returns nil.
func FilterKnown(ids []string) []string {
	out := make([]string, 0, len(ids))
	seen := make(map[string]bool, len(ids))
	for _, id := range ids {
		id = strings.TrimSpace(id)
		if seen[id] || !Has(id) {
			continue
		}
		seen[id] = true
		out = append(out, id)
	}
	return out
}

// FactLevel returns LevelPlace or LevelMode for a fact ID, "" otherwise.
func FactLevel(id string) string {
	if f, ok := Get().facts[id]; ok {
		return f.Level
	}
	return ""
}

// BudgetTierForSpend maps a typical spend per person (food plus one drink,
// LKR) to tier 1–4. Each tier's minimum is inclusive: 1,500 is tier 2,
// 4,000 tier 3, 9,000 tier 4. Zero or negative spend is tier 1.
func BudgetTierForSpend(lkr int) int {
	tiers := Get().BudgetTiers
	for _, bt := range tiers {
		if lkr < bt.MinLKR {
			continue
		}
		if bt.MaxLKR == nil || lkr < *bt.MaxLKR {
			return bt.Tier
		}
	}
	if len(tiers) == 0 {
		return 0
	}
	return tiers[0].Tier
}

var colombo = func() *time.Location {
	loc, err := time.LoadLocation("Asia/Colombo")
	if err != nil {
		return time.FixedZone("Asia/Colombo", 5*3600+1800)
	}
	return loc
}()

// Colombo is Sri Lanka time; every taxonomy time means this zone.
func Colombo() *time.Location { return colombo }

// TimeBlockAt returns the time block for t in Sri Lanka time. Minutes no
// block covers (03:00–05:00) fall back to time_block_fallback (tb_late).
func TimeBlockAt(t time.Time) string {
	tx := Get()
	lt := t.In(colombo)
	m := lt.Hour()*60 + lt.Minute()
	for _, b := range tx.blocks {
		if b.start <= b.end {
			if m >= b.start && m < b.end {
				return b.id
			}
		} else if m >= b.start || m < b.end {
			return b.id
		}
	}
	return tx.TimeBlockFallback
}

// Area returns the area with this ID.
func Area(id string) (AreaDef, bool) {
	if a, ok := Get().areas[id]; ok {
		return *a, true
	}
	return AreaDef{}, false
}

// NearestArea returns the area whose centre is closest to lat/lng
// (straight-line). It does not check the radius, so a point anywhere in
// Sri Lanka gets an area; compare the distance to RadiusKm if that matters.
func NearestArea(lat, lng float64) (AreaDef, float64) {
	var best AreaDef
	bestKm := math.Inf(1)
	for _, a := range Get().Areas {
		if d := haversineKm(lat, lng, a.Lat, a.Lng); d < bestKm {
			best, bestKm = a, d
		}
	}
	return best, bestKm
}

func haversineKm(lat1, lng1, lat2, lng2 float64) float64 {
	const r = 6371.0
	rad := math.Pi / 180
	dLat := (lat2 - lat1) * rad
	dLng := (lng2 - lng1) * rad
	a := math.Sin(dLat/2)*math.Sin(dLat/2) +
		math.Cos(lat1*rad)*math.Cos(lat2*rad)*math.Sin(dLng/2)*math.Sin(dLng/2)
	return 2 * r * math.Asin(math.Sqrt(a))
}

// AdjacentOccasions returns the occasions adjacent to id (used for partial
// matches), nil for an unknown occasion or one with none.
func AdjacentOccasions(id string) []string {
	if o, ok := Get().occasions[id]; ok && len(o.Adjacent) > 0 {
		return append([]string(nil), o.Adjacent...)
	}
	return nil
}

// OccasionByID returns the occasion with this ID.
func OccasionByID(id string) (Occasion, bool) {
	if o, ok := Get().occasions[id]; ok {
		return *o, true
	}
	return Occasion{}, false
}

// SliderWordFor returns the U8 summary word for a slider value (e.g. energy
// 2.9 → "Easy buzz"). Each word covers values up to its Max; anything above
// the last Max gets the last word. "" for an unknown slider.
func SliderWordFor(slider string, value float64) string {
	s, ok := Get().sliders[slider]
	if !ok || len(s.Summary) == 0 {
		return ""
	}
	for _, w := range s.Summary {
		if value <= w.Max {
			return w.Word
		}
	}
	return s.Summary[len(s.Summary)-1].Word
}
