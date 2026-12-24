package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"

	"github.com/spotto/server/internal/auth"
	"github.com/spotto/server/internal/domain"
	"github.com/spotto/server/internal/mail"
	"github.com/spotto/server/internal/store/postgres"
)

// emailFor is a minimal branded email for these tests.
func emailFor(title string) mail.Email {
	return mail.Email{Title: title, Intro: []string{"Hello."}, Footer: "You're receiving this because you have an account."}
}

func TestEmailTopicFor(t *testing.T) {
	for _, c := range []struct{ key, category, want string }{
		{emailVendorPayoutPaid, postgres.EmailNotification, topicPayouts},
		{emailVendorWeeklyReport, postgres.EmailNotification, topicWeeklyReport},
		{emailVendorNewBooking, postgres.EmailNotification, topicNotification},
		{emailVendorBookingCancelled, postgres.EmailNotification, topicNotification},
		{"", postgres.EmailMarketing, topicMarketing},
		{emailPurchaseReceipt, postgres.EmailTransactional, ""},
		{emailPasswordReset, postgres.EmailSecurity, ""},
	} {
		if got := emailTopicFor(c.key, c.category); got != c.want {
			t.Errorf("emailTopicFor(%q, %q) = %q, want %q", c.key, c.category, got, c.want)
		}
	}
	// Marketing to vendors is the portal's Growth tips toggle.
	emailCatalogByKey["test.vendor_marketing"] = emailKind{Key: "test.vendor_marketing", Category: postgres.EmailMarketing, Audience: "vendor"}
	t.Cleanup(func() { delete(emailCatalogByKey, "test.vendor_marketing") })
	if got := emailTopicFor("test.vendor_marketing", postgres.EmailMarketing); got != topicGrowthTips {
		t.Errorf("vendor marketing topic = %q", got)
	}
	// Every topic a switch shows can be named by a token.
	for _, role := range []domain.Role{domain.RoleTraveller, domain.RoleVendor} {
		for _, tp := range emailTopicsFor(role) {
			if !validEmailTopic(tp.Key) {
				t.Errorf("%s topic %q isn't valid", role, tp.Key)
			}
		}
	}
	for _, bad := range []string{"", postgres.EmailSecurity, postgres.EmailTransactional, "notify_payouts"} {
		if validEmailTopic(bad) {
			t.Errorf("validEmailTopic(%q) = true", bad)
		}
	}
}

// The token names the email's topic, so a weekly report's link turns off
// only the weekly report.
func TestUnsubscribeTokenNamesTopic(t *testing.T) {
	s := unsubServer()
	h := s.listUnsubscribeHeaders("usr_1", emailVendorWeeklyReport, postgres.EmailNotification)
	u, err := url.Parse(strings.Trim(h["List-Unsubscribe"], "<>"))
	if err != nil {
		t.Fatal(err)
	}
	if uid, topic, err := parseUnsubscribeToken(s.unsubscribeKey(), u.Query().Get("token")); err != nil || uid != "usr_1" || topic != topicWeeklyReport {
		t.Fatalf("token = %q %q %v", uid, topic, err)
	}
	if tok := s.unsubscribeToken("usr_1", emailBillingFailed, postgres.EmailTransactional); tok != "" {
		t.Errorf("transactional email got a token")
	}
}

func TestEmailRecordFooterLinks(t *testing.T) {
	s := unsubServer()
	body := renderEmail(emailFor("Weekly report"))
	rec := s.emailRecord(outEmail{Key: emailVendorWeeklyReport, To: "a@b.test", ToUserID: "usr_1", Subject: "x", HTML: body})
	if !strings.Contains(rec.HTML, `href="https://api.spotto.test/unsubscribe/one-click?token=`) ||
		!strings.Contains(rec.HTML, `href="https://api.spotto.test/email-preferences?token=`) {
		t.Fatalf("notification email lacks footer links: %s", rec.HTML)
	}
	if !strings.Contains(rec.Text, "Email preferences (https://api.spotto.test/email-preferences?token=") {
		t.Errorf("text part lacks the preferences link: %s", rec.Text)
	}
	for _, e := range []outEmail{
		{Key: emailPurchaseReceipt, To: "a@b.test", ToUserID: "usr_1", HTML: body}, // transactional
		{Key: emailVendorWeeklyReport, To: "a@b.test", HTML: body},                 // no known user
	} {
		rec := s.emailRecord(e)
		if strings.Contains(rec.HTML, "Unsubscribe") || strings.Contains(rec.HTML, "data-footer-links") {
			t.Errorf("%s (user %q) got links or kept the marker", e.Key, e.ToUserID)
		}
	}
	// No https API URL: no links (and no headers), marker removed.
	plain := &Server{Tokens: s.Tokens, PublicAPIURL: "http://localhost:8080"}
	if rec := plain.emailRecord(outEmail{Key: emailVendorWeeklyReport, To: "a@b.test", ToUserID: "usr_1", HTML: body}); strings.Contains(rec.HTML, "Unsubscribe") {
		t.Error("http base url got footer links")
	}
}

func TestEmailPreferencesPageBadToken(t *testing.T) {
	s := unsubServer()
	for _, method := range []string{http.MethodGet, http.MethodPost} {
		rec := httptest.NewRecorder()
		s.handleEmailPreferencesPage(rec, httptest.NewRequest(method, emailPreferencesPath+"?token=nope", nil))
		if rec.Code != http.StatusBadRequest || strings.Contains(rec.Body.String(), "<form") {
			t.Errorf("%s bad token = %d", method, rec.Code)
		}
		if rec.Header().Get("Referrer-Policy") != "no-referrer" {
			t.Errorf("headers = %v", rec.Header())
		}
	}
}

func prefsTestUser(t *testing.T, s *Server, role domain.Role, to string) string {
	t.Helper()
	uid := newID("usr_prefs")
	mustOK(t, s.Store.CreateUser(context.Background(), domain.User{ID: uid, Email: to, PasswordHash: "x", Role: role, CreatedAt: time.Now()}))
	t.Cleanup(func() { _, _ = s.Store.Pool.Exec(context.Background(), `DELETE FROM users WHERE id = $1`, uid) })
	return uid
}

func postForm(s *Server, h http.HandlerFunc, path string, form url.Values) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rec := httptest.NewRecorder()
	h(rec, req)
	return rec
}

// A weekly report's unsubscribe link turns off the portal's Weekly report
// toggle and nothing else; Undo turns it back on.
func TestUnsubscribeVendorToggleAndUndo(t *testing.T) {
	s, fm, dom := emailTestServer(t)
	s.Tokens, s.PublicAPIURL = unsubServer().Tokens, "https://api.spotto.test"
	ctx := context.Background()
	to := "owner@" + dom
	uid := prefsTestUser(t, s, domain.RoleVendor, to)
	w := &emailMessageWorker{s: s}
	send := func(key string) (status string) {
		time.Sleep(5 * time.Millisecond) // keep queuedEmailID's newest-first order clear
		mustOK(t, s.queueEmail(ctx, outEmail{Key: key, To: to, ToUserID: uid, Subject: key, HTML: renderEmail(emailFor(key))}))
		id := queuedEmailID(t, s, to)
		mustOK(t, w.Work(ctx, emailJob(id, 1, 5)))
		mustOK(t, s.Store.Pool.QueryRow(ctx, `SELECT status FROM email_messages WHERE id = $1`, id).Scan(&status))
		return status
	}
	if st := send(emailVendorWeeklyReport); st != postgres.EmailSent {
		t.Fatalf("before: %s", st)
	}
	if !strings.Contains(fm.sent[0].HTML, "Email preferences</a>") {
		t.Errorf("sent email lacks the footer link")
	}

	tok := s.unsubscribeToken(uid, emailVendorWeeklyReport, postgres.EmailNotification)
	rec := postForm(s, s.handleUnsubscribe, unsubscribePath, url.Values{"token": {tok}})
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "weekly report emails") || !strings.Contains(rec.Body.String(), `value="resubscribe"`) {
		t.Fatalf("unsubscribe = %d %s", rec.Code, rec.Body.String())
	}
	u, err := s.Store.UserByID(ctx, uid)
	mustOK(t, err)
	if u.NotifyWeeklyReport || !u.NotifyPayouts {
		t.Fatalf("toggles after unsubscribe: weekly=%v payouts=%v", u.NotifyWeeklyReport, u.NotifyPayouts)
	}
	if st := send(emailVendorWeeklyReport); st != postgres.EmailSuppressed {
		t.Errorf("weekly report after unsubscribe: %s", st)
	}
	// Booking emails are another switch, still on.
	if st := send(emailVendorNewBooking); st != postgres.EmailSent {
		t.Errorf("new booking after weekly unsubscribe: %s", st)
	}

	rec = postForm(s, s.handleUnsubscribe, unsubscribePath, url.Values{"token": {tok}, "action": {"resubscribe"}})
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "subscribed again") {
		t.Fatalf("undo = %d %s", rec.Code, rec.Body.String())
	}
	if st := send(emailVendorWeeklyReport); st != postgres.EmailSent {
		t.Errorf("weekly report after undo: %s", st)
	}

	// A category link (booking emails) and its undo.
	ntok := s.unsubscribeToken(uid, emailVendorNewBooking, postgres.EmailNotification)
	postForm(s, s.handleUnsubscribe, unsubscribePath, url.Values{"token": {ntok}})
	if st := send(emailVendorNewBooking); st != postgres.EmailSuppressed {
		t.Errorf("new booking after unsubscribe: %s", st)
	}
	postForm(s, s.handleUnsubscribe, unsubscribePath, url.Values{"token": {ntok}, "action": {"resubscribe"}})
	if out, err := s.Store.EmailUnsubscribed(ctx, uid, postgres.EmailNotification); err != nil || out {
		t.Errorf("after undo unsubscribed = %v %v", out, err)
	}
}

// The footer's preferences page lists the vendor's switches and saves
// them all from one form.
func TestEmailPreferencesPageSaves(t *testing.T) {
	s, _, dom := emailTestServer(t)
	s.Tokens, s.PublicAPIURL = unsubServer().Tokens, "https://api.spotto.test"
	ctx := context.Background()
	uid := prefsTestUser(t, s, domain.RoleVendor, "owner@"+dom)
	tok := s.unsubscribeToken(uid, emailVendorNewBooking, postgres.EmailNotification)

	rec := httptest.NewRecorder()
	s.handleEmailPreferencesPage(rec, httptest.NewRequest(http.MethodGet, emailPreferencesPath+"?token="+url.QueryEscape(tok), nil))
	body := rec.Body.String()
	if rec.Code != http.StatusOK || !strings.Contains(body, "Booking emails") || !strings.Contains(body, `name="on_weekly_report" value="1" checked`) ||
		strings.Contains(body, `name="on_growth_tips" value="1" checked`) {
		t.Fatalf("GET = %d %s", rec.Code, body)
	}

	// Keep only payouts and growth tips on.
	rec = postForm(s, s.handleEmailPreferencesPage, emailPreferencesPath, url.Values{"token": {tok}, "on_payouts": {"1"}, "on_growth_tips": {"1"}})
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "Saved.") {
		t.Fatalf("POST = %d %s", rec.Code, rec.Body.String())
	}
	u, err := s.Store.UserByID(ctx, uid)
	mustOK(t, err)
	if !u.NotifyPayouts || !u.NotifyGrowthTips || u.NotifyWeeklyReport {
		t.Errorf("toggles = payouts %v growth %v weekly %v", u.NotifyPayouts, u.NotifyGrowthTips, u.NotifyWeeklyReport)
	}
	if out, _ := s.Store.EmailUnsubscribed(ctx, uid, postgres.EmailNotification); !out {
		t.Error("booking emails still on")
	}
	// Push-only toggles are untouched by the email page.
	if !u.NotifyRedemptions || !u.NotifyReviews {
		t.Errorf("push toggles changed: redemptions %v reviews %v", u.NotifyRedemptions, u.NotifyReviews)
	}
}

// The app's switches: GET lists a traveller's two, PUT turns one off.
func TestMyEmailPrefsAPI(t *testing.T) {
	s, _, dom := emailTestServer(t)
	ctx := context.Background()
	uid := prefsTestUser(t, s, domain.RoleTraveller, "guest@"+dom)
	call := func(method, body string) (int, map[string]bool) {
		req := httptest.NewRequest(method, "/me/email-prefs", bytes.NewBufferString(body))
		req = req.WithContext(auth.WithClaims(req.Context(), &auth.Claims{Role: domain.RoleTraveller, RegisteredClaims: jwt.RegisteredClaims{Subject: uid}}))
		rec := httptest.NewRecorder()
		if method == http.MethodGet {
			s.handleGetMyEmailPrefs(rec, req)
		} else {
			s.handlePutMyEmailPrefs(rec, req)
		}
		var resp struct{ Topics []emailTopicInfo }
		_ = json.Unmarshal(rec.Body.Bytes(), &resp)
		on := map[string]bool{}
		for _, tp := range resp.Topics {
			on[tp.Key] = tp.On
		}
		return rec.Code, on
	}
	code, on := call(http.MethodGet, "")
	if code != http.StatusOK || len(on) != 2 || !on[topicNotification] || !on[topicMarketing] {
		t.Fatalf("GET = %d %v", code, on)
	}
	code, on = call(http.MethodPut, `{"key":"marketing","on":false}`)
	if code != http.StatusOK || on[topicMarketing] || !on[topicNotification] {
		t.Fatalf("PUT off = %d %v", code, on)
	}
	var source string
	mustOK(t, s.Store.Pool.QueryRow(ctx, `SELECT source FROM email_unsubscribes WHERE user_id = $1 AND category = 'marketing'`, uid).Scan(&source))
	if source != "app" {
		t.Errorf("source = %q", source)
	}
	if code, on = call(http.MethodPut, `{"key":"marketing","on":true}`); code != http.StatusOK || !on[topicMarketing] {
		t.Fatalf("PUT on = %d %v", code, on)
	}
	// A traveller can't set a vendor toggle, and "on" is required.
	for _, body := range []string{`{"key":"payouts","on":false}`, `{"key":"security","on":false}`, `{"key":"marketing"}`} {
		if code, _ := call(http.MethodPut, body); code != http.StatusBadRequest {
			t.Errorf("PUT %s = %d", body, code)
		}
	}
}
