package httpapi

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/spotto/server/internal/auth"
	"github.com/spotto/server/internal/config"
	"github.com/spotto/server/internal/domain"
	"github.com/spotto/server/internal/store/postgres"
)

func TestNormaliseSearchQuery(t *testing.T) {
	cases := map[string]string{
		"  Best KOTTU near me!! ":           "best kottu",
		"kottu kottu galle":                 "kottu galle",
		"call 0771234567 cafe":              "call cafe",
		"pizza for 2":                       "pizza",
		"a":                                 "",
		"the of and":                        "",
		"one two three four five six seven": "one two three four five six",
		"rooftop bar 24h":                   "rooftop bar 24h",
		"x@y.com":                           "com",
	}
	for in, want := range cases {
		if got := normaliseSearchQuery(in); got != want {
			t.Errorf("normalise(%q) = %q, want %q", in, got, want)
		}
	}
}

// A query is only kept where it was searched at least 5 times; below that
// it could point to one person. Counts from two areas add up in the Sri
// Lanka scope but stay apart in each area.
func TestRollupSearchTermsThreshold(t *testing.T) {
	counts := []postgres.SearchCount{
		{RegionID: "galle", Category: "cafe", Query: "iced coffee", N: 5},
		{RegionID: "galle", Category: "", Query: "secret", N: 4},
		{RegionID: "galle", Category: "", Query: "kottu", N: 3},
		{RegionID: "colombo", Category: "", Query: "kottu", N: 2},
		{RegionID: "", Category: "", Query: "beach", N: 9},
	}
	got := map[string]int{}
	for _, tm := range rollupSearchTerms(counts, minSearchesShown, insightTopTerms) {
		got[tm.RegionID+"|"+tm.Category+"|"+tm.Term] = tm.Searches
	}
	want := map[string]int{
		"galle|cafe|iced coffee": 5,
		"galle||iced coffee":     5,
		"|cafe|iced coffee":      5,
		"||iced coffee":          5,
		"||kottu":                5,
		"||beach":                9,
	}
	if len(got) != len(want) {
		t.Fatalf("got %v, want %v", got, want)
	}
	for k, n := range want {
		if got[k] != n {
			t.Errorf("%s: got %d, want %d (all: %v)", k, got[k], n, got)
		}
	}
	for k := range got {
		if strings.Contains(k, "secret") {
			t.Errorf("a query searched 4 times was kept: %s", k)
		}
	}
}

func TestRollupSearchTermsRankAndTop(t *testing.T) {
	var counts []postgres.SearchCount
	for i, q := range []string{"a1", "b2", "c3", "d4"} {
		counts = append(counts, postgres.SearchCount{RegionID: "ella", Query: q, N: 10 + i})
	}
	counts = append(counts, postgres.SearchCount{RegionID: "ella", Query: "aa", N: 13}) // ties d4
	terms := rollupSearchTerms(counts, 5, 3)
	var ella []postgres.InsightTerm
	for _, tm := range terms {
		if tm.RegionID == "ella" {
			ella = append(ella, tm)
		}
	}
	if len(ella) != 3 {
		t.Fatalf("want top 3, got %v", ella)
	}
	if ella[0].Term != "aa" || ella[1].Term != "d4" || ella[2].Term != "c3" {
		t.Errorf("order: %v", ella)
	}
	for i, tm := range ella {
		if tm.Rank != i+1 {
			t.Errorf("rank of %s = %d, want %d", tm.Term, tm.Rank, i+1)
		}
	}
}

func approvedVendor(id, cat, region string) domain.Vendor {
	r := region
	return domain.Vendor{ID: id, Category: cat, RegionID: &r, Status: "approved"}
}

// Half hours land in the right block and weekday; the category totals only
// exist for groups of at least 5 businesses.
func TestRollupSlots(t *testing.T) {
	var vendors []domain.Vendor
	for _, id := range []string{"v1", "v2", "v3", "v4", "v5"} {
		vendors = append(vendors, approvedVendor(id, "cafe", "galle"))
	}
	// Four bars in Galle and one in Ella: no area comparison for bars, but
	// five in Sri Lanka.
	for _, id := range []string{"b1", "b2", "b3", "b4"} {
		vendors = append(vendors, approvedVendor(id, "bar-pub", "galle"))
	}
	vendors = append(vendors, approvedVendor("b5", "bar-pub", "ella"))
	counts := []postgres.VendorSlotCount{
		{VendorID: "v1", Weekday: 5, HalfHour: 23, Kind: "profile_view", N: 4}, // Fri 11:30 midday
		{VendorID: "v1", Weekday: 5, HalfHour: 22, Kind: "impression", N: 10},  // Fri 11:00 morning
		{VendorID: "v2", Weekday: 6, HalfHour: 45, Kind: "directions", N: 2},   // Sat 22:30 late
		{VendorID: "v2", Weekday: 0, HalfHour: 7, Kind: "impression", N: 1},    // Sun 03:30 late
		{VendorID: "b1", Weekday: 1, HalfHour: 38, Kind: "impression", N: 3},   // Mon 19:00 evening
		{VendorID: "gone", Weekday: 1, HalfHour: 38, Kind: "impression", N: 99},
	}
	rows := rollupSlots(vendors, counts, postgres.MinBenchmarkCohort)
	find := func(scope, id, cat, dim, bucket string) *postgres.InsightSlot {
		for i := range rows {
			r := rows[i]
			if r.Scope == scope && r.ScopeID == id && r.Category == cat && r.Dim == dim && r.Bucket == bucket {
				return &rows[i]
			}
		}
		return nil
	}
	if r := find("vendor", "v1", "", "block", domain.TimeBlockMidday); r == nil || r.ProfileViews != 4 {
		t.Errorf("v1 midday: %+v", r)
	}
	if r := find("vendor", "v1", "", "block", domain.TimeBlockMorning); r == nil || r.Impressions != 10 {
		t.Errorf("v1 morning: %+v", r)
	}
	if r := find("vendor", "v1", "", "dow", "fri"); r == nil || r.Impressions != 10 || r.ProfileViews != 4 {
		t.Errorf("v1 friday: %+v", r)
	}
	if r := find("area", "galle", "cafe", "block", domain.TimeBlockLate); r == nil || r.Directions != 2 || r.Impressions != 1 || r.Businesses != 5 {
		t.Errorf("galle cafes late: %+v", r)
	}
	if r := find("area", "galle", "cafe", "block", domain.TimeBlockSunset); r == nil || r.Impressions != 0 {
		t.Errorf("an empty block of a written group should be there with zeros: %+v", r)
	}
	if r := find("area", "galle", "bar-pub", "block", domain.TimeBlockEvening); r != nil {
		t.Errorf("4 bars in Galle must not get an area comparison: %+v", r)
	}
	if r := find("country", "", "bar-pub", "block", domain.TimeBlockEvening); r == nil || r.Impressions != 3 || r.Businesses != 5 {
		t.Errorf("bars in Sri Lanka evening: %+v", r)
	}
	if r := find("vendor", "v3", "", "block", domain.TimeBlockMorning); r != nil {
		t.Errorf("vendor without activity should have no rows: %+v", r)
	}
	if r := find("vendor", "gone", "", "block", domain.TimeBlockEvening); r != nil {
		t.Errorf("events of a vendor that isn't approved were counted: %+v", r)
	}
	// Every written group has all 7 blocks and 7 days.
	per := map[string]int{}
	for _, r := range rows {
		per[r.Scope+"|"+r.ScopeID+"|"+r.Category]++
	}
	for g, n := range per {
		if n != 14 {
			t.Errorf("group %s has %d rows, want 14", g, n)
		}
	}
}

func TestVendorAreaID(t *testing.T) {
	r := "kandy"
	if got := vendorAreaID(domain.Vendor{RegionID: &r, Lat: 6.05, Lng: 80.22}); got != "kandy" {
		t.Errorf("region set: got %q", got)
	}
	if got := vendorAreaID(domain.Vendor{Lat: 6.0535, Lng: 80.2210}); got != "galle" {
		t.Errorf("pin in Galle: got %q", got)
	}
	if got := vendorAreaID(domain.Vendor{}); got != "" {
		t.Errorf("no pin: got %q", got)
	}
}

func TestBuildTrendSlots(t *testing.T) {
	you := []postgres.InsightSlot{
		{Dim: "block", Bucket: domain.TimeBlockEvening, ProfileViews: 5, Impressions: 5},
		{Dim: "dow", Bucket: "fri", ProfileViews: 5},
	}
	cat := []postgres.InsightSlot{
		{Dim: "block", Bucket: domain.TimeBlockEvening, ProfileViews: 20, Impressions: 20},
		{Dim: "block", Bucket: domain.TimeBlockMorning, Impressions: 50},
		{Dim: "dow", Bucket: "fri", ProfileViews: 20},
	}
	blocks, days, busiest := buildTrendSlots(you, cat)
	if len(blocks) != 7 || len(days) != 7 {
		t.Fatalf("got %d blocks, %d days", len(blocks), len(days))
	}
	if busiest != domain.TimeBlockMorning {
		t.Errorf("busiest = %s, want tb_morning (the category's busiest)", busiest)
	}
	for _, b := range blocks {
		switch b.ID {
		case domain.TimeBlockEvening:
			if b.SharePct == nil || *b.SharePct != 25 {
				t.Errorf("evening share = %v, want 25", b.SharePct)
			}
		case domain.TimeBlockMorning:
			if b.SharePct == nil || *b.SharePct != 0 {
				t.Errorf("morning share = %v, want 0", b.SharePct)
			}
		case domain.TimeBlockSunset:
			if b.SharePct != nil {
				t.Errorf("no activity: share should be null, got %d", *b.SharePct)
			}
		}
	}
	if days[0].ID != "mon" || days[4].ID != "fri" || days[4].SharePct == nil || *days[4].SharePct != 25 {
		t.Errorf("days: %+v", days)
	}

	// Without a comparison: no category, no share, busiest is the vendor's.
	blocks, _, busiest = buildTrendSlots(you, nil)
	if busiest != domain.TimeBlockEvening {
		t.Errorf("busiest without comparison = %s", busiest)
	}
	for _, b := range blocks {
		if b.Category != nil || b.SharePct != nil {
			t.Errorf("%s has a comparison without one: %+v", b.ID, b)
		}
	}
}

func TestInsightEmailLines(t *testing.T) {
	if a, b := insightEmailLines(nil); a != "" || b != "" {
		t.Errorf("nil: %q %q", a, b)
	}
	share := 12
	tr := &searchTrends{
		Searches: searchTrendTerms{Terms: []postgres.InsightTerm{
			{Term: "kottu", Searches: 40}, {Term: "iced coffee", Searches: 9}, {Term: "brunch", Searches: 7}, {Term: "wifi", Searches: 5},
		}},
		Comparison:   "area",
		BusiestBlock: domain.TimeBlockEvening,
		Blocks:       []trendSlot{{ID: domain.TimeBlockEvening, Label: "Evening", Hours: "19:00–22:30", SharePct: &share}},
	}
	top, busiest := insightEmailLines(tr)
	if top != "kottu (40), iced coffee (9), brunch (7)" {
		t.Errorf("top = %q", top)
	}
	if busiest != "Evening, 19:00–22:30 (your share: 12%)" {
		t.Errorf("busiest = %q", busiest)
	}
	tr.Comparison = "none"
	if _, busiest = insightEmailLines(tr); busiest != "" {
		t.Errorf("no comparison should not name a busiest time: %q", busiest)
	}
}

// The rollup runs every night at 02:30 Sri Lanka time and always moves on.
func TestInsightsSchedule(t *testing.T) {
	now := time.Date(2026, 12, 23, 20, 0, 0, 0, time.UTC) // 01:30 Colombo, Dec 24
	next := insightsSchedule{}.Next(now)
	local := inSriLanka(next)
	if local.Hour() != 2 || local.Minute() != 30 || local.Day() != 24 {
		t.Fatalf("next = %v, want Dec 24 02:30 Colombo", local)
	}
	again := insightsSchedule{}.Next(next)
	if again.Sub(next) != 24*time.Hour {
		t.Fatalf("after %v came %v, want a day later", next, again)
	}
}

// End to end against a real database: searches and events go in, the
// nightly task runs, and the vendor sees its area's top search, the
// category comparison and its share.
func TestVendorInsightsRollupDB(t *testing.T) {
	store := connectTestStore(t)
	ctx := context.Background()
	srv := New(store, auth.NewTokens("test-secret-"+t.Name()), config.Config{})
	sfx := newID("ins")
	region := "insreg-" + sfx
	if _, err := store.Pool.Exec(ctx, `
		INSERT INTO vendor_categories (id, label, segment, icon) VALUES ('cafe', 'Café', 'hospitality', 'Coffee')
		ON CONFLICT (id) DO NOTHING`); err != nil {
		t.Fatal(err)
	}
	var ids []string
	for i := 0; i < 5; i++ {
		id := fmt.Sprintf("%s-v%d", sfx, i)
		ids = append(ids, id)
		if _, err := store.Pool.Exec(ctx,
			`INSERT INTO vendors (id, name, category, region_id, status) VALUES ($1, 'Cafe', 'cafe', $2, 'approved')`, id, region); err != nil {
			t.Fatal(err)
		}
	}
	place := sfx + "-place"
	if _, err := store.Pool.Exec(ctx, `INSERT INTO places (id, name, vendor_id) VALUES ($1, 'Cafe', $2)`, place, ids[0]); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		c := context.Background()
		_, _ = store.Pool.Exec(c, `DELETE FROM search_log WHERE region_id = $1`, region)
		_, _ = store.Pool.Exec(c, `DELETE FROM places WHERE id = $1`, place)
		_, _ = store.Pool.Exec(c, `DELETE FROM vendors WHERE id = ANY($1)`, ids)
	})
	now := time.Now()
	for i := 0; i < 6; i++ {
		if err := store.LogSearch(ctx, postgres.SearchLogEntry{Query: "flat white", RegionID: region, PlaceIDs: []string{place}, At: now}); err != nil {
			t.Fatal(err)
		}
	}
	for i := 0; i < 4; i++ { // below the threshold
		if err := store.LogSearch(ctx, postgres.SearchLogEntry{Query: "rare query", RegionID: region, At: now}); err != nil {
			t.Fatal(err)
		}
	}
	// 3 views for the first cafe and 1 for the second, all at the same time.
	for _, v := range []string{ids[0], ids[0], ids[0], ids[1]} {
		if _, err := store.Pool.Exec(ctx,
			`INSERT INTO place_events (place_id, vendor_id, kind, created_at) VALUES ($1, $2, 'profile_view', $3)`, place, v, now); err != nil {
			t.Fatal(err)
		}
	}
	if err := srv.runVendorInsights(ctx); err != nil {
		t.Fatal(err)
	}
	v, err := store.VendorByID(ctx, ids[0])
	if err != nil {
		t.Fatal(err)
	}
	tr, err := srv.vendorSearchTrends(ctx, v)
	if err != nil {
		t.Fatal(err)
	}
	if tr.Searches.Scope != "area_category" || len(tr.Searches.Terms) != 1 || tr.Searches.Terms[0].Term != "flat white" || tr.Searches.Terms[0].Searches != 6 {
		t.Errorf("searches = %+v", tr.Searches)
	}
	if tr.Comparison != "area" || tr.Businesses != 5 {
		t.Errorf("comparison = %s with %d businesses", tr.Comparison, tr.Businesses)
	}
	block := domain.TimeBlockAt(now)
	if tr.BusiestBlock != block {
		t.Errorf("busiest = %s, want %s", tr.BusiestBlock, block)
	}
	for _, b := range tr.Blocks {
		if b.ID == block && (b.SharePct == nil || *b.SharePct != 75) {
			t.Errorf("share in %s = %v, want 75", block, b.SharePct)
		}
	}
}
