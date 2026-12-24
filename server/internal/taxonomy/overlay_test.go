package taxonomy

import (
	"bytes"
	"encoding/json"
	"slices"
	"strings"
	"testing"
)

type servedDoc struct {
	Version       string         `json:"version"`
	VibeTags      []Item         `json:"vibe_tags"`
	InterestChips []InterestChip `json:"interest_chips"`
	Occasions     []Occasion     `json:"occasions"`
}

func decodeServed(t *testing.T, b []byte) servedDoc {
	t.Helper()
	var d servedDoc
	if err := json.Unmarshal(b, &d); err != nil {
		t.Fatalf("decode: %v", err)
	}
	return d
}

func ids[T any](xs []T, id func(T) string) []string {
	out := make([]string, len(xs))
	for i, x := range xs {
		out[i] = id(x)
	}
	return out
}

func itemID(i Item) string         { return i.ID }
func chipID(c InterestChip) string { return c.ID }

func TestBuildWithoutEditsIsEmbedded(t *testing.T) {
	_, body, err := Build(nil)
	if err != nil || !bytes.Equal(body, Raw()) {
		t.Fatalf("Build(nil) = %v, body equal %v", err, bytes.Equal(body, Raw()))
	}
}

func TestBuildAppliesEdits(t *testing.T) {
	edits := []OverlayItem{
		// relabel and move a built-in vibe tag to the front
		{List: ListVibeTags, ID: "vibe_social", Label: "Lively", VendorLabel: "Buzzing crowd", SortOrder: 1},
		// hide a built-in vibe tag
		{List: ListVibeTags, ID: "vibe_trendy", Label: "Trendy", SortOrder: 40, Hidden: true},
		// add a vibe tag at the end
		{List: ListVibeTags, ID: "vibe_beachy", Label: "Beachy", SortOrder: 1000},
		// add a chip that uses the new vibe tag, between two built-ins
		{List: ListInterestChips, ID: "int_beach_clubs", Label: "Beach clubs", Tags: []string{"vibe_beachy", "occ_party", "occ_party"}, SortOrder: 15},
		// hide a built-in chip
		{List: ListInterestChips, ID: "int_byob", Label: "BYOB", Tags: []string{"feat_byob"}, SortOrder: 130, Hidden: true},
	}
	tx, body, err := Build(edits)
	if err != nil {
		t.Fatal(err)
	}
	d := decodeServed(t, body)
	if !strings.HasPrefix(d.Version, Get().Version+"+") {
		t.Errorf("version %q", d.Version)
	}
	if len(d.Occasions) != len(Get().Occasions) {
		t.Errorf("other lists must be untouched")
	}
	gotVibe := ids(d.VibeTags, itemID)
	want := []string{"vibe_social", "vibe_chill", "vibe_romantic", "vibe_traditional", "vibe_nature", "vibe_beachy"}
	if !slices.Equal(gotVibe, want) {
		t.Errorf("served vibe tags = %v, want %v", gotVibe, want)
	}
	if d.VibeTags[0].Label != "Lively" || d.VibeTags[0].VendorLabel != "Buzzing crowd" {
		t.Errorf("relabel lost: %+v", d.VibeTags[0])
	}
	gotChips := ids(d.InterestChips, chipID)
	if gotChips[0] != "int_live_music" || gotChips[1] != "int_beach_clubs" || slices.Contains(gotChips, "int_byob") {
		t.Errorf("served chips = %v", gotChips)
	}
	if c := d.InterestChips[1]; !slices.Equal(c.Tags, []string{"vibe_beachy", "occ_party"}) {
		t.Errorf("chip tags = %v (duplicates must collapse)", c.Tags)
	}

	// Hidden items stay known server-side, so saved choices keep working.
	if tx.kinds["vibe_trendy"] != KindVibe || tx.labels["vibe_beachy"] != "Beachy" {
		t.Error("hidden or added vibe tags must stay in the lookups")
	}
	if !slices.ContainsFunc(tx.InterestChips, func(c InterestChip) bool { return c.ID == "int_byob" }) {
		t.Error("hidden chip must stay in InterestChips (match profiles map it to tags)")
	}
}

func TestBuildRejectsBadEdits(t *testing.T) {
	cases := map[string][]OverlayItem{
		"bad list":         {{List: "areas", ID: "area_x", Label: "X"}},
		"bad vibe id":      {{List: ListVibeTags, ID: "chill", Label: "X"}},
		"bad chip id":      {{List: ListInterestChips, ID: "int_Bad", Label: "X", Tags: []string{"occ_party"}}},
		"empty label":      {{List: ListVibeTags, ID: "vibe_x", Label: "  "}},
		"long label":       {{List: ListVibeTags, ID: "vibe_x", Label: strings.Repeat("a", MaxLabelLen+1)}},
		"chip no tags":     {{List: ListInterestChips, ID: "int_x", Label: "X"}},
		"chip unknown tag": {{List: ListInterestChips, ID: "int_x", Label: "X", Tags: []string{"occ_nope"}}},
		"chip area tag":    {{List: ListInterestChips, ID: "int_x", Label: "X", Tags: []string{"area_galle_fort"}}},
		"twice": {
			{List: ListVibeTags, ID: "vibe_x", Label: "X"},
			{List: ListVibeTags, ID: "vibe_x", Label: "Y"},
		},
	}
	for name, edits := range cases {
		if _, _, err := Build(edits); err == nil {
			t.Errorf("%s: want an error", name)
		}
	}
	// Hiding every vibe tag leaves vendors nothing to pick.
	var all []OverlayItem
	for i, v := range Get().VibeTags {
		all = append(all, OverlayItem{List: ListVibeTags, ID: v.ID, Label: v.Label, SortOrder: i, Hidden: true})
	}
	if _, _, err := Build(all); err == nil {
		t.Error("hiding every vibe tag must fail")
	}
}

func TestApplyOverlayChangesGetAndServed(t *testing.T) {
	t.Cleanup(func() { _ = ApplyOverlay(nil) })
	if err := ApplyOverlay([]OverlayItem{{List: ListVibeTags, ID: "vibe_beachy", Label: "Beachy", SortOrder: 999}}); err != nil {
		t.Fatal(err)
	}
	if !Has("vibe_beachy") || Label("vibe_beachy") != "Beachy" {
		t.Error("Get must see the added tag")
	}
	body, tag := Served()
	if bytes.Equal(body, Raw()) || tag == ETag() || tag[0] != '"' {
		t.Error("Served must change with the overlay")
	}
	// A bad overlay changes nothing.
	if err := ApplyOverlay([]OverlayItem{{List: ListVibeTags, ID: "nope", Label: "X"}}); err == nil {
		t.Fatal("want an error")
	}
	if !Has("vibe_beachy") {
		t.Error("a failed apply must keep the last good overlay")
	}
	if err := ApplyOverlay(nil); err != nil {
		t.Fatal(err)
	}
	body, tag = Served()
	if !bytes.Equal(body, Raw()) || tag != ETag() || Has("vibe_beachy") {
		t.Error("no overlay must serve the embedded document again")
	}
}

func TestListsAndIDFromLabel(t *testing.T) {
	vibe, chips := Lists([]OverlayItem{{List: ListInterestChips, ID: "int_new", Label: "New", Tags: []string{"occ_party"}, SortOrder: 5}})
	if len(vibe) != len(Get().VibeTags) || !vibe[0].BuiltIn || vibe[0].Edited || vibe[0].SortOrder != 10 {
		t.Errorf("vibe = %+v", vibe[0])
	}
	if chips[0].ID != "int_new" || chips[0].BuiltIn || !chips[0].Edited {
		t.Errorf("chips[0] = %+v", chips[0])
	}
	for in, want := range map[string]string{"Beach clubs": "int_beach_clubs", "  Café & bars!! ": "int_caf_bars", "!!": ""} {
		if got := IDFromLabel(ListInterestChips, in); got != want {
			t.Errorf("IDFromLabel(%q) = %q, want %q", in, got, want)
		}
	}
	if got := IDFromLabel(ListVibeTags, "Laid back"); got != "vibe_laid_back" || !ValidID(ListVibeTags, got) {
		t.Errorf("vibe id %q", got)
	}
}

func TestEmbeddedChipsPassOverlayRules(t *testing.T) {
	// Saving a built-in chip unchanged must always be accepted.
	var edits []OverlayItem
	for i, c := range Get().InterestChips {
		edits = append(edits, OverlayItem{List: ListInterestChips, ID: c.ID, Label: c.Label, Tags: c.Tags, SortOrder: (i + 1) * 10})
	}
	for i, v := range Get().VibeTags {
		edits = append(edits, OverlayItem{List: ListVibeTags, ID: v.ID, Label: v.Label, VendorLabel: v.VendorLabel, SortOrder: (i + 1) * 10})
	}
	_, body, err := Build(edits)
	if err != nil {
		t.Fatal(err)
	}
	d := decodeServed(t, body)
	if !slices.Equal(ids(d.InterestChips, chipID), ids(Get().InterestChips, chipID)) ||
		!slices.Equal(ids(d.VibeTags, itemID), ids(Get().VibeTags, itemID)) {
		t.Error("an unchanged overlay must keep the embedded order")
	}
}
