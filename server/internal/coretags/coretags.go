// Package coretags holds the rules for the Core Engine tags (table
// core_tags, migration 186): the activity, vibe, food, stay and transport
// tags the app's Core Engine normalises places, moments and free-text or
// voice queries to. Admins edit them (Settings > Core Engine tags) and the
// API serves the active ones at GET /api/v1/taxonomy/tags; the app fetches
// that at start and keeps its compiled list
// (app/lib/data/catalog/tag_taxonomy.dart) as the offline fallback.
//
// A slug never changes, because places, users.interests and saved
// preferences store it. A tag is deactivated or merged, never deleted.
package coretags

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Categories in display order, with their labels (tag_taxonomy.dart
// TagCategory).
var Categories = []Category{
	{ID: "activity", Label: "Activity"},
	{ID: "vibe", Label: "Vibe"},
	{ID: "food", Label: "Food & Drink"},
	{ID: "stay", Label: "Stay"},
	{ID: "transport", Label: "Transport"},
}

// Category is one top-level group of tags.
type Category struct {
	ID    string `json:"id"`
	Label string `json:"label"`
}

// Lengths and counts the editor enforces.
const (
	MaxSlugLen        = 48
	MaxLabelLen       = 60
	MaxSynonymLen     = 48
	MaxSynonyms       = 40
	MaxRelated        = 12
	MaxDescriptionLen = 200
)

// Tag is one Core Engine tag as stored.
type Tag struct {
	Slug         string            `json:"slug"`
	Category     string            `json:"category"`
	Label        string            `json:"label"`
	Synonyms     []string          `json:"synonyms"`
	Related      []string          `json:"related"`
	Parent       string            `json:"parent,omitempty"`
	Description  string            `json:"description,omitempty"`
	Translations map[string]string `json:"translations"`
	SortOrder    int               `json:"sortOrder"`
	Active       bool              `json:"active"`
	MergedInto   string            `json:"mergedInto,omitempty"`
}

var (
	slugRe = regexp.MustCompile(`^[a-z0-9]+(-[a-z0-9]+)*$`)
	langRe = regexp.MustCompile(`^[a-z]{2}$`)
	spaces = regexp.MustCompile(`\s+`)
)

// ValidSlug reports whether s is a well-formed slug.
func ValidSlug(s string) bool { return len(s) <= MaxSlugLen && slugRe.MatchString(s) }

// ValidCategory reports whether id is one of Categories.
func ValidCategory(id string) bool {
	return slices.ContainsFunc(Categories, func(c Category) bool { return c.ID == id })
}

// NormalizeKey is the form tags, labels and synonyms are compared in: trimmed,
// lower case, underscores and runs of spaces turned into hyphens. It must
// stay the same as _normalizeKey in tag_taxonomy.dart and normKeySQL in the
// store, so the server and the app resolve the same words.
func NormalizeKey(s string) string {
	s = strings.ReplaceAll(strings.ToLower(strings.TrimSpace(s)), "_", "-")
	return spaces.ReplaceAllString(s, "-")
}

// SlugFromLabel makes a slug from a label ("Roof Top Bar" -> "roof-top-bar");
// "" when the label has no letters or digits.
func SlugFromLabel(label string) string {
	var b strings.Builder
	sep := false
	for _, r := range strings.ToLower(label) {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9':
			if sep && b.Len() > 0 {
				b.WriteByte('-')
			}
			b.WriteRune(r)
			sep = false
		default:
			sep = true
		}
	}
	s := b.String()
	if len(s) > MaxSlugLen {
		s = strings.TrimRight(s[:MaxSlugLen], "-")
	}
	return s
}

// Keys are every normalised word that resolves to t: its slug, label and
// synonyms.
func (t Tag) Keys() []string {
	out := []string{}
	for _, w := range append([]string{t.Slug, t.Label}, t.Synonyms...) {
		if k := NormalizeKey(w); k != "" && !slices.Contains(out, k) {
			out = append(out, k)
		}
	}
	return out
}

// Clean trims every field, drops empty and repeated synonyms (and ones that
// only repeat the slug or label), repeated related tags and empty
// translations, and makes nil slices and maps empty.
func (t Tag) Clean() Tag {
	t.Slug = strings.TrimSpace(t.Slug)
	t.Category = strings.TrimSpace(t.Category)
	t.Label = strings.TrimSpace(t.Label)
	t.Parent = strings.TrimSpace(t.Parent)
	t.Description = strings.TrimSpace(t.Description)
	t.MergedInto = strings.TrimSpace(t.MergedInto)
	own := []string{NormalizeKey(t.Slug), NormalizeKey(t.Label)}
	syn := []string{}
	for _, s := range t.Synonyms {
		s = strings.TrimSpace(s)
		k := NormalizeKey(s)
		if k == "" || slices.Contains(own, k) {
			continue
		}
		own = append(own, k)
		syn = append(syn, s)
	}
	t.Synonyms = syn
	rel := []string{}
	for _, r := range t.Related {
		if r = strings.TrimSpace(r); r != "" && r != t.Slug && !slices.Contains(rel, r) {
			rel = append(rel, r)
		}
	}
	t.Related = rel
	tr := map[string]string{}
	for k, v := range t.Translations {
		if k, v = strings.ToLower(strings.TrimSpace(k)), strings.TrimSpace(v); v != "" {
			tr[k] = v
		}
	}
	t.Translations = tr
	return t
}

// Validate checks a whole set of tags (each already Cleaned): every rule a
// single tag must meet, plus that no word resolves to two active tags,
// related and parent tags exist, parents don't loop and merged tags point at
// an active tag. The message reads as a sentence for the admin.
func Validate(tags []Tag) error {
	bySlug := make(map[string]Tag, len(tags))
	for _, t := range tags {
		if !ValidSlug(t.Slug) {
			return fmt.Errorf("%q isn't a valid slug: use lowercase letters, numbers and single hyphens (up to %d)", t.Slug, MaxSlugLen)
		}
		if _, dup := bySlug[t.Slug]; dup {
			return fmt.Errorf("there are two tags with the slug %q", t.Slug)
		}
		bySlug[t.Slug] = t
	}
	owner := map[string]string{}
	for _, t := range tags {
		if !ValidCategory(t.Category) {
			return fmt.Errorf("%s: pick a category", t.Slug)
		}
		if t.Label == "" {
			return fmt.Errorf("%s: enter a label", t.Slug)
		}
		if utf8.RuneCountInString(t.Label) > MaxLabelLen {
			return fmt.Errorf("%s: keep the label to %d characters", t.Slug, MaxLabelLen)
		}
		if utf8.RuneCountInString(t.Description) > MaxDescriptionLen {
			return fmt.Errorf("%s: keep the description to %d characters", t.Slug, MaxDescriptionLen)
		}
		if len(t.Synonyms) > MaxSynonyms {
			return fmt.Errorf("%s: up to %d synonyms", t.Slug, MaxSynonyms)
		}
		for _, s := range t.Synonyms {
			if utf8.RuneCountInString(s) > MaxSynonymLen {
				return fmt.Errorf("%s: keep each synonym to %d characters (%q is longer)", t.Slug, MaxSynonymLen, s)
			}
			if strings.ContainsFunc(s, func(r rune) bool { return r == ',' || unicode.IsControl(r) }) {
				return fmt.Errorf("%s: put each synonym on its own (%q)", t.Slug, s)
			}
		}
		if len(t.Related) > MaxRelated {
			return fmt.Errorf("%s: up to %d related tags", t.Slug, MaxRelated)
		}
		for _, r := range t.Related {
			if _, ok := bySlug[r]; !ok {
				return fmt.Errorf("%s: related tag %q doesn't exist", t.Slug, r)
			}
		}
		for lang, v := range t.Translations {
			if !langRe.MatchString(lang) {
				return fmt.Errorf("%s: translation language %q must be a two-letter code", t.Slug, lang)
			}
			if utf8.RuneCountInString(v) > MaxLabelLen {
				return fmt.Errorf("%s: keep each translation to %d characters", t.Slug, MaxLabelLen)
			}
		}
		if t.Parent != "" {
			if t.Parent == t.Slug {
				return fmt.Errorf("%s: a tag can't be its own parent", t.Slug)
			}
			if _, ok := bySlug[t.Parent]; !ok {
				return fmt.Errorf("%s: parent tag %q doesn't exist", t.Slug, t.Parent)
			}
		}
		if t.MergedInto != "" {
			if t.Active {
				return fmt.Errorf("%s: a merged tag can't be active", t.Slug)
			}
			if into, ok := bySlug[t.MergedInto]; !ok || !into.Active || into.Slug == t.Slug {
				return fmt.Errorf("%s: merged into %q, which isn't an active tag", t.Slug, t.MergedInto)
			}
		}
		if !t.Active {
			continue
		}
		for _, k := range t.Keys() {
			if other, ok := owner[k]; ok {
				return fmt.Errorf("%q would mean both %s and %s; a word can belong to one active tag only", k, other, t.Slug)
			}
			owner[k] = t.Slug
		}
	}
	// Parent chains must end.
	for _, t := range tags {
		seen := map[string]bool{t.Slug: true}
		for p := t.Parent; p != ""; p = bySlug[p].Parent {
			if seen[p] {
				return fmt.Errorf("%s: its parent tags go round in a loop", t.Slug)
			}
			seen[p] = true
		}
	}
	return nil
}

// Sort orders tags by category (Categories order), then sort order, then
// slug.
func Sort(tags []Tag) {
	rank := map[string]int{}
	for i, c := range Categories {
		rank[c.ID] = i
	}
	sort.SliceStable(tags, func(i, j int) bool {
		a, b := tags[i], tags[j]
		if rank[a.Category] != rank[b.Category] {
			return rank[a.Category] < rank[b.Category]
		}
		if a.SortOrder != b.SortOrder {
			return a.SortOrder < b.SortOrder
		}
		return a.Slug < b.Slug
	})
}

// Merge folds source into target: target gains source's slug, label and
// synonyms as synonyms (so old words and stored slugs still resolve to it),
// source becomes inactive with MergedInto set, and every other tag that
// listed source as related or parent points at target instead. It returns
// the changed tags and source's keys (the words places and preferences are
// rewritten from). The caller validates the full result.
func Merge(tags []Tag, source, target string) (changed []Tag, sourceKeys []string, err error) {
	if source == target {
		return nil, nil, fmt.Errorf("pick a different tag to merge into")
	}
	si := slices.IndexFunc(tags, func(t Tag) bool { return t.Slug == source })
	ti := slices.IndexFunc(tags, func(t Tag) bool { return t.Slug == target })
	if si < 0 || ti < 0 {
		return nil, nil, fmt.Errorf("tag not found")
	}
	src, dst := tags[si], tags[ti]
	if src.MergedInto != "" {
		return nil, nil, fmt.Errorf("%s was already merged into %s", src.Slug, src.MergedInto)
	}
	if !dst.Active {
		return nil, nil, fmt.Errorf("%s isn't active; pick an active tag to merge into", dst.Slug)
	}
	sourceKeys = src.Keys()
	dst.Synonyms = append(slices.Clone(dst.Synonyms), append([]string{src.Slug, src.Label}, src.Synonyms...)...)
	dst = dst.Clean()
	if dst.Parent == src.Slug {
		dst.Parent = src.Parent
		if dst.Parent == dst.Slug {
			dst.Parent = ""
		}
	}
	src.Active = false
	src.MergedInto = dst.Slug
	changed = []Tag{src, dst}
	for i, t := range tags {
		if i == si || i == ti {
			continue
		}
		touched := false
		if t.Parent == src.Slug {
			t.Parent = dst.Slug
			touched = true
		}
		if slices.Contains(t.Related, src.Slug) {
			t.Related = slices.Clone(t.Related)
			for j, r := range t.Related {
				if r == src.Slug {
					t.Related[j] = dst.Slug
				}
			}
			t = t.Clean()
			touched = true
		}
		if touched {
			changed = append(changed, t)
		}
	}
	// The target's own related list may name the source.
	changed[1].Related = slices.DeleteFunc(slices.Clone(changed[1].Related), func(r string) bool { return r == src.Slug })
	return changed, sourceKeys, nil
}

// Apply replaces the tags in all with the same slug as a tag in changed and
// appends the rest.
func Apply(all, changed []Tag) []Tag {
	out := slices.Clone(all)
	for _, c := range changed {
		if i := slices.IndexFunc(out, func(t Tag) bool { return t.Slug == c.Slug }); i >= 0 {
			out[i] = c
		} else {
			out = append(out, c)
		}
	}
	return out
}

// Rewrite replaces every entry of list whose normalised form is one of keys
// with target, keeping order and dropping repeats of the same tag. It
// reports whether anything changed.
func Rewrite(list []string, keys []string, target string) ([]string, bool) {
	out := make([]string, 0, len(list))
	seen := map[string]bool{}
	changed := false
	tk := NormalizeKey(target)
	for _, v := range list {
		k := NormalizeKey(v)
		if slices.Contains(keys, k) {
			v, k, changed = target, tk, true
		}
		if k != "" && seen[k] {
			changed = true
			continue
		}
		seen[k] = true
		out = append(out, v)
	}
	return out, changed
}

// PublicTag is one tag in the document the app reads, shaped like
// TagDefinition.fromJson in tag_taxonomy.dart.
type PublicTag struct {
	ID           string            `json:"id"`
	Label        string            `json:"label"`
	Category     string            `json:"category"`
	Aliases      []string          `json:"aliases"`
	RelatedTags  []string          `json:"relatedTags"`
	Parent       string            `json:"parent,omitempty"`
	Description  string            `json:"description,omitempty"`
	Translations map[string]string `json:"translations,omitempty"`
}

// Document is the public JSON for GET /api/v1/taxonomy/tags (active tags
// only, sorted, related tags limited to active ones) and its strong ETag.
// version is the ETag without quotes, so clients can log which list they
// run.
func Document(tags []Tag) (body []byte, etag string, err error) {
	active := map[string]bool{}
	list := []Tag{}
	for _, t := range tags {
		if t.Active {
			active[t.Slug] = true
			list = append(list, t)
		}
	}
	Sort(list)
	out := make([]PublicTag, 0, len(list))
	for _, t := range list {
		rel := []string{}
		for _, r := range t.Related {
			if active[r] {
				rel = append(rel, r)
			}
		}
		syn := t.Synonyms
		if syn == nil {
			syn = []string{}
		}
		parent := t.Parent
		if !active[parent] {
			parent = ""
		}
		var tr map[string]string
		if len(t.Translations) > 0 {
			tr = t.Translations
		}
		out = append(out, PublicTag{ID: t.Slug, Label: t.Label, Category: t.Category, Aliases: syn,
			RelatedTags: rel, Parent: parent, Description: t.Description, Translations: tr})
	}
	tagsJSON, err := json.Marshal(out)
	if err != nil {
		return nil, "", err
	}
	sum := sha256.Sum256(tagsJSON)
	version := fmt.Sprintf("%x", sum[:12])
	body, err = json.Marshal(struct {
		Version    string          `json:"version"`
		Categories []Category      `json:"categories"`
		Tags       json.RawMessage `json:"tags"`
	}{version, Categories, tagsJSON})
	if err != nil {
		return nil, "", err
	}
	return body, `"` + version + `"`, nil
}
