package httpapi

// Deals 7/8: the monthly deals report.
//
// On the set day each month (the 2nd at 09:00 Sri Lanka time unless an
// admin changed it on the Email automations page), the hourly River task
// vendor_deal_reports emails each eligible vendor last month's deals:
// visits scanned by staff, next to coupons claimed and visits customers
// said they made (the three numbers of Deals 5/8, from the same query,
// never added together); the scanned visits by hour of day and day of the
// week; and new vs returning customers. Totals only, and any breakdown
// count under the minimum (default 3, admin-settable) shows as "fewer than
// 3" so a small number can't point at one customer.
//
// vendor_deal_report_sends (migration 207) and the email's idempotency key
// make it once per vendor per month. A month without a coupon gets no
// email. The vendor portal can fetch any month, as JSON or CSV, with GET
// /vendor/deal-report.
//
// Who gets it is decided by monthlyDealReportEligible alone.

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/spotto/server/internal/brand"
	"github.com/spotto/server/internal/domain"
	"github.com/spotto/server/internal/mail"
	"github.com/spotto/server/internal/store/postgres"
)

const (
	emailVendorMonthlyDealReport = "vendor.monthly_deal_report"
	timingMinCount               = "min_count"
	vendorDealReportTask         = "vendor_deal_reports"
	vendorDealReportInterval     = time.Hour
)

var _ = registerDealReportEmail()

func registerDealReportEmail() bool {
	k := emailKind{emailVendorMonthlyDealReport, postgres.EmailNotification, "vendor",
		"Monthly deals report: last month's scanned visits, claims and customer answers, busiest hours and days, new vs returning customers"}
	if _, ok := emailCatalogByKey[k.Key]; !ok {
		emailCatalog = append(emailCatalog, k)
		emailCatalogByKey[k.Key] = k
	}
	emailTimingDefs[emailVendorMonthlyDealReport] = []emailTimingDef{
		{Name: timingSendDay, Label: "Day of the month", Unit: timingDayOfMonth,
			Help:    "Reports for the month before go out on this day.",
			Default: 2, Min: 1, Max: 28},
		{Name: timingSendHour, Label: "Send from", Unit: timingHour,
			Help:    "Colombo time. Reports start going out at this hour.",
			Default: 9, Min: 0, Max: 23},
		{Name: timingMinCount, Label: "Smallest number shown", Unit: timingCount,
			Help:    "Hour, day and new-or-returning counts below this show as \"fewer than\" it, so a small number can't point at one customer.",
			Default: 3, Min: 2, Max: 50},
	}
	// Reports follow the owner's report emails switch.
	emailKindTopic[emailVendorMonthlyDealReport] = topicWeeklyReport
	emailTemplates = append(emailTemplates, dealReportTemplate())
	return true
}

// monthlyDealReportEligible is who gets the monthly deals report: a vendor
// with an active paid plan, or one in its free period for deals. Extend
// here (and only here) to change who gets it.
//
//   - Active paid plan: a subscription that is active, in its grace period
//     after a failed renewal, or cancelled but paid until its period end;
//     or a paid package set on the vendor by an admin (no subscription).
//   - Free period: Deals 6/8 tracks when it ends. Until that lands here,
//     a vendor that has put a deal out is in it (nothing ends it yet).
func (s *Server) monthlyDealReportEligible(ctx context.Context, v domain.Vendor, now time.Time) (bool, error) {
	sub, err := s.Store.VendorSubscription(ctx, v.ID)
	switch {
	case err == nil:
		if paidUntil(sub, now) {
			return true, nil
		}
	case !errors.Is(err, postgres.ErrNotFound):
		return false, err
	}
	if s.vendorOnPaidPackage(ctx, v) {
		return true, nil
	}
	return s.inDealsFreePeriod(ctx, v)
}

// paidUntil reports whether sub still pays for the vendor's plan at now.
func paidUntil(sub domain.VendorSubscription, now time.Time) bool {
	if sub.CurrentPeriodEnd == nil {
		return false
	}
	switch sub.Status {
	case domain.SubActive, domain.SubCancelled:
		return now.Before(*sub.CurrentPeriodEnd)
	case domain.SubPastDue:
		return now.Before(sub.CurrentPeriodEnd.Add(domain.BillingGracePeriod))
	}
	return false
}

// vendorOnPaidPackage is a vendor whose tier is a package with a price.
func (s *Server) vendorOnPaidPackage(ctx context.Context, v domain.Vendor) bool {
	cfg := domain.DefaultPackagesConfig()
	if loaded, err := s.Store.GetVendorPackages(ctx); err == nil && len(loaded.Packages) > 0 {
		cfg = loaded
	}
	tier := strings.ToLower(strings.TrimSpace(string(v.Tier)))
	for _, p := range cfg.Packages {
		if strings.EqualFold(p.Slug, tier) || strings.EqualFold(p.ID, tier) {
			return p.MonthlyPrice > 0 || p.YearlyPrice > 0 || p.SixMonthPrice > 0
		}
	}
	return false
}

// inDealsFreePeriod: see monthlyDealReportEligible.
func (s *Server) inDealsFreePeriod(ctx context.Context, v domain.Vendor) (bool, error) {
	return s.Store.HasPublishedDeal(ctx, v.ID)
}

// buildDealReport is vendorID's report for the month starting at month,
// suppressing breakdown counts under minCount.
func (s *Server) buildDealReport(ctx context.Context, vendorID string, month time.Time, minCount int) (domain.DealReport, error) {
	to := month.AddDate(0, 1, 0)
	rep := domain.DealReport{VendorID: vendorID, Month: month.Format("2006-01"), MinCount: minCount, Deals: []domain.DealMonthNumbers{}}
	rows, err := s.Store.DealMonthNumbers(ctx, postgres.DealNumbersFilter{VendorID: vendorID, From: month, To: to})
	if err != nil {
		return rep, err
	}
	for _, r := range rows {
		rep.Deals = append(rep.Deals, r)
		rep.Totals = rep.Totals.Add(r.DealNumbers)
	}
	b, err := s.Store.VendorDealReportBreakdown(ctx, vendorID, month, to)
	if err != nil {
		return rep, err
	}
	// The scanned-visits total is shown, so a single hidden bucket would
	// be worked out by subtraction; the two customer counts have no total.
	rep.Hours = domain.SuppressCounts(b.Hours[:], minCount, true)
	rep.Weekdays = domain.SuppressCounts(b.Weekdays[:], minCount, true)
	cust := domain.SuppressCounts([]int{b.NewCustomers, b.ReturningCustomers}, minCount, false)
	rep.NewCustomers, rep.ReturningCustomers = cust[0], cust[1]
	return rep, nil
}

func (s *Server) runVendorDealReports(ctx context.Context) error {
	_, err := s.RunVendorDealReports(ctx, time.Now())
	return err
}

// RunVendorDealReports sends every monthly deals report due at now and
// returns how many it queued.
func (s *Server) RunVendorDealReports(ctx context.Context, now time.Time) (int, error) {
	auto := s.emailAutomation(ctx)
	if !auto.enabled(emailVendorMonthlyDealReport) {
		return 0, nil
	}
	month, due := statementDue(now,
		auto.timing(emailVendorMonthlyDealReport, timingSendDay), auto.timing(emailVendorMonthlyDealReport, timingSendHour))
	if !due {
		return 0, nil
	}
	minCount := auto.timing(emailVendorMonthlyDealReport, timingMinCount)
	ids, err := s.Store.DealReportVendorIDs(ctx, month, month.AddDate(0, 1, 0))
	if err != nil {
		return 0, fmt.Errorf("deal reports: vendors: %w", err)
	}
	vendors, err := s.Store.VendorsByIDs(ctx, ids)
	if err != nil {
		return 0, fmt.Errorf("deal reports: vendors: %w", err)
	}
	sent := 0
	for _, id := range ids {
		if ctx.Err() != nil {
			return sent, ctx.Err()
		}
		if v, ok := vendors[id]; ok && s.sendVendorDealReport(ctx, v, month, now, minCount) {
			sent++
		}
	}
	if sent > 0 {
		log.Printf("deal reports: %d queued for %s", sent, month.Format("2006-01"))
	}
	return sent, nil
}

func (s *Server) sendVendorDealReport(ctx context.Context, v domain.Vendor, month, now time.Time, minCount int) bool {
	owner, err := s.Store.VendorOwner(ctx, v.ID)
	if errors.Is(err, postgres.ErrNotFound) {
		return false
	}
	if err != nil {
		log.Printf("deal reports: owner vendor=%s: %v", v.ID, err)
		return false
	}
	if owner.Email == "" || !owner.NotifyWeeklyReport {
		return false
	}
	ok, err := s.monthlyDealReportEligible(ctx, v, now)
	if err != nil {
		log.Printf("deal reports: eligibility vendor=%s: %v", v.ID, err)
		return false
	}
	if !ok {
		return false
	}
	claimed, err := s.Store.ClaimVendorDealReport(ctx, v.ID, month)
	if err != nil || !claimed {
		if err != nil {
			log.Printf("deal reports: claim vendor=%s: %v", v.ID, err)
		}
		return false
	}
	rep, err := s.buildDealReport(ctx, v.ID, month, minCount)
	if err == nil && !rep.HasActivity() {
		return false // nothing to say; the month is marked done
	}
	if err == nil {
		err = s.queueEmail(ctx, outEmail{Key: emailVendorMonthlyDealReport, To: owner.Email, ToUserID: owner.ID,
			Subject:        fmt.Sprintf("Your deals on %s in %s — %s", brand.Name, month.Format("January 2006"), v.Name),
			HTML:           renderEmail(dealReportMail(liveEmailCopy, v.Name, month, rep, s.VendorAppURL+"/reports")),
			IdempotencyKey: emailVendorMonthlyDealReport + ":" + v.ID + ":" + month.Format("2006-01")})
	}
	if err != nil {
		log.Printf("deal reports: vendor=%s: %v", v.ID, err)
		if rerr := s.Store.ReleaseVendorDealReport(ctx, v.ID, month); rerr != nil {
			log.Printf("deal reports: release vendor=%s: %v", v.ID, rerr)
		}
		return false
	}
	return true
}

// ---- the report's lines, shared by the email and the CSV ----

var weekdayNames = []string{"Monday", "Tuesday", "Wednesday", "Thursday", "Friday", "Saturday", "Sunday"}

// suppressedLabel is a count, or "fewer than N" when it was suppressed.
func suppressedLabel(v *int, min int) string {
	if v == nil {
		return fmt.Sprintf("fewer than %d", min)
	}
	return strconv.Itoa(*v)
}

func hourRange(h int) string {
	l := func(h int) string {
		h %= 24
		switch {
		case h == 0:
			return "12am"
		case h == 12:
			return "12pm"
		case h > 12:
			return fmt.Sprintf("%dpm", h-12)
		}
		return fmt.Sprintf("%dam", h)
	}
	return l(h) + "–" + l(h+1)
}

// busiest lists up to n shown (unsuppressed, non-zero) buckets, biggest
// first, as "label (count)".
func busiest(vals []*int, label func(int) string, n int) string {
	type b struct{ i, v int }
	var bs []b
	for i, v := range vals {
		if v != nil && *v > 0 {
			bs = append(bs, b{i, *v})
		}
	}
	for i := 1; i < len(bs); i++ { // small n: insertion sort, stable
		for j := i; j > 0 && bs[j].v > bs[j-1].v; j-- {
			bs[j], bs[j-1] = bs[j-1], bs[j]
		}
	}
	var parts []string
	for i := 0; i < len(bs) && i < n; i++ {
		parts = append(parts, fmt.Sprintf("%s (%d)", label(bs[i].i), bs[i].v))
	}
	if len(parts) == 0 {
		return "not enough visits to show"
	}
	return strings.Join(parts, ", ")
}

func dealReportLines(rep domain.DealReport) []mail.Detail {
	lines := []mail.Detail{
		{Label: "Visits scanned by staff", Value: strconv.Itoa(rep.Totals.StaffScanned)},
		{Label: "Coupons claimed", Value: strconv.Itoa(rep.Totals.Claimed)},
		{Label: "Customers who said they used a deal", Value: strconv.Itoa(rep.Totals.CustomerConfirmed)},
		{Label: "New customers", Value: suppressedLabel(rep.NewCustomers, rep.MinCount)},
		{Label: "Returning customers", Value: suppressedLabel(rep.ReturningCustomers, rep.MinCount)},
		{Label: "Busiest hours", Value: busiest(rep.Hours, hourRange, 3)},
		{Label: "Busiest days", Value: busiest(rep.Weekdays, func(i int) string { return weekdayNames[i] }, 3)},
	}
	for _, d := range rep.Deals {
		title := d.OfferTitle
		if title == "" {
			title = "Other codes"
		}
		lines = append(lines, mail.Detail{Label: title,
			Value: fmt.Sprintf("%d scanned · %d claimed · %d said used", d.StaffScanned, d.Claimed, d.CustomerConfirmed)})
	}
	return lines
}

func dealReportTemplate() *emailTemplateDef {
	return &emailTemplateDef{
		Key: emailVendorMonthlyDealReport,
		Vars: []copyVar{varBusiness,
			{"month", "The report's month", "December 2026"}},
		Slots: standard("Your deals on {brand} in {month} — {business}",
			"Visits, claims and your busiest times in {month}.",
			"Your deals in {month}",
			"Here is how your deals did at {business} in {month}. Visits are the coupons your staff scanned; claims and what customers told us are shown next to them, never added in.",
			"Open your reports",
			"Totals only. Small counts show as \"fewer than\" so they can't point at one customer.",
			"You're receiving this monthly report as the owner of a {brand} business. Turn it off under Account > Notifications > Weekly report."),
		Preview: one(func(src copySource) mail.Email {
			m := time.Date(2026, 12, 1, 0, 0, 0, 0, domain.ColomboTZ)
			return dealReportMail(src, sampleBusiness, m, sampleDealReport(), samplePortalURL+"/reports")
		}),
	}
}

func sampleDealReport() domain.DealReport {
	n := func(v int) *int { return &v }
	hours := make([]*int, 24)
	for i := range hours {
		hours[i] = n(0)
	}
	hours[12], hours[18], hours[19] = n(6), n(11), n(8)
	hours[9] = nil
	return domain.DealReport{Month: "2026-12", MinCount: 3,
		Totals: domain.DealNumbers{Claimed: 41, CustomerConfirmed: 22, StaffScanned: 27},
		Deals: []domain.DealMonthNumbers{{OfferTitle: "Free dessert with any main",
			DealNumbers: domain.DealNumbers{Claimed: 41, CustomerConfirmed: 22, StaffScanned: 27}}},
		Hours:        hours,
		Weekdays:     []*int{n(3), nil, n(0), n(4), n(7), n(8), n(4)},
		NewCustomers: n(19), ReturningCustomers: n(6),
	}
}

func dealReportMail(src copySource, business string, month time.Time, rep domain.DealReport, reportsURL string) mail.Email {
	c := copyOf(src, emailVendorMonthlyDealReport, copyVars{"business": business, "month": month.Format("January 2006")})
	return mail.Email{
		Preheader: c.T("preheader"),
		Title:     c.T("title"),
		Intro:     c.P("intro"),
		Details:   dealReportLines(rep),
		Button:    mail.Button{Label: c.T("button"), URL: reportsURL},
		Note:      c.T("note"),
		Footer:    c.T("footer"),
	}
}

// ---- the portal: GET /vendor/deal-report?month=2026-12[&format=csv] ----

func (s *Server) handleVendorDealReport(w http.ResponseWriter, r *http.Request) {
	v, ok := s.requireVendor(w, r)
	if !ok {
		return
	}
	now := time.Now()
	month := statementMonthStart(now).AddDate(0, -1, 0) // last month
	if m := r.URL.Query().Get("month"); m != "" {
		t, err := parseStatementMonth(m)
		if err != nil || t.After(now) {
			writeErr(w, http.StatusBadRequest, "month must be a past or current month like 2026-12")
			return
		}
		month = t
	}
	eligible, err := s.monthlyDealReportEligible(r.Context(), v, now)
	if err != nil {
		storeErr(w, err)
		return
	}
	if !eligible {
		writeErr(w, http.StatusPaymentRequired, "The monthly deals report comes with a paid plan or your free period for deals.")
		return
	}
	minCount := s.emailAutomation(r.Context()).timing(emailVendorMonthlyDealReport, timingMinCount)
	rep, err := s.buildDealReport(r.Context(), v.ID, month, minCount)
	if err != nil {
		storeErr(w, err)
		return
	}
	if r.URL.Query().Get("format") != "csv" {
		writeJSON(w, http.StatusOK, rep)
		return
	}
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="deals-report-%s.csv"`, rep.Month))
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write([]byte(dealReportCSV(rep)))
}

// dealReportCSV is the report as CSV: the numbers, per deal, then the
// hour and day buckets ("fewer than N" where suppressed).
func dealReportCSV(rep domain.DealReport) string {
	var b strings.Builder
	q := func(s string) string { return `"` + strings.ReplaceAll(s, `"`, `""`) + `"` }
	fmt.Fprintf(&b, "Month,%s\n", rep.Month)
	fmt.Fprintf(&b, "Visits scanned by staff,%d\nCoupons claimed,%d\nCustomers who said they used a deal,%d\n",
		rep.Totals.StaffScanned, rep.Totals.Claimed, rep.Totals.CustomerConfirmed)
	fmt.Fprintf(&b, "New customers,%s\nReturning customers,%s\n",
		suppressedLabel(rep.NewCustomers, rep.MinCount), suppressedLabel(rep.ReturningCustomers, rep.MinCount))
	b.WriteString("\nDeal,Scanned by staff,Claimed,Customer says used\n")
	for _, d := range rep.Deals {
		fmt.Fprintf(&b, "%s,%d,%d,%d\n", q(csvSafe(d.OfferTitle)), d.StaffScanned, d.Claimed, d.CustomerConfirmed)
	}
	b.WriteString("\nHour,Scanned visits\n")
	for h, v := range rep.Hours {
		fmt.Fprintf(&b, "%s,%s\n", hourRange(h), suppressedLabel(v, rep.MinCount))
	}
	b.WriteString("\nDay,Scanned visits\n")
	for d, v := range rep.Weekdays {
		fmt.Fprintf(&b, "%s,%s\n", weekdayNames[d], suppressedLabel(v, rep.MinCount))
	}
	return b.String()
}
