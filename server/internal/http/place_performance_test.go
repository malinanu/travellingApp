package httpapi_test

// Repeat-tap merging and the admin business performance report
// (place_event_dedupe.go, admin_place_performance.go). Real Postgres like
// the other analytics tests; skips without a database.

import (
	"context"
	"fmt"
	"net/http"
	"testing"
	"time"

	"github.com/spotto/server/internal/auth"
	"github.com/spotto/server/internal/domain"
)

func countedCalls(t *testing.T, f *analyticsFixture, placeID string) (rows, counted int) {
	t.Helper()
	must(t, f.store.Pool.QueryRow(context.Background(),
		`SELECT count(*), count(*) FILTER (WHERE counted) FROM place_events WHERE place_id=$1 AND kind='call'`,
		placeID).Scan(&rows, &counted))
	return rows, counted
}

func TestRepeatTapsCountOnce(t *testing.T) {
	f := newAnalyticsFixture(t, "museums")
	ctx := context.Background()
	t.Cleanup(func() { f.store.SetDedupeMinutes(ctx, 30) })
	must(t, f.store.SetDedupeMinutes(ctx, 30))
	now := time.Now().UTC().Add(-2 * time.Hour)

	post := func(tok string, events ...map[string]any) {
		t.Helper()
		if s := postAuthJSON(t, f.srv, "/analytics/events", tok, map[string]any{"events": events}, nil); s != http.StatusOK {
			t.Fatalf("ingest status %d", s)
		}
	}
	call := func(at time.Time) map[string]any {
		return map[string]any{"placeId": f.placeID, "kind": "call", "source": "drawer", "at": at}
	}

	// Three taps on the number in a row are one call.
	post(f.travellerTok, call(now), call(now.Add(time.Minute)), call(now.Add(2*time.Minute)))
	if rows, counted := countedCalls(t, f, f.placeID); rows != 3 || counted != 1 {
		t.Fatalf("after 3 quick taps: %d rows, %d counted; want 3 rows kept, 1 counted", rows, counted)
	}
	// Another tap a few minutes later, in a separate batch, still merges.
	post(f.travellerTok, call(now.Add(10*time.Minute)))
	// A tap 40 minutes after the first is a new call.
	post(f.travellerTok, call(now.Add(40*time.Minute)))
	// A traveller with usage analytics off merges the same way, and counts
	// apart from the first traveller.
	post(f.noConsentTok, call(now), call(now.Add(time.Minute)))
	if rows, counted := countedCalls(t, f, f.placeID); rows != 7 || counted != 3 {
		t.Fatalf("got %d rows, %d counted; want 7 and 3", rows, counted)
	}
	var keyed, withUser int
	must(t, f.store.Pool.QueryRow(ctx, `SELECT count(*) FILTER (WHERE actor_key IS NOT NULL), count(*) FILTER (WHERE user_id=$2)
		FROM place_events WHERE place_id=$1 AND kind='call'`, f.placeID, f.noConsentUser).Scan(&keyed, &withUser))
	if keyed != 7 || withUser != 0 {
		t.Fatalf("actor keys on %d rows (want 7), no-consent user id kept on %d (want 0)", keyed, withUser)
	}

	// The vendor's own reports count the deduped number.
	var rep struct{ Totals map[string]int }
	if s := getAuthJSON(t, f.srv, "/vendor/reports", f.ownerToken, &rep); s != http.StatusOK {
		t.Fatalf("reports status %d", s)
	}
	if rep.Totals["calls"] != 3 {
		t.Fatalf("vendor reports calls = %d, want 3 (deduped)", rep.Totals["calls"])
	}

	// Merging off: every tap counts.
	must(t, f.store.SetDedupeMinutes(ctx, 0))
	post(f.travellerTok, call(now.Add(90*time.Minute)), call(now.Add(91*time.Minute)))
	if _, counted := countedCalls(t, f, f.placeID); counted != 5 {
		t.Fatalf("with merging off, counted = %d, want 5", counted)
	}

	// Offer views written server-side merge too.
	must(t, f.store.SetDedupeMinutes(ctx, 30))
	must(t, f.store.UpsertOffer(ctx, domain.Offer{ID: anaPrefix + "off2", VendorID: f.vendor.ID, Title: "Tea", Status: domain.OfferLive}))
	for i := 0; i < 3; i++ {
		postAuthJSON(t, f.srv, "/offers/"+anaPrefix+"off2/view", f.travellerTok, nil, nil)
	}
	var views, countedViews int
	must(t, f.store.Pool.QueryRow(ctx, `SELECT count(*), count(*) FILTER (WHERE counted) FROM place_events
		WHERE place_id=$1 AND kind='offer_view'`, f.placeID).Scan(&views, &countedViews))
	if views != 3 || countedViews != 1 {
		t.Fatalf("offer views: %d rows, %d counted; want 3 and 1", views, countedViews)
	}
}

func TestAdminPlacePerformanceReport(t *testing.T) {
	f := newAnalyticsFixture(t, "museums")
	ctx := context.Background()
	must(t, f.store.SetDedupeMinutes(ctx, 30))

	// An admin (super-admin email in this server's config).
	pw, _ := auth.HashPassword("testpass123")
	must(t, f.store.CreateUser(ctx, domain.User{ID: anaPrefix + "admin", Email: "super@" + anaPrefix + "dev", PasswordHash: pw,
		Role: domain.RoleAdmin, CreatedAt: time.Now()}))
	adminTok := loginAs(t, f.srv, "super@"+anaPrefix+"dev", "testpass123")

	// A spot no business has claimed, at the fixture's location, and six
	// unclaimed peers of the same category within 3 km.
	lat, lng := 5.9721, 80.4296
	spot := anaPrefix + "free"
	must(t, f.store.UpsertPlace(ctx, domain.Place{ID: spot, Name: "Corner Kottu",
		Data: []byte(fmt.Sprintf(`{"lat":%v,"lng":%v,"categoryId":"ana_test_kottu","town":"Weligama"}`, lat, lng))}))
	for i := 0; i < 6; i++ {
		must(t, f.store.UpsertPlace(ctx, domain.Place{ID: fmt.Sprintf("%speer%d", anaPrefix, i), Name: "Peer",
			Data: []byte(fmt.Sprintf(`{"lat":%v,"lng":%v,"categoryId":"ana_test_kottu"}`, lat+0.001*float64(i+1), lng))}))
	}
	t.Cleanup(func() {
		f.store.Pool.Exec(ctx, `DELETE FROM traveller_presence WHERE user_id LIKE 'ana_test_%'`)
		f.store.Pool.Exec(ctx, `DELETE FROM admin_audit_log WHERE target_id = 'analytics_dedupe_minutes'`)
	})

	// Events on the unclaimed spot are kept now: two people open it, one of
	// them three times in a row; one taps directions.
	now := time.Now().UTC().Add(-time.Hour)
	ev := func(kind string, at time.Time) map[string]any {
		return map[string]any{"placeId": spot, "kind": kind, "source": "map", "at": at}
	}
	var out struct{ Accepted int }
	postAuthJSON(t, f.srv, "/analytics/events", f.travellerTok, map[string]any{"events": []map[string]any{
		ev("profile_view", now), ev("profile_view", now.Add(time.Minute)), ev("profile_view", now.Add(2*time.Minute)),
		ev("directions", now.Add(3*time.Minute)),
	}}, &out)
	if out.Accepted != 4 {
		t.Fatalf("unclaimed spot: accepted %d, want 4", out.Accepted)
	}
	postAuthJSON(t, f.srv, "/analytics/events", f.noConsentTok, map[string]any{"events": []map[string]any{ev("profile_view", now)}}, nil)
	// One peer had activity: 1 view from an anonymous (old-style) event.
	if _, err := f.store.InsertPlaceEvents(ctx, []domain.PlaceEvent{{PlaceID: anaPrefix + "peer0", Kind: "profile_view", Source: "map", At: now}}); err != nil {
		t.Fatal(err)
	}

	// Nine travellers were in the area today: below the threshold, hidden.
	today := time.Now().In(domain.ColomboTZ).Format("2006-01-02")
	cellLat, cellLng := int(lat*100), int(lng*100)
	addPresence := func(i int) {
		id := fmt.Sprintf("%sarea%d", anaPrefix, i)
		must(t, f.store.CreateUser(ctx, domain.User{ID: id, Email: id + "@" + anaPrefix + "dev", PasswordHash: pw,
			Role: domain.RoleTraveller, CreatedAt: time.Now()}))
		if _, err := f.store.Pool.Exec(ctx, `INSERT INTO traveller_presence (user_id, day, cell_lat, cell_lng) VALUES ($1, $2::date, $3, $4)`,
			id, today, cellLat, cellLng); err != nil {
			t.Fatal(err)
		}
	}
	for i := 0; i < 9; i++ {
		addPresence(i)
	}

	type report struct {
		Place      struct{ ID, Name, Category string }
		Vendor     *struct{ ID string }
		Registered bool
		Period     struct {
			Days     int
			From, To string
		}
		Totals map[string]int
		Daily  []map[string]any
		Peers  struct {
			Available                      bool
			Peers                          int
			RadiusKm, MedianViews          float64
			BeatsViewsPct, BeatsActionsPct int
		}
		Area struct {
			Hidden             bool
			People, PersonDays int
			MinShown           int
			RadiusKm           float64
		}
		DedupeMinutes int
	}
	var rep report
	if s := getAuthJSON(t, f.srv, "/admin/places/"+spot+"/performance?days=7", adminTok, &rep); s != http.StatusOK {
		t.Fatalf("performance status %d", s)
	}
	if rep.Vendor != nil || rep.Registered {
		t.Errorf("unclaimed spot reported a vendor: %+v registered=%v", rep.Vendor, rep.Registered)
	}
	if rep.Totals["profileViews"] != 2 || rep.Totals["uniqueVisitors"] != 2 || rep.Totals["directions"] != 1 || rep.Totals["actions"] != 1 {
		t.Errorf("totals = %v; want 2 views (repeats merged), 2 unique visitors, 1 directions", rep.Totals)
	}
	if rep.Period.Days != 7 || len(rep.Daily) != 7 {
		t.Errorf("period %+v with %d daily rows, want 7", rep.Period, len(rep.Daily))
	}
	if !rep.Peers.Available || rep.Peers.Peers != 6 || rep.Peers.RadiusKm != 3 || rep.Peers.BeatsViewsPct != 100 {
		t.Errorf("peers = %+v; want 6 peers within 3 km, beating all of them on views", rep.Peers)
	}
	if !rep.Area.Hidden || rep.Area.People != 0 || rep.Area.MinShown != 10 {
		t.Errorf("area with 9 people should be hidden: %+v", rep.Area)
	}
	if rep.DedupeMinutes != 30 {
		t.Errorf("dedupeMinutes = %d", rep.DedupeMinutes)
	}

	// A tenth person shows the count; one with usage analytics off doesn't add.
	addPresence(9)
	addPresence(10)
	if _, err := f.store.Pool.Exec(ctx, `UPDATE users SET usage_analytics=false WHERE id=$1`, anaPrefix+"area10"); err != nil {
		t.Fatal(err)
	}
	if s := getAuthJSON(t, f.srv, "/admin/places/"+spot+"/performance?days=7", adminTok, &rep); s != http.StatusOK {
		t.Fatalf("performance status %d", s)
	}
	if rep.Area.Hidden || rep.Area.People != 10 || rep.Area.PersonDays != 10 {
		t.Errorf("area = %+v; want 10 people shown", rep.Area)
	}

	// The registered vendor's spot reports its vendor.
	if s := getAuthJSON(t, f.srv, "/admin/places/"+f.placeID+"/performance", adminTok, &rep); s != http.StatusOK {
		t.Fatalf("vendor spot status %d", s)
	}
	if rep.Vendor == nil || rep.Vendor.ID != f.vendor.ID || !rep.Registered || rep.Period.Days != 30 {
		t.Errorf("vendor spot: vendor %+v registered=%v days=%d", rep.Vendor, rep.Registered, rep.Period.Days)
	}

	// Bad input and permissions.
	if s := getAuthJSON(t, f.srv, "/admin/places/"+spot+"/performance?days=12", adminTok, nil); s != http.StatusBadRequest {
		t.Errorf("days=12: status %d, want 400", s)
	}
	if s := getAuthJSON(t, f.srv, "/admin/places/"+spot+"/performance", f.ownerToken, nil); s != http.StatusForbidden {
		t.Errorf("vendor reading the admin report: status %d, want 403", s)
	}

	// The repeat-tap window is an admin setting.
	var set struct{ DedupeMinutes int }
	if s := doReqJSON(t, f.srv, http.MethodPut, "/admin/settings/analytics", adminTok, map[string]int{"dedupeMinutes": 15}, &set); s != http.StatusOK || set.DedupeMinutes != 15 {
		t.Fatalf("put settings: status %d, %+v", s, set)
	}
	if s := doReqJSON(t, f.srv, http.MethodPut, "/admin/settings/analytics", adminTok, map[string]int{"dedupeMinutes": 5000}, nil); s != http.StatusBadRequest {
		t.Errorf("5000 minutes: status %d, want 400", s)
	}
	if s := getAuthJSON(t, f.srv, "/admin/settings/analytics", adminTok, &set); s != http.StatusOK || set.DedupeMinutes != 15 {
		t.Errorf("get settings: status %d, %+v", s, set)
	}
	must(t, f.store.SetDedupeMinutes(ctx, 30))
}
