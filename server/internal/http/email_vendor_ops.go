package httpapi

// Vendor lifecycle and ops emails (E7 in the email plan): application
// received, approved, changes needed, declined, suspended, reinstated, a
// new or cancelled booking, an offer taken down, a payout sent, and the
// two ops-inbox alerts (new vendor application, website contact message).
//
// Everything a vendor, traveller or website visitor typed goes into the
// layout's fields, which html/template escapes; nothing here builds HTML
// by hand.

import (
	"context"
	"errors"
	"fmt"
	"log"
	"strings"

	"github.com/spotto/server/internal/brand"
	"github.com/spotto/server/internal/domain"
	"github.com/spotto/server/internal/mail"
	"github.com/spotto/server/internal/store/postgres"
)

// adminReasonMax caps the note an admin writes to a business.
const adminReasonMax = 500

// vendorStatusEmail is the email a status change sends, if any. reason is
// the admin's note to the business ("" if none).
func vendorStatusEmail(v domain.Vendor, prev, next domain.VendorStatus, reason, portalURL string) (outEmail, bool) {
	name := v.Name
	if name == "" {
		name = "your business"
	}
	var key, subject string
	switch {
	case prev == next:
		return outEmail{}, false
	case next == domain.VendorApproved && prev == domain.VendorSuspended:
		key, subject = emailVendorReinstated, name+" is back on "+brand.Name
	case next == domain.VendorApproved:
		key, subject = emailVendorApproved, name+" is approved on "+brand.Name
	case next == domain.VendorEdits:
		key, subject = emailVendorChangesRequested, "Changes needed for "+name+" on "+brand.Name
	case next == domain.VendorRejected:
		key, subject = emailVendorRejected, "Your "+brand.Name+" application for "+name
	case next == domain.VendorSuspended:
		key, subject = emailVendorSuspended, name+" has been suspended on "+brand.Name
	default:
		return outEmail{}, false
	}
	return outEmail{Key: key, Subject: subject, HTML: renderEmail(vendorStatusMail(liveEmailCopy, key, name, reason, portalURL))}, true
}

// vendorStatusMail is the body of one of the five status emails (key).
func vendorStatusMail(src copySource, key, name, reason, portalURL string) mail.Email {
	c := copyOf(src, key, copyVars{"business": name})
	intro := c.P("intro")
	switch {
	case reason != "":
		intro = append(intro, "Note from the "+brand.Name+" team:", reason)
	case key == emailVendorChangesRequested:
		intro = append(intro, c.P("intro_no_note")...)
	}
	e := mail.Email{
		Preheader: c.T("preheader"),
		Title:     c.T("title"),
		Intro:     intro,
		Note:      c.T("note"),
		Footer:    c.T("footer"),
	}
	switch key {
	case emailVendorReinstated, emailVendorApproved:
		e.Button = mail.Button{Label: c.T("button"), URL: portalURL + "/dashboard"}
	case emailVendorChangesRequested:
		e.Button = mail.Button{Label: c.T("button"), URL: portalURL + "/profile"}
	}
	return e
}

// applicationReceivedEmailHTML thanks a business for registering (V5).
func applicationReceivedEmailHTML(name, portalURL string) string {
	return renderEmail(applicationReceivedMail(liveEmailCopy, name, portalURL))
}

func applicationReceivedMail(src copySource, name, portalURL string) mail.Email {
	c := copyOf(src, emailVendorApplicationReceived, copyVars{"business": name})
	return mail.Email{
		Preheader: c.T("preheader"),
		Title:     c.T("title"),
		Intro:     c.P("intro"),
		Button:    mail.Button{Label: c.T("button"), URL: portalURL + "/profile"},
		Footer:    c.T("footer"),
	}
}

// opsVendorApplicationEmailHTML tells the ops inbox about a new
// application (A3).
func opsVendorApplicationEmailHTML(v domain.Vendor, ownerName, ownerEmail, queueURL string) string {
	return renderEmail(opsVendorApplicationMail(liveEmailCopy, v, ownerName, ownerEmail, queueURL))
}

func opsVendorApplicationMail(src copySource, v domain.Vendor, ownerName, ownerEmail, queueURL string) mail.Email {
	c := copyOf(src, emailOpsVendorApplication, copyVars{"business": v.Name})
	details := []mail.Detail{{Label: "Business", Value: v.Name}, {Label: "Owner", Value: ownerName}, {Label: "Email", Value: ownerEmail}}
	if v.Category != "" {
		details = append(details, mail.Detail{Label: "Category", Value: v.Category})
	}
	if v.Town != "" {
		details = append(details, mail.Detail{Label: "Town", Value: v.Town})
	}
	intro := c.P("intro")
	for _, f := range v.Flags {
		intro = append(intro, "Flag: "+f)
	}
	return mail.Email{
		Preheader: c.T("preheader"),
		Title:     c.T("title"),
		Intro:     intro,
		Details:   details,
		Button:    mail.Button{Label: c.T("button"), URL: queueURL},
		Footer:    c.T("footer"),
	}
}

// vendorNewBookingEmailHTML tells the vendor about a confirmed booking (V9).
func vendorNewBookingEmailHTML(b domain.Booking, serviceName, paid, bookingsURL string) string {
	return renderEmail(vendorNewBookingMail(liveEmailCopy, b, serviceName, paid, bookingsURL))
}

func vendorNewBookingMail(src copySource, b domain.Booking, serviceName, paid, bookingsURL string) mail.Email {
	c := copyOf(src, emailVendorNewBooking, copyVars{
		"service": serviceName, "when": inSriLanka(b.StartAt).Format("Jan 2, 3:04 PM"), "party": fmt.Sprint(b.PartySize),
	})
	details := bookingDetails(b, serviceName, paid)
	if b.Code != "" {
		details = append(details, mail.Detail{Label: "Booking code", Value: b.Code})
	}
	return mail.Email{
		Preheader: c.T("preheader"),
		Title:     c.T("title"),
		Intro:     c.P("intro"),
		Details:   details,
		Button:    mail.Button{Label: c.T("button"), URL: bookingsURL},
		Footer:    c.T("footer"),
	}
}

// vendorBookingCancelledEmailHTML tells the vendor a traveller cancelled
// (V10).
func vendorBookingCancelledEmailHTML(b domain.Booking, serviceName, bookingsURL string) string {
	return renderEmail(vendorBookingCancelledMail(liveEmailCopy, b, serviceName, bookingsURL))
}

func vendorBookingCancelledMail(src copySource, b domain.Booking, serviceName, bookingsURL string) mail.Email {
	c := copyOf(src, emailVendorBookingCancelled, copyVars{"service": serviceName})
	details := bookingDetails(b, serviceName, "")
	if b.Code != "" {
		details = append(details, mail.Detail{Label: "Booking code", Value: b.Code})
	}
	return mail.Email{
		Preheader: c.T("preheader"),
		Title:     c.T("title"),
		Intro:     c.P("intro"),
		Details:   details,
		Button:    mail.Button{Label: c.T("button"), URL: bookingsURL},
		Note:      c.T("note"),
		Footer:    c.T("footer"),
	}
}

// offerTakenDownEmailHTML tells the vendor an admin ended an offer (V11).
func offerTakenDownEmailHTML(o domain.Offer, reason, offersURL string) string {
	return renderEmail(offerTakenDownMail(liveEmailCopy, o, reason, offersURL))
}

func offerTakenDownMail(src copySource, o domain.Offer, reason, offersURL string) mail.Email {
	c := copyOf(src, emailVendorOfferTakenDown, copyVars{"offer": o.Title})
	intro := c.P("intro")
	if reason != "" {
		intro = append(intro, "Note from the "+brand.Name+" team:", reason)
	}
	return mail.Email{
		Preheader: c.T("preheader"),
		Title:     c.T("title"),
		Intro:     intro,
		Details:   []mail.Detail{{Label: "Offer", Value: o.Title}},
		Button:    mail.Button{Label: c.T("button"), URL: offersURL},
		Note:      c.T("note"),
		Footer:    c.T("footer"),
	}
}

// payoutPaidEmailHTML tells the vendor a payout was sent (V15);
// statement links the PDF remittance statement (documents.go), empty for
// none.
func payoutPaidEmailHTML(p postgres.Payout, earningsURL string, statement mail.Button) string {
	e := payoutPaidMail(liveEmailCopy, p, earningsURL)
	e.Document = statement
	return renderEmail(e)
}

func payoutPaidMail(src copySource, p postgres.Payout, earningsURL string) mail.Email {
	amount := formatMoney(p.AmountMinor, p.Currency)
	if p.Currency == "" {
		amount = formatLKR(p.AmountMinor)
	}
	c := copyOf(src, emailVendorPayoutPaid, copyVars{"amount": amount})
	details := []mail.Detail{{Label: "Amount", Value: amount}}
	if !p.PeriodEnd.IsZero() {
		details = append(details, mail.Detail{Label: "Earnings up to", Value: inSriLanka(p.PeriodEnd).Format("2 Jan 2006")})
	}
	if p.BankReference != "" {
		details = append(details, mail.Detail{Label: "Bank reference", Value: p.BankReference})
	}
	if p.AccountLast4 != "" {
		details = append(details, mail.Detail{Label: "To account ending", Value: p.AccountLast4})
	}
	return mail.Email{
		Preheader: c.T("preheader"),
		Title:     c.T("title"),
		Intro:     c.P("intro"),
		Details:   details,
		Button:    mail.Button{Label: c.T("button"), URL: earningsURL},
		Footer:    c.T("footer"),
	}
}

// contactMessageEmailHTML forwards a website contact message to the ops
// inbox (A4). Every field came from an anonymous form.
func contactMessageEmailHTML(name, email, who, source, message string) string {
	return renderEmail(contactMessageMail(liveEmailCopy, name, email, who, source, message))
}

func contactMessageMail(src copySource, name, email, who, source, message string) mail.Email {
	sender := name
	if sender == "" {
		sender = email
	}
	c := copyOf(src, emailOpsContactMessage, copyVars{"sender": sender})
	var paras []string
	for _, line := range strings.Split(message, "\n") {
		if line = strings.TrimSpace(line); line != "" {
			paras = append(paras, line)
		}
	}
	details := []mail.Detail{{Label: "From", Value: email}}
	if name != "" {
		details = append([]mail.Detail{{Label: "Name", Value: name}}, details...)
	}
	if who != "" {
		details = append(details, mail.Detail{Label: "They are", Value: who})
	}
	if source != "" {
		details = append(details, mail.Detail{Label: "Page", Value: source})
	}
	return mail.Email{
		Preheader: c.T("preheader"),
		Title:     c.T("title"),
		Intro:     paras,
		Details:   details,
		Note:      c.T("note"),
		Footer:    c.T("footer"),
	}
}

// opsInboxRecipients is who gets ops-inbox alerts: EMAIL_OPS_INBOX, or every
// super-admin when that isn't set, so an alert is never dropped.
func (s *Server) opsInboxRecipients() []string {
	if a := strings.ToLower(strings.TrimSpace(s.OpsInbox)); a != "" {
		return []string{a}
	}
	return s.opsRecipients()
}

// emailVendorOwnerIf is emailVendorOwner for emails the owner can turn off:
// want decides from the owner's settings.
func (s *Server) emailVendorOwnerIf(ctx context.Context, vendorID string, want func(domain.User) bool, e outEmail) {
	owner, err := s.Store.VendorOwner(ctx, vendorID)
	if err != nil {
		if !errors.Is(err, postgres.ErrNotFound) {
			log.Printf("email: load owner of vendor=%s for %s: %v", vendorID, e.Key, err)
		}
		return
	}
	if want != nil && !want(owner) {
		return
	}
	e.To, e.ToUserID = owner.Email, owner.ID
	_ = s.queueEmail(ctx, e)
}

// emailVendorStatusChange tells the vendor's owner about a status change
// made by an admin. prev is the status before the change; nothing is sent
// when it didn't change.
func (s *Server) emailVendorStatusChange(ctx context.Context, vendorID string, prev, next domain.VendorStatus, reason string) {
	if prev == next {
		return
	}
	v, err := s.Store.VendorByID(ctx, vendorID)
	if err != nil {
		log.Printf("email: status change email, load vendor=%s (%s -> %s): %v", vendorID, prev, next, err)
		return
	}
	if e, ok := vendorStatusEmail(v, prev, next, reason, s.VendorAppURL); ok {
		s.emailVendorOwner(ctx, vendorID, e)
	}
}

// emailOfferTakenDown tells the vendor's owner an admin ended an offer.
func (s *Server) emailOfferTakenDown(ctx context.Context, o domain.Offer, reason string) {
	s.emailVendorOwner(ctx, o.VendorID, outEmail{Key: emailVendorOfferTakenDown,
		Subject:        "Your " + brand.Name + " offer was taken down",
		HTML:           offerTakenDownEmailHTML(o, reason, s.VendorAppURL+"/offers"),
		IdempotencyKey: emailVendorOfferTakenDown + ":" + o.ID})
}

// emailVendorApplication thanks a new business for registering and tells
// the ops inbox it is waiting for review.
func (s *Server) emailVendorApplication(ctx context.Context, vendorID string, owner domain.User) {
	v, err := s.Store.VendorByID(ctx, vendorID)
	if err != nil {
		log.Printf("email: application received email, load vendor=%s: %v", vendorID, err)
		return
	}
	name := v.Name
	_ = s.queueEmail(ctx, outEmail{Key: emailVendorApplicationReceived, To: owner.Email, ToUserID: owner.ID,
		Subject:        "We're reviewing " + name + " for " + brand.Name,
		HTML:           applicationReceivedEmailHTML(name, s.VendorAppURL),
		IdempotencyKey: emailVendorApplicationReceived + ":" + v.ID})
	body := opsVendorApplicationEmailHTML(v, owner.Name, owner.Email, s.AdminAppURL+"/queue")
	for _, to := range s.opsInboxRecipients() {
		_ = s.queueEmail(ctx, outEmail{Key: emailOpsVendorApplication, To: to,
			Subject:        "[" + brand.Name + "] New vendor application: " + name,
			HTML:           body,
			IdempotencyKey: emailOpsVendorApplication + ":" + v.ID + ":" + to})
	}
}

// emailPayoutPaid tells the vendor's owner a payout went out, unless they
// turned payout emails off. The remittance statement is issued either
// way, so the portal lists it.
func (s *Server) emailPayoutPaid(ctx context.Context, p postgres.Payout) {
	statement := s.documentEmailLink("Download your remittance statement (PDF)", func() (postgres.Document, error) { return s.issuePayoutStatement(ctx, p) })
	s.emailVendorOwnerIf(ctx, p.VendorID, func(u domain.User) bool { return u.NotifyPayouts }, outEmail{Key: emailVendorPayoutPaid,
		Subject:        "Your " + brand.Name + " payout is on its way",
		HTML:           payoutPaidEmailHTML(p, s.VendorAppURL+"/earnings", statement),
		IdempotencyKey: emailVendorPayoutPaid + ":" + p.ID})
}

// emailContactMessage forwards a website contact message to the ops inbox.
func (s *Server) emailContactMessage(ctx context.Context, leadID, name, email, who, source, message string) {
	from := name
	if from == "" {
		from = email
	}
	body := contactMessageEmailHTML(name, email, who, source, message)
	for _, to := range s.opsInboxRecipients() {
		_ = s.queueEmail(ctx, outEmail{Key: emailOpsContactMessage, To: to,
			Subject:        "[" + brand.Name + "] Website message from " + from,
			HTML:           body,
			IdempotencyKey: emailOpsContactMessage + ":" + leadID + ":" + to})
	}
}
