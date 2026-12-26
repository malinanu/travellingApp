package httpapi_test

import (
	"net/http"
	"testing"

	"github.com/spotto/server/internal/domain"
)

func TestSavedGuidesSaveListUpdateAndRemove(t *testing.T) {
	t.Setenv("SAVED_GUIDES_MAX", "2")
	f := newAdsFixture(t)
	a := "cnt_svg_a_" + f.suffix
	b := "cnt_svg_b_" + f.suffix
	c := "cnt_svg_c_" + f.suffix
	paid := "cnt_svg_p_" + f.suffix
	f.publishContent(a, domain.ContentAudio, "Galle Fort walk", "Text", 300, 0)
	f.publishContent(b, domain.ContentAudio, "Kandy temple", "Text", 300, 0)
	f.publishContent(c, domain.ContentAudio, "Ella gap", "Text", 300, 0)
	f.publishContent(paid, domain.ContentAudio, "Sigiriya", "Text", 300, 150000)
	_, tok := f.traveller("saver")

	if st, _ := call(t, f.srv, http.MethodGet, "/me/saved-guides", "", nil); st != http.StatusUnauthorized {
		t.Fatalf("anonymous list: want 401, got %d", st)
	}
	if st, _ := call(t, f.srv, http.MethodPut, "/me/saved-guides/"+a, tok, map[string]string{"language": "si", "depth": "deep"}); st != http.StatusBadRequest {
		t.Fatalf("bad depth: want 400, got %d", st)
	}
	if st, _ := call(t, f.srv, http.MethodPut, "/me/saved-guides/cnt_missing_"+f.suffix, tok, map[string]string{}); st != http.StatusNotFound {
		t.Fatalf("missing post: want 404, got %d", st)
	}
	if st, body := call(t, f.srv, http.MethodPut, "/me/saved-guides/"+a, tok, map[string]string{"language": "SI", "depth": "quick"}); st != http.StatusOK || body["language"] != "si" {
		t.Fatalf("save a: %d %v", st, body)
	}
	if st, _ := call(t, f.srv, http.MethodPut, "/me/saved-guides/"+paid, tok, map[string]string{"depth": "in_depth"}); st != http.StatusOK {
		t.Fatalf("save paid: %d", st)
	}
	// At the cap (2): a new save is refused, re-saving an existing one updates it.
	if st, _ := call(t, f.srv, http.MethodPut, "/me/saved-guides/"+b, tok, map[string]string{}); st != http.StatusConflict {
		t.Fatalf("over cap: want 409, got %d", st)
	}
	if st, _ := call(t, f.srv, http.MethodPut, "/me/saved-guides/"+a, tok, map[string]string{"language": "en", "depth": "standard"}); st != http.StatusOK {
		t.Fatalf("update a at cap: %d", st)
	}

	_, list := call(t, f.srv, http.MethodGet, "/me/saved-guides", tok, nil)
	items := list["items"].([]any)
	if len(items) != 2 || list["max"].(float64) != 2 {
		t.Fatalf("list: %v", list)
	}
	byID := map[string]map[string]any{}
	for _, it := range items {
		m := it.(map[string]any)
		byID[m["guide"].(map[string]any)["id"].(string)] = m
	}
	if got := byID[a]; got == nil || got["language"] != "en" || got["depth"] != "standard" {
		t.Fatalf("a should keep its updated pick: %v", got)
	}
	pg := byID[paid]["guide"].(map[string]any)
	if pg["locked"] != true || pg["audioUrl"] != "" {
		t.Fatalf("an unbought paid guide must stay locked in the saved list: %v", pg)
	}

	if st, _ := call(t, f.srv, http.MethodDelete, "/me/saved-guides/"+paid, tok, nil); st != http.StatusOK {
		t.Fatalf("remove: %d", st)
	}
	if st, _ := call(t, f.srv, http.MethodDelete, "/me/saved-guides/"+paid, tok, nil); st != http.StatusOK {
		t.Fatalf("remove twice should be fine: %d", st)
	}
	if st, _ := call(t, f.srv, http.MethodPut, "/me/saved-guides/"+c, tok, map[string]string{}); st != http.StatusOK {
		t.Fatalf("save after removing: %d", st)
	}

	// Another traveller sees none of these.
	_, other := f.traveller("other")
	_, olist := call(t, f.srv, http.MethodGet, "/me/saved-guides", other, nil)
	if n := len(olist["items"].([]any)); n != 0 {
		t.Fatalf("other traveller sees %d saved guides", n)
	}

	// Unpublished posts drop out of the list.
	if _, err := f.store.Pool.Exec(f.ctx, `UPDATE content_items SET status='draft' WHERE id=$1`, c); err != nil {
		t.Fatal(err)
	}
	_, list = call(t, f.srv, http.MethodGet, "/me/saved-guides", tok, nil)
	for _, it := range list["items"].([]any) {
		if it.(map[string]any)["guide"].(map[string]any)["id"] == c {
			t.Fatal("unpublished guide still listed")
		}
	}
}
