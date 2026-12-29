package httpapi

// Deals 8/8: a digital loyalty card using the same scanner as coupons
// (domain/loyalty.go has the rules).
//
//	GET  /vendor/loyalty              the vendor's card setup and numbers
//	PUT  /vendor/loyalty              set stamps needed, reward, on/off (managers)
//	GET  /places/{id}/loyalty         the card a place offers, and the caller's own card
//	POST /me/loyalty/{placeId}/qr     a fresh personal QR for that card (travellers)
//	POST /vendor/validate             LOYAL- codes land in validateLoyalty
//
// The personal QR carries LOYAL- and 128 random bits; only its SHA-256 is
// stored. It works once and for DealsSettings.LoyaltyQRSeconds, and a new
// one retires the old, so neither a screenshot nor a shared QR stamps a
// card.

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base32"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/spotto/server/internal/auth"
	"github.com/spotto/server/internal/bgjobs"
	"github.com/spotto/server/internal/domain"
	"github.com/spotto/server/internal/store/postgres"
)

// loyaltyTokenPrefix starts every personal loyalty QR, so the scanner can
// tell it from a coupon (DEAL-, SPOTTO-), a booking (BOOK-) or a quest
// (QUEST-).
const loyaltyTokenPrefix = "LOYAL-"

// newLoyaltyToken returns LOYAL- and 128 random bits in base32 (upper
// case, so it survives the scanner's upper-casing).
func newLoyaltyToken() string {
	b := make([]byte, 16)
	rand.Read(b)
	return loyaltyTokenPrefix + base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString(b)
}

func hashLoyaltyToken(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

// loyaltyState is a vendor's loyalty card setup and whether it is offered
// now: set up, switched on, and the vendor may offer deals (in its free
// period, or subscribed).
type loyaltyState struct {
	Program    domain.LoyaltyProgram
	HasProgram bool
	Offered    bool
	Access     domain.VendorDealsAccess
}

func (s *Server) loyaltyStateFor(ctx context.Context, vendorID string) (loyaltyState, error) {
	var st loyaltyState
	p, err := s.Store.LoyaltyProgram(ctx, vendorID)
	switch {
	case err == nil:
		st.Program, st.HasProgram = p, true
	case !errors.Is(err, postgres.ErrNotFound):
		return st, fmt.Errorf("load loyalty program vendor=%s: %w", vendorID, err)
	}
	if st.Access, err = s.VendorDealsAccess(ctx, vendorID); err != nil {
		return st, fmt.Errorf("load deals access vendor=%s: %w", vendorID, err)
	}
	st.Offered = st.HasProgram && st.Program.Active && st.Access.CanOfferDeals
	return st, nil
}

// ---- vendor ----

type vendorLoyaltyResponse struct {
	// Program is null until the vendor sets one up.
	Program *domain.LoyaltyProgram `json:"program"`
	// Offered: travellers see the card and staff can stamp it now.
	Offered     bool                     `json:"offered"`
	DealsAccess domain.VendorDealsAccess `json:"dealsAccess"`
	Stats       postgres.LoyaltyStats    `json:"stats"`
	Limits      map[string]int           `json:"limits"`
}

func (s *Server) handleVendorLoyalty(w http.ResponseWriter, r *http.Request) {
	v, ok := s.requireVendor(w, r)
	if !ok {
		return
	}
	s.writeVendorLoyalty(w, r.Context(), v.ID)
}

func (s *Server) writeVendorLoyalty(w http.ResponseWriter, ctx context.Context, vendorID string) {
	st, err := s.loyaltyStateFor(ctx, vendorID)
	if err != nil {
		storeErr(w, err)
		return
	}
	stats, err := s.Store.LoyaltyStatsFor(ctx, vendorID, domain.ColomboMonthStart(time.Now()))
	if err != nil {
		storeErr(w, err)
		return
	}
	cfg := s.dealsSettings(ctx)
	out := vendorLoyaltyResponse{Offered: st.Offered, DealsAccess: st.Access, Stats: stats, Limits: map[string]int{
		"minStamps": domain.LoyaltyMinStamps, "maxStamps": domain.LoyaltyMaxStamps, "maxRewardLength": domain.LoyaltyMaxRewardLen,
		"stampGapMinutes": cfg.LoyaltyStampGapMinutes, "sameVisitMinutes": cfg.LoyaltySameVisitMinutes,
	}}
	if st.HasProgram {
		out.Program = &st.Program
	}
	writeJSON(w, http.StatusOK, out)
}

// handlePutVendorLoyalty sets the card up. Switching it on needs deals
// access (free period or subscription); switching off or editing a card
// that is off never does.
func (s *Server) handlePutVendorLoyalty(w http.ResponseWriter, r *http.Request) {
	v, ok := s.requireVendor(w, r)
	if !ok {
		return
	}
	var req struct {
		StampsNeeded int    `json:"stampsNeeded"`
		Reward       string `json:"reward"`
		Active       bool   `json:"active"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	p := domain.LoyaltyProgram{VendorID: v.ID, StampsNeeded: req.StampsNeeded, Reward: req.Reward, Active: req.Active}
	if err := p.Validate(); err != nil {
		writeErr(w, http.StatusBadRequest, asSentence(err.Error())) // validation text, written for the vendor
		return
	}
	ctx := r.Context()
	if p.Active {
		a, err := s.VendorDealsAccess(ctx, v.ID)
		if err != nil {
			storeErr(w, err)
			return
		}
		if !a.CanOfferDeals {
			writeErrCode(w, http.StatusPaymentRequired, "deals_subscription_required",
				"Your free period for deals has ended. Choose a plan to offer the loyalty card again.")
			return
		}
	}
	if _, err := s.Store.SetLoyaltyProgram(ctx, p); err != nil {
		storeErr(w, err)
		return
	}
	s.writeVendorLoyalty(w, ctx, v.ID)
}

// ---- traveller ----

// publicLoyaltyProgram is what the app shows about a place's card.
type publicLoyaltyProgram struct {
	StampsNeeded int    `json:"stampsNeeded"`
	Reward       string `json:"reward"`
}

type placeLoyaltyResponse struct {
	// Program is null when the place offers no loyalty card now.
	Program *publicLoyaltyProgram `json:"program"`
	// Card is the caller's own open card there (also when the card is no
	// longer offered but its reward still waits), else null.
	Card      *domain.LoyaltyCard `json:"card"`
	QRSeconds int                 `json:"qrSeconds"`
}

// placeVendor returns the vendor a place belongs to ("" for none).
func (s *Server) placeVendor(ctx context.Context, placeID string) (string, error) {
	place, err := s.Store.PlaceByID(ctx, placeID)
	if err != nil {
		return "", err
	}
	if place.VendorID == nil {
		return "", nil
	}
	return *place.VendorID, nil
}

func (s *Server) placeLoyalty(ctx context.Context, vendorID, travellerID string) (placeLoyaltyResponse, loyaltyState, error) {
	out := placeLoyaltyResponse{QRSeconds: s.dealsSettings(ctx).LoyaltyQRSeconds}
	if vendorID == "" {
		return out, loyaltyState{}, nil
	}
	st, err := s.loyaltyStateFor(ctx, vendorID)
	if err != nil {
		return out, st, err
	}
	if st.Offered {
		out.Program = &publicLoyaltyProgram{StampsNeeded: st.Program.StampsNeeded, Reward: st.Program.Reward}
	}
	if travellerID != "" {
		card, err := s.Store.OpenLoyaltyCard(ctx, vendorID, travellerID)
		switch {
		case err == nil && (st.Offered || card.Status == domain.LoyaltyRewardReady):
			out.Card = &card
		case err != nil && !errors.Is(err, postgres.ErrNotFound):
			return out, st, err
		}
	}
	return out, st, nil
}

func (s *Server) handlePlaceLoyalty(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	vendorID, err := s.placeVendor(ctx, chi.URLParam(r, "id"))
	if err != nil {
		storeErr(w, err)
		return
	}
	c := auth.FromContext(ctx)
	traveller := ""
	if c.Role == domain.RoleTraveller {
		traveller = c.Subject
	}
	out, _, err := s.placeLoyalty(ctx, vendorID, traveller)
	if err != nil {
		storeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

// handleLoyaltyQR issues the traveller's personal QR for a place's card,
// replacing any earlier one.
func (s *Server) handleLoyaltyQR(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	traveller := auth.FromContext(ctx).Subject
	vendorID, err := s.placeVendor(ctx, chi.URLParam(r, "placeId"))
	if err != nil {
		storeErr(w, err)
		return
	}
	out, _, err := s.placeLoyalty(ctx, vendorID, traveller)
	if err != nil {
		storeErr(w, err)
		return
	}
	if out.Program == nil && out.Card == nil {
		writeJSON(w, http.StatusConflict, map[string]string{"error": "This place has no loyalty card right now.", "code": "loyalty_unavailable"})
		return
	}
	token := newLoyaltyToken()
	expires := time.Now().Add(time.Duration(out.QRSeconds) * time.Second)
	if err := s.Store.IssueLoyaltyQR(ctx, hashLoyaltyToken(token), traveller, vendorID, expires); err != nil {
		storeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"token": token, "expiresAt": expires, "program": out.Program, "card": out.Card, "qrSeconds": out.QRSeconds,
	})
}

// ---- scanner ----

// loyaltyScanReason is the line the scanner shows for a loyalty scan.
func loyaltyScanReason(step string, card domain.LoyaltyCard, gapMins int) string {
	switch step {
	case domain.LoyaltyScanStamped:
		return fmt.Sprintf("Stamp added: %d of %d.", card.Stamps, card.StampsNeeded)
	case domain.LoyaltyScanRewardEarned:
		return "Card full. The guest has earned: " + card.Reward + ". Scan their QR again when you give it."
	case domain.LoyaltyScanRewardGiven:
		return "Reward given: " + card.Reward + ". Their next visit starts a new card."
	case domain.LoyaltyScanTooSoon:
		return fmt.Sprintf("Already stamped for this visit. One stamp per %s.", cooldownText(time.Duration(gapMins)*time.Minute))
	case domain.LoyaltyScanPaused:
		return "The loyalty card is off, so no stamp was added."
	case "qr_used":
		return "This QR was already scanned or replaced by a newer one. Ask the guest to show the card again; the app shows a new QR."
	case "qr_expired":
		return "This QR has run out. Ask the guest to show the card again; the app shows a new QR."
	}
	return ""
}

// validateLoyalty handles a scanned LOYAL- QR at /vendor/validate. A
// loyalty scan is no visit for the free period by itself (the coupon of the
// same visit counts it), so nothing here goes to deal_scans.
func (s *Server) validateLoyalty(w http.ResponseWriter, r *http.Request, v domain.Vendor, code string) {
	ctx := r.Context()
	staffID := auth.FromContext(ctx).Subject
	limitKey := v.ID + ":" + staffID
	if !s.dealScanLimit.allow(limitKey) {
		writeErr(w, http.StatusTooManyRequests, "Too many codes didn't match. Please wait a few minutes and try again.")
		return
	}
	now := time.Now()
	travellerID, vendorID, err := s.Store.UseLoyaltyQR(ctx, hashLoyaltyToken(code), now)
	if errors.Is(err, postgres.ErrNotFound) {
		s.dealScanLimit.recordFailure(limitKey)
		writeJSON(w, http.StatusOK, map[string]any{"result": "unknown", "reason": "This code doesn't match any loyalty card."})
		return
	}
	if err == nil || errors.Is(err, postgres.ErrLoyaltyQRUsed) || errors.Is(err, postgres.ErrLoyaltyQRExpired) {
		if vendorID != v.ID {
			writeJSON(w, http.StatusOK, map[string]any{"result": "wrong_vendor", "reason": "This loyalty card is for another venue."})
			return
		}
	}
	if err != nil && !errors.Is(err, postgres.ErrLoyaltyQRUsed) && !errors.Is(err, postgres.ErrLoyaltyQRExpired) {
		storeErr(w, err)
		return
	}
	cfg := s.dealsSettings(ctx)
	name := ""
	if u, err := s.Store.UserByID(ctx, travellerID); err == nil {
		name = u.Name
	}
	respond := func(step string, card domain.LoyaltyCard, visitCounted bool) {
		writeJSON(w, http.StatusOK, map[string]any{
			"result": "loyalty",
			"reason": loyaltyScanReason(step, card, cfg.LoyaltyStampGapMinutes),
			"loyalty": map[string]any{
				"step": step, "stamps": card.Stamps, "stampsNeeded": card.StampsNeeded, "reward": card.Reward,
				"status": card.Status, "travellerName": name, "withCoupon": visitCounted,
			},
		})
	}
	if err != nil {
		step := "qr_used"
		if errors.Is(err, postgres.ErrLoyaltyQRExpired) {
			step = "qr_expired"
		}
		card, _ := s.Store.OpenLoyaltyCard(ctx, v.ID, travellerID)
		respond(step, card, false)
		return
	}
	s.dealScanLimit.reset(limitKey)

	st, err := s.loyaltyStateFor(ctx, v.ID)
	if err != nil {
		storeErr(w, err)
		return
	}
	step, card, visitClaim, err := s.Store.ScanLoyalty(ctx, postgres.LoyaltyScan{
		VendorID: v.ID, TravellerID: travellerID, ScannedBy: staffID, Program: st.Program, Offered: st.Offered,
		Gap:       time.Duration(cfg.LoyaltyStampGapMinutes) * time.Minute,
		SameVisit: time.Duration(cfg.LoyaltySameVisitMinutes) * time.Minute,
		Now:       now, NewCardID: newID("lyc"),
	})
	if err != nil {
		storeErr(w, err)
		return
	}
	respond(step, card, visitClaim != nil)
	switch step {
	case domain.LoyaltyScanRewardEarned:
		s.pushLoyalty(context.WithoutCancel(ctx), travellerID, "Your reward is ready", card.Reward)
	case domain.LoyaltyScanStamped:
		s.pushLoyalty(context.WithoutCancel(ctx), travellerID, "Stamp added",
			fmt.Sprintf("%d of %d stamps", card.Stamps, card.StampsNeeded))
	}
}

func (s *Server) pushLoyalty(ctx context.Context, travellerID, title, body string) {
	if travellerID == "" {
		return
	}
	s.enqueue(ctx, bgjobs.UserPush{
		UserID: travellerID, Title: title, Body: body,
		Data: map[string]string{"type": "loyalty_stamp"},
	}, nil)
}

// ---- analytics ----

// loyaltyStampCard is the growth page's stamp card summary, or nil when
// the vendor has no loyalty card set up.
func (s *Server) loyaltyStampCard(ctx context.Context, vendorID string) (map[string]any, error) {
	p, err := s.Store.LoyaltyProgram(ctx, vendorID)
	if errors.Is(err, postgres.ErrNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	st, err := s.Store.LoyaltyStatsFor(ctx, vendorID, domain.ColomboMonthStart(time.Now()))
	if err != nil {
		return nil, err
	}
	buckets := []map[string]any{}
	for away := 0; away <= p.StampsNeeded; away++ {
		n := st.AwayCounts[away]
		if n == 0 {
			continue
		}
		label := fmt.Sprintf("%d stamps away", away)
		switch away {
		case 0:
			label = "Reward waiting"
		case 1:
			label = "1 stamp away"
		}
		buckets = append(buckets, map[string]any{"away": away, "count": n, "label": label})
	}
	return map[string]any{
		"reward": p.Reward, "stampsNeeded": p.StampsNeeded, "buckets": buckets,
		"totalHolders": st.Holders, "redeemedThisMonth": st.RewardsGivenThisMonth,
	}, nil
}
