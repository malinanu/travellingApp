package httpapi

// WhatsApp beside SMS: Meta's webhook, the admin dashboard's channel
// settings, and a person's standing WhatsApp opt-in. Routing itself is in
// internal/messaging; providers in internal/verifymsg.

import (
	"crypto/subtle"
	"io"
	"log"
	"net/http"

	"github.com/spotto/server/internal/auth"
	"github.com/spotto/server/internal/messaging"
	"github.com/spotto/server/internal/phone"
	"github.com/spotto/server/internal/verifymsg"
)

// Meta batches up to 1,000 updates in one POST.
const maxWhatsAppWebhookBody = 1 << 20

// handleWhatsAppWebhookVerify answers Meta's subscription check when the
// callback URL is saved in the app dashboard: echo hub.challenge if
// hub.verify_token matches WHATSAPP_WEBHOOK_VERIFY_TOKEN.
func (s *Server) handleWhatsAppWebhookVerify(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	if s.whatsAppVerifyToken == "" {
		writeErr(w, http.StatusServiceUnavailable, "The WhatsApp webhook isn't configured on this server.")
		return
	}
	if q.Get("hub.mode") != "subscribe" ||
		subtle.ConstantTimeCompare([]byte(q.Get("hub.verify_token")), []byte(s.whatsAppVerifyToken)) != 1 {
		writeErr(w, http.StatusForbidden, "The webhook verification token doesn't match.")
		return
	}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	io.WriteString(w, q.Get("hub.challenge"))
}

// handleWhatsAppWebhook applies delivery statuses to message_sends and
// treats STOP/START replies as opt-out/opt-in. Unsigned or wrongly signed
// posts are refused; anything else gets 200 so Meta doesn't retry it.
func (s *Server) handleWhatsAppWebhook(w http.ResponseWriter, r *http.Request) {
	if s.whatsAppAppSecret == "" {
		writeErr(w, http.StatusServiceUnavailable, "The WhatsApp webhook isn't configured on this server.")
		return
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxWhatsAppWebhookBody))
	if err != nil {
		log.Printf("whatsapp webhook: read body: %v", err)
		writeErr(w, http.StatusRequestEntityTooLarge, "The webhook body is too large or couldn't be read.")
		return
	}
	if !messaging.VerifySignature(s.whatsAppAppSecret, body, r.Header.Get("X-Hub-Signature-256")) {
		writeErr(w, http.StatusUnauthorized, "The webhook signature is missing or doesn't match.")
		return
	}
	ev, err := messaging.ParseWebhook(body)
	if err != nil {
		log.Printf("whatsapp webhook: unreadable body: %v", err)
		w.WriteHeader(http.StatusOK)
		return
	}
	ctx := r.Context()
	for _, st := range ev.Statuses {
		if st.MessageID == "" || st.Status == "" {
			continue
		}
		if _, err := s.Store.UpdateMessageStatus(ctx, st.MessageID, st.Status, st.Error); err != nil {
			log.Printf("whatsapp webhook: record status %s for message=%s: %v", st.Status, st.MessageID, err)
		}
		if st.Status == "failed" {
			log.Printf("whatsapp webhook: message to %s failed: %s", phone.Masked("+"+st.Recipient), st.Error)
		}
	}
	for _, m := range ev.Messages {
		optIn, ok := messaging.ConsentChange(m.Text)
		key := phone.Key("+" + m.From)
		if !ok || key == "" {
			continue
		}
		if err := s.Store.SetWhatsAppConsent(ctx, key, optIn, "webhook_keyword"); err != nil {
			log.Printf("whatsapp webhook: save consent opt_in=%v for %s: %v", optIn, phone.Masked("+"+m.From), err)
		}
	}
	w.WriteHeader(http.StatusOK)
}

type adminMessagingKind struct {
	messaging.Kind
	messaging.KindSetting
}

type adminMessagingResponse struct {
	WhatsAppEnabled    bool                 `json:"whatsappEnabled"`
	Kinds              []adminMessagingKind `json:"kinds"`
	CodeDefaultChannel string               `json:"codeDefaultChannel"`
	TextLKLowBalance   *float64             `json:"textlkLowBalance"`
	// Providers says which keys are set, so the dashboard can explain why
	// WhatsApp isn't going out even though it's switched on.
	Providers struct {
		verifymsg.Status
		WhatsAppWebhook bool `json:"whatsappWebhook"`
	} `json:"providers"`
	// Last24h counts sends by channel, then status.
	Last24h map[string]map[string]int `json:"last24h"`
	// Health is failure rates by provider and the text.lk balance (sms_health.go).
	Health messagingHealthView `json:"health"`
}

func (s *Server) messagingResponse(r *http.Request, st messaging.Settings) (adminMessagingResponse, error) {
	var out adminMessagingResponse
	out.WhatsAppEnabled = st.WhatsAppEnabled
	out.CodeDefaultChannel, out.TextLKLowBalance = st.CodeDefaultChannel, st.TextLKLowBalance
	for _, k := range messaging.Kinds {
		out.Kinds = append(out.Kinds, adminMessagingKind{Kind: k, KindSetting: st.For(k.ID)})
	}
	if s.msgProviders != nil {
		out.Providers.Status = s.msgProviders.Status()
	}
	out.Providers.WhatsAppWebhook = s.whatsAppAppSecret != "" && s.whatsAppVerifyToken != ""
	counts, err := s.Store.MessageSendsLast24h(r.Context())
	if err != nil {
		return out, err
	}
	out.Last24h = counts
	if out.Health, err = s.messagingHealth(r.Context(), st); err != nil {
		return out, err
	}
	return out, nil
}

// handleAdminMessagingSettings shows the WhatsApp/SMS routing, which
// provider keys are set, and the last day's sends.
func (s *Server) handleAdminMessagingSettings(w http.ResponseWriter, r *http.Request) {
	st, err := s.Store.MessagingSettings(r.Context())
	if err != nil {
		storeErr(w, err)
		return
	}
	resp, err := s.messagingResponse(r, st)
	if err != nil {
		storeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, resp)
}

// handleAdminPutMessagingSettings changes the routing (super-admins only:
// WhatsApp messages cost money and speak for the business).
func (s *Server) handleAdminPutMessagingSettings(w http.ResponseWriter, r *http.Request) {
	var req messaging.Settings
	if !readJSON(w, r, &req) {
		return
	}
	if req.Kinds == nil {
		req.Kinds = map[string]messaging.KindSetting{}
	}
	if err := req.Validate(); err != nil {
		writeErr(w, http.StatusBadRequest, asSentence(err.Error())) // validation text, written for the admin
		return
	}
	before, err := s.Store.MessagingSettings(r.Context())
	if err != nil {
		storeErr(w, err)
		return
	}
	// Kinds the request leaves out keep their current setting.
	merged := before
	merged.WhatsAppEnabled = req.WhatsAppEnabled
	// The panel always sends these; empty or absent means the defaults
	// (SMS first; TEXTLK_LOW_BALANCE), like whatsappEnabled.
	merged.CodeDefaultChannel, merged.TextLKLowBalance = req.CodeDefaultChannel, req.TextLKLowBalance
	for id, ks := range req.Kinds {
		merged.Kinds[id] = ks
	}
	if err := s.Store.SetMessagingSettings(r.Context(), merged); err != nil {
		storeErr(w, err)
		return
	}
	s.logAdminAction(r.Context(), "settings.messaging", "settings", "messaging", map[string]any{"from": before, "to": merged.Normalize()})
	s.handleAdminMessagingSettings(w, r)
}

// handleGetWhatsAppConsent reports whether the caller's number has a
// standing WhatsApp opt-in for notifications.
func (s *Server) handleGetWhatsAppConsent(w http.ResponseWriter, r *http.Request) {
	c := auth.FromContext(r.Context())
	u, err := s.Store.UserByID(r.Context(), c.Subject)
	if err != nil {
		storeErr(w, err)
		return
	}
	key := phone.Key(u.Phone)
	in := false
	if key != "" {
		if in, err = s.Store.WhatsAppOptedIn(r.Context(), key); err != nil {
			storeErr(w, err)
			return
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"optedIn": in, "hasPhone": key != ""})
}

// handlePutWhatsAppConsent records the caller's opt-in or opt-out. Meta's
// policy needs the person's agreement, naming the business, before
// business-initiated WhatsApp messages; the app's toggle text must say so.
func (s *Server) handlePutWhatsAppConsent(w http.ResponseWriter, r *http.Request) {
	c := auth.FromContext(r.Context())
	var req struct {
		OptIn *bool `json:"optIn"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	if req.OptIn == nil {
		writeErr(w, http.StatusBadRequest, "Please say whether to turn WhatsApp messages on or off (optIn).")
		return
	}
	u, err := s.Store.UserByID(r.Context(), c.Subject)
	if err != nil {
		storeErr(w, err)
		return
	}
	key := phone.Key(u.Phone)
	if key == "" {
		writeErr(w, http.StatusBadRequest, "Add your phone number first.")
		return
	}
	if err := s.Store.SetWhatsAppConsent(r.Context(), key, *req.OptIn, "app"); err != nil {
		storeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"optedIn": *req.OptIn, "hasPhone": true})
}
