package httpapi

// Deals 4/8: "Did you use this deal?"
//
// Later the same day a coupon is claimed the app asks the customer one
// question, even if staff scanned it. When the visit also gets the
// post-visit feedback card (a scanned coupon, or a booking that came with
// a deal), the question rides inside that card (PendingVisitFeedback's
// dealClaimId, answered with the card's dealUsed), so the customer gets
// one prompt. Otherwise GET /me/deal-checks/pending lists the coupons to
// ask about on their own.
//
// The answer is the customer's word (claims.confirmed_by_customer), kept
// apart from the staff scan: it never blocks or gives the discount, and it
// never counts as a scanned visit (Store.ScannedVisits counts staff scans
// only). Vendors see it as its own number.

import (
	"context"
	"errors"
	"log"
	"net/http"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/spotto/server/internal/auth"
	"github.com/spotto/server/internal/domain"
	"github.com/spotto/server/internal/store/postgres"
)

// dealUsedAsk is when a coupon is asked about on its own, from
// DEAL_USED_ASK_DELAY_MINUTES (default 120) after the claim, or at its
// window's end up to DEAL_USED_ASK_MAX_WAIT_MINUTES (default 240).
func dealUsedAsk() domain.DealUsedAsk {
	delay := envIntInRange("DEAL_USED_ASK_DELAY_MINUTES", int(domain.DealUsedAskDelayDefault/time.Minute), 0, 24*60)
	wait := envIntInRange("DEAL_USED_ASK_MAX_WAIT_MINUTES", int(domain.DealUsedAskMaxWaitDefault/time.Minute), 0, 24*60)
	if wait < delay {
		wait = delay
	}
	return domain.DealUsedAsk{Delay: time.Duration(delay) * time.Minute, MaxWait: time.Duration(wait) * time.Minute}
}

func (s *Server) registerDealUsedRoutes(r chi.Router) {
	r.Get("/me/deal-checks/pending", s.handlePendingDealChecks)
	r.Post("/me/deal-checks", s.handleAnswerDealCheck)
	r.Post("/me/deal-checks/dismiss", s.handleDismissDealCheck)
}

// handlePendingDealChecks lists the signed-in traveller's coupons to ask
// "Did you use this deal?" about on their own (empty with the flag off).
func (s *Server) handlePendingDealChecks(w http.ResponseWriter, r *http.Request) {
	cfg := s.appConfig(r.Context())
	if !cfg.FlagOn(domain.FlagDealUsedQuestion) {
		writeJSON(w, http.StatusOK, []domain.PendingDealCheck{})
		return
	}
	c := auth.FromContext(r.Context())
	list, err := s.Store.PendingDealChecks(r.Context(), c.Subject, time.Now(), dealUsedAsk(),
		cfg.FlagOn(domain.FlagPostVisitFeedback), 3)
	if err != nil {
		storeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, list)
}

// handleAnswerDealCheck: POST /me/deal-checks {claimId, used}.
func (s *Server) handleAnswerDealCheck(w http.ResponseWriter, r *http.Request) {
	var req struct {
		ClaimID string `json:"claimId"`
		Used    *bool  `json:"used"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	if req.Used == nil {
		writeErr(w, http.StatusBadRequest, "Say whether the deal was used (true or false).")
		return
	}
	s.answerDealCheck(w, r, req.ClaimID, req.Used)
}

// handleDismissDealCheck: POST /me/deal-checks/dismiss {claimId}. The
// question was closed, so this coupon isn't asked about again.
func (s *Server) handleDismissDealCheck(w http.ResponseWriter, r *http.Request) {
	var req struct {
		ClaimID string `json:"claimId"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	s.answerDealCheck(w, r, req.ClaimID, nil)
}

func (s *Server) answerDealCheck(w http.ResponseWriter, r *http.Request, claimID string, used *bool) {
	claimID = strings.TrimSpace(claimID)
	if claimID == "" || len(claimID) > 64 {
		writeErr(w, http.StatusBadRequest, "The coupon ID is missing or too long.")
		return
	}
	c := auth.FromContext(r.Context())
	claim, err := s.Store.AnswerDealUsed(r.Context(), c.Subject, claimID, used, time.Now())
	switch {
	case errors.Is(err, postgres.ErrDealAsked):
		writeJSON(w, http.StatusConflict, map[string]string{
			"error":     "You've already answered for this deal.",
			"code":      "deal_check_done",
			"requestId": w.Header().Get(requestIDHeader),
		})
		return
	case errors.Is(err, postgres.ErrNotFound):
		writeErr(w, http.StatusNotFound, "That coupon can't be asked about.")
		return
	case err != nil:
		storeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"claimId":             claim.ID,
		"confirmedByCustomer": claim.ConfirmedByCustomer,
		"customerAskedAt":     claim.CustomerAskedAt,
	})
}

// answerCardDealCheck stores the "Did you use this deal?" answer that came
// with a post-visit card (used; nil when the card was closed) on the
// visit's coupon, if it has one still to ask. Best effort: the card's own
// answer is already saved.
func (s *Server) answerCardDealCheck(ctx context.Context, fb domain.VisitFeedback, used *bool) {
	ctx = context.WithoutCancel(ctx)
	claimID, err := s.Store.VisitDealClaimID(ctx, fb.VisitKind, fb.VisitRef)
	if err != nil {
		log.Printf("deal check from card: find coupon for visit kind=%s ref=%s: %v", fb.VisitKind, fb.VisitRef, err)
		return
	}
	if claimID == "" {
		return
	}
	if _, err := s.Store.AnswerDealUsed(ctx, fb.UserID, claimID, used, time.Now()); err != nil &&
		!errors.Is(err, postgres.ErrDealAsked) && !errors.Is(err, postgres.ErrNotFound) {
		log.Printf("deal check from card: save answer claim=%s: %v", claimID, err)
	}
}
