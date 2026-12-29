package httpapi

// GET/PUT /me/match-profile: the locals onboarding answers (U1–U7) and the
// UserProfile matching uses (Matching & Onboarding Spec sections 2 and 4).
// internal/matchprofile does the work: ID filtering, the skip defaults,
// the slider formula and the completion percentage are all computed here
// on save, never trusted from the app.

import (
	"errors"
	"net/http"
	"time"

	"github.com/spotto/server/internal/auth"
	"github.com/spotto/server/internal/matchprofile"
	"github.com/spotto/server/internal/store/postgres"
)

type matchProfileResponse struct {
	matchprofile.Profile
	// Exists is false until the first save; the body then holds the
	// skip-everything defaults so the app always has a working profile.
	Exists                bool       `json:"exists"`
	OnboardingCompletedAt *time.Time `json:"onboarding_completed_at"`
	UpdatedAt             *time.Time `json:"updated_at"`
	// VibeWords are the three U8 summary words for the sliders.
	VibeWords map[string]string `json:"vibe_words"`
}

func newMatchProfileResponse(p matchprofile.Profile, exists bool, completed *time.Time, updated *time.Time) matchProfileResponse {
	return matchProfileResponse{
		Profile:               p,
		Exists:                exists,
		OnboardingCompletedAt: completed,
		UpdatedAt:             updated,
		VibeWords: map[string]string{
			"energy": matchprofile.SliderWord("energy", p.Energy),
			"style":  matchprofile.SliderWord("style", p.Style),
			"crowd":  matchprofile.SliderWord("crowd", p.Crowd),
		},
	}
}

func (s *Server) handleGetMatchProfile(w http.ResponseWriter, r *http.Request) {
	c := auth.FromContext(r.Context())
	row, err := s.Store.MatchProfile(r.Context(), c.Subject)
	if errors.Is(err, postgres.ErrNotFound) {
		writeJSON(w, http.StatusOK, newMatchProfileResponse(matchprofile.Defaults(), false, nil, nil))
		return
	}
	if err != nil {
		storeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, newMatchProfileResponse(row.Profile, true, row.OnboardingCompletedAt, &row.UpdatedAt))
}

func (s *Server) handlePutMatchProfile(w http.ResponseWriter, r *http.Request) {
	c := auth.FromContext(r.Context())
	var u matchprofile.Update
	if !readJSON(w, r, &u) {
		return
	}
	row, err := s.Store.UpdateMatchProfile(r.Context(), c.Subject, u.Complete,
		func(prev *matchprofile.Profile) (matchprofile.Profile, error) { return matchprofile.Apply(prev, u) })
	if errors.Is(err, matchprofile.ErrInvalid) {
		writeErr(w, http.StatusBadRequest, validationSentence(err))
		return
	}
	if err != nil {
		storeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, newMatchProfileResponse(row.Profile, true, row.OnboardingCompletedAt, &row.UpdatedAt))
}
