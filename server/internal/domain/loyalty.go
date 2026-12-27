package domain

// Deals 8/8: a digital loyalty card, stamped with the same scanner as
// coupons.
//
// A vendor sets how many stamps a card needs and the reward. A traveller
// shows a personal QR in the app (a single-use token that expires within
// minutes, so a screenshot can't be reused); staff scan it on the Validate
// screen and the card gets a stamp. One stamp per visit: a second scan
// inside DealsSettings.LoyaltyStampGapMinutes adds nothing. When the card
// is full the app shows the reward; staff scan again when they give it,
// and it can be given once.
//
// A loyalty scan is not a visit for the free period for deals by itself:
// the visit counts when the traveller also used a coupon (a staff-scanned
// one) within DealsSettings.LoyaltySameVisitMinutes, and then it counts
// once, through the coupon.
//
// The card is offered while the vendor may offer deals
// (VendorDealsAccess.CanOfferDeals: in its free period, or with a
// subscription). A reward already earned can still be given after that.

import (
	"fmt"
	"strings"
	"time"
)

// Loyalty card limits on what a vendor may set.
const (
	LoyaltyMinStamps    = 2
	LoyaltyMaxStamps    = 30
	LoyaltyMaxRewardLen = 120
)

// LoyaltyProgram is a vendor's loyalty card setup.
type LoyaltyProgram struct {
	VendorID     string    `json:"vendorId"`
	StampsNeeded int       `json:"stampsNeeded"`
	Reward       string    `json:"reward"`
	Active       bool      `json:"active"`
	UpdatedAt    time.Time `json:"updatedAt"`
}

// Validate reports what's wrong with a vendor-entered program, after
// trimming the reward.
func (p *LoyaltyProgram) Validate() error {
	p.Reward = strings.TrimSpace(p.Reward)
	switch {
	case p.StampsNeeded < LoyaltyMinStamps || p.StampsNeeded > LoyaltyMaxStamps:
		return fmt.Errorf("stamps needed must be between %d and %d", LoyaltyMinStamps, LoyaltyMaxStamps)
	case p.Reward == "":
		return fmt.Errorf("say what the reward is, e.g. a free coffee")
	case len([]rune(p.Reward)) > LoyaltyMaxRewardLen:
		return fmt.Errorf("keep the reward under %d characters", LoyaltyMaxRewardLen)
	}
	return nil
}

// Loyalty card statuses.
const (
	LoyaltyCollecting  = "collecting"   // still collecting stamps
	LoyaltyRewardReady = "reward_ready" // full: the reward waits to be given
	LoyaltyRedeemed    = "redeemed"     // the reward was given
)

// LoyaltyCard is one traveller's card at one vendor. StampsNeeded and
// Reward are copied from the program when the card starts, so a change to
// the program applies to the next card.
type LoyaltyCard struct {
	ID           string     `json:"id"`
	VendorID     string     `json:"vendorId"`
	TravellerID  string     `json:"-"`
	Stamps       int        `json:"stamps"`
	StampsNeeded int        `json:"stampsNeeded"`
	Reward       string     `json:"reward"`
	Status       string     `json:"status"`
	StartedAt    time.Time  `json:"startedAt"`
	LastStampAt  *time.Time `json:"lastStampAt,omitempty"`
	CompletedAt  *time.Time `json:"completedAt,omitempty"`
	RedeemedAt   *time.Time `json:"redeemedAt,omitempty"`
}

// Results of a loyalty scan.
const (
	LoyaltyScanStamped      = "stamped"       // a stamp was added
	LoyaltyScanRewardEarned = "reward_earned" // the stamp filled the card
	LoyaltyScanRewardGiven  = "reward_given"  // the earned reward was given
	LoyaltyScanTooSoon      = "too_soon"      // stamped moments ago (same visit)
	LoyaltyScanPaused       = "paused"        // the card isn't offered now
)

// LoyaltyScanStep decides what a scan of a traveller's card does: give a
// waiting reward, refuse a stamp while the card isn't offered, refuse a
// second stamp inside gap of the traveller's last stamp at this vendor (on
// any card, so a reward given and a new card started in one visit still
// get no extra stamp), or add a stamp. A nil card is a new one.
func LoyaltyScanStep(card *LoyaltyCard, lastStamp *time.Time, offered bool, gap time.Duration, now time.Time) string {
	if card != nil && card.Status == LoyaltyRewardReady {
		return LoyaltyScanRewardGiven
	}
	if !offered {
		return LoyaltyScanPaused
	}
	if lastStamp != nil && now.Sub(*lastStamp) < gap {
		return LoyaltyScanTooSoon
	}
	if card != nil && card.Stamps+1 >= card.StampsNeeded {
		return LoyaltyScanRewardEarned
	}
	return LoyaltyScanStamped
}
