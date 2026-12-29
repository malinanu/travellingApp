//go:build e2e

package e2e

import (
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"
)

// TestPublicEndpoints: what the app and the web panels load before anyone
// signs in.
func TestPublicEndpoints(t *testing.T) {
	c := newClient(t)
	for _, p := range []string{"/health", "/healthz", "/readyz", "/categories"} {
		t.Run(p, func(t *testing.T) { c.in(t).mustGet(p) })
	}
	t.Run("the category list has the seeded categories", func(t *testing.T) {
		body := string(c.in(t).mustGet("/categories").Body)
		if !containsAll(body, "coffee", "gyms", "restaurants") {
			t.Fatalf("categories: %s", truncate([]byte(body)))
		}
	})
}

// TestBrowseSpots: a traveller finds a business on the spot list, opens it,
// saves it and removes it again.
func TestBrowseSpots(t *testing.T) {
	v := liveVendor(t)
	tr := signUpTraveller(t)
	id := placeOf(t, tr.client, v)

	t.Run("the spot opens with its details", func(t *testing.T) {
		p := tr.in(t).mustGet("/places/" + id).M(t)
		if str(p, "name") != v.Business {
			t.Fatalf("place name %q, want %q", str(p, "name"), v.Business)
		}
		for _, sub := range []string{"/reviews", "/photos", "/loyalty", "/services"} {
			r := tr.in(t).get("/places/" + id + sub)
			if r.Status >= 500 {
				t.Fatalf("%s: %d %s", sub, r.Status, truncate(r.Body))
			}
		}
	})

	t.Run("the spot list filters by name", func(t *testing.T) {
		r := tr.in(t).mustGet("/places?q=" + url.QueryEscape(v.Business))
		if !strings.Contains(string(r.Body), id) {
			t.Fatalf("list filtered by %q lacks %s: %s", v.Business, id, truncate(r.Body))
		}
	})

	t.Run("a spot that does not exist is a 404", func(t *testing.T) {
		must(t, tr.in(t).get("/places/plc_does_not_exist"), http.StatusNotFound)
	})

	t.Run("save, list and unsave", func(t *testing.T) {
		tr := tr.in(t)
		r := tr.post("/me/saved-places", map[string]string{"placeId": id})
		if r.Status != http.StatusOK && r.Status != http.StatusCreated {
			t.Fatalf("save: %d %s", r.Status, truncate(r.Body))
		}
		if !strings.Contains(string(tr.mustGet("/me/saved-places").Body), id) {
			t.Fatalf("saved list lacks the spot")
		}
		var saved struct {
			Places []struct {
				ID      string `json:"id"`
				PlaceID string `json:"placeId"`
			} `json:"places"`
		}
		tr.mustGet("/me/saved-places").JSON(t, &saved)
		savedID := ""
		for _, p := range saved.Places {
			if p.PlaceID == id {
				savedID = p.ID
			}
		}
		if savedID == "" {
			t.Fatalf("saved list has no entry for %s", id)
		}
		r = tr.delete("/me/saved-places/" + savedID)
		if r.Status >= 300 {
			t.Fatalf("unsave: %d %s", r.Status, truncate(r.Body))
		}
		if strings.Contains(string(tr.mustGet("/me/saved-places").Body), id) {
			t.Fatalf("spot still saved after unsave")
		}
	})

	t.Run("a suspended business drops off the map", func(t *testing.T) {
		a := admin(t)
		a.mustPost("/admin/vendors/"+v.VendorID+"/suspend", map[string]string{"reason": "e2e check"})
		defer a.mustPost("/admin/vendors/"+v.VendorID+"/reinstate", map[string]string{})
		eventually(t, 15*time.Second, "suspended spot hidden", func() bool {
			r := tr.in(t).get("/places/" + id)
			return r.Status == http.StatusNotFound
		})
	})
}

// TestAdminConsole: the screens an admin opens every day answer, and a
// non-admin cannot open them.
func TestAdminConsole(t *testing.T) {
	a := admin(t)
	tr := signUpTraveller(t)
	for _, p := range []string{"/admin/kpis", "/admin/vendors"} {
		t.Run(p, func(t *testing.T) {
			a.in(t).mustGet(p)
			r := tr.in(t).get(p)
			if r.Status != http.StatusForbidden && r.Status != http.StatusUnauthorized {
				t.Fatalf("traveller opened %s: %d", p, r.Status)
			}
			anon := newClient(t)
			must(t, anon.get(p), http.StatusUnauthorized)
		})
	}
}
