package httpapi_test

// Geo-analytics data: businesses stuck in the catch-all "uncategorized"
// category get their real one. Town numbers are covered by geo_heat_test.go.

import (
	"context"
	"encoding/json"
	"testing"
)

func TestRecategorizeUncategorizedVendors(t *testing.T) {
	store := mustConnect(t)
	loadCategories(t, store)
	ctx := context.Background()
	purge := func() {
		store.Pool.Exec(ctx, `DELETE FROM places WHERE id LIKE 'plc_recat_%'`)
		store.Pool.Exec(ctx, `DELETE FROM vendors WHERE id LIKE 'ven_recat_%'`)
	}
	purge()
	t.Cleanup(purge)
	execSQL(t, store, `INSERT INTO vendor_categories (id, label, segment, icon) VALUES ('uncategorized', 'Uncategorized', 'General', 'storefront') ON CONFLICT (id) DO NOTHING`)
	for _, id := range []string{"ven_recat_tags", "ven_recat_id", "ven_recat_noplace"} {
		execSQL(t, store, `INSERT INTO vendors (id, name, category, status) VALUES ($1, $1, 'uncategorized', 'approved')`, id)
	}
	execSQL(t, store, `INSERT INTO places (id, name, vendor_id, data) VALUES ('plc_recat_tags', 'Tags', 'ven_recat_tags', '{"type":"food","tags":["Cafe"]}')`)
	execSQL(t, store, `INSERT INTO places (id, name, vendor_id, data) VALUES ('plc_recat_id', 'Id', 'ven_recat_id', '{"categoryId":"bars"}')`)

	n, err := store.RecategorizeUncategorizedVendors(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if n < 2 {
		t.Fatalf("moved %d businesses, want at least 2", n)
	}
	for id, want := range map[string]string{"ven_recat_tags": "coffee", "ven_recat_id": "bars", "ven_recat_noplace": "uncategorized"} {
		var got string
		store.Pool.QueryRow(ctx, `SELECT category FROM vendors WHERE id=$1`, id).Scan(&got)
		if got != want {
			t.Errorf("%s: category %q, want %q", id, got, want)
		}
	}
	var data map[string]any
	var raw []byte
	store.Pool.QueryRow(ctx, `SELECT data FROM places WHERE id='plc_recat_tags'`).Scan(&raw)
	json.Unmarshal(raw, &data)
	if data["categoryId"] != "coffee" || data["color"] != "coral" {
		t.Errorf("place data not brought in line: %v", data)
	}
	// Running again changes nothing.
	if n, err := store.RecategorizeUncategorizedVendors(ctx); err != nil || n != 0 {
		t.Fatalf("second run: %d, %v", n, err)
	}
}

func TestDropImportedVendorNameSuffix(t *testing.T) {
	store := mustConnect(t)
	ctx := context.Background()
	purge := func() {
		store.Pool.Exec(ctx, `DELETE FROM places WHERE id LIKE 'plc_gplace_%'`)
		store.Pool.Exec(ctx, `DELETE FROM vendors WHERE id LIKE 'ven_gplace_%'`)
	}
	purge()
	t.Cleanup(purge)

	// An imported business ("<place> Vendor"), a business genuinely named
	// "... Vendor" whose place has another name, and one with no place.
	for _, v := range [][2]string{
		{"ven_gplace_imp", "Cafe Kumbuk Vendor"},
		{"ven_gplace_real", "Lanka Fruit Vendor"},
		{"ven_gplace_none", "No Place Vendor"},
	} {
		execSQL(t, store, `INSERT INTO vendors (id, name, category, status) VALUES ($1, $2, 'coffee', 'approved')`, v[0], v[1])
	}
	execSQL(t, store, `INSERT INTO places (id, name, vendor_id, data) VALUES
		('plc_gplace_imp', 'Cafe Kumbuk', 'ven_gplace_imp', '{"blurb":"Garden café","cover":"/media/raw/vendor/ven_gplace_imp/c.jpg","hours":{"monday":{"open":"08:00","close":"18:00"}}}'),
		('plc_gplace_real', 'Fruit stall', 'ven_gplace_real', '{}')`)

	n, err := store.DropImportedVendorNameSuffix(ctx)
	if err != nil || n < 1 {
		t.Fatalf("rename: %d, %v", n, err)
	}
	for id, want := range map[string]string{
		"ven_gplace_imp":  "Cafe Kumbuk",
		"ven_gplace_real": "Lanka Fruit Vendor",
		"ven_gplace_none": "No Place Vendor",
	} {
		var got string
		store.Pool.QueryRow(ctx, `SELECT name FROM vendors WHERE id=$1`, id).Scan(&got)
		if got != want {
			t.Errorf("%s: name %q, want %q", id, got, want)
		}
	}
	if n, err := store.DropImportedVendorNameSuffix(ctx); err != nil || n != 0 {
		t.Fatalf("second run: %d, %v", n, err)
	}
}
