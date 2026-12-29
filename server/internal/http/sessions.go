package httpapi

import (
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

// refreshReuseGrace is how soon after a rotation the replaced refresh token
// may turn up again without being treated as stolen — two tabs or retries
// refreshing at the same moment send the same token.
const refreshReuseGrace = time.Minute

// msgSessionEnded answers every refresh that can't go on. It doesn't say
// whether the token was unknown, reused, revoked or expired.
const msgSessionEnded = "Your session has ended. Please sign in again."

// sessionClient is which client a sign-in came from, from the
// X-Spotto-Client header the app and both web apps send. Anything else
// (older app builds included) counts as the app.
func sessionClient(r *http.Request) string {
	switch c := r.Header.Get("X-Spotto-Client"); c {
	case "admin", "vendor":
		return c
	}
	return "app"
}

// deviceLabel is a short human description of the signing-in device, shown
// to admins on the Users page.
func deviceLabel(r *http.Request) string {
	label := strings.TrimSpace(r.Header.Get("X-Spotto-Device"))
	if label == "" {
		label = strings.TrimSpace(r.UserAgent())
	}
	return sanitizeText(label, 120)
}

// startSession signs u in on this device: it records a user_sessions row and
// returns a short-lived access token plus the refresh token that keeps the
// device signed in.
func (s *Server) startSession(r *http.Request, u domain.User) (access, refresh string, err error) {
	// A suspended or banned account gets no session, whichever way it signs
	// in (password, 2FA, Google, Apple, code exchange, upgrade).
	if err := s.ensureAccountActive(r.Context(), u.ID); err != nil {
		return "", "", err
	}
	refresh, hash, err := auth.NewRefreshToken()
	if err != nil {
		return "", "", err
	}
	client := sessionClient(r)
	sess := domain.Session{
		ID:          newID("ses"),
		UserID:      u.ID,
		Client:      client,
		DeviceLabel: deviceLabel(r),
		ExpiresAt:   time.Now().Add(auth.SessionIdleLimit(client)),
	}
	if err := s.Store.CreateSession(r.Context(), sess, hash); err != nil {
		return "", "", err
	}
	s.alertNewSignIn(r, u, sess) // email_lifecycle_send.go: new device sign-in email
	if r.Header.Get("X-Spotto-Client") == "" && u.Role == domain.RoleTraveller {
		// An app build from before sessions: it ignores the refresh token, so
		// give it the old 24h access token rather than signing it out hourly.
		// Only travellers: the web portals always send the header, so a
		// vendor or admin asking for a 24h token is not an old app.
		access, err = s.Tokens.IssueLegacy(u, sess.ID)
	} else {
		access, err = s.Tokens.IssueForSession(u, sess.ID)
	}
	if err != nil {
		return "", "", err
	}
	return access, refresh, nil
}

type refreshReq struct {
	RefreshToken string `json:"refreshToken"`
}

// handleRefresh trades a refresh token for a new access token and a new
// refresh token; the old refresh token stops working.
func (s *Server) handleRefresh(w http.ResponseWriter, r *http.Request) {
	var req refreshReq
	if !readJSON(w, r, &req) {
		return
	}
	if req.RefreshToken == "" {
		writeErr(w, http.StatusBadRequest, "The refresh token is missing. Please sign in again.")
		return
	}
	ctx := r.Context()
	hash := auth.HashRefreshToken(req.RefreshToken)
	sess, err := s.Store.SessionByRefreshHash(ctx, hash)
	if errors.Is(err, postgres.ErrNotFound) {
		s.rejectReplacedRefresh(w, r, hash)
		return
	}
	if err != nil {
		writeInternalErr(w, err, "refresh: look up session by refresh token")
		return
	}
	if sess.RevokedAt != nil || time.Now().After(sess.ExpiresAt) {
		writeErr(w, http.StatusUnauthorized, msgSessionEnded)
		return
	}
	u, err := s.Store.UserByID(ctx, sess.UserID)
	if err != nil {
		if !errors.Is(err, postgres.ErrNotFound) {
			log.Printf("refresh: load user session=%s user=%s: %v", sess.ID, sess.UserID, err)
		}
		writeErr(w, http.StatusUnauthorized, msgSessionEnded)
		return
	}
	// Suspending revokes sessions already, so this only catches a session
	// that slipped through (e.g. created in the same instant).
	if err := s.ensureAccountActive(ctx, u.ID); err != nil {
		s.writeSessionStartErr(w, err, "Couldn't refresh your session. Please try again.")
		return
	}
	newRefresh, newHash, err := auth.NewRefreshToken()
	if err != nil {
		writeInternalErr(w, err, "refresh: new refresh token session="+sess.ID)
		return
	}
	ok, err := s.Store.RotateSession(ctx, sess.ID, hash, newHash, time.Now().Add(auth.SessionIdleLimit(sess.Client)))
	if err != nil {
		writeInternalErr(w, err, "refresh: rotate session="+sess.ID)
		return
	}
	if !ok {
		// Another request rotated (or ended) it between the lookup and now.
		writeErr(w, http.StatusUnauthorized, msgSessionEnded)
		return
	}
	access, err := s.Tokens.IssueForSession(u, sess.ID)
	if err != nil {
		writeInternalErr(w, err, "refresh: issue access token session="+sess.ID)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"token": access, "refreshToken": newRefresh})
}

// rejectReplacedRefresh answers a refresh token that isn't any session's
// current one. If it's one a session recently replaced, that's two requests
// racing; if it was replaced longer ago, someone is replaying an old token,
// so that session is ended.
func (s *Server) rejectReplacedRefresh(w http.ResponseWriter, r *http.Request, hash string) {
	sess, err := s.Store.SessionByPreviousHash(r.Context(), hash)
	if err != nil && !errors.Is(err, postgres.ErrNotFound) {
		log.Printf("refresh: look up replaced refresh token: %v", err)
	}
	if err == nil && sess.RevokedAt == nil && (sess.RotatedAt == nil || time.Since(*sess.RotatedAt) > refreshReuseGrace) {
		if err := s.Store.RevokeSession(r.Context(), sess.ID); err != nil {
			log.Printf("refresh: revoke replayed session=%s: %v", sess.ID, err)
		} else {
			log.Printf("refresh: old refresh token replayed, ended session=%s user=%s", sess.ID, sess.UserID)
		}
	}
	writeErr(w, http.StatusUnauthorized, msgSessionEnded)
}

// handleLogout ends the session a refresh token belongs to. Always succeeds,
// so signing out never gets stuck on a bad or already-ended token.
func (s *Server) handleLogout(w http.ResponseWriter, r *http.Request) {
	var req refreshReq
	if !readJSON(w, r, &req) {
		return
	}
	if req.RefreshToken != "" {
		sess, err := s.Store.SessionByRefreshHash(r.Context(), auth.HashRefreshToken(req.RefreshToken))
		if err != nil && !errors.Is(err, postgres.ErrNotFound) {
			log.Printf("logout: look up session by refresh token: %v", err)
		}
		if err == nil {
			if err := s.Store.RevokeSession(r.Context(), sess.ID); err != nil {
				log.Printf("logout: revoke session=%s: %v", sess.ID, err)
			}
		}
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

// handleSessionUpgrade gives a device still holding an access token from
// before sessions existed a refresh token, so this deploy doesn't sign
// anyone out.
func (s *Server) handleSessionUpgrade(w http.ResponseWriter, r *http.Request) {
	c := auth.FromContext(r.Context())
	if c.SessionID != "" {
		writeErr(w, http.StatusConflict, "This sign-in already has a session, so there's nothing to upgrade.")
		return
	}
	u, err := s.Store.UserByID(r.Context(), c.Subject)
	if err != nil {
		storeErr(w, err)
		return
	}
	access, refresh, err := s.startSession(r, u)
	if err != nil {
		s.writeSessionStartErr(w, err, "Couldn't start a session. Please try again.")
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"token": access, "refreshToken": refresh})
}

// keepOnlyThisSession ends every other session after a credential change
// (password change, 2FA disable) and re-issues this device's access token
// for its bumped token_version. Devices signed in before sessions existed
// have no session to keep, so they get a plain token and all sessions end.
func (s *Server) keepOnlyThisSession(r *http.Request, u domain.User) (string, error) {
	c := auth.FromContext(r.Context())
	if _, err := s.Store.RevokeOtherUserSessions(r.Context(), u.ID, c.SessionID); err != nil {
		return "", err
	}
	if r.Header.Get("X-Spotto-Client") == "" && u.Role == domain.RoleTraveller {
		return s.Tokens.IssueLegacy(u, c.SessionID) // see startSession
	}
	return s.Tokens.IssueForSession(u, c.SessionID)
}

// handleGetMySessions lists the caller's active sessions, marking their current session.
func (s *Server) handleGetMySessions(w http.ResponseWriter, r *http.Request) {
	c := auth.FromContext(r.Context())
	sessions, err := s.Store.ActiveUserSessions(r.Context(), c.Subject)
	if err != nil {
		storeErr(w, err)
		return
	}
	type sessionItem struct {
		domain.Session
		IsCurrent      bool `json:"isCurrent"`
		IsCurrentSnake bool `json:"is_current"`
	}
	out := make([]sessionItem, 0, len(sessions))
	for _, sess := range sessions {
		cur := sess.ID == c.SessionID
		out = append(out, sessionItem{
			Session:        sess,
			IsCurrent:      cur,
			IsCurrentSnake: cur,
		})
	}
	writeJSON(w, http.StatusOK, out)
}

// handleDeleteMySession revokes one of the caller's active sessions by id.
func (s *Server) handleDeleteMySession(w http.ResponseWriter, r *http.Request) {
	c := auth.FromContext(r.Context())
	id := chi.URLParam(r, "id")
	if id == "" {
		writeErr(w, http.StatusBadRequest, "Choose which session to sign out.")
		return
	}
	if err := s.Store.RevokeUserSession(r.Context(), c.Subject, id); err != nil {
		storeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}
