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
	noteLine := func(fallback string) []string {
		if reason != "" {
			return []string{"Note from the " + brand.Name + " team:", reason}
		}
		if fallback == "" {
			return nil
		}
		return []string{fallback}
	}
	support := "If you have questions, contact " + brand.Name + " support from the vendor portal."
	footer := "You're receiving this because you registered " + name + " on " + brand.Name + "."
	switch {
	case prev == next:
		return outEmail{}, false
	case next == domain.VendorApproved && prev == domain.VendorSuspended:
		return outEmail{Key: emailVendorReinstated,
			Subject: name + " is back on " + brand.Name,
			HTML: renderEmail(mail.Email{
				Preheader: name + " is visible to travellers again.",
				Title:     name + " is back on " + brand.Name,
				Intro:     append([]string{"We've reinstated " + name + ". Your place and offers are visible to travellers again."}, noteLine("")...),
				Button:    mail.Button{Label: "Open the vendor portal", URL: portalURL + "/dashboard"},
				Note:      support,
				Footer:    footer,
			})}, true
	case next == domain.VendorApproved:
		return outEmail{Key: emailVendorApproved,
			Subject: name + " is approved on " + brand.Name,
			HTML: renderEmail(mail.Email{
				Preheader: "Travellers can now find " + name + " on " + brand.Name + ".",
				Title:     "You're approved!",
				Intro: append([]string{"Good news: we've approved " + name + ". Travellers can now find you on the " + brand.Name + " map.",
					"Add an offer or a bookable service to give them a reason to visit."}, noteLine("")...),
				Button: mail.Button{Label: "Open the vendor portal", URL: portalURL + "/dashboard"},
				Note:   support,
				Footer: footer,
			})}, true
	case next == domain.VendorEdits:
		return outEmail{Key: emailVendorChangesRequested,
			Subject: "Changes needed for " + name + " on " + brand.Name,
			HTML: renderEmail(mail.Email{
				Preheader: "A few changes and we can approve " + name + ".",
				Title:     "A few changes needed",
				Intro: append([]string{"Thanks for registering " + name + ". Before we can approve it, we need a few changes to your profile."},
					noteLine("Sign in to the vendor portal to see what needs updating.")...),
				Button: mail.Button{Label: "Update your profile", URL: portalURL + "/profile"},
				Note:   "Once you've made the changes, we'll review " + name + " again. " + support,
				Footer: footer,
			})}, true
	case next == domain.VendorRejected:
		return outEmail{Key: emailVendorRejected,
			Subject: "Your " + brand.Name + " application for " + name,
			HTML: renderEmail(mail.Email{
				Preheader: "An update on your application for " + name + ".",
				Title:     "We couldn't approve your application",
				Intro: append([]string{"Thanks for registering " + name + " on " + brand.Name + ". After reviewing it, we weren't able to approve it."},
					noteLine("")...),
				Note:   support,
				Footer: footer,
			})}, true
	case next == domain.VendorSuspended:
		return outEmail{Key: emailVendorSuspended,
			Subject: name + " has been suspended on " + brand.Name,
			HTML: renderEmail(mail.Email{
				Preheader: name + " is hidden from travellers for now.",
				Title:     name + " has been suspended",
				Intro: append([]string{"We've suspended " + name + " on " + brand.Name + ". While it's suspended, travellers can't see your place or offers."},
					noteLine("")...),
				Note:   support,
				Footer: footer,
			})}, true
	}
	return outEmail{}, false
}

// applicationReceivedEmailHTML thanks a business for registering (V5).
func applicationReceivedEmailHTML(name, portalURL string) string {
	return renderEmail(mail.Email{
		Preheader: "We're reviewing " + name + ".",
		Title:     "Thanks for registering " + name,
		Intro: []string{"We've received your application to list " + name + " on " + brand.Name + ". Our team reviews every new business, usually within two working days, and we'll email you when it's done.",
			"Meanwhile you can finish your profile: photos, opening hours and a short description help us approve you faster."},
		Button: mail.Button{Label: "Finish your profile", URL: portalURL + "/profile"},
		Footer: "You're receiving this because you registered a business on " + brand.Name + ".",
	})
}

// opsVendorApplicationEmailHTML tells the ops inbox about a new
// application (A3).
func opsVendorApplicationEmailHTML(v domain.Vendor, ownerName, ownerEmail, queueURL string) string {
	details := []mail.Detail{{Label: "Business", Value: v.Name}, {Label: "Owner", Value: ownerName}, {Label: "Email", Value: ownerEmail}}
	if v.Category != "" {
		details = append(details, mail.Detail{Label: "Category", Value: v.Category})
	}
	if v.Town != "" {
		details = append(details, mail.Detail{Label: "Town", Value: v.Town})
	}
	intro := []string{v.Name + " registered and is waiting for review in the approval queue."}
	for _, f := range v.Flags {
		intro = append(intro, "Flag: "+f)
	}
	return renderEmail(mail.Email{
		Preheader: v.Name + " is waiting for review.",
		Title:     "New vendor application",
		Intro:     intro,
		Details:   details,
		Button:    mail.Button{Label: "Open the approval queue", URL: queueURL},
		Footer:    "You're receiving this because you look after " + brand.Name + " vendor approvals.",
	})
}

// vendorNewBookingEmailHTML tells the vendor about a confirmed booking (V9).
func vendorNewBookingEmailHTML(b domain.Booking, serviceName, paid, bookingsURL string) string {
	details := bookingDetails(b, serviceName, paid)
	if b.Code != "" {
		details = append(details, mail.Detail{Label: "Booking code", Value: b.Code})
	}
	return renderEmail(mail.Email{
		Preheader: fmt.Sprintf("%s, party of %d.", inSriLanka(b.StartAt).Format("Jan 2, 3:04 PM"), b.PartySize),
		Title:     "New booking: " + serviceName,
		Intro:     []string{"A traveller just booked " + serviceName + ". They'll show this booking code when they arrive."},
		Details:   details,
		Button:    mail.Button{Label: "See your bookings", URL: bookingsURL},
		Footer:    "You're receiving this because you own a business that takes bookings on " + brand.Name + ".",
	})
}

// vendorBookingCancelledEmailHTML tells the vendor a traveller cancelled
// (V10).
func vendorBookingCancelledEmailHTML(b domain.Booking, serviceName, bookingsURL string) string {
	details := bookingDetails(b, serviceName, "")
	if b.Code != "" {
		details = append(details, mail.Detail{Label: "Booking code", Value: b.Code})
	}
	return renderEmail(mail.Email{
		Preheader: "The traveller cancelled " + serviceName + ".",
		Title:     "Booking cancelled: " + serviceName,
		Intro:     []string{"The traveller cancelled their booking for " + serviceName + ". The place is free again."},
		Details:   details,
		Button:    mail.Button{Label: "See your bookings", URL: bookingsURL},
		Note:      "Any refund follows your cancellation policy; " + brand.Name + " handles it for you.",
		Footer:    "You're receiving this because you own a business that takes bookings on " + brand.Name + ".",
	})
}

// offerTakenDownEmailHTML tells the vendor an admin ended an offer (V11).
func offerTakenDownEmailHTML(o domain.Offer, reason, offersURL string) string {
	intro := []string{"We've taken down your offer \u201c" + o.Title + "\u201d. Travellers can no longer see or claim it."}
	if reason != "" {
		intro = append(intro, "Note from the "+brand.Name+" team:", reason)
	}
	return renderEmail(mail.Email{
		Preheader: "Your offer " + o.Title + " was taken down.",
		Title:     "Your offer was taken down",
		Intro:     intro,
		Details:   []mail.Detail{{Label: "Offer", Value: o.Title}},
		Button:    mail.Button{Label: "Review your offers", URL: offersURL},
		Note:      "Offers already claimed can still be redeemed. If you have questions, contact " + brand.Name + " support from the vendor portal.",
		Footer:    "You're receiving this because you own a business on " + brand.Name + ".",
	})
}

// payoutPaidEmailHTML tells the vendor a payout was sent (V15). The
// remittance PDF comes later (E12).
func payoutPaidEmailHTML(p postgres.Payout, earningsURL string) string {
	amount := formatMoney(p.AmountMinor, p.Currency)
	if p.Currency == "" {
		amount = formatLKR(p.AmountMinor)
	}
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
	return renderEmail(mail.Email{
		Preheader: amount + " is on its way to your bank account.",
		Title:     "Your payout is on its way",
		Intro:     []string{"We've sent " + amount + " to your bank account. Banks usually take one to two working days to show it."},
		Details:   details,
		Button:    mail.Button{Label: "See your earnings", URL: earningsURL},
		Footer:    "You're receiving this because you own a business on " + brand.Name + ". Turn payout emails off under Account > Notifications.",
	})
}

// contactMessageEmailHTML forwards a website contact message to the ops
// inbox (A4). Every field came from an anonymous form.
func contactMessageEmailHTML(name, email, who, source, message string) string {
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
	return renderEmail(mail.Email{
		Preheader: "New message from the website contact form.",
		Title:     "New website message",
		Intro:     paras,
		Details:   details,
		Note:      "This came from the public contact form, so treat any links or requests in it with care. Reply from your own inbox to the address above.",
		Footer:    "You're receiving this because you look after the " + brand.Name + " ops inbox.",
	})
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
			log.Printf("email: owner of vendor=%s: %v", vendorID, err)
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
		log.Printf("email: vendor %s for status email: %v", vendorID, err)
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
		log.Printf("email: new vendor %s: %v", vendorID, err)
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
// turned payout emails off.
func (s *Server) emailPayoutPaid(ctx context.Context, p postgres.Payout) {
	s.emailVendorOwnerIf(ctx, p.VendorID, func(u domain.User) bool { return u.NotifyPayouts }, outEmail{Key: emailVendorPayoutPaid,
		Subject:        "Your " + brand.Name + " payout is on its way",
		HTML:           payoutPaidEmailHTML(p, s.VendorAppURL+"/earnings"),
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
