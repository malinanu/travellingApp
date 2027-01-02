package httpapi

import (
	"context"
	"errors"
	"fmt"
	"log"
	"time"

	"github.com/spotto/server/internal/brand"
	"github.com/spotto/server/internal/domain"
	"github.com/spotto/server/internal/store/postgres"
)

// The scheduler wakes hourly and sends each approved vendor's report for
// the previous Monday-Sunday week (Colombo time) once the send day and hour
// have passed (Monday 08:00 unless an admin changed it on the Email
// automations page; see email_automation.go). vendor_report_sends makes it once per vendor per week, so restarts
// and the hourly ticks can't repeat it, and a Monday outage just delays it.
const (
	vendorReportSchedulerInterval = time.Hour
	defaultVendorReportSendHour   = 8
)

// reportWeekStart returns the Monday (Colombo) of the most recent complete
// week, and whether it's late enough to send it: on or after sendWeekday
// (1 = Monday ... 7 = Sunday) at sendHour of the following week.
func reportWeekStart(now time.Time, sendWeekday, sendHour int) (time.Time, bool) {
	today := colomboToday(now)
	daysSinceMonday := (int(today.Weekday()) + 6) % 7
	thisMonday := today.AddDate(0, 0, -daysSinceMonday)
	sendFrom := thisMonday.AddDate(0, 0, sendWeekday-1).Add(time.Duration(sendHour) * time.Hour)
	return thisMonday.AddDate(0, 0, -7), !now.Before(sendFrom)
}

// RunVendorReports sends every report that is due at `now`. Exported so
// tests can drive it with a fixed clock.
func (s *Server) RunVendorReports(ctx context.Context, now time.Time) {
	auto := s.emailAutomation(ctx)
	if !auto.enabled(emailVendorWeeklyReport) {
		return
	}
	weekStart, due := reportWeekStart(now,
		auto.timing(emailVendorWeeklyReport, timingSendWeekday), auto.timing(emailVendorWeeklyReport, timingSendHour))
	if !due {
		return
	}
	vendors, err := s.Store.Vendors(ctx, "approved")
	if err != nil {
		log.Printf("vendor report scheduler: list approved vendors: %v", err)
		return
	}
	for _, v := range vendors {
		if ctx.Err() != nil {
			return
		}
		s.sendVendorReport(ctx, v, weekStart)
	}
}

func (s *Server) sendVendorReport(ctx context.Context, v domain.Vendor, weekStart time.Time) {
	owner, err := s.Store.VendorOwner(ctx, v.ID)
	if errors.Is(err, postgres.ErrNotFound) {
		return
	}
	if err != nil {
		log.Printf("vendor report scheduler: owner vendor=%s: %v", v.ID, err)
		return
	}
	if owner.Email == "" || !owner.NotifyWeeklyReport {
		return
	}
	// The weekly report is analytics, so it follows the package: none on a
	// plan without analytics.
	ent := s.resolveVendorEntitlements(ctx, v)
	if !ent.AtLeast(AnalyticsBasic) {
		return
	}
	claimed, err := s.Store.ClaimVendorReportWeek(ctx, v.ID, weekStart)
	if err != nil || !claimed {
		if err != nil {
			log.Printf("vendor report scheduler: claim week vendor=%s: %v", v.ID, err)
		}
		return
	}
	report, err := s.buildWeeklyReport(ctx, v, weekStart)
	if err == nil {
		err = s.queueEmail(ctx, outEmail{Key: emailVendorWeeklyReport, To: owner.Email, ToUserID: owner.ID,
			Subject: "Your week on " + brand.Name + " — " + v.Name, HTML: vendorReportEmailHTML(v, report, s.VendorAppURL+"/reports"),
			IdempotencyKey: emailVendorWeeklyReport + ":" + v.ID + ":" + weekStart.Format("2006-01-02")})
	}
	if err != nil {
		log.Printf("vendor report scheduler: weekly report not sent, will retry (vendor_id=%s week=%s): %v", v.ID, weekStart.Format("2006-01-02"), err)
		// Let the next tick retry rather than silently skip the week.
		if rerr := s.Store.ReleaseVendorReportWeek(ctx, v.ID, weekStart); rerr != nil {
			log.Printf("vendor report scheduler: release week vendor=%s: %v", v.ID, rerr)
		}
	}
}

// weeklyReport is one vendor's numbers for a week and the week before.
type weeklyReport struct {
	WeekStart  time.Time
	Cur, Prev  domain.VendorDay
	TopOffer   string
	TopOfferN  int
	LiveOffers int
	// Insights is "What people look for" from the nightly rollup; nil
	// when it couldn't be read (the report still goes out).
	Insights *searchTrends
	// Passers is "People passing by" for the report week (passers_by.go);
	// nil when it's off, not in the plan, or couldn't be read.
	Passers *vendorPassersBy
}

func (s *Server) buildWeeklyReport(ctx context.Context, v domain.Vendor, weekStart time.Time) (weeklyReport, error) {
	days, err := s.Store.VendorDailySeries(ctx, v.ID, weekStart.AddDate(0, 0, -7), weekStart.AddDate(0, 0, 6))
	if err != nil {
		return weeklyReport{}, fmt.Errorf("load daily series: %w", err)
	}
	rep := weeklyReport{WeekStart: weekStart}
	if len(days) == 14 {
		rep.Prev, rep.Cur = domain.VendorPeriod(days[:7]), domain.VendorPeriod(days[7:])
	}
	rep.TopOffer, rep.TopOfferN, err = s.Store.TopOfferSince(ctx, v.ID, weekStart)
	if err != nil {
		return rep, fmt.Errorf("load top offer: %w", err)
	}
	rep.LiveOffers, err = s.Store.ActiveOfferCount(ctx, v.ID)
	if err != nil {
		return rep, fmt.Errorf("count live offers: %w", err)
	}
	if !s.resolveVendorEntitlements(ctx, v).AtLeast(AnalyticsFull) {
		// "What people look for" comes with full analytics only.
	} else if t, ierr := s.vendorSearchTrends(ctx, v); ierr != nil {
		log.Printf("vendor report scheduler: insights vendor=%s: %v", v.ID, ierr)
	} else {
		rep.Insights = &t
	}
	if cfg, perr := s.Store.PassersBySettings(ctx); perr != nil {
		log.Printf("vendor report scheduler: passers-by settings: %v", perr)
	} else if p, ok, perr := s.passersByForVendor(ctx, v, cfg, weekStart, weekStart.AddDate(0, 0, 7)); perr != nil {
		log.Printf("vendor report scheduler: passers-by vendor=%s: %v", v.ID, perr)
	} else if ok {
		rep.Passers = &p
	}
	return rep, nil
}

// tip picks one concrete suggestion from the week's numbers.
func (r weeklyReport) tip() string {
	switch {
	case r.Cur.Impressions == 0 && r.Cur.ProfileViews == 0:
		return "Nobody has seen you on the map yet this week. Check your map pin, photos and opening hours are set, so " + brand.Name + " can show you to people nearby."
	case r.LiveOffers == 0:
		return "You have no live offer. Places with a live deal get opened more often from the map; even a small one like a free extra shot helps."
	case r.Cur.ProfileViews > 20 && r.Cur.Claims == 0:
		return "People are opening your profile but not claiming your offer. Try a clearer or stronger deal, or a time-limited one for your quiet hours."
	case r.Cur.Claims > 0 && r.Cur.Redemptions*2 < r.Cur.Claims:
		return "Fewer than half of claimed offers were redeemed. Make sure staff know to scan " + brand.Name + " codes at the counter."
	case r.Prev.ProfileViews > 0 && r.Cur.ProfileViews < r.Prev.ProfileViews:
		return "Views dipped compared with last week. New photos or a flash sale at a quiet time can bring them back up."
	default:
		return "Nice week. Keep your offer and photos fresh, since people check them before they come."
	}
}
