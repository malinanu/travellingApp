package taxonomy

// Admin overlay for two taxonomy lists: the vibe tags (vendor step V5,
// vibe words) and the U7 interest chips. taxonomy.json stays the built-in
// default; an admin can relabel, reorder, hide or add items, and those
// edits live in Postgres (taxonomy_list_items, migration 168). The API
// loads them and calls ApplyOverlay, so Get and Served reflect them.
//
// IDs never change and items are hidden, never deleted: users, match
// profiles and vendor modes store IDs, so a hidden item stays known to Get
// (Has, Label, InterestChips) and every saved choice keeps working; it is
// only left out of the public document the app and the vendor portal show.

import (
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"sort"
	"strings"
	"unicode/utf8"
)

// The lists an admin can edit (URL and table names).
const (
	ListVibeTags      = "vibe_tags"
	ListInterestChips = "interest_chips"
)

// Lengths the editor enforces.
const (
	MaxLabelLen       = 40
	MaxVendorLabelLen = 60
	maxIDLen          = 48
)

// OverlayItem is one stored admin edit: the whole item as the admin left
// it. For a built-in ID it replaces the embedded item; any other ID adds
// one. VendorLabel applies to vibe tags only, Tags to interest chips only.
type OverlayItem struct {
	List        string   `json:"list"`
	ID          string   `json:"id"`
	Label       string   `json:"label"`
	VendorLabel string   `json:"vendorLabel,omitempty"`
	Tags        []string `json:"tags,omitempty"`
	SortOrder   int      `json:"sortOrder"`
	Hidden      bool     `json:"hidden"`
}

// ListItem is one entry of a merged list as the admin editor shows it.
type ListItem struct {
	OverlayItem
	BuiltIn bool `json:"builtIn"` // in taxonomy.json
	Edited  bool `json:"edited"`  // has a stored admin edit
}

// TagOption is a tag an interest chip may set.
type TagOption struct {
	ID    string `json:"id"`
	Label string `json:"label"`
	Kind  string `json:"kind"`
}

var idPatterns = map[string]*regexp.Regexp{
	ListVibeTags:      regexp.MustCompile(`^vibe_[a-z0-9]+(_[a-z0-9]+)*$`),
	ListInterestChips: regexp.MustCompile(`^int_[a-z0-9]+(_[a-z0-9]+)*$`),
}

// ValidList reports whether list is one an admin can edit.
func ValidList(list string) bool { _, ok := idPatterns[list]; return ok }

// IDPrefix is the prefix every ID in list starts with.
func IDPrefix(list string) string {
	if list == ListVibeTags {
		return "vibe_"
	}
	return "int_"
}

// ValidID reports whether id is well formed for list.
func ValidID(list, id string) bool {
	re, ok := idPatterns[list]
	return ok && len(id) <= maxIDLen && re.MatchString(id)
}

// IDFromLabel makes an ID for list from a label ("Beach clubs" ->
// "int_beach_clubs"); "" when the label has no letters or digits.
func IDFromLabel(list, label string) string {
	var b strings.Builder
	sep := false
	for _, r := range strings.ToLower(label) {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9':
			if sep && b.Len() > 0 {
				b.WriteByte('_')
			}
			b.WriteRune(r)
			sep = false
		default:
			sep = true
		}
	}
	s := b.String()
	if s == "" {
		return ""
	}
	id := IDPrefix(list) + s
	if len(id) > maxIDLen {
		id = strings.TrimRight(id[:maxIDLen], "_")
	}
	return id
}

// chipTagKinds are the kinds of tag an interest chip may set: what a place
// or mode can carry. Areas, time blocks and trip focuses are not place tags.
var chipTagKinds = []string{KindOccasion, KindCompany, KindVibe, KindFact, KindCuisine, KindDietary, KindValue}

// ChipTagOptions lists the tags an interest chip may set, grouped by kind
// in taxonomy order (hidden vibe tags included: they still match).
func (t *Taxonomy) ChipTagOptions() []TagOption {
	out := []TagOption{}
	for _, o := range t.Occasions {
		out = append(out, TagOption{o.ID, o.Label, KindOccasion})
	}
	for _, l := range []struct {
		items []Item
		kind  string
	}{{t.Company, KindCompany}, {t.VibeTags, KindVibe}} {
		for _, it := range l.items {
			out = append(out, TagOption{it.ID, it.Label, l.kind})
		}
	}
	for _, f := range t.Facts {
		out = append(out, TagOption{f.ID, f.Label, KindFact})
	}
	for _, l := range []struct {
		items []Item
		kind  string
	}{{t.Cuisines, KindCuisine}, {t.Dietary, KindDietary}, {t.Values, KindValue}} {
		for _, it := range l.items {
			out = append(out, TagOption{it.ID, it.Label, l.kind})
		}
	}
	return out
}

type entry struct {
	ListItem
	idx int // position in taxonomy.json, then in the order added
}

// merge builds one list: the embedded items in their order (sort order
// 10, 20, ...), each replaced by its edit, then added items, all sorted by
// sort order (ties keep the embedded order).
func merge(list string, base []OverlayItem, edits []OverlayItem) []entry {
	out := make([]entry, 0, len(base)+len(edits))
	at := map[string]int{}
	for i, b := range base {
		b.SortOrder = (i + 1) * 10
		at[b.ID] = len(out)
		out = append(out, entry{ListItem{OverlayItem: b, BuiltIn: true}, i})
	}
	for _, e := range edits {
		if e.List != list {
			continue
		}
		if i, ok := at[e.ID]; ok {
			out[i].OverlayItem = e
			out[i].Edited = true
			continue
		}
		at[e.ID] = len(out)
		out = append(out, entry{ListItem{OverlayItem: e, Edited: true}, len(out)})
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].SortOrder != out[j].SortOrder {
			return out[i].SortOrder < out[j].SortOrder
		}
		return out[i].idx < out[j].idx
	})
	return out
}

func baseItems(base *Taxonomy) (vibe, chips []OverlayItem) {
	for _, v := range base.VibeTags {
		vibe = append(vibe, OverlayItem{List: ListVibeTags, ID: v.ID, Label: v.Label, VendorLabel: v.VendorLabel})
	}
	for _, c := range base.InterestChips {
		chips = append(chips, OverlayItem{List: ListInterestChips, ID: c.ID, Label: c.Label, Tags: slices.Clone(c.Tags)})
	}
	return vibe, chips
}

func embedded() *Taxonomy {
	t, err := Parse(raw)
	if err != nil {
		panic("taxonomy: " + err.Error())
	}
	return t
}

// Lists returns both merged lists, hidden items included, for the admin
// editor. It does not validate; Build does.
func Lists(edits []OverlayItem) (vibe, chips []ListItem) {
	bv, bc := baseItems(embedded())
	for _, e := range merge(ListVibeTags, bv, edits) {
		vibe = append(vibe, e.ListItem)
	}
	for _, e := range merge(ListInterestChips, bc, edits) {
		chips = append(chips, e.ListItem)
	}
	return vibe, chips
}

// checkItem validates one stored edit on its own.
func checkItem(e OverlayItem) error {
	if !ValidList(e.List) {
		return fmt.Errorf("unknown list %q", e.List)
	}
	if !ValidID(e.List, e.ID) {
		return fmt.Errorf("the ID %q must start with %s and use lowercase letters, numbers and underscores (up to %d)", e.ID, IDPrefix(e.List), maxIDLen)
	}
	if strings.TrimSpace(e.Label) == "" {
		return fmt.Errorf("%s needs a label", e.ID)
	}
	if utf8.RuneCountInString(e.Label) > MaxLabelLen {
		return fmt.Errorf("keep the label of %s to %d characters", e.ID, MaxLabelLen)
	}
	if utf8.RuneCountInString(e.VendorLabel) > MaxVendorLabelLen {
		return fmt.Errorf("keep the vendor wording of %s to %d characters", e.ID, MaxVendorLabelLen)
	}
	if e.List == ListInterestChips && len(e.Tags) == 0 {
		return fmt.Errorf("%s needs at least one tag, or it can't match any place", e.ID)
	}
	return nil
}

// Build returns the taxonomy with edits applied and its public document,
// without changing what Get returns. It fails when an edit is invalid, an
// ID is used twice, a chip sets an unknown tag, or a list would have no
// visible item. With no edits it returns the embedded taxonomy and Raw.
func Build(edits []OverlayItem) (*Taxonomy, []byte, error) {
	t := embedded()
	if len(edits) == 0 {
		return t, raw, nil
	}
	seen := map[string]bool{}
	for _, e := range edits {
		if err := checkItem(e); err != nil {
			return nil, nil, err
		}
		if seen[e.List+"/"+e.ID] {
			return nil, nil, fmt.Errorf("%s is listed twice", e.ID)
		}
		seen[e.List+"/"+e.ID] = true
	}
	bv, bc := baseItems(t)
	vibe, chips := merge(ListVibeTags, bv, edits), merge(ListInterestChips, bc, edits)

	t.VibeTags = make([]Item, 0, len(vibe))
	visibleVibe := []Item{}
	for _, e := range vibe {
		it := Item{ID: e.ID, Label: strings.TrimSpace(e.Label), VendorLabel: strings.TrimSpace(e.VendorLabel)}
		t.VibeTags = append(t.VibeTags, it)
		if !e.Hidden {
			visibleVibe = append(visibleVibe, it)
		}
	}
	// index re-checks every ID: prefix, uniqueness across all lists.
	if err := t.index(); err != nil {
		return nil, nil, err
	}
	t.InterestChips = make([]InterestChip, 0, len(chips))
	visibleChips := []InterestChip{}
	chipIDs := map[string]bool{}
	for _, e := range chips {
		if chipIDs[e.ID] {
			return nil, nil, fmt.Errorf("duplicate interest chip %q", e.ID)
		}
		chipIDs[e.ID] = true
		tags := []string{}
		for _, tag := range e.Tags {
			tag = strings.TrimSpace(tag)
			if !slices.Contains(chipTagKinds, t.kinds[tag]) {
				return nil, nil, fmt.Errorf("%s sets %q, which is not a tag a place can have", e.ID, tag)
			}
			if !slices.Contains(tags, tag) {
				tags = append(tags, tag)
			}
		}
		c := InterestChip{ID: e.ID, Label: strings.TrimSpace(e.Label), Tags: tags}
		t.InterestChips = append(t.InterestChips, c)
		if !e.Hidden {
			visibleChips = append(visibleChips, c)
		}
	}
	if len(visibleVibe) == 0 {
		return nil, nil, fmt.Errorf("keep at least one vibe tag visible")
	}
	if len(visibleChips) == 0 {
		return nil, nil, fmt.Errorf("keep at least one interest visible")
	}

	doc := map[string]json.RawMessage{}
	if err := json.Unmarshal(raw, &doc); err != nil {
		return nil, nil, err
	}
	vb, _ := json.Marshal(visibleVibe)
	cb, _ := json.Marshal(visibleChips)
	doc[ListVibeTags], doc[ListInterestChips] = vb, cb
	// A new version string so clients can tell this copy from the shipped
	// one; the embedded version stays in front.
	sum := bodyETag(append(append([]byte{}, vb...), cb...))
	t.Version = t.Version + "+" + strings.Trim(sum, `"`)[:8]
	vers, _ := json.Marshal(t.Version)
	doc["version"] = vers
	body, err := json.Marshal(doc)
	if err != nil {
		return nil, nil, err
	}
	return t, body, nil
}

// ApplyOverlay makes Get and Served use the embedded taxonomy with edits
// applied. On an error nothing changes. Safe for concurrent use.
func ApplyOverlay(edits []OverlayItem) error {
	loadBase()
	t, body, err := Build(edits)
	if err != nil {
		return err
	}
	e := etag
	if len(edits) > 0 {
		e = bodyETag(body)
	}
	current.Store(&served{t: t, body: body, etag: e})
	return nil
}
