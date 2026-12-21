package httpapi

import (
	"context"
	"errors"
	"log"
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/spotto/server/internal/auth"
	"github.com/spotto/server/internal/brand"
	"github.com/spotto/server/internal/domain"
	"github.com/spotto/server/internal/mail"
	"github.com/spotto/server/internal/store/postgres"
)

// maxSuspendDays caps a suspension; anything longer is a ban.
const maxSuspendDays = 365

// moderationTarget loads the user an admin is about to suspend, ban or
// reinstate, refusing admins (their access is handled on Access control)
// and the acting admin's own account.
func (s *Server) moderationTarget(w http.ResponseWriter, r *http.Request) (domain.User, bool) {
	id := chi.URLParam(r, "id")
	u, err := s.Store.UserByID(r.Context(), id)
	if errors.Is(err, postgres.ErrNotFound) {
		writeErr(w, http.StatusNotFound, "user not found")
		return u, false
	}
	if err != nil {
		log.Printf("moderation target user=%s: %v", id, err)
		writeErr(w, http.StatusInternalServerError, "Couldn't load this user. Please try again.")
		return u, false
	}
	if c := auth.FromContext(r.Context()); c != nil && c.Subject == u.ID {
		writeErr(w, http.StatusBadRequest, "You can't change your own account status.")
		return u, false
	}
	if u.Role == domain.RoleAdmin {
		writeErr(w, http.StatusBadRequest, "Admin accounts are managed on Access control, not suspended here.")
		return u, false
	}
	return u, true
}

func (s *Server) actingAdminID(ctx context.Context) string {
	if c := auth.FromContext(ctx); c != nil {
		return c.Subject
	}
	return ""
}

// handleAdminSuspendUser blocks sign-in and posting until a date:
// {days, reason}. Every session ends at once.
func (s *Server) handleAdminSuspendUser(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Days   int    `json:"days"`
		Reason string `json:"reason"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	reason := sanitizeText(req.Reason, 500)
	if reason == "" {
		writeErr(w, http.StatusBadRequest, "Add a short reason.")
		return
	}
	if req.Days < 1 || req.Days > maxSuspendDays {
		writeErr(w, http.StatusBadRequest, "Suspend for 1 to 365 days. For longer, ban the account.")
		return
	}
	u, ok := s.moderationTarget(w, r)
	if !ok {
		return
	}
	until := time.Now().Add(time.Duration(req.Days) * 24 * time.Hour).UTC()
	if err := s.Store.SetUserAccountStatus(r.Context(), u.ID, domain.AccountSuspended, &until, reason, s.actingAdminID(r.Context())); err != nil {
		log.Printf("admin suspend user=%s: %v", u.ID, err)
		storeErr(w, err)
		return
	}
	s.logAdminAction(r.Context(), "user.suspend", "user", u.ID, map[string]any{
		"email": u.Email, "days": req.Days, "until": until, "reason": reason,
	})
	s.sendAccountStatusEmail(u, domain.AccountSuspended, &until)
	writeJSON(w, http.StatusOK, domain.AccountStanding{Status: domain.AccountSuspended, SuspendedUntil: &until, Reason: reason})
}

// handleAdminBanUser blocks the account for good: {reason, hideContent}.
// hideContent also hides their reviews and photos in the same step.
func (s *Server) handleAdminBanUser(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Reason      string `json:"reason"`
		HideContent bool   `json:"hideContent"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	reason := sanitizeText(req.Reason, 500)
	if reason == "" {
		writeErr(w, http.StatusBadRequest, "Add a short reason.")
		return
	}
	u, ok := s.moderationTarget(w, r)
	if !ok {
		return
	}
	if err := s.Store.SetUserAccountStatus(r.Context(), u.ID, domain.AccountBanned, nil, reason, s.actingAdminID(r.Context())); err != nil {
		log.Printf("admin ban user=%s: %v", u.ID, err)
		storeErr(w, err)
		return
	}
	meta := map[string]any{"email": u.Email, "reason": reason, "hideContent": req.HideContent}
	resp := map[string]any{"status": domain.AccountBanned}
	if req.HideContent {
		reviews, photos, err := s.Store.SetUserContentHidden(r.Context(), u.ID, true)
		if err != nil {
			// The ban itself stands; say so rather than report a failure.
			log.Printf("admin ban hide content user=%s: %v", u.ID, err)
			resp["contentError"] = "The account is banned, but hiding their posts failed. Use Hide posts to try again."
		} else {
			meta["reviewsHidden"], meta["photosHidden"] = reviews, photos
			resp["reviewsHidden"], resp["photosHidden"] = reviews, photos
		}
	}
	s.logAdminAction(r.Context(), "user.ban", "user", u.ID, meta)
	s.sendAccountStatusEmail(u, domain.AccountBanned, nil)
	writeJSON(w, http.StatusOK, resp)
}

// handleAdminReinstateUser makes a suspended or banned account active again:
// {reason, showContent}. showContent brings back posts hidden earlier.
func (s *Server) handleAdminReinstateUser(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Reason      string `json:"reason"`
		ShowContent bool   `json:"showContent"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	reason := sanitizeText(req.Reason, 500)
	if reason == "" {
		writeErr(w, http.StatusBadRequest, "Add a short reason.")
		return
	}
	u, ok := s.moderationTarget(w, r)
	if !ok {
		return
	}
	before, err := s.Store.UserAccountStanding(r.Context(), u.ID)
	if err != nil {
		storeErr(w, err)
		return
	}
	if err := s.Store.SetUserAccountStatus(r.Context(), u.ID, domain.AccountActive, nil, "", s.actingAdminID(r.Context())); err != nil {
		log.Printf("admin reinstate user=%s: %v", u.ID, err)
		storeErr(w, err)
		return
	}
	meta := map[string]any{"email": u.Email, "reason": reason, "previousStatus": before.Status}
	resp := map[string]any{"status": domain.AccountActive}
	if req.ShowContent {
		reviews, photos, err := s.Store.SetUserContentHidden(r.Context(), u.ID, false)
		if err != nil {
			log.Printf("admin reinstate show content user=%s: %v", u.ID, err)
			resp["contentError"] = "The account is active again, but showing their posts failed. Use Show posts to try again."
		} else {
			meta["reviewsShown"], meta["photosShown"] = reviews, photos
			resp["reviewsShown"], resp["photosShown"] = reviews, photos
		}
	}
	s.logAdminAction(r.Context(), "user.reinstate", "user", u.ID, meta)
	if before.Status != domain.AccountActive {
		s.sendAccountStatusEmail(u, domain.AccountActive, nil)
	}
	writeJSON(w, http.StatusOK, resp)
}

// handleAdminSetUserContentHidden hides or shows everything a user posted
// publicly (reviews and their photos): {hidden, reason}.
func (s *Server) handleAdminSetUserContentHidden(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Hidden bool   `json:"hidden"`
		Reason string `json:"reason"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	reason := sanitizeText(req.Reason, 500)
	if reason == "" {
		writeErr(w, http.StatusBadRequest, "Add a short reason.")
		return
	}
	u, ok := s.moderationTarget(w, r)
	if !ok {
		return
	}
	reviews, photos, err := s.Store.SetUserContentHidden(r.Context(), u.ID, req.Hidden)
	if err != nil {
		log.Printf("admin content visibility user=%s hidden=%v: %v", u.ID, req.Hidden, err)
		writeErr(w, http.StatusInternalServerError, "Couldn't change this user's posts. Nothing was changed; please try again.")
		return
	}
	action := "user.show_content"
	if req.Hidden {
		action = "user.hide_content"
	}
	s.logAdminAction(r.Context(), action, "user", u.ID, map[string]any{
		"email": u.Email, "reason": reason, "reviews": reviews, "photos": photos,
	})
	writeJSON(w, http.StatusOK, map[string]any{"hidden": req.Hidden, "reviews": reviews, "photos": photos})
}

// sendAccountStatusEmail tells the account holder what changed. Best effort,
// in the background; the reason an admin typed is internal and not sent.
func (s *Server) sendAccountStatusEmail(u domain.User, status domain.AccountStatus, until *time.Time) {
	if s.Mail == nil || !s.Mail.Enabled() || u.Email == "" {
		return
	}
	var subject string
	var e mail.Email
	switch status {
	case domain.AccountSuspended:
		subject = "Your " + brand.Name + " account is suspended"
		when := "for now"
		if until != nil {
			when = "until " + until.UTC().Format("2 January 2006")
		}
		e = mail.Email{
			Preheader: "You can't sign in or post " + when + ".",
			Title:     "Your account is suspended",
			Intro: []string{
				"We've suspended your " + brand.Name + " account " + when + " because of activity that breaks our community rules.",
				"You can't sign in or post during this time. After that date you can sign in again as usual.",
			},
		}
	case domain.AccountBanned:
		subject = "Your " + brand.Name + " account has been closed"
		e = mail.Email{
			Preheader: "Your account can no longer be used.",
			Title:     "Your account has been closed",
			Intro:     []string{"We've closed your " + brand.Name + " account because of activity that breaks our community rules. You can no longer sign in."},
		}
	default:
		subject = "Your " + brand.Name + " account is active again"
		e = mail.Email{
			Preheader: "You can sign in again.",
			Title:     "Your account is active again",
			Intro:     []string{"Your " + brand.Name + " account is active again. You can sign in and use it as usual."},
		}
	}
	if status != domain.AccountActive {
		e.Note = "If you think this is a mistake, reply to this email and our team will look at it."
	}
	e.Footer = "You're receiving this because it's about your " + brand.Name + " account."
	body := renderEmail(e)
	to := u.Email
	s.Jobs.Enqueue(func() {
		if err := s.Mail.Send(to, subject, body); err != nil {
			log.Printf("account status email user=%s status=%s: %v", u.ID, status, err)
		}
	})
}
