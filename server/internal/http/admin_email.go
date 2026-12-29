package httpapi

// Admin email log viewer and suppression list (Command Center > Emails).
//
// email.view: search the log, read an email as it was sent, export the
// log, see the suppression list. email.manage: resend an email, block an
// address by hand, or lift a suppression.
//
// Security emails (reset links, setup links, PINs) are never shown or
// resent: their bodies hold one-time secrets, and the store drops those
// bodies as soon as the send is finished.

import (
	"encoding/csv"
	"errors"
	"fmt"
	"log"
	"net/http"
	"net/mail"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/spotto/server/internal/auth"
	"github.com/spotto/server/internal/store/postgres"
)

const (
	PermEmailView   = "email.view"
	PermEmailManage = "email.manage"
)

// emailExportLimit caps one CSV export.
const emailExportLimit = 10000

func emailFilterFrom(r *http.Request) postgres.EmailFilter {
	q := r.URL.Query()
	f := postgres.EmailFilter{
		Status:    q.Get("status"),
		Key:       q.Get("key"),
		Category:  q.Get("category"),
		Recipient: strings.TrimSpace(q.Get("to")),
		Before:    q.Get("before"),
	}
	if q.Get("from") != "" || q.Get("until") != "" {
		// parseRange reads "from" and "to"; "to" is the recipient here, so
		// the end date travels as "until".
		if d, err := parseLocalDate(q.Get("from")); err == nil {
			f.Since = d
		}
		if d, err := parseLocalDate(q.Get("until")); err == nil {
			f.Until = d.AddDate(0, 0, 1)
		}
	}
	if n, err := strconv.Atoi(q.Get("limit")); err == nil && n > 0 && n <= 500 {
		f.Limit = n
	}
	return f
}

type adminEmailPage struct {
	Items []postgres.EmailMessage `json:"items"`
	// Next is the before= value for the next page; empty on the last one.
	Next string `json:"next,omitempty"`
	// Counts is emails by status over the last 7 days (first page only).
	Counts map[string]int `json:"counts,omitempty"`
}

func (s *Server) handleAdminEmails(w http.ResponseWriter, r *http.Request) {
	f := emailFilterFrom(r)
	if f.Limit == 0 {
		f.Limit = 100
	}
	want := f.Limit
	f.Limit++ // one extra row says whether there is a next page
	items, err := s.Store.ListEmails(r.Context(), f)
	if err != nil {
		storeErr(w, err)
		return
	}
	page := adminEmailPage{Items: items}
	if len(items) > want {
		page.Items = items[:want]
		page.Next = page.Items[want-1].ID
	}
	if f.Before == "" {
		if page.Counts, err = s.Store.EmailStatusCounts(r.Context(), time.Now().Add(-7*24*time.Hour)); err != nil {
			storeErr(w, err)
			return
		}
	}
	writeJSON(w, http.StatusOK, page)
}

func (s *Server) handleAdminEmailCatalog(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, emailCatalog)
}

type adminEmailDetail struct {
	Email postgres.EmailMessage `json:"email"`
	// BodyHidden: a security email, whose body is never shown.
	BodyHidden bool `json:"bodyHidden"`
	// BodyRemoved: the body was dropped by the 30-day retention.
	BodyRemoved bool `json:"bodyRemoved"`
	// Suppressed is the address's suppression reason, if it has one.
	Suppressed string `json:"suppressed,omitempty"`
	// ResendBlocked says why this email can't be resent, if it can't.
	ResendBlocked string `json:"resendBlocked,omitempty"`
}

func (s *Server) adminEmailDetail(r *http.Request, id string) (adminEmailDetail, error) {
	m, err := s.Store.EmailByID(r.Context(), id)
	if err != nil {
		return adminEmailDetail{}, fmt.Errorf("load email %s: %w", id, err)
	}
	d := adminEmailDetail{Email: m}
	if m.Category == postgres.EmailSecurity {
		d.BodyHidden = true
		d.Email.HTML, d.Email.Text = "", ""
	} else if m.BodiesClearedAt != nil || (m.HTML == "" && m.Text == "") {
		d.BodyRemoved = true
	}
	if d.Suppressed, err = s.Store.EmailSuppression(r.Context(), m.To); err != nil {
		return d, fmt.Errorf("check suppression for email %s: %w", id, err)
	}
	switch {
	case d.BodyHidden:
		d.ResendBlocked = "Security emails hold one-time links or codes, so they can't be resent. Ask the person to start again (for example, request a new reset link)."
	case d.BodyRemoved:
		d.ResendBlocked = "The email's content was removed after 30 days, so it can't be resent."
	case d.Suppressed != "" && postgres.SuppressionBlocks(d.Suppressed, m.Category):
		d.ResendBlocked = "This address is on the suppression list. Remove it there first if the person has fixed their mailbox."
	case m.Status == postgres.EmailQueued:
		d.ResendBlocked = "This email is still queued to send."
	}
	return d, nil
}

func (s *Server) handleAdminEmail(w http.ResponseWriter, r *http.Request) {
	d, err := s.adminEmailDetail(r, chi.URLParam(r, "id"))
	if err != nil {
		storeErr(w, err)
		return
	}
	if d.Email.HTML != "" || d.Email.Text != "" {
		// Reading someone's email is access to their personal details.
		s.logAdminAction(r.Context(), "email.view", "email", d.Email.ID, map[string]any{"key": d.Email.Key, "to": d.Email.To})
	}
	writeJSON(w, http.StatusOK, d)
}

func (s *Server) handleAdminEmailExport(w http.ResponseWriter, r *http.Request) {
	f := emailFilterFrom(r)
	f.Before = ""
	f.Limit = emailExportLimit
	items, err := s.Store.ListEmails(r.Context(), f)
	if err != nil {
		storeErr(w, err)
		return
	}
	s.logAdminAction(r.Context(), "email.export", "email", "", map[string]any{
		"rows": len(items), "status": f.Status, "key": f.Key, "to": f.Recipient, "from": r.URL.Query().Get("from"), "until": r.URL.Query().Get("until"),
	})
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="spotto-emails.csv"`)
	w.Header().Set("Cache-Control", "no-store")
	cw := csv.NewWriter(w)
	_ = cw.Write([]string{"id", "created_at", "email", "category", "to", "subject", "status", "provider", "provider_message_id", "attempts", "sent_at", "delivered_at", "error", "detail"})
	ts := func(t *time.Time) string {
		if t == nil {
			return ""
		}
		return t.UTC().Format(time.RFC3339)
	}
	for _, m := range items {
		_ = cw.Write([]string{m.ID, m.CreatedAt.UTC().Format(time.RFC3339), m.Key, m.Category, csvSafe(m.To), csvSafe(m.Subject),
			m.Status, m.Provider, m.ProviderMessageID, strconv.Itoa(m.Attempts), ts(m.SentAt), ts(m.DeliveredAt), csvSafe(m.Error), csvSafe(m.Detail)})
	}
	cw.Flush()
	if err := cw.Error(); err != nil {
		// Headers are already sent; all that's left is to say why the file is short.
		log.Printf("admin email export: write CSV (%d rows): %v", len(items), err)
	}
}

func (s *Server) handleAdminEmailResend(w http.ResponseWriter, r *http.Request) {
	d, err := s.adminEmailDetail(r, chi.URLParam(r, "id"))
	if err != nil {
		storeErr(w, err)
		return
	}
	if d.ResendBlocked != "" {
		writeErr(w, http.StatusConflict, d.ResendBlocked)
		return
	}
	m, err := s.Store.EmailByID(r.Context(), d.Email.ID)
	if err != nil {
		storeErr(w, err)
		return
	}
	id, _, err := s.Store.QueueEmail(r.Context(), postgres.NewEmail{
		Key: m.Key, Category: m.Category, To: m.To, ToUserID: m.ToUserID,
		Subject: m.Subject, HTML: m.HTML, Text: m.Text,
	})
	if errors.Is(err, postgres.ErrNoJobQueue) {
		writeErr(w, http.StatusServiceUnavailable, "The email queue isn't running, so nothing was resent. Please try again later.")
		return
	}
	if err != nil {
		storeErr(w, err)
		return
	}
	s.logAdminAction(r.Context(), "email.resend", "email", m.ID, map[string]any{"newId": id, "key": m.Key, "to": m.To})
	writeJSON(w, http.StatusAccepted, map[string]string{"id": id})
}

func (s *Server) handleAdminEmailSuppressions(w http.ResponseWriter, r *http.Request) {
	list, err := s.Store.ListEmailSuppressions(r.Context(), r.URL.Query().Get("q"), 500)
	if err != nil {
		storeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, list)
}

// cleanEmailAddress accepts a bare address ("a@b.com"), lowercased.
func cleanEmailAddress(raw string) (string, bool) {
	raw = strings.TrimSpace(raw)
	a, err := mail.ParseAddress(raw)
	if err != nil || a.Address != raw || len(raw) > 320 {
		return "", false
	}
	return postgres.NormalizeEmailAddress(raw), true
}

func (s *Server) handleAdminAddEmailSuppression(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Address string `json:"address"`
		Note    string `json:"note"`
	}
	if !readJSON(w, r, &in) {
		return
	}
	addr, ok := cleanEmailAddress(in.Address)
	if !ok {
		writeErr(w, http.StatusBadRequest, "Please enter one email address, like name@example.com.")
		return
	}
	note := strings.TrimSpace(in.Note)
	if len(note) > 500 {
		note = note[:500]
	}
	by := ""
	if c := auth.FromContext(r.Context()); c != nil {
		by = c.Subject
	}
	if err := s.Store.AddEmailSuppression(r.Context(), addr, postgres.SuppressManual, "admin", note, by); err != nil {
		storeErr(w, err)
		return
	}
	got, err := s.Store.SuppressedAddressByAddress(r.Context(), addr)
	if err != nil {
		storeErr(w, err)
		return
	}
	s.logAdminAction(r.Context(), "email.suppress", "email_address", addr, map[string]any{"reason": got.Reason, "note": note})
	writeJSON(w, http.StatusOK, got)
}

func (s *Server) handleAdminRemoveEmailSuppression(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Address string `json:"address"`
		Reason  string `json:"reason"`
	}
	if !readJSON(w, r, &in) {
		return
	}
	addr := postgres.NormalizeEmailAddress(in.Address)
	reason := strings.TrimSpace(in.Reason)
	if len(reason) < 3 {
		writeErr(w, http.StatusBadRequest, "Please say why this address can receive email again.")
		return
	}
	prev, err := s.Store.SuppressedAddressByAddress(r.Context(), addr)
	if err != nil {
		storeErr(w, err)
		return
	}
	removed, err := s.Store.RemoveEmailSuppression(r.Context(), addr)
	if err != nil {
		storeErr(w, err)
		return
	}
	if !removed {
		writeErr(w, http.StatusNotFound, "That address isn't on the suppression list.")
		return
	}
	if len(reason) > 500 {
		reason = reason[:500]
	}
	s.logAdminAction(r.Context(), "email.unsuppress", "email_address", addr, map[string]any{
		"was": prev.Reason, "source": prev.Source, "reason": reason,
	})
	writeJSON(w, http.StatusOK, map[string]any{"removed": addr})
}
