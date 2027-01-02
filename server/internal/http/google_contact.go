package httpapi

// Live Google phone and website. Google's Places terms let Spotto store a
// place's ID but not its phone number or website, so a spot whose vendor
// hasn't entered their own gets Google's looked up fresh, only when a
// traveller taps Call or Website. The answer is never cached: the response
// says no-store and the app keeps it in memory only while the card is open.
//
// A vendor's own phone and website (vendor portal profile, synced into
// places.data.contact by syncVendorPlace) always win, and for those
// fields Google is never asked.

import (
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"strings"

	"github.com/go-chi/chi/v5"
	"github.com/spotto/server/internal/googleplaces"
)

// googleContactFields lists which of "phone" and "website" a traveller
// could look up live from Google for this place, from its placeJSON/data
// map: only for places imported from or linked to a Google listing, and
// only the fields the vendor or team haven't filled in themselves.
func googleContactFields(m map[string]any) []string {
	if source, _ := m["source"].(string); source != "google_places" {
		return nil
	}
	if id, _ := m["sourceId"].(string); strings.TrimSpace(id) == "" {
		return nil
	}
	contact, _ := m["contact"].(map[string]any)
	var out []string
	for _, f := range []string{"phone", "website"} {
		if v, _ := contact[f].(string); strings.TrimSpace(v) == "" {
			out = append(out, f)
		}
	}
	return out
}

// googleContactEnabled reports whether live Google phone/website lookups
// can run at all (a Places client and a cap above zero).
func (s *Server) googleContactEnabled() bool {
	return s.Places != nil && s.GoogleContactDailyCap > 0
}

// handlePlaceGoogleContact answers GET /places/{id}/google-contact, which
// the app calls only when a traveller taps Call or Website on a spot that
// has no phone or website of its own. One Google call returns both, so a
// second tap on the same open card costs nothing.
func (s *Server) handlePlaceGoogleContact(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	p, err := s.Store.PlaceByID(r.Context(), chi.URLParam(r, "id"))
	if err != nil {
		storeErr(w, err)
		return
	}
	var data map[string]any
	_ = json.Unmarshal(p.Data, &data)
	contact, _ := data["contact"].(map[string]any)
	own := func(f string) string { v, _ := contact[f].(string); return strings.TrimSpace(v) }
	out := map[string]any{"phone": own("phone"), "website": own("website"), "source": ""}

	need := googleContactFields(data)
	if len(need) == 0 {
		// The vendor's own details (or no Google listing): nothing to ask.
		writeJSON(w, http.StatusOK, out)
		return
	}
	if !s.googleContactEnabled() {
		writeJSON(w, http.StatusOK, out)
		return
	}
	if !s.takeDailyLookup(r.Context(), &s.googleContacts, "googlecontact", s.GoogleContactDailyCap) {
		log.Printf("google contact: daily cap reached (GOOGLE_CONTACT_DAILY_CAP=%d), skipped place %s", s.GoogleContactDailyCap, p.ID)
		writeErrCode(w, http.StatusServiceUnavailable, "contact_limit", "We couldn't load this right now. Please try again later.")
		return
	}
	googleID, _ := data["sourceId"].(string)
	g, err := s.Places.PlaceContact(r.Context(), googleID)
	if errors.Is(err, googleplaces.ErrNoResult) {
		writeJSON(w, http.StatusOK, out)
		return
	}
	if err != nil {
		writeUpstreamErr(w, http.StatusBadGateway, err, "load live Google contact for place "+p.ID, "We couldn't load this right now. Please try again later.")
		return
	}
	for _, f := range need {
		switch f {
		case "phone":
			if g.Phone != "" {
				out["phone"] = g.Phone
				out["source"] = "Google Maps"
			}
		case "website":
			if g.Website != "" {
				out["website"] = g.Website
				out["source"] = "Google Maps"
			}
		}
	}
	writeJSON(w, http.StatusOK, out)
}
