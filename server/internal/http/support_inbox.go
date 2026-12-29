package httpapi

import (
	"context"
	"errors"
	"log"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/go-chi/chi/v5"

	"github.com/spotto/server/internal/auth"
	"github.com/spotto/server/internal/bgjobs"
	"github.com/spotto/server/internal/brand"
	"github.com/spotto/server/internal/domain"
	"github.com/spotto/server/internal/media"
	"github.com/spotto/server/internal/store/postgres"
)

// Shared Support inbox: travellers open tickets from the app
// (/me/support), vendors keep /vendor/support, and admins answer both from
// one inbox with filters, assignees, internal notes, canned replies and an
// SLA highlight. Storage: store/postgres/support_inbox.go (migration 180).

const (
	supportMessageMax = 2000
	supportSubjectMax = 160
)

// supportSLA is how long a ticket may wait on staff before the inbox
// highlights it (SUPPORT_SLA_HOURS, default 24).
func supportSLA() time.Duration {
	return time.Duration(envIntInRange("SUPPORT_SLA_HOURS", 24, 1, 720)) * time.Hour
}

// supportTicketsPerDay caps how many tickets one traveller can open in 24
// hours (SUPPORT_TICKETS_PER_DAY, default 5), so the inbox can't be flooded.
func supportTicketsPerDay() int {
	return envIntInRange("SUPPORT_TICKETS_PER_DAY", 5, 1, 100)
}

// supportOverdue reports whether an open ticket has waited on staff longer
// than the SLA.
func supportOverdue(t domain.SupportTicket, now time.Time, sla time.Duration) bool {
	return t.Status == domain.SupportStatusOpen && t.AwaitingSince != nil && now.Sub(*t.AwaitingSince) > sla
}

// supportSubject is the ticket subject: what the traveller typed, or the
// category and the start of the message when they left it blank.
func supportSubject(subject, category, message string) string {
	if s := sanitizeText(subject, supportSubjectMax); s != "" {
		return s
	}
	label := map[string]string{
		"booking": "Booking", "payment": "Payment", "account": "Account",
		"place_info": "Place info", "other": "Question",
	}[category]
	if label == "" {
		label = "Question"
	}
	first := strings.Join(strings.Fields(message), " ")
	if utf8.RuneCountInString(first) > 60 {
		first = string([]rune(first)[:60]) + "…"
	}
	return label + ": " + first
}

// registerTravellerSupportRoutes adds the traveller's own ticket routes
// (inside the authenticated group).
func (s *Server) registerTravellerSupportRoutes(r chi.Router) {
	r.Get("/me/support", s.handleMySupportList)
	r.Post("/me/support", s.handleMySupportCreate)
	r.Get("/me/support/{id}", s.handleMySupportGet)
	r.Post("/me/support/{id}/reply", s.handleMySupportReply)
}

// registerSupportInboxAdminRoutes adds the admin inbox routes (inside the
// admin group, which audit-logs every write).
func (s *Server) registerSupportInboxAdminRoutes(r chi.Router) {
	view := s.RequireAdminPermission("users.view")
	reply := s.RequireAdminPermission(PermSupportReply)
	r.With(view).Get("/admin/support", s.handleAdminSupportInbox)
	r.With(view).Get("/admin/support/meta", s.handleAdminSupportMeta)
	r.With(view).Get("/admin/support/canned", s.handleAdminSupportCannedList)
	r.With(reply).Post("/admin/support/canned", s.handleAdminSupportCannedSave)
	r.With(reply).Put("/admin/support/canned/{cannedId}", s.handleAdminSupportCannedSave)
	r.With(reply).Delete("/admin/support/canned/{cannedId}", s.handleAdminSupportCannedDelete)
	r.With(view).Get("/admin/support/{id}", s.handleAdminSupportTicket)
	r.With(reply).Patch("/admin/support/{id}", s.handleAdminSupportUpdate)
	r.With(reply).Post("/admin/support/{id}/reply", s.handleAdminSupportPost)
}

// ---- traveller ----

// requireTravellerSupport lets only traveller accounts use /me/support
// (vendors have /vendor/support; admins answer tickets, not open them).
func requireTravellerSupport(w http.ResponseWriter, r *http.Request) (*auth.Claims, bool) {
	c := auth.FromContext(r.Context())
	if c == nil || c.Role != domain.RoleTraveller {
		writeErr(w, http.StatusForbidden, "Support tickets here are for traveller accounts.")
		return nil, false
	}
	return c, true
}

// travellerTicketView strips staff-only fields from a ticket.
func travellerTicketView(t domain.SupportTicket) domain.SupportTicket {
	t.AssigneeID, t.AssigneeName = nil, ""
	t.RepliedBy = nil
	t.UserEmail, t.UserName = "", ""
	t.VendorID, t.VendorName = nil, ""
	t.Overdue = false
	return t
}

// travellerMessageView hides which staff member wrote a reply.
func (s *Server) travellerMessageView(msgs []domain.SupportMessage) []domain.SupportMessage {
	out := make([]domain.SupportMessage, 0, len(msgs))
	for _, m := range msgs {
		if m.Internal {
			continue
		}
		if m.AuthorKind == "staff" {
			m.AuthorID = nil
			m.AuthorName = brand.Name + " support"
		}
		m.AttachmentURL = s.signSupportAttachment(m.AttachmentURL)
		out = append(out, m)
	}
	return out
}

func (s *Server) signSupportAttachment(u string) string {
	if u == "" {
		return ""
	}
	return s.signMediaPath(u)
}

// supportAttachment checks a screenshot the traveller uploaded first
// (POST /media/presign + confirm, ownerType "user", role "support") and
// returns its stored path.
func (s *Server) supportAttachment(ctx context.Context, userID, mediaID string) (string, error) {
	mediaID = strings.TrimSpace(mediaID)
	if mediaID == "" {
		return "", nil
	}
	m, err := s.Store.MediaByID(ctx, mediaID)
	if err != nil && !errors.Is(err, postgres.ErrNotFound) {
		log.Printf("support: load screenshot failed (user_id=%s media_id=%s): %v", userID, mediaID, err)
	}
	if err != nil || m.OwnerType != "user" || m.OwnerID != userID || m.Role != "support" || m.Kind != media.KindImage {
		return "", errSupportAttachment
	}
	return m.URL, nil
}

// errSupportAttachment's text is shown to the traveller as is.
var errSupportAttachment = errors.New("That screenshot couldn't be attached. Please upload it again.")

func (s *Server) handleMySupportList(w http.ResponseWriter, r *http.Request) {
	c, ok := requireTravellerSupport(w, r)
	if !ok {
		return
	}
	items, err := s.Store.ListUserSupportTickets(r.Context(), c.Subject, domain.SupportAudienceTraveller, 50)
	if err != nil {
		storeErr(w, err)
		return
	}
	for i := range items {
		items[i] = travellerTicketView(items[i])
	}
	writeJSON(w, http.StatusOK, items)
}

func (s *Server) handleMySupportCreate(w http.ResponseWriter, r *http.Request) {
	c, ok := requireTravellerSupport(w, r)
	if !ok {
		return
	}
	var req struct {
		Category          string `json:"category"`
		Subject           string `json:"subject"`
		Message           string `json:"message"`
		BookingID         string `json:"bookingId"`
		PlaceID           string `json:"placeId"`
		AttachmentMediaID string `json:"attachmentMediaId"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	ctx := r.Context()
	message := sanitizeText(req.Message, supportMessageMax)
	if message == "" {
		writeErr(w, http.StatusBadRequest, "Tell us what you need help with.")
		return
	}
	category := strings.TrimSpace(req.Category)
	if category == "" {
		category = "other"
	}
	if !domain.ValidSupportCategory(category) {
		writeErr(w, http.StatusBadRequest, "Choose what your question is about.")
		return
	}
	n, err := s.Store.CountUserTicketsSince(ctx, c.Subject, domain.SupportAudienceTraveller, time.Now().Add(-24*time.Hour))
	if err != nil {
		storeErr(w, err)
		return
	}
	if n >= supportTicketsPerDay() {
		writeErr(w, http.StatusTooManyRequests, "You've opened several requests today. Please reply on one of them and we'll get back to you.")
		return
	}
	t := domain.SupportTicket{
		UserID:   c.Subject,
		Audience: domain.SupportAudienceTraveller,
		Category: category,
		Subject:  supportSubject(req.Subject, category, message),
		Message:  message,
	}
	if id := strings.TrimSpace(req.BookingID); id != "" {
		placeID, err := s.Store.TravellerBookingForSupport(ctx, c.Subject, id)
		if errors.Is(err, postgres.ErrNotFound) {
			writeErr(w, http.StatusBadRequest, "That booking isn't on your account.")
			return
		} else if err != nil {
			storeErr(w, err)
			return
		}
		t.BookingID = &id
		t.PlaceID = placeID
	}
	if id := strings.TrimSpace(req.PlaceID); id != "" && t.PlaceID == "" {
		ok, err := s.Store.PlaceExistsForSupport(ctx, id)
		if err != nil {
			storeErr(w, err)
			return
		}
		if !ok {
			writeErr(w, http.StatusBadRequest, "We couldn't find that place.")
			return
		}
		t.PlaceID = id
	}
	attachment, err := s.supportAttachment(ctx, c.Subject, req.AttachmentMediaID)
	if err != nil {
		writeErr(w, http.StatusBadRequest, errSupportAttachment.Error())
		return
	}
	tkt, err := s.Store.CreateSupportTicketThread(ctx, t, attachment)
	if err != nil {
		storeErr(w, err)
		return
	}
	s.supportTicketOpened(ctx, tkt)
	msgs, _ := s.Store.SupportMessages(ctx, tkt.ID, false)
	writeJSON(w, http.StatusCreated, map[string]any{
		"ticket": travellerTicketView(tkt), "messages": s.travellerMessageView(msgs),
	})
}

// myTicket loads a ticket and checks it is the caller's traveller ticket.
func (s *Server) myTicket(w http.ResponseWriter, r *http.Request, userID string) (domain.SupportTicket, bool) {
	t, err := s.Store.SupportTicketByID(r.Context(), chi.URLParam(r, "id"))
	if err == nil && (t.UserID != userID || t.Audience != domain.SupportAudienceTraveller) {
		err = postgres.ErrNotFound
	}
	if err != nil {
		storeErr(w, err)
		return t, false
	}
	return t, true
}

func (s *Server) handleMySupportGet(w http.ResponseWriter, r *http.Request) {
	c, ok := requireTravellerSupport(w, r)
	if !ok {
		return
	}
	t, ok := s.myTicket(w, r, c.Subject)
	if !ok {
		return
	}
	msgs, err := s.Store.SupportMessages(r.Context(), t.ID, false)
	if err != nil {
		storeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ticket": travellerTicketView(t), "messages": s.travellerMessageView(msgs),
	})
}

func (s *Server) handleMySupportReply(w http.ResponseWriter, r *http.Request) {
	c, ok := requireTravellerSupport(w, r)
	if !ok {
		return
	}
	var req struct {
		Message           string `json:"message"`
		AttachmentMediaID string `json:"attachmentMediaId"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	message := sanitizeText(req.Message, supportMessageMax)
	if message == "" {
		writeErr(w, http.StatusBadRequest, "Write a message first.")
		return
	}
	attachment, err := s.supportAttachment(r.Context(), c.Subject, req.AttachmentMediaID)
	if err != nil {
		writeErr(w, http.StatusBadRequest, errSupportAttachment.Error())
		return
	}
	m, err := s.Store.AddSupportUserMessage(r.Context(), chi.URLParam(r, "id"), c.Subject, domain.SupportAudienceTraveller, message, attachment)
	if err != nil {
		storeErr(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, s.travellerMessageView([]domain.SupportMessage{m})[0])
}

// ---- admin ----

func (s *Server) handleAdminSupportInbox(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	f := domain.SupportTicketFilter{
		Audience: strings.TrimSpace(q.Get("audience")),
		Category: strings.TrimSpace(q.Get("category")),
		Status:   strings.TrimSpace(q.Get("status")),
		Assignee: strings.TrimSpace(q.Get("assignee")),
		Limit:    100,
	}
	if f.Audience != "" && f.Audience != domain.SupportAudienceTraveller && f.Audience != domain.SupportAudienceVendor {
		writeErr(w, http.StatusBadRequest, "Pick an audience filter from the list (traveller or vendor).")
		return
	}
	if f.Category != "" && !domain.ValidSupportCategory(f.Category) {
		writeErr(w, http.StatusBadRequest, "Pick a category filter from the list.")
		return
	}
	if f.Status != "" && !domain.ValidSupportStatus(f.Status) {
		writeErr(w, http.StatusBadRequest, "Pick a status filter from the list.")
		return
	}
	if f.Assignee == "me" {
		f.Assignee = auth.FromContext(r.Context()).Subject
	}
	now, sla := time.Now(), supportSLA()
	if q.Get("overdue") == "1" {
		before := now.Add(-sla)
		f.OverdueBefore = &before
	}
	items, err := s.Store.ListSupportInbox(r.Context(), f)
	if err != nil {
		storeErr(w, err)
		return
	}
	for i := range items {
		items[i].Overdue = supportOverdue(items[i], now, sla)
	}
	writeJSON(w, http.StatusOK, items)
}

// handleAdminSupportMeta returns what the inbox filters and pickers need.
func (s *Server) handleAdminSupportMeta(w http.ResponseWriter, r *http.Request) {
	assignees, err := s.Store.ListSupportAssignees(r.Context())
	if err != nil {
		storeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"slaHours":   int(supportSLA() / time.Hour),
		"categories": domain.SupportCategories,
		"assignees":  assignees,
	})
}

func (s *Server) handleAdminSupportTicket(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	t, err := s.Store.SupportTicketByID(ctx, chi.URLParam(r, "id"))
	if err != nil {
		storeErr(w, err)
		return
	}
	t.Overdue = supportOverdue(t, time.Now(), supportSLA())
	msgs, err := s.Store.SupportMessages(ctx, t.ID, true)
	if err != nil {
		storeErr(w, err)
		return
	}
	for i := range msgs {
		msgs[i].AttachmentURL = s.signSupportAttachment(msgs[i].AttachmentURL)
	}
	out := map[string]any{"ticket": t, "messages": msgs}
	if t.BookingID != nil {
		if b, err := s.Store.SupportBooking(ctx, *t.BookingID); err == nil {
			out["booking"] = b
		} else if !errors.Is(err, postgres.ErrNotFound) {
			log.Printf("support: load ticket booking failed, ticket shown without it (ticket_id=%s booking_id=%s): %v", t.ID, *t.BookingID, err)
		}
	}
	writeJSON(w, http.StatusOK, out)
}

// handleAdminSupportPost adds a staff reply (pushed/emailed to the user) or
// an internal note (staff only). "reply" is the old field name, still taken.
func (s *Server) handleAdminSupportPost(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Body     string `json:"body"`
		Reply    string `json:"reply"`
		Internal bool   `json:"internal"`
		Status   string `json:"status"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	body := req.Body
	if strings.TrimSpace(body) == "" {
		body = req.Reply
	}
	body = sanitizeText(body, supportMessageMax)
	if body == "" {
		writeErr(w, http.StatusBadRequest, "Write a reply first.")
		return
	}
	ctx := r.Context()
	adminID := auth.FromContext(ctx).Subject
	t, m, err := s.Store.AddSupportStaffMessage(ctx, chi.URLParam(r, "id"), adminID, body, req.Internal, req.Status)
	if err != nil {
		storeErr(w, err)
		return
	}
	action := "support.reply"
	if req.Internal {
		action = "support.note"
	} else {
		s.supportStaffReplied(ctx, t, body)
	}
	s.logAdminAction(ctx, action, "support_ticket", t.ID, map[string]any{"status": t.Status, "audience": t.Audience})
	t.Overdue = supportOverdue(t, time.Now(), supportSLA())
	writeJSON(w, http.StatusOK, map[string]any{"ticket": t, "message": m})
}

func (s *Server) handleAdminSupportUpdate(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Status     *string `json:"status"`
		AssigneeID *string `json:"assigneeId"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	ctx := r.Context()
	if req.Status != nil && !domain.ValidSupportStatus(*req.Status) {
		writeErr(w, http.StatusBadRequest, "Pick a status from the list.")
		return
	}
	if req.AssigneeID != nil && *req.AssigneeID != "" {
		ok, err := s.Store.IsAdminUser(ctx, *req.AssigneeID)
		if err != nil {
			storeErr(w, err)
			return
		}
		if !ok {
			writeErr(w, http.StatusBadRequest, "Tickets can only be assigned to admin accounts.")
			return
		}
	}
	if req.Status == nil && req.AssigneeID == nil {
		writeErr(w, http.StatusBadRequest, "Choose a new status or assignee first.")
		return
	}
	t, err := s.Store.UpdateSupportTicket(ctx, chi.URLParam(r, "id"), postgres.SupportTicketUpdate{Status: req.Status, AssigneeID: req.AssigneeID})
	if err != nil {
		storeErr(w, err)
		return
	}
	meta := map[string]any{}
	if req.Status != nil {
		meta["status"] = *req.Status
	}
	if req.AssigneeID != nil {
		meta["assigneeId"] = *req.AssigneeID
	}
	s.logAdminAction(ctx, "support.update", "support_ticket", t.ID, meta)
	t.Overdue = supportOverdue(t, time.Now(), supportSLA())
	writeJSON(w, http.StatusOK, t)
}

func (s *Server) handleAdminSupportCannedList(w http.ResponseWriter, r *http.Request) {
	items, err := s.Store.ListSupportCannedReplies(r.Context())
	if err != nil {
		storeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, items)
}

func (s *Server) handleAdminSupportCannedSave(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Title string `json:"title"`
		Body  string `json:"body"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	c := domain.SupportCannedReply{
		ID:    chi.URLParam(r, "cannedId"),
		Title: sanitizeText(req.Title, 80),
		Body:  sanitizeText(req.Body, supportMessageMax),
	}
	if c.Title == "" || c.Body == "" {
		writeErr(w, http.StatusBadRequest, "A saved reply needs a title and text.")
		return
	}
	ctx := r.Context()
	if c.ID == "" {
		admin := auth.FromContext(ctx).Subject
		c.CreatedBy = &admin
	}
	saved, err := s.Store.SaveSupportCannedReply(ctx, c)
	if err != nil {
		storeErr(w, err)
		return
	}
	s.logAdminAction(ctx, "support.canned_save", "support_canned_reply", saved.ID, map[string]any{"title": saved.Title})
	writeJSON(w, http.StatusOK, saved)
}

func (s *Server) handleAdminSupportCannedDelete(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "cannedId")
	if err := s.Store.DeleteSupportCannedReply(r.Context(), id); err != nil {
		storeErr(w, err)
		return
	}
	s.logAdminAction(r.Context(), "support.canned_delete", "support_canned_reply", id, nil)
	writeJSON(w, http.StatusOK, map[string]bool{"deleted": true})
}

// ---- notifications ----

// supportTicketOpened tells the ops team about a new traveller ticket with
// the existing new-ticket email (vendor tickets do this in their own
// handler). A "we got your request" email to the traveller is left for the
// email work to add here.
func (s *Server) supportTicketOpened(ctx context.Context, t domain.SupportTicket) {
	who := t.UserName
	if who == "" {
		who = t.UserEmail
	}
	who = strings.TrimSpace(who + " (traveller)")
	body := supportTicketEmailHTML(who, t.Subject, t.Message, s.AdminAppURL+"/support?ticket="+t.ID)
	for _, to := range s.opsRecipients() {
		_ = s.queueEmail(ctx, outEmail{Key: emailSupportTicketNew, To: to,
			Subject: "[" + brand.Name + " Support] " + who + ": " + t.Subject, HTML: body,
			IdempotencyKey: emailSupportTicketNew + ":" + t.ID + ":" + to})
	}
}

// supportStaffReplied lets the user know about a staff reply: travellers
// get a push that opens the ticket in the app; vendors get the existing
// reply email. A reply email for travellers is a one-line hook here
// (supportTravellerReplyEmail) for the email work to fill in.
func (s *Server) supportStaffReplied(ctx context.Context, t domain.SupportTicket, reply string) {
	switch t.Audience {
	case domain.SupportAudienceTraveller:
		preview := strings.Join(strings.Fields(reply), " ")
		if utf8.RuneCountInString(preview) > 120 {
			preview = string([]rune(preview)[:120]) + "…"
		}
		s.enqueue(ctx, bgjobs.UserPush{
			UserID: t.UserID,
			Title:  brand.Name + " support replied",
			Body:   preview,
			Data:   map[string]string{"type": "support_reply", "ticketId": t.ID},
		}, nil)
		s.supportTravellerReplyEmail(ctx, t, reply)
	default:
		if t.UserEmail != "" {
			_ = s.queueEmail(ctx, outEmail{Key: emailSupportReply, To: t.UserEmail, ToUserID: t.UserID,
				Subject: "Re: " + t.Subject, HTML: supportReplyEmailHTML(t.Subject, reply, s.VendorAppURL+"/support")})
		}
	}
}

// supportTravellerReplyEmail emails a traveller the staff reply, beside
// the push (E12 lifecycle email, email_lifecycle_send.go).
func (s *Server) supportTravellerReplyEmail(ctx context.Context, t domain.SupportTicket, reply string) {
	s.emailTravellerTicketReply(ctx, t, reply)
}
