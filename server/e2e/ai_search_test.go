//go:build e2e

package e2e

import (
	"net/http"
	"net/url"
	"testing"
	"time"
)

// TestAISearch: the worker embeds a newly approved business (through the
// Gemini stand-in), and a traveller's free-text search finds it by meaning,
// not by name.
func TestAISearch(t *testing.T) {
	cafe := signUpVendorAs(t, "coffee", uniq("Hill Brew"), "Single-origin espresso and pour-over by the lake.")
	studio := signUpVendorAs(t, "gyms", uniq("Lotus Room"), "Morning yoga and meditation classes.")
	for _, v := range []*account{cafe, studio} {
		approveVendor(t, admin(t), v.VendorID)
	}
	tr := signUpTraveller(t)
	cafeID, studioID := placeOf(t, tr.client, cafe), placeOf(t, tr.client, studio)

	eventually(t, 60*time.Second, "the worker embeds both new spots", func() bool {
		return gemini.embedded(cafe.Business) && gemini.embedded(studio.Business)
	})
	// hit is where a spot came in the results (-1: not there) and how
	// close the search said its meaning was.
	type hit struct {
		rank      int
		relevance float64
	}
	search := func(t *testing.T, q string) map[string]hit {
		t.Helper()
		out := map[string]hit{}
		// The embeddings are saved just after the stand-in answers, so
		// wait until both spots are in the results.
		eventually(t, 20*time.Second, "both spots ranked for "+q, func() bool {
			r := tr.in(t).get("/places/search?q=" + url.QueryEscape(q))
			if r.Status != http.StatusOK {
				return false
			}
			out = map[string]hit{}
			for i, p := range r.JSONList(t) {
				rel := num(p, "relevance")
				if rel == 0 {
					rel = num(p, "semanticScore")
				}
				out[str(p, "id")] = hit{i, rel}
			}
			_, a := out[cafeID]
			_, b := out[studioID]
			return a && b
		})
		return out
	}
	ahead := func(t *testing.T, q, want, other string) {
		t.Helper()
		res := search(t, q)
		w, o := res[want], res[other]
		if w.rank > o.rank || w.relevance <= o.relevance {
			t.Fatalf("%q: wanted spot at %d (relevance %.2f), other at %d (%.2f)", q, w.rank, w.relevance, o.rank, o.relevance)
		}
		if !gemini.embedded(q) {
			t.Fatalf("the search text %q was not embedded", q)
		}
	}

	t.Run("a coffee question puts the cafe ahead of the yoga studio", func(t *testing.T) {
		ahead(t, "where can I get a good latte", cafeID, studioID)
	})

	t.Run("a yoga question puts the studio ahead of the cafe", func(t *testing.T) {
		ahead(t, "somewhere quiet to stretch", studioID, cafeID)
	})

	t.Run("a search about neither ranks them as equally unrelated", func(t *testing.T) {
		res := search(t, "scuba diving lessons")
		if a, b := res[cafeID].relevance, res[studioID].relevance; a != b {
			t.Fatalf("unrelated search favoured one: cafe %.2f, studio %.2f", a, b)
		}
	})

	t.Run("an empty search is refused", func(t *testing.T) {
		must(t, tr.in(t).get("/places/search?q="), http.StatusBadRequest)
	})

	t.Run("every call to Gemini carried the configured key", func(t *testing.T) {
		gemini.mu.Lock()
		defer gemini.mu.Unlock()
		if gemini.badKey != 0 {
			t.Fatalf("%d Gemini calls without the key", gemini.badKey)
		}
	})
}
