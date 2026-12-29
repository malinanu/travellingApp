package httpapi

// Just-now overrides and the offer to make one permanent (Matching &
// Onboarding Spec, section 9). internal/overridememory holds the rule.
//
//   POST /me/override-events               {session_id, overrides: [{key, value}]}
//   GET  /me/override-suggestion           {suggestion: null | {key, value, current, sessions, of}}
//   POST /me/override-suggestion/accept    {key, value}  -> the updated match profile
//   POST /me/override-suggestion/decline   {key}         -> snoozed 30 days

import (
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/spotto/server/internal/auth"
	"github.com/spotto/server/internal/matchprofile"
	"github.com/spotto/server/internal/overridememory"
	"github.com/spotto/server/internal/store/postgres"
)

type overrideEventsRequest struct {
	SessionID string                    `json:"session_id"`
	Overrides []overridememory.Override `json:"overrides"`
}

func (s *Server) handlePostOverrideEvents(w http.ResponseWriter, r *http.Request) {
	c := auth.FromContext(r.Context())
	var req overrideEventsRequest
	if !readJSON(w, r, &req) {
		return
	}
	if !overridememory.ValidSessionID(req.SessionID) {
		writeErr(w, http.StatusBadRequest, "The session id must be 8 to 64 letters, digits, - or _.")
		return
	}
	if len(req.Overrides) > overridememory.MaxPerPost {
		writeErr(w, http.StatusBadRequest, fmt.Sprintf("Send at most %d overrides in one report.", overridememory.MaxPerPost))
		return
	}
	clean := make([]overridememory.Override, 0, len(req.Overrides))
	for _, o := range req.Overrides {
		v, err := overridememory.Validate(o)
		if err != nil {
			writeErr(w, http.StatusBadRequest, validationSentence(err))
			return
		}
		clean = append(clean, v)
	}
	if err := s.Store.RecordOverrideEvents(r.Context(), c.Subject, req.SessionID, clean); err != nil {
		storeErr(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleGetOverrideSuggestion(w http.ResponseWriter, r *http.Request) {
	c := auth.FromContext(r.Context())
	profile := matchprofile.Defaults()
	row, err := s.Store.MatchProfile(r.Context(), c.Subject)
	switch {
	case err == nil:
		profile = row.Profile
	case !errors.Is(err, postgres.ErrNotFound):
		storeErr(w, err)
		return
	}
	events, err := s.Store.RecentOverrideEvents(r.Context(), c.Subject, overridememory.WindowSessions)
	if err != nil {
		storeErr(w, err)
		return
	}
	snoozes, err := s.Store.OverrideSnoozes(r.Context(), c.Subject)
	if err != nil {
		storeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"suggestion": overridememory.Suggest(events, profile, snoozes, time.Now()),
	})
}

func (s *Server) handleAcceptOverrideSuggestion(w http.ResponseWriter, r *http.Request) {
	c := auth.FromContext(r.Context())
	var o overridememory.Override
	if !readJSON(w, r, &o) {
		return
	}
	if _, err := overridememory.Validate(o); err != nil {
		writeErr(w, http.StatusBadRequest, validationSentence(err))
		return
	}
	row, err := s.Store.UpdateMatchProfile(r.Context(), c.Subject, false,
		func(prev *matchprofile.Profile) (matchprofile.Profile, error) {
			u, err := overridememory.AcceptUpdate(prev, o)
			if err != nil {
				return matchprofile.Profile{}, err
			}
			return matchprofile.Apply(prev, u)
		})
	if errors.Is(err, overridememory.ErrInvalid) || errors.Is(err, matchprofile.ErrInvalid) {
		writeErr(w, http.StatusBadRequest, validationSentence(err))
		return
	}
	if err != nil {
		storeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, newMatchProfileResponse(row.Profile, true, row.OnboardingCompletedAt, &row.UpdatedAt))
}

func (s *Server) handleDeclineOverrideSuggestion(w http.ResponseWriter, r *http.Request) {
	c := auth.FromContext(r.Context())
	var req struct {
		Key string `json:"key"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	valid := false
	for _, k := range overridememory.Keys {
		if k == req.Key {
			valid = true
		}
	}
	if !valid {
		writeErr(w, http.StatusBadRequest, "That suggestion key isn't recognised.")
		return
	}
	if err := s.Store.SnoozeOverrideSuggestion(r.Context(), c.Subject, req.Key,
		time.Now().Add(overridememory.SnoozeFor)); err != nil {
		storeErr(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// validationSentence turns an overridememory or matchprofile validation
// error ("invalid override: <what>") into the plain sentence after the
// prefix; those messages are written to be shown.
func validationSentence(err error) string {
	msg := err.Error()
	for _, prefix := range []error{overridememory.ErrInvalid, matchprofile.ErrInvalid} {
		msg = strings.TrimPrefix(msg, prefix.Error()+": ")
	}
	return asSentence(msg)
}
