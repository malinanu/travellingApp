package httpapi

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"github.com/spotto/server/internal/domain"
	"github.com/spotto/server/internal/googleplaces"
)

func TestGoogleContactFields(t *testing.T) {
	cases := []struct {
		name string
		data map[string]any
		want []string
	}{
		{"not from Google", map[string]any{"source": "admin", "sourceId": "ChIJ1"}, nil},
		{"no Google ID", map[string]any{"source": "google_places"}, nil},
		{"nothing of its own", map[string]any{"source": "google_places", "sourceId": "ChIJ1"}, []string{"phone", "website"}},
		{"vendor phone wins", map[string]any{"source": "google_places", "sourceId": "ChIJ1",
			"contact": map[string]any{"phone": "+94 77 123 4567", "website": " "}}, []string{"website"}},
		{"vendor both", map[string]any{"source": "google_places", "sourceId": "ChIJ1",
			"contact": map[string]any{"phone": "077", "website": "https://own.lk"}}, nil},
	}
	for _, c := range cases {
		if got := googleContactFields(c.data); !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s: got %v, want %v", c.name, got, c.want)
		}
	}
}

// The live lookup caps per day through the same counter as photos, and a
// cap of 0 turns it off.
func TestTakeGoogleContactCap(t *testing.T) {
	s := &Server{GoogleContactDailyCap: 1}
	ctx := context.Background()
	if !s.takeDailyLookup(ctx, &s.googleContacts, "googlecontact", s.GoogleContactDailyCap) {
		t.Fatal("the first lookup should be allowed")
	}
	if s.takeDailyLookup(ctx, &s.googleContacts, "googlecontact", s.GoogleContactDailyCap) {
		t.Fatal("the second lookup should be over the cap")
	}
	// Photos keep their own count.
	s.GooglePhotoDailyCap = 1
	if !s.takeGooglePhoto(ctx) {
		t.Fatal("photo lookups must not share the contact count")
	}
}

// A spot with the vendor's own phone and website never calls Google; a
// Google-only spot gets both fields in one no-store answer, and the vendor
// value wins per field.
func TestPlaceGoogleContact(t *testing.T) {
	store := connectTestStore(t)
	ctx := context.Background()
	calls := 0
	google := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		if got := r.Header.Get("X-Goog-FieldMask"); strings.Contains(got, "photos") || !strings.Contains(got, "websiteUri") {
			t.Errorf("field mask = %q", got)
		}
		_, _ = io.WriteString(w, `{"internationalPhoneNumber":"+94 81 222 3333","websiteUri":"https://google-listed.lk/"}`)
	}))
	t.Cleanup(google.Close)
	s := &Server{
		Store:                 store,
		Places:                &googleplaces.Client{APIKey: "k", BaseURL: google.URL, HTTP: google.Client()},
		GoogleContactDailyCap: 5,
	}
	bare, half, own := newID("plc_gc"), newID("plc_gc"), newID("plc_gc")
	for id, data := range map[string]string{
		bare: `{"source":"google_places","sourceId":"ChIJtest"}`,
		half: `{"source":"google_places","sourceId":"ChIJtest","contact":{"phone":"+94 77 000 0000","website":""}}`,
		own:  `{"source":"google_places","sourceId":"ChIJtest","contact":{"phone":"+94 77 000 0000","website":"https://own.lk"}}`,
	} {
		if err := store.UpsertPlace(ctx, domain.Place{ID: id, Name: "Test " + id, Data: json.RawMessage(data)}); err != nil {
			t.Fatalf("upsert place: %v", err)
		}
	}
	t.Cleanup(func() {
		_, _ = store.Pool.Exec(context.Background(), `DELETE FROM places WHERE id = ANY($1)`, []string{bare, half, own})
	})

	type answer struct {
		Phone   string `json:"phone"`
		Website string `json:"website"`
		Source  string `json:"source"`
	}
	get := func(id string) (answer, *httptest.ResponseRecorder) {
		w := getGooglePhoto(s, s.handlePlaceGoogleContact, id)
		var a answer
		_ = json.Unmarshal(w.Body.Bytes(), &a)
		return a, w
	}

	a, w := get(own)
	if w.Code != http.StatusOK || a.Phone != "+94 77 000 0000" || a.Website != "https://own.lk" || calls != 0 {
		t.Fatalf("own contact: code %d body %s calls %d", w.Code, w.Body, calls)
	}

	a, w = get(bare)
	if w.Code != http.StatusOK || a.Phone != "+94 81 222 3333" || a.Website != "https://google-listed.lk/" || a.Source != "Google Maps" {
		t.Fatalf("live contact: code %d body %s", w.Code, w.Body)
	}
	if cc := w.Header().Get("Cache-Control"); cc != "no-store" {
		t.Errorf("Cache-Control = %q, want no-store", cc)
	}

	a, w = get(half)
	if w.Code != http.StatusOK || a.Phone != "+94 77 000 0000" || a.Website != "https://google-listed.lk/" {
		t.Fatalf("vendor phone must win: code %d body %s", w.Code, w.Body)
	}
	if calls != 2 {
		t.Errorf("Google calls = %d, want 2", calls)
	}
}
