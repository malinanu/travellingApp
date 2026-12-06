package httpapi_test

import (
	"net/http"
	"strings"
	"testing"

	"github.com/spotto/server/internal/domain"
)

// publishContent stores a live post directly.
func (f *adsFixture) publishContent(id, typ, title, body string, audioSeconds int, priceMinor int64) {
	f.t.Helper()
	author := "usr_adadm_" + f.suffix
	must(f.t, f.store.CreateContent(f.ctx, domain.ContentItem{ID: id, Type: typ, Slug: id, Title: title, Summary: "About " + title,
		Body: body, AudioSeconds: audioSeconds, Language: "en", AuthorID: &author}))
	f.t.Cleanup(func() { _, _ = f.store.Pool.Exec(f.ctx, `DELETE FROM content_items WHERE id=$1`, id) })
	if audioSeconds > 0 {
		must(f.t, f.store.SetContentMedia(f.ctx, id, "audio", "/media/raw/content/"+id+"/audio.mp3"))
	}
	if _, err := f.store.TransitionContent(f.ctx, id, []string{"draft"}, "published", author, ""); err != nil {
		f.t.Fatal(err)
	}
	if priceMinor > 0 {
		must(f.t, f.store.SetContentPricing(f.ctx, id, priceMinor, 60))
	}
}

func TestPaidContentGatingPurchaseAndLibrary(t *testing.T) {
	f := newAdsFixture(t)
	id := "cnt_paid_" + f.suffix
	body := "Para one.\n\nPara two.\n\nPara three.\n\nPara four.\n\nPara five.\n\nPara six.\n\nPara seven.\n\nPara eight."
	f.publishContent(id, domain.ContentAudio, "Sigiriya Lion Rock", body, 1200, 150000)
	_, ttok := f.traveller("buyer")

	check := func(label, tok string, wantLocked bool) map[string]any {
		t.Helper()
		st, item := call(t, f.srv, http.MethodGet, "/content/"+id, tok, nil)
		if st != http.StatusOK {
			t.Fatalf("%s: detail %d", label, st)
		}
		locked := item["locked"] == true
		if locked != wantLocked {
			t.Fatalf("%s: locked=%v, want %v (%v)", label, locked, wantLocked, item)
		}
		audio, _ := item["audioUrl"].(string)
		if wantLocked {
			if audio != "" {
				t.Fatalf("%s: a locked post must not carry its audio: %q", label, audio)
			}
			if item["previewUrl"] != "/content/"+id+"/preview" {
				t.Fatalf("%s: preview url: %v", label, item["previewUrl"])
			}
			if b, _ := item["body"].(string); strings.Contains(b, "Para eight") || !strings.Contains(b, "Para one") {
				t.Fatalf("%s: locked body should be the start only: %q", label, b)
			}
		} else if !strings.HasPrefix(audio, "/media/raw/content/"+id+"/audio.mp3?token=") {
			t.Fatalf("%s: owner should get signed audio, got %q", label, audio)
		}
		return item
	}
	check("anonymous", "", true)
	check("traveller before buying", ttok, true)
	check("admin", f.admin, false)

	// Lists never carry a locked post's audio either.
	_, list := call(t, f.srv, http.MethodGet, "/content?type=audio&limit=50", ttok, nil)
	for _, it := range list["items"].([]any) {
		m := it.(map[string]any)
		if m["id"] == id && m["audioUrl"] != "" {
			t.Fatalf("list leaks audio: %v", m["audioUrl"])
		}
	}

	st, info := call(t, f.srv, http.MethodPost, "/content/"+id+"/purchase", ttok, nil)
	if st != http.StatusOK || info["amountMinor"].(float64) != 150000 {
		t.Fatalf("purchase: %d %v", st, info)
	}
	if code := f.payFake(info["purchaseId"].(string), 150000); code != http.StatusOK {
		t.Fatalf("notify: %d", code)
	}
	item := check("traveller after buying", ttok, false)
	if item["owned"] != true {
		t.Fatal("bought post should be marked owned")
	}
	if st, _ := call(t, f.srv, http.MethodPost, "/content/"+id+"/purchase", ttok, nil); st != http.StatusConflict {
		t.Fatalf("buying twice: want 409, got %d", st)
	}
	_, lib := call(t, f.srv, http.MethodGet, "/me/library", ttok, nil)
	items := lib["items"].([]any)
	if len(items) != 1 || items[0].(map[string]any)["id"] != id {
		t.Fatalf("library: %v", lib)
	}
}

func TestSearchFindsGuidesByPlaceAndIntent(t *testing.T) {
	f := newAdsFixture(t)
	word := "sigiriyaq" + f.suffix[len(f.suffix)-6:]
	audioID := "cnt_srch_a_" + f.suffix
	blogID := "cnt_srch_b_" + f.suffix
	f.publishContent(blogID, domain.ContentBlog, strings.ToUpper(word[:1])+word[1:]+" in one day", "Text.", 0, 0)
	f.publishContent(audioID, domain.ContentAudio, "The story of "+word, "Text.", 600, 100000)
	_, ttok := f.traveller("searcher")

	order := func(q string) []string {
		t.Helper()
		st, res := call(t, f.srv, http.MethodGet, "/search?q="+q, ttok, nil)
		if st != http.StatusOK {
			t.Fatalf("search %q: %d", q, st)
		}
		ids := []string{}
		for _, it := range res["content"].([]any) {
			m := it.(map[string]any)
			ids = append(ids, m["id"].(string))
			if m["id"] == audioID && (m["locked"] != true || m["priceMinor"].(float64) != 100000) {
				t.Fatalf("paid result should show price and be locked: %v", m)
			}
		}
		return ids
	}
	if got := order(word + "+audio+guide"); len(got) != 2 || got[0] != audioID {
		t.Fatalf("%q audio guide: audio first, got %v", word, got)
	}
	if got := order(word + "+blog"); len(got) != 2 || got[0] != blogID {
		t.Fatalf("%q blog: blog first, got %v", word, got)
	}
	if got := order("audiobooks+" + word); len(got) != 2 || got[0] != audioID {
		t.Fatalf("intent word first: got %v", got)
	}
	if got := order("nothingmatchesthis" + f.suffix); len(got) != 0 {
		t.Fatalf("no match: %v", got)
	}
}
