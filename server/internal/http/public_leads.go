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
		writeErr(w, http.StatusBadRequest, "Please enter a valid email address.")
		return
	}
	if msg == "" || len(msg) > 4000 {
		writeErr(w, http.StatusBadRequest, "Please write a message (up to 4,000 characters).")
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
		writeInternalErr(w, err, "public contact: save lead "+leadID)
		return
	}
	s.emailContactMessage(r.Context(), leadID, name, email, who, source, msg)
	s.emailContactAutoReply(r.Context(), name, email) // newsletter_confirm.go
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
		writeErr(w, http.StatusBadRequest, "Please enter a valid email address.")
		return
	}
	// Double opt-in (E12): one row per address, confirmed by the emailed link;
	// a repeat sign-up or one after an unsubscribe sends a new link (E13 leads page).
	s.subscribeNewsletter(w, r, email, sanitizeText(req.Source, 120)) // newsletter_confirm.go
}
