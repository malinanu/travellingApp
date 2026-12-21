package httpapi_test

import (
	"compress/gzip"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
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

// With a TTL the list is served from memory: a place added after the first
// request doesn't show until the TTL passes, and per-request fields (distance)
// never leak from one request into the next.
func TestPlacesListCache(t *testing.T) {
	store := mustConnect(t)
	t.Cleanup(store.Close)
	ctx := context.Background()
	srv, tok, _ := perfServer(t, store, time.Hour)

	suffix := fmt.Sprintf("%d", time.Now().UnixNano())
	first, later := "p_perf_c1_"+suffix, "p_perf_c2_"+suffix
	data, _ := json.Marshal(map[string]any{"category": "cafe", "lat": 6.0, "lng": 80.2})
	must(t, store.UpsertPlace(ctx, domain.Place{ID: first, Name: "Perf Cache " + suffix, Data: data}))

	var withLoc []map[string]any
	perfGetJSON(t, srv, tok, "/places?lat=6.01&lng=80.21", &withLoc)
	if m := findPlace(withLoc, first); m == nil || m["distanceKm"] == nil {
		t.Fatalf("expected %s with a distance, got %v", first, m)
	}

	must(t, store.UpsertPlace(ctx, domain.Place{ID: later, Name: "Perf Cache Later " + suffix, Data: data}))

	var noLoc []map[string]any
	perfGetJSON(t, srv, tok, "/places", &noLoc)
	m := findPlace(noLoc, first)
	if m == nil {
		t.Fatalf("%s missing from cached list", first)
	}
	if _, ok := m["distanceKm"]; ok {
		t.Fatalf("distance from the previous request leaked into the cache: %v", m["distanceKm"])
	}
	if findPlace(noLoc, later) != nil {
		t.Fatalf("%s appeared before the cache TTL passed: list is not cached", later)
	}

	// Place detail is never cached.
	var detail map[string]any
	perfGetJSON(t, srv, tok, "/places/"+later, &detail)
	if detail["id"] != later {
		t.Fatalf("detail for %s: %v", later, detail["id"])
	}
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
