package postgres

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/spotto/server/internal/domain"
)

// The admin dashboard's numbers against a real database. Totals are global,
// so each check compares the count before and after its fixtures.

// Only real travellers and vendors with a real account count in the
// headline totals: admins, vendor accounts, demo/test/locked logins and
// placeholder vendors for imported spots stay out.
func TestPlatformAnalyticsCountsRealAccountsOnly(t *testing.T) {
	store := testStore(t)
	ctx := context.Background()
	run := time.Now().UnixNano()
	pfx := fmt.Sprintf("usr_dash_%d_", run)
	vpfx := fmt.Sprintf("ven_dash_%d_", run)
	t.Cleanup(func() {
		c := context.Background()
		_, _ = store.Pool.Exec(c, `DELETE FROM users WHERE id LIKE $1`, pfx+"%")
		_, _ = store.Pool.Exec(c, `DELETE FROM vendors WHERE id LIKE $1`, vpfx+"%")
	})
	cfg := MetricsConfig{ExcludeEmailLike: []string{"%@spotto.dev", "%@example.com"}}

	before, err := store.PlatformAnalytics(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}

	for _, v := range []string{"real", "placeholder", "imported", "demo"} {
		if _, err := store.Pool.Exec(ctx, `INSERT INTO vendors (id, name, category, status) VALUES ($1, $1, 'uncategorized', 'approved')`, vpfx+v); err != nil {
			t.Fatal(err)
		}
	}
	ven := func(v string) *string { id := vpfx + v; return &id }
	mk := func(id, email string, role domain.Role, vendorID *string, demo bool) {
		t.Helper()
		if err := store.CreateUser(ctx, domain.User{
			ID: pfx + id, Email: email, PasswordHash: "x", Role: role, VendorID: vendorID,
			DemoPrivilege: demo, CreatedAt: time.Now(),
		}); err != nil {
			t.Fatal(err)
		}
	}
	mk("traveller", fmt.Sprintf("t%d@dash.lk", run), domain.RoleTraveller, nil, false)
	mk("admin", fmt.Sprintf("a%d@dash.lk", run), domain.RoleAdmin, nil, false)
	mk("owner", fmt.Sprintf("o%d@dash.lk", run), domain.RoleVendor, ven("real"), false)
	mk("seeded", fmt.Sprintf("s%d@spotto.dev", run), domain.RoleTraveller, nil, false)
	mk("tester", fmt.Sprintf("e%d@example.com", run), domain.RoleTraveller, nil, false)
	mk("demo", fmt.Sprintf("d%d@dash.lk", run), domain.RoleTraveller, nil, true)
	mk("locked", fmt.Sprintf("l%d@dash.lk", run), domain.RoleTraveller, nil, false)
	mk("import", fmt.Sprintf("import_%d@spotto.dev", run), domain.RoleVendor, ven("imported"), false)
	mk("demoowner", fmt.Sprintf("do%d@dash.lk", run), domain.RoleVendor, ven("demo"), true)
	if _, err := store.Pool.Exec(ctx, `UPDATE users SET password_hash = '!locked' WHERE id = ANY($1)`,
		[]string{pfx + "locked", pfx + "import"}); err != nil {
		t.Fatal(err)
	}

	after, err := store.PlatformAnalytics(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	if d := after.TotalUsers - before.TotalUsers; d != 1 {
		t.Errorf("travellers went up by %d, want 1 (only the real traveller)", d)
	}
	if d := after.TotalVendors - before.TotalVendors; d != 1 {
		t.Errorf("vendors went up by %d, want 1 (only the vendor with a real owner)", d)
	}
}

// Weekly buckets start on Mondays, so this week's sign-ups land in the
// last bucket instead of between buckets; daily mode is unchanged.
func TestAdminGrowthSeriesBuckets(t *testing.T) {
	store := testStore(t)
	ctx := context.Background()
	run := time.Now().UnixNano()
	pfx := fmt.Sprintf("usr_grow_%d_", run)
	vendorID := fmt.Sprintf("ven_grow_%d", run)
	t.Cleanup(func() {
		c := context.Background()
		_, _ = store.Pool.Exec(c, `DELETE FROM users WHERE id LIKE $1`, pfx+"%")
		_, _ = store.Pool.Exec(c, `DELETE FROM vendors WHERE id = $1`, vendorID)
	})

	series := func(granularity string, days int) []domain.AdminGrowthPoint {
		t.Helper()
		pts, err := store.AdminGrowthSeries(ctx, granularity, days)
		if err != nil {
			t.Fatalf("%s series: %v", granularity, err)
		}
		return pts
	}
	weeklyBefore := series("weekly", 30)
	dailyBefore := series("daily", 30)
	if len(weeklyBefore) != 12 {
		t.Fatalf("weekly series has %d buckets, want 12", len(weeklyBefore))
	}
	if len(dailyBefore) != 30 {
		t.Fatalf("daily series has %d buckets, want 30", len(dailyBefore))
	}

	for i := 0; i < 2; i++ {
		if err := store.CreateUser(ctx, domain.User{
			ID: fmt.Sprintf("%s%d", pfx, i), Email: fmt.Sprintf("g%d_%d@grow.lk", run, i),
			PasswordHash: "x", Role: domain.RoleTraveller, CreatedAt: time.Now(),
		}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := store.Pool.Exec(ctx, `INSERT INTO vendors (id, name, category, status) VALUES ($1, $1, 'uncategorized', 'approved')`, vendorID); err != nil {
		t.Fatal(err)
	}

	weekly := series("weekly", 30)
	daily := series("daily", 30)
	last := func(p []domain.AdminGrowthPoint) domain.AdminGrowthPoint { return p[len(p)-1] }
	if d := last(weekly).NewUsers - last(weeklyBefore).NewUsers; d != 2 {
		t.Errorf("this week's new users went up by %d, want 2", d)
	}
	if d := last(weekly).ApprovedVendors - last(weeklyBefore).ApprovedVendors; d != 1 {
		t.Errorf("this week's approved vendors went up by %d, want 1", d)
	}
	if d := last(daily).NewUsers - last(dailyBefore).NewUsers; d != 2 {
		t.Errorf("today's new users went up by %d, want 2", d)
	}
}

// The admin queue and vendor list show docs, photos and Wi-Fi from the
// vendor's real uploads and profile, not the stored columns only the demo
// generator fills.
func TestAdminVendorsComputesAssets(t *testing.T) {
	store := testStore(t)
	ctx := context.Background()
	run := time.Now().UnixNano()
	full, bare := fmt.Sprintf("ven_assets_%d_full", run), fmt.Sprintf("ven_assets_%d_bare", run)
	t.Cleanup(func() {
		c := context.Background()
		_, _ = store.Pool.Exec(c, `DELETE FROM media WHERE owner_id = ANY($1)`, []string{full, bare})
		_, _ = store.Pool.Exec(c, `DELETE FROM vendors WHERE id = ANY($1)`, []string{full, bare})
	})
	if _, err := store.Pool.Exec(ctx, `
		INSERT INTO vendors (id, name, category, status, profile) VALUES
			($1, $1, 'uncategorized', 'pending', '{"wifi": {"enabled": true, "score": 7.5, "speed": 40}}'),
			($2, $2, 'uncategorized', 'pending', '{"wifi": {"enabled": false, "score": 9}}')`, full, bare); err != nil {
		t.Fatal(err)
	}
	// The stored columns say otherwise; they must not show through.
	if _, err := store.Pool.Exec(ctx, `UPDATE vendors SET docs = true, photos = 9, wifi_score = 8.8 WHERE id = $1`, bare); err != nil {
		t.Fatal(err)
	}
	for i, m := range []struct{ kind, role string }{
		{"image", "cover"}, {"image", "gallery"}, {"image", "gallery"}, {"video", "promo"}, {"doc", "br_cert"},
	} {
		if _, err := store.Pool.Exec(ctx, `
			INSERT INTO media (id, owner_type, owner_id, kind, role, object_key, url, content_type, uploaded_by)
			VALUES ($1, 'vendor', $2, $3, $4, $1, '/media/raw/' || $1, 'application/octet-stream', 'test')`,
			fmt.Sprintf("med_assets_%d_%d", run, i), full, m.kind, m.role); err != nil {
			t.Fatal(err)
		}
	}

	list, err := store.AdminVendors(ctx, "pending")
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]domain.Vendor{}
	for _, v := range list {
		got[v.ID] = v
	}
	f, b := got[full], got[bare]
	if !f.Docs || f.Photos != 3 || f.WifiScore == nil || *f.WifiScore != 7.5 {
		t.Errorf("full vendor: docs=%v photos=%d wifi=%v, want true, 3, 7.5", f.Docs, f.Photos, f.WifiScore)
	}
	if b.Docs || b.Photos != 0 || b.WifiScore != nil {
		t.Errorf("bare vendor: docs=%v photos=%d wifi=%v, want false, 0, none", b.Docs, b.Photos, b.WifiScore)
	}
}
