package httpapi

// Admin System health page (GET /admin/system/health) and the request
// metrics behind it. Metrics are kept in memory per API instance: the page
// says which instance answered, and the numbers cover that instance only.

import (
	"context"
	"fmt"
	"log"
	"net/http"
	"os"
	"runtime"
	"sort"
	"sync"
	"time"

	"github.com/getsentry/sentry-go"
	sentryhttp "github.com/getsentry/sentry-go/http"
	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"

	"github.com/spotto/server/internal/config"
	"github.com/spotto/server/internal/observability"
)

const (
	metricsMinutes   = 60 // per-minute history kept
	healthWindowMins = 15 // window the headline numbers cover
	recentErrorsKept = 25
)

// Latency histogram bucket upper bounds, in milliseconds (last is +Inf).
var latencyBounds = []float64{10, 25, 50, 100, 250, 500, 1000, 2500, 5000, 10000}

type minuteBucket struct {
	minute   int64 // unix minute this bucket holds
	requests int64
	s4xx     int64
	s5xx     int64
	latency  [11]int64
}

type recentError struct {
	At        time.Time `json:"at"`
	Method    string    `json:"method"`
	Route     string    `json:"route"`
	Status    int       `json:"status"`
	RequestID string    `json:"requestId,omitempty"`
	Millis    int64     `json:"ms"`
}

type httpMetrics struct {
	mu      sync.Mutex
	buckets [metricsMinutes]minuteBucket
	recent  []recentError
	started time.Time
	now     func() time.Time
	// Totals since this instance started, for GET /metrics (metrics_endpoint.go).
	total totalCounts
}

func newHTTPMetrics() *httpMetrics {
	return &httpMetrics{started: time.Now(), now: time.Now}
}

func (m *httpMetrics) record(method, route string, status int, d time.Duration, reqID string) {
	now := m.now()
	minute := now.Unix() / 60
	ms := float64(d.Microseconds()) / 1000
	idx := len(latencyBounds)
	for i, b := range latencyBounds {
		if ms <= b {
			idx = i
			break
		}
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	b := &m.buckets[minute%metricsMinutes]
	if b.minute != minute {
		*b = minuteBucket{minute: minute}
	}
	b.requests++
	b.latency[idx]++
	m.total.add(status, idx, d)
	switch {
	case status >= 500:
		b.s5xx++
	case status >= 400:
		b.s4xx++
	}
	if status >= 500 {
		m.recent = append(m.recent, recentError{At: now.UTC(), Method: method, Route: route, Status: status, RequestID: reqID, Millis: d.Milliseconds()})
		if len(m.recent) > recentErrorsKept {
			m.recent = m.recent[len(m.recent)-recentErrorsKept:]
		}
	}
}

type minutePoint struct {
	Minute   time.Time `json:"minute"`
	Requests int64     `json:"requests"`
	Errors   int64     `json:"errors"`
}

type httpSummary struct {
	WindowMinutes int           `json:"windowMinutes"`
	Requests      int64         `json:"requests"`
	ClientErrors  int64         `json:"clientErrors"`
	ServerErrors  int64         `json:"serverErrors"`
	ErrorRate     float64       `json:"errorRate"`
	P50Millis     float64       `json:"p50Ms"`
	P95Millis     float64       `json:"p95Ms"`
	PerMinute     []minutePoint `json:"perMinute"`
	RecentErrors  []recentError `json:"recentErrors"`
}

func (m *httpMetrics) summary() httpSummary {
	now := m.now().Unix() / 60
	m.mu.Lock()
	defer m.mu.Unlock()
	out := httpSummary{WindowMinutes: healthWindowMins, PerMinute: make([]minutePoint, 0, metricsMinutes)}
	var hist [11]int64
	for back := int64(metricsMinutes - 1); back >= 0; back-- {
		minute := now - back
		b := m.buckets[minute%metricsMinutes]
		p := minutePoint{Minute: time.Unix(minute*60, 0).UTC()}
		if b.minute == minute {
			p.Requests, p.Errors = b.requests, b.s5xx
			if back < healthWindowMins {
				out.Requests += b.requests
				out.ClientErrors += b.s4xx
				out.ServerErrors += b.s5xx
				for i := range hist {
					hist[i] += b.latency[i]
				}
			}
		}
		out.PerMinute = append(out.PerMinute, p)
	}
	if out.Requests > 0 {
		out.ErrorRate = float64(out.ServerErrors) / float64(out.Requests)
		out.P50Millis = percentile(hist, out.Requests, 0.50)
		out.P95Millis = percentile(hist, out.Requests, 0.95)
	}
	out.RecentErrors = make([]recentError, len(m.recent))
	for i, e := range m.recent { // newest first
		out.RecentErrors[len(m.recent)-1-i] = e
	}
	return out
}

// percentile returns the upper bound of the bucket holding the q-th request
// (an upper estimate; good enough to spot a slow API).
func percentile(hist [11]int64, total int64, q float64) float64 {
	target := int64(float64(total)*q + 0.5)
	if target < 1 {
		target = 1
	}
	var seen int64
	for i, n := range hist {
		seen += n
		if seen >= target {
			if i < len(latencyBounds) {
				return latencyBounds[i]
			}
			return latencyBounds[len(latencyBounds)-1] * 2
		}
	}
	return 0
}

// observeRequests records every request's route, status and latency, and
// sends 5xx responses to Sentry when it's on. Uptime probes are skipped so
// they don't drown the numbers.
func (s *Server) observeRequests(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/health", "/healthz", "/readyz", "/metrics":
			next.ServeHTTP(w, r)
			return
		}
		ww := middleware.NewWrapResponseWriter(w, r.ProtoMajor)
		start := time.Now()
		defer func() {
			status := ww.Status()
			if status == 0 {
				status = http.StatusOK
			}
			route := "unmatched"
			if rc := chi.RouteContext(r.Context()); rc != nil && rc.RoutePattern() != "" {
				route = rc.RoutePattern()
			}
			reqID := middleware.GetReqID(r.Context())
			s.metrics().record(r.Method, route, status, time.Since(start), reqID)
			if status >= 500 && observability.SentryEnabled() {
				reportServerError(r, route, status, reqID)
			}
		}()
		next.ServeHTTP(ww, r)
	})
}

// reportServerError sends one Sentry event per 5xx, grouped by route and status.
// Panics are reported separately (with their stack) by sentryhttp.
func reportServerError(r *http.Request, route string, status int, reqID string) {
	hub := sentry.GetHubFromContext(r.Context())
	if hub == nil {
		hub = sentry.CurrentHub().Clone()
	}
	hub.WithScope(func(scope *sentry.Scope) {
		scope.SetFingerprint([]string{"http-5xx", r.Method, route, fmt.Sprint(status)})
		scope.SetTag("route", route)
		scope.SetTag("status", fmt.Sprint(status))
		if reqID != "" {
			scope.SetTag("request_id", reqID)
		}
		scope.SetLevel(sentry.LevelError)
		hub.CaptureMessage(fmt.Sprintf("HTTP %d on %s %s", status, r.Method, route))
	})
}

// sentryPanics captures panics with their stack trace, then lets chi's
// Recoverer answer 500 as before. A pass-through when Sentry is off.
func sentryPanics(next http.Handler) http.Handler {
	if !observability.SentryEnabled() {
		return next
	}
	return sentryhttp.New(sentryhttp.Options{Repanic: true}).Handle(next)
}

func (s *Server) metrics() *httpMetrics {
	s.metricsOnce.Do(func() {
		if s.httpMetrics == nil {
			s.httpMetrics = newHTTPMetrics()
		}
	})
	return s.httpMetrics
}

// ---------------------------------------------------------------------------
// integrations: which outside services are configured (never their values)
// ---------------------------------------------------------------------------

type integrationStatus struct {
	Name       string `json:"name"`
	Configured bool   `json:"configured"`
	Note       string `json:"note,omitempty"`
}

func integrationStatuses(cfg config.Config) []integrationStatus {
	set := func(v ...string) bool {
		for _, x := range v {
			if x == "" {
				return false
			}
		}
		return true
	}
	payhereNote := "live"
	if cfg.PayHereSandbox {
		payhereNote = "sandbox"
	}
	paypalNote := "live"
	if cfg.PayPalSandbox {
		paypalNote = "sandbox"
	}
	return []integrationStatus{
		{Name: "Error reporting (Sentry)", Configured: set(cfg.SentryDSN), Note: cfg.SentryEnvironment},
		{Name: "Push notifications (Firebase)", Configured: set(cfg.FirebaseServiceAccount)},
		{Name: "Media storage (Cloudflare R2)", Configured: set(cfg.R2AccountID, cfg.R2AccessKeyID, cfg.R2SecretAccessKey, cfg.R2Bucket)},
		{Name: "Shared cache (Redis)", Configured: set(cfg.RedisURL) || set(cfg.RedisHost)},
		{Name: "Email (Resend)", Configured: set(cfg.ResendAPIKey, cfg.EmailFrom)},
		{Name: "Email delivery webhook (Resend)", Configured: set(cfg.ResendWebhookSecret)},
		{Name: "Email (SMTP fallback)", Configured: set(cfg.SMTPHost, cfg.EmailFrom)},
		{Name: "SMS (text.lk)", Configured: set(cfg.TextLKAPIToken)},
		{Name: "WhatsApp (Meta Cloud API)", Configured: set(cfg.WhatsAppPhoneNumberID, cfg.WhatsAppAccessToken)},
		{Name: "WhatsApp webhook (Meta)", Configured: set(cfg.WhatsAppAppSecret, cfg.WhatsAppWebhookVerifyToken)},
		{Name: "Payments (PayHere)", Configured: set(cfg.PayHereMerchantID, cfg.PayHereMerchantSecret), Note: payhereNote},
		{Name: "Payments (PayPal)", Configured: set(cfg.PayPalClientID, cfg.PayPalClientSecret), Note: paypalNote},
		{Name: "Google Places", Configured: set(cfg.GooglePlacesAPIKey)},
		{Name: "Gemini AI", Configured: set(cfg.GeminiAPIKey)},
		{Name: "Weather (Tomorrow.io)", Configured: set(cfg.TomorrowIOAPIKey)},
		{Name: "Backup monitor (Healthchecks)", Configured: set(cfg.HealthchecksAPIKey) && (set(cfg.BackupHealthcheck) || set(cfg.RestoreTestHealthcheck))},
	}
}

// ---------------------------------------------------------------------------
// GET /admin/system/health
// ---------------------------------------------------------------------------

type healthCheck struct {
	Name      string  `json:"name"`
	Status    string  `json:"status"` // ok, degraded, down, off
	LatencyMs float64 `json:"latencyMs"`
	Detail    string  `json:"detail,omitempty"`
}

type dbHealth struct {
	ServerVersion     string `json:"serverVersion"`
	SizeBytes         int64  `json:"sizeBytes"`
	Connections       int64  `json:"connections"`
	MaxConnections    int64  `json:"maxConnections"`
	PoolTotal         int32  `json:"poolTotal"`
	PoolIdle          int32  `json:"poolIdle"`
	PoolInUse         int32  `json:"poolInUse"`
	PoolMax           int32  `json:"poolMax"`
	LatestMigration   string `json:"latestMigration"`
	MigrationsApplied int64  `json:"migrationsApplied"`
}

type systemHealthResp struct {
	Status       string                    `json:"status"`
	CheckedAt    time.Time                 `json:"checkedAt"`
	Instance     string                    `json:"instance"`
	StartedAt    time.Time                 `json:"startedAt"`
	UptimeSecs   int64                     `json:"uptimeSeconds"`
	Build        observability.BuildInfo   `json:"build"`
	Checks       []healthCheck             `json:"checks"`
	Database     *dbHealth                 `json:"database,omitempty"`
	HTTP         httpSummary               `json:"http"`
	Runtime      map[string]any            `json:"runtime"`
	Integrations []integrationStatus       `json:"integrations"`
	Backups      backupHealth              `json:"backups"`
}

func (s *Server) handleAdminSystemHealth(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	m := s.metrics()
	host, _ := os.Hostname()
	resp := systemHealthResp{
		CheckedAt:    time.Now().UTC(),
		Instance:     host,
		StartedAt:    m.started.UTC(),
		UptimeSecs:   int64(time.Since(m.started).Seconds()),
		Build:        observability.Build(),
		HTTP:         m.summary(),
		Integrations: append([]integrationStatus{}, s.integrations...),
	}

	// Database.
	dbCheck := healthCheck{Name: "Database"}
	t0 := time.Now()
	if err := s.Store.Pool.Ping(ctx); err != nil {
		log.Printf("system health: database ping failed: %v", err)
		dbCheck.Status, dbCheck.Detail = "down", "can't reach Postgres"
	} else {
		dbCheck.LatencyMs = millis(time.Since(t0))
		dbCheck.Status = "ok"
		if dbCheck.LatencyMs > 250 {
			dbCheck.Status, dbCheck.Detail = "degraded", "slow to answer"
		}
		db := &dbHealth{}
		st := s.Store.Pool.Stat()
		db.PoolTotal, db.PoolIdle, db.PoolInUse, db.PoolMax = st.TotalConns(), st.IdleConns(), st.AcquiredConns(), st.MaxConns()
		if err := s.Store.Pool.QueryRow(ctx, `SELECT current_setting('server_version'), pg_database_size(current_database()),
			(SELECT count(*) FROM pg_stat_activity WHERE datname = current_database()),
			current_setting('max_connections')::bigint`).Scan(&db.ServerVersion, &db.SizeBytes, &db.Connections, &db.MaxConnections); err != nil {
			log.Printf("system health: read database stats failed, page shows them empty: %v", err)
		}
		if err := s.Store.Pool.QueryRow(ctx, `SELECT COALESCE(max(name), ''), count(*) FROM schema_migrations`).Scan(&db.LatestMigration, &db.MigrationsApplied); err != nil {
			log.Printf("system health: read migration status failed, page shows it empty: %v", err)
		}
		if db.MaxConnections > 0 && float64(db.Connections) > 0.8*float64(db.MaxConnections) {
			dbCheck.Status, dbCheck.Detail = "degraded", "over 80% of Postgres connections in use"
		}
		resp.Database = db
	}
	resp.Checks = append(resp.Checks, dbCheck)

	// Cache.
	cacheCheck := healthCheck{Name: "Cache"}
	switch {
	case s.Cache == nil:
		cacheCheck.Status, cacheCheck.Detail = "off", "no cache"
	case !s.Cache.IsRedis():
		cacheCheck.Status, cacheCheck.Detail = "degraded", "in-memory only; Redis not connected, so rate limits and caches aren't shared between instances"
	default:
		t1 := time.Now()
		if _, _, err := s.Cache.Get(ctx, "health:ping"); err != nil {
			log.Printf("system health: redis check failed: %v", err)
			cacheCheck.Status, cacheCheck.Detail = "down", "Redis isn't answering"
		} else {
			cacheCheck.Status, cacheCheck.LatencyMs = "ok", millis(time.Since(t1))
		}
	}
	resp.Checks = append(resp.Checks, cacheCheck)

	// API errors over the window.
	apiCheck := healthCheck{Name: "API errors", Status: "ok"}
	if resp.HTTP.Requests >= 20 && resp.HTTP.ErrorRate > 0.05 {
		apiCheck.Status = "degraded"
		apiCheck.Detail = fmt.Sprintf("%.1f%% of requests failed in the last %d minutes", resp.HTTP.ErrorRate*100, healthWindowMins)
	} else if resp.HTTP.ServerErrors > 0 {
		apiCheck.Detail = fmt.Sprintf("%d failed requests in the last %d minutes", resp.HTTP.ServerErrors, healthWindowMins)
	}
	resp.Checks = append(resp.Checks, apiCheck)

	// Error reporting.
	rep := healthCheck{Name: "Error reporting", Status: "ok", Detail: "Sentry is on"}
	if !observability.SentryEnabled() {
		rep.Status, rep.Detail = "off", "SENTRY_DSN isn't set, so crashes only reach the server log"
	}
	resp.Checks = append(resp.Checks, rep)

	// Backups, from the heartbeat monitor pg-backup pings (cached 5 min).
	resp.Backups = s.backups.status(ctx)
	resp.Checks = append(resp.Checks, backupHealthCheck(resp.Backups))

	resp.Status = "ok"
	for _, c := range resp.Checks {
		if c.Status == "down" && c.Name == "Database" {
			resp.Status = "down"
			break
		}
		if c.Status == "down" || c.Status == "degraded" {
			resp.Status = "degraded"
		}
	}

	var ms runtime.MemStats
	runtime.ReadMemStats(&ms)
	resp.Runtime = map[string]any{
		"goroutines": runtime.NumGoroutine(),
		"heapMB":     float64(ms.HeapAlloc) / (1 << 20),
		"sysMB":      float64(ms.Sys) / (1 << 20),
		"gcRuns":     ms.NumGC,
		"cpus":       runtime.NumCPU(),
	}
	sort.SliceStable(resp.Integrations, func(i, j int) bool {
		return resp.Integrations[i].Configured && !resp.Integrations[j].Configured
	})
	writeJSON(w, http.StatusOK, resp)
}

func millis(d time.Duration) float64 { return float64(d.Microseconds()) / 1000 }
