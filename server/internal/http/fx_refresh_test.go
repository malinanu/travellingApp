package httpapi

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/spotto/server/internal/domain"
)

func TestDecideFx(t *testing.T) {
	now := time.Date(2026, 12, 21, 12, 0, 0, 0, time.UTC)
	rate := func(age time.Duration, micros int64) *domain.FxRate {
		return &domain.FxRate{Currency: "USD", LKRPerUnitMicros: micros, SetAt: now.Add(-age)}
	}
	day := 24 * time.Hour
	cases := []struct {
		name      string
		cur       *domain.FxRate
		suggested int64
		auto      bool
		want      fxDecision
	}{
		{"no rate", nil, 300_000_000, true, fxAlertNoRate},
		{"fresh", rate(2*day, 300_000_000), 330_000_000, true, fxKeep},
		{"just under warn window", rate(5*day-time.Minute, 300_000_000), 301_000_000, true, fxKeep},
		{"stale soon, close", rate(5*day+time.Minute, 300_000_000), 310_000_000, true, fxApply},
		{"stale, close", rate(9*day, 300_000_000), 290_000_000, true, fxApply},
		{"exactly 10% away", rate(6*day, 300_000_000), 330_000_000, true, fxApply},
		{"over 10% away", rate(6*day, 300_000_000), 331_000_000, true, fxAlertDrift},
		{"no public rate", rate(6*day, 300_000_000), 0, true, fxAlertStale},
		{"auto apply off", rate(6*day, 300_000_000), 301_000_000, false, fxAlertStale},
	}
	for _, c := range cases {
		if got := decideFx(c.cur, c.suggested, c.auto, now); got != c.want {
			t.Errorf("%s: got %d, want %d", c.name, got, c.want)
		}
	}
}

func fxSource(t *testing.T, body string, status int) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(srv.Close)
	return srv
}

func TestFetchFxRates(t *testing.T) {
	src := fxSource(t, `{"result":"success","base_code":"USD","rates":{"USD":1,"LKR":300.25,"AUD":1.5,"XXX":0.000001}}`, 200)
	got, err := fetchFxRates(context.Background(), src.URL, []string{"USD", "AUD", "EUR", "XXX"})
	if err != nil {
		t.Fatal(err)
	}
	if got["USD"] != 300_250_000 {
		t.Errorf("USD = %d", got["USD"])
	}
	if got["AUD"] != 200_166_667 {
		t.Errorf("AUD = %d", got["AUD"])
	}
	if _, ok := got["EUR"]; ok {
		t.Error("EUR missing from the source but returned")
	}
	if _, ok := got["XXX"]; ok {
		t.Error("an out-of-range rate was returned")
	}

	for _, bad := range []struct {
		body   string
		status int
	}{
		{`{"result":"error","error-type":"quota-reached"}`, 200},
		{`{"result":"success","rates":{"USD":1}}`, 200},
		{`not json`, 200},
		{`{}`, 503},
	} {
		if _, err := fetchFxRates(context.Background(), fxSource(t, bad.body, bad.status).URL, []string{"USD"}); err == nil {
			t.Errorf("source %d %q: no error", bad.status, bad.body)
		}
	}
}

// One pass stores the public rate as a suggestion, refreshes a rate about
// to go stale when the public one is close, and leaves it alone when not.
func TestRunFxRefresh(t *testing.T) {
	store := connectTestStore(t)
	ctx := context.Background()
	const cur = "NZD"
	t.Cleanup(func() {
		_, _ = store.Pool.Exec(context.Background(), `DELETE FROM fx_rates WHERE currency=$1`, cur)
		_, _ = store.Pool.Exec(context.Background(), `DELETE FROM fx_rate_suggestions WHERE currency=$1`, cur)
	})
	// 300 LKR per USD, 2 NZD per USD: 150 LKR per NZD.
	src := fxSource(t, `{"result":"success","base_code":"USD","rates":{"USD":1,"LKR":300,"NZD":2}}`, 200)
	s := &Server{Store: store, FxSourceURL: src.URL, FxAutoApply: true}
	setAged := func(micros int64, age time.Duration) {
		t.Helper()
		if _, err := store.SetFxRate(ctx, cur, micros, "finance-user"); err != nil {
			t.Fatal(err)
		}
		if _, err := store.Pool.Exec(ctx, `UPDATE fx_rates SET set_at = now() - $2::interval WHERE currency=$1`,
			cur, age.String()); err != nil {
			t.Fatal(err)
		}
	}
	get := func() domain.FxRate {
		t.Helper()
		r, err := store.FxRate(ctx, cur)
		if err != nil {
			t.Fatal(err)
		}
		return r
	}

	// Public rate 20% away from finance's, rate about to go stale: kept.
	setAged(125_000_000, 6*24*time.Hour)
	if err := s.runFxRefresh(ctx); err != nil {
		t.Fatal(err)
	}
	if r := get(); r.LKRPerUnitMicros != 125_000_000 || r.SetBy != "finance-user" {
		t.Fatalf("rate far from the public one was replaced: %+v", r)
	}
	sugs, err := store.FxSuggestions(ctx)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, sg := range sugs {
		if sg.Currency == cur {
			found = sg.LKRPerUnitMicros == 150_000_000
		}
	}
	if !found {
		t.Fatalf("no %s suggestion of 150 LKR stored: %+v", cur, sugs)
	}

	// Within 10% and about to go stale: refreshed, marked automatic.
	setAged(145_000_000, 6*24*time.Hour)
	if err := s.runFxRefresh(ctx); err != nil {
		t.Fatal(err)
	}
	r := get()
	if r.LKRPerUnitMicros != 150_000_000 || r.SetBy == "finance-user" || r.StaleSoon(time.Now()) {
		t.Fatalf("rate not refreshed: %+v", r)
	}

	// Fresh rate: left alone even when the public rate differs.
	setAged(140_000_000, time.Hour)
	if err := s.runFxRefresh(ctx); err != nil {
		t.Fatal(err)
	}
	if r := get(); r.LKRPerUnitMicros != 140_000_000 {
		t.Fatalf("fresh rate changed: %+v", r)
	}

	// Source down: the pass fails, so River retries it.
	s.FxSourceURL = fxSource(t, `{}`, 502).URL
	if err := s.runFxRefresh(ctx); err == nil {
		t.Fatal("a failed fetch returned no error")
	}
}
