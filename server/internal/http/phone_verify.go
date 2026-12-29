package httpapi

// Phone numbers on the vendor portal: team members (owner, managers,
// staff) verify their own number with a one-time code by WhatsApp or SMS,
// and both phone fields get non-blocking hints when a number is already in
// use elsewhere. Numbers are deliberately not unique — one person can hold a
// traveller and a business account with the same mobile — so nothing here
// ever refuses a number.

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"fmt"
	"log"
	"math"
	"math/big"
	"net/http"
	"strings"
	"time"

	"github.com/spotto/server/internal/auth"
	"github.com/spotto/server/internal/messaging"
	"github.com/spotto/server/internal/phone"
	"github.com/spotto/server/internal/store/postgres"
	"github.com/spotto/server/internal/verifymsg"
)

const (
	phoneCodeTTL       = 10 * time.Minute
	phoneResendAfter   = 60 * time.Second
	phoneMaxAttempts   = 5
	maxPhoneQueryChars = 40

	// Each code costs a WhatsApp/SMS message. Besides the platform-wide
	// daily limits super-admins set on the dashboard, one account gets a
	// handful an hour and a day, and one number a handful a day however
	// many accounts ask.
	phoneCodesPerUserHour  = 5
	phoneCodesPerUserDay   = 10
	phoneCodesPerNumberDay = 5
)

func hashPhoneCode(userID, code string) string {
	sum := sha256.Sum256([]byte(userID + ":" + code))
	return hex.EncodeToString(sum[:])
}

func newPhoneCode() (string, error) {
	n, err := rand.Int(rand.Reader, big.NewInt(1_000_000))
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("%06d", n.Int64()), nil
}

// handleMyPhoneCheck tells the Account page whether another Spotto account
// already uses the number being typed, so it can suggest a different one.
func (s *Server) handleMyPhoneCheck(w http.ResponseWriter, r *http.Request) {
	c := auth.FromContext(r.Context())
	if !s.phoneCheckLimit.allow(c.Subject) {
		writeErr(w, http.StatusTooManyRequests, "Too many number checks — try again later.")
		return
	}
	s.phoneCheckLimit.recordFailure(c.Subject) // counts every check; never reset
	raw := r.URL.Query().Get("phone")
	if !validateTextLength(w, "Phone", raw, maxPhoneQueryChars) {
		return
	}
	used := false
	if key := phone.Key(raw); key != "" {
		var err error
		if used, err = s.Store.PhoneUsedByOtherUser(r.Context(), key, c.Subject); err != nil {
			storeErr(w, err)
			return
		}
	}
	writeJSON(w, http.StatusOK, map[string]bool{"usedByOtherAccount": used})
}

// handleVendorPhoneCheck backs the Business Profile's contact-number hint:
// a number someone on this business's team has verified as their own is
// fine; otherwise, if another business already lists it as its contact
// number, name that business. Business contact numbers are public listing
// data, so naming the other business reveals nothing private.
func (s *Server) handleVendorPhoneCheck(w http.ResponseWriter, r *http.Request) {
	v, ok := s.requireVendor(w, r)
	if !ok {
		return
	}
	raw := r.URL.Query().Get("phone")
	if !validateTextLength(w, "Phone", raw, maxPhoneQueryChars) {
		return
	}
	type otherBusiness struct {
		Name string `json:"name"`
	}
	resp := struct {
		OtherBusiness *otherBusiness `json:"otherBusiness,omitempty"`
	}{}
	key := phone.Key(raw)
	if key == "" {
		writeJSON(w, http.StatusOK, resp)
		return
	}
	ours, err := s.Store.VendorTeamHasVerifiedPhone(r.Context(), v.ID, key)
	if err != nil {
		storeErr(w, err)
		return
	}
	if !ours {
		name, found, err := s.Store.OtherVendorWithContactPhone(r.Context(), key, v.ID)
		if err != nil {
			storeErr(w, err)
			return
		}
		if found {
			resp.OtherBusiness = &otherBusiness{Name: name}
		}
	}
	writeJSON(w, http.StatusOK, resp)
}

// handlePhoneVerifyStart sends a 6-digit code to the caller's saved number
// over the channel they picked. Only a hash of the code is stored.
func (s *Server) handlePhoneVerifyStart(w http.ResponseWriter, r *http.Request) {
	c := auth.FromContext(r.Context())
	u, err := s.Store.UserByID(r.Context(), c.Subject)
	if err != nil {
		storeErr(w, err)
		return
	}
	var req struct {
		Channel string `json:"channel"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	settings := s.phoneCodeMessaging(r)
	if req.Channel == "" {
		// No pick: the admin's default channel, when it can be used.
		req.Channel = s.phoneCodeDefaultChannel(settings, u.Phone)
	}
	if req.Channel != verifymsg.ChannelWhatsApp && req.Channel != verifymsg.ChannelSMS {
		writeErr(w, http.StatusBadRequest, "Choose WhatsApp or SMS for your code.")
		return
	}
	if req.Channel == verifymsg.ChannelWhatsApp && !settings.WantsWhatsApp(messaging.KindPhoneVerification) {
		writeErr(w, http.StatusServiceUnavailable, "Sending codes by WhatsApp isn't available yet — try SMS.")
		return
	}
	if phone.Key(u.Phone) == "" {
		writeErr(w, http.StatusBadRequest, "Add your phone number first.")
		return
	}
	if phone.E164(u.Phone) == "" {
		writeErr(w, http.StatusBadRequest, "Add your number with its country code (like +94 76 123 4567) to verify it.")
		return
	}
	if u.PhoneVerified {
		writeErr(w, http.StatusConflict, "This number is already verified.")
		return
	}
	if prev, err := s.Store.PhoneVerificationByUser(r.Context(), u.ID); err == nil {
		if wait := phoneResendAfter - time.Since(prev.SentAt); wait > 0 {
			secs := int(math.Ceil(wait.Seconds()))
			writeJSON(w, http.StatusTooManyRequests, map[string]any{
				"error":   fmt.Sprintf("Wait %d seconds before asking for another code.", secs),
				"retryIn": secs,
			})
			return
		}
	} else if !errors.Is(err, postgres.ErrNotFound) {
		storeErr(w, err)
		return
	}

	code, err := newPhoneCode()
	if err != nil {
		writeInternalErr(w, fmt.Errorf("generate code for user=%s: %w", u.ID, err), "phone codes: start")
		return
	}
	sriLankan := phone.IsSriLankan(u.Phone)
	sendID, err := s.Store.ReservePhoneCodeSend(r.Context(), u.ID, phone.Key(u.Phone), req.Channel, sriLankan, postgres.PhoneSendLimits{
		PerUserHour: phoneCodesPerUserHour, PerUserDay: phoneCodesPerUserDay, PerNumberDay: phoneCodesPerNumberDay,
	})
	switch {
	case errors.Is(err, postgres.ErrPhoneSendUserLimit):
		writeErr(w, http.StatusTooManyRequests, "Too many codes requested — try again later.")
		return
	case errors.Is(err, postgres.ErrPhoneSendNumberLimit):
		writeErr(w, http.StatusTooManyRequests, "Too many codes have gone to this number today — try again tomorrow.")
		return
	case errors.Is(err, postgres.ErrPhoneSendDailyLimit):
		group := "foreign numbers"
		if sriLankan {
			group = "Sri Lankan numbers"
		}
		log.Printf("phone codes: daily limit for %s reached; new codes paused until the 24-hour window clears", group)
		writeErr(w, http.StatusTooManyRequests, "We can't send more codes right now — please try again later.")
		return
	case err != nil:
		writeInternalErr(w, fmt.Errorf("reserve %s send for user=%s: %w", req.Channel, u.ID, err), "phone codes: start")
		return
	}
	res, err := s.Verify.Send(r.Context(), req.Channel, u.Phone, code, settings.For(messaging.KindPhoneVerification).TemplateOptions())
	s.logPhoneCodeSend(r, req.Channel, u.Phone, code, res, err)
	if err != nil {
		log.Printf("phone codes: send by %s to %s failed (user=%s provider=%s): %s",
			req.Channel, phone.Masked(u.Phone), u.ID, orDash(res.Provider), scrubPhoneCodeErr(err, code, u.Phone))
		if relErr := s.Store.ReleasePhoneCodeSend(r.Context(), sendID); relErr != nil {
			log.Printf("phone codes: release reserved send=%d for user=%s after a failed send: %v", sendID, u.ID, relErr)
		}
		other := "SMS"
		if req.Channel == verifymsg.ChannelSMS {
			other = "WhatsApp"
		}
		if errors.Is(err, verifymsg.ErrChannelUnavailable) {
			writeErr(w, http.StatusServiceUnavailable, fmt.Sprintf("Sending codes by %s isn't available yet — try %s.", channelLabel(req.Channel), other))
			return
		}
		writeErr(w, http.StatusBadGateway, fmt.Sprintf("We couldn't send the code by %s. Check your number, or try %s.", channelLabel(req.Channel), other))
		return
	}
	now := time.Now()
	if err := s.Store.UpsertPhoneVerification(r.Context(), postgres.PhoneVerification{
		UserID: u.ID, Phone: u.Phone, Channel: req.Channel,
		CodeHash: hashPhoneCode(u.ID, code), ExpiresAt: now.Add(phoneCodeTTL), SentAt: now,
	}); err != nil {
		// The code went out but can't be checked; the person asks again.
		writeInternalErr(w, fmt.Errorf("save sent %s code for user=%s: %w", req.Channel, u.ID, err), "phone codes: start")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"channel":   req.Channel,
		"sentTo":    phone.Masked(u.Phone),
		"expiresIn": int(phoneCodeTTL.Seconds()),
		"resendIn":  int(phoneResendAfter.Seconds()),
	})
}

// scrubPhoneCodeErr is a provider's send error fit for the log: the code
// and the full number are blanked in case the provider repeats them.
func scrubPhoneCodeErr(err error, code, rawPhone string) string {
	text := scrubCode(err.Error(), code)
	if e := phone.E164(rawPhone); e != "" {
		text = strings.ReplaceAll(text, e, phone.Masked(rawPhone))
		text = strings.ReplaceAll(text, strings.TrimPrefix(e, "+"), phone.Masked(rawPhone))
	}
	if p := strings.TrimSpace(rawPhone); p != "" {
		text = strings.ReplaceAll(text, p, phone.Masked(rawPhone))
	}
	return text
}

// phoneCodeMessaging loads the admin's WhatsApp/SMS settings; on a store
// error it uses the defaults (WhatsApp off), so SMS codes keep working.
func (s *Server) phoneCodeMessaging(r *http.Request) messaging.Settings {
	st, err := s.Store.MessagingSettings(r.Context())
	if err != nil {
		log.Printf("phone codes: load messaging settings failed, using defaults (SMS only): %v", err)
		return messaging.DefaultSettings()
	}
	return st
}

// logPhoneCodeSend records the send in message_sends, so WhatsApp delivery
// statuses have a row to land on and admins see failures. Logged-only
// codes (no provider, outside production) aren't recorded, and the code
// itself never is, even where a provider's error repeats the message.
func (s *Server) logPhoneCodeSend(r *http.Request, channel, rawPhone, code string, res verifymsg.Result, sendErr error) {
	if res.Provider == "" || res.Provider == verifymsg.ProviderLog {
		return
	}
	rec := messaging.SendRecord{Kind: messaging.KindPhoneVerification, Channel: channel, Provider: res.Provider,
		PhoneKey: phone.Key(rawPhone), ProviderMessageID: res.MessageID, Status: "sent"}
	if sendErr != nil {
		rec.Status, rec.Error = "failed", scrubCode(sendErr.Error(), code)
	}
	if err := s.Store.LogMessageSend(r.Context(), rec); err != nil {
		log.Printf("phone codes: record %s send via %s (status=%s) failed: %v", channel, res.Provider, rec.Status, err)
	}
}

// phoneCodeDefaultChannel is the channel a code goes by when the person
// doesn't pick one: the admin's default when WhatsApp can send it, else SMS.
func (s *Server) phoneCodeDefaultChannel(settings messaging.Settings, rawPhone string) string {
	opts := settings.For(messaging.KindPhoneVerification).TemplateOptions()
	return settings.CodeChannel(s.Verify.Available(verifymsg.ChannelWhatsApp, rawPhone, opts))
}

// handlePhoneVerifyChannels tells the Account page which buttons to show:
// SMS always (it is the default), WhatsApp only once a super-admin has
// switched it on for codes and the server can send it.
func (s *Server) handlePhoneVerifyChannels(w http.ResponseWriter, r *http.Request) {
	c := auth.FromContext(r.Context())
	u, err := s.Store.UserByID(r.Context(), c.Subject)
	if err != nil {
		storeErr(w, err)
		return
	}
	settings := s.phoneCodeMessaging(r)
	opts := settings.For(messaging.KindPhoneVerification).TemplateOptions()
	writeJSON(w, http.StatusOK, map[string]any{
		"whatsapp": settings.WantsWhatsApp(messaging.KindPhoneVerification) && s.Verify.Available(verifymsg.ChannelWhatsApp, u.Phone, opts),
		"sms":      s.Verify.Available(verifymsg.ChannelSMS, u.Phone, opts),
		// default is the one to offer first (admin's choice, sms|whatsapp).
		"default": s.phoneCodeDefaultChannel(settings, u.Phone),
	})
}

func channelLabel(channel string) string {
	if channel == verifymsg.ChannelWhatsApp {
		return "WhatsApp"
	}
	return "SMS"
}

// handlePhoneVerifyConfirm checks the code and marks the caller's current
// number verified.
func (s *Server) handlePhoneVerifyConfirm(w http.ResponseWriter, r *http.Request) {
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
	code := strings.TrimSpace(req.Code)
	v, err := s.Store.PhoneVerificationByUser(r.Context(), u.ID)
	if errors.Is(err, postgres.ErrNotFound) {
		writeErr(w, http.StatusBadRequest, "Request a code first.")
		return
	}
	if err != nil {
		storeErr(w, err)
		return
	}
	switch {
	case phone.Key(v.Phone) != phone.Key(u.Phone):
		writeErr(w, http.StatusBadRequest, "Your number changed after the code was sent — request a new code.")
		return
	case time.Now().After(v.ExpiresAt):
		writeErr(w, http.StatusBadRequest, "This code has expired — request a new one.")
		return
	case v.Attempts >= phoneMaxAttempts:
		writeErr(w, http.StatusTooManyRequests, "Too many wrong codes — request a new one.")
		return
	}
	if subtle.ConstantTimeCompare([]byte(hashPhoneCode(u.ID, code)), []byte(v.CodeHash)) != 1 {
		if err := s.Store.IncrementPhoneVerificationAttempts(r.Context(), u.ID); err != nil {
			writeInternalErr(w, fmt.Errorf("count wrong code for user=%s: %w", u.ID, err), "phone codes: confirm")
			return
		}
		writeErr(w, http.StatusBadRequest, "That code isn't right.")
		return
	}
	if err := s.Store.MarkPhoneVerified(r.Context(), u.ID, v.Phone); err != nil {
		writeInternalErr(w, fmt.Errorf("mark phone verified for user=%s: %w", u.ID, err), "phone codes: confirm")
		return
	}
	u, err = s.Store.UserByID(r.Context(), u.ID)
	if err != nil {
		storeErr(w, err)
		return
	}
	u.AvatarURL = s.signMediaPath(u.AvatarURL)
	writeJSON(w, http.StatusOK, u)
}

// handleAdminPhoneCodeSettings shows the daily limits on verification codes
// and how many went out in the last 24 hours.
func (s *Server) handleAdminPhoneCodeSettings(w http.ResponseWriter, r *http.Request) {
	lim, err := s.Store.PhoneCodeLimits(r.Context())
	if err != nil {
		storeErr(w, err)
		return
	}
	used, err := s.Store.PhoneCodesSentLast24h(r.Context())
	if err != nil {
		storeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, struct {
		postgres.PhoneCodeLimits
		postgres.PhoneCodeUsage
	}{lim, used})
}

// handleAdminPutPhoneCodeLimits changes the daily limits (super-admins
// only — they decide what the platform spends on messages).
func (s *Server) handleAdminPutPhoneCodeLimits(w http.ResponseWriter, r *http.Request) {
	var req postgres.PhoneCodeLimits
	if !readJSON(w, r, &req) {
		return
	}
	if req.SriLanka < 1 || req.SriLanka > 100_000 || req.Other < 1 || req.Other > 100_000 {
		writeErr(w, http.StatusBadRequest, "Each daily limit must be between 1 and 100,000.")
		return
	}
	before, err := s.Store.PhoneCodeLimits(r.Context())
	if err != nil {
		storeErr(w, err)
		return
	}
	if err := s.Store.SetPhoneCodeLimits(r.Context(), req); err != nil {
		storeErr(w, err)
		return
	}
	s.logAdminAction(r.Context(), "settings.phone_codes", "settings", "phone_codes", map[string]any{"from": before, "to": req})
	s.handleAdminPhoneCodeSettings(w, r)
}
