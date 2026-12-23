package domain

import (
	"regexp"
	"strings"
)

// SignupOptionKind names one group of choices a traveller makes during
// onboarding (and can later change on their profile).
type SignupOptionKind string

const (
	// SignupTravelStyle is onboarding step U1, "How do you travel?"
	// (Digital Nomad, Surf Traveler, ...). Stored on users.travel_style.
	SignupTravelStyle SignupOptionKind = "travel_style"
	// SignupInterest is onboarding step U2, "What are you into?" (the
	// canonical tags). Stored on users.interests.
	SignupInterest SignupOptionKind = "interest"
)

// ValidSignupOptionKind reports whether k is a known kind.
func ValidSignupOptionKind(k SignupOptionKind) bool {
	return k == SignupTravelStyle || k == SignupInterest
}

// SignupInterestCategories are the groups interests are filed under. They
// match the app's TagCategory wire names, which the onboarding screen shows
// as filter pills and uses to pick a fallback icon.
var SignupInterestCategories = []string{"activity", "vibe", "food", "stay", "transport"}

// SignupOptionLocales are the app's languages besides English, the base
// label. Translations for any other key are rejected.
var SignupOptionLocales = []string{"de", "fr", "nl", "ru", "si"}

// SignupOptionTranslation overrides the English text for one locale. An
// empty field falls back to English.
type SignupOptionTranslation struct {
	Label string `json:"label,omitempty"`
	Blurb string `json:"blurb,omitempty"`
}

// SignupOption is one choice. (Kind, Slug) is the stable identity: the slug
// is what users.travel_style / users.interests hold, so it never changes
// after creation, and options are archived (Active=false) rather than
// deleted so existing users' choices keep resolving.
type SignupOption struct {
	Kind         SignupOptionKind                   `json:"kind"`
	Slug         string                             `json:"slug"`
	Label        string                             `json:"label"`
	Blurb        string                             `json:"blurb"`
	Icon         string                             `json:"icon"`
	Category     string                             `json:"category"`
	SortOrder    int                                `json:"sortOrder"`
	Active       bool                               `json:"active"`
	Translations map[string]SignupOptionTranslation `json:"translations"`
}

var signupSlugRe = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,47}$`)

// ValidSignupSlug reports whether s is a usable slug: lowercase letters,
// digits and hyphens, starting with a letter or digit, at most 48 chars.
func ValidSignupSlug(s string) bool { return signupSlugRe.MatchString(s) }

// SlugifySignupLabel turns a label into a slug candidate ("Live Music!" ->
// "live-music"). The result may still be empty or invalid for labels made
// only of symbols; callers validate it.
func SlugifySignupLabel(label string) string {
	var b strings.Builder
	dash := false
	for _, r := range strings.ToLower(strings.TrimSpace(label)) {
		switch {
		case (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9'):
			b.WriteRune(r)
			dash = false
		case b.Len() > 0 && !dash:
			b.WriteByte('-')
			dash = true
		}
	}
	s := strings.TrimRight(b.String(), "-")
	if len(s) > 48 {
		s = strings.TrimRight(s[:48], "-")
	}
	return s
}

// Normalize trims text fields and drops empty translations.
func (o *SignupOption) Normalize() {
	o.Slug = strings.TrimSpace(strings.ToLower(o.Slug))
	o.Label = strings.TrimSpace(o.Label)
	o.Blurb = strings.TrimSpace(o.Blurb)
	o.Icon = strings.TrimSpace(o.Icon)
	o.Category = strings.TrimSpace(strings.ToLower(o.Category))
	clean := map[string]SignupOptionTranslation{}
	for loc, t := range o.Translations {
		t.Label = strings.TrimSpace(t.Label)
		t.Blurb = strings.TrimSpace(t.Blurb)
		if t.Label == "" && t.Blurb == "" {
			continue
		}
		clean[strings.ToLower(strings.TrimSpace(loc))] = t
	}
	o.Translations = clean
}

// Validate checks a normalized option and returns a message for the admin,
// or "" when it is fine. Kind and slug are checked by the caller because
// they come from the URL on edits.
func (o SignupOption) Validate() string {
	if o.Label == "" {
		return "Add a label."
	}
	if len([]rune(o.Label)) > 60 {
		return "Keep the label to 60 characters or fewer."
	}
	if len([]rune(o.Blurb)) > 160 {
		return "Keep the description to 160 characters or fewer."
	}
	if len(o.Icon) > 40 {
		return "That icon name is too long."
	}
	if o.Kind == SignupInterest {
		if !containsString(SignupInterestCategories, o.Category) {
			return "Pick a category: " + strings.Join(SignupInterestCategories, ", ") + "."
		}
	} else if o.Category != "" {
		return "Travel styles don't have a category."
	}
	for loc, t := range o.Translations {
		if !containsString(SignupOptionLocales, loc) {
			return "Unknown language \"" + loc + "\". Use one of: " + strings.Join(SignupOptionLocales, ", ") + "."
		}
		if len([]rune(t.Label)) > 60 || len([]rune(t.Blurb)) > 160 {
			return "A translation for \"" + loc + "\" is too long."
		}
	}
	return ""
}

func containsString(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}
