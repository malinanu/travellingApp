package coretags

import (
	"encoding/json"
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"
)

func tag(slug, cat, label string, syn ...string) Tag {
	return Tag{Slug: slug, Category: cat, Label: label, Synonyms: syn, Related: []string{}, Translations: map[string]string{}, Active: true}.Clean()
}

func TestNormalizeKey(t *testing.T) {
	for in, want := range map[string]string{
		"  Roof Top ":      "roof-top",
		"roof_top":         "roof-top",
		"Roof   top\tbar":  "roof-top-bar",
		"Diving & Snorkel": "diving-&-snorkel",
		"":                 "",
	} {
		if got := NormalizeKey(in); got != want {
			t.Errorf("NormalizeKey(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestSlugFromLabel(t *testing.T) {
	for in, want := range map[string]string{"Roof Top Bar": "roof-top-bar", "Café & Bakery!": "caf-bakery", "!!": ""} {
		if got := SlugFromLabel(in); got != want {
			t.Errorf("SlugFromLabel(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestCleanDropsRepeatsAndOwnWords(t *testing.T) {
	got := Tag{Slug: "rooftop", Label: "Rooftop", Synonyms: []string{" roof top ", "Roof_Top", "rooftop", "", "sky bar"},
		Related: []string{"rooftop", "bar", "bar"}, Translations: map[string]string{"SI": " x ", "ta": " "}}.Clean()
	if !slices.Equal(got.Synonyms, []string{"roof top", "sky bar"}) {
		t.Errorf("synonyms = %q", got.Synonyms)
	}
	if !slices.Equal(got.Related, []string{"bar"}) {
		t.Errorf("related = %q", got.Related)
	}
	if len(got.Translations) != 1 || got.Translations["si"] != "x" {
		t.Errorf("translations = %v", got.Translations)
	}
}

func TestValidate(t *testing.T) {
	base := func() []Tag {
		return []Tag{tag("rooftop", "vibe", "Rooftop", "roof top"), tag("bar", "food", "Bar", "pub")}
	}
	if err := Validate(base()); err != nil {
		t.Fatalf("valid set: %v", err)
	}
	cases := map[string]func([]Tag) []Tag{
		"bad slug":        func(ts []Tag) []Tag { ts[0].Slug = "Roof Top"; return ts },
		"bad category":    func(ts []Tag) []Tag { ts[0].Category = "nope"; return ts },
		"empty label":     func(ts []Tag) []Tag { ts[0].Label = ""; return ts },
		"word collision":  func(ts []Tag) []Tag { ts[1].Synonyms = []string{"Roof_Top"}; return ts },
		"label collision": func(ts []Tag) []Tag { ts[1].Label = "rooftop"; return ts },
		"unknown related": func(ts []Tag) []Tag { ts[0].Related = []string{"nope"}; return ts },
		"unknown parent":  func(ts []Tag) []Tag { ts[0].Parent = "nope"; return ts },
		"parent loop": func(ts []Tag) []Tag {
			ts[0].Parent, ts[1].Parent = "bar", "rooftop"
			return ts
		},
		"bad language":      func(ts []Tag) []Tag { ts[0].Translations = map[string]string{"sinhala": "x"}; return ts },
		"comma synonym":     func(ts []Tag) []Tag { ts[0].Synonyms = []string{"a, b"}; return ts },
		"duplicate slug":    func(ts []Tag) []Tag { return append(ts, tag("bar", "food", "Other")) },
		"merged but active": func(ts []Tag) []Tag { ts[1].MergedInto = "rooftop"; return ts },
		"merged into inactive": func(ts []Tag) []Tag {
			ts[0].Active = false
			ts[1].Active, ts[1].MergedInto = false, "rooftop"
			return ts
		},
	}
	for name, mod := range cases {
		if err := Validate(mod(base())); err == nil {
			t.Errorf("%s: want an error", name)
		}
	}
	// An inactive tag may share words with an active one.
	ts := base()
	ts = append(ts, tag("roof-terrace", "vibe", "Roof terrace", "roof top"))
	ts[2].Active = false
	if err := Validate(ts); err != nil {
		t.Errorf("inactive tags don't claim words: %v", err)
	}
}

func TestMerge(t *testing.T) {
	tags := []Tag{
		tag("rooftop", "vibe", "Rooftop", "roof top"),
		tag("sky-bar", "food", "Sky bar", "skybar"),
		tag("nightlife", "vibe", "Nightlife"),
		tag("cocktails", "food", "Cocktails"),
	}
	tags[2].Related = []string{"sky-bar", "rooftop"}
	tags[3].Parent = "sky-bar"
	tags[0].Related = []string{"sky-bar"}

	changed, keys, err := Merge(tags, "sky-bar", "rooftop")
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(keys, []string{"sky-bar", "skybar"}) {
		t.Errorf("source keys = %q", keys)
	}
	after := Apply(tags, changed)
	if err := Validate(after); err != nil {
		t.Fatalf("merged set invalid: %v", err)
	}
	by := map[string]Tag{}
	for _, t := range after {
		by[t.Slug] = t
	}
	if src := by["sky-bar"]; src.Active || src.MergedInto != "rooftop" {
		t.Errorf("source after merge = %+v", src)
	}
	if dst := by["rooftop"]; !slices.Equal(dst.Synonyms, []string{"roof top", "sky-bar", "skybar"}) || len(dst.Related) != 0 {
		t.Errorf("target after merge: synonyms %q related %q", dst.Synonyms, dst.Related)
	}
	if !slices.Equal(by["nightlife"].Related, []string{"rooftop"}) {
		t.Errorf("related should point at the target once: %q", by["nightlife"].Related)
	}
	if by["cocktails"].Parent != "rooftop" {
		t.Errorf("child's parent = %q", by["cocktails"].Parent)
	}

	if _, _, err := Merge(after, "sky-bar", "nightlife"); err == nil {
		t.Error("merging an already merged tag must fail")
	}
	if _, _, err := Merge(after, "nightlife", "sky-bar"); err == nil {
		t.Error("merging into a merged tag must fail")
	}
	if _, _, err := Merge(after, "nightlife", "nightlife"); err == nil {
		t.Error("merging into itself must fail")
	}
}

func TestRewrite(t *testing.T) {
	got, changed := Rewrite([]string{"Sky Bar", "Sea view", "rooftop", "skybar"}, []string{"sky-bar", "skybar"}, "rooftop")
	if !changed || !slices.Equal(got, []string{"rooftop", "Sea view"}) {
		t.Errorf("Rewrite = %q, %v", got, changed)
	}
	if _, changed := Rewrite([]string{"Sea view"}, []string{"sky-bar"}, "rooftop"); changed {
		t.Error("nothing to rewrite must report no change")
	}
}

func TestDocument(t *testing.T) {
	tags := []Tag{
		tag("walkable", "transport", "Walkable"),
		tag("surf", "activity", "Surfing", "wave riding"),
		tag("old", "activity", "Old"),
	}
	tags[1].Related = []string{"old", "walkable"}
	tags[1].Translations = map[string]string{"si": "සර්ෆ්"}
	tags[2].Active = false
	body, etag, err := Document(tags)
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		Version    string      `json:"version"`
		Categories []Category  `json:"categories"`
		Tags       []PublicTag `json:"tags"`
	}
	if err := json.Unmarshal(body, &doc); err != nil {
		t.Fatal(err)
	}
	if etag != `"`+doc.Version+`"` || len(doc.Categories) != 5 {
		t.Errorf("etag %s version %s categories %d", etag, doc.Version, len(doc.Categories))
	}
	if len(doc.Tags) != 2 || doc.Tags[0].ID != "surf" || doc.Tags[1].ID != "walkable" {
		t.Fatalf("tags = %+v (active only, category order)", doc.Tags)
	}
	if !slices.Equal(doc.Tags[0].RelatedTags, []string{"walkable"}) || !slices.Equal(doc.Tags[0].Aliases, []string{"wave riding"}) {
		t.Errorf("surf = %+v", doc.Tags[0])
	}
	if doc.Tags[1].Aliases == nil || doc.Tags[1].RelatedTags == nil {
		t.Error("empty lists must be [] for the app's parser")
	}
	// Same tags, same ETag; an edit changes it.
	_, etag2, _ := Document(tags)
	tags[0].Synonyms = []string{"on foot"}
	_, etag3, _ := Document(tags)
	if etag2 != etag || etag3 == etag {
		t.Errorf("etags %s %s %s", etag, etag2, etag3)
	}
}

// The migration seeds core_tags from the app's compiled list, which stays
// the app's offline fallback; they must not drift apart.
func TestSeedMatchesAppFallback(t *testing.T) {
	dart, err := os.ReadFile("../../../app/lib/data/catalog/tag_taxonomy.dart")
	if err != nil {
		t.Skipf("app source not here: %v", err)
	}
	sql, err := os.ReadFile("../store/postgres/migrations/186_core_tags.sql")
	if err != nil {
		t.Fatal(err)
	}
	quoted := regexp.MustCompile(`'((?:[^']|'')*)'`)
	unq := func(s string) []string {
		var out []string
		for _, m := range quoted.FindAllStringSubmatch(s, -1) {
			out = append(out, strings.ReplaceAll(m[1], "''", "'"))
		}
		return out
	}
	// Seed rows: ('slug', 'category', 'Label', ARRAY[...]::text[] | '{}'::text[], ...
	rowRe := regexp.MustCompile(`(?m)^\s*\('([a-z0-9-]+)', '(\w+)', '((?:[^']|'')*)', (ARRAY\[[^\]]*\]|'\{\}')`)
	var seed []Tag
	for _, m := range rowRe.FindAllStringSubmatch(string(sql), -1) {
		syn := []string{}
		if strings.HasPrefix(m[4], "ARRAY") {
			syn = unq(m[4])
		}
		seed = append(seed, Tag{Slug: m[1], Category: m[2], Label: strings.ReplaceAll(m[3], "''", "'"), Synonyms: syn, Active: true})
	}
	defRe := regexp.MustCompile(`(?s)TagDefinition\(\s*id: '([^']+)',\s*label: '((?:[^'\\]|\\')+)',\s*category: TagCategory\.(\w+),(?:\s*aliases: \[(.*?)\],)?`)
	var app []Tag
	for _, m := range defRe.FindAllStringSubmatch(string(dart), -1) {
		syn := unq(m[4])
		if syn == nil {
			syn = []string{}
		}
		app = append(app, Tag{Slug: m[1], Category: m[3], Label: strings.ReplaceAll(m[2], `\'`, "'"), Synonyms: syn, Active: true})
	}
	if len(seed) == 0 || len(seed) != len(app) {
		t.Fatalf("seed has %d tags, the app's fallback %d", len(seed), len(app))
	}
	for i := range seed {
		if seed[i].Slug != app[i].Slug || seed[i].Category != app[i].Category || seed[i].Label != app[i].Label || !slices.Equal(seed[i].Synonyms, app[i].Synonyms) {
			t.Errorf("tag %d: seed %+v, app %+v", i, seed[i], app[i])
		}
	}
	// The seed itself passes every rule.
	for i := range seed {
		seed[i].Related, seed[i].Translations = []string{}, map[string]string{}
	}
	if err := Validate(seed); err != nil {
		t.Errorf("seed: %v", err)
	}
}
