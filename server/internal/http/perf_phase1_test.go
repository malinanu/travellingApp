package httpapi_test

import (
	"compress/gzip"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/spotto/server/internal/auth"
	"github.com/spotto/server/internal/config"
	"github.com/spotto/server/internal/domain"
	httpapi "github.com/spotto/server/internal/http"
	"github.com/spotto/server/internal/store/postgres"
)

// perfServer starts the API with the given places cache TTL and returns it
// with a signed-in traveller's token and that traveller's id.
func perfServer(t *testing.T, store *postgres.Store, ttl time.Duration) (*httptest.Server, string, string) {
	t.Helper()
	ctx := context.Background()
	cfg := config.Config{PlacesCacheTTL: ttl}
	srv := httptest.NewServer(httpapi.New(store, auth.NewTokens("test-secret-"+t.Name()), cfg).Router(cfg))
	t.Cleanup(srv.Close)
	suffix := fmt.Sprintf("%d", time.Now().UnixNano())
	pw, _ := auth.HashPassword("testpass123")
	uid := "usr_perf_" + suffix
	email := "perf-" + suffix + "@example.com"
	must(t, store.CreateUser(ctx, domain.User{ID: uid, Email: email, PasswordHash: pw, Role: domain.RoleTraveller, CreatedAt: time.Now()}))
	return srv, loginAs(t, srv, email, "testpass123"), uid
}

func perfGetJSON(t *testing.T, srv *httptest.Server, tok, path string, out any) {
	t.Helper()
	req, _ := http.NewRequest("GET", srv.URL+path, nil)
	req.Header.Set("Authorization", "Bearer "+tok)
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("GET %s: %v", path, err)
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		b, _ := io.ReadAll(res.Body)
		t.Fatalf("GET %s: %d %s", path, res.StatusCode, b)
	}
	if err := json.NewDecoder(res.Body).Decode(out); err != nil {
		t.Fatalf("GET %s: decode: %v", path, err)
	}
}

func findPlace(list []map[string]any, id string) map[string]any {
	for _, m := range list {
		if m["id"] == id {
			return m
		}
	}
	return nil
}

// The list now loads every vibe aggregate in one query; it must match what
// the per-place query reports, for places with and without check-ins.
func TestPlacesListVibesMatchPerPlace(t *testing.T) {
	store := mustConnect(t)
	t.Cleanup(store.Close)
	ctx := context.Background()
	srv, tok, uid := perfServer(t, store, 0)

	suffix := fmt.Sprintf("%d", time.Now().UnixNano())
	withVibes, noVibes := "p_perf_v_"+suffix, "p_perf_n_"+suffix
	data, _ := json.Marshal(map[string]any{"category": "cafe", "lat": 6.0, "lng": 80.2})
	must(t, store.UpsertPlace(ctx, domain.Place{ID: withVibes, Name: "Perf Vibes " + suffix, Data: data}))
	must(t, store.UpsertPlace(ctx, domain.Place{ID: noVibes, Name: "Perf Quiet " + suffix, Data: data}))
	must(t, store.AddVibeCheckin(ctx, withVibes, uid, 4, 2, 3))

	want, err := store.VibeAggregates(ctx, []string{withVibes, noVibes})
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{withVibes, noVibes} {
		single, err := store.VibeAggregate(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		if want[id] != single {
			t.Fatalf("%s: batch %+v != single %+v", id, want[id], single)
		}
	}
	if want[withVibes].SampleSize != 1 || want[withVibes].Productive != 4 {
		t.Fatalf("unexpected aggregate %+v", want[withVibes])
	}

	var list []map[string]any
	perfGetJSON(t, srv, tok, "/places", &list)
	for _, id := range []string{withVibes, noVibes} {
		m := findPlace(list, id)
		if m == nil {
			t.Fatalf("%s missing from /places", id)
		}
		vibe, _ := m["vibe"].(map[string]any)
		if vibe == nil || int(vibe["sampleSize"].(float64)) != want[id].SampleSize {
			t.Fatalf("%s: list vibe %v, want %+v", id, m["vibe"], want[id])
		}
	}
}

// The list reads its page straight from the geo index: nearest first,
// paged by offset/limit, a new place shows at once, the page size and cap
// come from config, and per-request fields (distance) never stick to a
// place.
func TestPlacesListPagesFromIndex(t *testing.T) {
	store := mustConnect(t)
	t.Cleanup(store.Close)
	ctx := context.Background()
	cfg := config.Config{PlacesPageSize: 2, PlacesMaxLimit: 3}
	srv := httptest.NewServer(httpapi.New(store, auth.NewTokens("test-secret-"+t.Name()), cfg).Router(cfg))
	t.Cleanup(srv.Close)
	suffix := fmt.Sprintf("%d", time.Now().UnixNano())
	pw, _ := auth.HashPassword("testpass123")
	email := "perf-idx-" + suffix + "@example.com"
	must(t, store.CreateUser(ctx, domain.User{ID: "usr_perf_idx_" + suffix, Email: email, PasswordHash: pw, Role: domain.RoleTraveller, CreatedAt: time.Now()}))
	tok := loginAs(t, srv, email, "testpass123")

	// A spot in open sea, far from any other test's places (and from
	// earlier runs of this one), and three more at growing distances.
	lat := -40 - float64(time.Now().UnixNano()%1000)*0.02
	const lng = -123.4
	ids := make([]string, 4)
	for i := range ids {
		ids[i] = fmt.Sprintf("p_perf_idx%d_%s", i, suffix)
		data, _ := json.Marshal(map[string]any{"category": "cafe", "lat": lat + float64(i)*0.001, "lng": lng})
		must(t, store.UpsertPlace(ctx, domain.Place{ID: ids[i], Name: "Perf Index " + suffix, Data: data}))
	}
	at := fmt.Sprintf("lat=%v&lng=%v", lat, lng)

	var page []map[string]any
	perfGetJSON(t, srv, tok, "/places?"+at, &page)
	if len(page) != 2 || page[0]["id"] != ids[0] || page[1]["id"] != ids[1] {
		t.Fatalf("default page: want %s, %s nearest first, got %v", ids[0], ids[1], placeIDs(page))
	}
	if page[0]["distanceKm"] == nil {
		t.Fatalf("expected a distance on %s", ids[0])
	}
	page = nil
	perfGetJSON(t, srv, tok, "/places?"+at+"&offset=2&limit=1", &page)
	if len(page) != 1 || page[0]["id"] != ids[2] {
		t.Fatalf("offset 2 limit 1: want %s, got %v", ids[2], placeIDs(page))
	}
	page = nil
	perfGetJSON(t, srv, tok, "/places?"+at+"&limit=50", &page)
	if len(page) != 3 {
		t.Fatalf("limit 50 should be capped at 3, got %d", len(page))
	}

	// A place added now shows on the next request.
	later := "p_perf_idx_later_" + suffix
	data, _ := json.Marshal(map[string]any{"category": "cafe", "lat": lat, "lng": lng + 0.0005})
	must(t, store.UpsertPlace(ctx, domain.Place{ID: later, Name: "Perf Index Later " + suffix, Data: data}))
	page = nil
	perfGetJSON(t, srv, tok, "/places?"+at, &page)
	if findPlace(page, later) == nil {
		t.Fatalf("%s should show at once, got %v", later, placeIDs(page))
	}

	// Without a location there is no distance. (A fresh slice: decoding
	// into the old one would keep the old maps' keys.)
	page = nil
	perfGetJSON(t, srv, tok, "/places?limit=3", &page)
	for _, m := range page {
		if _, ok := m["distanceKm"]; ok {
			t.Fatalf("distance on a list without a location: %v", m)
		}
	}

	// Place detail still works.
	var detail map[string]any
	perfGetJSON(t, srv, tok, "/places/"+later, &detail)
	if detail["id"] != later {
		t.Fatalf("detail for %s: %v", later, detail["id"])
	}
}

// A map tile returns the places inside it, at most one per grid cell, and
// rejects a tile outside the map.
func TestPlacesTile(t *testing.T) {
	store := mustConnect(t)
	t.Cleanup(store.Close)
	ctx := context.Background()
	cfg := config.Config{MapTileLimit: 4} // a 2x2 grid
	srv := httptest.NewServer(httpapi.New(store, auth.NewTokens("test-secret-"+t.Name()), cfg).Router(cfg))
	t.Cleanup(srv.Close)
	suffix := fmt.Sprintf("%d", time.Now().UnixNano())
	pw, _ := auth.HashPassword("testpass123")
	email := "perf-tile-" + suffix + "@example.com"
	must(t, store.CreateUser(ctx, domain.User{ID: "usr_perf_tile_" + suffix, Email: email, PasswordHash: pw, Role: domain.RoleTraveller, CreatedAt: time.Now()}))
	tok := loginAs(t, srv, email, "testpass123")

	// Zoom 12 tile x=650, y=2698 is a patch of the South Pacific. Put ten
	// places close together in one corner of it.
	const lat, lng = -49.55, -122.8
	for i := 0; i < 10; i++ {
		data, _ := json.Marshal(map[string]any{"category": "cafe", "lat": lat + float64(i)*0.0001, "lng": lng})
		must(t, store.UpsertPlace(ctx, domain.Place{ID: fmt.Sprintf("p_perf_tile%d_%s", i, suffix), Name: "Perf Tile " + suffix, Data: data}))
	}
	var tile []map[string]any
	perfGetJSON(t, srv, tok, "/places/tile?z=12&x=650&y=2698", &tile)
	found := 0
	for _, m := range tile {
		// Earlier runs leave places here too; all of them share one cell.
		if id, _ := m["id"].(string); strings.HasPrefix(id, "p_perf_tile") {
			found++
		}
	}
	if found != 1 {
		t.Fatalf("ten places in one grid cell should give one pin, got %d (%v)", found, placeIDs(tile))
	}
	if len(tile) > 4 {
		t.Fatalf("a 2x2 grid gives at most 4 pins, got %d", len(tile))
	}

	req, _ := http.NewRequest("GET", srv.URL+"/places/tile?z=2&x=9&y=0", nil)
	req.Header.Set("Authorization", "Bearer "+tok)
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != http.StatusBadRequest {
		t.Fatalf("tile outside the map: want 400, got %d", res.StatusCode)
	}
}

func placeIDs(list []map[string]any) []any {
	out := make([]any, len(list))
	for i, m := range list {
		out[i] = m["id"]
	}
	return out
}

func TestJSONResponsesAreGzipped(t *testing.T) {
	store := mustConnect(t)
	t.Cleanup(store.Close)
	srv, tok, _ := perfServer(t, store, 0)

	req, _ := http.NewRequest("GET", srv.URL+"/places", nil)
	req.Header.Set("Authorization", "Bearer "+tok)
	req.Header.Set("Accept-Encoding", "gzip")
	// A Transport with compression disabled leaves the body as sent.
	client := &http.Client{Transport: &http.Transport{DisableCompression: true}}
	res, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	if got := res.Header.Get("Content-Encoding"); got != "gzip" {
		t.Fatalf("Content-Encoding = %q, want gzip", got)
	}
	zr, err := gzip.NewReader(res.Body)
	if err != nil {
		t.Fatal(err)
	}
	var list []map[string]any
	if err := json.NewDecoder(zr).Decode(&list); err != nil {
		t.Fatalf("gzipped body is not the JSON list: %v", err)
	}
}

func TestHousekeepingPrunesOldRows(t *testing.T) {
	store := mustConnect(t)
	t.Cleanup(store.Close)
	ctx := context.Background()
	srv := httpapi.New(store, auth.NewTokens("test-secret-"+t.Name()), config.Config{})

	suffix := fmt.Sprintf("%d", time.Now().UnixNano())
	oldID, err := store.EnqueueOutboxEvent(ctx, "test", "k-old-"+suffix, "test.old", map[string]any{})
	must(t, err)
	newID, err := store.EnqueueOutboxEvent(ctx, "test", "k-new-"+suffix, "test.new", map[string]any{})
	must(t, err)
	must(t, store.MarkOutboxPublished(ctx, oldID))
	must(t, store.MarkOutboxPublished(ctx, newID))
	_, err = store.Pool.Exec(ctx, `UPDATE outbox_events SET published_at = now() - interval '8 days' WHERE id=$1`, oldID)
	must(t, err)
	pendingID, err := store.EnqueueOutboxEvent(ctx, "test", "k-pending-"+suffix, "test.pending", map[string]any{})
	must(t, err)

	pw, _ := auth.HashPassword("testpass123")
	uid := "usr_hk_" + suffix
	must(t, store.CreateUser(ctx, domain.User{ID: uid, Email: "hk-" + suffix + "@example.com", PasswordHash: pw, Role: domain.RoleTraveller, CreatedAt: time.Now()}))
	must(t, store.InsertPendingUpload(ctx, postgres.PendingUpload{ObjectKey: "hk/expired-" + suffix, UploadedBy: uid, OwnerType: "user", OwnerID: uid, Role: "avatar", ExpiresAt: time.Now().Add(-time.Hour)}))
	must(t, store.InsertPendingUpload(ctx, postgres.PendingUpload{ObjectKey: "hk/live-" + suffix, UploadedBy: uid, OwnerType: "user", OwnerID: uid, Role: "avatar", ExpiresAt: time.Now().Add(time.Hour)}))

	srv.RunHousekeeping(ctx, time.Now())
	must(t, srv.RunOutboxRetention(ctx, time.Now()))

	count := func(q string, args ...any) int {
		var n int
		must(t, store.Pool.QueryRow(ctx, q, args...).Scan(&n))
		return n
	}
	if n := count(`SELECT count(*) FROM outbox_events WHERE id=$1`, oldID); n != 0 {
		t.Fatalf("old published event kept")
	}
	if n := count(`SELECT count(*) FROM outbox_events WHERE id = ANY($1)`, []string{newID, pendingID}); n != 2 {
		t.Fatalf("recent or pending events pruned: %d left of 2", n)
	}
	if n := count(`SELECT count(*) FROM pending_uploads WHERE object_key=$1`, "hk/expired-"+suffix); n != 0 {
		t.Fatalf("expired pending upload kept")
	}
	if n := count(`SELECT count(*) FROM pending_uploads WHERE object_key=$1`, "hk/live-"+suffix); n != 1 {
		t.Fatalf("live pending upload pruned")
	}
}
