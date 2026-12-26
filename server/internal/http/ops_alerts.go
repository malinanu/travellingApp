package httpapi

// Internal alerts (background jobs plan BG15).
//
// The uptime monitor covers "the site is down"; this covers "something is
// quietly failing". The scheduled task ops_alerts (every 5 minutes,
// JOB_INTERVAL_OPS_ALERTS) checks seven things and tells the team through
// one alert channel: an email to the ops recipients and a Telegram message
// to the ops chat.
//
//   job_failures    a job gave up after its retries, a scheduled task failed
//                   3 times in a row or stopped running on time, or a queue
//                   is backed up (the job-health problems, job_health.go)
//   outbox_failed   outbox events gave up after their retries
//   webhook_spike   many payment webhooks refused in a short window
//   payout_run      an automatic payout run has drafts ready, vendors
//                   waiting on bank details, or failed (payout_runs.go)
//   fx_stale        a gateway's exchange rate is about to go stale, or none
//                   is set (fx_refresh.go)
//   phone_failures  many SMS or WhatsApp sends failed (codes included)
//   reel_cookies    the Instagram session for reel extraction is dead or
//                   about to expire (reel_queue.go)
//
// Admins switch each alert, and each channel, on or off on the Background
// jobs page (ops_alert_settings, migration 175). A problem is announced
// once when it starts, again when something new joins it (another failed
// job, another payout run), and, for problems that persist rather than
// happen once, again every OPS_ALERT_REPEAT while it lasts
// (ops_alert_state). Nothing is sent when a problem clears.
//
// A worker that is down can't report itself: that case is for the uptime
// monitor polling /readyz/jobs.
//
// Settings (env, all optional):
//   OPS_ALERT_EMAILS               comma-separated recipients (default: super-admins and EMAIL_OPS_INBOX)
//   OPS_ALERT_TELEGRAM_BOT_TOKEN   Telegram bot token (no Telegram without it)
//   OPS_ALERT_TELEGRAM_CHAT_ID     chat, group or channel id the bot posts to
//   OPS_ALERT_REPEAT               repeat a lasting problem this often (default 6h, at least 15m)
//   OPS_ALERT_JOB_LOOKBACK         jobs that gave up within this count (default 1h)
//   OPS_ALERT_WEBHOOK_REJECTIONS   refused payment webhooks that make a spike (default 5)
//   OPS_ALERT_WEBHOOK_WINDOW       ... within this window (default 1h)
//   OPS_ALERT_PHONE_FAILURES       failed SMS/WhatsApp sends that make an alert (default 5)
//   OPS_ALERT_PHONE_WINDOW         ... within this window (default 1h)
//   OPS_ALERT_FX_WARN              alert when a rate goes stale within this (default 24h)
//   OPS_ALERT_PAYOUT_LOOKBACK      payout runs that finished within this count (default 24h)

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/spotto/server/internal/brand"
	"github.com/spotto/server/internal/domain"
	"github.com/spotto/server/internal/mail"
	"github.com/spotto/server/internal/store/postgres"
)

const (
	opsAlertsTask     = "ops_alerts"
	opsAlertsInterval = 5 * time.Minute

	// emailOpsAlert is the catalogue key the alert emails are logged under.
	emailOpsAlert = "ops.internal_alert"

	// PermJobsAlerts lets an admin switch alerts and channels and send a
	// test alert. Seeing them needs only PermJobsView.
	PermJobsAlerts = "jobs.alerts"

	opsChannelEmail    = "channel.email"
	opsChannelTelegram = "channel.telegram"

	// opsAlertMaxLines caps the lines in one alert; the rest are counted.
	opsAlertMaxLines = 10
	// telegramMaxText is under Telegram's 4096-character message limit.
	telegramMaxText = 4000
)

// Alert keys.
const (
	opsAlertJobFailures   = "job_failures"
	opsAlertOutboxFailed  = "outbox_failed"
	opsAlertWebhookSpike  = "webhook_spike"
	opsAlertPayoutRun     = "payout_run"
	opsAlertFxStale       = "fx_stale"
	opsAlertPhoneFailures = "phone_failures"
	opsAlertReelCookies   = "reel_cookies"
)

// opsAlertDef is one alert admins can switch on or off. Repeats is true for
// a lasting condition (announced again every OPS_ALERT_REPEAT while it
// lasts) and false for events (announced once each).
type opsAlertDef struct {
	Key     string
	Label   string
	About   string
	Repeats bool
}

var opsAlertDefs = []opsAlertDef{
	{opsAlertJobFailures, "Background job failures", "A job gave up after its retries, a scheduled task failed 3 times in a row or stopped running on time, or a queue is backed up.", true},
	{opsAlertOutboxFailed, "Event outbox failures", "Outbox events gave up after their retries.", false},
	{opsAlertWebhookSpike, "Rejected payment webhooks", "A spike of payment gateway callbacks refused (bad signature or unknown order).", true},
	{opsAlertPayoutRun, "Payout runs", "An automatic payout run has drafts ready, vendors waiting on bank details, or failed.", false},
	{opsAlertFxStale, "Exchange rates going stale", "A gateway's exchange rate is about to go stale, or none is set.", true},
	{opsAlertPhoneFailures, "SMS and WhatsApp failures", "Many SMS or WhatsApp sends failed, verification codes included.", true},
	{opsAlertReelCookies, "Instagram reel cookies", "The Instagram session used to read saved reels is dead or about to expire.", true},
}

func opsAlertDefByKey(key string) (opsAlertDef, bool) {
	for _, d := range opsAlertDefs {
		if d.Key == key {
			return d, true
		}
	}
	return opsAlertDef{}, false
}

// ---- settings ----

// opsAlertConfig holds the env settings.
type opsAlertConfig struct {
	emails         []string
	telegramToken  string
	telegramChat   string
	repeat         time.Duration
	jobLookback    time.Duration
	webhookCount   int
	webhookWindow  time.Duration
	phoneCount     int
	phoneWindow    time.Duration
	fxWarn         time.Duration
	payoutLookback time.Duration
}

func opsEnvDuration(getenv func(string) string, key string, def, min time.Duration) time.Duration {
	raw := strings.TrimSpace(getenv(key))
	if raw == "" {
		return def
	}
	d, err := time.ParseDuration(raw)
	if err != nil || d < min {
		log.Printf("ops alerts: ignoring %s=%q (want a Go duration of at least %s)", key, raw, min)
		return def
	}
	return d
}

func opsEnvInt(getenv func(string) string, key string, def, min int) int {
	raw := strings.TrimSpace(getenv(key))
	if raw == "" {
		return def
	}
	n, err := strconv.Atoi(raw)
	if err != nil || n < min {
		log.Printf("ops alerts: ignoring %s=%q (want a whole number of at least %d)", key, raw, min)
		return def
	}
	return n
}

func opsAlertConfigFromEnv(getenv func(string) string) opsAlertConfig {
	c := opsAlertConfig{
		telegramToken:  strings.TrimSpace(getenv("OPS_ALERT_TELEGRAM_BOT_TOKEN")),
		telegramChat:   strings.TrimSpace(getenv("OPS_ALERT_TELEGRAM_CHAT_ID")),
		repeat:         opsEnvDuration(getenv, "OPS_ALERT_REPEAT", 6*time.Hour, 15*time.Minute),
		jobLookback:    opsEnvDuration(getenv, "OPS_ALERT_JOB_LOOKBACK", time.Hour, 5*time.Minute),
		webhookCount:   opsEnvInt(getenv, "OPS_ALERT_WEBHOOK_REJECTIONS", 5, 1),
		webhookWindow:  opsEnvDuration(getenv, "OPS_ALERT_WEBHOOK_WINDOW", time.Hour, 5*time.Minute),
		phoneCount:     opsEnvInt(getenv, "OPS_ALERT_PHONE_FAILURES", 5, 1),
		phoneWindow:    opsEnvDuration(getenv, "OPS_ALERT_PHONE_WINDOW", time.Hour, 5*time.Minute),
		fxWarn:         opsEnvDuration(getenv, "OPS_ALERT_FX_WARN", 24*time.Hour, time.Hour),
		payoutLookback: opsEnvDuration(getenv, "OPS_ALERT_PAYOUT_LOOKBACK", 24*time.Hour, time.Hour),
	}
	seen := map[string]bool{}
	for _, a := range strings.Split(getenv("OPS_ALERT_EMAILS"), ",") {
		a = strings.ToLower(strings.TrimSpace(a))
		if a != "" && strings.Contains(a, "@") && !seen[a] {
			seen[a] = true
			c.emails = append(c.emails, a)
		}
	}
	return c
}

func (c opsAlertConfig) telegramConfigured() bool {
	return c.telegramToken != "" && c.telegramChat != ""
}

// opsAlertRecipients is who gets alert emails: OPS_ALERT_EMAILS, else the
// super-admins and the ops inbox.
func (s *Server) opsAlertRecipients(cfg opsAlertConfig) []string {
	if len(cfg.emails) > 0 {
		return cfg.emails
	}
	return s.opsRecipients()
}

// opsAlertSwitches reads the admin's switches; a read failure means every
// alert and channel is on, so a database hiccup never silences alerts.
func (s *Server) opsAlertSwitches(ctx context.Context) map[string]bool {
	sw, err := s.Store.OpsAlertSettings(ctx)
	if err != nil {
		log.Printf("ops alerts: read settings, using defaults: %v", err)
		return map[string]bool{}
	}
	return sw
}

// opsSwitchOn: a key with no row is on.
func opsSwitchOn(sw map[string]bool, key string) bool {
	on, ok := sw[key]
	return !ok || on
}

// ---- findings ----

// opsFinding is what one check found. Items are stable keys of the things
// that are wrong, so a new one can be told from one already announced.
type opsFinding struct {
	Active bool
	Items  []string
	Title  string
	Lines  []string
	Href   string // admin page path
}

func capLines(lines []string) []string {
	if len(lines) <= opsAlertMaxLines {
		return lines
	}
	out := append([]string{}, lines[:opsAlertMaxLines]...)
	return append(out, fmt.Sprintf("…and %d more.", len(lines)-opsAlertMaxLines))
}

func clip(s string, n int) string {
	s = strings.TrimSpace(s)
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n]) + "…"
}

// problemSubject is the task or queue a job-health problem is about: the
// first word of its detail ("holiday_check failed 3 times…").
func problemSubject(detail string) string {
	if f := strings.Fields(detail); len(f) > 0 {
		if f[0] == "queue" && len(f) > 1 {
			return strings.TrimSuffix(f[1], ":")
		}
		return f[0]
	}
	return ""
}

// jobFailuresFinding: job-health problems (the reel cookie ones have their
// own alert) and jobs that gave up within lookback. Jobs a worker stopped
// as hopeless (cancelled) are expected outcomes and left out.
func jobFailuresFinding(problems []JobProblemReport, jobs []postgres.JobProblem, now time.Time, lookback time.Duration) opsFinding {
	f := opsFinding{Title: "Background jobs are failing", Href: "/system/jobs"}
	var lines []string
	for _, p := range problems {
		if p.Code == problemReelCookiesDead || p.Code == problemReelCookiesExpire {
			continue
		}
		f.Items = append(f.Items, p.Code+":"+problemSubject(p.Detail))
		lines = append(lines, p.Detail)
	}
	for _, j := range jobs {
		if j.State != "discarded" || now.Sub(j.At) > lookback {
			continue
		}
		name := j.Kind
		if j.Task != "" {
			name += " · " + j.Task
		}
		f.Items = append(f.Items, "job:"+strconv.FormatInt(j.ID, 10))
		line := fmt.Sprintf("%s gave up after %d tries", name, j.Attempt)
		if j.LastError != "" {
			line += ": " + clip(j.LastError, 200)
		}
		lines = append(lines, line)
	}
	f.Active = len(f.Items) > 0
	f.Lines = capLines(lines)
	return f
}

func outboxFinding(r postgres.OpsAlertReadings) opsFinding {
	f := opsFinding{Title: "Event outbox events failed", Href: "/system/jobs"}
	if r.OutboxFailed == 0 {
		return f
	}
	f.Active = true
	// A newer failure changes the key, so it is announced; the same ones aren't.
	f.Items = []string{"outbox:" + strconv.FormatInt(r.OutboxLatest.Unix(), 10)}
	f.Lines = []string{countPhrase(r.OutboxFailed, "outbox event gave up after its retries", "outbox events gave up after their retries") +
		". Requeue them on the Background jobs page once the cause is fixed."}
	return f
}

func webhookSpikeFinding(r postgres.OpsAlertReadings, cfg opsAlertConfig) opsFinding {
	f := opsFinding{Title: "Payment webhooks are being rejected", Href: "/finance"}
	if r.WebhookRejections < cfg.webhookCount {
		return f
	}
	f.Active = true
	f.Items = []string{"spike"}
	f.Lines = []string{
		fmt.Sprintf("%s refused in the last %s (alert at %d).",
			countPhrase(r.WebhookRejections, "payment webhook was", "payment webhooks were"), shortDuration(cfg.webhookWindow), cfg.webhookCount),
		"Payments may be going through at the gateway without reaching " + brand.Name + ". Check the gateway's signature secret and the rejected webhooks list in Finance.",
	}
	return f
}

func phoneFailuresFinding(r postgres.OpsAlertReadings, cfg opsAlertConfig) opsFinding {
	f := opsFinding{Title: "SMS and WhatsApp sends are failing", Href: "/system"}
	total := r.SMSFailed + r.WhatsAppFailed
	if total < cfg.phoneCount {
		return f
	}
	f.Active = true
	f.Items = []string{"spike"}
	f.Lines = []string{
		fmt.Sprintf("%d SMS and %d WhatsApp sends failed in the last %s (alert at %d).",
			r.SMSFailed, r.WhatsAppFailed, shortDuration(cfg.phoneWindow), cfg.phoneCount),
		"People may not be getting their verification codes. Check the text.lk balance and API key, and the WhatsApp settings.",
	}
	return f
}

// payoutRunFinding: automatic runs (newest first) that finished within
// lookback and need finance: failed or interrupted, or drafts ready or
// vendors waiting on bank details. Runs an admin started by hand are left
// out; the admin saw the result.
func payoutRunFinding(runs []postgres.PayoutRun, now time.Time, lookback time.Duration) opsFinding {
	f := opsFinding{Title: "Payout run needs finance", Href: "/payouts"}
	var lines []string
	failed := false
	for _, r := range runs {
		if r.Trigger == postgres.PayoutTriggerManual || r.FinishedAt == nil || now.Sub(*r.FinishedAt) > lookback {
			continue
		}
		week := payoutRunWeek(r)
		switch {
		case r.Status == postgres.PayoutRunFailed:
			failed = true
			line := fmt.Sprintf("Payout run for the week of %s failed (attempt %d)", week, r.Attempt)
			if r.Error != "" {
				line += ": " + clip(r.Error, 200)
			}
			lines = append(lines, line+". Nothing was sent to any bank.")
		case r.Status == postgres.PayoutRunSucceeded && (r.DraftedCount > 0 || r.NoAccountCount > 0):
			line := fmt.Sprintf("Payout run for the week of %s drafted %d payout(s), %s in total, ready to approve", week, r.DraftedCount, formatLKR(r.DraftedTotalMinor))
			if r.NoAccountCount > 0 {
				line += fmt.Sprintf("; %d vendor(s) are waiting on bank details", r.NoAccountCount)
			}
			lines = append(lines, line+".")
		default:
			continue
		}
		f.Items = append(f.Items, "payout:"+r.ID+":"+r.Status)
	}
	if failed {
		f.Title = "Payout run failed"
	}
	f.Active = len(f.Items) > 0
	f.Lines = capLines(lines)
	return f
}

// fxStaleFinding: currencies that need a rate and have none, or whose rate
// goes stale within warn (or already has).
func fxStaleFinding(currencies []string, rates []domain.FxRate, now time.Time, warn time.Duration) opsFinding {
	f := opsFinding{Title: "Exchange rates need finance", Href: "/finance"}
	byCur := map[string]domain.FxRate{}
	for _, r := range rates {
		byCur[r.Currency] = r
	}
	var lines []string
	for _, c := range currencies {
		r, ok := byCur[c]
		switch {
		case !ok || r.LKRPerUnitMicros <= 0:
			f.Items = append(f.Items, "fx:"+c+":none")
			lines = append(lines, fmt.Sprintf("No %s rate is set, so gateways charging %s are off at checkout.", c, c))
		case r.Stale(now):
			f.Items = append(f.Items, "fx:"+c+":"+strconv.FormatInt(r.SetAt.Unix(), 10))
			lines = append(lines, fmt.Sprintf("The %s rate went stale at %s, so %s checkout has stopped.", c, inSriLanka(r.StaleAt()).Format("2 Jan 15:04"), c))
		case r.StaleAt().Sub(now) <= warn:
			f.Items = append(f.Items, "fx:"+c+":"+strconv.FormatInt(r.SetAt.Unix(), 10))
			lines = append(lines, fmt.Sprintf("The %s rate goes stale at %s (Sri Lanka time) and %s checkout stops then.", c, inSriLanka(r.StaleAt()).Format("2 Jan 15:04"), c))
		}
	}
	if len(lines) > 0 {
		lines = append(lines, "Set the rate in Finance.")
	}
	f.Active = len(f.Items) > 0
	f.Lines = lines
	return f
}

func reelCookiesFinding(c *postgres.ReelCookieHealth) opsFinding {
	f := opsFinding{Title: "Instagram reel cookies need replacing", Href: "/system/jobs"}
	if c == nil || (c.State != "dead" && c.State != "expiring") {
		return f
	}
	if c.State == "expiring" {
		f.Title = "Instagram reel cookies are about to expire"
	}
	f.Active = true
	f.Items = []string{"reel:" + c.State + ":" + strconv.FormatInt(c.StateSince.Unix(), 10)}
	f.Lines = []string{c.Detail, "Saved Instagram reels can't be read until a fresh cookies file is in place."}
	return f
}

// opsAlertFindings runs the checks for the alerts that are on. A check
// whose data can't be read is skipped this pass and its error returned.
func (s *Server) opsAlertFindings(ctx context.Context, cfg opsAlertConfig, on func(string) bool, now time.Time) (map[string]opsFinding, error) {
	out := map[string]opsFinding{}
	var errs []error

	if on(opsAlertJobFailures) || on(opsAlertReelCookies) {
		rep, err := s.jobHealth(ctx)
		if err != nil {
			errs = append(errs, fmt.Errorf("job health: %w", err))
		} else {
			out[opsAlertJobFailures] = jobFailuresFinding(rep.Problems, rep.Queue.Problems, now, cfg.jobLookback)
			out[opsAlertReelCookies] = reelCookiesFinding(rep.Extraction.Cookies)
		}
	}
	if on(opsAlertOutboxFailed) || on(opsAlertWebhookSpike) || on(opsAlertPhoneFailures) {
		r, err := s.Store.OpsAlertReadings(ctx, now.Add(-cfg.webhookWindow), now.Add(-cfg.phoneWindow))
		if err != nil {
			errs = append(errs, fmt.Errorf("readings: %w", err))
		} else {
			out[opsAlertOutboxFailed] = outboxFinding(r)
			out[opsAlertWebhookSpike] = webhookSpikeFinding(r, cfg)
			out[opsAlertPhoneFailures] = phoneFailuresFinding(r, cfg)
		}
	}
	if on(opsAlertPayoutRun) {
		runs, err := s.Store.PayoutRuns(ctx, 20)
		if err != nil {
			errs = append(errs, fmt.Errorf("payout runs: %w", err))
		} else {
			out[opsAlertPayoutRun] = payoutRunFinding(runs, now, cfg.payoutLookback)
		}
	}
	if on(opsAlertFxStale) {
		rates, err := s.Store.FxRates(ctx)
		if err != nil {
			errs = append(errs, fmt.Errorf("fx rates: %w", err))
		} else {
			out[opsAlertFxStale] = fxStaleFinding(s.fxCurrencies(rates), rates, now, cfg.fxWarn)
		}
	}
	return out, errors.Join(errs...)
}

// ---- deciding ----

// opsAlertShouldSend reports whether a finding is announced now: when the
// problem starts, when something new joins it, when no send has reached
// anyone yet, and for repeating alerts every repeat while it lasts.
func opsAlertShouldSend(prev postgres.OpsAlertState, f opsFinding, repeats bool, now time.Time, repeat time.Duration) bool {
	if !f.Active {
		return false
	}
	if !prev.Active || prev.LastSentAt == nil {
		return true
	}
	seen := make(map[string]bool, len(prev.Items))
	for _, it := range prev.Items {
		seen[it] = true
	}
	for _, it := range f.Items {
		if !seen[it] {
			return true
		}
	}
	return repeats && now.Sub(*prev.LastSentAt) >= repeat
}

func sameItems(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	a, b = append([]string{}, a...), append([]string{}, b...)
	sort.Strings(a)
	sort.Strings(b)
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// ---- the task ----

// errNoOpsAlertChannel means every channel is off or not set up.
var errNoOpsAlertChannel = errors.New("no alert channel is on and set up (email recipients or Telegram)")

// RunOpsAlerts is one pass of the ops_alerts task. It returns an error (so
// River retries and job health shows it) when a check couldn't read its
// data or an alert couldn't be sent anywhere.
func (s *Server) RunOpsAlerts(ctx context.Context, now time.Time) error {
	cfg := opsAlertConfigFromEnv(os.Getenv)
	sw := s.opsAlertSwitches(ctx)
	states, err := s.Store.OpsAlertStates(ctx)
	if err != nil {
		return fmt.Errorf("ops alerts: read state: %w", err)
	}
	on := func(key string) bool { return opsSwitchOn(sw, key) }
	findings, findErr := s.opsAlertFindings(ctx, cfg, on, now)
	errs := []error{findErr}

	for _, def := range opsAlertDefs {
		prev := states[def.Key]
		prev.Key = def.Key
		f, checked := findings[def.Key]
		if !on(def.Key) || !checked {
			// Off: forget it was active, so switching it back on announces
			// what is wrong then. Not checked (a read failed): leave it.
			if !on(def.Key) && prev.Active {
				prev.Active, prev.Items = false, nil
				errs = append(errs, s.Store.SaveOpsAlertState(ctx, prev))
			}
			continue
		}
		next := prev
		next.Active, next.Items = f.Active, f.Items
		if f.Active {
			next.Detail = strings.Join(f.Lines, "\n")
			if !prev.Active {
				t := now
				next.Since = &t
			}
		}
		if opsAlertShouldSend(prev, f, def.Repeats, now, cfg.repeat) {
			sendErr := s.deliverOpsAlert(ctx, cfg, sw, opsAlertMessage{Key: def.Key, Title: f.Title, Lines: f.Lines, Href: f.Href, At: now})
			switch {
			case sendErr == nil:
				t := now
				next.LastSentAt, next.LastError = &t, ""
			case errors.Is(sendErr, errNoOpsAlertChannel):
				// Nowhere to send: remember the problem without a send, so
				// it goes out once a channel is on (LastSentAt stays).
				next.LastError = sendErr.Error()
				log.Printf("ops alerts: %s: %s: %v", def.Key, f.Title, sendErr)
			default:
				// Keep the old state so the next pass tries again.
				next = prev
				next.LastError = sendErr.Error()
				errs = append(errs, fmt.Errorf("ops alerts: send %s: %w", def.Key, sendErr))
			}
		}
		if next.Active != prev.Active || !sameItems(next.Items, prev.Items) || next.Detail != prev.Detail ||
			next.LastError != prev.LastError || next.LastSentAt != prev.LastSentAt {
			errs = append(errs, s.Store.SaveOpsAlertState(ctx, next))
		}
	}
	return errors.Join(errs...)
}

// ---- channels ----

// opsAlertMessage is one alert to send.
type opsAlertMessage struct {
	Key   string
	Title string
	Lines []string
	Href  string
	At    time.Time
}

func (s *Server) opsAlertURL(href string) string {
	if s.AdminAppURL == "" || href == "" {
		return ""
	}
	return strings.TrimRight(s.AdminAppURL, "/") + href
}

// opsAlertText is the Telegram text: plain, no markup to escape.
func (s *Server) opsAlertText(m opsAlertMessage) string {
	var b strings.Builder
	b.WriteString("[" + brand.Name + " alert] " + m.Title + "\n")
	for _, l := range m.Lines {
		b.WriteString("• " + l + "\n")
	}
	if u := s.opsAlertURL(m.Href); u != "" {
		b.WriteString(u + "\n")
	}
	b.WriteString(inSriLanka(m.At).Format("2 Jan 2006 15:04") + " Sri Lanka time")
	r := []rune(b.String())
	if len(r) > telegramMaxText {
		return string(r[:telegramMaxText-1]) + "…"
	}
	return string(r)
}

func (s *Server) opsAlertEmailHTML(m opsAlertMessage) string {
	e := mail.Email{
		Preheader: m.Title,
		Title:     m.Title,
		Intro:     m.Lines,
		Note:      "Sent " + inSriLanka(m.At).Format("2 Jan 2006 15:04") + " Sri Lanka time. Switch alerts on or off on the Background jobs page.",
		Footer:    "You're receiving this because you're on the " + brand.Name + " ops alert list.",
	}
	if u := s.opsAlertURL(m.Href); u != "" {
		e.Button = mail.Button{Label: "Open the Command Center", URL: u}
	}
	return renderEmail(e)
}

// opsChannelResult is how one channel did with one alert.
type opsChannelResult struct {
	Channel string `json:"channel"`
	OK      bool   `json:"ok"`
	Detail  string `json:"detail"`
}

// sendOpsAlert sends m on every channel that is on and set up, and reports
// each. It's an error only if none of them took it.
func (s *Server) sendOpsAlert(ctx context.Context, cfg opsAlertConfig, sw map[string]bool, m opsAlertMessage) ([]opsChannelResult, error) {
	var results []opsChannelResult
	var errs []error
	delivered := false

	if opsSwitchOn(sw, opsChannelEmail) {
		if to := s.opsAlertRecipients(cfg); len(to) > 0 {
			subject := "[" + brand.Name + " alert] " + m.Title
			html := s.opsAlertEmailHTML(m)
			queued := 0
			var lastErr error
			for _, addr := range to {
				err := s.queueEmail(ctx, outEmail{Key: emailOpsAlert, To: addr, Subject: subject, HTML: html,
					IdempotencyKey: fmt.Sprintf("%s:%s:%d:%s", emailOpsAlert, m.Key, m.At.Unix(), addr)})
				if err != nil {
					lastErr = err
				} else {
					queued++
				}
			}
			if queued > 0 {
				delivered = true
				results = append(results, opsChannelResult{opsChannelEmail, true, fmt.Sprintf("queued for %d recipient(s)", queued)})
			} else {
				errs = append(errs, fmt.Errorf("email: %w", lastErr))
				results = append(results, opsChannelResult{opsChannelEmail, false, "couldn't queue: " + lastErr.Error()})
			}
		}
	}
	if opsSwitchOn(sw, opsChannelTelegram) && cfg.telegramConfigured() {
		tctx, cancel := context.WithTimeout(ctx, 15*time.Second)
		err := sendTelegram(tctx, opsTelegramClient, cfg.telegramToken, cfg.telegramChat, s.opsAlertText(m))
		cancel()
		if err != nil {
			errs = append(errs, err)
			results = append(results, opsChannelResult{opsChannelTelegram, false, err.Error()})
		} else {
			delivered = true
			results = append(results, opsChannelResult{opsChannelTelegram, true, "sent"})
		}
	}
	if delivered {
		for _, e := range errs {
			log.Printf("ops alerts: %s: one channel failed: %v", m.Key, e)
		}
		return results, nil
	}
	if len(errs) == 0 {
		return results, errNoOpsAlertChannel
	}
	return results, errors.Join(errs...)
}

func (s *Server) deliverOpsAlert(ctx context.Context, cfg opsAlertConfig, sw map[string]bool, m opsAlertMessage) error {
	_, err := s.sendOpsAlert(ctx, cfg, sw, m)
	if err == nil {
		log.Printf("ops alerts: sent %s: %s", m.Key, m.Title)
	}
	return err
}

// opsTelegramAPI is Telegram's Bot API; tests point it at a fake.
var opsTelegramAPI = "https://api.telegram.org"

var opsTelegramClient = &http.Client{Timeout: 15 * time.Second}

// sendTelegram posts text to the chat. Errors never include the token,
// which sits in the request URL.
func sendTelegram(ctx context.Context, client *http.Client, token, chatID, text string) error {
	body, _ := json.Marshal(map[string]any{"chat_id": chatID, "text": text, "disable_web_page_preview": true})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, opsTelegramAPI+"/bot"+token+"/sendMessage", bytes.NewReader(body))
	if err != nil {
		return errors.New("telegram: bad request (check OPS_ALERT_TELEGRAM_BOT_TOKEN)")
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("telegram: %s", strings.ReplaceAll(err.Error(), token, "<token>"))
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
	if resp.StatusCode == http.StatusOK {
		return nil
	}
	var out struct {
		Description string `json:"description"`
	}
	_ = json.Unmarshal(raw, &out)
	desc := clip(strings.ReplaceAll(out.Description, token, "<token>"), 200)
	if desc == "" {
		desc = http.StatusText(resp.StatusCode)
	}
	return fmt.Errorf("telegram: HTTP %d: %s", resp.StatusCode, desc)
}

// ---- admin ----

func (s *Server) registerOpsAlertAdminRoutes(r chi.Router) {
	r.With(s.RequireAdminPermission(PermJobsView)).Get("/admin/system/alerts", s.handleAdminOpsAlerts)
	manage := r.With(s.RequireAdminPermission(PermJobsAlerts))
	manage.Put("/admin/system/alerts/{key}", s.handleAdminSetOpsAlert)
	manage.Post("/admin/system/alerts/test", s.handleAdminTestOpsAlert)
}

type opsAlertView struct {
	Key        string     `json:"key"`
	Label      string     `json:"label"`
	About      string     `json:"about"`
	Enabled    bool       `json:"enabled"`
	Active     bool       `json:"active"`
	Detail     string     `json:"detail,omitempty"`
	Since      *time.Time `json:"since,omitempty"`
	LastSentAt *time.Time `json:"lastSentAt,omitempty"`
	LastError  string     `json:"lastError,omitempty"`
}

type opsChannelView struct {
	Key        string   `json:"key"`
	Label      string   `json:"label"`
	Enabled    bool     `json:"enabled"`
	Configured bool     `json:"configured"`
	Detail     string   `json:"detail"`
	Recipients []string `json:"recipients,omitempty"`
}

func (s *Server) opsAlertsView(ctx context.Context) (map[string]any, error) {
	cfg := opsAlertConfigFromEnv(os.Getenv)
	sw, err := s.Store.OpsAlertSettings(ctx)
	if err != nil {
		return nil, err
	}
	states, err := s.Store.OpsAlertStates(ctx)
	if err != nil {
		return nil, err
	}
	alerts := make([]opsAlertView, 0, len(opsAlertDefs))
	for _, d := range opsAlertDefs {
		st := states[d.Key]
		v := opsAlertView{Key: d.Key, Label: d.Label, About: d.About, Enabled: opsSwitchOn(sw, d.Key),
			Active: st.Active, LastSentAt: st.LastSentAt, LastError: st.LastError}
		if st.Active {
			v.Detail, v.Since = st.Detail, st.Since
		}
		alerts = append(alerts, v)
	}
	recipients := s.opsAlertRecipients(cfg)
	emailDetail := "Sent to the super-admins and the ops inbox (set OPS_ALERT_EMAILS to change)."
	if len(cfg.emails) > 0 {
		emailDetail = "Sent to OPS_ALERT_EMAILS."
	}
	if len(recipients) == 0 {
		emailDetail = "No recipients: set OPS_ALERT_EMAILS or EMAIL_OPS_INBOX."
	}
	tgDetail := "Posts to the ops chat."
	if !cfg.telegramConfigured() {
		tgDetail = "Not set up: set OPS_ALERT_TELEGRAM_BOT_TOKEN and OPS_ALERT_TELEGRAM_CHAT_ID."
	}
	channels := []opsChannelView{
		{Key: opsChannelEmail, Label: "Email", Enabled: opsSwitchOn(sw, opsChannelEmail), Configured: len(recipients) > 0, Detail: emailDetail, Recipients: recipients},
		{Key: opsChannelTelegram, Label: "Telegram", Enabled: opsSwitchOn(sw, opsChannelTelegram), Configured: cfg.telegramConfigured(), Detail: tgDetail},
	}
	return map[string]any{
		"alerts":   alerts,
		"channels": channels,
		"repeat":   shortDuration(cfg.repeat),
	}, nil
}

func (s *Server) handleAdminOpsAlerts(w http.ResponseWriter, r *http.Request) {
	v, err := s.opsAlertsView(r.Context())
	if err != nil {
		storeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, v)
}

func (s *Server) handleAdminSetOpsAlert(w http.ResponseWriter, r *http.Request) {
	key := chi.URLParam(r, "key")
	if _, ok := opsAlertDefByKey(key); !ok && key != opsChannelEmail && key != opsChannelTelegram {
		writeErr(w, http.StatusNotFound, "No such alert or channel.")
		return
	}
	var req struct {
		Enabled *bool `json:"enabled"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 4096)).Decode(&req); err != nil || req.Enabled == nil {
		writeErr(w, http.StatusBadRequest, "Send {\"enabled\": true} or {\"enabled\": false}.")
		return
	}
	before := opsSwitchOn(s.opsAlertSwitches(r.Context()), key)
	if err := s.Store.SetOpsAlertSetting(r.Context(), key, *req.Enabled, adminSubject(r)); err != nil {
		storeErr(w, err)
		return
	}
	s.logAdminAction(r.Context(), "ops_alerts.switch", "ops_alert", key, map[string]any{"from": before, "to": *req.Enabled})
	v, err := s.opsAlertsView(r.Context())
	if err != nil {
		storeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, v)
}

// handleAdminTestOpsAlert sends a test alert on every channel that is on
// and set up, and says how each did.
func (s *Server) handleAdminTestOpsAlert(w http.ResponseWriter, r *http.Request) {
	cfg := opsAlertConfigFromEnv(os.Getenv)
	sw := s.opsAlertSwitches(r.Context())
	m := opsAlertMessage{Key: "test", Title: "Test alert", Href: "/system/jobs", At: time.Now(),
		Lines: []string{"This is a test from the Background jobs page. Real alerts arrive here the same way."}}
	results, err := s.sendOpsAlert(r.Context(), cfg, sw, m)
	s.logAdminAction(r.Context(), "ops_alerts.test", "ops_alert", "test", map[string]any{"results": results})
	if results == nil {
		results = []opsChannelResult{}
	}
	resp := map[string]any{"ok": err == nil, "results": results}
	if err != nil {
		resp["error"] = err.Error()
	}
	writeJSON(w, http.StatusOK, resp)
}
