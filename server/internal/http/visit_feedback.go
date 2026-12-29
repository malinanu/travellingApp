package httpapi

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/spotto/server/internal/auth"
	"github.com/spotto/server/internal/domain"
	"github.com/spotto/server/internal/store/postgres"
)

// Post-visit feedback (spec section 10). The app asks for pending visits
// on open, shows "How was [Vendor name]?" once per visit, and posts the
// answer or the dismissal. Vendors see what guests reported about their
// vibe; admins see the same plus the latest answers.

// handlePendingVisitFeedback lists the signed-in traveller's visits from
// the last 14 days, at least an hour old, not yet answered or dismissed.
func (s *Server) handlePendingVisitFeedback(w http.ResponseWriter, r *http.Request) {
	if !s.appConfig(r.Context()).FlagOn(domain.FlagPostVisitFeedback) {
		writeJSON(w, http.StatusOK, []domain.PendingVisitFeedback{})
		return
	}
	c := auth.FromContext(r.Context())
	list, err := s.Store.PendingVisitFeedback(r.Context(), c.Subject, time.Now(), 5)
	if err != nil {
		storeErr(w, err)
		return
	}
	if !s.appConfig(r.Context()).FlagOn(domain.FlagDealUsedQuestion) {
		for i := range list {
			list[i].DealClaimID, list[i].DealLabel = "", ""
		}
	}
	writeJSON(w, http.StatusOK, list)
}

type visitRefRequest struct {
	VisitKind string `json:"visitKind"`
	VisitRef  string `json:"visitRef"`
}

func (q *visitRefRequest) valid() bool {
	q.VisitKind = strings.TrimSpace(q.VisitKind)
	q.VisitRef = strings.TrimSpace(q.VisitRef)
	return (q.VisitKind == domain.VisitKindClaim || q.VisitKind == domain.VisitKindBooking) &&
		q.VisitRef != "" && len(q.VisitRef) <= 64
}

// saveVisitFeedback stores fb and writes the response. dealUsed is the
// card's "Did you use this deal?" answer (Deals 4/8); a dismissed card
// closes that question too.
func (s *Server) saveVisitFeedback(w http.ResponseWriter, r *http.Request, fb domain.VisitFeedback, status int, dealUsed *bool) {
	saved, err := s.Store.SaveVisitFeedback(r.Context(), fb, time.Now())
	switch {
	case errors.Is(err, postgres.ErrFeedbackDone):
		writeJSON(w, http.StatusConflict, map[string]string{
			"error": "You've already answered for this visit.",
			"code":  "feedback_done",
		})
		return
	case errors.Is(err, postgres.ErrNotFound):
		writeErr(w, http.StatusNotFound, "That visit can't be rated.")
		return
	case err != nil:
		storeErr(w, err)
		return
	}
	s.logVisitFeedbackEvent(r.Context(), saved) // engine_events.go
	if dealUsed != nil || saved.Dismissed {
		s.answerCardDealCheck(r.Context(), saved, dealUsed) // deal_used.go
	}
	writeJSON(w, status, saved)
}

// handleAnswerVisitFeedback stores the card's answers: the vibe, would
// they go back, and an optional 1-5 star rating.
func (s *Server) handleAnswerVisitFeedback(w http.ResponseWriter, r *http.Request) {
	c := auth.FromContext(r.Context())
	var req struct {
		visitRefRequest
		VibeAnswer  string  `json:"vibeAnswer"`
		WouldReturn *bool   `json:"wouldReturn"`
		Rating      *int    `json:"rating"`
		ModeID      *string `json:"modeId"`
		// DealUsed answers "Did you use this deal?" when the card asked
		// it (the visit's dealClaimId). Optional.
		DealUsed *bool `json:"dealUsed"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	if !req.valid() {
		writeErr(w, http.StatusBadRequest, "Say which visit this is about (a deal claim or a booking).")
		return
	}
	if _, ok := domain.VibeAnswerValue(req.VibeAnswer); !ok {
		writeErr(w, http.StatusBadRequest, "Choose whether it was quieter, as expected or livelier.")
		return
	}
	if req.WouldReturn == nil {
		writeErr(w, http.StatusBadRequest, "Say whether you'd go back.")
		return
	}
	if req.Rating != nil && (*req.Rating < 1 || *req.Rating > 5) {
		writeErr(w, http.StatusBadRequest, "Choose a rating from 1 to 5 stars.")
		return
	}
	var mode *string
	if req.ModeID != nil {
		if m := strings.TrimSpace(*req.ModeID); m != "" {
			if len(m) > 64 {
				writeErr(w, http.StatusBadRequest, "That vibe option isn't valid. Please pick one from the list.")
				return
			}
			mode = &m
		}
	}
	vibe := req.VibeAnswer
	s.saveVisitFeedback(w, r, domain.VisitFeedback{
		ID:          newID("pvf"),
		UserID:      c.Subject,
		ModeID:      mode,
		VisitKind:   req.VisitKind,
		VisitRef:    req.VisitRef,
		VibeAnswer:  &vibe,
		WouldReturn: req.WouldReturn,
		Rating:      req.Rating,
	}, http.StatusCreated, req.DealUsed)
}

// handleDismissVisitFeedback records that the traveller closed the card,
// so this visit isn't asked about again.
func (s *Server) handleDismissVisitFeedback(w http.ResponseWriter, r *http.Request) {
	c := auth.FromContext(r.Context())
	var req visitRefRequest
	if !readJSON(w, r, &req) {
		return
	}
	if !req.valid() {
		writeErr(w, http.StatusBadRequest, "Say which visit this is about (a deal claim or a booking).")
		return
	}
	s.saveVisitFeedback(w, r, domain.VisitFeedback{
		ID:        newID("pvf"),
		UserID:    c.Subject,
		VisitKind: req.VisitKind,
		VisitRef:  req.VisitRef,
		Dismissed: true,
	}, http.StatusOK, nil)
}

// vibeFeedbackResponse is what the vendor portal and admin panel show.
type vibeFeedbackResponse struct {
	domain.VibeFeedbackSummary
	MinAnswers int                          `json:"minAnswers"`
	Modes      []domain.VibeFeedbackSummary `json:"modes"`
	Recent     []domain.VisitFeedback       `json:"recent,omitempty"`
}

// handleVendorVibeFeedback shows a vendor what guests reported about their
// vibe: counts only, never who answered.
func (s *Server) handleVendorVibeFeedback(w http.ResponseWriter, r *http.Request) {
	v, ok := s.requireVendor(w, r)
	if !ok {
		return
	}
	total, modes, err := s.Store.VendorVibeFeedback(r.Context(), v.ID)
	if err != nil {
		storeErr(w, err)
		return
	}
	need := s.withGuestVibeMin(r.Context(), &total, modes)
	writeJSON(w, http.StatusOK, vibeFeedbackResponse{VibeFeedbackSummary: total, MinAnswers: need, Modes: modes})
}

// handleAdminVendorFeedback is the vendor's summary plus the latest
// answers, for the admin vendor detail. Read-only.
func (s *Server) handleAdminVendorFeedback(w http.ResponseWriter, r *http.Request) {
	vendorID := chi.URLParam(r, "id")
	total, modes, err := s.Store.VendorVibeFeedback(r.Context(), vendorID)
	if err != nil {
		storeErr(w, err)
		return
	}
	recent, err := s.Store.RecentVisitFeedback(r.Context(), vendorID, 50)
	if err != nil {
		storeErr(w, err)
		return
	}
	need := s.withGuestVibeMin(r.Context(), &total, modes)
	writeJSON(w, http.StatusOK, vibeFeedbackResponse{
		VibeFeedbackSummary: total, MinAnswers: need, Modes: modes, Recent: recent,
	})
}

// withGuestVibeMin marks the summaries ready from the admin-set number of
// answers (matching settings) and returns that number.
func (s *Server) withGuestVibeMin(ctx context.Context, total *domain.VibeFeedbackSummary, modes []domain.VibeFeedbackSummary) int {
	need := s.guestVibeMinAnswers(ctx)
	total.GuestEnergyReady = total.Answers >= need
	for i := range modes {
		modes[i].GuestEnergyReady = modes[i].Answers >= need
	}
	return need
}
