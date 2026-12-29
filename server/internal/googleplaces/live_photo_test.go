package googleplaces

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestPlacePhoto(t *testing.T) {
	var calls []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls = append(calls, r.URL.Path)
		if r.Header.Get("X-Goog-Api-Key") != "k" {
			t.Errorf("missing key header on %s", r.URL.Path)
		}
		if strings.Contains(r.URL.RawQuery, "key=") {
			t.Errorf("key leaked into the query: %s", r.URL.RawQuery)
		}
		switch {
		case r.URL.Path == "/v1/places/ChIJabc":
			if got := r.Header.Get("X-Goog-FieldMask"); got != "photos" {
				t.Errorf("field mask = %q, want photos (IDs Only tier)", got)
			}
			_, _ = w.Write([]byte(`{"photos":[{"name":"places/ChIJabc/photos/P1","widthPx":4000,"heightPx":3000,
				"authorAttributions":[{"displayName":"Nimal P","uri":"//maps.google.com/maps/contrib/1","photoUri":"//lh3.googleusercontent.com/a"},{"displayName":""}]}]}`))
		case r.URL.Path == "/v1/places/ChIJabc/photos/P1/media":
			if r.URL.Query().Get("skipHttpRedirect") != "true" || r.URL.Query().Get("maxWidthPx") != "800" {
				t.Errorf("media query = %s", r.URL.RawQuery)
			}
			_, _ = w.Write([]byte(`{"name":"places/ChIJabc/photos/P1","photoUri":"https://lh3.googleusercontent.com/p/xyz"}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	c := &Client{APIKey: "k", BaseURL: srv.URL, HTTP: srv.Client()}
	p, err := c.PlacePhoto(context.Background(), "ChIJabc", 800)
	if err != nil {
		t.Fatal(err)
	}
	if p.URL != "https://lh3.googleusercontent.com/p/xyz" || p.Width != 800 || p.Height != 600 {
		t.Errorf("photo = %+v", p)
	}
	if len(p.Authors) != 1 || p.Authors[0].Name != "Nimal P" || p.Authors[0].URI != "https://maps.google.com/maps/contrib/1" {
		t.Errorf("authors = %+v", p.Authors)
	}
	if len(calls) != 2 {
		t.Errorf("calls = %v", calls)
	}
}

func TestPlacePhotoNone(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{}`))
	}))
	defer srv.Close()
	c := &Client{APIKey: "k", BaseURL: srv.URL, HTTP: srv.Client()}
	if _, err := c.PlacePhoto(context.Background(), "ChIJnone", 800); !errors.Is(err, ErrNoResult) {
		t.Errorf("err = %v, want ErrNoResult", err)
	}
	if _, err := c.PlacePhoto(context.Background(), "../etc", 800); !errors.Is(err, ErrNoResult) {
		t.Errorf("bad id err = %v, want ErrNoResult", err)
	}
}
