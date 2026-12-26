package httpapi

import (
	"testing"

	"github.com/spotto/server/internal/domain"
)

func TestLegalNeedsAcceptance(t *testing.T) {
	cases := []struct {
		current, accepted int
		want              bool
	}{
		{0, 0, false}, // nothing published
		{1, 0, true},  // never accepted
		{1, 1, false},
		{2, 1, true}, // new version
		{2, 3, false},
	}
	for _, c := range cases {
		if got := legalNeedsAcceptance(c.current, c.accepted); got != c.want {
			t.Errorf("legalNeedsAcceptance(%d, %d) = %v, want %v", c.current, c.accepted, got, c.want)
		}
	}
}

func TestHelpArticleInputNormalize(t *testing.T) {
	in := helpArticleInput{Audience: "vendor", Question: "  Q  ", Answer: " A ", Translations: map[string]domain.HelpTranslation{
		"si": {Question: "", Answer: ""}, "de": {Question: " Fq ", Answer: " Fa "},
	}}
	if msg := in.normalize(); msg != "" {
		t.Fatalf("valid input refused: %s", msg)
	}
	if in.Question != "Q" || in.Answer != "A" {
		t.Fatalf("not trimmed: %+v", in)
	}
	if _, ok := in.Translations["si"]; ok {
		t.Fatal("empty translation kept")
	}
	if in.Translations["de"].Question != "Fq" {
		t.Fatalf("translation not trimmed: %+v", in.Translations)
	}
	bad := helpArticleInput{Audience: "admin", Question: "Q", Answer: "A"}
	if bad.normalize() == "" {
		t.Fatal("unknown audience accepted")
	}
}

func TestHelpArticleLocalized(t *testing.T) {
	a := domain.HelpArticle{Question: "Q", Answer: "A", Translations: map[string]domain.HelpTranslation{
		"si": {Question: "Qs", Answer: "As"}, "de": {Question: "Qd"},
	}}
	if q, ans := a.Localized("si"); q != "Qs" || ans != "As" {
		t.Fatalf("si = %q %q", q, ans)
	}
	if q, _ := a.Localized("de"); q != "Q" {
		t.Fatal("a half translation should fall back to English")
	}
	if q, _ := a.Localized(""); q != "Q" {
		t.Fatal("no language should be English")
	}
}
