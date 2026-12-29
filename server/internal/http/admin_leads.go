package httpapi

// Admin Website leads page (Command Center > Website leads, ClickUp E13):
// contact form messages and newsletter sign-ups from the marketing website
// (public_leads, written by public_leads.go).
//
// leads.view:   list and search contact messages and newsletter
//               subscribers, export either list as CSV (exports are
//               audit-logged: they hold people's email addresses).
// leads.manage: set a contact message's status (new, replied, closed)
//               with an optional note, and mark a subscriber unsubscribed
//               (when they ask by email). Both are audit-logged.
//
// Subscriber states: confirmed (clicked the double opt-in link, once the
// website sends one), unconfirmed, unsubscribed.
//
// Settings (env, read when used):
//   LEADS_EXPORT_MAX_ROWS  rows in one CSV export, 100-100000 (default 10000)
//   LEADS_PAGE_MAX         rows the page may ask for at once, 10-500 (default 200)

import (
	"encoding/csv"
	"log"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/spotto/server/internal/auth"
	"github.com/spotto/server/internal/store/postgres"
)

const (
	PermLeadsView   = "leads.view"
	PermLeadsManage = "leads.manage"

	leadsPageDefault     = 50
	leadsNoteMax         = 1000
	leadsUnsubscribedVia = "admin"
)

func leadsExportMaxRows() int { return envIntInRange("LEADS_EXPORT_MAX_ROWS", 10000, 100, 100000) }
func leadsPageMax() int       { return envIntInRange("LEADS_PAGE_MAX", 200, 10, 500) }

func (s *Server) registerLeadsAdminRoutes(r chi.Router) {
	view := s.RequireAdminPermission(PermLeadsView, PermLeadsManage)
	manage := s.RequireAdminPermission(PermLeadsManage)
	r.With(view).Get("/admin/leads/contacts", s.handleAdminContactLeads)
	r.With(view).Get("/admin/leads/contacts/export.csv", s.handleAdminContactLeadsExport)
	r.With(manage).Put("/admin/leads/contacts/{id}", s.handleAdminUpdateContactLead)
	r.With(view).Get("/admin/leads/newsletter", s.handleAdminNewsletterLeads)
	r.With(view).Get("/admin/leads/newsletter/export.csv", s.handleAdminNewsletterLeadsExport)
	r.With(manage).Post("/admin/leads/newsletter/{id}/unsubscribe", s.handleAdminUnsubscribeNewsletterLead)
}

// leadFilterFrom reads status, q, limit and offset. valid checks status.
// It returns a message for the admin when a value is off.
func leadFilterFrom(r *http.Request, valid func(string) bool) (postgres.LeadFilter, string) {
	q := r.URL.Query()
	f := postgres.LeadFilter{
		Status: strings.TrimSpace(q.Get("status")),
		Query:  strings.TrimSpace(q.Get("q")),
		Limit:  leadsPageDefault,
	}
	if f.Status != "" && !valid(f.Status) {
		return f, "unknown status"
	}
	if len(f.Query) > 200 {
		f.Query = f.Query[:200]
	}
	if v := q.Get("limit"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 || n > leadsPageMax() {
			return f, "The page size (limit) must be between 1 and " + strconv.Itoa(leadsPageMax()) + "."
		}
		f.Limit = n
	}
	if v := q.Get("offset"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 0 {
			return f, "The offset must be 0 or more."
		}
		f.Offset = n
	}
	return f, ""
}

type adminContactLeadsPage struct {
	Items  []postgres.ContactLead `json:"items"`
	Total  int                    `json:"total"`
	Counts map[string]int         `json:"counts"`
}

func (s *Server) handleAdminContactLeads(w http.ResponseWriter, r *http.Request) {
	f, msg := leadFilterFrom(r, postgres.ValidLeadStatus)
	if msg != "" {
		writeErr(w, http.StatusBadRequest, msg)
		return
	}
	items, total, err := s.Store.ListContactLeads(r.Context(), f)
	if err != nil {
		storeErr(w, err)
		return
	}
	counts, err := s.Store.ContactLeadCounts(r.Context())
	if err != nil {
		storeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, adminContactLeadsPage{Items: items, Total: total, Counts: counts})
}

func (s *Server) handleAdminUpdateContactLead(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	var in struct {
		Status string  `json:"status"`
		Note   *string `json:"note"`
	}
	if !readJSON(w, r, &in) {
		return
	}
	if !postgres.ValidLeadStatus(in.Status) {
		writeErr(w, http.StatusBadRequest, "The status must be new, replied or closed.")
		return
	}
	prevStatus, prevNote, err := s.Store.ContactLeadStatus(r.Context(), id)
	if err != nil {
		storeErr(w, err)
		return
	}
	note := prevNote
	if in.Note != nil {
		note = strings.TrimSpace(*in.Note)
		if len(note) > leadsNoteMax {
			writeErr(w, http.StatusBadRequest, "Please keep the note under "+strconv.Itoa(leadsNoteMax)+" characters.")
			return
		}
	}
	by := ""
	if c := auth.FromContext(r.Context()); c != nil {
		by = c.Subject
	}
	if err := s.Store.SetContactLeadStatus(r.Context(), id, in.Status, note, by); err != nil {
		storeErr(w, err)
		return
	}
	s.logAdminAction(r.Context(), "lead.status", "public_lead", id, map[string]any{
		"from": prevStatus, "to": in.Status, "noteChanged": note != prevNote,
	})
	writeJSON(w, http.StatusOK, map[string]string{"id": id, "status": in.Status, "note": note})
}

type adminNewsletterLeadsPage struct {
	Items  []postgres.NewsletterLead `json:"items"`
	Total  int                       `json:"total"`
	Counts map[string]int            `json:"counts"`
}

func (s *Server) handleAdminNewsletterLeads(w http.ResponseWriter, r *http.Request) {
	f, msg := leadFilterFrom(r, postgres.ValidSubscriberState)
	if msg != "" {
		writeErr(w, http.StatusBadRequest, msg)
		return
	}
	items, total, err := s.Store.ListNewsletterLeads(r.Context(), f)
	if err != nil {
		storeErr(w, err)
		return
	}
	counts, err := s.Store.NewsletterLeadCounts(r.Context())
	if err != nil {
		storeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, adminNewsletterLeadsPage{Items: items, Total: total, Counts: counts})
}

func (s *Server) handleAdminUnsubscribeNewsletterLead(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	email, err := s.Store.UnsubscribeNewsletterLead(r.Context(), id, leadsUnsubscribedVia)
	if err != nil {
		storeErr(w, err)
		return
	}
	s.logAdminAction(r.Context(), "lead.unsubscribe", "public_lead", id, map[string]any{"email": email})
	writeJSON(w, http.StatusOK, map[string]string{"id": id, "state": postgres.SubscriberUnsubscribed})
}

func csvTime(t *time.Time) string {
	if t == nil {
		return ""
	}
	return t.UTC().Format(time.RFC3339)
}

func startLeadsCSV(w http.ResponseWriter, filename string) *csv.Writer {
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="`+filename+`"`)
	w.Header().Set("Cache-Control", "no-store")
	return csv.NewWriter(w)
}

func (s *Server) handleAdminContactLeadsExport(w http.ResponseWriter, r *http.Request) {
	f, msg := leadFilterFrom(r, postgres.ValidLeadStatus)
	if msg != "" {
		writeErr(w, http.StatusBadRequest, msg)
		return
	}
	f.Limit, f.Offset = leadsExportMaxRows(), 0
	items, _, err := s.Store.ListContactLeads(r.Context(), f)
	if err != nil {
		storeErr(w, err)
		return
	}
	s.logAdminAction(r.Context(), "lead.export", "public_lead", "contact", map[string]any{"rows": len(items), "status": f.Status, "q": f.Query})
	cw := startLeadsCSV(w, "spotto-contact-messages.csv")
	_ = cw.Write([]string{"id", "created_at", "name", "email", "who", "source", "status", "status_changed_at", "status_changed_by", "note", "message"})
	for _, c := range items {
		_ = cw.Write([]string{c.ID, c.CreatedAt.UTC().Format(time.RFC3339), csvSafe(c.Name), csvSafe(c.Email), csvSafe(c.Who), csvSafe(c.Source),
			c.Status, csvTime(c.StatusChangedAt), csvSafe(c.StatusChangedByEmail), csvSafe(c.Note), csvSafe(c.Message)})
	}
	cw.Flush()
	if err := cw.Error(); err != nil {
		log.Printf("admin leads export: write contact CSV (%d rows): %v", len(items), err)
	}
}

func (s *Server) handleAdminNewsletterLeadsExport(w http.ResponseWriter, r *http.Request) {
	f, msg := leadFilterFrom(r, postgres.ValidSubscriberState)
	if msg != "" {
		writeErr(w, http.StatusBadRequest, msg)
		return
	}
	f.Limit, f.Offset = leadsExportMaxRows(), 0
	items, _, err := s.Store.ListNewsletterLeads(r.Context(), f)
	if err != nil {
		storeErr(w, err)
		return
	}
	s.logAdminAction(r.Context(), "lead.export", "public_lead", "newsletter", map[string]any{"rows": len(items), "state": f.Status, "q": f.Query})
	cw := startLeadsCSV(w, "spotto-newsletter-subscribers.csv")
	_ = cw.Write([]string{"id", "created_at", "email", "source", "state", "confirmed_at", "unsubscribed_at", "unsubscribed_via"})
	for _, n := range items {
		_ = cw.Write([]string{n.ID, n.CreatedAt.UTC().Format(time.RFC3339), csvSafe(n.Email), csvSafe(n.Source), n.State,
			csvTime(n.ConfirmedAt), csvTime(n.UnsubscribedAt), n.UnsubscribeSource})
	}
	cw.Flush()
	if err := cw.Error(); err != nil {
		log.Printf("admin leads export: write newsletter CSV (%d rows): %v", len(items), err)
	}
}
