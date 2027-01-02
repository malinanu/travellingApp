package googleplaces

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestPlaceContact(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/places/ChIJabc" {
			http.NotFound(w, r)
			return
		}
		if got := r.Header.Get("X-Goog-Api-Key"); got != "k" {
			t.Errorf("key header = %q", got)
		}
		if got := r.Header.Get("X-Goog-FieldMask"); got != contactFieldMask {
			t.Errorf("field mask = %q, want only phone and website fields", got)
		}
		_, _ = w.Write([]byte(`{"nationalPhoneNumber":"081 222 3333","internationalPhoneNumber":"+94 81 222 3333","websiteUri":"https://example.lk/"}`))
	}))
	defer srv.Close()
	c := &Client{APIKey: "k", BaseURL: srv.URL, HTTP: srv.Client()}
	got, err := c.PlaceContact(context.Background(), "ChIJabc")
	if err != nil {
		t.Fatal(err)
	}
	if got.Phone != "+94 81 222 3333" || got.Website != "https://example.lk/" {
		t.Errorf("contact = %+v", got)
	}
}

func TestPlaceContactFallbacksAndFilters(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"nationalPhoneNumber":"081 222 3333","websiteUri":"javascript:alert(1)"}`))
	}))
	defer srv.Close()
	c := &Client{APIKey: "k", BaseURL: srv.URL, HTTP: srv.Client()}
	got, err := c.PlaceContact(context.Background(), "ChIJabc")
	if err != nil {
		t.Fatal(err)
	}
	if got.Phone != "081 222 3333" || got.Website != "" {
		t.Errorf("contact = %+v", got)
	}
}

func TestPlaceContactNotFound(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.NotFound(w, r)
	}))
	defer srv.Close()
	c := &Client{APIKey: "k", BaseURL: srv.URL, HTTP: srv.Client()}
	if _, err := c.PlaceContact(context.Background(), "ChIJabc"); !errors.Is(err, ErrNoResult) {
		t.Errorf("err = %v, want ErrNoResult", err)
	}
	if _, err := c.PlaceContact(context.Background(), "../x"); !errors.Is(err, ErrNoResult) {
		t.Errorf("bad id err = %v, want ErrNoResult", err)
	}
}
