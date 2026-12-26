package httpapi

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/spotto/server/internal/messaging"
	"github.com/spotto/server/internal/store/postgres"
	"github.com/spotto/server/internal/verifymsg"
)

func TestSMSHealthConfigFromEnv(t *testing.T) {
	def := smsHealthConfigFromEnv(func(string) string { return "" })
	if def.lowBalance != 1000 || def.failWindow != time.Hour || def.failRate != 0.5 || def.failMin != 5 {
		t.Fatalf("defaults: %+v", def)
	}
	env := map[string]string{"TEXTLK_LOW_BALANCE": "250", "MESSAGING_FAIL_ALERT_WINDOW": "30m",
		"MESSAGING_FAIL_ALERT_RATE": "0.8", "MESSAGING_FAIL_ALERT_MIN": "10"}
	c := smsHealthConfigFromEnv(func(k string) string { return env[k] })
	if c.lowBalance != 250 || c.failWindow != 30*time.Minute || c.failRate != 0.8 || c.failMin != 10 {
		t.Fatalf("env: %+v", c)
	}
	bad := map[string]string{"TEXTLK_LOW_BALANCE": "-1", "MESSAGING_FAIL_ALERT_WINDOW": "1s",
		"MESSAGING_FAIL_ALERT_RATE": "2", "MESSAGING_FAIL_ALERT_MIN": "0"}
	if c := smsHealthConfigFromEnv(func(k string) string { return bad[k] }); c != def {
		t.Fatalf("bad values should fall back: %+v", c)
	}
	over := 40.0
	if got := textLKLowBalance(messaging.Settings{TextLKLowBalance: &over}, def); got != 40 {
		t.Fatalf("admin override: %v", got)
	}
	if got := textLKLowBalance(messaging.Settings{}, def); got != 1000 {
		t.Fatalf("env default: %v", got)
	}
}

func TestEvaluateTextLKBalance(t *testing.T) {
	if h := evaluateTextLKBalance(false, verifymsg.Balance{}, nil, 1000); h.State != smsBalanceNotConfigured {
		t.Fatalf("unconfigured: %+v", h)
	}
	if h := evaluateTextLKBalance(true, verifymsg.Balance{}, errors.New("HTTP 401"), 1000); h.State != smsBalanceError || !strings.Contains(h.Detail, "401") {
		t.Fatalf("error: %+v", h)
	}
	if h := evaluateTextLKBalance(true, verifymsg.Balance{Text: "n/a"}, nil, 1000); h.State != smsBalanceError {
		t.Fatalf("no number: %+v", h)
	}
	h := evaluateTextLKBalance(true, verifymsg.Balance{Amount: 420, Known: true, Text: "Rs 420.00"}, nil, 1000)
	if h.State != smsBalanceLow || h.Balance == nil || *h.Balance != 420 || h.Threshold != 1000 || !strings.Contains(h.Detail, "Rs 420.00") {
		t.Fatalf("low: %+v", h)
	}
	if h := evaluateTextLKBalance(true, verifymsg.Balance{Amount: 5000, Known: true, Text: "5000"}, nil, 1000); h.State != smsBalanceOK {
		t.Fatalf("ok: %+v", h)
	}
	if h := evaluateTextLKBalance(true, verifymsg.Balance{Amount: 1, Known: true, Text: "1"}, nil, 0); h.State != smsBalanceOK {
		t.Fatalf("threshold 0 turns the alert off: %+v", h)
	}
}

func TestEvaluateSMSProblems(t *testing.T) {
	now := time.Now()
	cfg := smsHealthConfigFromEnv(func(string) string { return "" })
	codes := func(ps []JobProblemReport) map[string]int { return problemCodes(ps) }

	if got := evaluateSMSProblems(now, nil, nil, cfg); len(got) != 0 {
		t.Fatalf("nothing known: %+v", got)
	}
	low := &postgres.SMSBalanceHealth{State: smsBalanceLow, Detail: "text.lk balance is 10", StateSince: now}
	if got := codes(evaluateSMSProblems(now, low, nil, cfg)); got[problemSMSBalanceLow] != 1 {
		t.Fatalf("low balance: %v", got)
	}
	freshErr := &postgres.SMSBalanceHealth{State: smsBalanceError, StateSince: now.Add(-time.Hour)}
	if got := evaluateSMSProblems(now, freshErr, nil, cfg); len(got) != 0 {
		t.Fatalf("one bad reading isn't a problem yet: %+v", got)
	}
	oldErr := &postgres.SMSBalanceHealth{State: smsBalanceError, StateSince: now.Add(-4 * time.Hour)}
	if got := codes(evaluateSMSProblems(now, oldErr, nil, cfg)); got[problemSMSBalanceUnreadable] != 1 {
		t.Fatalf("unreadable for hours: %v", got)
	}

	stats := []postgres.MessageProviderStat{
		{Provider: verifymsg.ProviderTextLK, Channel: "sms", Total: 8, Failed: 6, LastError: "app.text.lk: Insufficient balance"},
		{Provider: verifymsg.ProviderTwilio, Channel: "sms", Total: 3, Failed: 3},     // too few sends
		{Provider: verifymsg.ProviderMeta, Channel: "whatsapp", Total: 20, Failed: 2}, // mostly fine
		{Provider: verifymsg.ProviderLog, Channel: "sms", Total: 50, Failed: 50},      // never alerts
	}
	got := evaluateSMSProblems(now, nil, stats, cfg)
	if len(got) != 1 || got[0].Code != problemSMSFailing || !strings.Contains(got[0].Detail, "text.lk: 6 of 8 SMS sends failed") ||
		!strings.Contains(got[0].Detail, "Insufficient balance") {
		t.Fatalf("failing provider: %+v", got)
	}
}

func TestScrubAndMask(t *testing.T) {
	if got := scrubCode(`app.text.lk: bad message "Your code is 123456"`, "123456"); strings.Contains(got, "123456") {
		t.Fatalf("code not scrubbed: %s", got)
	}
	if got := scrubCode("x", ""); got != "x" {
		t.Fatal(got)
	}
	if got := maskPhoneKey("761234567"); got != "•••• 4567" {
		t.Fatal(got)
	}
	if got := maskPhoneKey("12"); got != "••••" {
		t.Fatal(got)
	}
}

type fakeBalancer struct {
	configured bool
	bal        verifymsg.Balance
	err        error
}

func (f fakeBalancer) TextLKConfigured() bool { return f.configured }
func (f fakeBalancer) TextLKBalance(context.Context) (verifymsg.Balance, error) {
	return f.bal, f.err
}

// The balance check stores each reading; a low balance and a failing
// provider show up in the job-health problems.
func TestTextLKBalanceCheckAndProblems(t *testing.T) {
	store := connectTestStore(t)
	t.Cleanup(store.Close)
	ctx := context.Background()
	t.Setenv("TEXTLK_LOW_BALANCE", "500")
	clean := func() {
		bg := context.Background()
		_, _ = store.Pool.Exec(bg, `DELETE FROM sms_balance_health WHERE provider = 'textlk'`)
		_, _ = store.Pool.Exec(bg, `DELETE FROM message_sends WHERE kind = 'bg16_test'`)
	}
	clean()
	t.Cleanup(clean)
	before, err := store.MessagingSettings(ctx)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.SetMessagingSettings(context.Background(), before) })
	noOverride := before
	noOverride.TextLKLowBalance = nil
	if err := store.SetMessagingSettings(ctx, noOverride); err != nil {
		t.Fatal(err)
	}
	s := &Server{Store: store}

	h, err := s.checkTextLKBalance(ctx, fakeBalancer{configured: true, bal: verifymsg.Balance{Amount: 120, Known: true, Text: "Rs 120.00"}})
	if err != nil {
		t.Fatal(err)
	}
	if h.State != smsBalanceLow || h.Threshold != 500 || h.Balance == nil || *h.Balance != 120 || h.BalanceText != "Rs 120.00" {
		t.Fatalf("saved: %+v", h)
	}
	first := h.StateSince
	h, err = s.checkTextLKBalance(ctx, fakeBalancer{configured: true, bal: verifymsg.Balance{Amount: 110, Known: true, Text: "Rs 110.00"}})
	if err != nil || !h.StateSince.Equal(first) || *h.Balance != 110 {
		t.Fatalf("same state keeps state_since: %+v %v", h, err)
	}
	// Admin's level wins over the env.
	over := noOverride
	lvl := 100.0
	over.TextLKLowBalance = &lvl
	if err := store.SetMessagingSettings(ctx, over); err != nil {
		t.Fatal(err)
	}
	if h, _ = s.checkTextLKBalance(ctx, fakeBalancer{configured: true, bal: verifymsg.Balance{Amount: 110, Known: true, Text: "110"}}); h.State != smsBalanceOK || h.Threshold != 100 {
		t.Fatalf("admin level: %+v", h)
	}
	if err := store.SetMessagingSettings(ctx, noOverride); err != nil {
		t.Fatal(err)
	}
	if _, err := s.checkTextLKBalance(ctx, fakeBalancer{configured: true, bal: verifymsg.Balance{Amount: 10, Known: true, Text: "10"}}); err != nil {
		t.Fatal(err)
	}

	for i := 0; i < 6; i++ {
		rec := messaging.SendRecord{Kind: "bg16_test", Channel: "sms", Provider: "textlk", PhoneKey: "761234567", Status: "failed", Error: "app.text.lk: Insufficient balance"}
		if i == 0 {
			rec.Status, rec.Error = "sent", ""
		}
		if err := store.LogMessageSend(ctx, rec); err != nil {
			t.Fatal(err)
		}
	}
	got := problemCodes(s.smsJobProblems(ctx, time.Now()))
	if got[problemSMSBalanceLow] != 1 || got[problemSMSFailing] < 1 {
		t.Fatalf("problems: %v", got)
	}

	rows, err := store.RecentMessageSends(ctx, postgres.MessageSendFilter{Status: "failed", Provider: "textlk", Limit: 3})
	if err != nil || len(rows) != 3 {
		t.Fatalf("send log: %d rows, %v", len(rows), err)
	}
	for _, r := range rows {
		if r.Status != "failed" || r.Provider != "textlk" {
			t.Fatalf("filter: %+v", r)
		}
	}
	older, err := store.RecentMessageSends(ctx, postgres.MessageSendFilter{Status: "failed", Provider: "textlk", BeforeID: rows[2].ID, Limit: 50})
	if err != nil || len(older) == 0 || older[0].ID >= rows[2].ID {
		t.Fatalf("paging: %+v %v", older, err)
	}
}
