package httpapi

import (
	"errors"
	"log"
	"net/http"

	"github.com/spotto/server/internal/auth"
	"github.com/spotto/server/internal/domain"
	"github.com/spotto/server/internal/store/postgres"
)

// msgWrongTOTPCode is the one answer for any failed two-step code, so it
// never says whether the code, the setup or the server was the problem.
const msgWrongTOTPCode = "That code is wrong or has expired. Check your authenticator app and try again."

// handleTwoFactorLoginVerify completes a login that returned
// {twoFactorRequired: true}: verifies the code against the pending user's
// active secret and, on success, issues a normal session token.
func (s *Server) handleTwoFactorLoginVerify(w http.ResponseWriter, r *http.Request) {
	var req struct {
		TwoFactorToken string `json:"twoFactorToken"`
		Code           string `json:"code"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	userID, err := s.Tokens.VerifyTwoFactorPending(req.TwoFactorToken)
	if err != nil {
		writeErr(w, http.StatusUnauthorized, "That sign-in has expired. Please sign in again.")
		return
	}
	limitKey := clientIP(r) + ":" + userID
	if !s.totpLimit.allow(limitKey) {
		writeTooManyRequests(w)
		return
	}
	u, err := s.Store.UserByID(r.Context(), userID)
	if errors.Is(err, postgres.ErrNotFound) {
		// The account was removed after the password step; say only that
		// the sign-in is over.
		writeErr(w, http.StatusUnauthorized, "That sign-in has expired. Please sign in again.")
		return
	}
	if err != nil {
		writeInternalErr(w, err, "2fa login: load user "+userID)
		return
	}
	secret, err := auth.DecryptSecret(s.TOTPKey, u.TOTPSecret)
	if err != nil {
		// A secret we can't decrypt is a server problem (wrong or rotated
		// TOTP key), not a wrong code: log it so it can be found.
		log.Printf("2fa login: decrypt stored secret user=%s: %v", u.ID, err)
	}
	if err != nil || !auth.ValidateTOTP(secret, req.Code) {
		s.totpLimit.recordFailure(limitKey)
		writeErr(w, http.StatusUnauthorized, msgWrongTOTPCode)
		return
	}
	s.totpLimit.reset(limitKey)
	token, refresh, err := s.startSession(r, u)
	if err != nil {
		s.writeSessionStartErr(w, err, "Couldn't finish signing you in. Please try again.")
		return
	}
	u.AvatarURL = s.signMediaPath(u.AvatarURL)
	writeJSON(w, http.StatusOK, authResp{Token: token, RefreshToken: refresh, User: u})
}

// handleTwoFactorSetup generates a new pending secret + otpauth:// URL for
// QR rendering. Not active until confirmed via handleTwoFactorEnable.
func (s *Server) handleTwoFactorSetup(w http.ResponseWriter, r *http.Request) {
	c := auth.FromContext(r.Context())
	u, err := s.Store.UserByID(r.Context(), c.Subject)
	if err != nil {
		storeErr(w, err)
		return
	}
	secret, otpauthURL, err := auth.GenerateTOTPSecret(u.Email)
	if err != nil {
		writeInternalErr(w, err, "2fa setup: generate secret user="+u.ID)
		return
	}
	encrypted, err := auth.EncryptSecret(s.TOTPKey, secret)
	if err != nil {
		writeInternalErr(w, err, "2fa setup: encrypt secret user="+u.ID)
		return
	}
	if err := s.Store.SetUserTOTPPending(r.Context(), u.ID, encrypted); err != nil {
		writeInternalErr(w, err, "2fa setup: save pending secret user="+u.ID)
		return
	}
	// The client only ever sees the plaintext secret/otpauthUrl for QR
	// rendering at setup time â€” nothing plaintext is ever persisted.
	writeJSON(w, http.StatusOK, map[string]string{"secret": secret, "otpauthUrl": otpauthURL})
}

// handleTwoFactorEnable confirms setup: verifies a code against the pending
// secret and promotes it to active.
func (s *Server) handleTwoFactorEnable(w http.ResponseWriter, r *http.Request) {
	c := auth.FromContext(r.Context())
	u, err := s.Store.UserByID(r.Context(), c.Subject)
	if err != nil {
		storeErr(w, err)
		return
	}
	var req struct {
		Code string `json:"code"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	if u.TOTPPendingSecret == "" {
		writeErr(w, http.StatusBadRequest, "Start two-step sign-in setup first, then enter the code from your authenticator app.")
		return
	}
	pendingSecret, err := auth.DecryptSecret(s.TOTPKey, u.TOTPPendingSecret)
	if err != nil {
		log.Printf("2fa enable: decrypt pending secret user=%s: %v", u.ID, err)
	}
	if err != nil || !auth.ValidateTOTP(pendingSecret, req.Code) {
		writeErr(w, http.StatusUnauthorized, msgWrongTOTPCode)
		return
	}
	// u.TOTPPendingSecret is already encrypted â€” EnableUserTOTP just moves
	// it from the pending column to the active one, no re-encryption needed.
	if err := s.Store.EnableUserTOTP(r.Context(), u.ID, u.TOTPPendingSecret); err != nil {
		writeInternalErr(w, err, "2fa enable: save user="+u.ID)
		return
	}
	if u.Role == domain.RoleAdmin {
		s.logAdminAction(r.Context(), "admin.2fa_enabled", "user", u.ID, nil)
	}
	writeJSON(w, http.StatusOK, map[string]bool{"enabled": true})
}

// handleTwoFactorDisable requires the current code as proof of possession.
func (s *Server) handleTwoFactorDisable(w http.ResponseWriter, r *http.Request) {
	c := auth.FromContext(r.Context())
	u, err := s.Store.UserByID(r.Context(), c.Subject)
	if err != nil {
		storeErr(w, err)
		return
	}
	if s.AdminRequire2FA && u.Role == domain.RoleAdmin {
		writeJSON(w, http.StatusConflict, map[string]string{
			"error": "Admin accounts must keep two-step sign-in on. If you lost your phone, ask a super-admin to reset it.",
			"code":  "admin_2fa_required",
		})
		return
	}
	var req struct {
		Code string `json:"code"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	limitKey := clientIP(r) + ":" + u.ID
	if !s.totpLimit.allow(limitKey) {
		writeTooManyRequests(w)
		return
	}
	secret, err := auth.DecryptSecret(s.TOTPKey, u.TOTPSecret)
	if u.TOTPEnabled && err != nil {
		log.Printf("2fa disable: decrypt stored secret user=%s: %v", u.ID, err)
	}
	if !u.TOTPEnabled || err != nil || !auth.ValidateTOTP(secret, req.Code) {
		s.totpLimit.recordFailure(limitKey)
		writeErr(w, http.StatusUnauthorized, msgWrongTOTPCode)
		return
	}
	s.totpLimit.reset(limitKey)
	if err := s.Store.DisableUserTOTP(r.Context(), u.ID); err != nil {
		writeInternalErr(w, err, "2fa disable: save user="+u.ID)
		return
	}
	// DisableUserTOTP just bumped token_version â€” mirror that locally and
	// re-issue a token so this same session (which just proved possession
	// via a valid code) isn't immediately logged out by its own action.
	if u.Role == domain.RoleAdmin {
		s.logAdminAction(r.Context(), "admin.2fa_disabled", "user", u.ID, nil)
	}
	u.TOTPEnabled = false
	u.TokenVersion++
	token, err := s.keepOnlyThisSession(r, u)
	if err != nil {
		writeInternalErr(w, err, "2fa disable: end other sessions user="+u.ID)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"enabled": false, "token": token})
}
