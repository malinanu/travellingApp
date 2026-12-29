package httpapi

import (
	"fmt"
	"github.com/spotto/server/internal/bgjobs"
	"log"
	"math"
	"net/http"
	"time"

	"github.com/spotto/server/internal/auth"
	"github.com/spotto/server/internal/brand"
	"github.com/spotto/server/internal/domain"
	"github.com/spotto/server/internal/store/postgres"
)

// maxEventsPerBatch caps one POST /analytics/events body. The app flushes at
// 50, so 100 leaves room for a backlog after being offline.
const maxEventsPerBatch = 100

// eventMaxAge drops events the app queued long ago (or with a broken clock),
// so a day's numbers stop moving once the day is over.
const eventMaxAge = 24 * time.Hour

// handleIngestPlaceEvents stores a batch of traveller interactions with
// places (pin/card impressions, drawer opens, directions and contact taps).
// Invalid events are skipped rather than failing the batch, so one bad
// entry from an older app build can't drop the rest.
func (s *Server) handleIngestPlaceEvents(w http.ResponseWriter, r *http.Request) {
	c := auth.FromContext(r.Context())
	if !s.analyticsLimit.allowInc(c.Subject) {
		writeTooManyRequests(w)
		return
	}
	var req struct {
		Events []struct {
			PlaceID string    `json:"placeId"`
			Kind    string    `json:"kind"`
			Source  string    `json:"source"`
			At      time.Time `json:"at"`
		} `json:"events"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	if len(req.Events) > maxEventsPerBatch {
		writeErr(w, http.StatusRequestEntityTooLarge, fmt.Sprintf("Send at most %d events per request.", maxEventsPerBatch))
		return
	}
	now := time.Now()
	events := make([]domain.PlaceEvent, 0, len(req.Events))
	for _, e := range req.Events {
		if e.PlaceID == "" || len(e.PlaceID) > 128 || !domain.PlaceEventKinds[e.Kind] || !domain.PlaceEventSources[e.Source] {
			continue
		}
		at := e.At
		if at.IsZero() {
			at = now
		}
		// A little future slack for clock drift; anything beyond is bogus.
		if at.After(now.Add(5*time.Minute)) || now.Sub(at) > eventMaxAge {
			continue
		}
		events = append(events, domain.PlaceEvent{
			PlaceID: e.PlaceID, Kind: e.Kind, Source: e.Source, UserID: c.Subject, At: at,
		})
	}
	n, err := s.Store.InsertPlaceEvents(r.Context(), events)
	if err != nil {
		storeErr(w, err)
		return
	}
	s.logEngineFromPlaceEvents(r.Context(), c.Subject, events) // engine_events.go
	writeJSON(w, http.StatusOK, map[string]int64{"accepted": n})
}

// colomboToday is today's date in Sri Lanka, where every vendor-facing day
// boundary is drawn.
func colomboToday(now time.Time) time.Time {
	t := now.In(domain.ColomboTZ)
	return time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, domain.ColomboTZ)
}

// pctDelta is the week-over-week change in percent, or nil when there is no
// previous value to compare with (a jump from 0 isn't a meaningful %).
func pctDelta(cur, prev int) *int {
	if prev == 0 {
		return nil
	}
	d := int(math.Round(float64(cur-prev) / float64(prev) * 100))
	return &d
}

type dashboardKPI struct {
	ID    string `json:"id"`
	Label string `json:"label"`
	Value int    `json:"value"`
	Icon  string `json:"icon"`
	Delta *int   `json:"delta"`
	Tone  string `json:"tone"`
	Hint  string `json:"hint"`
}

type weekPoint struct {
	Day         string `json:"day"`
	Views       int    `json:"views"`
	Redemptions int    `json:"redemptions"`
}

func weekPoints(days []domain.VendorDay) []weekPoint {
	out := make([]weekPoint, len(days))
	for i, d := range days {
		out[i] = weekPoint{Day: d.Day.Format("Mon"), Views: d.ProfileViews, Redemptions: d.Redemptions}
	}
	return out
}

// lastTwoWeeks loads the 14 Colombo days ending today and splits them into
// the previous and current 7.
func (s *Server) lastTwoWeeks(r *http.Request, vendorID string) (prev, cur []domain.VendorDay, err error) {
	today := colomboToday(time.Now())
	days, err := s.Store.VendorDailySeries(r.Context(), vendorID, today.AddDate(0, 0, -13), today)
	if err != nil {
		return nil, nil, err
	}
	if len(days) < 14 {
		return nil, days, nil
	}
	return days[:7], days[7:], nil
}

// handleVendorDashboard: KPI cards and the 7-day traffic chart, computed
// from real activity (place_events, claims, bookings). Each card compares
// the last 7 days with the 7 before.
func (s *Server) handleVendorDashboard(w http.ResponseWriter, r *http.Request) {
	v, ok := s.requireVendor(w, r)
	if !ok {
		return
	}
	ctx := r.Context()
	prevDays, curDays, err := s.lastTwoWeeks(r, v.ID)
	if err != nil {
		storeErr(w, err)
		return
	}
	cur, prev := domain.VendorPeriod(curDays), domain.VendorPeriod(prevDays)
	activeOffers, err := s.Store.ActiveOfferCount(ctx, v.ID)
	if err != nil {
		storeErr(w, err)
		return
	}
	kpis := []dashboardKPI{
		{ID: "offers", Label: "Active Offers", Value: activeOffers, Icon: "Tag", Tone: "teal",
			Hint: "live right now"},
		{ID: "redeem", Label: "Redemptions", Value: cur.Redemptions, Icon: "Ticket", Tone: "coral",
			Delta: pctDelta(cur.Redemptions, prev.Redemptions), Hint: "last 7 days"},
		{ID: "views", Label: "Profile Views", Value: cur.ProfileViews, Icon: "Eye", Tone: "sun",
			Delta: pctDelta(cur.ProfileViews, prev.ProfileViews), Hint: "last 7 days"},
		{ID: "impressions", Label: "Map Appearances", Value: cur.Impressions, Icon: "MapPin", Tone: "teal",
			Delta: pctDelta(cur.Impressions, prev.Impressions), Hint: "times people saw you"},
		{ID: "directions", Label: "Direction Taps", Value: cur.Directions, Icon: "Navigation", Tone: "coral",
			Delta: pctDelta(cur.Directions, prev.Directions), Hint: "last 7 days"},
	}
	dateStr := colomboToday(time.Now()).Format("2006-01-02")
	// Side tiles: a failure shows as zero rather than failing the dashboard.
	questClaims, err := s.Store.GetQuestClaimsCount(ctx, v.ID, dateStr)
	if err != nil {
		log.Printf("vendor dashboard vendor=%s: load quest claims: %v", v.ID, err)
	}
	questDone, err := s.Store.QuestCompletionsCount(ctx, v.ID, dateStr)
	if err != nil {
		log.Printf("vendor dashboard vendor=%s: load quest completions: %v", v.ID, err)
	}
	subRatings, err := s.Store.VendorSubRatings(ctx, v.ID, v.Category)
	if err != nil {
		log.Printf("vendor dashboard vendor=%s: load sub-ratings: %v", v.ID, err)
	}
	ent := s.resolveVendorEntitlements(ctx, v)
	week := weekPoints(curDays)
	kpis, week = dashboardForLevel(ent.Analytics, kpis, week)
	writeJSON(w, http.StatusOK, map[string]any{
		"kpis":                  kpis,
		"week":                  week,
		"analytics":             ent.Analytics,
		"hasActivity":           cur.Impressions+cur.ProfileViews+cur.Claims+cur.Redemptions+cur.Bookings > 0,
		"questClaimsToday":      questClaims,
		"questCompletionsToday": questDone,
		"subRatings":            subRatings,
	})
}

// dashboardForLevel trims the dashboard to what the plan's analytics level
// shows. A plan without analytics keeps the Active Offers card (its own
// offers, not traffic) and no traffic chart.
func dashboardForLevel(level string, kpis []dashboardKPI, week []weekPoint) ([]dashboardKPI, []weekPoint) {
	if level != AnalyticsNone {
		return kpis, week
	}
	kept := []dashboardKPI{}
	for _, k := range kpis {
		if k.ID == "offers" {
			kept = append(kept, k)
		}
	}
	return kept, []weekPoint{}
}

// reportWeeks is how far back the reports trend chart goes.
const reportWeeks = 6

// handleVendorReports: the 7-day traffic chart, busiest hours over 30 days,
// a 6-week trend against the category median, and totals for the CSV.
func (s *Server) handleVendorReports(w http.ResponseWriter, r *http.Request) {
	v, ok := s.requireVendor(w, r)
	if !ok {
		return
	}
	ctx := r.Context()
	ent := s.resolveVendorEntitlements(ctx, v)
	if ent.Analytics == AnalyticsNone {
		// 200 with an empty report, so the page can show what the plan
		// would add instead of an error.
		writeJSON(w, http.StatusOK, lockedReports())
		return
	}
	prevDays, curDays, err := s.lastTwoWeeks(r, v.ID)
	if err != nil {
		storeErr(w, err)
		return
	}
	cur, prev := domain.VendorPeriod(curDays), domain.VendorPeriod(prevDays)
	if ent.Analytics == AnalyticsBasic {
		writeJSON(w, http.StatusOK, map[string]any{
			"analytics":          AnalyticsBasic,
			"week":               weekPoints(curDays),
			"popular":            []map[string]int{},
			"trend":              []map[string]any{},
			"benchmarkAvailable": false,
			"totals":             periodTotals(cur),
			"previousTotals":     periodTotals(prev),
		})
		return
	}
	now := time.Now()
	hourly, err := s.Store.VendorHourly(ctx, v.ID, now.AddDate(0, 0, -30))
	if err != nil {
		storeErr(w, err)
		return
	}
	popular := make([]map[string]int, 0, 24)
	for h, n := range hourly {
		popular = append(popular, map[string]int{"h": h, "v": n})
	}
	// Weeks end at the start of tomorrow so today counts in the latest one.
	weekEnd := colomboToday(now).AddDate(0, 0, 1)
	you, cat, err := s.Store.WeeklyProfileViews(ctx, v.ID, v.Category, reportWeeks, weekEnd)
	if err != nil {
		storeErr(w, err)
		return
	}
	trend := make([]map[string]any, reportWeeks)
	for i := range you {
		var c any // null when the category is too small to benchmark
		if cat != nil {
			c = math.Round(cat[i]*10) / 10
		}
		trend[i] = map[string]any{"wk": fmt.Sprintf("W%d", i+1), "you": you[i], "cat": c}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"analytics":          AnalyticsFull,
		"week":               weekPoints(curDays),
		"popular":            popular,
		"trend":              trend,
		"benchmarkAvailable": cat != nil,
		"totals":             periodTotals(cur),
		"previousTotals":     periodTotals(prev),
	})
}

// lockedReports is the reports response for a plan without analytics.
func lockedReports() map[string]any {
	return map[string]any{
		"analytics":          AnalyticsNone,
		"locked":             true,
		"week":               []weekPoint{},
		"popular":            []map[string]int{},
		"trend":              []map[string]any{},
		"benchmarkAvailable": false,
		"totals":             periodTotals(domain.VendorDay{}),
		"previousTotals":     periodTotals(domain.VendorDay{}),
	}
}

// handleVendorPerformance is the business performance report for the
// vendor's own spot (unique visitors, people nearby, nearby comparison),
// the same report staff see in the admin. Plans with full analytics only.
func (s *Server) handleVendorPerformance(w http.ResponseWriter, r *http.Request) {
	v, ok := s.requireVendor(w, r)
	if !ok {
		return
	}
	ctx := r.Context()
	if !s.resolveVendorEntitlements(ctx, v).AtLeast(AnalyticsFull) {
		writeErr(w, http.StatusPaymentRequired, "The business performance report comes with plans that include Advanced Analytics. See the Subscription page.")
		return
	}
	days, ok := parsePerformanceDays(w, r)
	if !ok {
		return
	}
	place, err := s.Store.PlaceByVendorID(ctx, v.ID)
	if err != nil {
		storeErr(w, err)
		return
	}
	report, err := s.placePerformanceReport(ctx, place.ID, v.Lat, v.Lng, v.Category, days)
	if err != nil {
		storeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, report)
}

func periodTotals(p domain.VendorDay) map[string]int {
	return map[string]int{
		"impressions": p.Impressions, "profileViews": p.ProfileViews, "directions": p.Directions,
		"calls": p.Calls, "websites": p.Websites, "socials": p.Socials, "offerViews": p.OfferViews,
		"claims": p.Claims, "redemptions": p.Redemptions, "bookings": p.Bookings, "checkins": p.Checkins,
	}
}

// Flash-sale defaults, used when FLASH_SALE_RADIUS_KM /
// FLASH_SALE_COOLDOWN_MINUTES are unset (see config.Config).
const (
	defaultFlashRadiusKm = 2.0
	defaultFlashCooldown = 3 * time.Hour
)

// flashRadiusKm is how far a flash sale reaches.
func (s *Server) flashRadiusKm() float64 {
	if s.FlashSaleRadiusKm > 0 {
		return s.FlashSaleRadiusKm
	}
	return defaultFlashRadiusKm
}

// flashCooldown is the minimum gap between one vendor's flash sales.
func (s *Server) flashCooldown() time.Duration {
	if s.FlashSaleCooldown > 0 {
		return s.FlashSaleCooldown
	}
	return defaultFlashCooldown
}

// cooldownText describes a cooldown for error messages: "3 hours",
// "1 hour", "90 minutes".
func cooldownText(d time.Duration) string {
	m := int(d.Minutes())
	switch {
	case m == 60:
		return "1 hour"
	case m > 0 && m%60 == 0:
		return fmt.Sprintf("%d hours", m/60)
	case m == 1:
		return "1 minute"
	default:
		return fmt.Sprintf("%d minutes", m)
	}
}

// handleVendorGrowth: live flash-sale reach from today's traveller presence,
// and the loyalty card's real holders (null until the vendor sets a card
// up, loyalty.go).
func (s *Server) handleVendorGrowth(w http.ResponseWriter, r *http.Request) {
	v, ok := s.requireVendor(w, r)
	if !ok {
		return
	}
	ctx := r.Context()
	var reach domain.FlashReach
	// 0,0 is the zero value for a vendor that never set a map pin.
	locationMissing := v.Lat == 0 && v.Lng == 0
	if !locationMissing {
		var err error
		reach, err = s.Store.FlashReach(ctx, v.Lat, v.Lng, s.flashRadiusKm(), colomboToday(time.Now()))
		if err != nil {
			storeErr(w, err)
			return
		}
	}
	lastAt, lastPct, err := s.Store.LastFlashSale(ctx, v.ID)
	if err != nil {
		storeErr(w, err)
		return
	}
	ent := s.resolveVendorEntitlements(ctx, v)
	sentThisMonth, err := s.Store.FlashSalesSince(ctx, v.ID, colomboMonthStart(time.Now()))
	if err != nil {
		storeErr(w, err)
		return
	}
	var lastSentMins *int // null = never sent
	if !lastAt.IsZero() {
		m := int(time.Since(lastAt).Minutes())
		lastSentMins = &m
	}
	stampCard, err := s.loyaltyStampCard(ctx, v.ID)
	if err != nil {
		storeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"flash": map[string]any{
			"radiusKm":        s.flashRadiusKm(),
			"inRange":         reach.InRange,
			"nomads":          reach.Nomads,
			"surfers":         reach.Surfers,
			"reachable":       reach.Reachable,
			"lastSentMins":    lastSentMins,
			"discountPct":     lastPct,
			"cooldownMins":    int(s.flashCooldown().Minutes()),
			"locationMissing": locationMissing,
			// The plan's monthly allowance (-1 = unlimited) and this
			// month's sends, Sri Lanka time.
			"monthlyLimit":  ent.FlashSalesPerMonth,
			"sentThisMonth": sentThisMonth,
		},
		"stampCard": stampCard,
	})
}

// handleVendorFlashSale records a flash-sale send, at most one per
// s.flashCooldown() per vendor (checked atomically in the insert, not just by
// the disabled button).
func (s *Server) handleVendorFlashSale(w http.ResponseWriter, r *http.Request) {
	v, ok := s.requireApprovedVendor(w, r)
	if !ok {
		return
	}
	var req struct {
		DiscountPct int `json:"discountPct"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	pct := req.DiscountPct
	if pct == 0 {
		pct = 20
	}
	if pct < 1 || pct > 90 {
		writeErr(w, http.StatusBadRequest, "The discount must be between 1% and 90%.")
		return
	}
	if v.Lat == 0 && v.Lng == 0 {
		writeErr(w, http.StatusBadRequest, "Set your map pin on the Business Profile page first, so we know who is nearby.")
		return
	}
	ent := s.resolveVendorEntitlements(r.Context(), v)
	if ent.FlashSalesPerMonth == 0 {
		writeErr(w, http.StatusPaymentRequired, "Your plan doesn't include flash sales. Upgrade on the Subscription page to send them.")
		return
	}
	res, err := s.Store.RecordFlashSaleIfAllowed(r.Context(), v.ID, pct, s.flashCooldown(), ent.FlashSalesPerMonth, colomboMonthStart(time.Now()))
	if err != nil {
		storeErr(w, err)
		return
	}
	switch res {
	case postgres.FlashSaleCoolingDown:
		writeErr(w, http.StatusTooManyRequests, "A flash sale was already sent within the last "+cooldownText(s.flashCooldown())+". Please try again later.")
		return
	case postgres.FlashSaleMonthlyLimit:
		writeErr(w, http.StatusPaymentRequired, fmt.Sprintf(
			"You've sent all %d flash sales your plan includes this month. Upgrade for more, or send again from the 1st.", ent.FlashSalesPerMonth))
		return
	}
	// The send itself runs in the worker: one push.flash_sale job finds
	// the nearby travellers with flash sale pushes on and sends to all
	// their devices in FCM batches. The count here is for the vendor.
	day := colomboToday(time.Now())
	reach, err := s.Store.FlashReach(r.Context(), v.Lat, v.Lng, s.flashRadiusKm(), day)
	if err != nil {
		log.Printf("flash sale vendor=%s: count reach (shown as 0, the send still runs): %v", v.ID, err)
	}
	s.enqueue(r.Context(), bgjobs.FlashSalePush{
		VendorID: v.ID, Lat: v.Lat, Lng: v.Lng, RadiusKm: s.flashRadiusKm(), Day: day.Format("2006-01-02"),
		Title: fmt.Sprintf("%d%% off at %s", pct, v.Name),
		Body:  "Flash sale nearby for the next 2 hours. Open " + brand.Name + " to see it.",
		Data:  map[string]string{"type": "flash_sale", "vendorId": v.ID},
	}, nil)
	writeJSON(w, http.StatusOK, map[string]any{"sent": true, "recipients": reach.Reachable})
}
