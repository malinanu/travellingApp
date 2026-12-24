package httpapi

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
)

func metricsRouter(s *Server, token string) http.Handler {
	r := chi.NewRouter()
	r.Use(s.observeRequests)
	s.registerMetricsRoute(r, token)
	r.Get("/x", func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusOK) })
	return r
}

func getMetrics(t *testing.T, h http.Handler, auth string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, "/metrics", nil)
	if auth != "" {
		req.Header.Set("Authorization", auth)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func TestMetricsEndpointOffWithoutToken(t *testing.T) {
	h := metricsRouter(&Server{}, "  ")
	if rec := getMetrics(t, h, "Bearer anything"); rec.Code != http.StatusNotFound {
		t.Fatalf("no METRICS_TOKEN: status %d, want 404", rec.Code)
	}
}

func TestMetricsEndpointAuth(t *testing.T) {
	h := metricsRouter(&Server{}, "s3cret-token")
	for _, auth := range []string{"", "s3cret-token", "Bearer ", "Bearer wrong", "Bearer s3cret-toke", "Basic s3cret-token", "Bearer s3cret-token-longer"} {
		rec := getMetrics(t, h, auth)
		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("auth %q: status %d, want 401", auth, rec.Code)
		}
		if !strings.HasPrefix(rec.Header().Get("WWW-Authenticate"), "Bearer") {
			t.Fatalf("auth %q: missing WWW-Authenticate", auth)
		}
	}
	for _, auth := range []string{"Bearer s3cret-token", "bearer s3cret-token"} {
		rec := getMetrics(t, h, auth)
		if rec.Code != http.StatusOK {
			t.Fatalf("auth %q: status %d, want 200", auth, rec.Code)
		}
		if ct := rec.Header().Get("Content-Type"); !strings.HasPrefix(ct, "text/plain; version=0.0.4") {
			t.Fatalf("content type = %q", ct)
		}
	}
}

func TestMetricsEndpointBody(t *testing.T) {
	s := &Server{}
	m := s.metrics()
	m.record("GET", "/a", 200, 20*time.Millisecond, "")
	m.record("GET", "/a", 204, 7*time.Millisecond, "")
	m.record("GET", "/a", 404, 30*time.Millisecond, "")
	m.record("POST", "/b", 503, 3*time.Second, "req-9")
	m.record("POST", "/b", 500, 20*time.Second, "req-10")

	h := metricsRouter(s, "tok")
	// A real request through the middleware counts; scrapes don't.
	h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/x", nil))
	getMetrics(t, h, "Bearer tok")
	body := getMetrics(t, h, "Bearer tok").Body.String()

	for _, want := range []string{
		"# TYPE spotto_http_requests_total counter\n",
		`spotto_http_requests_total{code="2xx"} 3` + "\n",
		`spotto_http_requests_total{code="4xx"} 1` + "\n",
		`spotto_http_requests_total{code="5xx"} 2` + "\n",
		"# TYPE spotto_http_request_duration_seconds histogram\n",
		`spotto_http_request_duration_seconds_bucket{le="0.01"} 2` + "\n", // 7ms + the /x request
		`spotto_http_request_duration_seconds_bucket{le="0.025"} 3` + "\n",
		`spotto_http_request_duration_seconds_bucket{le="0.05"} 4` + "\n",
		`spotto_http_request_duration_seconds_bucket{le="5"} 5` + "\n",
		`spotto_http_request_duration_seconds_bucket{le="10"} 5` + "\n",
		`spotto_http_request_duration_seconds_bucket{le="+Inf"} 6` + "\n",
		"spotto_http_request_duration_seconds_count 6\n",
		"spotto_build_info{",
		"process_start_time_seconds ",
		"go_goroutines ",
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("metrics body missing %q:\n%s", want, body)
		}
	}
	// No DB or cache on this server: those series are left out, not faked.
	for _, absent := range []string{"spotto_db_pool", "spotto_jobs", "spotto_cache_redis_connected"} {
		if strings.Contains(body, absent) {
			t.Fatalf("unexpected %q without a store/cache:\n%s", absent, body)
		}
	}
	// Every non-comment line is "name{labels} value" or "name value".
	for _, line := range strings.Split(strings.TrimSpace(body), "\n") {
		if strings.HasPrefix(line, "#") {
			continue
		}
		if f := strings.Fields(line); len(f) != 2 {
			t.Fatalf("bad sample line %q", line)
		}
	}
}

func TestPromLabelEscapes(t *testing.T) {
	if got := promLabel("a\"b\\c\nd"); got != `a\"b\\c\nd` {
		t.Fatalf("promLabel = %q", got)
	}
}
