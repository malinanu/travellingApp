package matchprofile

import (
	"encoding/json"
	"errors"
	"slices"
	"testing"
)

func TestVisitorWithoutHomeAreaIsOK(t *testing.T) {
	p, err := Apply(nil, Update{
		UserKind:   ptr(KindVisitor),
		VisitUntil: ptr("2027-01-31"),
		Answers:    Answers{Interests: &[]string{"int_coffee"}},
		Complete:   true,
	})
	if err != nil {
		t.Fatalf("visitor without a home area: %v", err)
	}
	if p.UserKind != KindVisitor || p.VisitUntil == nil || *p.VisitUntil != "2027-01-31" {
		t.Fatalf("kind = %q until = %v", p.UserKind, p.VisitUntil)
	}
	// home_area stays NOT NULL in the table: a fallback, marked defaulted.
	if p.HomeArea != DefaultHomeArea || !p.HomeAreaDefaulted {
		t.Errorf("home area = %q defaulted=%v", p.HomeArea, p.HomeAreaDefaulted)
	}
	// U1 is not a visitor's question: never listed, not in the score.
	if slices.Contains(p.SkippedQuestions, QArea) {
		t.Errorf("skipped = %v, U1 should not be listed for a visitor", p.SkippedQuestions)
	}
	if want := []string{"U2", "U3", "U4", "U5", "U6"}; !slices.Equal(p.SkippedQuestions, want) {
		t.Errorf("skipped = %v, want %v", p.SkippedQuestions, want)
	}
	if p.ProfileCompletion != 17 { // 1 of 6
		t.Errorf("completion = %d, want 17", p.ProfileCompletion)
	}
	b, _ := json.Marshal(p)
	var m map[string]any
	_ = json.Unmarshal(b, &m)
	if m["user_kind"] != "visitor" || m["visit_until"] != "2027-01-31" {
		t.Errorf("JSON user_kind=%v visit_until=%v", m["user_kind"], m["visit_until"])
	}
}

func TestLocalStillNeedsHomeArea(t *testing.T) {
	p, err := Apply(nil, Update{
		UserKind: ptr(KindLocal),
		Answers:  Answers{Interests: &[]string{"int_coffee"}},
		Complete: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if p.UserKind != KindLocal || p.VisitUntil != nil {
		t.Fatalf("kind = %q until = %v", p.UserKind, p.VisitUntil)
	}
	// Same answers as the visitor above, but U1 stays open for a local.
	if !slices.Contains(p.SkippedQuestions, QArea) {
		t.Errorf("skipped = %v, want U1 listed for a local", p.SkippedQuestions)
	}
	if p.ProfileCompletion != 14 { // 1 of 7
		t.Errorf("completion = %d, want 14", p.ProfileCompletion)
	}
	// A local with a home area answered has U1 done.
	p2, err := Apply(&p, Update{Answers: Answers{HomeArea: ptr("area_kandy")}})
	if err != nil {
		t.Fatal(err)
	}
	if p2.HomeArea != "area_kandy" || p2.HomeAreaDefaulted || slices.Contains(p2.SkippedQuestions, QArea) {
		t.Errorf("after U1: area %q defaulted %v skipped %v", p2.HomeArea, p2.HomeAreaDefaulted, p2.SkippedQuestions)
	}
}

func TestUserKindDefaultsAndKeeps(t *testing.T) {
	p, err := Apply(nil, Update{})
	if err != nil {
		t.Fatal(err)
	}
	if p.UserKind != KindLocal {
		t.Fatalf("new profile kind = %q, want local", p.UserKind)
	}
	if d := Defaults(); d.UserKind != KindLocal {
		t.Fatalf("Defaults kind = %q", d.UserKind)
	}
	v, _ := Apply(&p, Update{UserKind: ptr(" visitor "), VisitUntil: ptr("2027-02-01")})
	// A later save without user_kind (Finish your vibe) keeps kind and date.
	v2, err := Apply(&v, Update{Answers: Answers{BudgetTier: ptr(3)}})
	if err != nil {
		t.Fatal(err)
	}
	if v2.UserKind != KindVisitor || v2.VisitUntil == nil || *v2.VisitUntil != "2027-02-01" {
		t.Fatalf("kept kind = %q until = %v", v2.UserKind, v2.VisitUntil)
	}
	// "" clears the date.
	v3, _ := Apply(&v2, Update{VisitUntil: ptr("")})
	if v3.VisitUntil != nil {
		t.Fatalf("cleared until = %v", *v3.VisitUntil)
	}
	// Back to local drops the date.
	l, _ := Apply(&v2, Update{UserKind: ptr(KindLocal)})
	if l.UserKind != KindLocal || l.VisitUntil != nil {
		t.Fatalf("local again: kind %q until %v", l.UserKind, l.VisitUntil)
	}
	// A local can't carry a date.
	l2, _ := Apply(&l, Update{VisitUntil: ptr("2027-02-01")})
	if l2.VisitUntil != nil {
		t.Fatalf("local with a date: %v", *l2.VisitUntil)
	}
}

func TestUserKindValidation(t *testing.T) {
	for _, u := range []Update{
		{UserKind: ptr("tourist")},
		{UserKind: ptr("")},
		{UserKind: ptr(KindVisitor), VisitUntil: ptr("31/01/2027")},
		{UserKind: ptr(KindVisitor), VisitUntil: ptr("2027-02-30")},
	} {
		if _, err := Apply(nil, u); !errors.Is(err, ErrInvalid) {
			t.Errorf("Apply(%+v) err = %v, want ErrInvalid", u, err)
		}
	}
}
