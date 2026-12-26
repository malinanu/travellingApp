package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"math"
	"net/http"
	"net/http/httptest"
	"sort"
	"sync"
	"testing"
	"time"

	"firebase.google.com/go/v4/messaging"
	"github.com/golang-jwt/jwt/v5"

	"github.com/spotto/server/internal/auth"
	"github.com/spotto/server/internal/bgjobs"
	"github.com/spotto/server/internal/domain"
	"github.com/spotto/server/internal/store/postgres"
)

// countingSender accepts every token and records each call's batch size.
type countingSender struct {
	mu       sync.Mutex
	batches  []int
	inFlight int
	maxConc  int
}

func (c *countingSender) SendEachForMulticast(_ context.Context, m *messaging.MulticastMessage) (*messaging.BatchResponse, error) {
	c.mu.Lock()
	c.inFlight++
	c.maxConc = max(c.maxConc, c.inFlight)
	c.batches = append(c.batches, len(m.Tokens))
	c.mu.Unlock()
	time.Sleep(10 * time.Millisecond)
	c.mu.Lock()
	c.inFlight--
	c.mu.Unlock()
	resp := &messaging.BatchResponse{SuccessCount: len(m.Tokens)}
	for range m.Tokens {
		resp.Responses = append(resp.Responses, &messaging.SendResponse{Success: true})
	}
	return resp, nil
}

func TestSendToDevicesBatches(t *testing.T) {
	t.Setenv("PUSH_BATCH_SIZE", "3")
	t.Setenv("PUSH_BATCH_CONCURRENCY", "2")
	s := &Server{}
	devices := make([]domain.PushDevice, 10)
	for i := range devices {
		devices[i] = domain.PushDevice{ID: "d", UserID: "u", Token: "tok"}
	}
	fake := &countingSender{}
	res := s.sendToDevices(context.Background(), fake, devices, PushMessage{Title: "t", Body: "b"}, pushLogMeta{Kind: "flash_sale"})
	if res.Sent != 10 || res.Failed != 0 {
		t.Fatalf("result = %+v, want 10 sent", res)
	}
	sort.Ints(fake.batches)
	if len(fake.batches) != 4 || fake.batches[0] != 1 || fake.batches[3] != 3 {
		t.Fatalf("batches = %v, want 3+3+3+1", fake.batches)
	}
	if fake.maxConc > 2 {
		t.Fatalf("%d batches in flight at once, want at most 2", fake.maxConc)
	}
}

func TestPushSettingsDefaultsAndCategories(t *testing.T) {
	d := domain.DefaultPushSettings()
	if !d.Bookings || !d.FlashSales || !d.Inspiration || !d.News {
		t.Fatalf("defaults = %+v, want all on", d)
	}
	off := domain.PushSettings{}
	for _, c := range []string{domain.PushCategoryBookings, domain.PushCategoryFlashSales, domain.PushCategoryInspiration, domain.PushCategoryNews} {
		if off.Allows(c) {
			t.Errorf("%s allowed with every switch off", c)
		}
	}
	if !off.Allows("") || !off.Allows("claim") {
		t.Error("non-traveller pushes must not be gated by traveller switches")
	}
}

func TestEnvIntInRange(t *testing.T) {
	t.Setenv("PUSH_BATCH_SIZE", "900")
	if got := pushBatchSizeSetting(); got != 500 {
		t.Errorf("out-of-range batch size gave %d, want the default 500", got)
	}
	t.Setenv("PUSH_LOG_RETENTION_DAYS", "7")
	if got := pushLogRetention(); got != 7*24*time.Hour {
		t.Errorf("retention = %v, want 7 days", got)
	}
}

type pushLogRow struct {
	DeviceID, Status, Code, Vendor, Kind string
}

func pushLogFor(t *testing.T, store *postgres.Store, userID string) []pushLogRow {
	t.Helper()
	rows, err := store.Pool.Query(context.Background(), `
		SELECT device_id, status, error_code, COALESCE(vendor_id, ''), kind
		FROM push_delivery_log WHERE user_id = $1 ORDER BY device_id`, userID)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var out []pushLogRow
	for rows.Next() {
		var r pushLogRow
		if err := rows.Scan(&r.DeviceID, &r.Status, &r.Code, &r.Vendor, &r.Kind); err != nil {
			t.Fatal(err)
		}
		out = append(out, r)
	}
	return out
}

func TestPushDeliveryLogRecordsEachDevice(t *testing.T) {
	store := connectTestStore(t)
	s, _ := newFakeFCMServer(t, store)
	ctx := context.Background()
	sfx := newID("")
	user := pushTestUser(t, store, "ok-"+sfx, "dead-"+sfx, "down-"+sfx)
	devices, err := store.UserPushDevices(ctx, user)
	if err != nil || len(devices) != 3 {
		t.Fatalf("devices = %v, %v", devices, err)
	}
	byToken := map[string]string{}
	for _, d := range devices {
		byToken[d.Token] = d.ID
	}

	if err := s.sendUserPush(ctx, user, "", PushMessage{Title: "Hi", Body: "x", Data: map[string]string{"type": "claim"}}); err != nil {
		t.Fatalf("send: %v", err)
	}
	got := map[string]pushLogRow{}
	for _, r := range pushLogFor(t, store, user) {
		got[r.DeviceID] = r
	}
	want := map[string][2]string{
		byToken["ok-"+sfx]:   {domain.PushLogSent, ""},
		byToken["dead-"+sfx]: {domain.PushLogPruned, "UNREGISTERED"},
		byToken["down-"+sfx]: {domain.PushLogFailed, "INTERNAL"},
	}
	if len(got) != 3 {
		t.Fatalf("log rows = %+v, want one per device", got)
	}
	for dev, w := range want {
		r := got[dev]
		if r.Status != w[0] || r.Code != w[1] || r.Kind != "claim" {
			t.Errorf("device %s: %+v, want %v kind claim", dev, r, w)
		}
	}

	// Rows past the retention window go; recent ones stay.
	store.Pool.Exec(ctx, `UPDATE push_delivery_log SET created_at = now() - interval '40 days' WHERE device_id = $1`, byToken["ok-"+sfx])
	if _, err := store.PrunePushDeliveryLog(ctx, time.Now().Add(-30*24*time.Hour), 1); err != nil {
		t.Fatal(err)
	}
	if left := pushLogFor(t, store, user); len(left) != 2 {
		t.Fatalf("after retention: %+v, want the 2 recent rows", left)
	}
}

func TestTravellerPushSettingsAPIAndGate(t *testing.T) {
	store := connectTestStore(t)
	s, fake := newFakeFCMServer(t, store)
	ctx := context.Background()
	sfx := newID("")
	user := pushTestUser(t, store, "ok-set"+sfx)

	call := func(method, body string) domain.PushSettings {
		t.Helper()
		req := httptest.NewRequest(method, "/me/push-settings", bytes.NewBufferString(body))
		req.Header.Set("Content-Type", "application/json")
		req = req.WithContext(auth.WithClaims(req.Context(), &auth.Claims{RegisteredClaims: jwt.RegisteredClaims{Subject: user}}))
		rec := httptest.NewRecorder()
		if method == http.MethodGet {
			s.handleGetPushSettings(rec, req)
		} else {
			s.handlePutPushSettings(rec, req)
		}
		if rec.Code != http.StatusOK {
			t.Fatalf("%s: %d %s", method, rec.Code, rec.Body)
		}
		var p domain.PushSettings
		if err := json.Unmarshal(rec.Body.Bytes(), &p); err != nil {
			t.Fatal(err)
		}
		return p
	}
	if got := call(http.MethodGet, ""); got != domain.DefaultPushSettings() {
		t.Fatalf("new account settings = %+v, want defaults", got)
	}
	got := call(http.MethodPut, `{"inspirationReady": false, "news": true}`)
	want := domain.PushSettings{Bookings: true, FlashSales: true, Inspiration: false, News: true}
	if got != want || call(http.MethodGet, "") != want {
		t.Fatalf("after PUT = %+v, want only the sent switches changed: %+v", got, want)
	}

	if err := s.SendTravellerPush(ctx, user, domain.PushCategoryInspiration, "Ready", "x", map[string]string{"type": "inspiration_ready"}); err != nil {
		t.Fatal(err)
	}
	if len(fake.delivered) != 0 {
		t.Fatalf("inspiration push sent with the switch off: %v", fake.delivered)
	}
	if err := s.SendTravellerPush(ctx, user, domain.PushCategoryBookings, "Booked", "x", nil); err != nil {
		t.Fatal(err)
	}
	if len(fake.delivered) != 1 {
		t.Fatalf("booking push not sent with the switch on: %v", fake.delivered)
	}
}

func TestFlashSalePushReachesNearbyTravellersWithSwitchOn(t *testing.T) {
	store := connectTestStore(t)
	s, fake := newFakeFCMServer(t, store)
	ctx := context.Background()
	sfx := newID("")
	t.Setenv("PUSH_BATCH_SIZE", "2")

	on := pushTestUser(t, store, "ok-on1"+sfx, "ok-on2"+sfx, "ok-on3"+sfx)
	off := pushTestUser(t, store, "ok-off"+sfx)
	must(t, store.SetUserPushSettings(ctx, off, domain.PushSettings{Bookings: true}))
	far := pushTestUser(t, store, "ok-far"+sfx)

	lat, lng := 7.2345, 80.6543
	day := colomboToday(time.Now())
	for _, p := range []struct {
		user     string
		lat, lng float64
	}{{on, lat, lng}, {off, lat, lng}, {far, lat + 1, lng}} {
		if _, err := store.Pool.Exec(ctx, `INSERT INTO traveller_presence (user_id, day, cell_lat, cell_lng)
			VALUES ($1, $2::date, $3, $4) ON CONFLICT DO NOTHING`,
			p.user, day.Format("2006-01-02"), int(math.Floor(p.lat*100)), int(math.Floor(p.lng*100))); err != nil {
			t.Fatal(err)
		}
	}

	reach, err := store.FlashReach(ctx, lat, lng, defaultFlashRadiusKm, day)
	must(t, err)
	if reach.Reachable < 1 || reach.Reachable > reach.InRange-1 {
		t.Errorf("reach = %+v: the traveller with flash sales off must not count as reachable", reach)
	}

	err = s.SendFlashSalePush(ctx, bgjobs.FlashSalePush{
		VendorID: "ven_" + sfx, Lat: lat, Lng: lng, RadiusKm: defaultFlashRadiusKm, Day: day.Format("2006-01-02"),
		Title: "20% off", Body: "Nearby", Data: map[string]string{"type": "flash_sale"},
	})
	must(t, err)
	delivered := map[string]bool{}
	for _, tok := range fake.delivered {
		delivered[tok] = true
	}
	for _, tok := range []string{"ok-on1", "ok-on2", "ok-on3"} {
		if !delivered[tok+sfx] {
			t.Errorf("%s not reached", tok)
		}
	}
	if delivered["ok-off"+sfx] || delivered["ok-far"+sfx] {
		t.Errorf("reached a traveller with the switch off or out of range: %v", fake.delivered)
	}
	rows := pushLogFor(t, store, on)
	if len(rows) != 3 || rows[0].Vendor != "ven_"+sfx || rows[0].Kind != "flash_sale" {
		t.Errorf("flash sale log rows = %+v", rows)
	}
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}
