package httpapi

// Data retention (BG13). Tables that only grew are pruned once a day, each
// on its own keep period, so the database stays small and personal data
// isn't kept longer than it's needed (Personal Data Protection Act).
//
// Each policy's period is RETENTION_<NAME>_DAYS (e.g.
// RETENTION_PLACE_EVENTS_DAYS=400), "off" to keep that table forever. A
// value under the policy's minimum is raised to it, so a typo can't wipe
// data a screen still reads. Raw spot activity and the AI call log are
// rolled up into daily counts before their rows go. Admins see every
// period, including those other jobs enforce, under System > Background
// jobs (GET /admin/system/retention).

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
)

const dataRetentionTask = "data_retention"

// retentionPolicy is one table's keep period.
type retentionPolicy struct {
	name    string // RETENTION_<NAME>_DAYS and the admin row id
	table   string
	what    string // what gets deleted, in plain words
	defDays int
	minDays int
	rollup  string // table that keeps daily counts of what's deleted
}

// retentionPolicies are pruned by the data_retention task, in this order.
var retentionPolicies = []retentionPolicy{
	{name: "user_sessions", table: "user_sessions", defDays: 30, minDays: 1,
		what: "Sign-in sessions that expired or were signed out"},
	{name: "password_reset_tokens", table: "password_reset_tokens", defDays: 1, minDays: 1,
		what: "Password reset links that expired or were used"},
	{name: "email_verification_tokens", table: "email_verification_tokens", defDays: 1, minDays: 1,
		what: "Email confirmation links that expired"},
	{name: "phone_verifications", table: "phone_verifications", defDays: 1, minDays: 1,
		what: "Phone confirmation codes that expired"},
	{name: "weather_cache", table: "weather_cache", defDays: 1, minDays: 1,
		what: "Expired weather forecasts"},
	{name: "place_details_cache", table: "place_details_cache", defDays: 1, minDays: 1,
		what: "Expired Google place details"},
	{name: "geo_place_queries", table: "geo_place_queries", defDays: 180, minDays: 7,
		what: "Remembered place lookups for saved links (looked up again when needed)"},
	{name: "link_extractions", table: "link_extractions", defDays: 90, minDays: 7,
		what: "Finished saved-link extractions that no traveller has saved any more"},
	{name: "vendor_notifications", table: "vendor_notifications", defDays: 180, minDays: 30,
		what: "Business notifications"},
	// Vendor reports read at most 90 days plus the 90 before; the admin
	// growth chart's active travellers read up to 365 days.
	{name: "place_events", table: "place_events", defDays: 400, minDays: 366, rollup: "place_event_daily",
		what: "Raw spot activity (views, taps, directions); daily counts are kept"},
	// The admin AI usage page reads 30 days.
	{name: "ai_usage_events", table: "ai_usage_events", defDays: 90, minDays: 31, rollup: "ai_usage_daily",
		what: "Raw AI call log; daily totals are kept"},
	// Core engine events (engine_events.go); learning reads recent weeks.
	{name: "engine_events", table: "engine_events", defDays: 400, minDays: 90,
		what: "Matching activity per traveller (impressions, chips, overrides, prompts)"},
	// How long travellers stayed at saved places, and that they passed
	// them, for "Learn my taste" (taste.go) and the vendor "People passing
	// by" counts (passers_by.go); what was learned is kept in the profile.
	{name: "dwell_events", table: "engine_events:dwell", defDays: 90, minDays: 30,
		what: "Stays at and passes by saved places (Learn my taste, People passing by)"},
	{name: "r2_orphan_reports", table: "r2_orphan_reports", defDays: 180, minDays: 7,
		what: "Old storage orphan reports"},
}

func (p retentionPolicy) envVar() string {
	return "RETENTION_" + strings.ToUpper(p.name) + "_DAYS"
}

// keepDays is the policy's period: days > 0, or forever. fromEnv says the
// value came from the environment.
func (p retentionPolicy) keepDays(getenv func(string) string) (days int, forever, fromEnv bool) {
	raw := strings.ToLower(strings.TrimSpace(getenv(p.envVar())))
	switch raw {
	case "":
		return p.defDays, false, false
	case "off", "0", "forever", "never", "false":
		return 0, true, true
	}
	n, err := strconv.Atoi(raw)
	if err != nil || n < 0 {
		log.Printf("data retention: ignoring %s=%q (want a number of days, or off)", p.envVar(), raw)
		return p.defDays, false, false
	}
	if n < p.minDays {
		log.Printf("data retention: %s=%d is under the minimum, using %d days", p.envVar(), n, p.minDays)
		n = p.minDays
	}
	return n, false, true
}

// retentionTuning are the limits of one pass.
type retentionTuning struct {
	batch      int // rows per delete (RETENTION_BATCH)
	rollupDays int // days rolled up per table per pass (RETENTION_ROLLUP_MAX_DAYS)
}

func retentionTuningFromEnv(getenv func(string) string) retentionTuning {
	t := retentionTuning{batch: 5000, rollupDays: 31}
	num := func(key string, dst *int, lo, hi int) {
		raw := strings.TrimSpace(getenv(key))
		if raw == "" {
			return
		}
		n, err := strconv.Atoi(raw)
		if err != nil || n < lo || n > hi {
			log.Printf("data retention: ignoring %s=%q (want %d-%d)", key, raw, lo, hi)
			return
		}
		*dst = n
	}
	num("RETENTION_BATCH", &t.batch, 100, 100000)
	num("RETENTION_ROLLUP_MAX_DAYS", &t.rollupDays, 1, 3660)
	return t
}

// zoneDay is the calendar day of t in zone, at midnight UTC (only its
// date is used).
func zoneDay(t time.Time, zone string) time.Time {
	loc, err := time.LoadLocation(zone)
	if err != nil {
		log.Printf("data retention: time zone %q not found (%v), counting days in UTC", zone, err)
		loc = time.UTC
	}
	y, m, d := t.In(loc).Date()
	return time.Date(y, m, d, 0, 0, 0, 0, time.UTC)
}

// RunDataRetention runs one pass of every policy at now. One table's
// failure doesn't stop the others; all failures are returned together.
func (s *Server) RunDataRetention(ctx context.Context, now time.Time) error {
	tune := retentionTuningFromEnv(os.Getenv)
	var errs []error
	for _, p := range retentionPolicies {
		days, forever, _ := p.keepDays(os.Getenv)
		if forever {
			continue
		}
		cutoff := now.Add(-time.Duration(days) * 24 * time.Hour)
		var deleted int64
		var err error
		switch p.rollup {
		case "place_event_daily":
			r, e := s.Store.RollupPlaceEvents(ctx, zoneDay(cutoff, "Asia/Colombo"), tune.rollupDays)
			deleted, err = r.Deleted, e
			if r.More {
				log.Printf("data retention: %s has older days left, the next pass continues", p.table)
			}
		case "ai_usage_daily":
			r, e := s.Store.RollupAIUsage(ctx, zoneDay(cutoff, "America/Los_Angeles"), tune.rollupDays)
			deleted, err = r.Deleted, e
			if r.More {
				log.Printf("data retention: %s has older days left, the next pass continues", p.table)
			}
		default:
			deleted, err = s.Store.PruneBefore(ctx, p.table, cutoff, tune.batch)
		}
		if err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", p.table, err))
		}
		if deleted > 0 {
			log.Printf("data retention: %s: deleted %d rows older than %d days", p.table, deleted, days)
		}
		// Record even a failed pass, with what it managed before failing.
		if rerr := s.Store.RecordRetentionRun(context.WithoutCancel(ctx), p.name, now, deleted, err); rerr != nil {
			log.Printf("data retention: record %s: %v", p.name, rerr)
		}
	}
	return errors.Join(errs...)
}

// dataRetentionSchedule runs the pass daily at 03:30 Sri Lanka time, when
// the app is quietest.
type dataRetentionSchedule struct{}

func (dataRetentionSchedule) Next(t time.Time) time.Time {
	return nextDailyLocal(t, 3*time.Hour+30*time.Minute)
}

// nextDailyLocal is the next time of day `at` in Sri Lanka after now.
func nextDailyLocal(now time.Time, at time.Duration) time.Time {
	next := startOfLocalDay(now).Add(at)
	if !next.After(now) {
		next = startOfLocalDay(now).AddDate(0, 0, 1).Add(at)
	}
	return next
}

// ---- admin ----

func (s *Server) registerRetentionAdminRoutes(r chi.Router) {
	r.With(s.RequireAdminPermission(PermJobsView)).Get("/admin/system/retention", s.handleAdminRetention)
}

type retentionPolicyView struct {
	Name         string     `json:"name"`
	Table        string     `json:"table"`
	What         string     `json:"what"`
	KeepDays     int        `json:"keepDays"` // 0 with forever
	Forever      bool       `json:"forever"`
	DefaultDays  int        `json:"defaultDays"`
	MinDays      int        `json:"minDays"`
	EnvVar       string     `json:"envVar"`
	FromEnv      bool       `json:"fromEnv"`
	RollupTable  string     `json:"rollupTable,omitempty"`
	RowsEstimate *int64     `json:"rowsEstimate,omitempty"`
	LastRunAt    *time.Time `json:"lastRunAt,omitempty"`
	LastDeleted  int64      `json:"lastDeleted"`
	TotalDeleted int64      `json:"totalDeleted"`
	LastError    string     `json:"lastError,omitempty"`
}

// retentionElsewhere is a keep period another job enforces, listed so the
// page shows every period in one place.
type retentionElsewhere struct {
	Table string `json:"table"`
	What  string `json:"what"`
	Keep  string `json:"keep"`
	Job   string `json:"job"`
}

func dayText(d time.Duration) string {
	n := int(d / (24 * time.Hour))
	if n == 1 {
		return "1 day"
	}
	return fmt.Sprintf("%d days", n)
}

func otherRetention() []retentionElsewhere {
	recon := reconConfigFromEnv(os.Getenv)
	return []retentionElsewhere{
		{"email_messages", "Email log", "bodies " + dayText(emailBodyRetention) + ", rows " + dayText(emailRowRetention), "email_retention"},
		{"outbox_events", "Event outbox", "published " + dayText(outboxPublishedRetention) + ", failed " + dayText(outboxFailedRetention) + ", never relayed " + dayText(outboxUnrelayedRetention), "outbox_retention"},
		{"payment_webhook_rejections", "Rejected payment webhooks", dayText(webhookRejectionRetention), "housekeeping"},
		{"user_push_tokens", "Push tokens of devices not seen", dayText(pushTokenStaleAfter), "housekeeping"},
		{"pending_uploads", "Upload links never used", "until they expire", "housekeeping"},
		{"auth_attempts", "Sign-in attempt windows and one-time sign-in codes", "until they expire", "housekeeping"},
		{"search_log", "Raw searches (rolled up for business insights)", dayText(searchLogRetention), "vendor_insights"},
		{"traveller_presence", "Rough traveller areas", dayText(presenceRetention), "presence_prune"},
		{"payment_recon_flags", "Resolved payment check flags", dayText(recon.Retention), paymentReconTask},
		{"ad_serves", "Per-traveller ad counts (totals kept in ad_daily)", "1 day", "offer_schedules"},
		{"message_sends", "SMS and WhatsApp send log", "30 days", "on each send"},
		{"phone_code_sends", "Phone code send log", "2 days", "on each send"},
	}
}

func (s *Server) handleAdminRetention(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	runs, err := s.Store.RetentionRuns(ctx)
	if err != nil {
		storeErr(w, err)
		return
	}
	tables := make([]string, 0, len(retentionPolicies))
	for _, p := range retentionPolicies {
		tables = append(tables, p.table)
	}
	estimates, err := s.Store.TableRowEstimates(ctx, tables)
	if err != nil {
		storeErr(w, err)
		return
	}
	policies := make([]retentionPolicyView, 0, len(retentionPolicies))
	for _, p := range retentionPolicies {
		keep, forever, fromEnv := p.keepDays(os.Getenv)
		v := retentionPolicyView{
			Name: p.name, Table: p.table, What: p.what, KeepDays: keep, Forever: forever,
			DefaultDays: p.defDays, MinDays: p.minDays, EnvVar: p.envVar(), FromEnv: fromEnv, RollupTable: p.rollup,
		}
		if n, ok := estimates[p.table]; ok {
			v.RowsEstimate = &n
		}
		if run, ok := runs[p.name]; ok {
			at := run.LastRunAt
			v.LastRunAt, v.LastDeleted, v.TotalDeleted, v.LastError = &at, run.LastDeleted, run.TotalDeleted, run.LastError
		}
		policies = append(policies, v)
	}
	latest, err := s.Store.LatestR2OrphanReport(ctx)
	if err != nil {
		storeErr(w, err)
		return
	}
	cfg := r2OrphanConfigFromEnv(os.Getenv)
	now := time.Now()
	writeJSON(w, http.StatusOK, map[string]any{
		"task":      dataRetentionTask,
		"nextRunAt": dataRetentionSchedule{}.Next(now),
		"policies":  policies,
		"elsewhere": otherRetention(),
		"storage": map[string]any{
			"task":       r2OrphanTask,
			"configured": s.objectLister() != nil,
			"graceDays":  cfg.graceDays,
			"nextRunAt":  r2OrphanSchedule{}.Next(now),
			"latest":     latest,
		},
	})
}
