package httpapi

// Reel extraction queue for admins (BG11): saved links that are queued,
// being read, failed, caption-only or done, with the error, timing and
// video size of each; retry one now or give up on it; the Instagram cookie
// check and its alert; and the per-traveller daily link limit as an admin
// setting.
//
// The cookie check is the scheduled task reel_cookie_check (river_jobs.go).
// It reads the cookies file (YTDLP_COOKIES_FILE) for the Instagram session
// cookie and its expiry, looks at recent Instagram failures for yt-dlp's
// "log in" errors, and, when REEL_COOKIE_PROBE_URL is set, opens that one
// public reel with the cookies. Its result is stored in reel_cookie_health;
// a dead or expiring session shows up as a job-health problem
// (job_health.go), so the admin bell and GET /readyz/jobs report it.
//
// Settings (env, all optional):
//   REEL_COOKIE_WARN_DAYS   warn this many days before the session cookie expires (default 3)
//   REEL_COOKIE_FAIL_WINDOW how far back to look for login refusals (default 6h)
//   REEL_COOKIE_FAIL_MIN    login refusals in that window, with no success since, that mean dead (default 3)
//   REEL_COOKIE_PROBE_URL   a public Instagram reel to open on each check (default none)
//   INSPIRATION_DAILY_LIMIT_MAX highest daily link limit admin may set (default 500)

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

	"github.com/spotto/server/internal/domain"
	"github.com/spotto/server/internal/reelextract"
	"github.com/spotto/server/internal/store/postgres"
)

const (
	reelCookieTask          = "reel_cookie_check"
	reelCookieCheckInterval = 30 * time.Minute
	reelCookiePlatform      = "instagram"

	reelQueueDefaultLimit = 50
	reelQueueMaxLimit     = 200

	// msgReelStoppedByAdmin is what travellers see on a link an admin gave up on.
	msgReelStoppedByAdmin = "We couldn't read this link. Tap Retry to try again later."
)

// reelCookieConfig holds the cookie check's thresholds.
type reelCookieConfig struct {
	warnWithin time.Duration
	failWindow time.Duration
	failMin    int
	probeURL   string
}

func reelCookieConfigFromEnv(getenv func(string) string) reelCookieConfig {
	c := reelCookieConfig{warnWithin: 3 * 24 * time.Hour, failWindow: 6 * time.Hour, failMin: 3}
	if n, err := strconv.Atoi(strings.TrimSpace(getenv("REEL_COOKIE_WARN_DAYS"))); err == nil && n >= 0 {
		c.warnWithin = time.Duration(n) * 24 * time.Hour
	}
	if d, err := time.ParseDuration(strings.TrimSpace(getenv("REEL_COOKIE_FAIL_WINDOW"))); err == nil && d >= time.Minute {
		c.failWindow = d
	}
	if n, err := strconv.Atoi(strings.TrimSpace(getenv("REEL_COOKIE_FAIL_MIN"))); err == nil && n >= 1 {
		c.failMin = n
	}
	c.probeURL = strings.TrimSpace(getenv("REEL_COOKIE_PROBE_URL"))
	return c
}

// inspirationDailyLimitMax is the highest daily link limit admin may set.
func inspirationDailyLimitMax() int {
	if n, err := strconv.Atoi(strings.TrimSpace(os.Getenv("INSPIRATION_DAILY_LIMIT_MAX"))); err == nil && n >= 1 {
		return n
	}
	return 500
}

// inspirationDailyLimit is how many links a traveller may save a day: the
// admin's setting, else INSPIRATION_DAILY_LIMIT.
func (s *Server) inspirationDailyLimit(ctx context.Context) int {
	def := s.InspirationDailyLimit
	if s.Store == nil || s.Store.Pool == nil {
		return def
	}
	n, ok, err := s.Store.InspirationDailyLimitOverride(ctx)
	if err != nil {
		log.Printf("inspiration: read daily limit setting failed, using the default %d: %v", def, err)
		return def
	}
	if !ok || n < 1 {
		return def
	}
	if max := inspirationDailyLimitMax(); n > max {
		return max
	}
	return n
}

func (s *Server) registerReelQueueAdminRoutes(r chi.Router) {
	r.With(s.RequireAdminPermission(PermJobsView)).Get("/admin/system/reels", s.handleAdminReelQueue)
	manage := r.With(s.RequireAdminPermission(PermJobsManage))
	manage.Post("/admin/system/reels/retry", s.handleAdminReelRetry)
	manage.Post("/admin/system/reels/fail", s.handleAdminReelFail)
	manage.Put("/admin/system/reels/daily-limit", s.handleAdminReelDailyLimit)
}

type reelDailyLimitView struct {
	Limit      int  `json:"limit"`
	Default    int  `json:"default"`
	Max        int  `json:"max"`
	Overridden bool `json:"overridden"`
}

func (s *Server) reelDailyLimitView(ctx context.Context) (reelDailyLimitView, error) {
	v := reelDailyLimitView{Default: s.InspirationDailyLimit, Max: inspirationDailyLimitMax()}
	n, ok, err := s.Store.InspirationDailyLimitOverride(ctx)
	if err != nil {
		return v, fmt.Errorf("load inspiration daily limit override: %w", err)
	}
	v.Overridden = ok && n >= 1
	v.Limit = s.inspirationDailyLimit(ctx)
	return v, nil
}

var reelQueueStatuses = map[string]bool{
	domain.ExtractionPending: true, domain.ExtractionProcessing: true, domain.ExtractionFailed: true,
	domain.ExtractionPartial: true, domain.ExtractionDone: true,
}

// handleAdminReelQueue lists links in one status (?status=, default failed;
// ?limit=, default 50) with counts, the cookie check and the daily limit.
func (s *Server) handleAdminReelQueue(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	status := r.URL.Query().Get("status")
	if status == "" {
		status = domain.ExtractionFailed
	}
	if !reelQueueStatuses[status] {
		writeErr(w, http.StatusBadRequest, "Pick a status: pending, processing, failed, partial or done.")
		return
	}
	limit := reelQueueDefaultLimit
	if raw := r.URL.Query().Get("limit"); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 1 {
			writeErr(w, http.StatusBadRequest, "The limit must be a whole number of 1 or more.")
			return
		}
		limit = min(n, reelQueueMaxLimit)
	}
	counts, err := s.Store.ReelQueueCounts(ctx)
	if err != nil {
		writeInternalErr(w, err, "admin reels: load queue counts")
		return
	}
	items, err := s.Store.ReelQueue(ctx, status, limit)
	if err != nil {
		writeInternalErr(w, err, "admin reels: list queue status="+status)
		return
	}
	daily, err := s.reelDailyLimitView(ctx)
	if err != nil {
		writeInternalErr(w, err, "admin reels: load daily limit")
		return
	}
	var cookies *postgres.ReelCookieHealth
	if h, err := s.Store.ReelCookieHealth(ctx, reelCookiePlatform); err == nil {
		cookies = &h
	} else if !errors.Is(err, postgres.ErrNotFound) {
		log.Printf("admin reels: load cookie health failed, page shown without it: %v", err)
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"status": status, "counts": counts, "items": items,
		"dailyLimit": daily, "cookies": cookies,
	})
}

func readReelURL(w http.ResponseWriter, r *http.Request) (string, bool) {
	var req struct {
		URL string `json:"url"`
	}
	if !readJSON(w, r, &req) {
		return "", false
	}
	req.URL = strings.TrimSpace(req.URL)
	if req.URL == "" {
		writeErr(w, http.StatusBadRequest, "Enter the link's URL.")
		return "", false
	}
	return req.URL, true
}

// handleAdminReelRetry starts a failed, caption-only or waiting link over now.
func (s *Server) handleAdminReelRetry(w http.ResponseWriter, r *http.Request) {
	url, ok := readReelURL(w, r)
	if !ok {
		return
	}
	from, err := s.Store.AdminRetryExtraction(r.Context(), url)
	switch {
	case errors.Is(err, postgres.ErrNotFound):
		writeErr(w, http.StatusNotFound, "That link isn't in the queue.")
		return
	case errors.Is(err, postgres.ErrWrongState):
		writeErr(w, http.StatusConflict, "This link is being read right now. Try again when it finishes.")
		return
	case err != nil:
		writeInternalErr(w, err, "admin reels: retry link "+url)
		return
	}
	s.logAdminAction(r.Context(), "reels.retry", "link_extraction", url, map[string]any{"from": from})
	writeJSON(w, http.StatusOK, map[string]any{"retried": url, "from": from})
}

// handleAdminReelFail gives up on a queued or running link and tells the
// travellers who saved it.
func (s *Server) handleAdminReelFail(w http.ResponseWriter, r *http.Request) {
	url, ok := readReelURL(w, r)
	if !ok {
		return
	}
	e, err := s.Store.AdminFailExtraction(r.Context(), url, msgReelStoppedByAdmin, "Marked failed by an admin.")
	switch {
	case errors.Is(err, postgres.ErrNotFound):
		writeErr(w, http.StatusNotFound, "That link isn't in the queue.")
		return
	case errors.Is(err, postgres.ErrWrongState):
		writeErr(w, http.StatusConflict, "Only a queued or running link can be marked failed.")
		return
	case err != nil:
		writeInternalErr(w, err, "admin reels: mark link failed "+url)
		return
	}
	s.logAdminAction(r.Context(), "reels.fail", "link_extraction", url, nil)
	s.notifyExtractionReady(context.WithoutCancel(r.Context()), e)
	writeJSON(w, http.StatusOK, map[string]any{"failed": url})
}

// handleAdminReelDailyLimit sets the daily link limit; null or 0 goes back
// to INSPIRATION_DAILY_LIMIT.
func (s *Server) handleAdminReelDailyLimit(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Limit *int `json:"limit"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	n := 0
	if req.Limit != nil {
		n = *req.Limit
	}
	max := inspirationDailyLimitMax()
	if n < 0 || n > max {
		writeErr(w, http.StatusBadRequest, fmt.Sprintf("The daily limit must be between 1 and %d, or 0 (or empty) for the default.", max))
		return
	}
	before, berr := s.reelDailyLimitView(r.Context())
	if berr != nil {
		log.Printf("admin reels: load daily limit before change failed, audit log shows no old value: %v", berr)
	}
	if err := s.Store.SetInspirationDailyLimitOverride(r.Context(), n); err != nil {
		writeInternalErr(w, err, "admin reels: save daily limit")
		return
	}
	after, err := s.reelDailyLimitView(r.Context())
	if err != nil {
		storeErr(w, err)
		return
	}
	s.logAdminAction(r.Context(), "reels.daily_limit", "setting", "inspiration_daily_limit",
		map[string]any{"from": before.Limit, "to": after.Limit, "default": after.Default})
	writeJSON(w, http.StatusOK, after)
}

// ---- cookie check ----

// runReelCookieCheck is the reel_cookie_check scheduled task.
func (s *Server) runReelCookieCheck(ctx context.Context) error {
	cfg := reelCookieConfigFromEnv(os.Getenv)
	now := time.Now()
	cookiesFile := ""
	if x, ok := s.Reels.(*reelextract.Extractor); ok && x != nil {
		cookiesFile = x.CookiesFile
	}
	file := reelextract.CheckCookiesFile(cookiesFile, now, cfg.warnWithin)

	outcomes, err := s.Store.RecentExtractionOutcomes(ctx, reelCookiePlatform, now.Add(-cfg.failWindow))
	if err != nil {
		return fmt.Errorf("reel cookie check: recent outcomes: %w", err)
	}

	var probe *reelProbe
	if cfg.probeURL != "" && file.State != reelextract.CookieDead {
		if p, ok := s.Reels.(reelextract.CookieProber); ok {
			pctx, cancel := context.WithTimeout(ctx, time.Minute)
			err := p.ProbeCookies(pctx, cfg.probeURL)
			cancel()
			probe = &reelProbe{err: err}
			if err != nil {
				log.Printf("reel cookie check: test link failed: %v", err)
			}
		}
	}

	state, detail := evaluateReelCookies(file, outcomes, probe, cfg)
	h, err := s.Store.SaveReelCookieHealth(ctx, postgres.ReelCookieHealth{
		Platform: reelCookiePlatform, State: state, Detail: detail,
		SessionExpiresAt: file.SessionExpiresAt, FileModifiedAt: file.FileModifiedAt,
	})
	if err != nil {
		return fmt.Errorf("reel cookie check: save: %w", err)
	}
	if state == reelextract.CookieDead || state == reelextract.CookieExpiring {
		log.Printf("reel cookie check: %s since %s: %s", state, h.StateSince.Format(time.RFC3339), detail)
	}
	return nil
}

// reelProbe is the result of opening the probe link; err nil means it opened.
type reelProbe struct{ err error }

// evaluateReelCookies combines the cookies file, recent Instagram outcomes
// (newest first) and an optional probe into one state and a sentence for
// admins.
func evaluateReelCookies(file reelextract.CookieStatus, outcomes []postgres.ExtractionOutcome, probe *reelProbe, cfg reelCookieConfig) (string, string) {
	// Login refusals since the last link that read fine.
	refused := 0
	for _, o := range outcomes {
		if o.Status == domain.ExtractionDone {
			break
		}
		if reelextract.IsLoginError(o.ErrorDetail) {
			refused++
		}
	}
	rejected := refused >= cfg.failMin
	if probe != nil {
		if probe.err == nil {
			rejected = false // it works right now (the file may have been replaced)
		} else if reelextract.IsLoginError(probe.err.Error()) {
			rejected = true
		}
	}
	refusedText := fmt.Sprintf("Instagram refused %d link(s) in the last %s asking for a login", refused, shortDuration(cfg.failWindow))
	if refused == 0 && rejected {
		refusedText = "Instagram refused the test link asking for a login"
	}

	switch {
	case file.State == reelextract.CookieDead:
		if refused > 0 {
			return reelextract.CookieDead, file.Detail + " " + refusedText + "."
		}
		return reelextract.CookieDead, file.Detail
	case rejected && file.State == reelextract.CookieNotConfigured:
		return reelextract.CookieDead, refusedText + ", and no cookies file is set (YTDLP_COOKIES_FILE)."
	case rejected:
		return reelextract.CookieDead, refusedText + "; the session in the cookies file has probably been logged out. Export a fresh cookies file."
	case file.State == reelextract.CookieExpiring:
		return reelextract.CookieExpiring, file.Detail
	case file.State == reelextract.CookieNotConfigured:
		return reelextract.CookieNotConfigured, file.Detail
	}
	detail := file.Detail
	if probe != nil && probe.err == nil {
		detail += " The test link opened fine."
	}
	return reelextract.CookieOK, detail
}

// shortDuration writes 6h, 90m or 2d.
func shortDuration(d time.Duration) string {
	switch {
	case d >= 24*time.Hour && d%(24*time.Hour) == 0:
		return fmt.Sprintf("%dd", d/(24*time.Hour))
	case d >= time.Hour && d%time.Hour == 0:
		return fmt.Sprintf("%dh", d/time.Hour)
	default:
		return fmt.Sprintf("%dm", d/time.Minute)
	}
}
