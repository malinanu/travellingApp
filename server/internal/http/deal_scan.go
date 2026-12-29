package httpapi

// Deals 3/8: staff scan the customer's coupon QR (or type its short code)
// to confirm a visit.
//
// A scan checks the coupon is for this venue, unused and inside its deal's
// window. A valid scan confirms it once (Store.RedeemClaim is one
// conditional UPDATE, so two phones scanning at once count it once),
// records who scanned it and when, and lets the traveller know. A refused
// scan says why. Staff put the discount on the bill by hand: a refusal only
// means the visit isn't counted, so nothing here tells anyone the discount
// can't be given.
//
// Every scan is kept in deal_scans, and codes that match no coupon are
// rate-limited per staff account (DEAL_SCAN_MAX_UNKNOWN per
// DEAL_SCAN_WINDOW_MINUTES), since a short code could otherwise be guessed.

import (
	"context"
	"errors"
	"log"
	"net/http"
	"strings"
	"time"

	"github.com/spotto/server/internal/auth"
	"github.com/spotto/server/internal/bgjobs"
	"github.com/spotto/server/internal/domain"
	"github.com/spotto/server/internal/store/postgres"
)

// newDealScanLimiter is the unknown-code limit for coupon scans, from
// DEAL_SCAN_MAX_UNKNOWN (default 20) per DEAL_SCAN_WINDOW_MINUTES (default
// 15) for one staff account at one venue.
func newDealScanLimiter() *loginLimiter {
	max := envIntInRange("DEAL_SCAN_MAX_UNKNOWN", 20, 1, 1000)
	mins := envIntInRange("DEAL_SCAN_WINDOW_MINUTES", 15, 1, 24*60)
	return newLoginLimiter(max, time.Duration(mins)*time.Minute)
}

// dealScanReason is the line the scanner shows for a scan result.
func dealScanReason(result string, c domain.Claim, hours string) string {
	switch result {
	case "valid":
		return "Confirmed. One visit counted."
	case "already_redeemed":
		if c.RedeemedAt != nil {
			return "Already used at " + inSriLanka(*c.RedeemedAt).Format("3:04 PM, Mon 2 Jan") + ". Each coupon counts once."
		}
		return "Already used. Each coupon counts once."
	case "wrong_vendor":
		return "This coupon is for another venue."
	case "expired":
		if c.ExpiresAt != nil {
			return "This coupon expired at " + inSriLanka(*c.ExpiresAt).Format("3:04 PM, Mon 2 Jan") + "."
		}
		return "This coupon has expired."
	case "outside_window":
		if hours != "" {
			return "Outside the time window. This deal runs " + hours + " each day."
		}
		return "Outside the time window for this deal."
	case "booking_cancelled":
		return "The booking this coupon came with was cancelled or missed."
	default:
		return "This code doesn't match any coupon."
	}
}

func (s *Server) validateCoupon(w http.ResponseWriter, r *http.Request, v domain.Vendor, code string) {
	ctx := r.Context()
	staffID := auth.FromContext(ctx).Subject
	limitKey := v.ID + ":" + staffID
	if !s.dealScanLimit.allow(limitKey) {
		writeErr(w, http.StatusTooManyRequests, "Too many codes didn't match a coupon. Please wait a few minutes and try again.")
		return
	}

	via := "code"
	var claim domain.Claim
	var err error
	if strings.HasPrefix(code, couponTokenPrefix) {
		via = "qr"
		claim, err = s.Store.ClaimByToken(ctx, code)
	} else {
		claim, err = s.Store.ClaimByCode(ctx, code)
	}
	logScan := func(result string, claimID *string) {
		if err := s.Store.LogDealScan(context.WithoutCancel(ctx), postgres.DealScan{
			VendorID: v.ID, ScannedBy: staffID, ClaimID: claimID, Result: result, Via: via,
		}); err != nil {
			log.Printf("deal scan: save scan log vendor=%s result=%s: %v", v.ID, result, err)
		}
	}
	if errors.Is(err, postgres.ErrNotFound) {
		s.dealScanLimit.recordFailure(limitKey)
		logScan("unknown", nil)
		writeJSON(w, http.StatusOK, map[string]any{"result": "unknown", "reason": dealScanReason("unknown", claim, "")})
		return
	}
	if err != nil {
		storeErr(w, err)
		return
	}
	claimID := claim.ID
	// respond answers a scan of a coupon of this venue, with the claim.
	respond := func(result string, hours string, extra map[string]any) {
		logScan(result, &claimID)
		body := map[string]any{"result": result, "reason": dealScanReason(result, claim, hours), "claim": claim}
		for k, val := range extra {
			body[k] = val
		}
		writeJSON(w, http.StatusOK, body)
	}

	// Another venue's coupon: say so, without its traveller's details.
	if claim.VendorID == nil || *claim.VendorID != v.ID {
		logScan("wrong_vendor", &claimID)
		writeJSON(w, http.StatusOK, map[string]any{"result": "wrong_vendor", "reason": dealScanReason("wrong_vendor", claim, "")})
		return
	}
	if claim.Status == domain.ClaimRedeemed {
		respond("already_redeemed", "", map[string]any{"redeemedAt": claim.RedeemedAt})
		return
	}

	// A deal code issued with a booking only works while that booking
	// stands.
	st, err := s.Store.BookingStatusForClaim(ctx, claim.ID)
	fromBooking := err == nil
	if fromBooking && !postgres.BookingDealOpen(st) {
		respond("booking_cancelled", "", map[string]any{"bookingStatus": st})
		return
	} else if err != nil && !errors.Is(err, postgres.ErrNotFound) {
		storeErr(w, err)
		return
	}

	// A coupon works once, inside its deal's hours, until its window ends.
	now := time.Now()
	if claim.Status == domain.ClaimExpired || (claim.ExpiresAt != nil && !now.Before(*claim.ExpiresAt)) {
		respond("expired", "", map[string]any{"expiresAt": claim.ExpiresAt})
		return
	}
	if claim.OfferID != nil && !fromBooking {
		o, err := s.Store.OfferByID(ctx, *claim.OfferID)
		switch {
		case err == nil && o.WindowAt(now) == nil:
			respond("outside_window", o.DailyWindowLabel(), map[string]any{"hours": o.DailyWindowLabel()})
			return
		case err != nil && !errors.Is(err, postgres.ErrNotFound):
			storeErr(w, err)
			return
		}
	}

	redeemed, err := s.Store.RedeemClaim(ctx, claim.ID, staffID)
	if errors.Is(err, postgres.ErrNotFound) {
		// Lost the race with another scan of the same code (or it expired
		// just now): it was counted once, by the other scan.
		if latest, err := s.Store.ClaimByID(ctx, claim.ID); err == nil {
			claim = latest
		}
		if claim.Status == domain.ClaimRedeemed {
			respond("already_redeemed", "", map[string]any{"redeemedAt": claim.RedeemedAt})
		} else {
			respond("expired", "", map[string]any{"expiresAt": claim.ExpiresAt})
		}
		return
	}
	if err != nil {
		storeErr(w, err)
		return
	}
	s.dealScanLimit.reset(limitKey)
	claim = redeemed
	if redeemed.VendorID != nil {
		s.logEngineEvents(ctx, redeemed.TravellerID, domain.EngineEvent{Kind: domain.EngineQRRedeem,
			PlaceID: redeemed.PlaceID, VendorID: *redeemed.VendorID, Data: map[string]any{"claimId": redeemed.ID}})
	}
	s.pushDealConfirmed(context.WithoutCancel(ctx), redeemed)
	respond("valid", "", nil)
	// This visit (logged by respond) may be the one that ends the free
	// period for deals, or brings it close: deals_free_period.go.
	s.checkFreePeriod(context.WithoutCancel(ctx), v.ID, time.Now())
}

// pushDealConfirmed lets the traveller know staff confirmed their coupon
// (the coupon screen also sees it by polling).
func (s *Server) pushDealConfirmed(ctx context.Context, c domain.Claim) {
	if c.TravellerID == "" {
		return
	}
	body := c.OfferLabel
	if c.PlaceName != "" {
		if body != "" {
			body += " at "
		}
		body += c.PlaceName
	}
	s.enqueue(ctx, bgjobs.UserPush{
		UserID: c.TravellerID,
		Title:  "Deal confirmed",
		Body:   body,
		Data:   map[string]string{"type": "deal_confirmed", "claimId": c.ID, "placeId": c.PlaceID},
	}, nil)
}
