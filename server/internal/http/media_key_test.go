package httpapi

import (
	"strings"
	"testing"
)

// Ad blockers drop any request with an "/ad/" path segment, so ad media
// must never be stored under one.
func TestMediaKeyPrefixAvoidsAdSegment(t *testing.T) {
	if got := mediaKeyPrefix("ad"); got != "campaign" {
		t.Errorf(`mediaKeyPrefix("ad") = %q, want "campaign"`, got)
	}
	for _, owner := range []string{"vendor", "user", "place", "review", "content"} {
		if got := mediaKeyPrefix(owner); got != owner {
			t.Errorf("mediaKeyPrefix(%q) = %q, want it unchanged", owner, got)
		}
	}
	if id := newID("cmp"); strings.HasPrefix(id, "ad") {
		t.Errorf("campaign IDs must not start with ad: %s", id)
	}
}
