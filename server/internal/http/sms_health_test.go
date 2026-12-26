package httpapi_test

import (
	"context"
	"fmt"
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
	"github.com/spotto/server/internal/messaging"
	"github.com/spotto/server/internal/verifymsg"
)

// echoSender fails like a provider that repeats the message text (and so
// the code) in its error.
type echoSender struct {
	mu      sync.Mutex
	channel string
	code    string
}

func (f *echoSender) Send(_ context.Context, channel, _, code string, _ verifymsg.Options) (verifymsg.Result, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.channel, f.code = channel, code
	return verifymsg.Result{Provider: verifymsg.ProviderTextLK}, fmt.Errorf("app.text.lk: rejected message \"Your code is %s\"", code)
}

func (f *echoSender) Available(string, string, verifymsg.Options) bool { return true }

// A failed code send is logged with its provider and error but never the
// code; admins see it in the send log and the provider stats; a code
// request with no channel goes by the admin's default channel.
func TestSMSCodeLogAndDefaultChannel(t *testing.T) {
	store := mustConnect(t)
	ctx := context.Background()
	suffix := fmt.Sprint(time.Now().UnixNano())
	pw, _ := auth.HashPassword("testpass123")
	superEmail := "super-" + suffix + "@bg16test.dev"
	adminEmail := "admin-" + suffix + "@bg16test.dev"
	must(t, store.CreateUser(ctx, domain.User{ID: "usr_bg16_super_" + suffix, Email: superEmail, PasswordHash: pw, Role: domain.RoleAdmin, CreatedAt: time.Now()}))
	must(t, store.CreateUser(ctx, domain.User{ID: "usr_bg16_admin_" + suffix, Email: adminEmail, PasswordHash: pw, Role: domain.RoleAdmin, CreatedAt: time.Now()}))
	before, err := store.MessagingSettings(ctx)
	must(t, err)
	t.Cleanup(func() {
		bg := context.Background()
		_ = store.SetMessagingSettings(bg, before)
		_, _ = store.Pool.Exec(bg, `DELETE FROM users WHERE id LIKE 'usr_bg16_%'`)
	})

	cfg := config.Config{CORSOrigins: []string{"http://localhost:3000"}, TOTPEncryptionKey: make([]byte, 32),
		SuperAdminEmails: []string{superEmail}}
	api := httpapi.New(store, auth.NewTokens("test-secret-test-secret-test-secret-1234"), cfg)
	sender := &echoSender{}
	api.Verify = sender
	srv := httptest.NewServer(api.Router(cfg))
	t.Cleanup(srv.Close)
	e := phoneTestEnv{srv: srv, store: store}
	mobile := uniqueMobile(16)
	token := e.registerVendor(t, "bg16", "0"+mobile)
	t.Cleanup(func() {
		_, _ = store.Pool.Exec(context.Background(), `DELETE FROM message_sends WHERE phone_key = $1`, mobile)
	})

	// SMS is the default until admin picks WhatsApp and WhatsApp is on for codes.
	if _, ch := call(t, srv, http.MethodGet, "/me/phone/verify/channels", token, nil); ch["default"] != "sms" {
		t.Fatalf("default channel: %v", ch)
	}
	superTok := loginAs(t, srv, superEmail, "testpass123")
	adminTok := loginAs(t, srv, adminEmail, "testpass123")
	lvl := 750.0
	var saved map[string]any
	if code := doReqJSON(t, srv, http.MethodPut, "/admin/settings/messaging", superTok, messaging.Settings{
		WhatsAppEnabled: true, CodeDefaultChannel: "whatsapp", TextLKLowBalance: &lvl,
		Kinds: map[string]messaging.KindSetting{messaging.KindPhoneVerification: {Route: messaging.RouteWhatsApp, Template: "spotto_code"}},
	}, &saved); code != http.StatusOK {
		t.Fatalf("save settings: %d %v", code, saved)
	}
	if saved["codeDefaultChannel"] != "whatsapp" || saved["textlkLowBalance"] != 750.0 {
		t.Fatalf("saved settings: %v", saved)
	}
	if code := doReqJSON(t, srv, http.MethodPut, "/admin/settings/messaging", superTok, map[string]any{"codeDefaultChannel": "fax"}, nil); code != http.StatusBadRequest {
		t.Fatalf("bad default channel: %d", code)
	}
	if code := doReqJSON(t, srv, http.MethodPut, "/admin/settings/messaging", superTok, map[string]any{"textlkLowBalance": -5}, nil); code != http.StatusBadRequest {
		t.Fatalf("negative balance level: %d", code)
	}
	if _, ch := call(t, srv, http.MethodGet, "/me/phone/verify/channels", token, nil); ch["default"] != "whatsapp" {
		t.Fatalf("default channel after admin change: %v", ch)
	}

	// No channel picked: goes by the default; the provider refuses it.
	status, body := call(t, srv, http.MethodPost, "/me/phone/verify", token, map[string]string{})
	if status != http.StatusBadGateway || sender.channel != "whatsapp" {
		t.Fatalf("send by default: %d %v (channel %q)", status, body, sender.channel)
	}
	var logged struct{ Provider, Status, Error string }
	must(t, store.Pool.QueryRow(ctx, `SELECT provider, status, error FROM message_sends WHERE phone_key = $1 ORDER BY id DESC LIMIT 1`, mobile).
		Scan(&logged.Provider, &logged.Status, &logged.Error))
	if logged.Provider != "textlk" || logged.Status != "failed" || !strings.Contains(logged.Error, "rejected") || strings.Contains(logged.Error, sender.code) {
		t.Fatalf("logged send: %+v (code %s)", logged, sender.code)
	}

	// The send log: settings.view only, phone masked, filters.
	if code := doReqJSON(t, srv, http.MethodGet, "/admin/settings/messaging/sends", adminTok, nil, nil); code != http.StatusForbidden {
		t.Fatalf("admin without settings.view: %d", code)
	}
	var sends struct {
		Sends []struct {
			ID                                     int64
			Kind, Channel, Provider, Status, Error string
			Phone                                  string
		}
	}
	if code := doReqJSON(t, srv, http.MethodGet, "/admin/settings/messaging/sends?status=failed&provider=textlk&limit=500", superTok, nil, &sends); code != http.StatusOK {
		t.Fatalf("send log: %d", code)
	}
	found := false
	for _, s := range sends.Sends {
		if s.Status != "failed" || s.Provider != "textlk" {
			t.Fatalf("filter let through %+v", s)
		}
		if s.Phone == "•••• "+mobile[len(mobile)-4:] && s.Channel == "whatsapp" {
			found = true
		}
		if strings.Contains(s.Phone, mobile[:4]) {
			t.Fatalf("phone not masked: %q", s.Phone)
		}
	}
	if !found {
		t.Fatalf("failed send missing from the log: %+v", sends.Sends)
	}
	if code := doReqJSON(t, srv, http.MethodGet, "/admin/settings/messaging/sends?before=x", superTok, nil, nil); code != http.StatusBadRequest {
		t.Fatalf("bad before: %d", code)
	}

	// Provider stats and the low-balance default are on the panel.
	var panel struct {
		Health struct {
			Last24h []struct {
				Provider, Channel string
				Total, Failed     int
			}
			TextLKLowBalanceDefault float64
			CodeChannel             string
		}
	}
	if code := doReqJSON(t, srv, http.MethodGet, "/admin/settings/messaging", superTok, nil, &panel); code != http.StatusOK {
		t.Fatalf("panel: %d", code)
	}
	ok := false
	for _, st := range panel.Health.Last24h {
		ok = ok || (st.Provider == "textlk" && st.Channel == "whatsapp" && st.Failed >= 1)
	}
	if !ok || panel.Health.TextLKLowBalanceDefault != 1000 {
		t.Fatalf("panel health: %+v", panel.Health)
	}
}
