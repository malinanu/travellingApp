package httpapi_test

// Trips on the server: /me/trip (the app's single trip) keeps the whole
// document, /me/trips sees it with its derived stops, other travellers get
// 404, and a day's events come from the stop that day.

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/spotto/server/internal/auth"
	"github.com/spotto/server/internal/config"
	"github.com/spotto/server/internal/domain"
	httpapi "github.com/spotto/server/internal/http"
)

func rawReq(t *testing.T, srv *httptest.Server, method, path, token, body string) (int, []byte) {
	t.Helper()
	req, _ := http.NewRequest(method, srv.URL+path, bytes.NewReader([]byte(body)))
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	b, _ := io.ReadAll(res.Body)
	return res.StatusCode, b
}

func canonicalJSON(t *testing.T, b []byte) string {
	t.Helper()
	var v any
	if err := json.Unmarshal(b, &v); err != nil {
		t.Fatalf("not json: %s", b)
	}
	out, _ := json.Marshal(v)
	return string(out)
}

func TestTripsAPI(t *testing.T) {
	store := mustConnect(t)
	t.Cleanup(store.Close)
	ctx := context.Background()
	cfg := config.Config{CORSOrigins: []string{"http://localhost:3000"}, TOTPEncryptionKey: make([]byte, 32)}
	srv := httptest.NewServer(httpapi.New(store, auth.NewTokens("test-secret-"+t.Name()), cfg).Router(cfg))
	t.Cleanup(srv.Close)

	purge := func() {
		store.Pool.Exec(ctx, `DELETE FROM events WHERE id LIKE 'evt_tripsapi_%'`)
		store.Pool.Exec(ctx, `DELETE FROM users WHERE id LIKE 'usr_tripsapi_%'`)
	}
	purge()
	t.Cleanup(purge)
	pw, _ := auth.HashPassword("testpass123")
	for _, u := range []domain.User{
		{ID: "usr_tripsapi_a", Email: "a@tripsapi.dev", Role: domain.RoleTraveller},
		{ID: "usr_tripsapi_b", Email: "b@tripsapi.dev", Role: domain.RoleTraveller},
	} {
		u.PasswordHash, u.CreatedAt = pw, time.Now()
		must(t, store.CreateUser(ctx, u))
	}
	tokA := loginAs(t, srv, "a@tripsapi.dev", "testpass123")
	tokB := loginAs(t, srv, "b@tripsapi.dev", "testpass123")

	// No trip yet: null, as before.
	if code, body := rawReq(t, srv, http.MethodGet, "/me/trip", tokA, ""); code != http.StatusOK || string(bytes.TrimSpace(body)) != "null" {
		t.Fatalf("GET /me/trip before any = %d %s", code, body)
	}

	doc := `{"name":"Hills","code":"TRP-K4N","startDate":"2027-01-10","collaborators":[],
		"days":[{"id":"d1","stops":[{"id":"x1","placeId":"p1","time":540}]},{"id":"d2","stops":[]},{"id":"d3","stops":[],"location":"Ella","regionId":"ella"}],
		"segments":[{"id":"seg1","location":"Kandy","regionId":"kandy","startDay":1,"endDay":2}],
		"inspirations":[{"id":"i1","url":"https://example.com/v","title":"Video","platform":"web","note":"go early","addedAt":"2026-12-20"}]}`
	if code, body := rawReq(t, srv, http.MethodPut, "/me/trip", tokA, doc); code != http.StatusOK {
		t.Fatalf("PUT /me/trip = %d %s", code, body)
	}
	code, body := rawReq(t, srv, http.MethodGet, "/me/trip", tokA, "")
	if code != http.StatusOK || canonicalJSON(t, body) != canonicalJSON(t, []byte(doc)) {
		t.Fatalf("GET /me/trip after PUT = %d\n got %s\nwant %s", code, canonicalJSON(t, body), canonicalJSON(t, []byte(doc)))
	}
	if code, body := rawReq(t, srv, http.MethodPut, "/me/trip", tokA, `[1,2]`); code != http.StatusBadRequest {
		t.Fatalf("PUT /me/trip with an array = %d %s, want 400", code, body)
	}

	var list struct {
		Trips []domain.UserTrip `json:"trips"`
	}
	if code := doReqJSON(t, srv, http.MethodGet, "/me/trips", tokA, nil, &list); code != http.StatusOK || len(list.Trips) != 1 {
		t.Fatalf("GET /me/trips = %d %+v", code, list)
	}
	cur := list.Trips[0]
	if !cur.IsCurrent || cur.EndDate != "2027-01-12" || len(cur.Stops) != 2 ||
		cur.Stops[0].DestinationID != "kandy" || cur.Stops[1].DestinationID != "ella" || cur.Stops[1].StartDate != "2027-01-12" {
		t.Fatalf("current trip = %+v", cur)
	}

	// Another traveller can't see or touch it.
	tripPath := "/me/trips/" + cur.ID
	for _, c := range []struct{ method, path, body string }{
		{http.MethodGet, tripPath, ""},
		{http.MethodPut, tripPath, `{"name":"x"}`},
		{http.MethodDelete, tripPath, ""},
		{http.MethodPut, tripPath + "/stops", `{"stops":[]}`},
		{http.MethodPost, tripPath + "/items", `{"date":"2027-01-10","custom":"x"}`},
		{http.MethodPost, tripPath + "/feedback", `{"placeId":"p1","action":"pick"}`},
		{http.MethodGet, tripPath + "/events?date=2027-01-10", ""},
	} {
		if code, body := rawReq(t, srv, c.method, c.path, tokB, c.body); code != http.StatusNotFound {
			t.Errorf("%s %s by another traveller = %d %s, want 404", c.method, c.path, code, body)
		}
	}

	// Items: added with the slot's time, then skipped, then removed.
	var item domain.TripItem
	if code := doReqJSON(t, srv, http.MethodPost, tripPath+"/items", tokA,
		map[string]any{"date": "2027-01-10", "slot": "slot_morning", "placeId": "p1"}, &item); code != http.StatusCreated || item.Time == nil || *item.Time != 540 {
		t.Fatalf("add item = %d %+v", code, item)
	}
	if code := doReqJSON(t, srv, http.MethodPatch, tripPath+"/items/"+item.ID, tokA, map[string]any{"skipped": true}, &item); code != http.StatusOK || !item.Skipped {
		t.Fatalf("skip item = %d %+v", code, item)
	}
	if code := doReqJSON(t, srv, http.MethodDelete, tripPath+"/items/"+item.ID, tokA, nil, nil); code != http.StatusNoContent {
		t.Fatalf("delete item = %d", code)
	}
	if code := doReqJSON(t, srv, http.MethodPost, tripPath+"/feedback", tokA,
		map[string]any{"placeId": "p1", "action": "swap", "slot": "slot_morning", "date": "2027-01-10"}, nil); code != http.StatusCreated {
		t.Fatalf("feedback = %d", code)
	}

	// Events at the Kandy stop on day 1: the one in Kandy that day, not the
	// one in Ella or the one in Kandy a week later.
	day1 := time.Date(2027, 1, 10, 18, 0, 0, 0, time.FixedZone("LK", 5*3600+1800))
	for _, ev := range []domain.Event{
		{ID: "evt_tripsapi_kandy", Title: "Perahera rehearsal", StartsAt: day1, Lat: 7.2936, Lng: 80.6413},
		{ID: "evt_tripsapi_ella", Title: "Ella night", StartsAt: day1, Lat: 6.8667, Lng: 81.0466},
		{ID: "evt_tripsapi_later", Title: "Kandy later", StartsAt: day1.AddDate(0, 0, 7), Lat: 7.2936, Lng: 80.6413},
	} {
		ev.Status = domain.EventPublished
		if _, err := store.CreateEvent(ctx, ev); err != nil {
			t.Fatal(err)
		}
	}
	var evOut struct {
		Stop   *domain.TripStop `json:"stop"`
		Events []struct {
			Kind string `json:"kind"`
			ID   string `json:"id"`
		} `json:"events"`
	}
	if code := doReqJSON(t, srv, http.MethodGet, tripPath+"/events?date=2027-01-10", tokA, nil, &evOut); code != http.StatusOK {
		t.Fatalf("events = %d", code)
	}
	if evOut.Stop == nil || evOut.Stop.DestinationID != "kandy" {
		t.Fatalf("events stop = %+v", evOut.Stop)
	}
	var found []string
	for _, e := range evOut.Events {
		if e.Kind == "event" && len(e.ID) > 13 && e.ID[:13] == "evt_tripsapi_" {
			found = append(found, e.ID)
		}
	}
	if len(found) != 1 || found[0] != "evt_tripsapi_kandy" {
		t.Fatalf("events on day 1 at Kandy = %v", found)
	}
	if code := doReqJSON(t, srv, http.MethodGet, tripPath+"/events?date=2027-03-01", tokA, nil, &evOut); code != http.StatusOK || evOut.Stop != nil || len(evOut.Events) != 0 {
		t.Fatalf("events on a day with no stop = %d %+v", code, evOut)
	}

	// A second trip made current takes over /me/trip; the first keeps its doc.
	var second domain.UserTrip
	if code := doReqJSON(t, srv, http.MethodPost, "/me/trips", tokA,
		map[string]any{"name": "South coast", "startDate": "2027-02-01", "stops": []map[string]any{{"destinationId": "mirissa", "startDate": "2027-02-01", "endDate": "2027-02-03"}}},
		&second); code != http.StatusCreated || second.IsCurrent || second.EndDate != "2027-02-03" || len(second.Stops) != 1 {
		t.Fatalf("create trip = %d %+v", code, second)
	}
	if code := doReqJSON(t, srv, http.MethodPut, "/me/trips/"+second.ID, tokA, map[string]any{"isCurrent": true, "pace": "relaxed", "party": "couple"}, &second); code != http.StatusOK || !second.IsCurrent || second.Pace != "relaxed" {
		t.Fatalf("make current = %d %+v", code, second)
	}
	var first domain.UserTrip
	if code := doReqJSON(t, srv, http.MethodGet, tripPath, tokA, nil, &first); code != http.StatusOK || first.IsCurrent || canonicalJSON(t, first.Doc) != canonicalJSON(t, []byte(doc)) {
		t.Fatalf("first trip after switching = %d %+v", code, first)
	}
}
