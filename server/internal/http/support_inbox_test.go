package httpapi_test

// Shared Support inbox (support_inbox.go): traveller tickets from the app,
// the admin inbox, notes, assignees, the SLA highlight and canned replies.
// Real Postgres; skips when it can't connect.

import (
	"net/http"
	"testing"
	"time"

	"github.com/spotto/server/internal/auth"
	"github.com/spotto/server/internal/config"
	"github.com/spotto/server/internal/domain"
)

func TestSupportInboxTravellerFlow(t *testing.T) {
	t.Setenv("SUPPORT_TICKETS_PER_DAY", "2")
	t.Setenv("SUPPORT_SLA_HOURS", "24")
	superEmail := "sup_support_" + time.Now().Format("150405.000000") + "@fixture.test"
	f := newBookingFixture(t, "gyms", func(c *config.Config) { c.SuperAdminEmails = []string{superEmail} })
	ctx := f.ctx

	pw, _ := auth.HashPassword("testpass123")
	adminID := "usr_sup_" + f.suffix
	must(t, f.store.CreateUser(ctx, domain.User{ID: adminID, Email: superEmail, Name: "Support Admin", PasswordHash: pw, Role: domain.RoleAdmin, CreatedAt: time.Now()}))
	t.Cleanup(func() {
		f.store.Pool.Exec(ctx, `DELETE FROM support_tickets WHERE user_id IN ($1,$2) OR vendor_id=$3`, f.travAID, f.travBID, f.vendor.ID)
		f.store.Pool.Exec(ctx, `DELETE FROM support_canned_replies WHERE created_by=$1`, adminID)
		f.store.Pool.Exec(ctx, `DELETE FROM users WHERE id=$1`, adminID)
	})
	adminTk := loginAs(t, f.srv, superEmail, "testpass123")

	// Traveller A's booking, and one of traveller B's.
	svc := f.service(domain.BookableService{Type: domain.BookingTypeTable})
	start := time.Now().Add(48 * time.Hour)
	for _, b := range []struct{ id, traveller string }{{"bkg_a_" + f.suffix, f.travAID}, {"bkg_b_" + f.suffix, f.travBID}} {
		_, err := f.store.Pool.Exec(ctx, `
			INSERT INTO bookings (id, code, vendor_id, service_id, type, place_id, traveller_id, start_at, end_at)
			VALUES ($1, upper($1), $2, $3, 'table', $4, $5, $6, $7)`,
			b.id, f.vendor.ID, svc.ID, f.placeID, b.traveller, start, start.Add(time.Hour))
		must(t, err)
	}

	type ticketResp struct {
		Ticket   domain.SupportTicket    `json:"ticket"`
		Messages []domain.SupportMessage `json:"messages"`
	}
	req := func(method, path, tok string, body any, out any) int {
		t.Helper()
		return doReqJSON(t, f.srv, method, path, tok, body, out)
	}

	// Validation and ownership of the booking link.
	if code := req(http.MethodPost, "/me/support", f.travATk, map[string]any{"category": "booking"}, nil); code != http.StatusBadRequest {
		t.Fatalf("no message: %d", code)
	}
	if code := req(http.MethodPost, "/me/support", f.travATk, map[string]any{"category": "nope", "message": "hi"}, nil); code != http.StatusBadRequest {
		t.Fatalf("bad category: %d", code)
	}
	if code := req(http.MethodPost, "/me/support", f.travATk, map[string]any{"category": "booking", "message": "hi", "bookingId": "bkg_b_" + f.suffix}, nil); code != http.StatusBadRequest {
		t.Fatalf("someone else's booking: %d", code)
	}
	if code := req(http.MethodGet, "/me/support", f.vendorTk, nil, nil); code != http.StatusForbidden {
		t.Fatalf("vendor on /me/support: %d", code)
	}

	// Open a ticket about the booking.
	var created ticketResp
	if code := req(http.MethodPost, "/me/support", f.travATk, map[string]any{
		"category": "payment", "message": "Where is my refund?", "bookingId": "bkg_a_" + f.suffix,
	}, &created); code != http.StatusCreated {
		t.Fatalf("create: %d", code)
	}
	tk := created.Ticket
	if tk.Audience != "traveller" || tk.Category != "payment" || tk.Status != "open" || tk.BookingID == nil ||
		tk.PlaceID != f.placeID || tk.AwaitingSince == nil || len(created.Messages) != 1 || tk.Subject != "Payment: Where is my refund?" {
		t.Fatalf("created ticket = %+v, messages %d", tk, len(created.Messages))
	}
	if code := req(http.MethodGet, "/me/support/"+tk.ID, f.travBTk, nil, nil); code != http.StatusNotFound {
		t.Fatalf("other traveller reads ticket: %d", code)
	}

	// The admin inbox shows it with the booking; the SLA highlight kicks in.
	var inbox []domain.SupportTicket
	if code := req(http.MethodGet, "/admin/support?audience=traveller&status=open", adminTk, nil, &inbox); code != http.StatusOK {
		t.Fatalf("inbox: %d", code)
	}
	found := false
	for _, it := range inbox {
		if it.ID == tk.ID {
			found = true
			if it.Overdue || it.BookingCode == "" {
				t.Fatalf("inbox row = %+v", it)
			}
		}
	}
	if !found {
		t.Fatal("ticket not in traveller inbox")
	}
	must(t, execErr(f.store.Pool.Exec(ctx, `UPDATE support_tickets SET awaiting_since = now() - interval '25 hours' WHERE id=$1`, tk.ID)))
	inbox = nil
	req(http.MethodGet, "/admin/support?overdue=1", adminTk, nil, &inbox)
	if len(inbox) == 0 || !containsTicket(inbox, tk.ID) {
		t.Fatalf("overdue filter missed the ticket: %d rows", len(inbox))
	}
	var detail struct {
		Ticket   domain.SupportTicket          `json:"ticket"`
		Messages []domain.SupportMessage       `json:"messages"`
		Booking  *domain.SupportBookingSummary `json:"booking"`
	}
	req(http.MethodGet, "/admin/support/"+tk.ID, adminTk, nil, &detail)
	if !detail.Ticket.Overdue || detail.Booking == nil || detail.Booking.Code == "" || detail.Ticket.UserEmail == "" {
		t.Fatalf("admin detail = %+v booking %+v", detail.Ticket, detail.Booking)
	}

	// An internal note stays staff-only and changes nothing.
	if code := req(http.MethodPost, "/admin/support/"+tk.ID+"/reply", adminTk, map[string]any{"body": "Checking with PayHere", "internal": true}, nil); code != http.StatusOK {
		t.Fatalf("note: %d", code)
	}
	// A reply: waiting on user, SLA clock stopped.
	var replied struct {
		Ticket domain.SupportTicket `json:"ticket"`
	}
	if code := req(http.MethodPost, "/admin/support/"+tk.ID+"/reply", adminTk, map[string]any{"body": "Refund sent today."}, &replied); code != http.StatusOK {
		t.Fatalf("reply: %d", code)
	}
	if replied.Ticket.Status != "answered" || replied.Ticket.AwaitingSince != nil || replied.Ticket.Overdue {
		t.Fatalf("after reply = %+v", replied.Ticket)
	}

	var mine ticketResp
	req(http.MethodGet, "/me/support/"+tk.ID, f.travATk, nil, &mine)
	if len(mine.Messages) != 2 {
		t.Fatalf("traveller sees %d messages, want 2 (note hidden)", len(mine.Messages))
	}
	staff := mine.Messages[1]
	if staff.AuthorKind != "staff" || staff.AuthorID != nil || staff.Body != "Refund sent today." || mine.Ticket.AssigneeID != nil {
		t.Fatalf("traveller view of reply = %+v", staff)
	}
	req(http.MethodGet, "/admin/support/"+tk.ID, adminTk, nil, &detail)
	if len(detail.Messages) != 3 || !detail.Messages[1].Internal {
		t.Fatalf("admin sees %d messages", len(detail.Messages))
	}

	// The traveller writes back: open again.
	if code := req(http.MethodPost, "/me/support/"+tk.ID+"/reply", f.travATk, map[string]any{"message": "Thanks, not here yet"}, nil); code != http.StatusCreated {
		t.Fatalf("traveller reply: %d", code)
	}
	if code := req(http.MethodPost, "/me/support/"+tk.ID+"/reply", f.travBTk, map[string]any{"message": "hijack"}, nil); code != http.StatusNotFound {
		t.Fatalf("other traveller reply: %d", code)
	}
	req(http.MethodGet, "/me/support/"+tk.ID, f.travATk, nil, &mine)
	if mine.Ticket.Status != "open" || mine.Ticket.AwaitingSince == nil {
		t.Fatalf("after traveller reply = %+v", mine.Ticket)
	}

	// Assign and resolve.
	var upd domain.SupportTicket
	if code := req(http.MethodPatch, "/admin/support/"+tk.ID, adminTk, map[string]any{"assigneeId": f.travAID}, nil); code != http.StatusBadRequest {
		t.Fatalf("assign to traveller: %d", code)
	}
	if code := req(http.MethodPatch, "/admin/support/"+tk.ID, adminTk, map[string]any{"assigneeId": adminID, "status": "closed"}, &upd); code != http.StatusOK {
		t.Fatalf("assign: %d", code)
	}
	if upd.AssigneeID == nil || *upd.AssigneeID != adminID || upd.AssigneeName != "Support Admin" || upd.Status != "closed" || upd.AwaitingSince != nil {
		t.Fatalf("after assign = %+v", upd)
	}
	inbox = nil
	req(http.MethodGet, "/admin/support?assignee=me", adminTk, nil, &inbox)
	if !containsTicket(inbox, tk.ID) {
		t.Fatal("assignee=me missed the ticket")
	}
	var unassigned domain.SupportTicket
	req(http.MethodPatch, "/admin/support/"+tk.ID, adminTk, map[string]any{"assigneeId": ""}, &unassigned)
	if unassigned.ID != tk.ID || unassigned.AssigneeID != nil {
		t.Fatalf("unassign = %+v", unassigned)
	}

	// Daily cap (2 in this test): one more is fine, the third is refused.
	if code := req(http.MethodPost, "/me/support", f.travATk, map[string]any{"message": "Another one"}, nil); code != http.StatusCreated {
		t.Fatalf("second ticket: %d", code)
	}
	if code := req(http.MethodPost, "/me/support", f.travATk, map[string]any{"message": "Third"}, nil); code != http.StatusTooManyRequests {
		t.Fatalf("third ticket: %d, want 429", code)
	}
	var list []domain.SupportTicket
	req(http.MethodGet, "/me/support", f.travATk, nil, &list)
	if len(list) != 2 {
		t.Fatalf("traveller list = %d, want 2", len(list))
	}

	// Canned replies.
	var canned domain.SupportCannedReply
	if code := req(http.MethodPost, "/admin/support/canned", adminTk, map[string]any{"title": "Refund timing", "body": "Refunds take 5-7 days."}, &canned); code != http.StatusOK || canned.ID == "" {
		t.Fatalf("canned create: %d %+v", code, canned)
	}
	if code := req(http.MethodPut, "/admin/support/canned/"+canned.ID, adminTk, map[string]any{"title": "Refunds", "body": "Refunds take 5-7 working days."}, &canned); code != http.StatusOK || canned.Title != "Refunds" {
		t.Fatalf("canned update: %d %+v", code, canned)
	}
	if code := req(http.MethodDelete, "/admin/support/canned/"+canned.ID, adminTk, nil, nil); code != http.StatusOK {
		t.Fatalf("canned delete: %d", code)
	}

	// Vendor tickets keep working and land in the same inbox as threads.
	if code := req(http.MethodPost, "/vendor/support", f.vendorTk, map[string]any{"subject": "Payout", "message": "When?"}, nil); code != http.StatusCreated {
		t.Fatalf("vendor ticket: %d", code)
	}
	inbox = nil
	req(http.MethodGet, "/admin/support?audience=vendor", adminTk, nil, &inbox)
	var vt *domain.SupportTicket
	for i := range inbox {
		if inbox[i].VendorID != nil && *inbox[i].VendorID == f.vendor.ID {
			vt = &inbox[i]
		}
	}
	if vt == nil || vt.Audience != "vendor" || vt.AwaitingSince == nil {
		t.Fatalf("vendor ticket in inbox = %+v", vt)
	}
	if code := req(http.MethodPost, "/admin/support/"+vt.ID+"/reply", adminTk, map[string]any{"reply": "Fridays."}, nil); code != http.StatusOK {
		t.Fatalf("vendor reply (old field): %d", code)
	}
	var vlist []domain.SupportTicket
	req(http.MethodGet, "/vendor/support", f.vendorTk, nil, &vlist)
	if len(vlist) != 1 || vlist[0].AdminReply != "Fridays." || vlist[0].Status != "answered" {
		t.Fatalf("vendor portal list = %+v", vlist)
	}
}

func containsTicket(list []domain.SupportTicket, id string) bool {
	for _, t := range list {
		if t.ID == id {
			return true
		}
	}
	return false
}

func execErr[T any](_ T, err error) error { return err }
