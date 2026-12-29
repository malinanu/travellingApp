package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/spotto/server/internal/domain"
	"github.com/spotto/server/internal/observability"
	"github.com/spotto/server/internal/store/postgres"
)

// handleGoogleLogin redirects the browser to Google's consent screen.
// 501s if Google OAuth isn't configured (no GOOGLE_CLIENT_ID/SECRET) so
// the frontend can hide the button instead of it silently failing.
func (s *Server) handleGoogleLogin(w http.ResponseWriter, r *http.Request) {
	if s.GoogleOAuth == nil {
		writeErr(w, http.StatusNotImplemented, "Sign in with Google isn't available right now.")
		return
	}
	state := newID("st")
	// Stateless CSRF guard: state round-trips through Google and back to
	// us; a short-lived cookie lets us confirm it's the same browser that
	// started the flow without server-side session storage for it.
	http.SetCookie(w, &http.Cookie{
		Name: "google_oauth_state", Value: state, Path: "/", MaxAge: 300,
		HttpOnly: true, SameSite: http.SameSiteLaxMode, Secure: true,
	})
	http.Redirect(w, r, s.GoogleOAuth.AuthCodeURL(state), http.StatusFound)
}

// handleGoogleCallback exchanges the auth code, looks up a matching
// vendor account by Google ID (or, first time, by email), and hands the
// frontend a one-time authCode to exchange for the same JSON body
// /auth/login would return (including the 2FA-pending shape, if the
// matched account has 2FA enabled â€” Google sign-in does not bypass it).
// If no account matches, it redirects to registration with the Google
// name/email prefilled instead of auto-creating a vendor, since
// registration still needs business type/town Google can't supply.
func (s *Server) handleGoogleCallback(w http.ResponseWriter, r *http.Request) {
	if s.GoogleOAuth == nil {
		writeErr(w, http.StatusNotImplemented, "Sign in with Google isn't available right now.")
		return
	}
	cookie, err := r.Cookie("google_oauth_state")
	if err != nil || r.URL.Query().Get("state") == "" || r.URL.Query().Get("state") != cookie.Value {
		writeErr(w, http.StatusBadRequest, "This Google sign-in has expired or was started in another browser. Please try again.")
		return
	}
	code := r.URL.Query().Get("code")
	if code == "" {
		writeErr(w, http.StatusBadRequest, "Google didn't complete the sign-in. Please try again.")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	tok, err := s.GoogleOAuth.Exchange(ctx, code)
	if err != nil {
		log.Printf("oauth: google exchange auth code: %v", err)
		writeErr(w, http.StatusUnauthorized, "Google sign-in didn't work. Please try again.")
		return
	}
	info, err := fetchGoogleUserInfo(ctx, s.GoogleOAuth.Client(ctx, tok))
	// An unverified Google email proves nothing about who owns the address,
	// so it must never sign in to (or link with) the account using it.
	if err != nil || info.Email == "" || !info.EmailVerified {
		if err != nil {
			log.Printf("oauth: google user info: %v", err)
		} else {
			log.Printf("oauth: google user info has no verified email (has_email=%v verified=%v)", info.Email != "", info.EmailVerified)
		}
		writeErr(w, http.StatusUnauthorized, "Google sign-in didn't work. Please try again.")
		return
	}

	u, err := s.Store.UserByGoogleID(ctx, info.Sub)
	if err != nil {
		if !errors.Is(err, postgres.ErrNotFound) {
			log.Printf("oauth: look up user by Google id: %v", err)
		}
		u, err = s.Store.UserByEmail(ctx, strings.ToLower(info.Email))
		if err != nil && !errors.Is(err, postgres.ErrNotFound) {
			log.Printf("oauth: look up user by Google email %s: %v", observability.MaskEmail(info.Email), err)
		}
		// A locked account (demo, imported, or waiting for its owner to set
		// a password) is never opened by linking a new Google identity to it.
		if err == nil && u.PasswordHash == "!locked" {
			http.Redirect(w, r, s.VendorAppURL+"/login?error=account_locked", http.StatusFound)
			return
		}
	}
	if err == nil && u.Role != domain.RoleVendor {
		// The Google account already has a Spotto account that isn't a
		// vendor (usually a traveller-app one). Registration would only 409
		// on its email, so say why instead of sending them there.
		http.Redirect(w, r, s.VendorAppURL+"/login?error=not_a_vendor_account", http.StatusFound)
		return
	}
	if err != nil {
		// No Spotto account for this Google identity yet — send them to registration with
		// their Google details prefilled rather than guessing.
		q := url.Values{"email": {info.Email}, "name": {info.Name}}
		http.Redirect(w, r, s.VendorAppURL+"/login?mode=register&"+q.Encode(), http.StatusFound)
		return
	}
	if u.GoogleID == nil {
		if err := s.Store.LinkUserGoogleID(ctx, u.ID, info.Sub); err != nil {
			log.Printf("oauth: link Google id to user=%s: %v", u.ID, err)
		}
	}
	s.trustProviderEmail(ctx, &u, strings.ToLower(info.Email))

	var payload any
	if u.TOTPEnabled {
		pending, err := s.Tokens.IssueTwoFactorPending(u.ID)
		if err != nil {
			writeInternalErr(w, err, "issue 2FA pending token after Google sign-in user="+u.ID)
			return
		}
		payload = map[string]any{"twoFactorRequired": true, "twoFactorToken": pending}
	} else {
		token, refresh, err := s.startSession(r, u)
		if err != nil {
			s.writeSessionStartErr(w, err, msgInternal)
			return
		}
		payload = authResp{Token: token, RefreshToken: refresh, User: u}
	}
	b, err := json.Marshal(payload)
	if err != nil {
		writeInternalErr(w, err, "encode Google sign-in payload user="+u.ID)
		return
	}
	exchangeCode := newAuthCode()
	if err := s.oauthCodes.put(r.Context(), exchangeCode, b); err != nil {
		writeInternalErr(w, err, "store Google sign-in exchange code user="+u.ID)
		return
	}
	http.Redirect(w, r, s.VendorAppURL+"/login?authCode="+exchangeCode, http.StatusFound)
}

// handleGoogleMobileAuth signs a traveller in from the mobile app's Google
// Sign-In. Only the signed Google ID token is trusted: id and email come from
// the verified token, never from the request body. Like Apple sign-in it
// skips password and 2FA, so it only opens traveller accounts.
func (s *Server) handleGoogleMobileAuth(w http.ResponseWriter, r *http.Request) {
	if s.GoogleMobileAuth == nil {
		writeErr(w, http.StatusNotImplemented, "Sign in with Google isn't available right now.")
		return
	}
	var req struct {
		IdentityToken string `json:"idToken"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	if req.IdentityToken == "" {
		writeErr(w, http.StatusBadRequest, "The Google sign-in token is missing. Please try again.")
		return
	}
	identity, err := s.GoogleMobileAuth.Verify(r.Context(), req.IdentityToken)
	if err != nil || !identity.EmailVerified || identity.Email == "" {
		if err != nil {
			log.Printf("oauth: verify Google ID token from the app: %v", err)
		} else {
			log.Printf("oauth: Google ID token has no verified email (has_email=%v verified=%v)", identity.Email != "", identity.EmailVerified)
		}
		writeErr(w, http.StatusUnauthorized, "Google sign-in didn't work. Please try again.")
		return
	}
	email := strings.ToLower(strings.TrimSpace(identity.Email))

	u, err := s.Store.UserByGoogleID(r.Context(), identity.Subject)
	status := http.StatusOK
	if err != nil && !errors.Is(err, postgres.ErrNotFound) {
		writeInternalErr(w, err, "look up user by Google id")
		return
	}
	if err != nil {
		existing, emailErr := s.Store.UserByEmail(r.Context(), email)
		if emailErr != nil && !errors.Is(emailErr, postgres.ErrNotFound) {
			writeInternalErr(w, emailErr, "look up user by Google email")
			return
		}
		if emailErr == nil {
			u = existing
			if u.Role == domain.RoleTraveller {
				if err := s.Store.LinkUserGoogleID(r.Context(), u.ID, identity.Subject); err != nil {
					log.Printf("oauth: link Google id to user=%s: %v", u.ID, err)
				}
			}
		} else {
			name := sanitizeText(identity.Name, 100)
			if name == "" {
				name = "Google User"
			}
			sub := identity.Subject
			newUser := domain.User{
				ID:        newID("usr"),
				Email:     email,
				Name:      name,
				Role:      domain.RoleTraveller,
				GoogleID:  &sub,
				CreatedAt: time.Now(),
				// Google verified the address (checked above).
				EmailVerified: true,
			}
			if err := s.Store.CreateUser(r.Context(), newUser); err != nil {
				writeInternalErr(w, err, "create traveller account from Google sign-in")
				return
			}
			if err := s.Store.LinkUserGoogleID(r.Context(), newUser.ID, sub); err != nil {
				log.Printf("oauth: link Google id to new user=%s: %v", newUser.ID, err)
			}
			u, err = s.Store.UserByID(r.Context(), newUser.ID)
			if err != nil {
				writeInternalErr(w, err, "load new Google user="+newUser.ID)
				return
			}
			status = http.StatusCreated
			s.emailWelcome(r.Context(), u) // email_lifecycle_send.go
		}
	}
	if u.Role != domain.RoleTraveller {
		writeErr(w, http.StatusForbidden, "This account signs in with email and password. Please use those instead.")
		return
	}
	s.trustProviderEmail(r.Context(), &u, email)
	token, refresh, err := s.startSession(r, u)
	if err != nil {
		s.writeSessionStartErr(w, err, msgInternal)
		return
	}
	writeJSON(w, status, map[string]any{"token": token, "refreshToken": refresh, "user": u})
}

// handleAuthExchange trades a one-time authCode (minted by
// handleGoogleCallback) for the login payload it was holding. Codes are
// single-use and expire in 2 minutes.
func (s *Server) handleAuthExchange(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Code string `json:"code"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	payload, ok := s.oauthCodes.take(r.Context(), req.Code)
	if !ok {
		writeErr(w, http.StatusBadRequest, "This sign-in link has expired or was already used. Please sign in again.")
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	w.Write(payload)
}

type googleUserInfo struct {
	Sub           string `json:"sub"`
	Email         string `json:"email"`
	EmailVerified bool   `json:"email_verified"`
	Name          string `json:"name"`
}

func fetchGoogleUserInfo(ctx context.Context, client *http.Client) (googleUserInfo, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://www.googleapis.com/oauth2/v3/userinfo", nil)
	if err != nil {
		return googleUserInfo{}, fmt.Errorf("build userinfo request: %w", err)
	}
	res, err := client.Do(req)
	if err != nil {
		return googleUserInfo{}, fmt.Errorf("call userinfo: %w", err)
	}
	defer res.Body.Close()
	body, err := io.ReadAll(io.LimitReader(res.Body, 1<<20))
	if err != nil {
		return googleUserInfo{}, fmt.Errorf("read userinfo: %w", err)
	}
	if res.StatusCode != http.StatusOK {
		return googleUserInfo{}, fmt.Errorf("userinfo answered HTTP %d", res.StatusCode)
	}
	var info googleUserInfo
	if err := json.Unmarshal(body, &info); err != nil {
		return googleUserInfo{}, fmt.Errorf("decode userinfo: %w", err)
	}
	return info, nil
}
