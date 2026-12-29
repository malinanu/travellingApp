package postgres

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

// Payout run triggers (payout_runs.trigger).
const (
	PayoutTriggerScheduled = "scheduled"
	PayoutTriggerCatchUp   = "catch_up"
	PayoutTriggerManual    = "manual"
)

// Payout run statuses (payout_runs.status).
const (
	PayoutRunRunning   = "running"
	PayoutRunSucceeded = "succeeded"
	PayoutRunFailed    = "failed"
)

// PayoutRun is one payout run in the history (migration 170).
type PayoutRun struct {
	ID      string `json:"id"`
	Trigger string `json:"trigger"`
	// PeriodStart is the Monday 03:00 slot of an automatic run; nil for a
	// manual run.
	PeriodStart       *time.Time `json:"periodStart,omitempty"`
	Status            string     `json:"status"`
	Attempt           int        `json:"attempt"`
	StartedAt         time.Time  `json:"startedAt"`
	FinishedAt        *time.Time `json:"finishedAt,omitempty"`
	DraftedCount      int        `json:"draftedCount"`
	DraftedTotalMinor int64      `json:"draftedTotalMinor"`
	NoAccountCount    int        `json:"noAccountCount"`
	BelowMinimumCount int        `json:"belowMinimumCount"`
	Error             string     `json:"error"`
	TriggeredBy       string     `json:"triggeredBy"`
}

const payoutRunCols = `id, trigger, period_start, status, attempt, started_at, finished_at,
	drafted_count, drafted_total_minor, no_account_count, below_minimum_count, error, triggered_by`

func scanPayoutRun(row pgx.Row) (PayoutRun, error) {
	var r PayoutRun
	err := row.Scan(&r.ID, &r.Trigger, &r.PeriodStart, &r.Status, &r.Attempt, &r.StartedAt, &r.FinishedAt,
		&r.DraftedCount, &r.DraftedTotalMinor, &r.NoAccountCount, &r.BelowMinimumCount, &r.Error, &r.TriggeredBy)
	if errors.Is(err, pgx.ErrNoRows) {
		return r, ErrNotFound
	}
	return r, wrapErr("scanPayoutRun: read row", err)
}

// PayoutClaim says what ClaimPayoutPeriod found.
type PayoutClaim string

const (
	// PayoutClaimed: the caller now owns the week's run and must finish it
	// with FinishPayoutRun.
	PayoutClaimed PayoutClaim = "claimed"
	// PayoutPeriodDone: the week already has its payouts (an automatic run
	// succeeded, finance ran them by hand after the slot, or an older
	// release drafted them).
	PayoutPeriodDone PayoutClaim = "done"
	// PayoutPeriodBusy: another worker is running the week right now.
	PayoutPeriodBusy PayoutClaim = "busy"
	// PayoutPeriodGaveUp: the week failed maxAttempts times; only a manual
	// run will draft it now.
	PayoutPeriodGaveUp PayoutClaim = "gave_up"
)

// interruptedRunError is stored on a run whose worker stopped mid-run.
const interruptedRunError = "interrupted: the worker stopped before this run finished"

// ClaimPayoutPeriod tries to take the automatic payout run of the week
// starting at period (a Monday 03:00 slot). Runs still marked running
// after staleAfter are first marked failed (their worker died) and
// returned as interrupted, so the caller can tell finance and the week can
// be tried again.
//
// At most one running or succeeded automatic run exists per week (unique
// index), so two workers claiming at once get one claim and one busy.
func (s *Store) ClaimPayoutPeriod(ctx context.Context, period time.Time, trigger, by string, staleAfter time.Duration, maxAttempts int) (run PayoutRun, outcome PayoutClaim, interrupted []PayoutRun, err error) {
	interrupted, err = s.failStalePayoutRuns(ctx, staleAfter)
	if err != nil {
		return run, "", nil, err
	}

	var done bool
	if err := s.Pool.QueryRow(ctx, `
		SELECT
			EXISTS (SELECT 1 FROM payout_runs WHERE status = 'succeeded'
				AND (period_start = $1 OR (period_start IS NULL AND started_at >= $1)))
			-- Drafts made outside any recorded run (before this table
			-- existed). Drafts of a run that failed partway carry its id
			-- and don't count, so the rest of that week is still drafted.
			OR EXISTS (SELECT 1 FROM payouts WHERE created_at >= $1 AND run_id IS NULL)
			-- Before this table existed the weekly run left only its
			-- job-health row; trust it for a week with no run of its own.
			OR (NOT EXISTS (SELECT 1 FROM payout_runs WHERE period_start = $1)
				AND EXISTS (SELECT 1 FROM scheduled_task_runs WHERE task = 'payouts' AND last_ok_at >= $1))`,
		period).Scan(&done); err != nil {
		return run, "", interrupted, wrapErr("ClaimPayoutPeriod: select", err)
	}
	if done {
		return run, PayoutPeriodDone, interrupted, nil
	}

	var failed int
	if err := s.Pool.QueryRow(ctx,
		`SELECT count(*) FROM payout_runs WHERE period_start = $1 AND status = 'failed'`, period).Scan(&failed); err != nil {
		return run, "", interrupted, wrapErr("ClaimPayoutPeriod: select from payout_runs", err)
	}
	if maxAttempts > 0 && failed >= maxAttempts {
		return run, PayoutPeriodGaveUp, interrupted, nil
	}

	run, err = scanPayoutRun(s.Pool.QueryRow(ctx, `
		INSERT INTO payout_runs (id, trigger, period_start, attempt, triggered_by)
		VALUES ($1, $2, $3, $4, $5)
		ON CONFLICT (period_start) WHERE period_start IS NOT NULL AND status IN ('running', 'succeeded') DO NOTHING
		RETURNING `+payoutRunCols,
		newStoreID("prun"), trigger, period, failed+1, by))
	if errors.Is(err, ErrNotFound) {
		// The index refused it: another worker holds the week, or finished
		// it between our check and the insert.
		var status string
		if err := s.Pool.QueryRow(ctx, `SELECT status FROM payout_runs
			WHERE period_start = $1 AND status IN ('running', 'succeeded') LIMIT 1`, period).Scan(&status); err == nil && status == PayoutRunSucceeded {
			return PayoutRun{}, PayoutPeriodDone, interrupted, nil
		}
		return PayoutRun{}, PayoutPeriodBusy, interrupted, nil
	}
	if err != nil {
		return PayoutRun{}, "", interrupted, err
	}
	return run, PayoutClaimed, interrupted, nil
}

func (s *Store) failStalePayoutRuns(ctx context.Context, staleAfter time.Duration) ([]PayoutRun, error) {
	if staleAfter <= 0 {
		return nil, nil
	}
	rows, err := s.Pool.Query(ctx, `
		UPDATE payout_runs SET status = 'failed', finished_at = now(), error = $2
		WHERE status = 'running' AND started_at < now() - make_interval(secs => $1)
		RETURNING `+payoutRunCols, staleAfter.Seconds(), interruptedRunError)
	if err != nil {
		return nil, wrapErr("failStalePayoutRuns: query", err)
	}
	defer rows.Close()
	var out []PayoutRun
	for rows.Next() {
		r, err := scanPayoutRun(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// StartManualPayoutRun records a "Run now" from admin. Manual runs aren't
// tied to a week and are never refused.
func (s *Store) StartManualPayoutRun(ctx context.Context, by string) (PayoutRun, error) {
	return scanPayoutRun(s.Pool.QueryRow(ctx, `
		INSERT INTO payout_runs (id, trigger, triggered_by) VALUES ($1, 'manual', $2)
		RETURNING `+payoutRunCols, newStoreID("prun"), by))
}

// FinishPayoutRun records how a run ended: its counts (also for a run that
// failed partway, whose drafts so far stay) and its error, if any.
func (s *Store) FinishPayoutRun(ctx context.Context, id string, res PayoutRunResult, runErr error) (PayoutRun, error) {
	var total int64
	for _, p := range res.Created {
		total += p.AmountMinor
	}
	status, msg := PayoutRunSucceeded, ""
	if runErr != nil {
		status, msg = PayoutRunFailed, truncateRunError(runErr.Error())
	}
	return scanPayoutRun(s.Pool.QueryRow(ctx, `
		UPDATE payout_runs SET status = $2, finished_at = now(), drafted_count = $3, drafted_total_minor = $4,
			no_account_count = $5, below_minimum_count = $6, error = $7
		WHERE id = $1
		RETURNING `+payoutRunCols,
		id, status, len(res.Created), total, len(res.NoAccount), len(res.BelowMinimum), msg))
}

func truncateRunError(s string) string {
	r := []rune(strings.TrimSpace(s))
	if len(r) > 1000 {
		r = r[:1000]
	}
	return string(r)
}

// PayoutRuns lists runs newest first.
func (s *Store) PayoutRuns(ctx context.Context, limit int) ([]PayoutRun, error) {
	if limit <= 0 || limit > 500 {
		limit = 100
	}
	rows, err := s.Pool.Query(ctx, `SELECT `+payoutRunCols+` FROM payout_runs ORDER BY started_at DESC LIMIT $1`, limit)
	if err != nil {
		return nil, wrapErr("PayoutRuns: query", err)
	}
	defer rows.Close()
	out := []PayoutRun{}
	for rows.Next() {
		r, err := scanPayoutRun(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// PayoutAlertRecipients lists the email addresses of active admin
// accounts granted perm, directly or through their group. Super-admins,
// who hold every permission implicitly, aren't included: the caller adds
// them as a fallback.
func (s *Store) PayoutAlertRecipients(ctx context.Context, perm string) ([]string, error) {
	rows, err := s.Pool.Query(ctx, `
		SELECT DISTINCT lower(u.email)
		FROM users u
		LEFT JOIN admin_groups g ON g.id = u.admin_group_id
		WHERE u.role = 'admin' AND u.account_status = 'active' AND u.email <> ''
			AND ($1 = ANY(COALESCE(u.admin_permissions, '{}')) OR $1 = ANY(COALESCE(g.permissions, '{}')))
		ORDER BY 1`, perm)
	if err != nil {
		return nil, wrapErr("PayoutAlertRecipients: select from users", err)
	}
	defer rows.Close()
	out := []string{}
	for rows.Next() {
		var e string
		if err := rows.Scan(&e); err != nil {
			return nil, wrapErr("PayoutAlertRecipients: read row", err)
		}
		out = append(out, e)
	}
	return out, rows.Err()
}
