package httpapi

import (
	"encoding/json"
	"net/http"
	"strings"

	"github.com/go-chi/chi/v5"
	"github.com/spotto/server/internal/auth"
	"github.com/spotto/server/internal/brand"
	"github.com/spotto/server/internal/domain"
)

var validReportTargets = map[string]bool{"place": true, "review": true, "photo": true}
var validReportReasons = map[string]bool{"wrong_info": true, "closed": true, "inappropriate": true, "spam": true}

// handleCreateReport lets authenticated users report a place, review, or photo.
func (s *Server) handleCreateReport(w http.ResponseWriter, r *http.Request) {
	c := auth.FromContext(r.Context())
	if !s.analyticsLimit.allowInc("rep:" + c.Subject) {
		writeTooManyRequests(w)
		return
	}
	var req struct {
		TargetType string `json:"targetType"`
		TargetID   string `json:"targetId"`
		PlaceID    string `json:"placeId"`
		Reason     string `json:"reason"`
		Details    string `json:"details"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	if !validReportTargets[req.TargetType] {
		writeErr(w, http.StatusBadRequest, "invalid targetType")
		return
	}
	if !validReportReasons[req.Reason] {
		writeErr(w, http.StatusBadRequest, "invalid reason")
		return
	}
	targetID := strings.TrimSpace(req.TargetID)
	if targetID == "" || len(targetID) > 128 {
		writeErr(w, http.StatusBadRequest, "invalid targetId")
		return
	}
	details := sanitizeText(req.Details, 1000)

	rep, err := s.Store.CreateContentReport(r.Context(), domain.ContentReport{
		TargetType: req.TargetType,
		TargetID:   targetID,
		PlaceID:    strings.TrimSpace(req.PlaceID),
		ReporterID: c.Subject,
		Reason:     req.Reason,
		Details:    details,
	})
	if err != nil {
		storeErr(w, err)
		return
	}
	s.emailContentReport(r.Context(), rep) // email_lifecycle_send.go: tells the ops inbox
	writeJSON(w, http.StatusCreated, rep)
}

// handleAdminReports lists traveller content reports for the admin queue.
func (s *Server) handleAdminReports(w http.ResponseWriter, r *http.Request) {
	status := strings.TrimSpace(r.URL.Query().Get("status"))
	if status != "" && status != "open" && status != "resolved" && status != "dismissed" {
		writeErr(w, http.StatusBadRequest, "invalid status filter")
		return
	}
	items, err := s.Store.ListContentReports(r.Context(), status, 100)
	if err != nil {
		storeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, items)
}

// handleAdminReportAction resolves, dismisses, or takes down a reported target.
func (s *Server) handleAdminReportAction(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	var req struct {
		Action string `json:"action"` // resolve | dismiss | takedown
		Note   string `json:"note"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	status := ""
	switch req.Action {
	case "resolve", "takedown":
		status = "resolved"
	case "dismiss":
		status = "dismissed"
	default:
		writeErr(w, http.StatusBadRequest, "action must be resolve, dismiss, or takedown")
		return
	}

	adminID := auth.FromContext(r.Context()).Subject
	note := sanitizeText(req.Note, 500)
	rep, err := s.Store.ResolveContentReport(r.Context(), id, adminID, status, note)
	if err != nil {
		storeErr(w, err)
		return
	}

	if req.Action == "takedown" {
		switch rep.TargetType {
		case "review":
			_ = s.Store.DeleteReview(r.Context(), rep.TargetID)
		case "photo":
			_ = s.Store.DeleteMedia(r.Context(), rep.TargetID)
		case "place":
			if place, pErr := s.Store.PlaceByID(r.Context(), rep.TargetID); pErr == nil && place.VendorID != nil {
				_ = s.Store.SetVendorStatus(r.Context(), *place.VendorID, domain.VendorRejected)
			}
		}
	}
	meta, _ := json.Marshal(map[string]string{"note": note})
	_ = s.Store.InsertAdminAuditLog(r.Context(), domain.AdminAuditLog{
		ActorID:    adminID,
		Action:     "report." + req.Action,
		TargetType: rep.TargetType,
		TargetID:   rep.TargetID,
		Metadata:   meta,
	})
	writeJSON(w, http.StatusOK, rep)
}

// handleVendorSupportList lists support tickets for the signed-in vendor.
func (s *Server) handleVendorSupportList(w http.ResponseWriter, r *http.Request) {
	v, ok := s.requireVendor(w, r)
	if !ok {
		return
	}
	items, err := s.Store.ListVendorSupportTickets(r.Context(), v.ID)
	if err != nil {
		storeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, items)
}

// handleVendorSupportCreate creates a vendor support ticket and notifies admin.
func (s *Server) handleVendorSupportCreate(w http.ResponseWriter, r *http.Request) {
	v, ok := s.requireVendor(w, r)
	if !ok {
		return
	}
	c := auth.FromContext(r.Context())
	var req struct {
		Subject string `json:"subject"`
		Message string `json:"message"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	subject := sanitizeText(req.Subject, 160)
	message := sanitizeText(req.Message, 2000)
	if subject == "" || message == "" {
		writeErr(w, http.StatusBadRequest, "subject and message are required")
		return
	}
	tkt, err := s.Store.CreateSupportTicket(r.Context(), domain.SupportTicket{
		VendorID: &v.ID,
		UserID:   c.Subject,
		Subject:  subject,
		Message:  message,
	})
	if err != nil {
		storeErr(w, err)
		return
	}
	// Every super-admin and the ops inbox hear about it (it used to go to
	// one super-admin, picked by map order).
	body := supportTicketEmailHTML(v.Name, subject, message, s.AdminAppURL+"/support")
	for _, to := range s.opsRecipients() {
		_ = s.queueEmail(r.Context(), outEmail{Key: emailSupportTicketNew, To: to,
			Subject: "[" + brand.Name + " Support] " + v.Name + ": " + subject, HTML: body,
			IdempotencyKey: emailSupportTicketNew + ":" + tkt.ID + ":" + to})
	}
	writeJSON(w, http.StatusCreated, tkt)
}

// handleAdminSupportList lists support tickets for the admin inbox.
func (s *Server) handleAdminSupportList(w http.ResponseWriter, r *http.Request) {
	status := strings.TrimSpace(r.URL.Query().Get("status"))
	if status != "" && status != "open" && status != "answered" && status != "closed" {
		writeErr(w, http.StatusBadRequest, "invalid status filter")
		return
	}
	items, err := s.Store.ListAdminSupportTickets(r.Context(), status, 100)
	if err != nil {
		storeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, items)
}

// handleAdminSupportReply replies to a vendor support ticket and emails the vendor.
func (s *Server) handleAdminSupportReply(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	var req struct {
		Reply  string `json:"reply"`
		Status string `json:"status"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	reply := sanitizeText(req.Reply, 2000)
	if reply == "" {
		writeErr(w, http.StatusBadRequest, "reply is required")
		return
	}
	status := "answered"
	if req.Status == "closed" {
		status = "closed"
	}
	adminID := auth.FromContext(r.Context()).Subject
	tkt, err := s.Store.ReplySupportTicket(r.Context(), id, adminID, reply, status)
	if err != nil {
		storeErr(w, err)
		return
	}
	if tkt.VendorID == nil {
		s.emailTravellerTicketReply(r.Context(), tkt, reply) // email_lifecycle_send.go: a traveller's ticket
	} else if tkt.UserEmail != "" {
		_ = s.queueEmail(r.Context(), outEmail{Key: emailSupportReply, To: tkt.UserEmail, ToUserID: tkt.UserID,
			Subject: "Re: " + tkt.Subject, HTML: supportReplyEmailHTML(tkt.Subject, reply, s.VendorAppURL+"/support")})
	}
	writeJSON(w, http.StatusOK, tkt)
}

// handleAdminGrowth returns daily or weekly time-series growth metrics.
func (s *Server) handleAdminGrowth(w http.ResponseWriter, r *http.Request) {
	granularity := r.URL.Query().Get("granularity")
	if granularity != "weekly" {
		granularity = "daily"
	}
	points, err := s.Store.AdminGrowthSeries(r.Context(), granularity, 30)
	if err != nil {
		storeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"granularity": granularity,
		"points":      points,
	})
}
