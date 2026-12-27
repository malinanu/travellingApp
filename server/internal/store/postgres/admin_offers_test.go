package postgres

import (
	"context"
	"fmt"
	"testing"
	"time"
)

// The admin Offers monitor joins each offer to its vendor. Vendors keep their
// area in region_id (there is no region column), so the list must read the
// region's name from regions and not fail the whole query.
func TestListAdminOffersShowsVendorRegion(t *testing.T) {
	store := testStore(t)
	ctx := context.Background()
	run := time.Now().UnixNano()
	reg := fmt.Sprintf("reg_aoff_%d", run)
	venNamed := fmt.Sprintf("ven_aoff_%d_named", run)
	venBare := fmt.Sprintf("ven_aoff_%d_bare", run)
	venNone := fmt.Sprintf("ven_aoff_%d_none", run)
	offPfx := fmt.Sprintf("off_aoff_%d_", run)
	t.Cleanup(func() {
		c := context.Background()
		_, _ = store.Pool.Exec(c, `DELETE FROM vendors WHERE id LIKE $1`, fmt.Sprintf("ven_aoff_%d_%%", run))
		_, _ = store.Pool.Exec(c, `DELETE FROM regions WHERE id = $1`, reg)
	})
	mustExec := func(sql string, args ...any) {
		t.Helper()
		if _, err := store.Pool.Exec(ctx, sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	mustExec(`INSERT INTO regions (id, name) VALUES ($1, 'Kandy Test')`, reg)
	mustExec(`INSERT INTO vendors (id, name, category, status, region_id) VALUES ($1, $1, 'uncategorized', 'approved', $2)`, venNamed, reg)
	mustExec(`INSERT INTO vendors (id, name, category, status, region_id) VALUES ($1, $1, 'uncategorized', 'approved', 'unknown-area')`, venBare)
	mustExec(`INSERT INTO vendors (id, name, category, status) VALUES ($1, $1, 'uncategorized', 'approved')`, venNone)
	for _, v := range []string{venNamed, venBare, venNone} {
		mustExec(`INSERT INTO offers (id, vendor_id, title, status) VALUES ($1, $2, 'Region check', 'live')`, offPfx+v, v)
	}

	items, counts, err := store.ListAdminOffers(ctx, "live", fmt.Sprintf("ven_aoff_%d", run))
	if err != nil {
		t.Fatalf("ListAdminOffers(live): %v", err)
	}
	if counts["live"] < 3 {
		t.Fatalf("live count = %d, want at least 3", counts["live"])
	}
	got := map[string]string{}
	for _, it := range items {
		got[it.VendorID] = it.VendorRegion
	}
	want := map[string]string{venNamed: "Kandy Test", venBare: "unknown-area", venNone: ""}
	for v, w := range want {
		r, ok := got[v]
		if !ok {
			t.Fatalf("offer for %s missing from the list", v)
		}
		if r != w {
			t.Errorf("vendor %s region = %q, want %q", v, r, w)
		}
	}
}
