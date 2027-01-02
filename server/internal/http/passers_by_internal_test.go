package httpapi

import (
	"testing"

	"github.com/spotto/server/internal/passersby"
)

func TestPassersByEmailLines(t *testing.T) {
	if p, o := passersByEmailLines(nil); p != "" || o != "" {
		t.Fatalf("nil: %q %q", p, o)
	}
	if p, _ := passersByEmailLines(&vendorPassersBy{}); p != "" {
		t.Fatalf("hidden count must give no row: %q", p)
	}
	n, m := 30, 12
	p, o := passersByEmailLines(&vendorPassersBy{PassedBy: &n, StoppedIn: &m,
		Offer: &passersby.Offer{Text: "Free coffee", TypeLabel: "Slow travellers"}})
	if p != "30 (12 stopped in)" || o != "Free coffee (for Slow travellers)" {
		t.Fatalf("lines: %q %q", p, o)
	}
	p, o = passersByEmailLines(&vendorPassersBy{PassedBy: &n})
	if p != "30" || o != "" {
		t.Fatalf("counts only: %q %q", p, o)
	}
}
