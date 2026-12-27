package httpapi_test

// Real vendor analytics: ingest, dashboard/reports aggregation, flash-sale
// cooldown and the weekly report email. Same real-Postgres pattern as
// validate_test.go; skips automatically without a local database.

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/spotto/server/internal/auth"
	"github.com/spotto/server/internal/config"
	"github.com/spotto/server/internal/domain"
	httpapi "github.com/spotto/server/internal/http"
	"github.com/spotto/server/internal/mail"
	"github.com/spotto/server/internal/store/postgres"
)

// recordingMailer captures what the server would have emailed.
type recordingMailer struct {
	mu   sync.Mutex
	sent []sentMail
}

type sentMail struct{ To, Subject, Body string }

func (m *recordingMailer) Send(to, subject, body string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.sent = append(m.sent, sentMail{to, subject, body})
	return nil
}
func (m *recordingMailer) SendMessage(_ context.Context, msg mail.Message) (string, error) {
	return "rec", m.Send(msg.To, msg.Subject, msg.HTML)
}
func (m *recordingMailer) Enabled() bool    { return true }
func (m *recordingMailer) Provider() string { return "recording" }
func (m *recordingMailer) count() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.sent)
}

// getJSON makes an authenticated GET and decodes the body.
func getAuthJSON(t *testing.T, srv *httptest.Server, path, token string, out any) int {
	t.Helper()
	req, _ := http.NewRequest(http.MethodGet, srv.URL+path, nil)
	req.Header.Set("Authorization", "Bearer "+token)
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	if out != nil {
		json.NewDecoder(res.Body).Decode(out)
	}
	return res.StatusCode
}

func postAuthJSON(t *testing.T, srv *httptest.Server, path, token string, body any, out any) int {
	t.Helper()
	b, _ := json.Marshal(body)
	req, _ := http.NewRequest(http.MethodPost, srv.URL+path, bytes.NewReader(b))
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	if out != nil {
		json.NewDecoder(res.Body).Decode(out)
	}
	return res.StatusCode
}

const anaPrefix = "ana_test_"

func cleanupAnalytics(t *testing.T, store *postgres.Store) {
	t.Helper()
	ctx := context.Background()
	for _, q := range []string{
		`DELETE FROM place_events WHERE place_id LIKE 'ana_test_%'`,
		`DELETE FROM traveller_presence WHERE user_id LIKE 'ana_test_%'`,
		`DELETE FROM claims WHERE id LIKE 'ana_test_%'`,
		`DELETE FROM offers WHERE id LIKE 'ana_test_%'`,
		`DELETE FROM places WHERE id LIKE 'ana_test_%'`,
		`DELETE FROM users WHERE id LIKE 'ana_test_%'`,
		`DELETE FROM vendors WHERE id LIKE 'ana_test_%'`,
		`DELETE FROM river_job WHERE kind = 'email.message' AND args->>'message_id' IN (SELECT id FROM email_messages WHERE to_address LIKE '%@ana_test_%')`,
		`DELETE FROM email_messages WHERE to_address LIKE '%@ana_test_%'`,
	} {
		if _, err := store.Pool.Exec(ctx, q); err != nil {
			t.Fatalf("cleanup %q: %v", q, err)
		}
	}
}

type analyticsFixture struct {
	store         *postgres.Store
	srv           *httptest.Server
	api           *httpapi.Server
	mailer        *recordingMailer
	vendor        domain.Vendor
	placeID       string
	ownerToken    string
	travellerTok  string
	travellerID   string
	noConsentTok  string
	noConsentUser string
}

func newAnalyticsFixture(t *testing.T, category string) *analyticsFixture {
	t.Helper()
	store := mustConnect(t)
	t.Cleanup(store.Close)
	cleanupAnalytics(t, store)
	t.Cleanup(func() { cleanupAnalytics(t, store) })
	ctx := context.Background()

	cfg := config.Config{CORSOrigins: []string{"http://localhost:3000"}, TOTPEncryptionKey: make([]byte, 32), VendorAppURL: "http://localhost:3000",
		SuperAdminEmails: []string{"super@" + anaPrefix + "dev"}}
	api := httpapi.New(store, auth.NewTokens("test-secret-"+t.Name()), cfg)
	mailer := &recordingMailer{}
	api.Mail = mailer
	srv := httptest.NewServer(api.Router(cfg))
	t.Cleanup(srv.Close)

	now := time.Now()
	pw, _ := auth.HashPassword("testpass123")
	v := domain.Vendor{ID: anaPrefix + "ven", Name: "Analytics Cafe", Category: category, Town: "Weligama",
		Status: domain.VendorApproved, Tier: "pro", Flags: []string{}, SubmittedAt: now, Lat: 5.9721, Lng: 80.4296}
	must(t, store.UpsertVendor(ctx, v))
	placeID := anaPrefix + "plc"
	must(t, store.UpsertPlace(ctx, domain.Place{ID: placeID, Name: v.Name, VendorID: &v.ID, Data: []byte(`{"lat":5.9721,"lng":80.4296}`)}))
	must(t, store.CreateUser(ctx, domain.User{ID: anaPrefix + "owner", Email: "owner@" + anaPrefix + "dev", PasswordHash: pw,
		Role: domain.RoleVendor, VendorID: &v.ID, VendorRole: domain.VendorRoleOwner, CreatedAt: now}))
	must(t, store.CreateUser(ctx, domain.User{ID: anaPrefix + "trav", Email: "trav@" + anaPrefix + "dev", PasswordHash: pw,
		Role: domain.RoleTraveller, TravelStyle: []string{"nomad"}, CreatedAt: now}))
	must(t, store.CreateUser(ctx, domain.User{ID: anaPrefix + "anon", Email: "anon@" + anaPrefix + "dev", PasswordHash: pw,
		Role: domain.RoleTraveller, CreatedAt: now}))
	if _, err := store.Pool.Exec(ctx, `UPDATE users SET usage_analytics=false WHERE id=$1`, anaPrefix+"anon"); err != nil {
		t.Fatal(err)
	}
	return &analyticsFixture{
		store: store, srv: srv, api: api, mailer: mailer, vendor: v, placeID: placeID,
		ownerToken:    loginAs(t, srv, "owner@"+anaPrefix+"dev", "testpass123"),
		travellerTok:  loginAs(t, srv, "trav@"+anaPrefix+"dev", "testpass123"),
		travellerID:   anaPrefix + "trav",
		noConsentTok:  loginAs(t, srv, "anon@"+anaPrefix+"dev", "testpass123"),
		noConsentUser: anaPrefix + "anon",
	}
}

func TestPlaceEventIngest(t *testing.T) {
	f := newAnalyticsFixture(t, "museums")
	ctx := context.Background()
	now := time.Now().UTC()

	var out struct{ Accepted int }
	status := postAuthJSON(t, f.srv, "/analytics/events", f.travellerTok, map[string]any{"events": []map[string]any{
		{"placeId": f.placeID, "kind": "impression", "source": "map", "at": now},
		{"placeId": f.placeID, "kind": "profile_view", "source": "map", "at": now},
		{"placeId": f.placeID, "kind": "directions", "source": "drawer"},                              // no at -> now
		{"placeId": anaPrefix + "missing", "kind": "impression", "source": "map", "at": now},          // unknown place
		{"placeId": f.placeID, "kind": "offer_view", "source": "map", "at": now},                      // server-side only
		{"placeId": f.placeID, "kind": "bogus", "source": "map", "at": now},                           // bad kind
		{"placeId": f.placeID, "kind": "impression", "source": "nowhere", "at": now},                  // bad source
		{"placeId": f.placeID, "kind": "impression", "source": "map", "at": now.Add(-48 * time.Hour)}, // too old
		{"placeId": f.placeID, "kind": "impression", "source": "map", "at": now.Add(time.Hour)},       // future
	}}, &out)
	if status != http.StatusOK {
		t.Fatalf("ingest status %d", status)
	}
	if out.Accepted != 3 {
		t.Fatalf("accepted %d events, want 3", out.Accepted)
	}
	var withVendor, withUser int
	must(t, f.store.Pool.QueryRow(ctx, `SELECT count(*) FILTER (WHERE vendor_id=$2), count(*) FILTER (WHERE user_id=$3)
		FROM place_events WHERE place_id=$1`, f.placeID, f.vendor.ID, f.travellerID).Scan(&withVendor, &withUser))
	if withVendor != 3 || withUser != 3 {
		t.Fatalf("vendor attributed %d, user attributed %d; want 3 and 3", withVendor, withUser)
	}

	// A traveller who switched usage analytics off is still counted, but
	// anonymously.
	postAuthJSON(t, f.srv, "/analytics/events", f.noConsentTok, map[string]any{"events": []map[string]any{
		{"placeId": f.placeID, "kind": "impression", "source": "list"},
	}}, &out)
	var anonRows int
	must(t, f.store.Pool.QueryRow(ctx, `SELECT count(*) FROM place_events WHERE place_id=$1 AND source='list' AND user_id IS NULL`,
		f.placeID).Scan(&anonRows))
	if anonRows != 1 {
		t.Fatalf("want 1 anonymous event, got %d", anonRows)
	}

	// Oversized batches are refused outright.
	big := make([]map[string]any, 101)
	for i := range big {
		big[i] = map[string]any{"placeId": f.placeID, "kind": "impression", "source": "map"}
	}
	if s := postAuthJSON(t, f.srv, "/analytics/events", f.travellerTok, map[string]any{"events": big}, nil); s != http.StatusRequestEntityTooLarge {
		t.Fatalf("101 events: status %d, want 413", s)
	}
}

func TestVendorDashboardAndReportsUseRealData(t *testing.T) {
	f := newAnalyticsFixture(t, "museums")
	ctx := context.Background()
	now := time.Now()

	// This week: 4 impressions, 2 profile views, 1 directions. Last week: 1 view.
	var events []domain.PlaceEvent
	for i := 0; i < 4; i++ {
		events = append(events, domain.PlaceEvent{PlaceID: f.placeID, Kind: domain.PlaceEventImpression, Source: "map", At: now.Add(-time.Duration(i) * time.Minute)})
	}
	events = append(events,
		domain.PlaceEvent{PlaceID: f.placeID, Kind: domain.PlaceEventProfileView, Source: "map", At: now},
		domain.PlaceEvent{PlaceID: f.placeID, Kind: domain.PlaceEventProfileView, Source: "map", At: now},
		domain.PlaceEvent{PlaceID: f.placeID, Kind: domain.PlaceEventDirections, Source: "drawer", At: now},
		domain.PlaceEvent{PlaceID: f.placeID, Kind: domain.PlaceEventProfileView, Source: "map", At: now.AddDate(0, 0, -9)},
	)
	if _, err := f.store.InsertPlaceEvents(ctx, events); err != nil {
		t.Fatal(err)
	}
	must(t, f.store.UpsertOffer(ctx, domain.Offer{ID: anaPrefix + "off", VendorID: f.vendor.ID, Title: "Free flat white", Status: domain.OfferLive}))
	offerID := anaPrefix + "off"
	must(t, f.store.CreateClaim(ctx, domain.Claim{ID: anaPrefix + "clm", Code: "ANA-TEST-1", PlaceID: f.placeID, OfferID: &offerID,
		VendorID: &f.vendor.ID, TravellerID: f.travellerID, Status: domain.ClaimClaimed, ClaimedAt: now}))
	if _, err := f.store.RedeemClaim(ctx, anaPrefix+"clm", ""); err != nil {
		t.Fatal(err)
	}

	var dash struct {
		Kpis []struct {
			ID    string
			Value int
			Delta *int
		}
		Week []struct {
			Day                string
			Views, Redemptions int
		}
		HasActivity bool
	}
	if s := getAuthJSON(t, f.srv, "/vendor/dashboard", f.ownerToken, &dash); s != http.StatusOK {
		t.Fatalf("dashboard status %d", s)
	}
	got := map[string]int{}
	deltas := map[string]*int{}
	for _, k := range dash.Kpis {
		got[k.ID], deltas[k.ID] = k.Value, k.Delta
	}
	want := map[string]int{"offers": 1, "redeem": 1, "views": 2, "impressions": 4, "directions": 1}
	for id, v := range want {
		if got[id] != v {
			t.Errorf("kpi %s = %d, want %d", id, got[id], v)
		}
	}
	if deltas["views"] == nil || *deltas["views"] != 100 {
		t.Errorf("views delta = %v, want +100%% (2 vs 1)", deltas["views"])
	}
	if deltas["impressions"] != nil {
		t.Errorf("impressions delta should be null with no previous week, got %d", *deltas["impressions"])
	}
	if len(dash.Week) != 7 || dash.Week[6].Views != 2 || dash.Week[6].Redemptions != 1 || !dash.HasActivity {
		t.Errorf("week series wrong: %+v hasActivity=%v", dash.Week, dash.HasActivity)
	}

	var rep struct {
		Popular []struct{ H, V int }
		Trend   []struct {
			Wk  string
			You int
			Cat *float64
		}
		BenchmarkAvailable bool
		Totals             map[string]int
	}
	if s := getAuthJSON(t, f.srv, "/vendor/reports", f.ownerToken, &rep); s != http.StatusOK {
		t.Fatalf("reports status %d", s)
	}
	if len(rep.Popular) != 24 || len(rep.Trend) != 6 {
		t.Fatalf("popular %d points, trend %d weeks; want 24 and 6", len(rep.Popular), len(rep.Trend))
	}
	if rep.Trend[5].You != 2 || rep.Trend[4].You != 1 {
		t.Errorf("trend you = %+v, want last two weeks 1 then 2", rep.Trend)
	}
	// One museum vendor is far below MinBenchmarkCohort.
	if rep.BenchmarkAvailable || rep.Trend[5].Cat != nil {
		t.Errorf("benchmark must be hidden below %d vendors", postgres.MinBenchmarkCohort)
	}
	if rep.Totals["profileViews"] != 2 || rep.Totals["redemptions"] != 1 || rep.Totals["claims"] != 1 {
		t.Errorf("totals = %v", rep.Totals)
	}
}

func TestFlashSaleCooldownAndReach(t *testing.T) {
	f := newAnalyticsFixture(t, "museums")
	ctx := context.Background()
	// The nomad traveller was seen in this vendor's cell today.
	if _, err := f.store.Pool.Exec(ctx, `INSERT INTO traveller_presence (user_id, day, cell_lat, cell_lng)
		VALUES ($1, (now() AT TIME ZONE 'Asia/Colombo')::date, 597, 8042) ON CONFLICT DO NOTHING`, f.travellerID); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { f.store.Pool.Exec(ctx, `DELETE FROM traveller_presence WHERE user_id LIKE 'ana_test_%'`) })
	t.Cleanup(func() { f.store.Pool.Exec(ctx, `DELETE FROM vendor_flash_sales WHERE vendor_id LIKE 'ana_test_%'`) })

	var growth struct {
		Flash struct {
			InRange, Nomads int
			LastSentMins    *int
		}
		StampCard any
	}
	getAuthJSON(t, f.srv, "/vendor/growth", f.ownerToken, &growth)
	if growth.Flash.InRange != 1 || growth.Flash.Nomads != 1 || growth.Flash.LastSentMins != nil || growth.StampCard != nil {
		t.Fatalf("growth before send = %+v", growth)
	}
	if s := postAuthJSON(t, f.srv, "/vendor/growth/flash-sale", f.ownerToken, map[string]int{"discountPct": 15}, nil); s != http.StatusOK {
		t.Fatalf("first flash sale status %d", s)
	}
	if s := postAuthJSON(t, f.srv, "/vendor/growth/flash-sale", f.ownerToken, map[string]int{"discountPct": 15}, nil); s != http.StatusTooManyRequests {
		t.Fatalf("second flash sale status %d, want 429", s)
	}
	getAuthJSON(t, f.srv, "/vendor/growth", f.ownerToken, &growth)
	if growth.Flash.LastSentMins == nil || *growth.Flash.LastSentMins != 0 {
		t.Fatalf("lastSentMins after send = %v, want 0", growth.Flash.LastSentMins)
	}
	// The cooldown is computed from the send time, so it expires.
	f.store.Pool.Exec(ctx, `UPDATE vendor_flash_sales SET sent_at = now() - interval '4 hours' WHERE vendor_id=$1`, f.vendor.ID)
	if s := postAuthJSON(t, f.srv, "/vendor/growth/flash-sale", f.ownerToken, map[string]int{"discountPct": 15}, nil); s != http.StatusOK {
		t.Fatalf("flash sale after cooldown status %d", s)
	}
}

func TestWeeklyVendorReportEmail(t *testing.T) {
	f := newAnalyticsFixture(t, "museums")
	ctx := context.Background()
	t.Cleanup(func() { f.store.Pool.Exec(ctx, `DELETE FROM vendor_report_sends WHERE vendor_id LIKE 'ana_test_%'`) })

	// Monday 09:00 Colombo; the report covers the previous Mon-Sun.
	monday := time.Date(2026, 11, 30, 9, 0, 0, 0, domain.ColomboTZ)
	lastWeek := monday.AddDate(0, 0, -3) // Friday of the reported week
	if _, err := f.store.InsertPlaceEvents(ctx, []domain.PlaceEvent{
		{PlaceID: f.placeID, Kind: domain.PlaceEventImpression, Source: "map", At: lastWeek},
		{PlaceID: f.placeID, Kind: domain.PlaceEventImpression, Source: "map", At: lastWeek},
		{PlaceID: f.placeID, Kind: domain.PlaceEventProfileView, Source: "map", At: lastWeek},
	}); err != nil {
		t.Fatal(err)
	}

	// Before 08:00 on Monday nothing goes out.
	f.api.RunVendorReports(ctx, monday.Add(-2*time.Hour))
	if n := f.mailsTo(); n != 0 {
		t.Fatalf("sent %d before 08:00", n)
	}
	f.api.RunVendorReports(ctx, monday)
	f.api.RunVendorReports(ctx, monday.Add(time.Hour)) // next tick: no repeat
	if n := f.mailsTo(); n != 1 {
		t.Fatalf("sent %d reports to the owner, want exactly 1", n)
	}
	body := f.lastBody()
	for _, wantText := range []string{"Map appearances", "Profile views", "23 Nov – 29 Nov"} {
		if !strings.Contains(body, wantText) {
			t.Errorf("email missing %q", wantText)
		}
	}

	// Opting out stops next week's report.
	if _, err := f.store.Pool.Exec(ctx, `UPDATE users SET notify_weekly_report=false WHERE id=$1`, anaPrefix+"owner"); err != nil {
		t.Fatal(err)
	}
	f.api.RunVendorReports(ctx, monday.AddDate(0, 0, 7))
	if n := f.mailsTo(); n != 1 {
		t.Fatalf("opted-out owner got a report (%d total)", n)
	}
}

// mailsTo counts weekly reports queued for the owner (the email log; the
// worker that sends them isn't running in this test).
func (f *analyticsFixture) mailsTo() int {
	var n int
	if err := f.store.Pool.QueryRow(context.Background(), `SELECT count(*) FROM email_messages
		WHERE to_address = $1 AND email_key = 'vendor.weekly_report'`, "owner@"+anaPrefix+"dev").Scan(&n); err != nil {
		panic(err)
	}
	return n
}

func (f *analyticsFixture) lastBody() string {
	var body string
	_ = f.store.Pool.QueryRow(context.Background(), `SELECT html FROM email_messages
		WHERE to_address = $1 AND email_key = 'vendor.weekly_report' ORDER BY created_at DESC LIMIT 1`,
		"owner@"+anaPrefix+"dev").Scan(&body)
	return body
}

func TestCategoryBenchmarkNeedsFiveVendors(t *testing.T) {
	f := newAnalyticsFixture(t, "libraries")
	ctx := context.Background()
	now := time.Now()
	// Four more approved libraries with 0, 2, 4 and 6 profile views this week.
	for i := 1; i <= 4; i++ {
		id := anaPrefix + "lib" + string(rune('0'+i))
		pid := anaPrefix + "libplc" + string(rune('0'+i))
		must(t, f.store.UpsertVendor(ctx, domain.Vendor{ID: id, Name: id, Category: "libraries", Status: domain.VendorApproved,
			Tier: "starter", Flags: []string{}, SubmittedAt: now}))
		must(t, f.store.UpsertPlace(ctx, domain.Place{ID: pid, Name: id, VendorID: &id, Data: []byte(`{}`)}))
		var evs []domain.PlaceEvent
		for j := 0; j < (i-1)*2; j++ {
			evs = append(evs, domain.PlaceEvent{PlaceID: pid, Kind: domain.PlaceEventProfileView, Source: "map", At: now})
		}
		if _, err := f.store.InsertPlaceEvents(ctx, evs); err != nil {
			t.Fatal(err)
		}
	}
	// The fixture vendor gets 10 views; cohort = 0,2,4,6,10 -> median 4.
	var evs []domain.PlaceEvent
	for j := 0; j < 10; j++ {
		evs = append(evs, domain.PlaceEvent{PlaceID: f.placeID, Kind: domain.PlaceEventProfileView, Source: "map", At: now})
	}
	if _, err := f.store.InsertPlaceEvents(ctx, evs); err != nil {
		t.Fatal(err)
	}
	var rep struct {
		Trend []struct {
			You int
			Cat *float64
		}
		BenchmarkAvailable bool
	}
	getAuthJSON(t, f.srv, "/vendor/reports", f.ownerToken, &rep)
	if !rep.BenchmarkAvailable {
		t.Fatal("benchmark should be available with 5 approved vendors")
	}
	last := rep.Trend[len(rep.Trend)-1]
	if last.You != 10 || last.Cat == nil || *last.Cat != 4 {
		t.Fatalf("last week you=%d cat=%v, want 10 and median 4", last.You, last.Cat)
	}
}
