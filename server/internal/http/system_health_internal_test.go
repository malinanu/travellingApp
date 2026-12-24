package httpapi

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"
)

func TestHTTPMetricsWindowAndPercentiles(t *testing.T) {
	now := time.Date(2027, 1, 10, 12, 0, 30, 0, time.UTC)
	m := newHTTPMetrics()
	m.now = func() time.Time { return now }

	// 20 minutes ago: outside the 15-minute window, still in the per-minute history.
	now = now.Add(-20 * time.Minute)
	m.record("GET", "/old", 500, 5*time.Millisecond, "")
	now = now.Add(20 * time.Minute)
	for i := 0; i < 90; i++ {
		m.record("GET", "/t/places", 200, 20*time.Millisecond, "")
	}
	for i := 0; i < 5; i++ {
		m.record("GET", "/t/places", 404, 8*time.Millisecond, "")
	}
	for i := 0; i < 5; i++ {
		m.record("POST", "/bookings", 502, 3*time.Second, "req-1")
	}

	s := m.summary()
	if s.Requests != 100 || s.ClientErrors != 5 || s.ServerErrors != 5 {
		t.Fatalf("window counts = %d req, %d 4xx, %d 5xx; want 100, 5, 5", s.Requests, s.ClientErrors, s.ServerErrors)
	}
	if s.ErrorRate != 0.05 {
		t.Fatalf("error rate = %v, want 0.05", s.ErrorRate)
	}
	if s.P50Millis != 25 || s.P95Millis != 25 {
		t.Fatalf("p50/p95 = %v/%v, want 25/25", s.P50Millis, s.P95Millis)
	}
	var hist [11]int64
	hist[1], hist[8] = 94, 6 // 94 fast, 6 slow: p95 lands in the slow bucket
	if p := percentile(hist, 100, 0.95); p != 5000 {
		t.Fatalf("p95 with a slow tail = %v, want 5000", p)
	}
	if len(s.PerMinute) != metricsMinutes {
		t.Fatalf("per-minute points = %d, want %d", len(s.PerMinute), metricsMinutes)
	}
	last := s.PerMinute[len(s.PerMinute)-1]
	if last.Requests != 100 || last.Errors != 5 {
		t.Fatalf("latest minute = %+v", last)
	}
	if old := s.PerMinute[len(s.PerMinute)-21]; old.Requests != 1 || old.Errors != 1 {
		t.Fatalf("20-minutes-ago point = %+v, want 1 request 1 error", old)
	}
	if len(s.RecentErrors) != 6 || s.RecentErrors[0].Route != "/bookings" || s.RecentErrors[5].Route != "/old" {
		t.Fatalf("recent errors not newest first: %+v", s.RecentErrors)
	}

	// An hour later the old minutes are gone, not double counted.
	now = now.Add(61 * time.Minute)
	m.record("GET", "/t", 200, time.Millisecond, "")
	if s := m.summary(); s.Requests != 1 {
		t.Fatalf("after an hour, window requests = %d, want 1", s.Requests)
	}

	// Recent errors are capped.
	for i := 0; i < recentErrorsKept+10; i++ {
		m.record("GET", "/x", 500, time.Millisecond, "")
	}
	if got := len(m.summary().RecentErrors); got != recentErrorsKept {
		t.Fatalf("recent errors kept = %d, want %d", got, recentErrorsKept)
	}
}

func TestObserveRequestsRecordsRoutesAndPanics(t *testing.T) {
	s := &Server{}
	r := chi.NewRouter()
	r.Use(s.observeRequests)
	r.Use(middleware.Recoverer)
	r.Use(sentryPanics)
	r.Get("/items/{id}", func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusNoContent) })
	r.Get("/boom", func(w http.ResponseWriter, r *http.Request) { panic("boom") })
	r.Get("/healthz", func(w http.ResponseWriter, r *http.Request) {})

	for _, p := range []string{"/items/1", "/items/2", "/boom", "/healthz", "/nope"} {
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, p, nil))
		if p == "/boom" && rec.Code != http.StatusInternalServerError {
			t.Fatalf("panic answered %d, want 500", rec.Code)
		}
	}
	sum := s.metrics().summary()
	if sum.Requests != 4 { // /healthz is skipped
		t.Fatalf("requests = %d, want 4", sum.Requests)
	}
	if sum.ServerErrors != 1 || sum.ClientErrors != 1 {
		t.Fatalf("5xx/4xx = %d/%d, want 1/1", sum.ServerErrors, sum.ClientErrors)
	}
	if len(sum.RecentErrors) != 1 || sum.RecentErrors[0].Route != "/boom" {
		t.Fatalf("recent errors = %+v", sum.RecentErrors)
	}
}
