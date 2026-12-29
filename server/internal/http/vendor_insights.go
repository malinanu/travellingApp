package httpapi

// Competitive insights for vendors (product scope 13.2): what people search
// for near a business and which time slots are busy for its category, shown
// in "What people look for" on the vendor Reports page and in the weekly
// report email.
//
// Privacy: searches are logged without a user (search_log); the nightly
// vendor_insights task turns the last 30 days into rollup tables, keeps only
// queries searched at least minSearchesShown times, and only writes a
// category comparison for groups of at least postgres.MinBenchmarkCohort
// approved businesses. Requests only read those rollups.

import (
	"context"
	"fmt"
	"log"
	"math"
	"net/http"
	"sort"
	"strings"
	"time"
	"unicode"

	"github.com/spotto/server/internal/domain"
	"github.com/spotto/server/internal/geo"
	"github.com/spotto/server/internal/seed"
	"github.com/spotto/server/internal/store/postgres"
)

const (
	// insightWindow is how far back the rollups look.
	insightWindow = 30 * 24 * time.Hour
	// minSearchesShown is the fewest searches a query needs before any
	// vendor sees it, so one person's search never shows up.
	minSearchesShown = 5
	// insightTopTerms is how many searches each scope keeps.
	insightTopTerms = 10
	// searchLogRetention is how long raw searches are kept.
	searchLogRetention = 60 * 24 * time.Hour
	// insightsRunHour and insightsRunMinute: the rollup runs nightly at
	// 02:30 Sri Lanka time, when traffic is lowest.
	insightsRunHour   = 2
	insightsRunMinute = 30
)

// ---- logging searches ----

// normaliseSearchQuery turns what someone typed into the text stored in the
// search log: lower case, letters and digits only, filler words dropped,
// anything that looks like a phone number, code or address dropped (a word
// with 4 or more digits, or one longer than 24 characters), repeats removed,
// at most 6 words. Empty when nothing worth counting is left.
func normaliseSearchQuery(raw string) string {
	words := strings.FieldsFunc(strings.ToLower(raw), func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r)
	})
	seen := map[string]bool{}
	out := make([]string, 0, 6)
	for _, w := range words {
		if len(out) == 6 {
			break
		}
		if searchStopWords[w] || len([]rune(w)) < 2 || len([]rune(w)) > 24 || seen[w] {
			continue
		}
		digits := 0
		for _, r := range w {
			if unicode.IsDigit(r) {
				digits++
			}
		}
		if digits >= 4 {
			continue
		}
		seen[w] = true
		out = append(out, w)
	}
	return strings.Join(out, " ")
}

// searchRegionID is the seeded region nearest to where a search was made,
// or "" when the app sent no location.
func searchRegionID(lat, lng *float64) string {
	if lat == nil || lng == nil {
		return ""
	}
	return geo.NearestRegion(*lat, *lng).ID
}

// logSearch stores one search for the insights rollup. Failures are only
// logged: the search itself has already worked.
func (s *Server) logSearch(ctx context.Context, raw string, lat, lng *float64, placeIDs []string) {
	if s.Store == nil || s.Store.Pool == nil {
		return
	}
	q := normaliseSearchQuery(raw)
	if q == "" {
		return
	}
	lctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
	defer cancel()
	if err := s.Store.LogSearch(lctx, postgres.SearchLogEntry{
		Query: q, RegionID: searchRegionID(lat, lng), PlaceIDs: placeIDs, At: time.Now(),
	}); err != nil {
		log.Printf("search log: save search failed (region=%s places=%d): %v", searchRegionID(lat, lng), len(placeIDs), err)
	}
}

// ---- nightly rollup ----

// insightsSchedule fires every night at 02:30 Sri Lanka time.
type insightsSchedule struct{}

func (insightsSchedule) Next(t time.Time) time.Time { return nextInsightsRun(t) }

func nextInsightsRun(now time.Time) time.Time {
	day := startOfLocalDay(now)
	next := day.Add(insightsRunHour*time.Hour + insightsRunMinute*time.Minute)
	if !next.After(now) {
		next = startOfLocalDay(day.Add(36 * time.Hour)).Add(insightsRunHour*time.Hour + insightsRunMinute*time.Minute)
	}
	return next
}

// runVendorInsights rebuilds the rollup tables from the last 30 days and
// deletes raw searches past their retention.
func (s *Server) runVendorInsights(ctx context.Context) error {
	now := time.Now()
	since := now.Add(-insightWindow)
	counts, err := s.Store.SearchCountsSince(ctx, since)
	if err != nil {
		return fmt.Errorf("search counts: %w", err)
	}
	vendors, err := s.Store.Vendors(ctx, "approved")
	if err != nil {
		return fmt.Errorf("approved vendors: %w", err)
	}
	slotCounts, err := s.Store.VendorSlotCountsSince(ctx, since)
	if err != nil {
		return fmt.Errorf("slot counts: %w", err)
	}
	terms := rollupSearchTerms(counts, minSearchesShown, insightTopTerms)
	slots := rollupSlots(vendors, slotCounts, postgres.MinBenchmarkCohort)
	if err := s.Store.ReplaceInsightRollups(ctx, terms, slots, now); err != nil {
		return fmt.Errorf("replace rollups: %w", err)
	}
	n, err := s.Store.PruneSearchLog(ctx, now.Add(-searchLogRetention))
	if err != nil {
		return fmt.Errorf("prune search log: %w", err)
	}
	log.Printf("vendor insights: %d search terms, %d slot rows, %d old searches deleted", len(terms), len(slots), n)
	return nil
}

// rollupSearchTerms adds the grouped search log up into four scopes (area
// and category, area, Sri Lanka and category, Sri Lanka; "" stands for
// "all") and keeps each scope's topN queries that were searched at least
// minCount times.
func rollupSearchTerms(counts []postgres.SearchCount, minCount, topN int) []postgres.InsightTerm {
	type key struct{ region, cat, q string }
	sums := map[key]int{}
	for _, c := range counts {
		if c.Query == "" || c.N <= 0 {
			continue
		}
		sums[key{"", "", c.Query}] += c.N
		if c.Category != "" {
			sums[key{"", c.Category, c.Query}] += c.N
		}
		if c.RegionID != "" {
			sums[key{c.RegionID, "", c.Query}] += c.N
			if c.Category != "" {
				sums[key{c.RegionID, c.Category, c.Query}] += c.N
			}
		}
	}
	type scope struct{ region, cat string }
	byScope := map[scope][]postgres.InsightTerm{}
	for k, n := range sums {
		if n < minCount {
			continue
		}
		sc := scope{k.region, k.cat}
		byScope[sc] = append(byScope[sc], postgres.InsightTerm{RegionID: k.region, Category: k.cat, Term: k.q, Searches: n})
	}
	scopes := make([]scope, 0, len(byScope))
	for sc := range byScope {
		scopes = append(scopes, sc)
	}
	sort.Slice(scopes, func(i, j int) bool {
		if scopes[i].region != scopes[j].region {
			return scopes[i].region < scopes[j].region
		}
		return scopes[i].cat < scopes[j].cat
	})
	var out []postgres.InsightTerm
	for _, sc := range scopes {
		list := byScope[sc]
		sort.Slice(list, func(i, j int) bool {
			if list[i].Searches != list[j].Searches {
				return list[i].Searches > list[j].Searches
			}
			return list[i].Term < list[j].Term
		})
		if len(list) > topN {
			list = list[:topN]
		}
		for i := range list {
			list[i].Rank = i + 1
		}
		out = append(out, list...)
	}
	return out
}

// dowBuckets are the day-of-week bucket ids, indexed by time.Weekday.
var dowBuckets = [7]string{"sun", "mon", "tue", "wed", "thu", "fri", "sat"}

// dowOrder is the order days are shown in, Monday first.
var dowOrder = []struct{ ID, Label string }{
	{"mon", "Mon"}, {"tue", "Tue"}, {"wed", "Wed"}, {"thu", "Thu"}, {"fri", "Fri"}, {"sat", "Sat"}, {"sun", "Sun"},
}

// vendorAreaID is the region a vendor is compared within: the region it was
// given, else the seeded region nearest its map pin, else "" (no area).
func vendorAreaID(v domain.Vendor) string {
	if v.RegionID != nil && *v.RegionID != "" {
		return *v.RegionID
	}
	if v.Lat == 0 && v.Lng == 0 {
		return ""
	}
	return geo.NearestRegion(v.Lat, v.Lng).ID
}

// rollupSlots turns per-vendor half-hour counts into rollup rows: one set per
// vendor with activity, one per area and category, and one per category for
// all of Sri Lanka. Area and country rows are only written for groups of at
// least minCohort approved businesses, with every bucket present.
func rollupSlots(vendors []domain.Vendor, counts []postgres.VendorSlotCount, minCohort int) []postgres.InsightSlot {
	type meta struct{ area, cat string }
	vm := make(map[string]meta, len(vendors))
	type group struct{ scope, id, cat string }
	members := map[group]int{}
	for _, v := range vendors {
		m := meta{vendorAreaID(v), v.Category}
		vm[v.ID] = m
		if m.cat == "" {
			continue
		}
		members[group{postgres.InsightScopeCountry, "", m.cat}]++
		if m.area != "" {
			members[group{postgres.InsightScopeArea, m.area, m.cat}]++
		}
	}
	type key struct {
		g           group
		dim, bucket string
	}
	sums := map[key]*postgres.InsightSlot{}
	add := func(g group, dim, bucket, kind string, n int) {
		k := key{g, dim, bucket}
		r := sums[k]
		if r == nil {
			r = &postgres.InsightSlot{Scope: g.scope, ScopeID: g.id, Category: g.cat, Dim: dim, Bucket: bucket}
			sums[k] = r
		}
		switch kind {
		case postgres.SlotKindImpression:
			r.Impressions += n
		case postgres.SlotKindProfileView:
			r.ProfileViews += n
		case postgres.SlotKindDirections:
			r.Directions += n
		}
	}
	vendorsSeen := map[group]bool{}
	for _, c := range counts {
		m, ok := vm[c.VendorID]
		if !ok || c.Weekday < 0 || c.Weekday > 6 || c.HalfHour < 0 || c.HalfHour > 47 {
			continue
		}
		block := domain.TimeBlockForMinute(c.HalfHour * 30)
		dow := dowBuckets[c.Weekday]
		// Vendor rows carry no category, so a category change takes effect
		// for the vendor's own numbers straight away.
		groups := []group{{postgres.InsightScopeVendor, c.VendorID, ""}}
		vendorsSeen[groups[0]] = true
		if m.cat != "" {
			groups = append(groups, group{postgres.InsightScopeCountry, "", m.cat})
			if m.area != "" {
				groups = append(groups, group{postgres.InsightScopeArea, m.area, m.cat})
			}
		}
		for _, g := range groups {
			add(g, postgres.InsightDimBlock, block, c.Kind, c.N)
			add(g, postgres.InsightDimDow, dow, c.Kind, c.N)
		}
	}
	// Every bucket for every group that is written, zeros included, so the
	// page can tell "quiet" from "no data".
	var groups []group
	for g := range vendorsSeen {
		groups = append(groups, g)
	}
	for g, n := range members {
		if n >= minCohort {
			groups = append(groups, g)
		}
	}
	sort.Slice(groups, func(i, j int) bool {
		a, b := groups[i], groups[j]
		if a.scope != b.scope {
			return a.scope < b.scope
		}
		if a.id != b.id {
			return a.id < b.id
		}
		return a.cat < b.cat
	})
	var out []postgres.InsightSlot
	emit := func(g group, dim, bucket string) {
		r := postgres.InsightSlot{Scope: g.scope, ScopeID: g.id, Category: g.cat, Dim: dim, Bucket: bucket}
		if s := sums[key{g, dim, bucket}]; s != nil {
			r = *s
		}
		if g.scope != postgres.InsightScopeVendor {
			r.Businesses = members[g]
		} else {
			r.Businesses = 1
		}
		out = append(out, r)
	}
	for _, g := range groups {
		for _, b := range domain.TimeBlocks {
			emit(g, postgres.InsightDimBlock, b.ID)
		}
		for _, d := range dowOrder {
			emit(g, postgres.InsightDimDow, d.ID)
		}
	}
	return out
}

// ---- reading for a vendor ----

type slotStat struct {
	Impressions  int `json:"impressions"`
	ProfileViews int `json:"profileViews"`
	Directions   int `json:"directions"`
}

func (s slotStat) total() int { return s.Impressions + s.ProfileViews + s.Directions }

type trendSlot struct {
	ID       string    `json:"id"`
	Label    string    `json:"label"`
	Hours    string    `json:"hours,omitempty"`
	You      slotStat  `json:"you"`
	Category *slotStat `json:"category"`
	// SharePct is the vendor's share of the category's activity in this
	// slot, in percent; null without a comparison or with no activity.
	SharePct *int `json:"sharePct"`
}

type searchTrendTerms struct {
	// Scope is which searches these are: area_category, area,
	// country_category, country, or none.
	Scope    string                 `json:"scope"`
	AreaName string                 `json:"areaName"`
	Terms    []postgres.InsightTerm `json:"terms"`
}

// searchTrends is the "What people look for" section.
type searchTrends struct {
	WindowDays  int              `json:"windowDays"`
	MinSearches int              `json:"minSearches"`
	MinCohort   int              `json:"minBusinesses"`
	Searches    searchTrendTerms `json:"searches"`
	// Comparison is who the slots are compared with: area (same category
	// in the vendor's area), country (same category in Sri Lanka) or none.
	Comparison    string      `json:"comparison"`
	AreaName      string      `json:"areaName"`
	CategoryLabel string      `json:"categoryLabel"`
	Businesses    int         `json:"businesses"`
	Blocks        []trendSlot `json:"blocks"`
	Days          []trendSlot `json:"days"`
	// BusiestBlock is the time block with the most activity for the
	// category (or for the vendor, with no comparison); "" when none.
	BusiestBlock string     `json:"busiestBlock"`
	ComputedAt   *time.Time `json:"computedAt"`
}

func regionName(id string) string {
	for _, r := range seed.Regions {
		if r.ID == id {
			return r.Name
		}
	}
	return id
}

// sharePct is you/total in whole percent, or nil when total is 0.
func sharePct(you, total int) *int {
	if total <= 0 {
		return nil
	}
	p := int(math.Round(float64(you) / float64(total) * 100))
	if p > 100 {
		p = 100
	}
	return &p
}

// buildTrendSlots lays the vendor's and the comparison's rollup rows out in
// display order.
func buildTrendSlots(you, cat []postgres.InsightSlot) (blocks, days []trendSlot, busiest string) {
	idx := func(rows []postgres.InsightSlot) map[string]slotStat {
		m := map[string]slotStat{}
		for _, r := range rows {
			m[r.Dim+":"+r.Bucket] = slotStat{r.Impressions, r.ProfileViews, r.Directions}
		}
		return m
	}
	ym, cm := idx(you), idx(cat)
	hasCat := len(cat) > 0
	mk := func(dim, id, label, hours string) trendSlot {
		t := trendSlot{ID: id, Label: label, Hours: hours, You: ym[dim+":"+id]}
		if hasCat {
			c := cm[dim+":"+id]
			t.Category = &c
			t.SharePct = sharePct(t.You.total(), c.total())
		}
		return t
	}
	best := 0
	for _, b := range domain.TimeBlocks {
		t := mk(postgres.InsightDimBlock, b.ID, b.Label, b.Hours)
		n := t.You.total()
		if t.Category != nil {
			n = t.Category.total()
		}
		if n > best {
			best, busiest = n, b.ID
		}
		blocks = append(blocks, t)
	}
	for _, d := range dowOrder {
		days = append(days, mk(postgres.InsightDimDow, d.ID, d.Label, ""))
	}
	return blocks, days, busiest
}

// vendorSearchTrends reads the rollups for one vendor.
func (s *Server) vendorSearchTrends(ctx context.Context, v domain.Vendor) (searchTrends, error) {
	area := vendorAreaID(v)
	out := searchTrends{
		WindowDays: int(insightWindow / (24 * time.Hour)), MinSearches: minSearchesShown,
		MinCohort: postgres.MinBenchmarkCohort, CategoryLabel: categoryLabel(v.Category),
		Searches: searchTrendTerms{Scope: "none", Terms: []postgres.InsightTerm{}}, Comparison: "none",
	}
	if area != "" {
		out.AreaName = regionName(area)
	}

	type termScope struct{ name, region, cat string }
	var scopes []termScope
	if area != "" {
		if v.Category != "" {
			scopes = append(scopes, termScope{"area_category", area, v.Category})
		}
		scopes = append(scopes, termScope{"area", area, ""})
	}
	if v.Category != "" {
		scopes = append(scopes, termScope{"country_category", "", v.Category})
	}
	scopes = append(scopes, termScope{"country", "", ""})
	for _, sc := range scopes {
		terms, err := s.Store.InsightTerms(ctx, sc.region, sc.cat)
		if err != nil {
			return out, fmt.Errorf("load %s search terms for vendor %s: %w", sc.name, v.ID, err)
		}
		if len(terms) > 0 {
			out.Searches = searchTrendTerms{Scope: sc.name, Terms: terms}
			if sc.region != "" {
				out.Searches.AreaName = regionName(sc.region)
			}
			break
		}
	}

	you, at, err := s.Store.InsightSlots(ctx, postgres.InsightScopeVendor, v.ID, "")
	if err != nil {
		return out, fmt.Errorf("load busy times for vendor %s: %w", v.ID, err)
	}
	var cat []postgres.InsightSlot
	if v.Category != "" {
		if area != "" {
			if cat, at, err = s.Store.InsightSlots(ctx, postgres.InsightScopeArea, area, v.Category); err != nil {
				return out, fmt.Errorf("load area busy times for vendor %s: %w", v.ID, err)
			}
			if len(cat) > 0 {
				out.Comparison = "area"
			}
		}
		if len(cat) == 0 {
			if cat, at, err = s.Store.InsightSlots(ctx, postgres.InsightScopeCountry, "", v.Category); err != nil {
				return out, fmt.Errorf("load country busy times for vendor %s: %w", v.ID, err)
			}
			if len(cat) > 0 {
				out.Comparison = "country"
			}
		}
		if len(cat) > 0 {
			out.Businesses = cat[0].Businesses
		}
	}
	if !at.IsZero() {
		out.ComputedAt = &at
	}
	out.Blocks, out.Days, out.BusiestBlock = buildTrendSlots(you, cat)
	return out, nil
}

// handleVendorSearchTrends: GET /vendor/insights/search-trends.
func (s *Server) handleVendorSearchTrends(w http.ResponseWriter, r *http.Request) {
	v, ok := s.requireVendor(w, r)
	if !ok {
		return
	}
	if !s.resolveVendorEntitlements(r.Context(), v).AtLeast(AnalyticsFull) {
		writeErr(w, http.StatusPaymentRequired, "Search trends come with plans that include Advanced Analytics. See the Subscription page.")
		return
	}
	t, err := s.vendorSearchTrends(r.Context(), v)
	if err != nil {
		writeInternalErr(w, err, "vendor search trends")
		return
	}
	writeJSON(w, http.StatusOK, t)
}

// ---- weekly report email ----

// insightEmailLines are the report email's "what people look for" rows,
// empty when there's nothing safe to show yet.
func insightEmailLines(t *searchTrends) (topSearches, busiest string) {
	if t == nil {
		return "", ""
	}
	if n := len(t.Searches.Terms); n > 0 {
		if n > 3 {
			n = 3
		}
		parts := make([]string, n)
		for i, term := range t.Searches.Terms[:n] {
			parts[i] = fmt.Sprintf("%s (%d)", term.Term, term.Searches)
		}
		topSearches = strings.Join(parts, ", ")
	}
	if t.Comparison != "none" && t.BusiestBlock != "" {
		for _, b := range t.Blocks {
			if b.ID != t.BusiestBlock {
				continue
			}
			busiest = b.Label + ", " + b.Hours
			if b.SharePct != nil {
				busiest += fmt.Sprintf(" (your share: %d%%)", *b.SharePct)
			}
		}
	}
	return topSearches, busiest
}
