package httpapi

// Email health metrics and alerts (email plan E15, Command Center >
// Emails > Health).
//
// GET /admin/emails/health (email.view) reports sent, delivered, bounce
// and complaint rates for a date range, by email type and by day or
// week, with the alert limits and any open alerts.
//
// The email_health scheduled task (worker) works the two rates out over a
// rolling window. When one passes its limit it opens an alert, emails the
// ops inbox and super-admins, and the Command Center shows a banner (the
// dashboard's Needs attention, the bell, the Emails page) until the rate
// falls back under. Mailbox providers start sending a domain's mail to
// spam, or refusing it, at around these rates, so this is the early
// warning.
//
// The limits are environment settings with sane defaults:
//
//	EMAIL_HEALTH_BOUNCE_ALERT_PCT     2    bounce rate that raises an alert (%)
//	EMAIL_HEALTH_COMPLAINT_ALERT_PCT  0.1  spam complaint rate that raises an alert (%)
//	EMAIL_HEALTH_WINDOW               168h rolling window the rates are measured over
//	EMAIL_HEALTH_MIN_SENT             50   fewest sent emails in the window before alerting
//	EMAIL_HEALTH_REMIND_EVERY         24h  how often ops is emailed again while an alert stays open
//
// How often the check runs is the task's interval (JOB_INTERVAL_EMAIL_HEALTH,
// or Background jobs in the admin panel).

import (
	"context"
	"fmt"
	"log"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/spotto/server/internal/brand"
	"github.com/spotto/server/internal/mail"
	"github.com/spotto/server/internal/store/postgres"
)

const (
	emailHealthTask     = "email_health"
	emailHealthInterval = 15 * time.Minute

	emailOpsEmailHealth = "ops.email_health_alert"
)

// emailHealthConfig is the alert limits, read from the environment on each
// check so a changed setting needs only a restart of the worker.
type emailHealthConfig struct {
	BounceLimit    float64       `json:"bounceLimit"`    // fraction, 0.02 = 2%
	ComplaintLimit float64       `json:"complaintLimit"` // fraction, 0.001 = 0.1%
	Window         time.Duration `json:"-"`
	WindowHours    float64       `json:"windowHours"`
	MinSent        int           `json:"minSent"`
	RemindEvery    time.Duration `json:"-"`
	RemindHours    float64       `json:"remindHours"`
}

var defaultEmailHealthConfig = emailHealthConfig{
	BounceLimit:    0.02,
	ComplaintLimit: 0.001,
	Window:         7 * 24 * time.Hour,
	MinSent:        50,
	RemindEvery:    24 * time.Hour,
}

func envPercentSetting(name string, def float64) float64 {
	raw := strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(os.Getenv(name)), "%"))
	if raw == "" {
		return def
	}
	v, err := strconv.ParseFloat(raw, 64)
	if err != nil || v <= 0 || v >= 100 {
		log.Printf("email health: ignoring %s=%q (want a percentage between 0 and 100)", name, raw)
		return def
	}
	return v / 100
}

func envDurationBetween(name string, def, min, max time.Duration) time.Duration {
	raw := strings.TrimSpace(os.Getenv(name))
	if raw == "" {
		return def
	}
	d, err := time.ParseDuration(raw)
	if err != nil || d < min || d > max {
		log.Printf("email health: ignoring %s=%q (want a Go duration from %s to %s)", name, raw, min, max)
		return def
	}
	return d
}

func emailHealthSettings() emailHealthConfig {
	d := defaultEmailHealthConfig
	c := emailHealthConfig{
		BounceLimit:    envPercentSetting("EMAIL_HEALTH_BOUNCE_ALERT_PCT", d.BounceLimit),
		ComplaintLimit: envPercentSetting("EMAIL_HEALTH_COMPLAINT_ALERT_PCT", d.ComplaintLimit),
		Window:         envDurationBetween("EMAIL_HEALTH_WINDOW", d.Window, time.Hour, 90*24*time.Hour),
		MinSent:        envPositiveInt("EMAIL_HEALTH_MIN_SENT", d.MinSent),
		RemindEvery:    envDurationBetween("EMAIL_HEALTH_REMIND_EVERY", d.RemindEvery, time.Hour, 30*24*time.Hour),
	}
	c.WindowHours = c.Window.Hours()
	c.RemindHours = c.RemindEvery.Hours()
	return c
}

// limit returns the limit for a metric.
func (c emailHealthConfig) limit(metric string) float64 {
	if metric == postgres.EmailHealthComplaint {
		return c.ComplaintLimit
	}
	return c.BounceLimit
}

// emailHealthReading picks one metric's numbers out of the window's stats.
func emailHealthReading(st postgres.EmailHealthStats, metric string) (rate float64, affected int) {
	if metric == postgres.EmailHealthComplaint {
		return st.ComplaintRate, st.Complained
	}
	return st.BounceRate, st.Bounced
}

// emailHealthBreached reports whether a rate passed its limit, with enough
// email sent for the rate to mean something.
func emailHealthBreached(c emailHealthConfig, sent int, rate, limit float64) bool {
	return sent >= c.MinSent && rate > limit
}

func (s *Server) runEmailHealthCheck(ctx context.Context) error {
	return s.checkEmailHealth(ctx, time.Now())
}

// checkEmailHealth is one pass of the email_health task at now. It is safe
// to run twice: the open alert per metric is a unique row, and the
// reminder spacing comes from the stored notified_at.
func (s *Server) checkEmailHealth(ctx context.Context, now time.Time) error {
	cfg := emailHealthSettings()
	st, err := s.Store.EmailHealthTotals(ctx, now.Add(-cfg.Window), now)
	if err != nil {
		return fmt.Errorf("email health: totals: %w", err)
	}
	for _, metric := range []string{postgres.EmailHealthBounce, postgres.EmailHealthComplaint} {
		rate, affected := emailHealthReading(st, metric)
		limit := cfg.limit(metric)
		if !emailHealthBreached(cfg, st.Sent, rate, limit) {
			resolved, err := s.Store.ResolveEmailHealthAlert(ctx, metric, rate, st.Sent, affected, now)
			if err != nil {
				return fmt.Errorf("email health: resolve %s: %w", metric, err)
			}
			if resolved {
				log.Printf("email health: %s rate back to %.2f%% (limit %.2f%%), alert closed", metric, rate*100, limit*100)
			}
			continue
		}
		a, opened, err := s.Store.RecordEmailHealthBreach(ctx, postgres.EmailHealthReading{
			Metric: metric, Threshold: limit, Rate: rate, Sent: st.Sent, Affected: affected, Window: cfg.Window, At: now,
		})
		if err != nil {
			return fmt.Errorf("email health: record %s: %w", metric, err)
		}
		if opened {
			log.Printf("email health: ALERT %s rate %.2f%% over the last %s (limit %.2f%%, %d of %d sent)",
				metric, rate*100, cfg.Window, limit*100, affected, st.Sent)
		}
		last, err := s.Store.LastEmailHealthNotice(ctx, metric)
		if err != nil {
			return fmt.Errorf("email health: last notice %s: %w", metric, err)
		}
		if !last.IsZero() && now.Sub(last) < cfg.RemindEvery {
			continue
		}
		s.notifyEmailHealth(ctx, a, cfg, now)
		if err := s.Store.MarkEmailHealthAlertNotified(ctx, a.ID, now); err != nil {
			return fmt.Errorf("email health: mark notified %s: %w", a.ID, err)
		}
	}
	return nil
}

// notifyEmailHealth emails the ops inbox and super-admins about an alert.
func (s *Server) notifyEmailHealth(ctx context.Context, a postgres.EmailHealthAlert, cfg emailHealthConfig, now time.Time) {
	subject := fmt.Sprintf("[%s Ops] %s is %s (limit %s)", brand.Name, emailHealthMetricName(a.Metric), pct(a.Rate), pct(a.Threshold))
	html := emailHealthAlertEmailHTML(a, cfg, strings.TrimRight(s.AdminAppURL, "/")+"/emails?tab=health")
	round := strconv.FormatInt(now.Unix(), 10)
	for _, to := range s.opsRecipients() {
		_ = s.queueEmail(ctx, outEmail{Key: emailOpsEmailHealth, To: to, Subject: subject, HTML: html,
			IdempotencyKey: emailOpsEmailHealth + ":" + a.ID + ":" + round + ":" + to})
	}
}

func emailHealthMetricName(metric string) string {
	if metric == postgres.EmailHealthComplaint {
		return "Email spam complaint rate"
	}
	return "Email bounce rate"
}

// pct formats a fraction as a percentage with as many decimals as small
// rates need (2%, 0.1%, 0.25%).
func pct(f float64) string {
	s := strconv.FormatFloat(f*100, 'f', 2, 64)
	s = strings.TrimRight(strings.TrimRight(s, "0"), ".")
	return s + "%"
}

// windowText says a window the way people do: "7 days", "24 hours".
func windowText(d time.Duration) string {
	if d >= 48*time.Hour && d%(24*time.Hour) == 0 {
		return fmt.Sprintf("%d days", int(d/(24*time.Hour)))
	}
	h := d.Hours()
	if h == 1 {
		return "hour"
	}
	return strconv.FormatFloat(h, 'f', -1, 64) + " hours"
}

func emailHealthAlertEmailHTML(a postgres.EmailHealthAlert, cfg emailHealthConfig, healthURL string) string {
	window := windowText(time.Duration(a.WindowSecs) * time.Second)
	what, advice := "bounced", "Check the Health tab for the email type with the most bounces. A sudden jump usually means a bad import or a typo-prone sign-up form; hard-bounced addresses are already on the suppression list, so the rate falls as the window moves on."
	if a.Metric == postgres.EmailHealthComplaint {
		what, advice = "were marked as spam", "Check the Health tab for the email type people mark as spam. Make sure it is something they asked for, that it says why they get it, and that the unsubscribe link works. Those addresses are already on the suppression list."
	}
	return renderEmail(mail.Email{
		Preheader: fmt.Sprintf("%s of emails %s in the last %s. Mailbox providers may start blocking the domain.", pct(a.Rate), what, window),
		Title:     emailHealthMetricName(a.Metric) + " is too high",
		Intro: []string{
			fmt.Sprintf("%d of the %d emails %s sent in the last %s %s: %s, over the %s limit.", a.Affected, a.Sent, brand.Name, window, what, pct(a.Rate), pct(a.Threshold)),
			"Gmail, Outlook and other mailbox providers start sending a domain's mail to spam, or refusing it, at rates like this. Password resets and booking emails would stop arriving.",
			advice,
		},
		Details: []mail.Detail{
			{Label: "Rate", Value: pct(a.Rate)},
			{Label: "Limit", Value: pct(a.Threshold)},
			{Label: "Window", Value: "Last " + window},
			{Label: "Emails sent", Value: strconv.Itoa(a.Sent)},
			{Label: strings.ToUpper(what[:1]) + what[1:], Value: strconv.Itoa(a.Affected)},
			{Label: "Alert since", Value: inSriLanka(a.OpenedAt).Format("2 Jan 2006, 3:04 PM") + " (Sri Lanka)"},
		},
		Button: mail.Button{Label: "Open email health", URL: healthURL},
		Note:   fmt.Sprintf("You'll get a reminder every %s while the rate stays over the limit. The banner in the Command Center goes away by itself once it falls back under.", windowText(cfg.RemindEvery)),
		Footer: "You're receiving this because you're a " + brand.Name + " super-admin or the ops inbox.",
	})
}

// ---- admin report ----

type adminEmailHealthKey struct {
	postgres.EmailHealthKeyStats
	About string `json:"about"`
}

type adminEmailHealth struct {
	From     string                            `json:"from"`  // first day, Sri Lanka
	Until    string                            `json:"until"` // last day, Sri Lanka
	Period   string                            `json:"period"`
	Totals   postgres.EmailHealthStats         `json:"totals"`
	ByType   []adminEmailHealthKey             `json:"byType"`
	ByPeriod []postgres.EmailHealthPeriodStats `json:"byPeriod"`
	// Window is the rolling window the alerts watch, as of now.
	Window   postgres.EmailHealthStats   `json:"window"`
	Limits   emailHealthConfig           `json:"limits"`
	Open     []postgres.EmailHealthAlert `json:"open"`
	Recent   []postgres.EmailHealthAlert `json:"recent"`
	Provider string                      `json:"provider"`
}

// emailHealthMaxDays caps the report's range.
const emailHealthMaxDays = 366

// emailHealthRange reads ?days= (default 30) or ?from=&until= (Sri Lankan
// dates, until inclusive). Ranges over 31 days are reported by week.
func emailHealthRange(r *http.Request, now time.Time) (since, until time.Time, period string) {
	q := r.URL.Query()
	today := inSriLanka(now)
	todayStart := time.Date(today.Year(), today.Month(), today.Day(), 0, 0, 0, 0, sriLankaLocation)
	until = todayStart.AddDate(0, 0, 1)
	days := 30
	if n, err := strconv.Atoi(q.Get("days")); err == nil && n >= 1 {
		days = n
	}
	if days > emailHealthMaxDays {
		days = emailHealthMaxDays
	}
	since = until.AddDate(0, 0, -days)
	if d, err := parseLocalDate(q.Get("until")); err == nil {
		until = d.AddDate(0, 0, 1)
		since = until.AddDate(0, 0, -days)
	}
	if d, err := parseLocalDate(q.Get("from")); err == nil && d.Before(until) {
		since = d
	}
	if until.Sub(since) > emailHealthMaxDays*24*time.Hour {
		since = until.AddDate(0, 0, -emailHealthMaxDays)
	}
	period = "day"
	if until.Sub(since) > 31*24*time.Hour {
		period = "week"
	}
	return since, until, period
}

func (s *Server) handleAdminEmailHealth(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	now := time.Now()
	since, until, period := emailHealthRange(r, now)
	cfg := emailHealthSettings()
	resp := adminEmailHealth{
		From:   since.Format("2006-01-02"),
		Until:  until.AddDate(0, 0, -1).Format("2006-01-02"),
		Period: period,
		Limits: cfg,
	}
	if s.Mail != nil {
		resp.Provider = s.Mail.Provider()
	}
	keys, err := s.Store.EmailHealthByKey(ctx, since, until)
	if err != nil {
		storeErr(w, err)
		return
	}
	resp.ByType = make([]adminEmailHealthKey, 0, len(keys))
	for _, k := range keys {
		resp.Totals.Add(k.EmailHealthStats)
		about := k.Key
		if kind, ok := emailCatalogByKey[k.Key]; ok {
			about = kind.About
		}
		resp.ByType = append(resp.ByType, adminEmailHealthKey{EmailHealthKeyStats: k, About: about})
	}
	if resp.ByPeriod, err = s.Store.EmailHealthByPeriod(ctx, since, until, period); err != nil {
		storeErr(w, err)
		return
	}
	if resp.Window, err = s.Store.EmailHealthTotals(ctx, now.Add(-cfg.Window), now); err != nil {
		storeErr(w, err)
		return
	}
	if resp.Open, err = s.Store.OpenEmailHealthAlerts(ctx); err != nil {
		storeErr(w, err)
		return
	}
	if resp.Recent, err = s.Store.RecentEmailHealthAlerts(ctx, 10); err != nil {
		storeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, resp)
}

// registerEmailHealthRoutes adds the admin route; called from the admin
// group in server.go.
func (s *Server) registerEmailHealthRoutes(r chi.Router) {
	r.With(s.RequireAdminPermission(PermEmailView, PermEmailManage)).Get("/admin/emails/health", s.handleAdminEmailHealth)
}

// emailHealthAttention is the Needs attention tile (and bell entry) for
// each open alert, for admins who can see the email log.
func (s *Server) emailHealthAttention(ctx context.Context) []opsAttentionItem {
	open, err := s.Store.OpenEmailHealthAlerts(ctx)
	if err != nil {
		log.Printf("ops attention: email health: %v", err)
		return nil
	}
	out := make([]opsAttentionItem, 0, len(open))
	for _, a := range open {
		what := "bounced"
		if a.Metric == postgres.EmailHealthComplaint {
			what = "were marked as spam"
		}
		out = append(out, opsAttentionItem{
			ID: "email-health-" + a.Metric, Label: emailHealthMetricName(a.Metric) + " is too high", Count: a.Affected, Tone: "danger",
			Detail: fmt.Sprintf("%s of %d emails in the last %s %s (limit %s). Mailbox providers may start blocking the domain.",
				pct(a.Rate), a.Sent, windowText(time.Duration(a.WindowSecs)*time.Second), what, pct(a.Threshold)),
			Href: "/emails?tab=health", At: atPtr(a.OpenedAt), Bell: true, icon: "Mail",
		})
	}
	return out
}
