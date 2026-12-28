package httpapi_test

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/spotto/server/internal/domain"
)

// searchTopicVec is a stand-in embedding: one direction per topic, so two
// texts about the same topic are close in meaning and others are not.
func searchTopicVec(dim int) []float64 {
	v := make([]float64, 768)
	v[dim] = 1
	return v
}

const (
	searchDimCoffee = 760
	searchDimYoga   = 761
)

// fakeSearchEmbed stands in for Gemini: "latte" and "coffee" mean coffee,
// "stretch" and "yoga" mean yoga, anything else means nothing known.
func fakeSearchEmbed(calls *atomic.Int32) func(context.Context, string) ([]float64, error) {
	return func(_ context.Context, q string) ([]float64, error) {
		calls.Add(1)
		switch {
		case strings.Contains(q, "latte"), strings.Contains(q, "coffee"):
			return searchTopicVec(searchDimCoffee), nil
		case strings.Contains(q, "stretch"), strings.Contains(q, "yoga"):
			return searchTopicVec(searchDimYoga), nil
		}
		return searchTopicVec(0), nil
	}
}

// TestSearchUsesAIWithWordFallback: the app's search box finds places by
// meaning as well as by words, word matches first, and falls back to word
// matches alone when AI search is off, fails or is too slow.
func TestSearchUsesAIWithWordFallback(t *testing.T) {
	f := newAdsFixture(t)
	sfx := f.suffix[len(f.suffix)-8:]
	cafeName, studioName := "Brewnook"+sfx, "Lotusroom"+sfx
	cafeID, studioID := "plc_srchai_cafe_"+f.suffix, "plc_srchai_yoga_"+f.suffix
	// A juice bar whose name holds the word "stretch" but which is about
	// coffee in meaning, so a search for "stretch" finds it by its words.
	barName, barID := "Stretchbar"+sfx, "plc_srchai_bar_"+f.suffix
	for _, p := range []struct {
		id, name string
		dim      int
	}{{cafeID, cafeName, searchDimCoffee}, {studioID, studioName, searchDimYoga}, {barID, barName, searchDimCoffee}} {
		must(t, f.store.UpsertPlace(f.ctx, domain.Place{ID: p.id, Name: p.name, Data: []byte(`{"lat":7.29,"lng":80.63,"type":"Spot"}`)}))
		must(t, f.store.SetPlaceEmbedding(f.ctx, p.id, searchTopicVec(p.dim), "fake"))
		id := p.id
		t.Cleanup(func() { _, _ = f.store.Pool.Exec(context.Background(), `DELETE FROM places WHERE id=$1`, id) })
	}
	_, tok := f.traveller("aisearch")

	var calls atomic.Int32
	f.api.SearchEmbed = fakeSearchEmbed(&calls)
	places := func(q string) []string {
		t.Helper()
		st, res := call(t, f.srv, http.MethodGet, "/search?q="+q, tok, nil)
		if st != http.StatusOK {
			t.Fatalf("search %q: %d", q, st)
		}
		ids := []string{}
		for _, v := range res["places"].([]any) {
			if id := v.(string); id == cafeID || id == studioID || id == barID {
				ids = append(ids, id)
			}
		}
		return ids
	}
	same := func(got []string, want ...string) bool {
		if len(got) != len(want) {
			return false
		}
		for i := range got {
			if got[i] != want[i] {
				return false
			}
		}
		return true
	}

	t.Run("meaning finds places the words don't name", func(t *testing.T) {
		if got := places("latte"); !same(got, cafeID, barID) && !same(got, barID, cafeID) {
			t.Fatalf("latte: got %v, want the two coffee places and not the studio", got)
		}
	})

	t.Run("word matches come before places found by meaning", func(t *testing.T) {
		if got := places("stretch"); !same(got, barID, studioID) {
			t.Fatalf("stretch: got %v, want the bar named Stretchbar, then the yoga studio", got)
		}
	})

	t.Run("found places come in full, so the app can show ones it hasn't loaded", func(t *testing.T) {
		st, res := call(t, f.srv, http.MethodGet, "/search?q=stretch", tok, nil)
		if st != http.StatusOK {
			t.Fatalf("search: %d", st)
		}
		names := []string{}
		for _, v := range res["placeItems"].([]any) {
			m := v.(map[string]any)
			if id := m["id"]; id == barID || id == studioID {
				names = append(names, m["name"].(string))
				if _, ok := m["lat"].(float64); !ok {
					t.Fatalf("place item has no location: %v", m)
				}
			}
		}
		if !same(names, barName, studioName) {
			t.Fatalf("placeItems names %v, want %s then %s", names, barName, studioName)
		}
	})

	t.Run("a place found both ways is listed once", func(t *testing.T) {
		if got := places("yoga+" + strings.ToLower(studioName)); !same(got, studioID) {
			t.Fatalf("got %v, want the studio once", got)
		}
	})

	t.Run("the same search reuses its meaning", func(t *testing.T) {
		before := calls.Load()
		places("latte")
		places("latte")
		if n := calls.Load() - before; n > 0 {
			t.Fatalf("Gemini asked %d more times for a search already made", n)
		}
	})

	t.Run("AI search failing falls back to word matches", func(t *testing.T) {
		f.api.SearchEmbed = func(context.Context, string) ([]float64, error) { return nil, errors.New("gemini down") }
		t.Cleanup(func() { f.api.SearchEmbed = fakeSearchEmbed(&calls) })
		if got := places("coffee+beans"); len(got) != 0 {
			t.Fatalf("failed AI search still returned %v", got)
		}
		if got := places(strings.ToLower(cafeName)); !same(got, cafeID) {
			t.Fatalf("word match with AI search down: got %v", got)
		}
	})

	t.Run("AI search too slow falls back to word matches", func(t *testing.T) {
		t.Setenv("SEARCH_AI_TIMEOUT", "200ms")
		f.api.SearchEmbed = func(ctx context.Context, _ string) ([]float64, error) {
			<-ctx.Done()
			return nil, ctx.Err()
		}
		t.Cleanup(func() { f.api.SearchEmbed = fakeSearchEmbed(&calls) })
		start := time.Now()
		if got := places(strings.ToLower(studioName)); !same(got, studioID) {
			t.Fatalf("word match with slow AI search: got %v", got)
		}
		if d := time.Since(start); d > 3*time.Second {
			t.Fatalf("search waited %s for a slow AI search", d)
		}
	})

	t.Run("AI search switched off uses word matches only", func(t *testing.T) {
		t.Setenv("SEARCH_AI", "off")
		before := calls.Load()
		if got := places("coffee" + sfx); len(got) != 0 {
			t.Fatalf("AI search off still found %v", got)
		}
		if calls.Load() != before {
			t.Fatal("AI search off still asked Gemini")
		}
	})
}
