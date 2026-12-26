package httpapi

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/spotto/server/internal/store/postgres"
)

func TestEmailHealthFormatting(t *testing.T) {
	for f, want := range map[float64]string{0.02: "2%", 0.001: "0.1%", 0.0325: "3.25%", 0: "0%", 1: "100%"} {
		if got := pct(f); got != want {
			t.Errorf("pct(%v) = %q, want %q", f, got, want)
		}
	}
	for d, want := range map[time.Duration]string{7 * 24 * time.Hour: "7 days", 24 * time.Hour: "24 hours", 36 * time.Hour: "36 hours", time.Hour: "hour"} {
		if got := windowText(d); got != want {
			t.Errorf("windowText(%s) = %q, want %q", d, got, want)
		}
	}
}

func TestEmailHealthSettings(t *testing.T) {
	c := emailHealthSettings()
	if c.BounceLimit != 0.02 || c.ComplaintLimit != 0.001 || c.Window != 7*24*time.Hour || c.MinSent != 50 || c.RemindEvery != 24*time.Hour {
		t.Fatalf("defaults: %+v", c)
	}
	t.Setenv("EMAIL_HEALTH_BOUNCE_ALERT_PCT", "5%")
	t.Setenv("EMAIL_HEALTH_COMPLAINT_ALERT_PCT", "0.3")
	t.Setenv("EMAIL_HEALTH_WINDOW", "24h")
	t.Setenv("EMAIL_HEALTH_MIN_SENT", "10")
	t.Setenv("EMAIL_HEALTH_REMIND_EVERY", "6h")
	c = emailHealthSettings()
	if c.BounceLimit != 0.05 || c.ComplaintLimit != 0.003 || c.Window != 24*time.Hour || c.MinSent != 10 || c.RemindEvery != 6*time.Hour || c.WindowHours != 24 {
		t.Fatalf("from env: %+v", c)
	}
	// Bad values fall back to the defaults rather than switching alerts off.
	t.Setenv("EMAIL_HEALTH_BOUNCE_ALERT_PCT", "abc")
	t.Setenv("EMAIL_HEALTH_COMPLAINT_ALERT_PCT", "0")
	t.Setenv("EMAIL_HEALTH_WINDOW", "1m")
	t.Setenv("EMAIL_HEALTH_MIN_SENT", "-3")
	t.Setenv("EMAIL_HEALTH_REMIND_EVERY", "forever")
	if c = emailHealthSettings(); c.BounceLimit != 0.02 || c.ComplaintLimit != 0.001 || c.Window != 7*24*time.Hour || c.MinSent != 50 || c.RemindEvery != 24*time.Hour {
		t.Fatalf("bad env should give defaults: %+v", c)
	}
}

func TestEmailHealthBreached(t *testing.T) {
	c := defaultEmailHealthConfig
	cases := []struct {
		sent  int
		rate  float64
		limit float64
		want  bool
	}{
		{100, 0.03, 0.02, true},
		{100, 0.02, 0.02, false}, // at the limit is not past it
		{49, 0.5, 0.02, false},   // too few sent to mean anything
		{50, 0.0011, 0.001, true},
		{0, 0, 0.02, false},
	}
	for _, tc := range cases {
		if got := emailHealthBreached(c, tc.sent, tc.rate, tc.limit); got != tc.want {
			t.Errorf("sent=%d rate=%v limit=%v: got %v", tc.sent, tc.rate, tc.limit, got)
		}
	}
}

func TestEmailHealthRange(t *testing.T) {
	now := colomboTime(t, "2026-12-26 10:00")
	since, until, period := emailHealthRange(httptest.NewRequest("GET", "/admin/emails/health", nil), now)
	if f := inSriLanka(since).Format("2006-01-02"); f != "2026-11-27" || inSriLanka(until).Format("2006-01-02") != "2026-12-27" || period != "day" {
		t.Errorf("default range %s..%s %s", f, inSriLanka(until).Format("2006-01-02"), period)
	}
	_, _, period = emailHealthRange(httptest.NewRequest("GET", "/admin/emails/health?days=90", nil), now)
	if period != "week" {
		t.Errorf("90 days should be by week, got %s", period)
	}
	since, until, _ = emailHealthRange(httptest.NewRequest("GET", "/admin/emails/health?from=2026-12-01&until=2026-12-03", nil), now)
	if inSriLanka(since).Format("2006-01-02") != "2026-12-01" || until.Sub(since) != 72*time.Hour {
		t.Errorf("from/until range %s..%s", since, until)
	}
	since, until, _ = emailHealthRange(httptest.NewRequest("GET", "/admin/emails/health?days=5000", nil), now)
	if until.Sub(since) > emailHealthMaxDays*24*time.Hour {
		t.Errorf("range not capped: %s", until.Sub(since))
	}
}

func TestEmailHealthAlertEmail(t *testing.T) {
	opened := colomboTime(t, "2026-12-26 09:15")
	a := postgres.EmailHealthAlert{ID: "eha_1", Metric: postgres.EmailHealthBounce, Threshold: 0.02, Rate: 0.0425, Sent: 400, Affected: 17,
		WindowSecs: int((7 * 24 * time.Hour).Seconds()), OpenedAt: opened}
	html := emailHealthAlertEmailHTML(a, defaultEmailHealthConfig, "https://admin.example/emails?tab=health")
	for _, want := range []string{"Email bounce rate is too high", "17 of the 400 emails", "4.25%", "2% limit", "last 7 days", "26 Dec 2026, 9:15 AM", "https://admin.example/emails?tab=health", "every 24 hours"} {
		if !strings.Contains(html, want) {
			t.Errorf("bounce email missing %q", want)
		}
	}
	a.Metric, a.Threshold, a.Rate, a.Affected = postgres.EmailHealthComplaint, 0.001, 0.005, 2
	html = emailHealthAlertEmailHTML(a, defaultEmailHealthConfig, "https://admin.example/emails?tab=health")
	if !strings.Contains(html, "spam complaint rate") || !strings.Contains(html, "marked as spam") || !strings.Contains(html, "0.5%") {
		t.Errorf("complaint email wording: %s", html)
	}
	if _, ok := emailCatalogByKey[emailOpsEmailHealth]; !ok {
		t.Errorf("%s is not in the email catalogue", emailOpsEmailHealth)
	}
	if !emailCanTurnOff(emailOpsEmailHealth) || emailQuietable(emailCategory(emailOpsEmailHealth)) {
		t.Error("the health alert should be switchable but never held by quiet hours")
	}
}

// insertHealthRows writes n email log rows for key created at `at` with
// the given status (sent_at set unless the status never reached the
// provider).
func insertHealthRows(t *testing.T, s *Server, dom, key, status string, n int, at time.Time) {
	t.Helper()
	ctx := context.Background()
	for i := 0; i < n; i++ {
		id := newID("eml")
		var sentAt *time.Time
		if status != postgres.EmailFailed && status != postgres.EmailSuppressed && status != postgres.EmailQueued {
			sentAt = &at
		}
		_, err := s.Store.Pool.Exec(ctx, `INSERT INTO email_messages
			(id, email_key, category, to_address, subject, idempotency_key, status, created_at, sent_at)
			VALUES ($1, $2, 'transactional', $3, 'S', $1, $4, $5, $6)`,
			id, key, fmt.Sprintf("p%d-%s@%s", i, status, dom), status, at, sentAt)
		mustOK(t, err)
	}
}

func clearEmailHealthAlerts(t *testing.T, s *Server) {
	t.Helper()
	clean := func() { _, _ = s.Store.Pool.Exec(context.Background(), `DELETE FROM email_health_alerts`) }
	clean()
	t.Cleanup(clean)
}

func countOpsHealthEmails(t *testing.T, s *Server, to string) int {
	t.Helper()
	var n int
	mustOK(t, s.Store.Pool.QueryRow(context.Background(),
		`SELECT count(*) FROM email_messages WHERE email_key = $1 AND to_address = $2`, emailOpsEmailHealth, to).Scan(&n))
	return n
}

// The check opens one alert per metric past its limit, emails ops once,
// reminds after EMAIL_HEALTH_REMIND_EVERY, and closes the alert (and the
// banner) once the rate falls back under.
func TestCheckEmailHealth(t *testing.T) {
	s, _, dom := emailTestServer(t)
	clearEmailHealthAlerts(t, s)
	ctx := context.Background()
	ops := "ops@" + dom
	s.OpsInbox = ops
	s.SuperAdminEmails = map[string]bool{"boss@" + dom: true}
	s.AdminAppURL = "https://admin.example"

	// A window in the past that nothing else writes to.
	base := time.Date(2001, 3, 10, 12, 0, 0, 0, time.UTC)
	insertHealthRows(t, s, dom, emailBookingConfirmed, postgres.EmailDelivered, 90, base.Add(-2*time.Hour))
	insertHealthRows(t, s, dom, emailBookingConfirmed, postgres.EmailBounced, 6, base.Add(-2*time.Hour))
	insertHealthRows(t, s, dom, emailVendorWeeklyReport, postgres.EmailComplained, 1, base.Add(-3*time.Hour))
	insertHealthRows(t, s, dom, emailVendorWeeklyReport, postgres.EmailSuppressed, 4, base.Add(-3*time.Hour))
	// 97 sent: bounce 6.2% (> 2%), complaints 1.03% (> 0.1%).

	mustOK(t, s.checkEmailHealth(ctx, base))
	open, err := s.Store.OpenEmailHealthAlerts(ctx)
	mustOK(t, err)
	if len(open) != 2 {
		t.Fatalf("open alerts = %d, want 2: %+v", len(open), open)
	}
	if open[0].Metric != postgres.EmailHealthBounce || open[0].Sent != 97 || open[0].Affected != 6 || open[0].NotifiedAt == nil {
		t.Errorf("bounce alert: %+v", open[0])
	}
	if open[1].Metric != postgres.EmailHealthComplaint || open[1].Affected != 1 {
		t.Errorf("complaint alert: %+v", open[1])
	}
	if n := countOpsHealthEmails(t, s, ops); n != 2 {
		t.Fatalf("ops inbox got %d alert emails, want 2 (one per metric)", n)
	}
	if n := countOpsHealthEmails(t, s, "boss@"+dom); n != 2 {
		t.Fatalf("super-admin got %d alert emails, want 2", n)
	}

	// The banner: one danger tile per open alert.
	items := s.emailHealthAttention(ctx)
	if len(items) != 2 || items[0].Tone != "danger" || items[0].Href != "/emails?tab=health" || !items[0].Bell ||
		!strings.Contains(items[0].Detail, "6.19%") || !strings.Contains(items[0].Detail, "last 7 days") {
		t.Fatalf("attention items: %+v", items)
	}

	// Running again within the reminder spacing sends nothing new and
	// keeps the same alert.
	mustOK(t, s.checkEmailHealth(ctx, base.Add(15*time.Minute)))
	if n := countOpsHealthEmails(t, s, ops); n != 2 {
		t.Errorf("second pass sent more alert emails: %d", n)
	}
	again, err := s.Store.OpenEmailHealthAlerts(ctx)
	mustOK(t, err)
	if len(again) != 2 || again[0].ID != open[0].ID {
		t.Errorf("alert should stay the same row: %+v", again)
	}

	// A day on, still bad: a reminder.
	mustOK(t, s.checkEmailHealth(ctx, base.Add(25*time.Hour)))
	if n := countOpsHealthEmails(t, s, ops); n != 4 {
		t.Errorf("after a day ops should have a reminder per metric, got %d emails", n)
	}

	// More good mail dilutes the bounces under 2% but complaints stay over.
	insertHealthRows(t, s, dom, emailBookingConfirmed, postgres.EmailDelivered, 300, base.Add(25*time.Hour))
	mustOK(t, s.checkEmailHealth(ctx, base.Add(26*time.Hour)))
	open, err = s.Store.OpenEmailHealthAlerts(ctx)
	mustOK(t, err)
	if len(open) != 1 || open[0].Metric != postgres.EmailHealthComplaint {
		t.Fatalf("only the complaint alert should be open: %+v", open)
	}
	recent, err := s.Store.RecentEmailHealthAlerts(ctx, 10)
	mustOK(t, err)
	resolved := 0
	for _, a := range recent {
		if a.Metric == postgres.EmailHealthBounce && a.ResolvedAt != nil && a.PeakRate > 0.06 {
			resolved++
		}
	}
	if resolved != 1 {
		t.Errorf("the bounce alert should be resolved with its peak kept: %+v", recent)
	}

	// Bounces back over the limit soon after: a new alert row, but no new
	// email while the last one is under a day old.
	insertHealthRows(t, s, dom, emailBookingConfirmed, postgres.EmailBounced, 20, base.Add(26*time.Hour))
	mustOK(t, s.checkEmailHealth(ctx, base.Add(27*time.Hour)))
	open, err = s.Store.OpenEmailHealthAlerts(ctx)
	mustOK(t, err)
	if len(open) != 2 {
		t.Fatalf("bounce alert should open again: %+v", open)
	}
	if n := countOpsHealthEmails(t, s, ops); n != 4 {
		t.Errorf("a re-opened alert inside the reminder spacing shouldn't email again, got %d", n)
	}

	// The window moves past all of it: everything closes.
	mustOK(t, s.checkEmailHealth(ctx, base.Add(30*24*time.Hour)))
	if open, err = s.Store.OpenEmailHealthAlerts(ctx); err != nil || len(open) != 0 {
		t.Fatalf("alerts should close once the window is clear: %+v %v", open, err)
	}
	if items := s.emailHealthAttention(ctx); len(items) != 0 {
		t.Errorf("banner should go away: %+v", items)
	}
}

// The report counts by type and by day over the chosen Sri Lankan dates.
func TestAdminEmailHealthReport(t *testing.T) {
	s, _, dom := emailTestServer(t)
	clearEmailHealthAlerts(t, s)
	day1 := colomboTime(t, "2011-06-04 10:00")
	day2 := colomboTime(t, "2011-06-05 23:30")
	insertHealthRows(t, s, dom, emailBookingConfirmed, postgres.EmailDelivered, 8, day1)
	insertHealthRows(t, s, dom, emailBookingConfirmed, postgres.EmailBounced, 2, day1)
	insertHealthRows(t, s, dom, emailVendorWeeklyReport, postgres.EmailComplained, 1, day2)
	insertHealthRows(t, s, dom, emailVendorWeeklyReport, postgres.EmailFailed, 3, day2)

	rec := httptest.NewRecorder()
	s.handleAdminEmailHealth(rec, httptest.NewRequest("GET", "/admin/emails/health?from=2011-06-04&until=2011-06-05", nil))
	if rec.Code != 200 {
		t.Fatalf("status %d: %s", rec.Code, rec.Body)
	}
	var resp adminEmailHealth
	mustOK(t, json.Unmarshal(rec.Body.Bytes(), &resp))
	if resp.From != "2011-06-04" || resp.Until != "2011-06-05" || resp.Period != "day" {
		t.Errorf("range %s..%s %s", resp.From, resp.Until, resp.Period)
	}
	tot := resp.Totals
	if tot.Total != 14 || tot.Sent != 11 || tot.Delivered != 9 || tot.Bounced != 2 || tot.Complained != 1 || tot.Failed != 3 {
		t.Errorf("totals %+v", tot)
	}
	if len(resp.ByType) != 2 || resp.ByType[0].Key != emailBookingConfirmed || resp.ByType[0].BounceRate != 0.2 ||
		resp.ByType[0].About != "Booking confirmed" || resp.ByType[1].ComplaintRate != 1 {
		t.Errorf("by type %+v", resp.ByType)
	}
	// 23:30 in Colombo on the 5th is still the 5th, though it's the 5th
	// 18:00 UTC.
	if len(resp.ByPeriod) != 2 || resp.ByPeriod[0].Start != "2011-06-04" || resp.ByPeriod[0].Sent != 10 ||
		resp.ByPeriod[1].Start != "2011-06-05" || resp.ByPeriod[1].Total != 4 {
		t.Errorf("by period %+v", resp.ByPeriod)
	}
	if resp.Limits.BounceLimit != 0.02 || resp.Limits.WindowHours != 168 || resp.Provider != "fake" {
		t.Errorf("limits %+v provider %q", resp.Limits, resp.Provider)
	}
}
