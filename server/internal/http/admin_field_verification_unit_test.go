package httpapi

import (
	"testing"

	"github.com/spotto/server/internal/domain"
)

func TestFieldCheckMissing(t *testing.T) {
	spend := 2500
	done := domain.VendorFieldCheck{Method: domain.FieldCheckVisit, ConfirmedSpendLKR: &spend}
	facts := []fieldCheckFact{{Status: checkVerified}, {Status: checkNotVerified}}
	photos := []fieldCheckPhoto{{Status: "approved"}, {Status: "rejected"}}
	if got := fieldCheckMissing(done, facts, photos); len(got) != 0 {
		t.Fatalf("complete check: missing = %v", got)
	}

	got := fieldCheckMissing(domain.VendorFieldCheck{},
		[]fieldCheckFact{{Status: checkUnchecked}, {Status: checkUnchecked}},
		[]fieldCheckPhoto{{Status: checkUnchecked}})
	want := []string{
		"Pick how the check was done (visit or video call).",
		"2 facts still to check.",
		"1 photo still to review.",
		"Approve at least one photo.",
		"Confirm spend per person against the menu.",
	}
	if len(got) != len(want) {
		t.Fatalf("missing = %v", got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("missing[%d] = %q, want %q", i, got[i], want[i])
		}
	}
}

func TestIsReviewablePhoto(t *testing.T) {
	cases := []struct {
		m    domain.Media
		want bool
	}{
		{domain.Media{Kind: "image", Role: "cover"}, true},
		{domain.Media{Kind: "image", Role: "gallery"}, true},
		{domain.Media{Kind: "doc", Role: "br_cert"}, false},
		{domain.Media{Kind: "video", Role: "promo"}, false},
	}
	for _, c := range cases {
		if got := isReviewablePhoto(c.m); got != c.want {
			t.Errorf("isReviewablePhoto(%+v) = %v", c.m, got)
		}
	}
}
