package httpapi

import (
	"fmt"
	"html"
	"log"
	"strings"
	"time"

	"github.com/spotto/server/internal/brand"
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

// mailEmail is a plain titled email with paragraphs.
func mailEmail(title string, paragraphs ...string) mail.Email {
	return mail.Email{
		Preheader: title,
		Title:     title,
		Intro:     paragraphs,
		Footer:    "You're receiving this because you manage billing for a " + brand.Name + " business.",
	}
}

func resetEmailHTML(link string) string {
	return renderEmail(mail.Email{
		Preheader: "Use this link within the next hour to choose a new password.",
		Title:     "Reset your password",
		Intro:     []string{"We got a request to reset the password for your " + brand.Name + " account. Tap the button below to choose a new one."},
		Button:    mail.Button{Label: "Set a new password", URL: link},
		Note:      "This link expires in 1 hour and can only be used once. If you didn't ask for a reset, you can safely ignore this email; your password won't change.",
		Footer:    "You're receiving this because a password reset was requested for your account.",
	})
}

// accountSetupEmailHTML goes to a vendor account's new owner after an admin
// moves the login to their email: they choose their own password.
func accountSetupEmailHTML(vendorName, link string) string {
	return renderEmail(mail.Email{
		Preheader: "Choose a password to start managing " + vendorName + " on " + brand.Name + ".",
		Title:     "Your " + vendorName + " account is ready",
		Intro:     []string{brand.Name + " support has moved the " + vendorName + " business account to this email address. Choose a password to sign in to the vendor portal."},
		Button:    mail.Button{Label: "Choose a password", URL: link},
		Note:      "This link expires in 24 hours and can only be used once. If you weren't expecting this, contact " + brand.Name + " support.",
		Footer:    "You're receiving this because " + brand.Name + " support set this address as the login for a business account.",
	})
}

// ownEmailChangedEmailHTML tells the previous address that the account
// owner moved their login to another email.
func ownEmailChangedEmailHTML(newEmail string) string {
	return renderEmail(mail.Email{
		Preheader: "This address no longer signs in to your " + brand.Name + " account.",
		Title:     "Your " + brand.Name + " login email was changed",
		Intro:     []string{"The login email for your " + brand.Name + " account was changed to " + newEmail + ", and every other device was signed out."},
		Note:      "If you didn't do this, contact " + brand.Name + " support straight away.",
		Footer:    "You're receiving this because this address used to sign in to a " + brand.Name + " account.",
	})
}

// operatorSetupEmailHTML invites a new Command Center operator to choose a
// password.
func operatorSetupEmailHTML(link string) string {
	return renderEmail(mail.Email{
		Preheader: "Choose a password to sign in to the " + brand.Name + " Command Center.",
		Title:     "You've been given Command Center access",
		Intro:     []string{"A " + brand.Name + " super-admin added this address as a Command Center operator. Choose a password to sign in, then turn on two-factor authentication."},
		Button:    mail.Button{Label: "Choose a password", URL: link},
		Note:      "This link expires in 24 hours and can only be used once. If you weren't expecting this, ignore this email and tell " + brand.Name + " support.",
		Footer:    "You're receiving this because a " + brand.Name + " super-admin added this address as an operator.",
	})
}

// loginEmailChangedEmailHTML tells the previous address that it no longer
// signs in to the account, so a hand-over is never silent.
func loginEmailChangedEmailHTML(vendorName string) string {
	return renderEmail(mail.Email{
		Preheader: "This address no longer signs in to " + vendorName + " on " + brand.Name + ".",
		Title:     "Your " + brand.Name + " login was changed",
		Intro:     []string{brand.Name + " support moved the login for the " + vendorName + " business account to a different email address, and signed it out on every device. This address can no longer sign in to it."},
		Note:      "If you think this was a mistake, reply to this email or contact " + brand.Name + " support.",
		Footer:    "You're receiving this because this address used to sign in to a " + brand.Name + " business account.",
	})
}

// paid is what the traveller paid, as paidLabel renders it ("" if free).
func bookingConfirmedEmailHTML(b domain.Booking, serviceName, paid string) string {
	return renderEmail(mail.Email{
		Preheader: "Your booking code for " + serviceName + " is inside.",
		Title:     "You're booked in!",
		Intro:     []string{"Your booking for " + serviceName + " is confirmed. Show this code when you arrive:"},
		Code:      b.Code,
		Details:   bookingDetails(b, serviceName, paid),
		Note:      "You can see and manage this booking any time in the " + brand.Name + " app.",
		Footer:    "You're receiving this because you made a booking on " + brand.Name + ".",
	})
}

// bookingCancelledEmailHTML tells the traveller who cancelled their
// booking and what happens to the money (cancelMoneyLine).
func bookingCancelledEmailHTML(b domain.Booking, serviceName, by string, refund postgres.Refund, refundStatus string) string {
	var intro []string
	switch by {
	case cancelByTraveller:
		intro = []string{"You cancelled your booking for " + serviceName + "."}
	case cancelByAdmin:
		intro = []string{"Sorry: " + brand.Name + " had to cancel your booking for " + serviceName + "."}
	default:
		intro = []string{"Sorry: " + serviceName + " had to cancel your booking."}
	}
	if line := cancelMoneyLine(b, refund, refundStatus); line != "" {
		intro = append(intro, line)
	}
	note := "Open the " + brand.Name + " app to find another spot nearby."
	if by == cancelByTraveller {
		note = "If you didn't cancel this booking, reply to this email straight away."
	}
	return renderEmail(mail.Email{
		Preheader: "Your booking for " + serviceName + " was cancelled.",
		Title:     "Your booking was cancelled",
		Intro:     intro,
		Details:   bookingDetails(b, serviceName, ""),
		Note:      note,
		Footer:    "You're receiving this because you made a booking on " + brand.Name + ".",
	})
}

func bookingReminderEmailHTML(b domain.Booking, paid string) string {
	return renderEmail(mail.Email{
		Preheader: b.ServiceName + " is coming up on " + inSriLanka(b.StartAt).Format("Jan 2, 3:04 PM") + ".",
		Title:     "Your booking is coming up",
		Intro:     []string{"Just a reminder: " + b.ServiceName + " is coming up soon. Show this code when you arrive:"},
		Code:      b.Code,
		Details:   bookingDetails(b, b.ServiceName, paid),
		Footer:    "You're receiving this because you have an upcoming booking on " + brand.Name + ".",
	})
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
	return renderEmail(mail.Email{
		Preheader: "Join " + vendorName + " on " + brand.Name + ".",
		Title:     "You're invited to join " + vendorName,
		Intro:     []string{"You've been invited to join " + vendorName + " on " + brand.Name + " as a " + role + "."},
		Button:    mail.Button{Label: "Accept invite", URL: link},
		Details:   []mail.Detail{{Label: "Business", Value: vendorName}, {Label: "Role", Value: role}, {Label: "Invite code", Value: code}},
		Note:      "This invite expires in 7 days. If you weren't expecting it, you can ignore this email.",
		Footer:    "You're receiving this because a " + brand.Name + " business owner invited this address to their team.",
	})
}

func profileGrantEmailHTML(vendorName, pin string, durationMins int) string {
	return renderEmail(mail.Email{
		Preheader: "Your PIN to edit " + vendorName + "'s Business Profile.",
		Title:     "Your Business Profile access PIN",
		Intro:     []string{"You've been given temporary edit access to " + vendorName + "'s Business Profile. Enter this PIN on the Business Profile page:"},
		Code:      pin,
		Details: []mail.Detail{
			{Label: "Enter the PIN within", Value: fmt.Sprintf("%d minutes", int(profilePinTTL/time.Minute))},
			{Label: "Edit access lasts", Value: fmt.Sprintf("%d minutes", durationMins)},
		},
		Note:   "Don't share this PIN. If you weren't expecting it, let the business owner know.",
		Footer: "You're receiving this because a " + brand.Name + " business owner granted you profile access.",
	})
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
	return renderEmail(mail.Email{
		Preheader: fmt.Sprintf("%d travellers saw %s on "+brand.Name+" last week.", r.Cur.Impressions, v.Name),
		Title:     "Your week on " + brand.Name,
		Intro:     []string{"Here's how " + v.Name + " did on " + brand.Name + ", " + weekLabel + "."},
		Details:   details,
		Note:      "Tip: " + r.tip(),
		Button:    mail.Button{Label: "See full report", URL: reportsURL},
		Footer:    "You're receiving this weekly report as the owner of a " + brand.Name + " business. Turn it off under Account > Notifications > Growth tips.",
	})
}

// supportTicketEmailHTML tells the ops team about a new vendor question.
func supportTicketEmailHTML(vendorName, subject, message, inboxURL string) string {
	return renderEmail(mail.Email{
		Preheader: vendorName + ": " + subject,
		Title:     "New question from " + vendorName,
		Intro:     []string{message},
		Details:   []mail.Detail{{Label: "Business", Value: vendorName}, {Label: "Subject", Value: subject}},
		Button:    mail.Button{Label: "Open the support inbox", URL: inboxURL},
		Footer:    "You're receiving this because you look after " + brand.Name + " support.",
	})
}

// supportReplyEmailHTML sends a support reply to the vendor who asked.
func supportReplyEmailHTML(subject, reply, supportURL string) string {
	return renderEmail(mail.Email{
		Preheader: "We've replied to your question: " + subject,
		Title:     brand.Name + " Support replied",
		Intro:     []string{reply},
		Details:   []mail.Detail{{Label: "Your question", Value: subject}},
		Button:    mail.Button{Label: "View the conversation", URL: supportURL},
		Footer:    "You're receiving this because you asked " + brand.Name + " support a question.",
	})
}
