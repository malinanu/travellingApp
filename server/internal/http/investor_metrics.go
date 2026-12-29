package httpapi

// Investor metrics (admin "Metrics" page): active users, weekly retention
// cohorts, the activation funnel and marketplace totals, each with a plain
// definition sent alongside the number, plus CSV exports for the deck.
//
// Where the numbers come from:
//   - Every signed-in request from the traveller app records the user as
//     active that Sri Lanka day (user_activity_days; noteAppActivity below,
//     one write per user per day per API instance).
//   - The worker's investor_metrics task rolls those days up into
//     metrics_daily / metrics_cohorts / metrics_user_milestones
//     (store: RebuildInvestorMetrics). The page reads the rollups.
//   - Marketplace totals are counted live from claims, bookings and refunds.
//
// Left out of everything: admins and vendors (only role traveller counts),
// accounts with demo privilege, and test accounts by e-mail
// (METRICS_EXCLUDE_EMAILS) or id (METRICS_EXCLUDE_USER_IDS).

import (
	"context"
	"encoding/csv"
	"fmt"
	"log"
	"math"
	"net/http"
	"os"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/spotto/server/internal/auth"
	"github.com/spotto/server/internal/brand"
	"github.com/spotto/server/internal/domain"
	"github.com/spotto/server/internal/store/postgres"
)

// PermMetricsView opens the Metrics page and its exports.
const PermMetricsView = "metrics.view"

// investorMetricsTask is the worker's rollup task (JOB_INTERVAL_INVESTOR_METRICS).
const investorMetricsTask = "investor_metrics"

// defaultMetricsExcludeEmails are the test addresses seed data, demo logins
// and test suites use. "*" is a wildcard; an entry without one matches the
// end of the address.
const defaultMetricsExcludeEmails = "@spotto.dev,@driftwood.dev,.test,@example.com,@example.org,@example.net"

var (
	metricsCfgOnce sync.Once
	metricsCfg     postgres.MetricsConfig
	metricsMaxDays int
)

// investorMetricsConfig reads the METRICS_* settings once per process.
func investorMetricsConfig() (postgres.MetricsConfig, int) {
	metricsCfgOnce.Do(func() {
		raw, ok := os.LookupEnv("METRICS_EXCLUDE_EMAILS")
		if !ok {
			raw = defaultMetricsExcludeEmails
		}
		metricsCfg = postgres.MetricsConfig{
			ExcludeEmailLike:   emailLikePatterns(raw),
			ExcludeUserIDs:     splitList(os.Getenv("METRICS_EXCLUDE_USER_IDS")),
			HistoryDays:        envIntInRange("METRICS_HISTORY_DAYS", 730, 60, 3650),
			RecomputeDays:      envIntInRange("METRICS_RECOMPUTE_DAYS", 35, 2, 400),
			CohortWeeks:        envIntInRange("METRICS_COHORT_WEEKS", 8, 1, 26),
			CohortHistoryWeeks: envIntInRange("METRICS_COHORT_HISTORY_WEEKS", 26, 4, 156),
		}
		metricsMaxDays = envIntInRange("METRICS_MAX_RANGE_DAYS", 366, 7, 3650)
	})
	return metricsCfg, metricsMaxDays
}

func splitList(raw string) []string {
	out := []string{}
	for _, p := range strings.Split(raw, ",") {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}

// emailLikePatterns turns "@spotto.dev,*+test@*" into lower-case LIKE
// patterns: "*" becomes %, LIKE's own % and _ are escaped, and an entry
// with no "*" matches the end of the address.
func emailLikePatterns(raw string) []string {
	out := []string{}
	esc := strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)
	for _, p := range splitList(strings.ToLower(raw)) {
		like := strings.ReplaceAll(esc.Replace(p), "*", "%")
		if !strings.Contains(p, "*") {
			like = "%" + like
		}
		out = append(out, like)
	}
	return out
}

// ---------------------------------------------------------------- activity

// activitySeen remembers which users this instance has already recorded
// as active today, so only the first request of the day writes.
type activitySeen struct {
	mu   sync.Mutex
	day  string
	seen map[string]struct{}
}

// maxActivitySeen bounds the memory; past it the set starts over and a
// few users get a second (harmless, ON CONFLICT) write.
const maxActivitySeen = 200_000

func (a *activitySeen) has(day, userID string) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.day != day {
		return false
	}
	_, ok := a.seen[userID]
	return ok
}

func (a *activitySeen) add(day, userID string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.day != day || a.seen == nil || len(a.seen) >= maxActivitySeen {
		a.day, a.seen = day, map[string]struct{}{}
	}
	a.seen[userID] = struct{}{}
}

var (
	appActivity     activitySeen
	activityErrMu   sync.Mutex
	activityErrLast time.Time
)

// activityPlatform tells iPhone from Android by the device label the app
// sends (X-Spotto-Device): iOS models are "iPhone…"/"iPad…" or the default
// "… app (iOS)"; Android sends the maker and model or "… (android)".
// Anything else (desktop, missing header) is unknown.
func activityPlatform(r *http.Request) string {
	if p := strings.ToLower(strings.TrimSpace(r.Header.Get("X-Spotto-Platform"))); p == "ios" || p == "android" {
		return p
	}
	label := strings.ToLower(strings.TrimSpace(r.Header.Get("X-Spotto-Device")))
	switch {
	case label == "":
		return "unknown"
	case strings.HasPrefix(label, "iphone"), strings.HasPrefix(label, "ipad"), strings.HasPrefix(label, "ipod"),
		strings.Contains(label, "(ios)"):
		return "ios"
	case strings.Contains(label, "(macos)"), strings.Contains(label, "(windows)"), strings.Contains(label, "(linux)"),
		strings.Contains(label, "(fuchsia)"), strings.Contains(label, "mozilla"), strings.Contains(label, "dart/"):
		return "unknown"
	}
	return "android"
}

// noteAppActivity records a traveller as active today on their first
// signed-in app request of the day. It never fails the request.
func (s *Server) noteAppActivity(r *http.Request, c *auth.Claims) {
	if c == nil || c.Role != domain.RoleTraveller || sessionClient(r) != "app" || s.Store == nil || c.Subject == "" {
		return
	}
	today := colomboToday(time.Now())
	day := today.Format("2006-01-02")
	if appActivity.has(day, c.Subject) {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
	defer cancel()
	if err := s.Store.RecordUserActivity(ctx, c.Subject, today, activityPlatform(r)); err != nil {
		activityErrMu.Lock()
		if time.Since(activityErrLast) > time.Minute {
			activityErrLast = time.Now()
			log.Printf("metrics: record activity: %v", err)
		}
		activityErrMu.Unlock()
		return
	}
	appActivity.add(day, c.Subject)
}

// runInvestorMetricsRollup is the worker task.
func (s *Server) runInvestorMetricsRollup(ctx context.Context) error {
	cfg, _ := investorMetricsConfig()
	run, err := s.Store.RebuildInvestorMetrics(ctx, cfg, time.Now())
	if err != nil {
		return fmt.Errorf("investor metrics rollup: %w", err)
	}
	if run.Full {
		log.Printf("investor metrics: full rebuild %s..%s, %d travellers, %s",
			run.From.Format("2006-01-02"), run.To.Format("2006-01-02"), run.Users, run.Duration)
	}
	return nil
}

// ---------------------------------------------------------------- routes

func (s *Server) registerInvestorMetricsRoutes(r chi.Router) {
	r.With(s.RequireAdminPermission(PermMetricsView)).Get("/admin/metrics/overview", s.handleAdminMetricsOverview)
	r.With(s.RequireAdminPermission(PermMetricsView)).Get("/admin/metrics/cohorts", s.handleAdminMetricsCohorts)
	r.With(s.RequireAdminPermission(PermMetricsView)).Get("/admin/metrics/funnel", s.handleAdminMetricsFunnel)
	r.With(s.RequireAdminPermission(PermMetricsView)).Get("/admin/metrics/marketplace", s.handleAdminMetricsMarketplace)
	r.With(s.RequireAdminPermission(PermMetricsView)).Get("/admin/metrics/export", s.handleAdminMetricsExport)
}

// metricsQuery is a parsed request: an inclusive range of Sri Lanka days,
// the same-length period before it, and the user filters.
type metricsQuery struct {
	From, To         time.Time // dates at UTC midnight
	PrevFrom, PrevTo time.Time
	Filter           postgres.MetricsFilter
}

func (q metricsQuery) days() int { return int(q.To.Sub(q.From).Hours()/24) + 1 }

var metricsAreaRe = regexp.MustCompile(`^[a-z0-9_-]{1,64}$`)

func dateOnly(t time.Time) time.Time {
	return time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, time.UTC)
}

// parseMetricsQuery reads from/to (YYYY-MM-DD, inclusive) and the
// filters. With no dates it is the 28 days ending yesterday, so every day
// shown is complete.
func parseMetricsQuery(v map[string][]string, now time.Time, maxDays int) (metricsQuery, error) {
	get := func(k string) string {
		if x := v[k]; len(x) > 0 {
			return strings.TrimSpace(x[0])
		}
		return ""
	}
	today := dateOnly(colomboToday(now))
	q := metricsQuery{To: today.AddDate(0, 0, -1)}
	q.From = q.To.AddDate(0, 0, -27)
	if raw := get("to"); raw != "" {
		t, err := time.Parse("2006-01-02", raw)
		if err != nil {
			return q, fmt.Errorf("The end date must be a date like 2027-01-31.")
		}
		q.To = t
		q.From = t.AddDate(0, 0, -27)
	}
	if raw := get("from"); raw != "" {
		t, err := time.Parse("2006-01-02", raw)
		if err != nil {
			return q, fmt.Errorf("The start date must be a date like 2027-01-01.")
		}
		q.From = t
	}
	if q.To.After(today) {
		return q, fmt.Errorf("The end date can't be after today.")
	}
	if q.From.After(q.To) {
		return q, fmt.Errorf("The start date must be on or before the end date.")
	}
	if q.days() > maxDays {
		return q, fmt.Errorf("Pick a range of at most %d days.", maxDays)
	}
	n := q.days()
	q.PrevTo = q.From.AddDate(0, 0, -1)
	q.PrevFrom = q.PrevTo.AddDate(0, 0, -(n - 1))

	q.Filter.Platform = strings.ToLower(get("platform"))
	switch q.Filter.Platform {
	case "", "all", "ios", "android", "unknown":
	default:
		return q, fmt.Errorf("Platform must be all, ios, android or unknown.")
	}
	q.Filter.Segment = strings.ToLower(get("segment"))
	switch q.Filter.Segment {
	case "", "all", "local", "visitor", "unknown":
	default:
		return q, fmt.Errorf("Segment must be all, local, visitor or unknown.")
	}
	q.Filter.Area = strings.ToLower(get("area"))
	if q.Filter.Area != "" && !metricsAreaRe.MatchString(q.Filter.Area) {
		return q, fmt.Errorf("That area isn't recognised.")
	}
	return q, nil
}

func (s *Server) metricsQuery(w http.ResponseWriter, r *http.Request) (metricsQuery, bool) {
	_, maxDays := investorMetricsConfig()
	q, err := parseMetricsQuery(r.URL.Query(), time.Now(), maxDays)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error()) // parseMetricsQuery's errors are written for the admin
		return q, false
	}
	return q, true
}

// ---------------------------------------------------------------- tiles

// metricTile is one headline number with the previous period's value and
// the definition shown under it. Format: count, decimal, percent or lkr
// (minor units).
type metricTile struct {
	ID         string   `json:"id"`
	Label      string   `json:"label"`
	Value      float64  `json:"value"`
	Previous   *float64 `json:"previous"`
	Format     string   `json:"format"`
	Definition string   `json:"definition"`
}

func ptr(f float64) *float64 { return &f }

func round1(f float64) float64 { return math.Round(f*10) / 10 }

// activitySummary is the headline user numbers for one period's series.
type activitySummary struct {
	AvgDAU     float64
	WAU, MAU   int
	Stickiness float64 // percent
	NewUsers   int
}

func summarizeActivity(days []postgres.MetricsDay) activitySummary {
	var sum activitySummary
	if len(days) == 0 {
		return sum
	}
	var dauTotal, ratioTotal float64
	ratioDays := 0
	for _, d := range days {
		dauTotal += float64(d.DAU)
		sum.NewUsers += d.NewUsers
		if d.MAU > 0 {
			ratioTotal += float64(d.DAU) / float64(d.MAU)
			ratioDays++
		}
	}
	sum.AvgDAU = round1(dauTotal / float64(len(days)))
	last := days[len(days)-1]
	sum.WAU, sum.MAU = last.WAU, last.MAU
	if ratioDays > 0 {
		sum.Stickiness = round1(ratioTotal / float64(ratioDays) * 100)
	}
	return sum
}

func activityTiles(cur, prev activitySummary) []metricTile {
	return []metricTile{
		{ID: "dau", Label: "Daily active users (avg)", Value: cur.AvgDAU, Previous: ptr(prev.AvgDAU), Format: "decimal",
			Definition: "Average per day of travellers who used the signed-in app at least once that day (Sri Lanka time)."},
		{ID: "wau", Label: "Weekly active users", Value: float64(cur.WAU), Previous: ptr(float64(prev.WAU)), Format: "count",
			Definition: "Travellers active on at least one of the 7 days ending on the period's last day."},
		{ID: "mau", Label: "Monthly active users", Value: float64(cur.MAU), Previous: ptr(float64(prev.MAU)), Format: "count",
			Definition: "Travellers active on at least one of the 30 days ending on the period's last day."},
		{ID: "stickiness", Label: "DAU / MAU", Value: cur.Stickiness, Previous: ptr(prev.Stickiness), Format: "percent",
			Definition: "Each day's active users divided by the 30-day active users that day, averaged over the period. Higher means people come back more often."},
		{ID: "new_users", Label: "New sign-ups", Value: float64(cur.NewUsers), Previous: ptr(float64(prev.NewUsers)), Format: "count",
			Definition: "Traveller accounts created in the period."},
	}
}

func marketplaceTiles(cur, prev postgres.MetricsMarketplace) []metricTile {
	take := func(m postgres.MetricsMarketplace) float64 {
		if m.GMVMinor == 0 {
			return 0
		}
		return round1(float64(m.CommissionMinor) / float64(m.GMVMinor) * 100)
	}
	return []metricTile{
		{ID: "active_vendors", Label: "Active vendors", Value: float64(cur.ActiveVendors), Previous: ptr(float64(prev.ActiveVendors)), Format: "count",
			Definition: "Vendors with at least one offer claim or booking by a counted traveller in the period."},
		{ID: "approved_vendors", Label: "Approved vendors (now)", Value: float64(cur.ApprovedVendors), Format: "count",
			Definition: "Vendors approved and listed today. Not a period number, so there is no comparison."},
		{ID: "live_offers", Label: "Offers live (now)", Value: float64(cur.LiveOffers), Format: "count",
			Definition: "Offers live right now at approved vendors, not taken down."},
		{ID: "claims", Label: "Offer claims", Value: float64(cur.Claims), Previous: ptr(float64(prev.Claims)), Format: "count",
			Definition: "Offers claimed by travellers in the period, voided claims left out."},
		{ID: "redemptions", Label: "Redemptions", Value: float64(cur.Redemptions), Previous: ptr(float64(prev.Redemptions)), Format: "count",
			Definition: "Claimed offers redeemed at the vendor in the period."},
		{ID: "bookings", Label: "Bookings", Value: float64(cur.Bookings), Previous: ptr(float64(prev.Bookings)), Format: "count",
			Definition: "Bookings made in the period that were confirmed (later cancellations included; unpaid holds that expired are not)."},
		{ID: "gmv", Label: "GMV", Value: float64(cur.GMVMinor), Previous: ptr(float64(prev.GMVMinor)), Format: "lkr",
			Definition: "Total paid for bookings made in the period (LKR, before refunds)."},
		{ID: "commission", Label: "Booking commission", Value: float64(cur.CommissionMinor), Previous: ptr(float64(prev.CommissionMinor)), Format: "lkr",
			Definition: brand.Name + "'s commission on those paid bookings, as fixed when each was made."},
		{ID: "take_rate", Label: "Take rate", Value: take(cur), Previous: ptr(take(prev)), Format: "percent",
			Definition: "Booking commission divided by GMV."},
		{ID: "per_guest_fees", Label: "Per-guest fees", Value: float64(cur.PerGuestFeeMinor), Previous: ptr(float64(prev.PerGuestFeeMinor)), Format: "lkr",
			Definition: "Fees vendors owe for seated guests on free table bookings made in the period (charged at check-in)."},
		{ID: "refunds", Label: "Refunds", Value: float64(cur.RefundsMinor), Previous: ptr(float64(prev.RefundsMinor)), Format: "lkr",
			Definition: "Money refunded to travellers in the period (gateway or paid back by hand)."},
	}
}

// ---------------------------------------------------------------- handlers

const metricsExclusionNote = "Admins, vendors, accounts with demo privilege and test accounts are left out of every number."

func (s *Server) handleAdminMetricsOverview(w http.ResponseWriter, r *http.Request) {
	q, ok := s.metricsQuery(w, r)
	if !ok {
		return
	}
	ctx := r.Context()
	state, err := s.Store.InvestorMetricsState(ctx)
	if err != nil {
		storeErr(w, err)
		return
	}
	cur, err := s.Store.InvestorDailySeries(ctx, q.From, q.To, q.Filter)
	if err != nil {
		storeErr(w, err)
		return
	}
	prev, err := s.Store.InvestorDailySeries(ctx, q.PrevFrom, q.PrevTo, q.Filter)
	if err != nil {
		storeErr(w, err)
		return
	}
	areas, err := s.Store.InvestorAreas(ctx)
	if err != nil {
		storeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"period":   metricsPeriod(q),
		"rollup":   state,
		"areas":    areas,
		"tiles":    activityTiles(summarizeActivity(cur), summarizeActivity(prev)),
		"daily":    cur,
		"note":     metricsExclusionNote,
		"activity": "Active means the traveller used the signed-in app at least once that Sri Lanka day. Days before this tracking went live are rebuilt from what people did and when they signed in, so they can count a little low.",
	})
}

func metricsPeriod(q metricsQuery) map[string]any {
	return map[string]any{
		"from": q.From.Format("2006-01-02"), "to": q.To.Format("2006-01-02"),
		"previousFrom": q.PrevFrom.Format("2006-01-02"), "previousTo": q.PrevTo.Format("2006-01-02"),
		"days": q.days(),
		"filters": map[string]string{
			"platform": orAllStr(q.Filter.Platform), "segment": orAllStr(q.Filter.Segment), "area": orAllStr(q.Filter.Area),
		},
	}
}

func orAllStr(v string) string {
	if v == "" {
		return "all"
	}
	return v
}

// cohortAverages is the retention per week offset across all cohorts that
// have reached it, weighted by cohort size, in percent.
func cohortAverages(cohorts []postgres.MetricsCohort) []float64 {
	longest := 0
	for _, c := range cohorts {
		if len(c.Retained) > longest {
			longest = len(c.Retained)
		}
	}
	out := make([]float64, longest)
	for k := 0; k < longest; k++ {
		var kept, size int
		for _, c := range cohorts {
			if k < len(c.Retained) {
				kept += c.Retained[k]
				size += c.Size
			}
		}
		if size > 0 {
			out[k] = round1(float64(kept) / float64(size) * 100)
		}
	}
	return out
}

func (s *Server) handleAdminMetricsCohorts(w http.ResponseWriter, r *http.Request) {
	q, ok := s.metricsQuery(w, r)
	if !ok {
		return
	}
	cohorts, err := s.Store.InvestorCohorts(r.Context(), q.From, q.To, q.Filter)
	if err != nil {
		storeErr(w, err)
		return
	}
	cfg, _ := investorMetricsConfig()
	writeJSON(w, http.StatusOK, map[string]any{
		"period":     metricsPeriod(q),
		"weeks":      cfg.CohortWeeks,
		"cohorts":    cohorts,
		"average":    cohortAverages(cohorts),
		"definition": "Travellers grouped by the week they signed up (weeks start Monday, Sri Lanka time). Week N is the share of that group active at least once in the Nth week after their sign-up week; week 0 is the sign-up week itself. Only weeks that have ended are shown. The average row weights each group by its size.",
		"note":       metricsExclusionNote,
	})
}

type funnelStep struct {
	ID         string `json:"id"`
	Label      string `json:"label"`
	Count      int    `json:"count"`
	Definition string `json:"definition"`
}

func funnelSteps(f postgres.MetricsFunnel) []funnelStep {
	return []funnelStep{
		{ID: "signed_up", Label: "Signed up", Count: f.SignedUp,
			Definition: "Traveller accounts created in the period. App installs aren't counted: the app sends nothing before sign-up."},
		{ID: "onboarded", Label: "Finished onboarding", Count: f.Onboarded,
			Definition: "Answered the sign-up questions (or picked a travel style or interests on older app versions)."},
		{ID: "saved_spot", Label: "Saved a place", Count: f.SavedSpot,
			Definition: "Saved at least one place."},
		{ID: "rated", Label: "Checked in or rated a vibe", Count: f.Rated,
			Definition: "Checked in at a place or submitted a vibe rating at least once."},
		{ID: "converted", Label: "Claimed an offer or booked", Count: f.Converted,
			Definition: "Claimed an offer (not voided) or made a confirmed booking at least once."},
	}
}

func (s *Server) handleAdminMetricsFunnel(w http.ResponseWriter, r *http.Request) {
	q, ok := s.metricsQuery(w, r)
	if !ok {
		return
	}
	f, err := s.Store.InvestorFunnel(r.Context(), q.From, q.To, q.Filter)
	if err != nil {
		storeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"period":     metricsPeriod(q),
		"steps":      funnelSteps(f),
		"definition": "Of the travellers who signed up in the period, how many have done each step so far (at any time after signing up). Steps are counted on their own, so a later step can be higher than an earlier one.",
		"note":       metricsExclusionNote,
	})
}

func (s *Server) handleAdminMetricsMarketplace(w http.ResponseWriter, r *http.Request) {
	q, ok := s.metricsQuery(w, r)
	if !ok {
		return
	}
	cur, prev, err := s.marketplaceBoth(r.Context(), q)
	if err != nil {
		storeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"period":   metricsPeriod(q),
		"currency": domain.PackageCurrency,
		"current":  cur,
		"previous": prev,
		"tiles":    marketplaceTiles(cur, prev),
		"note":     "Counted live. Claims, bookings and refunds by test or demo travellers, or at vendors owned by a test or demo account, are left out. The area, segment and platform filters don't apply here. Vendor subscription revenue (MRR) is on the dashboard.",
	})
}

func (s *Server) marketplaceBoth(ctx context.Context, q metricsQuery) (cur, prev postgres.MetricsMarketplace, err error) {
	cfg, _ := investorMetricsConfig()
	if cur, err = s.Store.InvestorMarketplace(ctx, cfg, q.From, q.To); err != nil {
		return
	}
	prev, err = s.Store.InvestorMarketplace(ctx, cfg, q.PrevFrom, q.PrevTo)
	return
}

// ---------------------------------------------------------------- CSV

// newMetricsCSV starts a download that Excel opens as UTF-8 (BOM, CRLF).
func newMetricsCSV(w http.ResponseWriter, filename string) *csv.Writer {
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="`+filename+`"`)
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write([]byte("\xEF\xBB\xBF"))
	cw := csv.NewWriter(w)
	cw.UseCRLF = true
	return cw
}

// tileCell writes a tile's value the way a spreadsheet reads it: money in
// LKR with two decimals, percentages as numbers.
func tileCell(format string, v float64) string {
	switch format {
	case "lkr":
		return strconv.FormatFloat(v/100, 'f', 2, 64)
	case "count":
		return strconv.FormatFloat(v, 'f', 0, 64)
	}
	return strconv.FormatFloat(v, 'f', 1, 64)
}

func tileUnit(format string) string {
	switch format {
	case "lkr":
		return "LKR"
	case "percent":
		return "%"
	}
	return ""
}

func changePct(cur float64, prev *float64) string {
	if prev == nil || *prev == 0 {
		return ""
	}
	return strconv.FormatFloat(round1((cur-*prev) / *prev * 100), 'f', 1, 64)
}

func (s *Server) handleAdminMetricsExport(w http.ResponseWriter, r *http.Request) {
	q, ok := s.metricsQuery(w, r)
	if !ok {
		return
	}
	ctx := r.Context()
	report := r.URL.Query().Get("report")
	stamp := q.From.Format("2006-01-02") + "-to-" + q.To.Format("2006-01-02")
	switch report {
	case "", "summary":
		cur, err := s.Store.InvestorDailySeries(ctx, q.From, q.To, q.Filter)
		if err != nil {
			storeErr(w, err)
			return
		}
		prev, err := s.Store.InvestorDailySeries(ctx, q.PrevFrom, q.PrevTo, q.Filter)
		if err != nil {
			storeErr(w, err)
			return
		}
		mCur, mPrev, err := s.marketplaceBoth(ctx, q)
		if err != nil {
			storeErr(w, err)
			return
		}
		funnel, err := s.Store.InvestorFunnel(ctx, q.From, q.To, q.Filter)
		if err != nil {
			storeErr(w, err)
			return
		}
		cohorts, err := s.Store.InvestorCohorts(ctx, q.From, q.To, q.Filter)
		if err != nil {
			storeErr(w, err)
			return
		}
		cw := newMetricsCSV(w, "spotto-metrics-summary-"+stamp+".csv")
		cw.Write([]string{"Section", "Metric", "Value", "Unit", "Previous period", "Change %", "Definition"})
		cw.Write([]string{"Period", "From", q.From.Format("2006-01-02"), "", q.PrevFrom.Format("2006-01-02"), "", "Sri Lanka days, inclusive."})
		cw.Write([]string{"Period", "To", q.To.Format("2006-01-02"), "", q.PrevTo.Format("2006-01-02"), "", ""})
		cw.Write([]string{"Period", "Filters", fmt.Sprintf("platform=%s segment=%s area=%s",
			orAllStr(q.Filter.Platform), orAllStr(q.Filter.Segment), orAllStr(q.Filter.Area)), "", "", "", metricsExclusionNote})
		writeTiles := func(section string, tiles []metricTile) {
			for _, t := range tiles {
				prevCell := ""
				if t.Previous != nil {
					prevCell = tileCell(t.Format, *t.Previous)
				}
				cw.Write([]string{section, t.Label, tileCell(t.Format, t.Value), tileUnit(t.Format), prevCell, changePct(t.Value, t.Previous), t.Definition})
			}
		}
		writeTiles("Users", activityTiles(summarizeActivity(cur), summarizeActivity(prev)))
		for _, st := range funnelSteps(funnel) {
			pct := ""
			if funnel.SignedUp > 0 {
				pct = strconv.FormatFloat(round1(float64(st.Count)/float64(funnel.SignedUp)*100), 'f', 1, 64) + "% of sign-ups"
			}
			cw.Write([]string{"Activation funnel", st.Label, strconv.Itoa(st.Count), "", "", "", strings.TrimSpace(st.Definition + " " + pct)})
		}
		for k, avg := range cohortAverages(cohorts) {
			cw.Write([]string{"Retention", fmt.Sprintf("Week %d retention (avg)", k), tileCell("percent", avg), "%", "", "",
				"Share of travellers active in week " + strconv.Itoa(k) + " after their sign-up week, over the sign-up weeks starting in the period that have reached it."})
		}
		writeTiles("Marketplace", marketplaceTiles(mCur, mPrev))
		cw.Flush()
	case "daily":
		days, err := s.Store.InvestorDailySeries(ctx, q.From, q.To, q.Filter)
		if err != nil {
			storeErr(w, err)
			return
		}
		cw := newMetricsCSV(w, "spotto-metrics-daily-"+stamp+".csv")
		cw.Write([]string{"Date", "Daily active users", "Weekly active users (7 days)", "Monthly active users (30 days)", "DAU/MAU %", "New sign-ups"})
		for _, d := range days {
			ratio := ""
			if d.MAU > 0 {
				ratio = strconv.FormatFloat(round1(float64(d.DAU)/float64(d.MAU)*100), 'f', 1, 64)
			}
			cw.Write([]string{d.Day, strconv.Itoa(d.DAU), strconv.Itoa(d.WAU), strconv.Itoa(d.MAU), ratio, strconv.Itoa(d.NewUsers)})
		}
		cw.Flush()
	case "cohorts":
		cohorts, err := s.Store.InvestorCohorts(ctx, q.From, q.To, q.Filter)
		if err != nil {
			storeErr(w, err)
			return
		}
		cfg, _ := investorMetricsConfig()
		cw := newMetricsCSV(w, "spotto-metrics-cohorts-"+stamp+".csv")
		head := []string{"Sign-up week (Monday)", "Travellers"}
		for k := 0; k <= cfg.CohortWeeks; k++ {
			head = append(head, fmt.Sprintf("Week %d %%", k))
		}
		cw.Write(head)
		for _, c := range cohorts {
			row := []string{c.Week, strconv.Itoa(c.Size)}
			for k := 0; k <= cfg.CohortWeeks; k++ {
				cell := ""
				if k < len(c.Retained) && c.Size > 0 {
					cell = strconv.FormatFloat(round1(float64(c.Retained[k])/float64(c.Size)*100), 'f', 1, 64)
				}
				row = append(row, cell)
			}
			cw.Write(row)
		}
		avg := []string{"Average (weighted)", ""}
		for _, a := range cohortAverages(cohorts) {
			avg = append(avg, strconv.FormatFloat(a, 'f', 1, 64))
		}
		for len(avg) < len(head) {
			avg = append(avg, "")
		}
		cw.Write(avg[:len(head)])
		cw.Flush()
	default:
		writeErr(w, http.StatusBadRequest, "Report must be summary, daily or cohorts.")
	}
}
