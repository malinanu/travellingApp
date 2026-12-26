package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/spotto/server/internal/auth"
	"github.com/spotto/server/internal/config"
)

func execErr(_ pgconn.CommandTag, err error) error { return err }

// opsReq sends a JSON request and decodes the answer into out (if set).
func opsReq(t *testing.T, srv *httptest.Server, method, path string, body, out any) int {
	t.Helper()
	var rd *bytes.Reader
	if body != nil {
		raw, _ := json.Marshal(body)
		rd = bytes.NewReader(raw)
	} else {
		rd = bytes.NewReader(nil)
	}
	req, err := http.NewRequest(method, srv.URL+path, rd)
	if err != nil {
		t.Fatal(err)
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	if out != nil {
		_ = json.NewDecoder(res.Body).Decode(out)
	}
	return res.StatusCode
}

// fakeTelegram records the texts it receives and fails while failing is set.
type fakeTelegram struct {
	mu      sync.Mutex
	texts   []string
	failing bool
}

func (f *fakeTelegram) handler(w http.ResponseWriter, r *http.Request) {
	var body map[string]any
	_ = json.NewDecoder(r.Body).Decode(&body)
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.failing {
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = w.Write([]byte(`{"ok":false,"description":"Internal Server Error"}`))
		return
	}
	text, _ := body["text"].(string)
	f.texts = append(f.texts, text)
	_, _ = w.Write([]byte(`{"ok":true}`))
}

func (f *fakeTelegram) count() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.texts)
}

func (f *fakeTelegram) setFailing(v bool) {
	f.mu.Lock()
	f.failing = v
	f.mu.Unlock()
}

// One alert end to end: announced when it starts, not again on the next
// pass, again once the repeat is due, retried after a failed send, held
// (not lost) with no channel on, and quiet once it clears.
func TestRunOpsAlertsWebhookSpike(t *testing.T) {
	store := connectTestStore(t)
	t.Cleanup(store.Close)
	ctx := context.Background()
	tag := "ops-alert-test-" + newID("t")
	cleanup := func() {
		store.Pool.Exec(ctx, `DELETE FROM payment_webhook_rejections WHERE endpoint = $1`, tag)
		store.Pool.Exec(ctx, `DELETE FROM ops_alert_settings`)
		store.Pool.Exec(ctx, `DELETE FROM ops_alert_state`)
	}
	cleanup()
	t.Cleanup(cleanup)

	tg := &fakeTelegram{}
	fake := httptest.NewServer(http.HandlerFunc(tg.handler))
	defer fake.Close()
	old := opsTelegramAPI
	opsTelegramAPI = fake.URL
	t.Cleanup(func() { opsTelegramAPI = old })

	// Rows other tests left count too, so the threshold sits above them.
	var base int
	if err := store.Pool.QueryRow(ctx, `SELECT count(*) FROM payment_webhook_rejections WHERE received_at > now() - interval '1 hour'`).Scan(&base); err != nil {
		t.Fatal(err)
	}
	t.Setenv("OPS_ALERT_WEBHOOK_REJECTIONS", strconv.Itoa(base+3))
	t.Setenv("OPS_ALERT_TELEGRAM_BOT_TOKEN", "123:test")
	t.Setenv("OPS_ALERT_TELEGRAM_CHAT_ID", "-100")

	srv := New(store, auth.NewTokens("test-secret-"+t.Name()), config.Config{AdminAppURL: "https://admin.example"})
	// Only this alert, and only Telegram (no email queue in this test).
	for _, d := range opsAlertDefs {
		if d.Key != opsAlertWebhookSpike {
			must(t, store.SetOpsAlertSetting(ctx, d.Key, false, "test"))
		}
	}
	must(t, store.SetOpsAlertSetting(ctx, opsChannelEmail, false, "test"))

	run := func() error { return srv.RunOpsAlerts(ctx, time.Now()) }

	if err := run(); err != nil {
		t.Fatalf("quiet pass: %v", err)
	}
	if tg.count() != 0 {
		t.Fatalf("quiet pass sent %d", tg.count())
	}

	for i := 0; i < 3; i++ {
		must(t, execErr(store.Pool.Exec(ctx, `INSERT INTO payment_webhook_rejections (endpoint, reason) VALUES ($1, 'bad_signature')`, tag)))
	}
	if err := run(); err != nil {
		t.Fatalf("spike pass: %v", err)
	}
	if tg.count() != 1 || !strings.Contains(tg.texts[0], "Payment webhooks are being rejected") || !strings.Contains(tg.texts[0], "https://admin.example/finance") {
		t.Fatalf("spike pass sent %q", tg.texts)
	}
	if err := run(); err != nil {
		t.Fatal(err)
	}
	if tg.count() != 1 {
		t.Fatalf("same spike sent again: %d", tg.count())
	}

	// Repeat due: pretend the last send was 7 hours ago.
	must(t, execErr(store.Pool.Exec(ctx, `UPDATE ops_alert_state SET last_sent_at = now() - interval '7 hours' WHERE alert_key = $1`, opsAlertWebhookSpike)))
	tg.setFailing(true)
	if err := run(); err == nil {
		t.Fatal("failed send returned no error")
	}
	states, err := store.OpsAlertStates(ctx)
	must(t, err)
	st := states[opsAlertWebhookSpike]
	if st.LastError == "" || st.LastSentAt == nil || time.Since(*st.LastSentAt) < 6*time.Hour {
		t.Fatalf("after failed send: %+v", st)
	}
	tg.setFailing(false)
	if err := run(); err != nil {
		t.Fatal(err)
	}
	if tg.count() != 2 {
		t.Fatalf("repeat not sent after recovery: %d", tg.count())
	}
	states, _ = store.OpsAlertStates(ctx)
	if st := states[opsAlertWebhookSpike]; st.LastError != "" || !st.Active || st.Since == nil {
		t.Fatalf("after repeat: %+v", st)
	}

	// No channel on: nothing sent, no error, the problem is remembered.
	must(t, store.SetOpsAlertSetting(ctx, opsChannelTelegram, false, "test"))
	must(t, execErr(store.Pool.Exec(ctx, `UPDATE ops_alert_state SET last_sent_at = now() - interval '7 hours' WHERE alert_key = $1`, opsAlertWebhookSpike)))
	if err := run(); err != nil {
		t.Fatalf("no channel: %v", err)
	}
	states, _ = store.OpsAlertStates(ctx)
	if st := states[opsAlertWebhookSpike]; !strings.Contains(st.LastError, "no alert channel") || !st.Active {
		t.Fatalf("no channel state: %+v", st)
	}
	must(t, store.SetOpsAlertSetting(ctx, opsChannelTelegram, true, "test"))

	// Cleared: inactive, nothing sent.
	must(t, execErr(store.Pool.Exec(ctx, `DELETE FROM payment_webhook_rejections WHERE endpoint = $1`, tag)))
	n := tg.count()
	if err := run(); err != nil {
		t.Fatal(err)
	}
	states, _ = store.OpsAlertStates(ctx)
	if st := states[opsAlertWebhookSpike]; st.Active || tg.count() != n {
		t.Fatalf("cleared: state %+v, sent %d more", st, tg.count()-n)
	}
}

// The admin endpoints list alerts and channels, switch one off, refuse an
// unknown key, and send a test alert.
func TestAdminOpsAlertEndpoints(t *testing.T) {
	store := connectTestStore(t)
	t.Cleanup(store.Close)
	ctx := context.Background()
	cleanup := func() {
		store.Pool.Exec(ctx, `DELETE FROM ops_alert_settings`)
		store.Pool.Exec(ctx, `DELETE FROM ops_alert_state`)
	}
	cleanup()
	t.Cleanup(cleanup)

	tg := &fakeTelegram{}
	fake := httptest.NewServer(http.HandlerFunc(tg.handler))
	defer fake.Close()
	old := opsTelegramAPI
	opsTelegramAPI = fake.URL
	t.Cleanup(func() { opsTelegramAPI = old })
	t.Setenv("OPS_ALERT_TELEGRAM_BOT_TOKEN", "123:test")
	t.Setenv("OPS_ALERT_TELEGRAM_CHAT_ID", "-100")
	t.Setenv("OPS_ALERT_EMAILS", "")

	srv := New(store, auth.NewTokens("test-secret-"+t.Name()), config.Config{})
	r := chi.NewRouter()
	r.Get("/a", srv.handleAdminOpsAlerts)
	r.Put("/a/{key}", srv.handleAdminSetOpsAlert)
	r.Post("/a/test", srv.handleAdminTestOpsAlert)
	h := httptest.NewServer(r)
	defer h.Close()

	type view struct {
		Alerts   []opsAlertView   `json:"alerts"`
		Channels []opsChannelView `json:"channels"`
	}
	get := func() view {
		var v view
		if code := opsReq(t, h, http.MethodGet, "/a", nil, &v); code != http.StatusOK {
			t.Fatalf("GET: %d", code)
		}
		return v
	}
	v := get()
	if len(v.Alerts) != len(opsAlertDefs) || len(v.Channels) != 2 {
		t.Fatalf("view = %+v", v)
	}
	for _, a := range v.Alerts {
		if !a.Enabled {
			t.Errorf("%s off by default", a.Key)
		}
	}
	if !v.Channels[1].Configured || v.Channels[1].Key != opsChannelTelegram {
		t.Errorf("telegram channel = %+v", v.Channels[1])
	}

	var after view
	if code := opsReq(t, h, http.MethodPut, "/a/"+opsAlertFxStale, map[string]any{"enabled": false}, &after); code != http.StatusOK {
		t.Fatalf("PUT: %d", code)
	}
	for _, a := range after.Alerts {
		if a.Enabled == (a.Key == opsAlertFxStale) {
			t.Errorf("%s enabled=%v after switching fx_stale off", a.Key, a.Enabled)
		}
	}
	if code := opsReq(t, h, http.MethodPut, "/a/nope", map[string]any{"enabled": false}, nil); code != http.StatusNotFound {
		t.Errorf("unknown key: %d", code)
	}
	if code := opsReq(t, h, http.MethodPut, "/a/"+opsAlertFxStale, map[string]any{}, nil); code != http.StatusBadRequest {
		t.Errorf("missing enabled: %d", code)
	}

	// Test alert: email is off so only Telegram is tried.
	must(t, store.SetOpsAlertSetting(ctx, opsChannelEmail, false, "test"))
	var res struct {
		OK      bool               `json:"ok"`
		Results []opsChannelResult `json:"results"`
	}
	if code := opsReq(t, h, http.MethodPost, "/a/test", map[string]any{}, &res); code != http.StatusOK {
		t.Fatalf("test: %d", code)
	}
	if !res.OK || len(res.Results) != 1 || res.Results[0].Channel != opsChannelTelegram || tg.count() != 1 || !strings.Contains(tg.texts[0], "Test alert") {
		t.Fatalf("test result %+v, telegram got %q", res, tg.texts)
	}
}

// Every check reads its data without error on a real database.
func TestRunOpsAlertsAllChecksRead(t *testing.T) {
	store := connectTestStore(t)
	t.Cleanup(store.Close)
	ctx := context.Background()
	cleanup := func() {
		store.Pool.Exec(ctx, `DELETE FROM ops_alert_settings`)
		store.Pool.Exec(ctx, `DELETE FROM ops_alert_state`)
	}
	cleanup()
	t.Cleanup(cleanup)
	srv := New(store, auth.NewTokens("test-secret-"+t.Name()), config.Config{})
	must(t, store.SetOpsAlertSetting(ctx, opsChannelEmail, false, "test"))
	must(t, store.SetOpsAlertSetting(ctx, opsChannelTelegram, false, "test"))
	on := func(string) bool { return true }
	findings, err := srv.opsAlertFindings(ctx, opsAlertConfigFromEnv(func(string) string { return "" }), on, time.Now())
	if err != nil {
		t.Fatalf("findings: %v", err)
	}
	for _, d := range opsAlertDefs {
		if _, ok := findings[d.Key]; !ok {
			t.Errorf("%s not checked", d.Key)
		}
	}
	if err := srv.RunOpsAlerts(ctx, time.Now()); err != nil {
		t.Fatalf("pass: %v", err)
	}
}
