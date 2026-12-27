package domain

import "time"

// Deals 4/8: later the same day the app asks everyone who claimed a coupon
// one question, "Did you use this deal?", even if staff scanned it. The
// answer (Claim.ConfirmedByCustomer) is the customer's word only: it never
// blocks or gives the discount, and it never counts as a scanned visit
// (ScannedVisits are staff scans alone, the number the free period's 30
// visits go by).
//
// When the coupon's visit also gets the post-visit feedback card (a
// scanned coupon, or a booking that came with a deal), the question is
// asked inside that card instead, so the customer gets one prompt.

// DealUsedAsk is when the question is asked on its own (no feedback card).
type DealUsedAsk struct {
	// Delay is the least time after the claim before asking.
	Delay time.Duration
	// MaxWait caps how long a coupon still open in its window is waited
	// for: the question comes at the window's end (expires_at), or after
	// MaxWait from the claim when the window runs on longer, whichever is
	// first, and never before Delay.
	MaxWait time.Duration
}

// Defaults: 2 hours after the claim, or at the window's end, up to 4
// hours. Coupons are asked about up to VisitFeedbackWindow (14 days) old.
const (
	DealUsedAskDelayDefault   = 2 * time.Hour
	DealUsedAskMaxWaitDefault = 4 * time.Hour
)

// DueAt is when a coupon claimed at claimedAt that stops working at
// expiresAt (nil = runs with its deal) can be asked about on its own.
func (a DealUsedAsk) DueAt(claimedAt time.Time, expiresAt *time.Time) time.Time {
	due := claimedAt.Add(a.Delay)
	wait := claimedAt.Add(a.MaxWait)
	if expiresAt != nil && expiresAt.Before(wait) {
		wait = *expiresAt
	}
	if wait.After(due) {
		return wait
	}
	return due
}

// PendingDealCheck is one coupon the app can ask "Did you use this deal?"
// about on its own.
type PendingDealCheck struct {
	ClaimID   string    `json:"claimId"`
	PlaceID   string    `json:"placeId"`
	Name      string    `json:"name"`
	DealLabel string    `json:"dealLabel"`
	ClaimedAt time.Time `json:"claimedAt"`
}

// DealUsedCounts are a deal's (or vendor's) customer answers.
type DealUsedCounts struct {
	// UsedYes is coupons whose customer said they used it.
	UsedYes int `json:"usedYes"`
	// UsedNo is coupons whose customer said they didn't.
	UsedNo int `json:"usedNo"`
}
