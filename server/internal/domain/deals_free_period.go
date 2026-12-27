package domain

// Deals 6/8: a vendor's free period for deals.
//
// Being listed is always free. Deals (offers with coupons) are free for a
// while: the free period ends when the vendor reaches FreeVisitsPerMonth
// staff-scanned visits in one calendar month (Sri Lanka time), or
// FreeMonths after its first deal went out, whichever comes first. After
// that, new deals need the vendor's tier subscription (its price comes
// from the tier, PackagesConfig.TierPrice). Only staff scans of a coupon at
// the counter count as visits: not a claim, not a traveller saying they
// went.
//
// The limits are admin settings (platform_settings "deals_settings").

import (
	"fmt"
	"time"
)

// DealsSettingsKey is the platform_settings key of DealsSettings.
const DealsSettingsKey = "deals_settings"

// DealsSettings are the admin-set rules for deals.
type DealsSettings struct {
	// FreeVisitsPerMonth ends the free period once this many staff-scanned
	// visits happen in one calendar month.
	FreeVisitsPerMonth int `json:"freeVisitsPerMonth"`
	// FreeMonths ends the free period this many months after the vendor's
	// first deal went out.
	FreeMonths int `json:"freeMonths"`
	// WarnVisitsLeft sends a heads-up once a month's visits come within
	// this many of FreeVisitsPerMonth. 0 sends none.
	WarnVisitsLeft int `json:"warnVisitsLeft"`
	// WarnDaysLeft sends a heads-up this many days before the months run
	// out. 0 sends none.
	WarnDaysLeft int `json:"warnDaysLeft"`
	// OpenEndedDealDays: when the free period has ended and the vendor has
	// no subscription, a running deal with no end date gets one this many
	// days later (deals with an end date run to it). 0 lets them run on.
	OpenEndedDealDays int `json:"openEndedDealDays"`

	// Loyalty card (Deals 8/8, loyalty.go).
	// LoyaltyStampGapMinutes: a second scan of the same traveller's card
	// at the same venue inside this many minutes adds no stamp.
	LoyaltyStampGapMinutes int `json:"loyaltyStampGapMinutes"`
	// LoyaltySameVisitMinutes: a loyalty scan and a coupon scan of the
	// same traveller this close together are one visit.
	LoyaltySameVisitMinutes int `json:"loyaltySameVisitMinutes"`
	// LoyaltyQRSeconds is how long a personal loyalty QR works; the app
	// shows a new one before it runs out.
	LoyaltyQRSeconds int `json:"loyaltyQrSeconds"`
}

// DealsSettingsDefaults: 30 visits in a month or 6 months, a heads-up at
// 5 visits or 14 days left, open-ended deals end 30 days after; loyalty
// stamps at most one per 30 minutes, a coupon within 60 minutes is the same
// visit, a loyalty QR works for 2 minutes.
func DealsSettingsDefaults() DealsSettings {
	return DealsSettings{FreeVisitsPerMonth: 30, FreeMonths: 6, WarnVisitsLeft: 5, WarnDaysLeft: 14, OpenEndedDealDays: 30,
		LoyaltyStampGapMinutes: 30, LoyaltySameVisitMinutes: 60, LoyaltyQRSeconds: 120}
}

// Validate reports what's wrong with admin-entered settings.
func (d DealsSettings) Validate() error {
	switch {
	case d.FreeVisitsPerMonth < 1 || d.FreeVisitsPerMonth > 100000:
		return fmt.Errorf("free visits a month must be between 1 and 100,000")
	case d.FreeMonths < 1 || d.FreeMonths > 60:
		return fmt.Errorf("free months must be between 1 and 60")
	case d.WarnVisitsLeft < 0 || d.WarnVisitsLeft >= d.FreeVisitsPerMonth:
		return fmt.Errorf("the visits heads-up must be 0 (off) or fewer than the free visits a month")
	case d.WarnDaysLeft < 0 || d.WarnDaysLeft > 90:
		return fmt.Errorf("the days heads-up must be between 0 (off) and 90")
	case d.OpenEndedDealDays < 0 || d.OpenEndedDealDays > 365:
		return fmt.Errorf("days before an open-ended deal ends must be between 0 (keep running) and 365")
	case d.LoyaltyStampGapMinutes < 1 || d.LoyaltyStampGapMinutes > 24*60:
		return fmt.Errorf("minutes between loyalty stamps must be between 1 and 1,440")
	case d.LoyaltySameVisitMinutes < 1 || d.LoyaltySameVisitMinutes > 24*60:
		return fmt.Errorf("minutes for one visit must be between 1 and 1,440")
	case d.LoyaltyQRSeconds < 30 || d.LoyaltyQRSeconds > 900:
		return fmt.Errorf("seconds a loyalty QR works must be between 30 and 900")
	}
	return nil
}

// Free period end reasons.
const (
	FreePeriodEndVisits = "visits" // reached FreeVisitsPerMonth in a month
	FreePeriodEndMonths = "months" // FreeMonths passed since the first deal
)

// FreePeriodState is what is stored about a vendor's free period.
type FreePeriodState struct {
	// FirstDealAt is when the vendor's first deal went out (published or
	// scheduled); nil until then, and the months haven't started.
	FirstDealAt *time.Time `json:"firstDealAt,omitempty"`
	// EndedAt is when the free period ended; once set it stays ended.
	EndedAt   *time.Time `json:"endedAt,omitempty"`
	EndReason string     `json:"endReason,omitempty"`
}

// Deals access statuses (VendorDealsAccess.Status).
const (
	DealsNotStarted        = "not_started"        // no deal yet: free, the months haven't started
	DealsFree              = "free"               // in the free period
	DealsSubscribed        = "subscribed"         // free period over (or not), paid plan active
	DealsNeedsSubscription = "needs_subscription" // free period over, no active plan
)

// VendorDealsAccess says whether a vendor may offer new deals and how close
// it is to the end of its free period.
type VendorDealsAccess struct {
	Status        string `json:"status"`
	InFreePeriod  bool   `json:"inFreePeriod"`
	Subscribed    bool   `json:"subscribed"`
	CanOfferDeals bool   `json:"canOfferDeals"`
	// ScannedThisMonth is this calendar month's staff-scanned visits (Sri
	// Lanka time); VisitLimit is the free period's monthly limit.
	ScannedThisMonth int `json:"scannedThisMonth"`
	VisitLimit       int `json:"visitLimit"`
	// FreeEndsAt is when the free period's months run out: nil before the
	// first deal or once the period has ended.
	FreeEndsAt  *time.Time `json:"freeEndsAt,omitempty"`
	FirstDealAt *time.Time `json:"firstDealAt,omitempty"`
	FreeMonths  int        `json:"freeMonths"`
	// EndedAt and EndReason are set once the free period is over.
	EndedAt   *time.Time `json:"endedAt,omitempty"`
	EndReason string     `json:"endReason,omitempty"`
	// TierName and MonthlyPrice are what deals cost after the free period:
	// the vendor's tier and its monthly price in whole LKR.
	TierName     string `json:"tierName,omitempty"`
	MonthlyPrice int    `json:"monthlyPrice"`
}

// FreePeriodMonthsEnd is first plus months, clamped like billing periods
// (31 August + 6 months is 28 or 29 February).
func FreePeriodMonthsEnd(first time.Time, months int) time.Time {
	return addMonthsClamped(first.In(ColomboTZ), months)
}

// EvalDealsAccess works out a vendor's deals access at now from its stored
// state, the settings, this month's staff-scanned visits and whether it has
// an active paid plan. The free period is over when it was ended, when the
// months have run out or when this month's visits reached the limit,
// whichever comes first; the last two are also true before a sweep has
// stored the end.
func EvalDealsAccess(st FreePeriodState, cfg DealsSettings, scannedThisMonth int, subscribed bool, now time.Time) VendorDealsAccess {
	a := VendorDealsAccess{
		Subscribed: subscribed, ScannedThisMonth: scannedThisMonth, VisitLimit: cfg.FreeVisitsPerMonth,
		FirstDealAt: st.FirstDealAt, FreeMonths: cfg.FreeMonths, EndedAt: st.EndedAt, EndReason: st.EndReason,
	}
	if end, reason, over := FreePeriodOver(st, cfg, scannedThisMonth, now); over {
		if a.EndedAt == nil {
			a.EndedAt, a.EndReason = &end, reason
		}
	} else {
		a.InFreePeriod = true
		if st.FirstDealAt != nil {
			e := FreePeriodMonthsEnd(*st.FirstDealAt, cfg.FreeMonths)
			a.FreeEndsAt = &e
		}
	}
	a.CanOfferDeals = a.InFreePeriod || subscribed
	switch {
	case subscribed:
		a.Status = DealsSubscribed
	case a.InFreePeriod && st.FirstDealAt == nil:
		a.Status = DealsNotStarted
	case a.InFreePeriod:
		a.Status = DealsFree
	default:
		a.Status = DealsNeedsSubscription
	}
	return a
}

// FreePeriodOver reports whether the free period is over at now, with when
// and why: the stored end, else the months running out, else this month's
// visits reaching the limit (ended now).
func FreePeriodOver(st FreePeriodState, cfg DealsSettings, scannedThisMonth int, now time.Time) (time.Time, string, bool) {
	if st.EndedAt != nil {
		return *st.EndedAt, st.EndReason, true
	}
	if st.FirstDealAt != nil {
		if e := FreePeriodMonthsEnd(*st.FirstDealAt, cfg.FreeMonths); !now.Before(e) {
			return e, FreePeriodEndMonths, true
		}
	}
	if cfg.FreeVisitsPerMonth > 0 && scannedThisMonth >= cfg.FreeVisitsPerMonth {
		return now, FreePeriodEndVisits, true
	}
	return time.Time{}, "", false
}

// FreePeriodHeadsUp says which heads-up, if any, is due for a vendor still
// in its free period: "visits" when this month's visits are within
// WarnVisitsLeft of the limit, "days" when the months run out within
// WarnDaysLeft days, "" for none. Visits come first.
func FreePeriodHeadsUp(a VendorDealsAccess, cfg DealsSettings, now time.Time) string {
	if !a.InFreePeriod || a.FirstDealAt == nil {
		return ""
	}
	if cfg.WarnVisitsLeft > 0 && a.VisitLimit-a.ScannedThisMonth <= cfg.WarnVisitsLeft {
		return "visits"
	}
	if cfg.WarnDaysLeft > 0 && a.FreeEndsAt != nil && a.FreeEndsAt.Sub(now) <= time.Duration(cfg.WarnDaysLeft)*24*time.Hour {
		return "days"
	}
	return ""
}

// ColomboMonthStart is midnight on the 1st of t's month in Sri Lanka.
func ColomboMonthStart(t time.Time) time.Time {
	c := t.In(ColomboTZ)
	return time.Date(c.Year(), c.Month(), 1, 0, 0, 0, 0, ColomboTZ)
}
