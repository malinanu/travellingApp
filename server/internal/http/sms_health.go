package httpapi

// SMS and WhatsApp code health for admins (BG16): every send is logged in
// message_sends (provider, channel, result, the provider's error, never
// the code); the admin messaging panel shows the failure rate per provider
// and a send log; the scheduled task textlk_balance reads the text.lk
// balance; and a low balance, an unreadable balance or a provider failing
// most of its sends shows up as a job-health problem (job_health.go), so
// the admin bell and GET /readyz/jobs report it.
//
// Settings (env, all optional):
//   TEXTLK_LOW_BALANCE          alert below this text.lk balance (default 1000; admin can override, 0 = off)
//   MESSAGING_FAIL_ALERT_WINDOW how far back the failure alert looks (default 1h)
//   MESSAGING_FAIL_ALERT_RATE   share of failed sends that raises it (default 0.5)
//   MESSAGING_FAIL_ALERT_MIN    fewest sends in the window before it can (default 5)

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/spotto/server/internal/messaging"
	"github.com/spotto/server/internal/store/postgres"
	"github.com/spotto/server/internal/verifymsg"
)

const (
	textLKBalanceTask     = "textlk_balance"
	textLKBalanceInterval = time.Hour
	// textLKBalanceStaleAfter is how long the balance may stay unreadable
	// before it counts as a problem (a single bad reply doesn't).
	textLKBalanceStaleAfter = 3 * time.Hour

	smsBalanceOK            = "ok"
	smsBalanceLow           = "low"
	smsBalanceError         = "error"
	smsBalanceNotConfigured = "not_configured"

	problemSMSBalanceLow        = "sms_balance_low"
	problemSMSBalanceUnreadable = "sms_balance_unreadable"
	problemSMSFailing           = "sms_failing"

	messageSendsDefaultLimit = 50
	messageSendsMaxLimit     = 200
)

// smsHealthConfig holds the alert thresholds.
type smsHealthConfig struct {
	lowBalance float64
	failWindow time.Duration
	failRate   float64
	failMin    int64
}

func smsHealthConfigFromEnv(getenv func(string) string) smsHealthConfig {
	c := smsHealthConfig{lowBalance: 1000, failWindow: time.Hour, failRate: 0.5, failMin: 5}
	if f, err := strconv.ParseFloat(strings.TrimSpace(getenv("TEXTLK_LOW_BALANCE")), 64); err == nil && f >= 0 {
		c.lowBalance = f
	}
	if d, err := time.ParseDuration(strings.TrimSpace(getenv("MESSAGING_FAIL_ALERT_WINDOW"))); err == nil && d >= time.Minute {
		c.failWindow = d
	}
	if f, err := strconv.ParseFloat(strings.TrimSpace(getenv("MESSAGING_FAIL_ALERT_RATE")), 64); err == nil && f > 0 && f <= 1 {
		c.failRate = f
	}
	if n, err := strconv.ParseInt(strings.TrimSpace(getenv("MESSAGING_FAIL_ALERT_MIN")), 10, 64); err == nil && n >= 1 {
		c.failMin = n
	}
	return c
}

// textLKLowBalance is the alert level: the admin's setting, else the env.
func textLKLowBalance(st messaging.Settings, cfg smsHealthConfig) float64 {
	if st.TextLKLowBalance != nil {
		return *st.TextLKLowBalance
	}
	return cfg.lowBalance
}

// ---- balance check ----

// textLKBalancer is the part of verifymsg.Providers the check uses.
type textLKBalancer interface {
	TextLKConfigured() bool
	TextLKBalance(ctx context.Context) (verifymsg.Balance, error)
}

// runTextLKBalanceCheck is the textlk_balance scheduled task.
func (s *Server) runTextLKBalanceCheck(ctx context.Context) error {
	if s.msgProviders == nil {
		return nil
	}
	_, err := s.checkTextLKBalance(ctx, s.msgProviders)
	return err
}

// checkTextLKBalance reads and stores the balance. A provider error is
// stored as the error state, not returned: the task itself worked.
func (s *Server) checkTextLKBalance(ctx context.Context, b textLKBalancer) (postgres.SMSBalanceHealth, error) {
	cfg := smsHealthConfigFromEnv(os.Getenv)
	st, err := s.Store.MessagingSettings(ctx)
	if err != nil {
		log.Printf("textlk balance: load messaging settings failed, using the default low-balance threshold: %v", err)
	}
	threshold := textLKLowBalance(st, cfg)
	configured := b.TextLKConfigured()
	var bal verifymsg.Balance
	var balErr error
	if configured {
		cctx, cancel := context.WithTimeout(ctx, 30*time.Second)
		bal, balErr = b.TextLKBalance(cctx)
		cancel()
	}
	h := evaluateTextLKBalance(configured, bal, balErr, threshold)
	saved, err := s.Store.SaveSMSBalanceHealth(ctx, h)
	if err != nil {
		return saved, fmt.Errorf("textlk balance: save: %w", err)
	}
	switch saved.State {
	case smsBalanceLow:
		log.Printf("textlk balance: LOW since %s: %s", saved.StateSince.Format(time.RFC3339), saved.Detail)
	case smsBalanceError:
		log.Printf("textlk balance: %s", saved.Detail)
	}
	return saved, nil
}

// evaluateTextLKBalance turns a reading into a stored state and a sentence
// for admins.
func evaluateTextLKBalance(configured bool, bal verifymsg.Balance, err error, threshold float64) postgres.SMSBalanceHealth {
	h := postgres.SMSBalanceHealth{Provider: verifymsg.ProviderTextLK, Threshold: threshold}
	switch {
	case !configured:
		h.State, h.Detail = smsBalanceNotConfigured, "text.lk isn't set up on this server (its API token and sender ID are missing)"
	case err != nil:
		h.State, h.Detail = smsBalanceError, "couldn't read the balance: "+err.Error()
	case !bal.Known:
		h.BalanceText = bal.Text
		h.State, h.Detail = smsBalanceError, fmt.Sprintf("text.lk gave a balance with no number in it (%q)", bal.Text)
	default:
		amount := bal.Amount
		h.Balance, h.BalanceText = &amount, bal.Text
		if threshold > 0 && amount < threshold {
			h.State = smsBalanceLow
			h.Detail = fmt.Sprintf("text.lk balance is %s, below the alert level of %s: top up so SMS codes keep going out", bal.Text, formatAmount(threshold))
		} else {
			h.State = smsBalanceOK
			h.Detail = "text.lk balance is " + bal.Text
		}
	}
	return h
}

func formatAmount(f float64) string {
	return strconv.FormatFloat(f, 'f', -1, 64)
}

// ---- job-health problems ----

// smsJobProblems adds SMS problems to the job-health report. A read error
// is logged and skipped: it mustn't hide the other problems.
func (s *Server) smsJobProblems(ctx context.Context, now time.Time) []JobProblemReport {
	cfg := smsHealthConfigFromEnv(os.Getenv)
	var bal *postgres.SMSBalanceHealth
	if h, err := s.Store.SMSBalanceHealth(ctx, verifymsg.ProviderTextLK); err == nil {
		bal = &h
	} else if !errors.Is(err, postgres.ErrNotFound) {
		log.Printf("job health: load sms balance health failed: %v", err)
	}
	stats, err := s.Store.MessageProviderStats(ctx, now.Add(-cfg.failWindow))
	if err != nil {
		log.Printf("job health: load message provider stats failed: %v", err)
		stats = nil
	}
	return evaluateSMSProblems(now, bal, stats, cfg)
}

func evaluateSMSProblems(now time.Time, bal *postgres.SMSBalanceHealth, stats []postgres.MessageProviderStat, cfg smsHealthConfig) []JobProblemReport {
	var out []JobProblemReport
	if bal != nil {
		switch {
		case bal.State == smsBalanceLow:
			out = append(out, JobProblemReport{problemSMSBalanceLow, bal.Detail})
		case bal.State == smsBalanceError && now.Sub(bal.StateSince) >= textLKBalanceStaleAfter:
			out = append(out, JobProblemReport{problemSMSBalanceUnreadable,
				fmt.Sprintf("text.lk balance unreadable for %s: %s", now.Sub(bal.StateSince).Round(time.Minute), bal.Detail)})
		}
	}
	for _, st := range stats {
		if st.Provider == "" || st.Provider == verifymsg.ProviderLog || st.Total < cfg.failMin {
			continue
		}
		if float64(st.Failed) >= cfg.failRate*float64(st.Total) {
			detail := fmt.Sprintf("%s: %d of %d %s sends failed in the last %s", providerLabel(st.Provider), st.Failed, st.Total,
				channelLabel(st.Channel), shortDuration(cfg.failWindow))
			if st.LastError != "" {
				detail += ": " + st.LastError
			}
			out = append(out, JobProblemReport{problemSMSFailing, detail})
		}
	}
	return out
}

func providerLabel(p string) string {
	switch p {
	case verifymsg.ProviderTextLK:
		return "text.lk"
	case verifymsg.ProviderTwilio:
		return "Twilio"
	case verifymsg.ProviderMeta:
		return "WhatsApp (Meta)"
	}
	return p
}

// ---- admin ----

func (s *Server) registerSMSHealthAdminRoutes(r chi.Router) {
	r.With(s.RequireAdminPermission("settings.view")).Get("/admin/settings/messaging/sends", s.handleAdminMessageSends)
}

// messagingHealthView is the health part of the admin messaging panel.
type messagingHealthView struct {
	// ProviderStats are sends and failures by provider and channel.
	Last24h []postgres.MessageProviderStat `json:"last24h"`
	Last7d  []postgres.MessageProviderStat `json:"last7d"`
	// TextLKBalance is the last balance reading (nil before the first).
	TextLKBalance *postgres.SMSBalanceHealth `json:"textlkBalance,omitempty"`
	// TextLKLowBalanceDefault is TEXTLK_LOW_BALANCE (or its default), used
	// while admin hasn't set a level.
	TextLKLowBalanceDefault float64 `json:"textlkLowBalanceDefault"`
	// CodeChannel is the channel codes go by right now when none is
	// picked (the admin default, or SMS while WhatsApp can't be used).
	CodeChannel string `json:"codeChannel"`
}

func (s *Server) messagingHealth(ctx context.Context, st messaging.Settings) (messagingHealthView, error) {
	now := time.Now()
	v := messagingHealthView{TextLKLowBalanceDefault: smsHealthConfigFromEnv(os.Getenv).lowBalance}
	var err error
	if v.Last24h, err = s.Store.MessageProviderStats(ctx, now.Add(-24*time.Hour)); err != nil {
		return v, fmt.Errorf("load message stats for the last 24h: %w", err)
	}
	if v.Last7d, err = s.Store.MessageProviderStats(ctx, now.Add(-7*24*time.Hour)); err != nil {
		return v, fmt.Errorf("load message stats for the last 7 days: %w", err)
	}
	if h, err := s.Store.SMSBalanceHealth(ctx, verifymsg.ProviderTextLK); err == nil {
		v.TextLKBalance = &h
	} else if !errors.Is(err, postgres.ErrNotFound) {
		return v, fmt.Errorf("load text.lk balance health: %w", err)
	}
	whatsAppUsable := false
	if s.msgProviders != nil {
		ps := s.msgProviders.Status()
		whatsAppUsable = ps.WhatsApp && (ps.WhatsAppDefaultTemplate || st.For(messaging.KindPhoneVerification).Template != "")
	}
	v.CodeChannel = st.CodeChannel(whatsAppUsable)
	return v, nil
}

type adminMessageSend struct {
	postgres.MessageSendRow
	Phone string `json:"phone"` // last four digits only
}

// handleAdminMessageSends is the send log: newest first, filterable by
// status, provider and channel, paged with before=<id>.
func (s *Server) handleAdminMessageSends(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	f := postgres.MessageSendFilter{
		Status: strings.TrimSpace(q.Get("status")), Provider: strings.TrimSpace(q.Get("provider")),
		Channel: strings.TrimSpace(q.Get("channel")), Limit: messageSendsDefaultLimit,
	}
	for name, v := range map[string]string{"status": f.Status, "provider": f.Provider, "channel": f.Channel} {
		if len(v) > 20 {
			writeErr(w, http.StatusBadRequest, "The "+name+" filter is too long (20 characters at most).")
			return
		}
	}
	if raw := q.Get("limit"); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 1 {
			writeErr(w, http.StatusBadRequest, "The limit must be a whole number of 1 or more.")
			return
		}
		f.Limit = min(n, messageSendsMaxLimit)
	}
	if raw := q.Get("before"); raw != "" {
		n, err := strconv.ParseInt(raw, 10, 64)
		if err != nil || n < 1 {
			writeErr(w, http.StatusBadRequest, "The \"before\" value must be a send id (a whole number).")
			return
		}
		f.BeforeID = n
	}
	rows, err := s.Store.RecentMessageSends(r.Context(), f)
	if err != nil {
		storeErr(w, err)
		return
	}
	out := make([]adminMessageSend, 0, len(rows))
	for _, row := range rows {
		out = append(out, adminMessageSend{MessageSendRow: row, Phone: maskPhoneKey(row.PhoneKey)})
	}
	resp := map[string]any{"sends": out}
	if len(rows) == f.Limit {
		resp["nextBefore"] = rows[len(rows)-1].ID
	}
	writeJSON(w, http.StatusOK, resp)
}

// maskPhoneKey shows only the last four digits of a stored number key.
func maskPhoneKey(key string) string {
	if len(key) <= 4 {
		return "••••"
	}
	return "•••• " + key[len(key)-4:]
}

// scrubCode removes a code from a provider's error before it is stored or
// logged; some providers echo the message text back.
func scrubCode(text, code string) string {
	if code == "" {
		return text
	}
	return strings.ReplaceAll(text, code, "******")
}
