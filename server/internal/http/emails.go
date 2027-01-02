package httpapi

import (
	"fmt"
	"html"
	"log"
	"strings"
	"time"

	"github.com/spotto/server/internal/domain"
	"github.com/spotto/server/internal/mail"
	"github.com/spotto/server/internal/store/postgres"
)

// Branded bodies for every email the API sends, all laid out by
// mail.Render so they share the app's look.

// renderEmail renders e, falling back to a bare escaped message if the
// layout fails, so a template problem never silently drops an email.
func renderEmail(e mail.Email) string {
	body, err := mail.Render(e)
	if err == nil {
		return body
	}
	log.Printf("email render %q: %v", e.Title, err)
	var b strings.Builder
	b.WriteString("<p><strong>" + html.EscapeString(e.Title) + "</strong></p>")
	for _, p := range append(e.Intro, e.Code, e.Button.URL, e.Note) {
		if p != "" {
			b.WriteString("<p>" + html.EscapeString(p) + "</p>")
		}
	}
	return b.String()
}

// mailEmail is a plain titled email with paragraphs, from copy c: a
// heading, an inbox preview, paragraphs and a footer.
func mailEmail(c emailCopy) mail.Email {
	return mail.Email{
		Preheader: c.T("preheader"),
		Title:     c.T("title"),
		Intro:     c.P("intro"),
		Footer:    c.T("footer"),
	}
}

// Each email below comes in two parts: xxxMail builds it from a copy
// source (the live copy, or a draft in the template manager), and
// xxxEmailHTML renders it with the live copy.

func resetEmailHTML(link string) string { return renderEmail(resetMail(liveEmailCopy, link)) }

func resetMail(src copySource, link string) mail.Email {
	c := copyOf(src, emailPasswordReset, nil)
	return mail.Email{
		Preheader: c.T("preheader"),
		Title:     c.T("title"),
		Intro:     c.P("intro"),
		Button:    mail.Button{Label: c.T("button"), URL: link},
		Note:      c.T("note"),
		Footer:    c.T("footer"),
	}
}

// accountSetupEmailHTML goes to a vendor account's new owner after an admin
// moves the login to their email: they choose their own password.
func accountSetupEmailHTML(vendorName, link string) string {
	return renderEmail(accountSetupMail(liveEmailCopy, vendorName, link))
}

func accountSetupMail(src copySource, vendorName, link string) mail.Email {
	c := copyOf(src, emailVendorAccountSetup, copyVars{"business": vendorName})
	return mail.Email{
		Preheader: c.T("preheader"),
		Title:     c.T("title"),
		Intro:     c.P("intro"),
		Button:    mail.Button{Label: c.T("button"), URL: link},
		Note:      c.T("note"),
		Footer:    c.T("footer"),
	}
}

// ownEmailChangedEmailHTML tells the previous address that the account
// owner moved their login to another email.
func ownEmailChangedEmailHTML(newEmail string) string {
	return renderEmail(ownEmailChangedMail(liveEmailCopy, newEmail))
}

func ownEmailChangedMail(src copySource, newEmail string) mail.Email {
	c := copyOf(src, emailLoginEmailChanged, copyVars{"new_email": newEmail})
	return mail.Email{
		Preheader: c.T("preheader"),
		Title:     c.T("title"),
		Intro:     c.P("intro"),
		Note:      c.T("note"),
		Footer:    c.T("footer"),
	}
}

// operatorSetupEmailHTML invites a new Command Center operator to choose a
// password.
func operatorSetupEmailHTML(link string) string {
	return renderEmail(operatorSetupMail(liveEmailCopy, link))
}

func operatorSetupMail(src copySource, link string) mail.Email {
	c := copyOf(src, emailOperatorSetup, nil)
	return mail.Email{
		Preheader: c.T("preheader"),
		Title:     c.T("title"),
		Intro:     c.P("intro"),
		Button:    mail.Button{Label: c.T("button"), URL: link},
		Note:      c.T("note"),
		Footer:    c.T("footer"),
	}
}

// loginEmailChangedEmailHTML tells the previous address that it no longer
// signs in to the account, so a hand-over is never silent.
func loginEmailChangedEmailHTML(vendorName string) string {
	return renderEmail(loginEmailChangedMail(liveEmailCopy, vendorName))
}

func loginEmailChangedMail(src copySource, vendorName string) mail.Email {
	c := copyOf(src, emailVendorLoginChanged, copyVars{"business": vendorName})
	return mail.Email{
		Preheader: c.T("preheader"),
		Title:     c.T("title"),
		Intro:     c.P("intro"),
		Note:      c.T("note"),
		Footer:    c.T("footer"),
	}
}

// paid is what the traveller paid, as paidLabel renders it ("" if free);
// receipt links the PDF receipt (documents.go), empty for none.
func bookingConfirmedEmailHTML(b domain.Booking, serviceName, paid string, receipt mail.Button) string {
	e := bookingConfirmedMail(liveEmailCopy, b, serviceName, paid)
	e.Document = receipt
	return renderEmail(e)
}

func bookingConfirmedMail(src copySource, b domain.Booking, serviceName, paid string) mail.Email {
	c := copyOf(src, emailBookingConfirmed, copyVars{"service": serviceName})
	return mail.Email{
		Preheader: c.T("preheader"),
		Title:     c.T("title"),
		Intro:     c.P("intro"),
		Code:      b.Code,
		Details:   bookingDetails(b, serviceName, paid),
		Note:      c.T("note"),
		Footer:    c.T("footer"),
	}
}

// bookingCancelledEmailHTML tells the traveller who cancelled their
// booking and what happens to the money (cancelMoneyLine).
func bookingCancelledEmailHTML(b domain.Booking, serviceName, by string, refund postgres.Refund, refundStatus string) string {
	return renderEmail(bookingCancelledMail(liveEmailCopy, b, serviceName, by, refund, refundStatus))
}

func bookingCancelledMail(src copySource, b domain.Booking, serviceName, by string, refund postgres.Refund, refundStatus string) mail.Email {
	c := copyOf(src, emailBookingCancelled, copyVars{"service": serviceName})
	var intro []string
	switch by {
	case cancelByTraveller:
		intro = c.P("intro_traveller")
	case cancelByAdmin:
		intro = c.P("intro_admin")
	default:
		intro = c.P("intro_vendor")
	}
	if line := cancelMoneyLine(b, refund, refundStatus); line != "" {
		intro = append(intro, line)
	}
	note := c.T("note")
	if by == cancelByTraveller {
		note = c.T("note_traveller")
	}
	return mail.Email{
		Preheader: c.T("preheader"),
		Title:     c.T("title"),
		Intro:     intro,
		Details:   bookingDetails(b, serviceName, ""),
		Note:      note,
		Footer:    c.T("footer"),
	}
}

func bookingReminderEmailHTML(b domain.Booking, paid string) string {
	return renderEmail(bookingReminderMail(liveEmailCopy, b, paid))
}

func bookingReminderMail(src copySource, b domain.Booking, paid string) mail.Email {
	c := copyOf(src, emailBookingReminder, copyVars{"service": b.ServiceName, "when": inSriLanka(b.StartAt).Format("Jan 2, 3:04 PM")})
	return mail.Email{
		Preheader: c.T("preheader"),
		Title:     c.T("title"),
		Intro:     c.P("intro"),
		Code:      b.Code,
		Details:   bookingDetails(b, b.ServiceName, paid),
		Footer:    c.T("footer"),
	}
}

func bookingDetails(b domain.Booking, serviceName, paid string) []mail.Detail {
	d := []mail.Detail{{Label: "Booking", Value: serviceName}}
	if !b.StartAt.IsZero() {
		d = append(d, mail.Detail{Label: "When", Value: inSriLanka(b.StartAt).Format("Mon, Jan 2 · 3:04 PM")})
	}
	if paid != "" {
		d = append(d, mail.Detail{Label: "Paid", Value: paid})
	}
	if b.PartySize > 0 {
		d = append(d, mail.Detail{Label: "Party size", Value: fmt.Sprint(b.PartySize)})
	}
	return d
}

func inviteEmailHTML(vendorName, role, code, link string) string {
	return renderEmail(inviteMail(liveEmailCopy, vendorName, role, code, link))
}

func inviteMail(src copySource, vendorName, role, code, link string) mail.Email {
	c := copyOf(src, emailTeamInvite, copyVars{"business": vendorName, "role": role})
	return mail.Email{
		Preheader: c.T("preheader"),
		Title:     c.T("title"),
		Intro:     c.P("intro"),
		Button:    mail.Button{Label: c.T("button"), URL: link},
		Details:   []mail.Detail{{Label: "Business", Value: vendorName}, {Label: "Role", Value: role}, {Label: "Invite code", Value: code}},
		Note:      c.T("note"),
		Footer:    c.T("footer"),
	}
}

func profileGrantEmailHTML(vendorName, pin string, durationMins int) string {
	return renderEmail(profileGrantMail(liveEmailCopy, vendorName, pin, durationMins))
}

func profileGrantMail(src copySource, vendorName, pin string, durationMins int) mail.Email {
	c := copyOf(src, emailProfilePin, copyVars{"business": vendorName})
	return mail.Email{
		Preheader: c.T("preheader"),
		Title:     c.T("title"),
		Intro:     c.P("intro"),
		Code:      pin,
		Details: []mail.Detail{
			{Label: "Enter the PIN within", Value: fmt.Sprintf("%d minutes", int(profilePinTTL/time.Minute))},
			{Label: "Edit access lasts", Value: fmt.Sprintf("%d minutes", durationMins)},
		},
		Note:   c.T("note"),
		Footer: c.T("footer"),
	}
}

// reportLine formats "123 (+12% vs last week)" for the weekly email.
func reportLine(cur, prev int) string {
	d := pctDelta(cur, prev)
	switch {
	case d == nil && cur == 0:
		return "0"
	case d == nil:
		return fmt.Sprintf("%d (new this week)", cur)
	case *d >= 0:
		return fmt.Sprintf("%d (+%d%% vs last week)", cur, *d)
	default:
		return fmt.Sprintf("%d (%d%% vs last week)", cur, *d)
	}
}

func vendorReportEmailHTML(v domain.Vendor, r weeklyReport, reportsURL string) string {
	return renderEmail(vendorReportMail(liveEmailCopy, v, r, reportsURL))
}

func vendorReportMail(src copySource, v domain.Vendor, r weeklyReport, reportsURL string) mail.Email {
	weekLabel := r.WeekStart.Format("2 Jan") + " – " + r.WeekStart.AddDate(0, 0, 6).Format("2 Jan")
	details := []mail.Detail{
		{Label: "Map appearances", Value: reportLine(r.Cur.Impressions, r.Prev.Impressions)},
		{Label: "Profile views", Value: reportLine(r.Cur.ProfileViews, r.Prev.ProfileViews)},
		{Label: "Direction taps", Value: reportLine(r.Cur.Directions, r.Prev.Directions)},
		{Label: "Calls, website and social taps", Value: reportLine(
			r.Cur.Calls+r.Cur.Websites+r.Cur.Socials, r.Prev.Calls+r.Prev.Websites+r.Prev.Socials)},
		{Label: "Offers claimed", Value: reportLine(r.Cur.Claims, r.Prev.Claims)},
		{Label: "Offers redeemed", Value: reportLine(r.Cur.Redemptions, r.Prev.Redemptions)},
		{Label: "Bookings", Value: reportLine(r.Cur.Bookings, r.Prev.Bookings)},
	}
	if r.TopOffer != "" {
		details = append(details, mail.Detail{Label: "Top offer", Value: fmt.Sprintf("%s (%d redeemed)", r.TopOffer, r.TopOfferN)})
	}
	if top, busiest := insightEmailLines(r.Insights); top != "" || busiest != "" {
		if top != "" {
			details = append(details, mail.Detail{Label: "Top searches near you (30 days)", Value: top})
		}
		if busiest != "" {
			details = append(details, mail.Detail{Label: "Busiest time for " + strings.ToLower(r.Insights.CategoryLabel) + " places", Value: busiest})
		}
	}
	if passed, offer := passersByEmailLines(r.Passers); passed != "" {
		details = append(details, mail.Detail{Label: "Travellers who passed by", Value: passed})
		if offer != "" {
			details = append(details, mail.Detail{Label: "Offer idea", Value: offer})
		}
	}
	c := copyOf(src, emailVendorWeeklyReport, copyVars{"business": v.Name, "week": weekLabel, "impressions": fmt.Sprint(r.Cur.Impressions)})
	return mail.Email{
		Preheader: c.T("preheader"),
		Title:     c.T("title"),
		Intro:     c.P("intro"),
		Details:   details,
		Note:      "Tip: " + r.tip(),
		Button:    mail.Button{Label: c.T("button"), URL: reportsURL},
		Footer:    c.T("footer"),
	}
}

// supportTicketEmailHTML tells the ops team about a new vendor question.
func supportTicketEmailHTML(vendorName, subject, message, inboxURL string) string {
	return renderEmail(supportTicketMail(liveEmailCopy, vendorName, subject, message, inboxURL))
}

func supportTicketMail(src copySource, vendorName, subject, message, inboxURL string) mail.Email {
	c := copyOf(src, emailSupportTicketNew, copyVars{"business": vendorName, "question": subject})
	return mail.Email{
		Preheader: c.T("preheader"),
		Title:     c.T("title"),
		Intro:     []string{message},
		Details:   []mail.Detail{{Label: "Business", Value: vendorName}, {Label: "Subject", Value: subject}},
		Button:    mail.Button{Label: c.T("button"), URL: inboxURL},
		Footer:    c.T("footer"),
	}
}

// supportReplyEmailHTML sends a support reply to the vendor who asked.
func supportReplyEmailHTML(subject, reply, supportURL string) string {
	return renderEmail(supportReplyMail(liveEmailCopy, subject, reply, supportURL))
}

func supportReplyMail(src copySource, subject, reply, supportURL string) mail.Email {
	c := copyOf(src, emailSupportReply, copyVars{"question": subject})
	return mail.Email{
		Preheader: c.T("preheader"),
		Title:     c.T("title"),
		Intro:     []string{reply},
		Details:   []mail.Detail{{Label: "Your question", Value: subject}},
		Button:    mail.Button{Label: c.T("button"), URL: supportURL},
		Footer:    c.T("footer"),
	}
}
