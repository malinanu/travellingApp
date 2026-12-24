package httpapi

import (
	"net/http"
	"strings"
)

func (s *Server) handlePublicContact(w http.ResponseWriter, r *http.Request) {
	if !s.analyticsLimit.allowInc("contact:" + clientIP(r)) {
		writeTooManyRequests(w)
		return
	}
	var req struct {
		Name    string `json:"name"`
		Email   string `json:"email"`
		Who     string `json:"who"`
		Message string `json:"message"`
		Source  string `json:"source"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	email := strings.TrimSpace(req.Email)
	msg := strings.TrimSpace(req.Message)
	if email == "" || !strings.Contains(email, "@") || len(email) > 200 {
		writeErr(w, http.StatusBadRequest, "valid email is required")
		return
	}
	if msg == "" || len(msg) > 4000 {
		writeErr(w, http.StatusBadRequest, "message is required")
		return
	}
	leadID := newID("lead_")
	name, who, source := sanitizeText(req.Name, 120), sanitizeText(req.Who, 60), sanitizeText(req.Source, 120)
	_, err := s.Store.Pool.Exec(r.Context(), `
		INSERT INTO public_leads (id, kind, name, email, who, message, source)
		VALUES ($1, 'contact', $2, $3, $4, $5, $6)`,
		leadID, name, email, who, msg, source,
	)
	if err != nil {
		storeErr(w, err)
		return
	}
	s.emailContactMessage(r.Context(), leadID, name, email, who, source, msg)
	writeJSON(w, http.StatusCreated, map[string]string{"status": "received"})
}

func (s *Server) handlePublicNewsletter(w http.ResponseWriter, r *http.Request) {
	if !s.analyticsLimit.allowInc("newsletter:" + clientIP(r)) {
		writeTooManyRequests(w)
		return
	}
	var req struct {
		Email  string `json:"email"`
		Source string `json:"source"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	email := strings.TrimSpace(req.Email)
	if email == "" || !strings.Contains(email, "@") || len(email) > 200 {
		writeErr(w, http.StatusBadRequest, "valid email is required")
		return
	}
	// One row per address: a repeat sign-up adds nothing, and one after an
	// unsubscribe subscribes again (admin Website leads page, E13).
	if err := s.Store.AddNewsletterLead(r.Context(), newID("lead_"), email, sanitizeText(req.Source, 120)); err != nil {
		storeErr(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]string{"status": "subscribed"})
}
