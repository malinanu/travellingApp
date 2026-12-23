package postgres

import (
	"context"
	"fmt"
	"testing"
	"time"
)

// The rollup queries against a real database: a logged search keeps no
// user and gets the category its results point to; slot counts are grouped
// by Sri Lanka weekday and half hour, approved vendors only; and the
// rollup tables round-trip through ReplaceInsightRollups.
func TestSearchInsightQueries(t *testing.T) {
	store := testStore(t)
	ctx := context.Background()
	sfx := fmt.Sprint(time.Now().UnixNano())
	cafe, pending, place := "ins-cafe-"+sfx, "ins-pending-"+sfx, "ins-place-"+sfx
	region := "ins-region-" + sfx
	t.Cleanup(func() {
		c := context.Background()
		_, _ = store.Pool.Exec(c, `DELETE FROM search_log WHERE region_id = $1`, region)
		_, _ = store.Pool.Exec(c, `DELETE FROM places WHERE id = $1`, place)
		_, _ = store.Pool.Exec(c, `DELETE FROM vendors WHERE id = ANY($1)`, []string{cafe, pending})
	})
	if _, err := store.Pool.Exec(ctx, `
		INSERT INTO vendor_categories (id, label, segment, icon) VALUES ('cafe', 'Café', 'hospitality', 'Coffee')
		ON CONFLICT (id) DO NOTHING`); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Pool.Exec(ctx, `
		INSERT INTO vendors (id, name, category, status) VALUES ($1, 'Test cafe', 'cafe', 'approved'), ($2, 'Pending', 'cafe', 'pending')`,
		cafe, pending); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Pool.Exec(ctx, `INSERT INTO places (id, name, vendor_id) VALUES ($1, 'Test cafe', $2)`, place, cafe); err != nil {
		t.Fatal(err)
	}

	at := time.Date(2026, 12, 18, 13, 45, 12, 0, time.UTC) // Fri 19:15 Colombo
	for i := 0; i < 5; i++ {
		if err := store.LogSearch(ctx, SearchLogEntry{Query: "iced coffee", RegionID: region, PlaceIDs: []string{place, "no-such-place"}, At: at}); err != nil {
			t.Fatal(err)
		}
	}
	if err := store.LogSearch(ctx, SearchLogEntry{Query: "beach", RegionID: region, At: at}); err != nil {
		t.Fatal(err)
	}
	var hour time.Time
	if err := store.Pool.QueryRow(ctx, `SELECT hour_bucket FROM search_log WHERE region_id = $1 LIMIT 1`, region).Scan(&hour); err != nil {
		t.Fatal(err)
	}
	if !hour.Equal(at.Truncate(time.Hour)) {
		t.Errorf("hour bucket %v, want %v", hour, at.Truncate(time.Hour))
	}
	counts, err := store.SearchCountsSince(ctx, at.Add(-time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]int{}
	for _, c := range counts {
		if c.RegionID == region {
			got[c.Category+"|"+c.Query] = c.N
		}
	}
	if got["cafe|iced coffee"] != 5 || got["|beach"] != 1 || len(got) != 2 {
		t.Errorf("search counts = %v", got)
	}

	// Fri 19:15 and 19:45 Colombo (evening), Sat 01:10 Colombo (late).
	ev := func(vendor, kind string, ts time.Time) {
		t.Helper()
		if _, err := store.Pool.Exec(ctx,
			`INSERT INTO place_events (place_id, vendor_id, kind, created_at) VALUES ($1, $2, $3, $4)`,
			place, vendor, kind, ts); err != nil {
			t.Fatal(err)
		}
	}
	ev(cafe, "profile_view", at)
	ev(cafe, "profile_view", at.Add(30*time.Minute))
	ev(cafe, "directions", at.Add(30*time.Minute))
	ev(cafe, "call", at) // not counted
	ev(cafe, "impression", time.Date(2026, 12, 18, 19, 40, 0, 0, time.UTC))
	ev(pending, "impression", at) // not approved
	slots, err := store.VendorSlotCountsSince(ctx, at.Add(-time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	gs := map[string]int{}
	for _, c := range slots {
		if c.VendorID == pending {
			t.Errorf("a pending vendor's events were counted: %+v", c)
		}
		if c.VendorID == cafe {
			gs[fmt.Sprintf("%d/%d/%s", c.Weekday, c.HalfHour, c.Kind)] = c.N
		}
	}
	want := map[string]int{
		"5/38/profile_view": 1, // Fri 19:00–19:30
		"5/39/profile_view": 1, // Fri 19:30–20:00
		"5/39/directions":   1,
		"6/2/impression":    1, // Sat 01:00–01:30
	}
	if len(gs) != len(want) {
		t.Errorf("slot counts = %v, want %v", gs, want)
	}
	for k, n := range want {
		if gs[k] != n {
			t.Errorf("slot %s = %d, want %d", k, gs[k], n)
		}
	}

	now := time.Now()
	if err := store.ReplaceInsightRollups(ctx,
		[]InsightTerm{{RegionID: region, Category: "cafe", Term: "iced coffee", Searches: 5, Rank: 1}},
		[]InsightSlot{{Scope: InsightScopeVendor, ScopeID: cafe, Dim: InsightDimBlock, Bucket: "tb_evening", ProfileViews: 2, Directions: 1, Businesses: 1}},
		now); err != nil {
		t.Fatal(err)
	}
	terms, err := store.InsightTerms(ctx, region, "cafe")
	if err != nil {
		t.Fatal(err)
	}
	if len(terms) != 1 || terms[0].Term != "iced coffee" || terms[0].Searches != 5 {
		t.Errorf("terms = %+v", terms)
	}
	rows, computed, err := store.InsightSlots(ctx, InsightScopeVendor, cafe, "")
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 1 || rows[0].ProfileViews != 2 || rows[0].Directions != 1 || computed.IsZero() {
		t.Errorf("slots = %+v at %v", rows, computed)
	}

	n, err := store.PruneSearchLog(ctx, at.Add(2*time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if n < 6 {
		t.Errorf("pruned %d searches, want at least 6", n)
	}
}
