package httpapi

// Payout run safety (BG9).
//
// The weekly payout run (Monday 03:00 Sri Lanka, scheduled task "payouts")
// used to be skipped for a whole week if no worker was up at that moment.
// Now every automatic run claims its week in payout_runs first, and the
// "payout_catchup" task checks every 15 minutes whether the latest week
// has its run; if not (and the scheduled run has had its grace period) it
// runs it. The claim allows one running or succeeded run per week on any
// number of workers, so a missed week is caught up exactly once.
//
// Nothing here moves money. A run only drafts payouts for finance to
// approve, as before, and RunPayouts locks each ledger entry to a single
// payout, so even two runs at once can't pay a vendor twice.
//
// Finance admins (finance.payouts) are emailed when an automatic run has
// drafts ready or vendors waiting on bank details, and when it fails or
// is interrupted. Every run, manual ones included, is listed on the admin
// Payouts page.

import (
	"context"
	"fmt"
	"log"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/spotto/server/internal/auth"
	"github.com/spotto/server/internal/brand"
	"github.com/spotto/server/internal/mail"
	"github.com/spotto/server/internal/store/postgres"
)

// Defaults for the payout run settings; each has an env override.
const (
	// PAYOUT_CATCHUP_GRACE: how long after the Monday slot the catch-up
	// waits, so it never races a scheduled run that is merely a little late.
	defaultPayoutCatchupGrace = 30 * time.Minute
	// PAYOUT_RUN_MAX_ATTEMPTS: automatic attempts per week before the
	// worker stops trying and finance is told to run it by hand.
	defaultPayoutRunMaxAttempts = 5
	// PAYOUT_RUN_STALE_AFTER: a run still marked running after this long
	// lost its worker. Must be longer than the payouts task timeout.
	defaultPayoutRunStaleAfter = time.Hour
	// payoutCatchupInterval is how often the catch-up checks
	// (JOB_INTERVAL_PAYOUT_CATCHUP, or "off").
	payoutCatchupInterval = 15 * time.Minute
	// payoutRunTimeout bounds one run (the River job timeout).
	payoutRunTimeout = 30 * time.Minute
)

// Catalogue keys of the finance alerts.
const (
	emailFinancePayoutDrafts    = "finance.payout_drafts_ready"
	emailFinancePayoutRunFailed = "finance.payout_run_failed"
)

// payoutRunSettings are the tunables, read from the environment, so they
// can be changed in the deployment's env without a code change.
type payoutRunSettings struct {
	grace       time.Duration
	maxAttempts int
	staleAfter  time.Duration
}

func loadPayoutRunSettings() payoutRunSettings {
	st := payoutRunSettings{
		grace:       envDurationAtLeast("PAYOUT_CATCHUP_GRACE", defaultPayoutCatchupGrace, 0),
		maxAttempts: defaultPayoutRunMaxAttempts,
		staleAfter:  envDurationAtLeast("PAYOUT_RUN_STALE_AFTER", defaultPayoutRunStaleAfter, payoutRunTimeout+time.Minute),
	}
	if raw := strings.TrimSpace(os.Getenv("PAYOUT_RUN_MAX_ATTEMPTS")); raw != "" {
		if n, err := strconv.Atoi(raw); err == nil && n >= 1 && n <= 50 {
			st.maxAttempts = n
		} else {
			log.Printf("payouts: ignoring PAYOUT_RUN_MAX_ATTEMPTS=%q (want 1 to 50)", raw)
		}
	}
	return st
}

// envDurationAtLeast reads a Go duration, falling back to def when unset
// or invalid, and refusing values below min.
func envDurationAtLeast(key string, def, min time.Duration) time.Duration {
	raw := strings.TrimSpace(os.Getenv(key))
	if raw == "" {
		return def
	}
	d, err := time.ParseDuration(raw)
	if err != nil || d < min {
		log.Printf("payouts: ignoring %s=%q (want a Go duration of at least %s)", key, raw, min)
		return def
	}
	return d
}

// lastPayoutSlot is the latest Monday 03:00 Sri Lanka time at or before now.
func lastPayoutSlot(now time.Time) time.Time {
	return nextPayoutRun(now).AddDate(0, 0, -7)
}

// payoutRunDue reports whether an automatic run with this trigger should
// try to claim the week now. The scheduled run always may; the catch-up
// waits out the grace period after the slot.
func payoutRunDue(trigger string, now, slot time.Time, grace time.Duration) bool {
	if trigger == postgres.PayoutTriggerCatchUp {
		return !now.Before(slot.Add(grace))
	}
	return true
}

// runScheduledPayouts is the Monday 03:00 run (scheduled task "payouts").
func (s *Server) runScheduledPayouts(ctx context.Context) error {
	return s.runPayoutPeriod(ctx, postgres.PayoutTriggerScheduled, time.Now())
}

// runPayoutCatchup is the "payout_catchup" check: it runs the latest
// week's payouts if no run has done so.
func (s *Server) runPayoutCatchup(ctx context.Context) error {
	return s.runPayoutPeriod(ctx, postgres.PayoutTriggerCatchUp, time.Now())
}

// runPayoutPeriod is one automatic payout run (scheduled or catch-up) for
// the latest week. It returns an error only when the run itself failed,
// so River retries it and the job-health view counts the failure.
func (s *Server) runPayoutPeriod(ctx context.Context, trigger string, now time.Time) error {
	return s.runPayoutPeriodAsOf(ctx, trigger, now, now)
}

// runPayoutPeriodAsOf picks the week from now and drafts what is payable
// at asOf (always now in production; tests pass a far-off week).
func (s *Server) runPayoutPeriodAsOf(ctx context.Context, trigger string, now, asOf time.Time) error {
	st := loadPayoutRunSettings()
	slot := lastPayoutSlot(now)
	if !payoutRunDue(trigger, now, slot, st.grace) {
		return nil
	}
	run, outcome, interrupted, err := s.Store.ClaimPayoutPeriod(ctx, slot, trigger, "worker", st.staleAfter, st.maxAttempts)
	for _, r := range interrupted {
		if r.Trigger != postgres.PayoutTriggerManual {
			s.alertPayoutRunFailed(ctx, r, st.maxAttempts)
		}
	}
	if err != nil {
		return fmt.Errorf("payouts: claim week of %s: %w", inSriLanka(slot).Format("2 Jan 2006"), err)
	}
	switch outcome {
	case postgres.PayoutPeriodDone, postgres.PayoutPeriodBusy:
		return nil
	case postgres.PayoutPeriodGaveUp:
		// Finance was told when the last attempt failed.
		log.Printf("payouts: week of %s failed %d times; waiting for a manual run", inSriLanka(slot).Format("2 Jan 2006"), st.maxAttempts)
		return nil
	}

	if trigger == postgres.PayoutTriggerCatchUp {
		log.Printf("payouts: catching up the missed run for the week of %s", inSriLanka(slot).Format("2 Jan 2006"))
	}
	res, runErr := s.Store.RunPayoutsForRun(ctx, run.ID, asOf, minPayoutMinor)
	// Record the outcome even if the job's context is ending.
	fctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()
	finished, err := s.Store.FinishPayoutRun(fctx, run.ID, res, runErr)
	if err != nil {
		// The row stays "running" and is marked interrupted after
		// staleAfter; the drafts themselves are already committed.
		log.Printf("payouts: run=%s finished but recording its outcome failed (it will show as interrupted): %v", run.ID, err)
		finished = run
		finished.Status = postgres.PayoutRunFailed
		if runErr == nil {
			finished.Status = postgres.PayoutRunSucceeded
		}
	}
	if runErr != nil {
		finished.Error = runErr.Error()
		s.alertPayoutRunFailed(fctx, finished, st.maxAttempts)
		return fmt.Errorf("payouts: %w", runErr)
	}
	log.Printf("payouts (%s): %d drafted, %d waiting on bank details, %d below the minimum",
		trigger, len(res.Created), len(res.NoAccount), len(res.BelowMinimum))
	s.alertPayoutDraftsReady(fctx, finished)
	s.emailPayoutAccountAttention(fctx, run.ID, res.NoAccount) // email_lifecycle_send.go
	return nil
}

// ---- admin ----

// handleAdminPayoutRuns lists the payout run history, newest first.
func (s *Server) handleAdminPayoutRuns(w http.ResponseWriter, r *http.Request) {
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	runs, err := s.Store.PayoutRuns(r.Context(), limit)
	if err != nil {
		storeErr(w, err)
		return
	}
	st := loadPayoutRunSettings()
	writeJSON(w, http.StatusOK, map[string]any{
		"runs":          runs,
		"nextRunAt":     nextPayoutRun(time.Now()),
		"catchUpGrace":  st.grace.String(),
		"maxAttempts":   st.maxAttempts,
		"catchUpActive": payoutCatchupOn(),
	})
}

// payoutCatchupOn reports whether the catch-up task is switched on.
func payoutCatchupOn() bool {
	_, ok := taskInterval("payout_catchup", payoutCatchupInterval)
	return ok
}

// runManualPayouts is the admin "Run now": it drafts everything payable
// now and records the run. Manual runs are never refused by the weekly
// guard, and a manual run after the Monday slot counts as that week's run.
func (s *Server) runManualPayouts(ctx context.Context) (postgres.PayoutRunResult, error) {
	by := ""
	if c := auth.FromContext(ctx); c != nil {
		by = "admin:" + c.Subject
	}
	run, err := s.Store.StartManualPayoutRun(ctx, by)
	if err != nil {
		return postgres.PayoutRunResult{}, fmt.Errorf("payouts: start manual run (by=%s): %w", orDash(by), err)
	}
	res, runErr := s.Store.RunPayoutsForRun(ctx, run.ID, time.Now(), minPayoutMinor)
	fctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()
	if _, err := s.Store.FinishPayoutRun(fctx, run.ID, res, runErr); err != nil {
		log.Printf("payouts: manual run=%s finished but recording its outcome failed (it will show as interrupted): %v", run.ID, err)
	}
	if runErr != nil {
		return res, fmt.Errorf("payouts: manual run=%s: %w", run.ID, runErr)
	}
	return res, nil
}

// ---- finance alerts ----

// payoutAlertRecipients is who hears about payout runs: admins granted
// finance.payouts, or (when there are none) every super-admin and the ops
// inbox, so an alert is never dropped.
func (s *Server) payoutAlertRecipients(ctx context.Context) []string {
	list, err := s.Store.PayoutAlertRecipients(ctx, PermFinancePayouts)
	if err != nil {
		log.Printf("payouts: load finance alert recipients failed, alerting the ops inbox instead: %v", err)
	}
	if len(list) == 0 {
		return s.opsRecipients()
	}
	return list
}

// alertPayoutDraftsReady emails finance when a run left something to do:
// drafts to approve, or vendors whose money waits on bank details.
func (s *Server) alertPayoutDraftsReady(ctx context.Context, run postgres.PayoutRun) {
	if run.DraftedCount == 0 && run.NoAccountCount == 0 {
		return
	}
	subject := fmt.Sprintf("[%s Finance] %d payout draft(s) ready to approve", brand.Name, run.DraftedCount)
	if run.DraftedCount == 0 {
		subject = fmt.Sprintf("[%s Finance] %d vendor(s) waiting on bank details", brand.Name, run.NoAccountCount)
	}
	html := payoutDraftsReadyEmailHTML(run, s.AdminAppURL+"/payouts")
	for _, to := range s.payoutAlertRecipients(ctx) {
		_ = s.queueEmail(ctx, outEmail{Key: emailFinancePayoutDrafts, To: to, Subject: subject, HTML: html,
			IdempotencyKey: emailFinancePayoutDrafts + ":" + run.ID + ":" + to})
	}
}

// alertPayoutRunFailed emails finance that an automatic run failed or was
// interrupted, and whether the worker will try again.
func (s *Server) alertPayoutRunFailed(ctx context.Context, run postgres.PayoutRun, maxAttempts int) {
	subject := fmt.Sprintf("[%s Finance] Payout run failed (attempt %d of %d)", brand.Name, run.Attempt, maxAttempts)
	if run.Attempt >= maxAttempts {
		subject = fmt.Sprintf("[%s Finance] Payout run failed: please run payouts by hand", brand.Name)
	}
	html := payoutRunFailedEmailHTML(run, maxAttempts, s.AdminAppURL+"/payouts")
	for _, to := range s.payoutAlertRecipients(ctx) {
		_ = s.queueEmail(ctx, outEmail{Key: emailFinancePayoutRunFailed, To: to, Subject: subject, HTML: html,
			IdempotencyKey: emailFinancePayoutRunFailed + ":" + run.ID + ":" + to})
	}
}

func payoutRunTriggerLabel(trigger string) string {
	switch trigger {
	case postgres.PayoutTriggerScheduled:
		return "Monday run"
	case postgres.PayoutTriggerCatchUp:
		return "Catch-up of a missed Monday run"
	default:
		return "Run now (admin)"
	}
}

func payoutRunWeek(run postgres.PayoutRun) string {
	if run.PeriodStart == nil {
		return inSriLanka(run.StartedAt).Format("2 Jan 2006")
	}
	return inSriLanka(*run.PeriodStart).Format("Mon 2 Jan 2006")
}

func payoutDraftsReadyEmailHTML(run postgres.PayoutRun, payoutsURL string) string {
	intro := []string{fmt.Sprintf("This week's payout run drafted %d payout(s) totalling %s. Nothing has been sent to any bank: approve the drafts, export the bank file and transfer as usual.",
		run.DraftedCount, formatLKR(run.DraftedTotalMinor))}
	if run.NoAccountCount > 0 {
		intro = append(intro, fmt.Sprintf("%d vendor(s) have money due but no verified bank details, so they weren't drafted. Check their details on the Payouts page.", run.NoAccountCount))
	}
	return renderEmail(mail.Email{
		Preheader: fmt.Sprintf("%d payout draft(s) ready, %s in total.", run.DraftedCount, formatLKR(run.DraftedTotalMinor)),
		Title:     "Payout drafts are ready",
		Intro:     intro,
		Details: []mail.Detail{
			{Label: "Run", Value: payoutRunTriggerLabel(run.Trigger)},
			{Label: "Week of", Value: payoutRunWeek(run)},
			{Label: "Drafts", Value: strconv.Itoa(run.DraftedCount)},
			{Label: "Total", Value: formatLKR(run.DraftedTotalMinor)},
			{Label: "Waiting on bank details", Value: strconv.Itoa(run.NoAccountCount)},
		},
		Button: mail.Button{Label: "Review payouts", URL: payoutsURL},
		Footer: "You're receiving this because you can run payouts in the " + brand.Name + " Command Center.",
	})
}

func payoutRunFailedEmailHTML(run postgres.PayoutRun, maxAttempts int, payoutsURL string) string {
	next := "The worker will try again shortly. Drafts already made are kept, and no vendor can be drafted twice."
	if run.Attempt >= maxAttempts {
		next = fmt.Sprintf("This was attempt %d of %d, so the worker has stopped trying for this week. Use Run now on the Payouts page once the problem is fixed. Drafts already made are kept, and no vendor can be drafted twice.", run.Attempt, maxAttempts)
	}
	details := []mail.Detail{
		{Label: "Run", Value: payoutRunTriggerLabel(run.Trigger)},
		{Label: "Week of", Value: payoutRunWeek(run)},
		{Label: "Attempt", Value: fmt.Sprintf("%d of %d", run.Attempt, maxAttempts)},
		{Label: "Drafted before it stopped", Value: strconv.Itoa(run.DraftedCount)},
	}
	if run.Error != "" {
		details = append(details, mail.Detail{Label: "Error", Value: truncateForEmail(run.Error, 300)})
	}
	return renderEmail(mail.Email{
		Preheader: "This week's payout run didn't finish.",
		Title:     "Payout run failed",
		Intro:     []string{"This week's automatic payout run didn't finish. Nothing was sent to any bank.", next},
		Details:   details,
		Button:    mail.Button{Label: "Open payouts", URL: payoutsURL},
		Footer:    "You're receiving this because you can run payouts in the " + brand.Name + " Command Center.",
	})
}

func truncateForEmail(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n]) + "…"
}
