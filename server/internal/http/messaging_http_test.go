package httpapi_test

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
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
	"github.com/spotto/server/internal/messaging"
)

func newWhatsAppWebhookServer(t *testing.T, secret, verifyToken string) *httptest.Server {
	t.Helper()
	store := mustConnect(t)
	cfg := config.Config{CORSOrigins: []string{"http://localhost:3000"}, TOTPEncryptionKey: make([]byte, 32),
		WhatsAppAppSecret: secret, WhatsAppWebhookVerifyToken: verifyToken}
	api := httpapi.New(store, auth.NewTokens("test-secret-test-secret-test-secret-1234"), cfg)
	srv := httptest.NewServer(api.Router(cfg))
	t.Cleanup(srv.Close)
	return srv
}

func signedPost(t *testing.T, url, secret string, body []byte) int {
	t.Helper()
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write(body)
	req, _ := http.NewRequest(http.MethodPost, url, bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Hub-Signature-256", "sha256="+hex.EncodeToString(mac.Sum(nil)))
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	return res.StatusCode
}

func TestWhatsAppWebhookOffWithoutSecrets(t *testing.T) {
	srv := newWhatsAppWebhookServer(t, "", "")
	res, err := http.Get(srv.URL + "/webhooks/whatsapp?hub.mode=subscribe&hub.verify_token=x&hub.challenge=1")
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != http.StatusServiceUnavailable {
		t.Fatalf("GET without a verify token: %d, want 503", res.StatusCode)
	}
	if status := signedPost(t, srv.URL+"/webhooks/whatsapp", "", []byte(`{}`)); status != http.StatusServiceUnavailable {
		t.Fatalf("POST without an app secret: %d, want 503", status)
	}
}

func TestWhatsAppWebhook(t *testing.T) {
	const secret, verify = "app-secret-123", "verify-me"
	srv := newWhatsAppWebhookServer(t, secret, verify)
	store := mustConnect(t)
	ctx := context.Background()

	// Subscription check.
	res, err := http.Get(srv.URL + "/webhooks/whatsapp?hub.mode=subscribe&hub.verify_token=" + verify + "&hub.challenge=8675309")
	if err != nil {
		t.Fatal(err)
	}
	got, _ := io.ReadAll(res.Body)
	res.Body.Close()
	if res.StatusCode != http.StatusOK || string(got) != "8675309" {
		t.Fatalf("verify: %d %q", res.StatusCode, got)
	}
	res, _ = http.Get(srv.URL + "/webhooks/whatsapp?hub.mode=subscribe&hub.verify_token=wrong&hub.challenge=1")
	res.Body.Close()
	if res.StatusCode != http.StatusForbidden {
		t.Fatalf("wrong verify token: %d, want 403", res.StatusCode)
	}

	// A logged send that statuses can land on.
	wamid := fmt.Sprintf("wamid.test.%d", time.Now().UnixNano())
	mobile := uniqueMobile(77)
	t.Cleanup(func() {
		store.Pool.Exec(ctx, `DELETE FROM message_sends WHERE provider_message_id = $1`, wamid)
		store.Pool.Exec(ctx, `DELETE FROM whatsapp_consents WHERE phone_key = $1`, mobile)
	})
	if err := store.LogMessageSend(ctx, messaging.SendRecord{Kind: messaging.KindPhoneVerification, Channel: "whatsapp",
		Provider: "meta", PhoneKey: mobile, ProviderMessageID: wamid, Status: "sent"}); err != nil {
		t.Fatal(err)
	}
	payload := func(status, text string) []byte {
		return []byte(fmt.Sprintf(`{"object":"whatsapp_business_account","entry":[{"id":"1","changes":[{"field":"messages","value":{
			"statuses":[{"id":%q,"status":%q,"recipient_id":"94%s"}],
			"messages":[{"from":"94%s","type":"text","text":{"body":%q}}]}}]}]}`, wamid, status, mobile, mobile, text))
	}
	statusOf := func() string {
		var s string
		store.Pool.QueryRow(ctx, `SELECT status FROM message_sends WHERE provider_message_id = $1`, wamid).Scan(&s)
		return s
	}

	if status := signedPost(t, srv.URL+"/webhooks/whatsapp", "wrong-secret", payload("read", "hi")); status != http.StatusUnauthorized {
		t.Fatalf("bad signature: %d, want 401", status)
	}
	if statusOf() != "sent" {
		t.Fatal("an unsigned post changed the row")
	}
	if status := signedPost(t, srv.URL+"/webhooks/whatsapp", secret, payload("read", "START")); status != http.StatusOK {
		t.Fatalf("signed post: %d", status)
	}
	if statusOf() != "read" {
		t.Fatalf("status = %q, want read", statusOf())
	}
	if in, _ := store.WhatsAppOptedIn(ctx, mobile); !in {
		t.Fatal("START should opt the number in")
	}
	// A late "delivered" doesn't move read backwards; STOP opts out.
	signedPost(t, srv.URL+"/webhooks/whatsapp", secret, payload("delivered", "Stop"))
	if statusOf() != "read" {
		t.Fatalf("status went backwards to %q", statusOf())
	}
	if in, _ := store.WhatsAppOptedIn(ctx, mobile); in {
		t.Fatal("STOP should opt the number out")
	}
}

func TestAdminMessagingSettings(t *testing.T) {
	e := newPhoneTestEnv(t)
	ctx := context.Background()
	purge := func() { e.store.Pool.Exec(ctx, `DELETE FROM users WHERE id LIKE 'usr_msgset_%'`) }
	purge()
	t.Cleanup(purge)
	pw, _ := auth.HashPassword("testpass123")
	for _, u := range []domain.User{
		{ID: "usr_msgset_super", Email: "super@phonetest.dev", Role: domain.RoleAdmin},
		{ID: "usr_msgset_admin", Email: "admin-msg@phonetest.dev", Role: domain.RoleAdmin},
	} {
		u.PasswordHash, u.CreatedAt = pw, time.Now()
		if err := e.store.CreateUser(ctx, u); err != nil {
			t.Fatal(err)
		}
	}
	superTok := loginAs(t, e.srv, "super@phonetest.dev", "testpass123")
	grantAllAdmin(t, e.store, "usr_msgset_admin")
	adminTok := loginAs(t, e.srv, "admin-msg@phonetest.dev", "testpass123")
	before, _ := e.store.MessagingSettings(ctx)
	t.Cleanup(func() { e.store.SetMessagingSettings(ctx, before) })
	e.store.SetMessagingSettings(ctx, messaging.DefaultSettings())

	status, body := call(t, e.srv, http.MethodGet, "/admin/settings/messaging", adminTok, nil)
	if status != http.StatusOK || body["whatsappEnabled"] != false || body["providers"] == nil {
		t.Fatalf("admin reading: %d %v", status, body)
	}
	kinds, _ := body["kinds"].([]any)
	if len(kinds) == 0 || kinds[0].(map[string]any)["route"] != "sms" {
		t.Fatalf("kinds: %v", body["kinds"])
	}
	on := map[string]any{"whatsappEnabled": true, "kinds": map[string]any{
		"phone_verification": map[string]string{"route": "whatsapp", "template": "spotto_code", "templateLang": "en"}}}
	if status, _ := call(t, e.srv, http.MethodPut, "/admin/settings/messaging", adminTok, on); status != http.StatusForbidden {
		t.Fatalf("plain admin changing routing: %d, want 403", status)
	}
	bad := map[string]any{"whatsappEnabled": true, "kinds": map[string]any{"phone_verification": map[string]string{"route": "whatsapp", "template": "Bad Name"}}}
	if status, _ := call(t, e.srv, http.MethodPut, "/admin/settings/messaging", superTok, bad); status != http.StatusBadRequest {
		t.Fatalf("bad template name: %d, want 400", status)
	}
	status, body = call(t, e.srv, http.MethodPut, "/admin/settings/messaging", superTok, on)
	if status != http.StatusOK || body["whatsappEnabled"] != true {
		t.Fatalf("super-admin saving: %d %v", status, body)
	}
	st, _ := e.store.MessagingSettings(ctx)
	if !st.WantsWhatsApp(messaging.KindPhoneVerification) || st.For(messaging.KindPhoneVerification).Template != "spotto_code" {
		t.Fatalf("stored: %+v", st)
	}
}
