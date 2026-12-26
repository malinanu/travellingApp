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
	"github.com/spotto/server/internal/mail"
)

// bcMailer records messages and gives each a unique provider id (the log
// keeps provider ids unique).
type bcMailer struct {
	mu   sync.Mutex
	sent []mail.Message
}

func (m *bcMailer) Send(to, subject, body string) error {
	_, err := m.SendMessage(context.Background(), mail.Message{To: to, Subject: subject, HTML: body})
	return err
}
func (m *bcMailer) SendMessage(_ context.Context, msg mail.Message) (string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.sent = append(m.sent, msg)
	return fmt.Sprintf("bc_%d_%d", time.Now().UnixNano(), len(m.sent)), nil
}
func (m *bcMailer) Enabled() bool    { return true }
func (m *bcMailer) Provider() string { return "bctest" }

// TestAdminEmailBroadcasts covers the composer's admin API: permissions,
// validation, audience counts, preview, test send to yourself, send now
// (once), schedule, unschedule and the audit log.
func TestAdminEmailBroadcasts(t *testing.T) {
	store := mustConnect(t)
	defer store.Close()
	ctx := context.Background()
	run := time.Now().UnixNano()
	superEmail := fmt.Sprintf("bc-super%d@edgecase.test", run)
	cfg := config.Config{CORSOrigins: []string{"*"}, TOTPEncryptionKey: make([]byte, 32), SuperAdminEmails: []string{superEmail}}
	s := httpapi.New(store, auth.NewTokens("test-secret-"+t.Name()), cfg)
	rec := &bcMailer{}
	s.Mail = rec
	srv := httptest.NewServer(s.Router(cfg))
	defer srv.Close()

	pw, _ := auth.HashPassword("testpass123")
	interest := fmt.Sprintf("bcapi%d", run)
	mk := func(name string, role domain.Role) domain.User {
		u := domain.User{ID: fmt.Sprintf("usr_bcapi%s_%d", name, run), Email: fmt.Sprintf("bc-%s%d@edgecase.test", name, run),
			PasswordHash: pw, Role: role, Interests: []string{interest}, CreatedAt: time.Now()}
		must(t, store.CreateUser(ctx, u))
		return u
	}
	super := mk("super", domain.RoleAdmin)
	plain := mk("plain", domain.RoleAdmin)
	trav := mk("trav", domain.RoleTraveller)
	ids := []string{super.ID, plain.ID, trav.ID}
	t.Cleanup(func() {
		store.Pool.Exec(ctx, `DELETE FROM email_messages WHERE to_user_id = ANY($1)`, ids)
		store.Pool.Exec(ctx, `DELETE FROM email_broadcasts WHERE created_by = ANY($1)`, ids)
		store.Pool.Exec(ctx, `DELETE FROM admin_audit_log WHERE actor_id = ANY($1)`, ids)
		store.Pool.Exec(ctx, `DELETE FROM users WHERE id = ANY($1)`, ids)
	})
	tok := loginAs(t, srv, super.Email, "testpass123")
	plainTok := loginAs(t, srv, plain.Email, "testpass123")

	if c := doReqJSON(t, srv, http.MethodGet, "/admin/email-broadcasts", plainTok, nil, nil); c != http.StatusForbidden {
		t.Fatalf("list without permission: %d, want 403", c)
	}
	aud := map[string]any{"kind": "travellers", "interests": []string{interest}}
	draft := map[string]any{"subject": "Spring news", "title": "Hello", "body": "First\n\nSecond",
		"buttonLabel": "Open", "buttonUrl": "https://spotto.example/spring", "audience": aud}
	if c := doReqJSON(t, srv, http.MethodPost, "/admin/email-broadcasts", plainTok, draft, nil); c != http.StatusForbidden {
		t.Fatalf("create without permission: %d", c)
	}
	for i, b := range []map[string]any{
		{"subject": "", "body": "b", "audience": aud},
		{"subject": "s", "body": "b", "audience": map[string]any{"kind": "everyone"}},
		{"subject": "s", "body": "b", "buttonLabel": "x", "buttonUrl": "ftp://x", "audience": aud},
	} {
		if c := doReqJSON(t, srv, http.MethodPost, "/admin/email-broadcasts", tok, b, nil); c != http.StatusBadRequest {
			t.Errorf("bad draft %d: %d, want 400", i, c)
		}
	}

	var size map[string]int
	if c := doReqJSON(t, srv, http.MethodPost, "/admin/email-broadcasts/audience", tok, aud, &size); c != http.StatusOK || size["recipients"] != 1 {
		t.Fatalf("audience: %d %v", c, size)
	}
	var prev map[string]string
	if c := doReqJSON(t, srv, http.MethodPost, "/admin/email-broadcasts/preview", tok, draft, &prev); c != http.StatusOK ||
		!strings.Contains(prev["html"], "Second") || !strings.Contains(prev["html"], "Unsubscribe from these emails") {
		t.Fatalf("preview: %d", c)
	}
	var opts map[string]any
	if c := doReqJSON(t, srv, http.MethodGet, "/admin/email-broadcasts/options", tok, nil, &opts); c != http.StatusOK || opts["areas"] == nil {
		t.Fatalf("options: %d %v", c, opts)
	}

	var b domain.EmailBroadcast
	if c := doReqJSON(t, srv, http.MethodPost, "/admin/email-broadcasts", tok, draft, &b); c != http.StatusCreated || b.ID == "" || b.Status != "draft" {
		t.Fatalf("create: %d %+v", c, b)
	}
	draft["subject"] = "Spring news, edited"
	if c := doReqJSON(t, srv, http.MethodPut, "/admin/email-broadcasts/"+b.ID, tok, draft, &b); c != http.StatusOK || b.Subject != "Spring news, edited" {
		t.Fatalf("update: %d %+v", c, b)
	}

	// Test send goes to the admin's own address only.
	var sent map[string]string
	if c := doReqJSON(t, srv, http.MethodPost, "/admin/email-broadcasts/"+b.ID+"/test", tok, map[string]any{}, &sent); c != http.StatusOK || sent["sentTo"] != super.Email {
		t.Fatalf("test send: %d %v", c, sent)
	}
	if len(rec.sent) != 1 || rec.sent[0].To != super.Email || !strings.HasPrefix(rec.sent[0].Subject, "[Test] ") {
		t.Errorf("test mail: %+v", rec.sent)
	}

	// No https PUBLIC_API_URL: the unsubscribe link can't work, so it can't go out.
	if c := doReqJSON(t, srv, http.MethodPost, "/admin/email-broadcasts/"+b.ID+"/send", tok, map[string]any{"confirm": true}, nil); c != http.StatusServiceUnavailable {
		t.Errorf("send without a public https URL: %d, want 503", c)
	}
	s.PublicAPIURL = "https://api.example.test"
	if c := doReqJSON(t, srv, http.MethodPost, "/admin/email-broadcasts/"+b.ID+"/send", tok, map[string]any{}, nil); c != http.StatusBadRequest {
		t.Errorf("send without confirm: %d, want 400", c)
	}

	// Schedule, unschedule, then send now once.
	if c := doReqJSON(t, srv, http.MethodPost, "/admin/email-broadcasts/"+b.ID+"/schedule", tok, map[string]any{"sendAt": time.Now().Add(-time.Hour)}, nil); c != http.StatusBadRequest {
		t.Errorf("schedule in the past: %d", c)
	}
	if c := doReqJSON(t, srv, http.MethodPost, "/admin/email-broadcasts/"+b.ID+"/schedule", tok, map[string]any{"sendAt": time.Now().AddDate(1, 0, 0)}, nil); c != http.StatusBadRequest {
		t.Errorf("schedule a year out: %d", c)
	}
	if c := doReqJSON(t, srv, http.MethodPost, "/admin/email-broadcasts/"+b.ID+"/schedule", tok, map[string]any{"sendAt": time.Now().Add(2 * time.Hour)}, &b); c != http.StatusOK || b.Status != "scheduled" {
		t.Fatalf("schedule: %d %s", c, b.Status)
	}
	if c := doReqJSON(t, srv, http.MethodPost, "/admin/email-broadcasts/"+b.ID+"/cancel", tok, map[string]any{}, &b); c != http.StatusOK || b.Status != "draft" {
		t.Fatalf("unschedule: %d %s", c, b.Status)
	}
	if c := doReqJSON(t, srv, http.MethodPost, "/admin/email-broadcasts/"+b.ID+"/send", tok, map[string]any{"confirm": true}, &b); c != http.StatusAccepted || b.Status != "sending" || b.Recipients != 1 {
		t.Fatalf("send now: %d %+v", c, b)
	}
	if c := doReqJSON(t, srv, http.MethodPost, "/admin/email-broadcasts/"+b.ID+"/send", tok, map[string]any{"confirm": true}, nil); c != http.StatusConflict {
		t.Errorf("second send: %d, want 409", c)
	}
	if c := doReqJSON(t, srv, http.MethodPut, "/admin/email-broadcasts/"+b.ID, tok, draft, nil); c != http.StatusConflict {
		t.Errorf("edit after send: %d, want 409", c)
	}
	var list struct {
		Broadcasts []domain.EmailBroadcast `json:"broadcasts"`
		Configured bool                    `json:"configured"`
	}
	if c := doReqJSON(t, srv, http.MethodGet, "/admin/email-broadcasts", tok, nil, &list); c != http.StatusOK || !list.Configured || len(list.Broadcasts) == 0 {
		t.Fatalf("list: %d %+v", c, list)
	}
	var actions int
	store.Pool.QueryRow(ctx, `SELECT count(*) FROM admin_audit_log WHERE target_id=$1 AND action LIKE 'email_broadcast.%'`, b.ID).Scan(&actions)
	if actions < 6 {
		t.Errorf("audit log rows: %d, want create, update, test, schedule, cancel and send", actions)
	}
}
