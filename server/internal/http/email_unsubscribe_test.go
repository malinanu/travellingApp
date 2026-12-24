package httpapi

import (
	"context"
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/spotto/server/internal/auth"
	"github.com/spotto/server/internal/domain"
	"github.com/spotto/server/internal/store/postgres"
)

func unsubServer() *Server {
	return &Server{Tokens: auth.NewTokens("test-secret-at-least-16"), PublicAPIURL: "https://api.spotto.test"}
}

func TestUnsubscribeTokenRoundTrip(t *testing.T) {
	key := unsubServer().unsubscribeKey()
	tok := signUnsubscribeToken(key, "usr_1", postgres.EmailNotification)
	uid, cat, err := parseUnsubscribeToken(key, tok)
	if err != nil || uid != "usr_1" || cat != postgres.EmailNotification {
		t.Fatalf("parse = %q %q %v", uid, cat, err)
	}

	other := auth.NewTokens("another-secret-of-16+").DeriveKey("email-unsubscribe")
	if _, _, err := parseUnsubscribeToken(other, tok); err == nil {
		t.Error("token accepted under another key")
	}
	if _, _, err := parseUnsubscribeToken(auth.NewTokens("test-secret-at-least-16").DeriveKey("media"), tok); err == nil {
		t.Error("token accepted under another purpose's key")
	}
	// Moving the token to another user or category breaks the signature.
	_, sig, _ := strings.Cut(tok, ".")
	for _, payload := range []string{"1|usr_2|notification", "1|usr_1|marketing"} {
		forged := base64.RawURLEncoding.EncodeToString([]byte(payload)) + "." + sig
		if _, _, err := parseUnsubscribeToken(key, forged); err == nil {
			t.Errorf("forged %q accepted", payload)
		}
	}
	// Security and transactional mail can't be unsubscribed, even signed.
	for _, cat := range []string{postgres.EmailSecurity, postgres.EmailTransactional} {
		if _, _, err := parseUnsubscribeToken(key, signUnsubscribeToken(key, "usr_1", cat)); err == nil {
			t.Errorf("%s token accepted", cat)
		}
	}
	for _, bad := range []string{"", "abc", "a.b", tok + "x", strings.Repeat("a", 600)} {
		if _, _, err := parseUnsubscribeToken(key, bad); err == nil {
			t.Errorf("bad token %q accepted", bad)
		}
	}
	if _, _, err := parseUnsubscribeToken(nil, tok); err == nil {
		t.Error("accepted with no key")
	}
}

func TestListUnsubscribeHeaders(t *testing.T) {
	s := unsubServer()
	h := s.listUnsubscribeHeaders("usr_1", "", postgres.EmailNotification)
	if h["List-Unsubscribe-Post"] != "List-Unsubscribe=One-Click" {
		t.Fatalf("headers = %v", h)
	}
	lu := h["List-Unsubscribe"]
	if !strings.HasPrefix(lu, "<https://api.spotto.test/unsubscribe/one-click?token=") || !strings.HasSuffix(lu, ">") || strings.Contains(lu, "mailto:") {
		t.Fatalf("List-Unsubscribe = %q", lu)
	}
	u, err := url.Parse(strings.Trim(lu, "<>"))
	if err != nil {
		t.Fatal(err)
	}
	if uid, cat, err := parseUnsubscribeToken(s.unsubscribeKey(), u.Query().Get("token")); err != nil || uid != "usr_1" || cat != postgres.EmailNotification {
		t.Fatalf("link token = %q %q %v", uid, cat, err)
	}
	if h := s.listUnsubscribeHeaders("usr_1", "", postgres.EmailMarketing); h == nil {
		t.Error("marketing mail should carry the headers")
	}

	for _, cat := range []string{postgres.EmailSecurity, postgres.EmailTransactional} {
		if h := s.listUnsubscribeHeaders("usr_1", "", cat); h != nil {
			t.Errorf("%s mail got %v", cat, h)
		}
	}
	if h := s.listUnsubscribeHeaders("", "", postgres.EmailNotification); h != nil {
		t.Errorf("no user id got %v", h)
	}
	plain := &Server{Tokens: s.Tokens, PublicAPIURL: "http://localhost:8080"}
	if h := plain.listUnsubscribeHeaders("usr_1", "", postgres.EmailNotification); h != nil {
		t.Errorf("http base url got %v", h)
	}
	if h := (&Server{PublicAPIURL: s.PublicAPIURL}).listUnsubscribeHeaders("usr_1", "", postgres.EmailNotification); h != nil {
		t.Errorf("no signing key got %v", h)
	}

	s.UnsubscribeMailto = "unsubscribe@spotto.test"
	if lu := s.listUnsubscribeHeaders("usr_1", "", postgres.EmailNotification)["List-Unsubscribe"]; !strings.HasSuffix(lu, ">, <mailto:unsubscribe@spotto.test?subject=unsubscribe>") {
		t.Errorf("with mailto = %q", lu)
	}
	s.UnsubscribeMailto = "bad\r\nX: y"
	if lu := s.listUnsubscribeHeaders("usr_1", "", postgres.EmailNotification)["List-Unsubscribe"]; strings.Contains(lu, "mailto") {
		t.Errorf("bad mailto used: %q", lu)
	}
}

func TestOutgoingEmailHeaders(t *testing.T) {
	s := unsubServer()
	n := s.outgoingEmail("eml_1", postgres.NewEmail{Key: emailVendorWeeklyReport, Category: postgres.EmailNotification, To: "a@b.test", ToUserID: "usr_1"})
	if n.Headers["List-Unsubscribe"] == "" || n.IdempotencyKey != "eml_1" {
		t.Errorf("notification message = %+v", n)
	}
	r := s.outgoingEmail("eml_2", postgres.NewEmail{Key: emailPurchaseReceipt, Category: postgres.EmailTransactional, To: "a@b.test", ToUserID: "usr_1"})
	if _, ok := r.Headers["List-Unsubscribe"]; ok {
		t.Errorf("receipt got unsubscribe headers: %v", r.Headers)
	}
}

// GET only shows the button; a bad token gets a 400 page.
func TestUnsubscribePageGet(t *testing.T) {
	s := unsubServer()
	tok := signUnsubscribeToken(s.unsubscribeKey(), "usr_1", postgres.EmailNotification)
	rec := httptest.NewRecorder()
	s.handleUnsubscribe(rec, httptest.NewRequest(http.MethodGet, unsubscribePath+"?token="+url.QueryEscape(tok), nil))
	body := rec.Body.String()
	if rec.Code != http.StatusOK || !strings.Contains(body, `<form method="post" action="/unsubscribe/one-click">`) || !strings.Contains(body, "notification emails") {
		t.Fatalf("GET = %d %s", rec.Code, body)
	}
	if rec.Header().Get("Cache-Control") != "no-store" || rec.Header().Get("Referrer-Policy") != "no-referrer" {
		t.Errorf("headers = %v", rec.Header())
	}

	for _, method := range []string{http.MethodGet, http.MethodPost} {
		rec = httptest.NewRecorder()
		s.handleUnsubscribe(rec, httptest.NewRequest(method, unsubscribePath+"?token=nope", nil))
		if rec.Code != http.StatusBadRequest || strings.Contains(rec.Body.String(), "<form") {
			t.Errorf("%s bad token = %d", method, rec.Code)
		}
	}
}

// A mail client's one-click POST records the opt-out, and the worker then
// skips that user's notification mail but still sends transactional mail.
func TestOneClickUnsubscribeSkipsNotificationMail(t *testing.T) {
	s, fm, dom := emailTestServer(t)
	s.Tokens, s.PublicAPIURL = unsubServer().Tokens, "https://api.spotto.test"
	ctx := context.Background()
	uid := newID("usr_unsub")
	to := "owner@" + dom
	mustOK(t, s.Store.CreateUser(ctx, domain.User{ID: uid, Email: to, PasswordHash: "x", Role: domain.RoleVendor, CreatedAt: time.Now()}))
	t.Cleanup(func() { _, _ = s.Store.Pool.Exec(context.Background(), `DELETE FROM users WHERE id = $1`, uid) })
	w := &emailMessageWorker{s: s}
	send := func(key string) (status string) {
		mustOK(t, s.queueEmail(ctx, outEmail{Key: key, To: to, ToUserID: uid, Subject: key, HTML: "<p>x</p>"}))
		id := queuedEmailID(t, s, to)
		mustOK(t, w.Work(ctx, emailJob(id, 1, 5)))
		mustOK(t, s.Store.Pool.QueryRow(ctx, `SELECT status FROM email_messages WHERE id = $1`, id).Scan(&status))
		return status
	}

	if st := send(emailVendorWeeklyReport); st != postgres.EmailSent {
		t.Fatalf("before unsubscribe: %s", st)
	}
	if fm.count() != 1 || fm.sent[0].Headers["List-Unsubscribe-Post"] != "List-Unsubscribe=One-Click" {
		t.Fatalf("sent = %+v", fm.sent)
	}

	tok := signUnsubscribeToken(s.unsubscribeKey(), uid, postgres.EmailNotification)
	req := httptest.NewRequest(http.MethodPost, unsubscribePath+"?token="+url.QueryEscape(tok), strings.NewReader("List-Unsubscribe=One-Click"))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rec := httptest.NewRecorder()
	s.handleUnsubscribe(rec, req)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "unsubscribed") {
		t.Fatalf("one-click POST = %d %s", rec.Code, rec.Body.String())
	}
	var source string
	mustOK(t, s.Store.Pool.QueryRow(ctx, `SELECT source FROM email_unsubscribes WHERE user_id = $1 AND category = 'notification'`, uid).Scan(&source))
	if source != "one_click" {
		t.Errorf("source = %q", source)
	}

	time.Sleep(5 * time.Millisecond) // keep queuedEmailID's newest-first order clear
	if st := send(emailVendorNewBooking); st != postgres.EmailSuppressed {
		t.Fatalf("after unsubscribe, notification status = %s", st)
	}
	time.Sleep(5 * time.Millisecond)
	if st := send(emailBillingFailed); st != postgres.EmailSent {
		t.Fatalf("transactional mail status = %s", st)
	}
	if fm.count() != 2 {
		t.Fatalf("sends = %d, want 2", fm.count())
	}
	if _, ok := fm.sent[1].Headers["List-Unsubscribe"]; ok {
		t.Errorf("transactional mail got List-Unsubscribe")
	}
}
