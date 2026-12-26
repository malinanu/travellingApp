package httpapi_test

// Investor metrics against real Postgres: the rollup's numbers for a past
// window match hand-written SQL, test/demo/admin accounts stay out, the
// funnel and cohorts count right, the Metrics routes need metrics.view, the
// CSV opens as UTF-8 with Excel's BOM, and a traveller's app request marks
// them active. All fixtures live in January 2001 under one area, so other
// tests' data can't change the numbers.

import (
	"bytes"
	"context"
	"encoding/csv"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/spotto/server/internal/auth"
	"github.com/spotto/server/internal/config"
	"github.com/spotto/server/internal/domain"
	httpapi "github.com/spotto/server/internal/http"
	"github.com/spotto/server/internal/store/postgres"
)

func TestInvestorMetrics(t *testing.T) {
	store := mustConnect(t)
	t.Cleanup(store.Close)
	ctx := context.Background()

	run := time.Now().UnixNano()
	area := fmt.Sprintf("zz_invm_%d", run)
	pfx := fmt.Sprintf("usr_invm_%d_", run)
	vendorID := fmt.Sprintf("ven_invm_%d", run)
	purge := func() {
		store.Pool.Exec(ctx, `DELETE FROM claims WHERE vendor_id = $1`, vendorID)
		store.Pool.Exec(ctx, `DELETE FROM checkins WHERE traveller_id LIKE $1`, pfx+"%")
		store.Pool.Exec(ctx, `DELETE FROM users WHERE id LIKE $1`, pfx+"%")
		store.Pool.Exec(ctx, `DELETE FROM vendors WHERE id = $1`, vendorID)
	}
	purge()
	t.Cleanup(purge)

	day := func(s string) time.Time {
		d, err := time.Parse("2006-01-02", s)
		must(t, err)
		return d
	}
	colombo := func(s string) time.Time { // noon Sri Lanka time that day
		d := day(s)
		return time.Date(d.Year(), d.Month(), d.Day(), 12, 0, 0, 0, domain.ColomboTZ)
	}
	pw, _ := auth.HashPassword("testpass123")
	mk := func(id, email string, role domain.Role, created string) {
		t.Helper()
		must(t, store.CreateUser(ctx, domain.User{ID: pfx + id, Email: email, PasswordHash: pw, Role: role, CreatedAt: colombo(created)}))
		_, err := store.Pool.Exec(ctx, `
			INSERT INTO user_match_profiles (user_id, home_area, user_kind) VALUES ($1, $2, 'local')`, pfx+id, area)
		must(t, err)
	}
	act := func(id, d, platform string) {
		t.Helper()
		must(t, store.RecordUserActivity(ctx, pfx+id, day(d), platform))
	}
	mk("a", fmt.Sprintf("a%d@invm.lk", run), domain.RoleTraveller, "2001-01-02")
	mk("b", fmt.Sprintf("b%d@invm.lk", run), domain.RoleTraveller, "2001-01-03")
	mk("c", fmt.Sprintf("c%d@invm.lk", run), domain.RoleTraveller, "2001-01-09")
	mk("demo", fmt.Sprintf("d%d@invm.lk", run), domain.RoleTraveller, "2001-01-02")
	mk("test", fmt.Sprintf("e%d@example.com", run), domain.RoleTraveller, "2001-01-02")
	mk("admin", fmt.Sprintf("f%d@invm.lk", run), domain.RoleAdmin, "2001-01-02")
	mk("skip", fmt.Sprintf("g%d@invm.lk", run), domain.RoleTraveller, "2001-01-02")
	_, err := store.Pool.Exec(ctx, `UPDATE users SET demo_privilege = true WHERE id = $1`, pfx+"demo")
	must(t, err)
	_, err = store.Pool.Exec(ctx, `UPDATE user_match_profiles SET onboarding_completed_at = $2 WHERE user_id = $1`, pfx+"a", colombo("2001-01-02"))
	must(t, err)

	act("a", "2001-01-02", "ios")
	act("a", "2001-01-03", "unknown")
	act("a", "2001-01-09", "ios")
	act("a", "2001-01-23", "ios")
	act("b", "2001-01-03", "android")
	act("b", "2001-01-10", "android")
	act("c", "2001-01-09", "android")
	for _, id := range []string{"demo", "test", "admin", "skip"} {
		act(id, "2001-01-03", "ios")
		act(id, "2001-01-09", "ios")
	}
	// A later write for the same day keeps the platform it learned first.
	act("b", "2001-01-03", "ios")

	_, err = store.Pool.Exec(ctx, `INSERT INTO vendors (id, name, category, status) VALUES ($1, 'Metrics test cafe', 'restaurants', 'approved')`, vendorID)
	must(t, err)
	for i, c := range []struct{ who, at string }{{"a", "2001-01-05"}, {"test", "2001-01-05"}, {"b", "2001-02-20"}} {
		_, err = store.Pool.Exec(ctx, `
			INSERT INTO claims (id, code, vendor_id, traveller_id, claimed_at) VALUES ($1, $2, $3, $4, $5)`,
			fmt.Sprintf("clm_invm_%d_%d", run, i), fmt.Sprintf("INVM%d%d", run%1e9, i), vendorID, pfx+c.who, colombo(c.at))
		must(t, err)
	}
	_, err = store.Pool.Exec(ctx, `INSERT INTO checkins (place_id, traveller_id, created_at) VALUES ('p1', $1, $2)`, pfx+"b", colombo("2001-01-04"))
	must(t, err)

	cfg := postgres.MetricsConfig{
		ExcludeEmailLike: []string{"%@example.com", "%.test"}, ExcludeUserIDs: []string{pfx + "skip"},
		HistoryDays: 730, RecomputeDays: 35, CohortWeeks: 8, CohortHistoryWeeks: 26,
	}
	n, err := store.RollupInvestorMetricsRange(ctx, cfg, day("2001-01-01"), day("2001-02-28"), day("2001-03-01"), false)
	must(t, err)
	if n < 3 {
		t.Fatalf("counted %d travellers, want at least the 3 fixtures", n)
	}
	f := postgres.MetricsFilter{Area: area}

	t.Run("daily numbers match hand-run SQL", func(t *testing.T) {
		series, err := store.InvestorDailySeries(ctx, day("2001-01-01"), day("2001-02-28"), f)
		must(t, err)
		if len(series) != 59 {
			t.Fatalf("%d days", len(series))
		}
		byDay := map[string]postgres.MetricsDay{}
		for _, d := range series {
			byDay[d.Day] = d
		}
		want := map[string]postgres.MetricsDay{
			"2001-01-02": {DAU: 1, WAU: 1, MAU: 1, NewUsers: 1},
			"2001-01-03": {DAU: 2, WAU: 2, MAU: 2, NewUsers: 1},
			"2001-01-09": {DAU: 2, WAU: 3, MAU: 3, NewUsers: 1},
			"2001-01-10": {DAU: 1, WAU: 3, MAU: 3},
			"2001-02-01": {DAU: 0, WAU: 0, MAU: 3},
			"2001-02-08": {DAU: 0, WAU: 0, MAU: 2},
			"2001-02-28": {},
		}
		for d, w := range want {
			got := byDay[d]
			w.Day = d
			if got != w {
				t.Errorf("%s: got %+v, want %+v", d, got, w)
			}
		}
		// The same three numbers straight from the source table.
		for _, d := range []string{"2001-01-03", "2001-01-09", "2001-02-08"} {
			var dau, wau, mau int
			must(t, store.Pool.QueryRow(ctx, `
				SELECT count(DISTINCT a.user_id) FILTER (WHERE a.day = $1::date),
				       count(DISTINCT a.user_id) FILTER (WHERE a.day > $1::date - 7),
				       count(DISTINCT a.user_id)
				FROM user_activity_days a JOIN users u ON u.id = a.user_id
				JOIN user_match_profiles mp ON mp.user_id = a.user_id AND mp.home_area = $2
				WHERE a.day BETWEEN $1::date - 29 AND $1::date
				  AND u.role = 'traveller' AND NOT u.demo_privilege
				  AND u.email NOT LIKE '%@example.com' AND u.id <> $3`, d, area, pfx+"skip").Scan(&dau, &wau, &mau))
			got := byDay[d]
			if got.DAU != dau || got.WAU != wau || got.MAU != mau {
				t.Errorf("%s: rollup %d/%d/%d, SQL %d/%d/%d", d, got.DAU, got.WAU, got.MAU, dau, wau, mau)
			}
		}
	})

	t.Run("platform filter uses the day's platform", func(t *testing.T) {
		ios, err := store.InvestorDailySeries(ctx, day("2001-01-02"), day("2001-01-03"), postgres.MetricsFilter{Area: area, Platform: "ios"})
		must(t, err)
		android, err := store.InvestorDailySeries(ctx, day("2001-01-03"), day("2001-01-03"), postgres.MetricsFilter{Area: area, Platform: "android"})
		must(t, err)
		if ios[0].DAU != 1 || ios[1].DAU != 0 || android[0].DAU != 1 {
			t.Errorf("ios %+v android %+v", ios, android)
		}
	})

	t.Run("cohorts", func(t *testing.T) {
		cohorts, err := store.InvestorCohorts(ctx, day("2001-01-01"), day("2001-01-31"), f)
		must(t, err)
		if len(cohorts) != 2 {
			t.Fatalf("cohorts %+v", cohorts)
		}
		first, second := cohorts[0], cohorts[1]
		if first.Week != "2001-01-01" || first.Size != 2 || len(first.Retained) != 8 {
			t.Fatalf("first cohort %+v", first)
		}
		// "Today" is 2001-03-01, so week 8 (ending 2001-03-05) hasn't ended yet.
		if want := []int{2, 2, 0, 1, 0, 0, 0, 0}; fmt.Sprint(first.Retained) != fmt.Sprint(want) {
			t.Errorf("first retained %v, want %v", first.Retained, want)
		}
		if second.Week != "2001-01-08" || second.Size != 1 || second.Retained[0] != 1 || second.Retained[1] != 0 {
			t.Errorf("second cohort %+v", second)
		}
	})

	t.Run("funnel", func(t *testing.T) {
		got, err := store.InvestorFunnel(ctx, day("2001-01-01"), day("2001-01-31"), f)
		must(t, err)
		want := postgres.MetricsFunnel{SignedUp: 3, Onboarded: 1, SavedSpot: 0, Rated: 1, Converted: 2}
		if got != want {
			t.Errorf("got %+v, want %+v", got, want)
		}
	})

	t.Run("marketplace leaves out test travellers", func(t *testing.T) {
		m, err := store.InvestorMarketplace(ctx, cfg, day("2001-01-01"), day("2001-01-31"))
		must(t, err)
		if m.Claims != 1 || m.ActiveVendors != 1 {
			t.Errorf("claims %d active vendors %d, want 1 and 1", m.Claims, m.ActiveVendors)
		}
	})

	t.Run("a changed exclusion list rebuilds everything", func(t *testing.T) {
		c2 := cfg
		c2.ExcludeUserIDs = append([]string{pfx + "rebuild"}, cfg.ExcludeUserIDs...)
		first, err := store.RebuildInvestorMetrics(ctx, c2, time.Now())
		must(t, err)
		second, err := store.RebuildInvestorMetrics(ctx, c2, time.Now())
		must(t, err)
		if !first.Full || second.Full {
			t.Errorf("first full=%v second full=%v, want true then false", first.Full, second.Full)
		}
		if days := second.To.Sub(second.From).Hours()/24 + 1; days != float64(c2.RecomputeDays) {
			t.Errorf("ordinary run rewrote %v days, want %d", days, c2.RecomputeDays)
		}
		st, err := store.InvestorMetricsState(ctx)
		must(t, err)
		if !st.Ready || st.UpdatedAt == nil {
			t.Errorf("state %+v", st)
		}
		// Put the January 2001 rollup back for the HTTP checks below.
		_, err = store.RollupInvestorMetricsRange(ctx, cfg, day("2001-01-01"), day("2001-02-28"), day("2001-03-01"), false)
		must(t, err)
	})

	// The HTTP side: permissions, JSON and CSV.
	srvCfg := config.Config{CORSOrigins: []string{"http://localhost:3000"}, TOTPEncryptionKey: make([]byte, 32),
		VendorAppURL: "http://localhost:3000"}
	srv := httptest.NewServer(httpapi.New(store, auth.NewTokens("test-secret-"+t.Name()), srvCfg).Router(srvCfg))
	t.Cleanup(srv.Close)
	adminEmail := fmt.Sprintf("viewer%d@invm.lk", run)
	must(t, store.CreateUser(ctx, domain.User{ID: pfx + "viewer", Email: adminEmail, PasswordHash: pw, Role: domain.RoleAdmin, CreatedAt: time.Now()}))
	adminTok := loginAs(t, srv, adminEmail, "testpass123")
	q := "?from=2001-01-01&to=2001-01-31&area=" + area

	t.Run("routes need metrics.view", func(t *testing.T) {
		for _, p := range []string{"overview", "cohorts", "funnel", "marketplace", "export"} {
			if code := doReq(t, srv, http.MethodGet, "/admin/metrics/"+p+q, adminTok, nil); code != http.StatusForbidden {
				t.Errorf("%s without permission: %d", p, code)
			}
		}
		_, err := store.Pool.Exec(ctx, `UPDATE users SET admin_permissions = '{metrics.view}' WHERE id = $1`, pfx+"viewer")
		must(t, err)
		var overview struct {
			Tiles []struct {
				ID         string  `json:"id"`
				Value      float64 `json:"value"`
				Definition string  `json:"definition"`
			} `json:"tiles"`
			Daily []postgres.MetricsDay `json:"daily"`
		}
		if code := doReqJSON(t, srv, http.MethodGet, "/admin/metrics/overview"+q, adminTok, nil, &overview); code != http.StatusOK {
			t.Fatalf("overview: %d", code)
		}
		if len(overview.Daily) != 31 || len(overview.Tiles) == 0 {
			t.Fatalf("overview %+v", overview)
		}
		for _, tl := range overview.Tiles {
			if tl.Definition == "" {
				t.Errorf("tile %s has no definition", tl.ID)
			}
			if tl.ID == "new_users" && tl.Value != 3 {
				t.Errorf("new users %v, want 3", tl.Value)
			}
		}
		if code := doReq(t, srv, http.MethodGet, "/admin/metrics/overview?from=2001-02-01&to=2001-01-01", adminTok, nil); code != http.StatusBadRequest {
			t.Errorf("backwards range: %d", code)
		}
	})

	t.Run("CSV export opens in a spreadsheet", func(t *testing.T) {
		for _, report := range []string{"summary", "daily", "cohorts"} {
			req, _ := http.NewRequest(http.MethodGet, srv.URL+"/admin/metrics/export"+q+"&report="+report, nil)
			req.Header.Set("Authorization", "Bearer "+adminTok)
			res, err := http.DefaultClient.Do(req)
			must(t, err)
			body, _ := io.ReadAll(res.Body)
			res.Body.Close()
			if res.StatusCode != http.StatusOK || res.Header.Get("Content-Type") != "text/csv; charset=utf-8" {
				t.Fatalf("%s: %d %s", report, res.StatusCode, res.Header.Get("Content-Type"))
			}
			if !bytes.HasPrefix(body, []byte("\xEF\xBB\xBF")) {
				t.Errorf("%s: no UTF-8 BOM", report)
			}
			rows, err := csv.NewReader(bytes.NewReader(bytes.TrimPrefix(body, []byte("\xEF\xBB\xBF")))).ReadAll()
			if err != nil {
				t.Fatalf("%s: not valid CSV: %v", report, err)
			}
			if len(rows) < 2 {
				t.Errorf("%s: %d rows", report, len(rows))
			}
			if report == "daily" && len(rows) != 32 {
				t.Errorf("daily: %d rows, want header + 31", len(rows))
			}
		}
	})

	t.Run("an app request marks the traveller active", func(t *testing.T) {
		email := fmt.Sprintf("live%d@invm.lk", run)
		must(t, store.CreateUser(ctx, domain.User{ID: pfx + "live", Email: email, PasswordHash: pw, Role: domain.RoleTraveller, CreatedAt: time.Now()}))
		tok := loginAs(t, srv, email, "testpass123")
		req, _ := http.NewRequest(http.MethodGet, srv.URL+"/me", nil)
		req.Header.Set("Authorization", "Bearer "+tok)
		req.Header.Set("X-Spotto-Device", "iPhone15,2")
		res, err := http.DefaultClient.Do(req)
		must(t, err)
		res.Body.Close()
		var platform string
		must(t, store.Pool.QueryRow(ctx, `SELECT platform FROM user_activity_days WHERE user_id = $1`, pfx+"live").Scan(&platform))
		if platform != "ios" {
			t.Errorf("platform %q", platform)
		}
	})
}
