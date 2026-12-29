package httpapi

// GET /metrics: the request metrics behind the admin System health page, in
// the Prometheus text format, for an outside scraper (Grafana Cloud, an
// uptime service, a self-hosted Prometheus).
//
// Off unless METRICS_TOKEN is set: then the endpoint answers 404 like any
// unknown path. With a token, callers must send
// `Authorization: Bearer <token>`; anything else gets 401. Numbers cover
// this API instance only, counted since it started.

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"fmt"
	"log"
	"net/http"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/spotto/server/internal/observability"
)

// totalCounts are the cumulative counters Prometheus expects (the per-minute
// ring in httpMetrics forgets after an hour). Guarded by httpMetrics.mu.
type totalCounts struct {
	byClass    [5]int64 // 1xx..5xx
	latency    [11]int64
	latencySum float64 // seconds
	count      int64
}

func (t *totalCounts) add(status, latencyIdx int, d time.Duration) {
	if c := status/100 - 1; c >= 0 && c < len(t.byClass) {
		t.byClass[c]++
	}
	if latencyIdx >= 0 && latencyIdx < len(t.latency) {
		t.latency[latencyIdx]++
	}
	t.latencySum += d.Seconds()
	t.count++
}

func (m *httpMetrics) totals() totalCounts {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.total
}

// metricsTokenOK reports whether the request carries the bearer token.
// Both sides are hashed first so the compare takes the same time whatever
// the length of what was sent.
func metricsTokenOK(r *http.Request, token string) bool {
	h := r.Header.Get("Authorization")
	const prefix = "bearer "
	if len(h) <= len(prefix) || !strings.EqualFold(h[:len(prefix)], prefix) {
		return false
	}
	got := sha256.Sum256([]byte(strings.TrimSpace(h[len(prefix):])))
	want := sha256.Sum256([]byte(token))
	return subtle.ConstantTimeCompare(got[:], want[:]) == 1
}

// registerMetricsRoute adds GET /metrics. token is cfg.MetricsToken.
func (s *Server) registerMetricsRoute(r chi.Router, token string) {
	token = strings.TrimSpace(token)
	r.Get("/metrics", func(w http.ResponseWriter, r *http.Request) {
		if token == "" {
			http.NotFound(w, r)
			return
		}
		if !metricsTokenOK(r, token) {
			w.Header().Set("WWW-Authenticate", `Bearer realm="metrics"`)
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "text/plain; version=0.0.4; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		_, _ = w.Write([]byte(s.renderMetrics(r.Context())))
	})
}

type promWriter struct{ b strings.Builder }

func (p *promWriter) head(name, typ, help string) {
	fmt.Fprintf(&p.b, "# HELP %s %s\n# TYPE %s %s\n", name, help, name, typ)
}

func (p *promWriter) sample(name, labels string, v float64) {
	if labels != "" {
		labels = "{" + labels + "}"
	}
	fmt.Fprintf(&p.b, "%s%s %s\n", name, labels, strconv.FormatFloat(v, 'g', -1, 64))
}

func promLabel(v string) string {
	return strings.NewReplacer(`\`, `\\`, `"`, `\"`, "\n", `\n`).Replace(v)
}

func (s *Server) renderMetrics(ctx context.Context) string {
	m := s.metrics()
	t := m.totals()
	p := &promWriter{}

	p.head("spotto_http_requests_total", "counter", "HTTP requests answered by this API instance since it started, by status class (health probes and /metrics excluded).")
	for i, n := range t.byClass {
		p.sample("spotto_http_requests_total", fmt.Sprintf(`code="%dxx"`, i+1), float64(n))
	}

	p.head("spotto_http_request_duration_seconds", "histogram", "Time to answer HTTP requests on this API instance.")
	var cum int64
	for i, bound := range latencyBounds {
		cum += t.latency[i]
		p.sample("spotto_http_request_duration_seconds_bucket", `le="`+strconv.FormatFloat(bound/1000, 'g', -1, 64)+`"`, float64(cum))
	}
	p.sample("spotto_http_request_duration_seconds_bucket", `le="+Inf"`, float64(t.count))
	p.sample("spotto_http_request_duration_seconds_sum", "", t.latencySum)
	p.sample("spotto_http_request_duration_seconds_count", "", float64(t.count))

	b := observability.Build()
	p.head("spotto_build_info", "gauge", "Build of the running API (always 1).")
	p.sample("spotto_build_info", fmt.Sprintf(`revision="%s",go_version="%s"`, promLabel(b.Revision), promLabel(b.GoVersion)), 1)

	p.head("process_start_time_seconds", "gauge", "Start time of this API instance, in unix seconds.")
	p.sample("process_start_time_seconds", "", float64(m.started.Unix()))
	p.head("go_goroutines", "gauge", "Goroutines running in this API instance.")
	p.sample("go_goroutines", "", float64(runtime.NumGoroutine()))

	if s.Cache != nil {
		up := 0.0
		if s.Cache.IsRedis() {
			up = 1
		}
		p.head("spotto_cache_redis_connected", "gauge", "1 when the shared Redis cache is in use, 0 when this instance fell back to in-memory.")
		p.sample("spotto_cache_redis_connected", "", up)
	}

	if s.Store != nil && s.Store.Pool != nil {
		st := s.Store.Pool.Stat()
		p.head("spotto_db_pool_connections", "gauge", "Postgres pool connections on this API instance, by state.")
		p.sample("spotto_db_pool_connections", `state="in_use"`, float64(st.AcquiredConns()))
		p.sample("spotto_db_pool_connections", `state="idle"`, float64(st.IdleConns()))
		p.sample("spotto_db_pool_connections", `state="total"`, float64(st.TotalConns()))
		p.head("spotto_db_pool_max_connections", "gauge", "Largest Postgres pool this API instance may open.")
		p.sample("spotto_db_pool_max_connections", "", float64(st.MaxConns()))

		if states, err := s.jobQueueDepth(ctx); err == nil {
			p.head("spotto_jobs", "gauge", "Background jobs waiting or running in the River queue, by state (shared across instances).")
			keys := make([]string, 0, len(states))
			for k := range states {
				keys = append(keys, k)
			}
			sort.Strings(keys)
			for _, k := range keys {
				p.sample("spotto_jobs", `state="`+promLabel(k)+`"`, float64(states[k]))
			}
		} else {
			log.Printf("metrics: job queue depth left out of /metrics: %v", err)
		}
	}
	return p.b.String()
}

// jobQueueDepth counts River jobs that haven't finished yet. Every state is
// reported (0 when none) so a dashboard line never disappears.
func (s *Server) jobQueueDepth(ctx context.Context) (map[string]int64, error) {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	out := map[string]int64{"available": 0, "scheduled": 0, "retryable": 0, "running": 0}
	rows, err := s.Store.Pool.Query(ctx, `SELECT state::text, count(*) FROM river_job
		WHERE state IN ('available', 'scheduled', 'retryable', 'running') GROUP BY state`)
	if err != nil {
		return nil, fmt.Errorf("count river jobs: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var st string
		var n int64
		if err := rows.Scan(&st, &n); err != nil {
			return nil, err
		}
		out[st] = n
	}
	return out, rows.Err()
}
