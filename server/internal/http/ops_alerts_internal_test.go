package httpapi

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/spotto/server/internal/auth"
	"github.com/spotto/server/internal/config"
	"github.com/spotto/server/internal/domain"
	"github.com/spotto/server/internal/store/postgres"
)

func envMap(m map[string]string) func(string) string {
	return func(k string) string { return m[k] }
}

func TestOpsAlertConfigFromEnv(t *testing.T) {
	c := opsAlertConfigFromEnv(envMap(nil))
	if c.repeat != 6*time.Hour || c.webhookCount != 5 || c.webhookWindow != time.Hour || c.phoneCount != 5 ||
		c.fxWarn != 24*time.Hour || c.jobLookback != time.Hour || c.payoutLookback != 24*time.Hour {
		t.Fatalf("defaults = %+v", c)
	}
	if c.telegramConfigured() || len(c.emails) != 0 {
		t.Fatalf("nothing set but %+v", c)
	}
	c = opsAlertConfigFromEnv(envMap(map[string]string{
		"OPS_ALERT_EMAILS":             " Ops@Example.com, ops@example.com ,not-an-address, b@example.com",
		"OPS_ALERT_TELEGRAM_BOT_TOKEN": "123:abc",
		"OPS_ALERT_TELEGRAM_CHAT_ID":   "-100200",
		"OPS_ALERT_REPEAT":             "1m", // below the 15m floor: ignored
		"OPS_ALERT_WEBHOOK_REJECTIONS": "12",
		"OPS_ALERT_PHONE_FAILURES":     "0", // below 1: ignored
		"OPS_ALERT_FX_WARN":            "36h",
	}))
	if strings.Join(c.emails, ",") != "ops@example.com,b@example.com" {
		t.Errorf("emails = %v", c.emails)
	}
	if !c.telegramConfigured() || c.repeat != 6*time.Hour || c.webhookCount != 12 || c.phoneCount != 5 || c.fxWarn != 36*time.Hour {
		t.Errorf("parsed = %+v", c)
	}
}

func TestJobFailuresFinding(t *testing.T) {
	now := time.Now()
	problems := []JobProblemReport{
		{problemTaskFailing, "holiday_check failed 3 times in a row: boom"},
		{problemQueueBacklog, "queue default: 40 jobs due, the oldest waiting 12m"},
		{problemReelCookiesDead, "Instagram reel cookies: dead"}, // own alert
	}
	jobs := []postgres.JobProblem{
		{ID: 7, Kind: "email_message", State: "discarded", Attempt: 25, At: now.Add(-10 * time.Minute), LastError: "smtp down"},
		{ID: 8, Kind: "transcript", State: "cancelled", At: now.Add(-5 * time.Minute)},        // hopeless by design
		{ID: 9, Kind: "message", State: "retryable", At: now.Add(-5 * time.Minute)},           // still trying
		{ID: 10, Kind: "user_push", State: "discarded", At: now.Add(-3 * time.Hour)},          // too old
		{ID: 11, Kind: "scheduled", Task: "payouts", State: "discarded", Attempt: 5, At: now}, // counts
	}
	f := jobFailuresFinding(problems, jobs, now, time.Hour)
	want := []string{"scheduled_task_failing:holiday_check", "queue_backlog:default", "job:7", "job:11"}
	if !f.Active || strings.Join(f.Items, ",") != strings.Join(want, ",") {
		t.Fatalf("items = %v, want %v", f.Items, want)
	}
	if len(f.Lines) != 4 || !strings.Contains(f.Lines[2], "email_message gave up after 25 tries: smtp down") ||
		!strings.Contains(f.Lines[3], "scheduled · payouts") {
		t.Fatalf("lines = %q", f.Lines)
	}
	if f := jobFailuresFinding(nil, nil, now, time.Hour); f.Active {
		t.Fatal("nothing wrong but active")
	}
}

func TestCapLines(t *testing.T) {
	var lines []string
	for i := 0; i < 14; i++ {
		lines = append(lines, "x")
	}
	got := capLines(lines)
	if len(got) != opsAlertMaxLines+1 || got[opsAlertMaxLines] != "…and 4 more." {
		t.Fatalf("got %d lines, last %q", len(got), got[len(got)-1])
	}
}

func TestCountFindings(t *testing.T) {
	cfg := opsAlertConfigFromEnv(envMap(nil))
	quiet := postgres.OpsAlertReadings{WebhookRejections: 4, SMSFailed: 2, WhatsAppFailed: 2}
	if webhookSpikeFinding(quiet, cfg).Active || phoneFailuresFinding(quiet, cfg).Active || outboxFinding(quiet).Active {
		t.Fatal("below thresholds but active")
	}
	at := time.Date(2026, 12, 24, 10, 0, 0, 0, time.UTC)
	loud := postgres.OpsAlertReadings{WebhookRejections: 5, SMSFailed: 3, WhatsAppFailed: 2, OutboxFailed: 2, OutboxLatest: at}
	if f := webhookSpikeFinding(loud, cfg); !f.Active || !strings.Contains(f.Lines[0], "5 payment webhooks were refused in the last 1h") {
		t.Errorf("webhook = %+v", f)
	}
	if f := phoneFailuresFinding(loud, cfg); !f.Active || !strings.Contains(f.Lines[0], "3 SMS and 2 WhatsApp sends failed") {
		t.Errorf("phone = %+v", f)
	}
	f := outboxFinding(loud)
	if !f.Active || f.Items[0] != "outbox:1798106400" || !strings.Contains(f.Lines[0], "2 outbox events gave up") {
		t.Errorf("outbox = %+v", f)
	}
}

func TestPayoutRunFinding(t *testing.T) {
	now := time.Now()
	ago := func(d time.Duration) *time.Time { t := now.Add(-d); return &t }
	slot := now.Add(-48 * time.Hour)
	runs := []postgres.PayoutRun{
		{ID: "pr1", Trigger: postgres.PayoutTriggerScheduled, PeriodStart: &slot, Status: postgres.PayoutRunSucceeded, FinishedAt: ago(time.Hour), DraftedCount: 3, DraftedTotalMinor: 1_500_000, NoAccountCount: 1},
		{ID: "pr2", Trigger: postgres.PayoutTriggerCatchUp, PeriodStart: &slot, Status: postgres.PayoutRunFailed, Attempt: 2, FinishedAt: ago(2 * time.Hour), Error: "db gone"},
		{ID: "pr3", Trigger: postgres.PayoutTriggerManual, Status: postgres.PayoutRunFailed, FinishedAt: ago(time.Hour)},         // admin saw it
		{ID: "pr4", Trigger: postgres.PayoutTriggerScheduled, Status: postgres.PayoutRunSucceeded, FinishedAt: ago(time.Hour)},   // nothing to do
		{ID: "pr5", Trigger: postgres.PayoutTriggerScheduled, Status: postgres.PayoutRunFailed, FinishedAt: ago(48 * time.Hour)}, // too old
		{ID: "pr6", Trigger: postgres.PayoutTriggerScheduled, Status: postgres.PayoutRunRunning},                                 // not finished
	}
	f := payoutRunFinding(runs, now, 24*time.Hour)
	if !f.Active || strings.Join(f.Items, ",") != "payout:pr1:succeeded,payout:pr2:failed" || f.Title != "Payout run failed" {
		t.Fatalf("finding = %+v", f)
	}
	if !strings.Contains(f.Lines[0], "drafted 3 payout(s)") || !strings.Contains(f.Lines[0], "1 vendor(s) are waiting on bank details") ||
		!strings.Contains(f.Lines[1], "failed (attempt 2): db gone") {
		t.Fatalf("lines = %q", f.Lines)
	}
}

func TestFxStaleFinding(t *testing.T) {
	now := time.Now()
	rates := []domain.FxRate{
		{Currency: "USD", LKRPerUnitMicros: 300_000_000, SetAt: now.Add(-domain.FxRateMaxAge + 12*time.Hour)}, // 12h left
		{Currency: "EUR", LKRPerUnitMicros: 320_000_000, SetAt: now.Add(-24 * time.Hour)},                     // fresh
		{Currency: "GBP", LKRPerUnitMicros: 380_000_000, SetAt: now.Add(-domain.FxRateMaxAge - time.Hour)},    // stale
	}
	f := fxStaleFinding([]string{"AUD", "EUR", "GBP", "USD"}, rates, now, 24*time.Hour)
	if !f.Active || len(f.Items) != 3 || f.Items[0] != "fx:AUD:none" {
		t.Fatalf("items = %v", f.Items)
	}
	text := strings.Join(f.Lines, "\n")
	for _, want := range []string{"No AUD rate is set", "GBP rate went stale", "USD rate goes stale", "Set the rate in Finance."} {
		if !strings.Contains(text, want) {
			t.Errorf("missing %q in %q", want, text)
		}
	}
	if strings.Contains(text, "EUR") {
		t.Errorf("fresh EUR reported: %q", text)
	}
	if f := fxStaleFinding([]string{"EUR"}, rates, now, 24*time.Hour); f.Active {
		t.Fatal("fresh rate active")
	}
}

func TestReelCookiesFinding(t *testing.T) {
	if reelCookiesFinding(nil).Active || reelCookiesFinding(&postgres.ReelCookieHealth{State: "ok"}).Active {
		t.Fatal("ok cookies active")
	}
	since := time.Unix(1798000000, 0)
	f := reelCookiesFinding(&postgres.ReelCookieHealth{State: "expiring", Detail: "expires in 2 days", StateSince: since})
	if !f.Active || f.Items[0] != "reel:expiring:1798000000" || f.Lines[0] != "expires in 2 days" || !strings.Contains(f.Title, "about to expire") {
		t.Fatalf("finding = %+v", f)
	}
}

func TestOpsAlertShouldSend(t *testing.T) {
	now := time.Now()
	sent := now.Add(-time.Hour)
	repeat := 6 * time.Hour
	active := opsFinding{Active: true, Items: []string{"a", "b"}}
	prev := postgres.OpsAlertState{Active: true, Items: []string{"b", "a"}, LastSentAt: &sent}
	cases := []struct {
		name    string
		prev    postgres.OpsAlertState
		f       opsFinding
		repeats bool
		now     time.Time
		want    bool
	}{
		{"nothing wrong", postgres.OpsAlertState{}, opsFinding{}, true, now, false},
		{"starts", postgres.OpsAlertState{}, active, false, now, true},
		{"same items, too soon", prev, active, true, now, false},
		{"same items, repeat due", prev, active, true, sent.Add(repeat), true},
		{"same items, event never repeats", prev, active, false, sent.Add(48 * time.Hour), false},
		{"new item", prev, opsFinding{Active: true, Items: []string{"a", "c"}}, false, now, true},
		{"fewer items", prev, opsFinding{Active: true, Items: []string{"a"}}, false, now, false},
		{"active but never sent", postgres.OpsAlertState{Active: true, Items: []string{"a", "b"}}, active, false, now, true},
	}
	for _, c := range cases {
		if got := opsAlertShouldSend(c.prev, c.f, c.repeats, c.now, repeat); got != c.want {
			t.Errorf("%s: got %v, want %v", c.name, got, c.want)
		}
	}
}

func TestSendTelegram(t *testing.T) {
	var got map[string]any
	var path string
	fake := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path = r.URL.Path
		_ = json.NewDecoder(r.Body).Decode(&got)
		if got["chat_id"] == "bad" {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"ok":false,"description":"Bad Request: chat not found"}`))
			return
		}
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	defer fake.Close()
	old := opsTelegramAPI
	opsTelegramAPI = fake.URL
	t.Cleanup(func() { opsTelegramAPI = old })

	if err := sendTelegram(context.Background(), fake.Client(), "123:secret", "-100", "hello"); err != nil {
		t.Fatal(err)
	}
	if path != "/bot123:secret/sendMessage" || got["text"] != "hello" || got["chat_id"] != "-100" {
		t.Fatalf("path %q body %v", path, got)
	}
	err := sendTelegram(context.Background(), fake.Client(), "123:secret", "bad", "hello")
	if err == nil || !strings.Contains(err.Error(), "HTTP 400: Bad Request: chat not found") {
		t.Fatalf("err = %v", err)
	}
	// A transport error names the URL; the token must not leak into logs.
	opsTelegramAPI = "http://127.0.0.1:1"
	err = sendTelegram(context.Background(), fake.Client(), "123:secret", "-100", "hello")
	if err == nil || strings.Contains(err.Error(), "secret") {
		t.Fatalf("err = %v", err)
	}
}

func TestOpsAlertText(t *testing.T) {
	srv := New(nil, auth.NewTokens("test-secret-"+t.Name()), config.Config{AdminAppURL: "https://admin.example/"})
	at := time.Date(2026, 12, 24, 4, 30, 0, 0, time.UTC)
	text := srv.opsAlertText(opsAlertMessage{Title: "Payout run failed", Lines: []string{"one", "two"}, Href: "/payouts", At: at})
	for _, want := range []string{"alert] Payout run failed\n", "• one\n• two\n", "https://admin.example/payouts\n", "24 Dec 2026 10:00 Sri Lanka time"} {
		if !strings.Contains(text, want) {
			t.Errorf("missing %q in %q", want, text)
		}
	}
	long := srv.opsAlertText(opsAlertMessage{Title: "x", Lines: []string{strings.Repeat("y", 5000)}, At: at})
	if n := len([]rune(long)); n != telegramMaxText {
		t.Errorf("long text is %d runes", n)
	}
}

func TestOpsAlertsTaskScheduled(t *testing.T) {
	srv := New(nil, auth.NewTokens("test-secret-"+t.Name()), config.Config{})
	for _, task := range srv.scheduledTasks() {
		if task.name == opsAlertsTask {
			if task.every != opsAlertsInterval {
				t.Fatalf("ops_alerts every %s", task.every)
			}
			return
		}
	}
	t.Fatal("ops_alerts task missing")
}
