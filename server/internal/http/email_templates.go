package httpapi

// The copy blocks of every email, with their default text (email plan E8).
//
// Each email lists its placeholders and its slots. Defaults are exactly the
// words the email had before it was editable, so an email nobody edited
// is unchanged. {brand} works in every slot. Preview builds the email with
// the made-up data in email_template_samples.go, once per variant.
//
// To add an email: add its catalogue key, a definition here, and build its
// body with copyOf(...).T/P in place of literal text.

import (
	"strings"

	"github.com/spotto/server/internal/domain"
	"github.com/spotto/server/internal/mail"
)

// copyVar is one placeholder an email's slots may use.
type copyVar struct {
	Name   string `json:"name"`
	About  string `json:"about"`
	Sample string `json:"sample"`
}

// copySlot is one editable block of text.
type copySlot struct {
	Name    string `json:"name"`
	Label   string `json:"label"`
	Default string `json:"default"`
	// Multiline slots take paragraphs separated by a blank line.
	Multiline bool `json:"multiline"`
}

func (s *copySlot) isSubject() bool {
	return s.Name == "subject" || strings.HasPrefix(s.Name, "subject_")
}

func (s *copySlot) required() bool {
	return s.isSubject() || s.Name == "title" || strings.HasPrefix(s.Name, "title_")
}

// templatePreview is one way an email can look.
type templatePreview struct {
	Label       string // "" when the email has one look
	SubjectSlot string
	Email       mail.Email
}

type emailTemplateDef struct {
	Key     string
	Vars    []copyVar
	Slots   []copySlot
	Preview func(src copySource) []templatePreview
}

func (d *emailTemplateDef) slot(name string) *copySlot {
	for i := range d.Slots {
		if d.Slots[i].Name == name {
			return &d.Slots[i]
		}
	}
	return nil
}

func (d *emailTemplateDef) hasVar(name string) bool {
	if name == "brand" {
		return true
	}
	for _, v := range d.Vars {
		if v.Name == name {
			return true
		}
	}
	return false
}

func (d *emailTemplateDef) placeholderList() string {
	names := []string{"{brand}"}
	for _, v := range d.Vars {
		names = append(names, "{"+v.Name+"}")
	}
	return strings.Join(names, ", ")
}

// sampleVars are the placeholder values previews show.
func (d *emailTemplateDef) sampleVars() copyVars {
	vars := copyVars{}
	for _, v := range d.Vars {
		vars[v.Name] = v.Sample
	}
	return vars
}

// ---- slot helpers ----

var slotLabels = map[string]string{
	"subject":   "Subject line",
	"preheader": "Inbox preview text",
	"title":     "Heading",
	"intro":     "Main text",
	"button":    "Button label",
	"note":      "Small print",
	"footer":    "Footer (why they got this email)",
}

func slotOf(name, def string) copySlot {
	return copySlot{Name: name, Label: slotLabels[name], Default: def, Multiline: name == "intro"}
}

// variant is a slot used in one case only, e.g. intro_vendor.
func variant(name, label, def string, multiline bool) copySlot {
	return copySlot{Name: name, Label: label, Default: def, Multiline: multiline}
}

// standard builds the usual slots; an empty default leaves a slot out.
func standard(subject, preheader, title, intro, button, note, footer string) []copySlot {
	var out []copySlot
	for _, p := range [][2]string{
		{"subject", subject}, {"preheader", preheader}, {"title", title}, {"intro", intro},
		{"button", button}, {"note", note}, {"footer", footer},
	} {
		if p[1] != "" {
			out = append(out, slotOf(p[0], p[1]))
		}
	}
	return out
}

func one(build func(src copySource) mail.Email) func(src copySource) []templatePreview {
	return func(src copySource) []templatePreview {
		return []templatePreview{{SubjectSlot: "subject", Email: build(src)}}
	}
}

// Placeholders shared by several emails.
var (
	varBusiness = copyVar{"business", "The business's name", sampleBusiness}
	varService  = copyVar{"service", "What was booked", sampleService}
)

// Text shared by several emails' defaults.
const (
	vendorSupportNote   = "If you have questions, contact {brand} support from the vendor portal."
	vendorStatusFooter  = "You're receiving this because you registered {business} on {brand}."
	bookingFooter       = "You're receiving this because you made a booking on {brand}."
	vendorBookingFooter = "You're receiving this because you own a business that takes bookings on {brand}."
	billingFooter       = "You're receiving this because you manage billing for a {brand} business."
)

var emailTemplates = []*emailTemplateDef{
	{
		Key: emailPasswordReset,
		Slots: standard("Reset your {brand} password",
			"Use this link within the next hour to choose a new password.",
			"Reset your password",
			"We got a request to reset the password for your {brand} account. Tap the button below to choose a new one.",
			"Set a new password",
			"This link expires in 1 hour and can only be used once. If you didn't ask for a reset, you can safely ignore this email; your password won't change.",
			"You're receiving this because a password reset was requested for your account."),
		Preview: one(func(src copySource) mail.Email { return resetMail(src, sampleLink) }),
	},
	{
		Key:  emailVendorAccountSetup,
		Vars: []copyVar{varBusiness},
		Slots: standard("Set up your {business} account on {brand}",
			"Choose a password to start managing {business} on {brand}.",
			"Your {business} account is ready",
			"{brand} support has moved the {business} business account to this email address. Choose a password to sign in to the vendor portal.",
			"Choose a password",
			"This link expires in 24 hours and can only be used once. If you weren't expecting this, contact {brand} support.",
			"You're receiving this because {brand} support set this address as the login for a business account."),
		Preview: one(func(src copySource) mail.Email { return accountSetupMail(src, sampleBusiness, sampleLink) }),
	},
	{
		Key:  emailLoginEmailChanged,
		Vars: []copyVar{{"new_email", "The new login email", sampleNewEmail}},
		Slots: standard("Your {brand} login email was changed",
			"This address no longer signs in to your {brand} account.",
			"Your {brand} login email was changed",
			"The login email for your {brand} account was changed to {new_email}, and every other device was signed out.",
			"",
			"If you didn't do this, contact {brand} support straight away.",
			"You're receiving this because this address used to sign in to a {brand} account."),
		Preview: one(func(src copySource) mail.Email { return ownEmailChangedMail(src, sampleNewEmail) }),
	},
	{
		Key: emailOperatorSetup,
		Slots: standard("Set up your {brand} Command Center access",
			"Choose a password to sign in to the {brand} Command Center.",
			"You've been given Command Center access",
			"A {brand} super-admin added this address as a Command Center operator. Choose a password to sign in, then turn on two-factor authentication.",
			"Choose a password",
			"This link expires in 24 hours and can only be used once. If you weren't expecting this, ignore this email and tell {brand} support.",
			"You're receiving this because a {brand} super-admin added this address as an operator."),
		Preview: one(func(src copySource) mail.Email { return operatorSetupMail(src, sampleLink) }),
	},
	{
		Key:  emailVendorLoginChanged,
		Vars: []copyVar{varBusiness},
		Slots: standard("Your {brand} login was changed",
			"This address no longer signs in to {business} on {brand}.",
			"Your {brand} login was changed",
			"{brand} support moved the login for the {business} business account to a different email address, and signed it out on every device. This address can no longer sign in to it.",
			"",
			"If you think this was a mistake, reply to this email or contact {brand} support.",
			"You're receiving this because this address used to sign in to a {brand} business account."),
		Preview: one(func(src copySource) mail.Email { return loginEmailChangedMail(src, sampleBusiness) }),
	},
	{
		Key:  emailBookingConfirmed,
		Vars: []copyVar{varService},
		Slots: standard("Your {brand} booking is confirmed",
			"Your booking code for {service} is inside.",
			"You're booked in!",
			"Your booking for {service} is confirmed. Show this code when you arrive:",
			"",
			"You can see and manage this booking any time in the {brand} app.",
			bookingFooter),
		Preview: one(func(src copySource) mail.Email {
			return bookingConfirmedMail(src, sampleBooking(), sampleService, sampleAmount)
		}),
	},
	{
		Key:  emailBookingCancelled,
		Vars: []copyVar{varService},
		Slots: []copySlot{
			slotOf("subject", "Your {brand} booking was cancelled"),
			slotOf("preheader", "Your booking for {service} was cancelled."),
			slotOf("title", "Your booking was cancelled"),
			variant("intro_traveller", "Main text when the traveller cancelled", "You cancelled your booking for {service}.", true),
			variant("intro_vendor", "Main text when the business cancelled", "Sorry: {service} had to cancel your booking.", true),
			variant("intro_admin", "Main text when the team cancelled", "Sorry: {brand} had to cancel your booking for {service}.", true),
			variant("note_traveller", "Small print when the traveller cancelled", "If you didn't cancel this booking, reply to this email straight away.", false),
			variant("note", "Small print when the business or the team cancelled", "Open the {brand} app to find another spot nearby.", false),
			slotOf("footer", bookingFooter),
		},
		Preview: func(src copySource) []templatePreview {
			b := sampleBooking()
			return []templatePreview{
				{"Traveller cancelled", "subject", bookingCancelledMail(src, b, sampleService, cancelByTraveller, sampleRefund(), "succeeded")},
				{"Business cancelled", "subject", bookingCancelledMail(src, b, sampleService, cancelByVendor, sampleRefund(), "pending")},
				{"Cancelled by the team", "subject", bookingCancelledMail(src, b, sampleService, cancelByAdmin, sampleRefund(), "succeeded")},
			}
		},
	},
	{
		Key:  emailBookingReminder,
		Vars: []copyVar{varService, {"when", "When it starts, Sri Lankan time", "Jan 15, 10:00 AM"}},
		Slots: standard("Your {brand} booking is coming up",
			"{service} is coming up on {when}.",
			"Your booking is coming up",
			"Just a reminder: {service} is coming up soon. Show this code when you arrive:",
			"", "",
			"You're receiving this because you have an upcoming booking on {brand}."),
		Preview: one(func(src copySource) mail.Email { return bookingReminderMail(src, sampleBooking(), sampleAmount) }),
	},
	{
		Key:  emailTeamInvite,
		Vars: []copyVar{varBusiness, {"role", "The team role they're invited as", sampleRole}},
		Slots: standard("You've been invited to join {business} on {brand}",
			"Join {business} on {brand}.",
			"You're invited to join {business}",
			"You've been invited to join {business} on {brand} as a {role}.",
			"Accept invite",
			"This invite expires in 7 days. If you weren't expecting it, you can ignore this email.",
			"You're receiving this because a {brand} business owner invited this address to their team."),
		Preview: one(func(src copySource) mail.Email {
			return inviteMail(src, sampleBusiness, sampleRole, sampleCode, sampleLink)
		}),
	},
	{
		Key:  emailProfilePin,
		Vars: []copyVar{varBusiness},
		Slots: standard("Your temporary Business Profile access PIN",
			"Your PIN to edit {business}'s Business Profile.",
			"Your Business Profile access PIN",
			"You've been given temporary edit access to {business}'s Business Profile. Enter this PIN on the Business Profile page:",
			"",
			"Don't share this PIN. If you weren't expecting it, let the business owner know.",
			"You're receiving this because a {brand} business owner granted you profile access."),
		Preview: one(func(src copySource) mail.Email { return profileGrantMail(src, sampleBusiness, samplePin, 30) }),
	},
	{
		Key: emailVendorWeeklyReport,
		Vars: []copyVar{varBusiness,
			{"week", "The week the report covers", "8 Jan – 14 Jan"},
			{"impressions", "How many times the business showed on the map", "420"}},
		Slots: standard("Your week on {brand} — {business}",
			"{impressions} people saw {business} on {brand} last week.",
			"Your week on {brand}",
			"Here's how {business} did on {brand}, {week}.",
			"See full report",
			"",
			"You're receiving this weekly report as the owner of a {brand} business. Turn it off under Account > Notifications > Growth tips."),
		Preview: one(func(src copySource) mail.Email {
			return vendorReportMail(src, sampleVendor(), sampleWeeklyReport(), samplePortalURL+"/reports")
		}),
	},
	{
		Key:  emailSupportTicketNew,
		Vars: []copyVar{varBusiness, {"question", "The ticket's subject, as the business typed it", "Payout question"}},
		Slots: standard("[{brand} Support] {business}: {question}",
			"{business}: {question}",
			"New question from {business}",
			"",
			"Open the support inbox",
			"",
			"You're receiving this because you look after {brand} support."),
		Preview: one(func(src copySource) mail.Email {
			return supportTicketMail(src, sampleBusiness, "Payout question", "When does my payout go out this month?", sampleAdminURL+"/support")
		}),
	},
	{
		Key:  emailSupportReply,
		Vars: []copyVar{{"question", "The ticket's subject, as the business typed it", "Payout question"}},
		Slots: standard("Re: {question}",
			"We've replied to your question: {question}",
			"{brand} Support replied",
			"",
			"View the conversation",
			"",
			"You're receiving this because you asked {brand} support a question."),
		Preview: one(func(src copySource) mail.Email {
			return supportReplyMail(src, "Payout question", "Payouts go out every Friday.", samplePortalURL+"/support")
		}),
	},
	{
		Key: emailBillingPlanActive,
		Vars: []copyVar{
			{"plan", "The plan's name", "growth"},
			{"renews", "How often it renews", "monthly"},
			{"amount", "What was charged, in rupees", "4,500.00"},
			{"period", "What the charge covers", "month"}},
		Slots: standard("Your {brand} plan is active",
			"Your plan is active",
			"Your plan is active",
			"Thanks! Your {brand} {plan} plan is active and renews {renews}. You can change or cancel it any time from Plan & billing in your vendor portal.\n\nCharged: Rs. {amount} for {period}",
			"", "", billingFooter),
		Preview: one(func(src copySource) mail.Email { return billingActiveMail(src, sampleBillingEvent()) }),
	},
	{
		Key:  emailBillingFailed,
		Vars: []copyVar{{"billing_url", "The Plan & billing page", samplePortalURL + "/subscription"}},
		Slots: standard("Your {brand} payment didn't go through",
			"Your payment didn't go through",
			"Your payment didn't go through",
			"PayHere couldn't charge your card for your {brand} plan. Your plan stays active for 7 days; please update your card at PayHere or choose your plan again to keep your features.\n\nPlan & billing: {billing_url}",
			"", "", billingFooter),
		Preview: one(func(src copySource) mail.Email { return billingFailedMail(src, samplePortalURL+"/subscription") }),
	},
	{
		Key:  emailBillingPlanEnded,
		Vars: []copyVar{{"plans_url", "The page to choose a plan", samplePortalURL + "/subscription"}},
		Slots: standard("Your {brand} plan has ended",
			"Your plan has ended",
			"Your plan has ended",
			"Your paid {brand} plan has ended, so your business is now on the Free plan. Your listing stays live; paid features like extra offers and flash sales are paused.\n\nChoose a plan again any time: {plans_url}",
			"", "", billingFooter),
		Preview: one(func(src copySource) mail.Email { return billingPlanEndedMail(src, samplePortalURL+"/subscription") }),
	},
	{
		Key:  emailAccountStatus,
		Vars: []copyVar{{"when", "How long the suspension lasts (suspensions only)", "until 15 January 2027"}},
		Slots: []copySlot{
			variant("subject_suspended", "Subject line when suspended", "Your {brand} account is suspended", false),
			variant("preheader_suspended", "Inbox preview text when suspended", "You can't sign in or post {when}.", false),
			variant("title_suspended", "Heading when suspended", "Your account is suspended", false),
			variant("intro_suspended", "Main text when suspended", "We've suspended your {brand} account {when} because of activity that breaks our community rules.\n\nYou can't sign in or post during this time. After that date you can sign in again as usual.", true),
			variant("subject_closed", "Subject line when closed", "Your {brand} account has been closed", false),
			variant("preheader_closed", "Inbox preview text when closed", "Your account can no longer be used.", false),
			variant("title_closed", "Heading when closed", "Your account has been closed", false),
			variant("intro_closed", "Main text when closed", "We've closed your {brand} account because of activity that breaks our community rules. You can no longer sign in.", true),
			variant("subject_active", "Subject line when active again", "Your {brand} account is active again", false),
			variant("preheader_active", "Inbox preview text when active again", "You can sign in again.", false),
			variant("title_active", "Heading when active again", "Your account is active again", false),
			variant("intro_active", "Main text when active again", "Your {brand} account is active again. You can sign in and use it as usual.", true),
			variant("note", "Small print when suspended or closed", "If you think this is a mistake, reply to this email and our team will look at it.", false),
			slotOf("footer", "You're receiving this because it's about your {brand} account."),
		},
		Preview: func(src copySource) []templatePreview {
			until := sampleTime
			return []templatePreview{
				{"Suspended", "subject_suspended", accountStatusMail(src, domain.AccountSuspended, &until)},
				{"Closed", "subject_closed", accountStatusMail(src, domain.AccountBanned, nil)},
				{"Active again", "subject_active", accountStatusMail(src, domain.AccountActive, nil)},
			}
		},
	},
	{
		Key:  emailVendorApplicationReceived,
		Vars: []copyVar{varBusiness},
		Slots: standard("We're reviewing {business} for {brand}",
			"We're reviewing {business}.",
			"Thanks for registering {business}",
			"We've received your application to list {business} on {brand}. Our team reviews every new business, usually within two working days, and we'll email you when it's done.\n\nMeanwhile you can finish your profile: photos, opening hours and a short description help us approve you faster.",
			"Finish your profile",
			"",
			"You're receiving this because you registered a business on {brand}."),
		Preview: one(func(src copySource) mail.Email { return applicationReceivedMail(src, sampleBusiness, samplePortalURL) }),
	},
	vendorStatusTemplate(emailVendorApproved, standard("{business} is approved on {brand}",
		"People can now find {business} on {brand}.",
		"You're approved!",
		"Good news: we've approved {business}. People nearby can now find you on the {brand} map.\n\nAdd an offer or a bookable service to give them a reason to visit.",
		"Open the vendor portal", vendorSupportNote, vendorStatusFooter)),
	func() *emailTemplateDef {
		slots := standard("Changes needed for {business} on {brand}",
			"A few changes and we can approve {business}.",
			"A few changes needed",
			"Thanks for registering {business}. Before we can approve it, we need a few changes to your profile.",
			"Update your profile",
			"Once you've made the changes, we'll review {business} again. "+vendorSupportNote,
			vendorStatusFooter)
		// After the intro: shown when the admin wrote no note.
		slots = append(slots[:4], append([]copySlot{variant("intro_no_note", "Text when the team wrote no note", "Sign in to the vendor portal to see what needs updating.", true)}, slots[4:]...)...)
		return vendorStatusTemplate(emailVendorChangesRequested, slots)
	}(),
	vendorStatusTemplate(emailVendorRejected, standard("Your {brand} application for {business}",
		"An update on your application for {business}.",
		"We couldn't approve your application",
		"Thanks for registering {business} on {brand}. After reviewing it, we weren't able to approve it.",
		"", vendorSupportNote, vendorStatusFooter)),
	vendorStatusTemplate(emailVendorSuspended, standard("{business} has been suspended on {brand}",
		"{business} is hidden from people for now.",
		"{business} has been suspended",
		"We've suspended {business} on {brand}. While it's suspended, people can't see your place or offers.",
		"", vendorSupportNote, vendorStatusFooter)),
	vendorStatusTemplate(emailVendorReinstated, standard("{business} is back on {brand}",
		"{business} is visible to people again.",
		"{business} is back on {brand}",
		"We've reinstated {business}. Your place and offers are visible to people again.",
		"Open the vendor portal", vendorSupportNote, vendorStatusFooter)),
	{
		Key:  emailVendorNewBooking,
		Vars: []copyVar{varService, {"when", "When it starts, Sri Lankan time", "Jan 15, 10:00 AM"}, {"party", "How many people", "2"}},
		Slots: standard("New booking: {service}",
			"{when}, party of {party}.",
			"New booking: {service}",
			"A guest just booked {service}. They'll show this booking code when they arrive.",
			"See your bookings", "", vendorBookingFooter),
		Preview: one(func(src copySource) mail.Email {
			return vendorNewBookingMail(src, sampleBooking(), sampleService, sampleAmount, samplePortalURL+"/bookings")
		}),
	},
	{
		Key:  emailVendorBookingCancelled,
		Vars: []copyVar{varService},
		Slots: standard("Booking cancelled: {service}",
			"The guest cancelled {service}.",
			"Booking cancelled: {service}",
			"The guest cancelled their booking for {service}. The place is free again.",
			"See your bookings",
			"Any refund follows your cancellation policy; {brand} handles it for you.",
			vendorBookingFooter),
		Preview: one(func(src copySource) mail.Email {
			return vendorBookingCancelledMail(src, sampleBooking(), sampleService, samplePortalURL+"/bookings")
		}),
	},
	{
		Key:  emailVendorOfferTakenDown,
		Vars: []copyVar{{"offer", "The offer's title", sampleOfferTitle}},
		Slots: standard("Your {brand} offer was taken down",
			"Your offer {offer} was taken down.",
			"Your offer was taken down",
			"We've taken down your offer \u201c{offer}\u201d. People can no longer see or claim it.",
			"Review your offers",
			"Offers already claimed can still be redeemed. "+vendorSupportNote,
			"You're receiving this because you own a business on {brand}."),
		Preview: one(func(src copySource) mail.Email {
			return offerTakenDownMail(src, domain.Offer{Title: sampleOfferTitle}, "The price shown didn't match the menu.", samplePortalURL+"/offers")
		}),
	},
	{
		Key:  emailVendorServiceTakenDown,
		Vars: []copyVar{varService},
		Slots: standard("Your {brand} listing was taken down",
			"{service} was taken down.",
			"Your listing was taken down",
			"We've taken down \u201c{service}\u201d. Travellers can no longer see or book it.",
			"Review your listings",
			"Upcoming bookings that still stand are yours to honour; if you cancel one, the guest is refunded in full. "+vendorSupportNote,
			vendorBookingFooter),
		Preview: one(func(src copySource) mail.Email {
			return serviceTakenDownMail(src, sampleService, "The photos don't match the tour on offer.", 2, 0, samplePortalURL+"/services")
		}),
	},
	{
		Key:  emailVendorServiceReinstated,
		Vars: []copyVar{varService},
		Slots: standard("Your {brand} listing is back",
			"{service} is back on {brand}.",
			"Your listing is back",
			"We've reinstated \u201c{service}\u201d. Dates cancelled by the takedown stay cancelled, so add new ones if you need them.",
			"Review your listings",
			vendorSupportNote,
			vendorBookingFooter),
		Preview: one(func(src copySource) mail.Email {
			return serviceReinstatedMail(src, sampleService, true, samplePortalURL+"/services")
		}),
	},
	{
		Key:  emailVendorPayoutPaid,
		Vars: []copyVar{{"amount", "The payout amount", sampleAmount}},
		Slots: standard("Your {brand} payout is on its way",
			"{amount} is on its way to your bank account.",
			"Your payout is on its way",
			"We've sent {amount} to your bank account. Banks usually take one to two working days to show it.",
			"See your earnings", "",
			"You're receiving this because you own a business on {brand}. Turn payout emails off under Account > Notifications."),
		Preview: one(func(src copySource) mail.Email {
			return payoutPaidMail(src, samplePayout(), samplePortalURL+"/earnings")
		}),
	},
	{
		Key:  emailOpsVendorApplication,
		Vars: []copyVar{varBusiness},
		Slots: standard("[{brand}] New vendor application: {business}",
			"{business} is waiting for review.",
			"New vendor application",
			"{business} registered and is waiting for review in the approval queue.",
			"Open the approval queue", "",
			"You're receiving this because you look after {brand} vendor approvals."),
		Preview: one(func(src copySource) mail.Email {
			return opsVendorApplicationMail(src, sampleVendor(), "Nimal Perera", "owner@example.com", sampleAdminURL+"/queue")
		}),
	},
	{
		Key:  emailOpsContactMessage,
		Vars: []copyVar{{"sender", "The sender's name, or their email when they gave no name", "Ama Silva"}},
		Slots: standard("[{brand}] Website message from {sender}",
			"New message from the website contact form.",
			"New website message",
			"", "",
			"This came from the public contact form, so treat any links or requests in it with care. Reply from your own inbox to the address above.",
			"You're receiving this because you look after the {brand} ops inbox."),
		Preview: one(func(src copySource) mail.Email {
			return contactMessageMail(src, "Ama Silva", "ama@example.com", "Traveller", "/contact", "Hi, do you list places in Ella?")
		}),
	},
	{
		Key: emailVerifyEmail,
		Slots: standard("Confirm your email for {brand}",
			"Confirm this is your email address.",
			"Confirm your email",
			"Tap the button below to confirm this is the email address for your {brand} account. We use it for booking confirmations, receipts and to help you get back in if you forget your password.",
			"Confirm my email",
			"This link works for 48 hours. If you didn't create a {brand} account or change its email, you can ignore this email.",
			"You're receiving this because this address was entered on a {brand} account."),
		Preview: one(func(src copySource) mail.Email { return verifyMail(src, sampleLink) }),
	},
	{
		Key: emailAccountDeleted,
		Slots: standard("Your {brand} account was deleted",
			"Your {brand} account and its personal data have been deleted.",
			"Your account was deleted",
			"Your {brand} account was deleted from the app just now, along with your profile and personal data.\n\nYou're welcome back any time with a new account.",
			"",
			"If you didn't delete your account, reply to this email straight away.",
			"You're receiving this because this address belonged to a {brand} account."),
		Preview: one(func(src copySource) mail.Email { return accountDeletedMail(src) }),
	},
	{
		Key:  emailRefundProcessed,
		Vars: []copyVar{{"amount", "The refund amount", sampleAmount}},
		Slots: standard("Your {brand} refund is on its way",
			"{amount} is on its way back to you.",
			"Your refund is on its way",
			"We've sent {amount} back to the card or account you paid with. Banks usually take a few working days to show it.",
			"",
			"If it hasn't arrived after 10 working days, reply to this email with the booking code and we'll look into it.",
			bookingFooter),
		Preview: one(func(src copySource) mail.Email { return refundProcessedMail(src, sampleRefund(), sampleBooking()) }),
	},
	{
		Key:  emailPurchaseReceipt,
		Vars: []copyVar{{"item", "What was bought", "Galle Fort walking guide"}},
		Slots: standard("Your {brand} receipt",
			"Thanks for your purchase: {item}.",
			"Thanks for your purchase",
			"{item} is unlocked in your {brand} app. Keep this email as your receipt.",
			"",
			"Questions about this purchase? Reply to this email with the receipt number.",
			"You're receiving this because you bought something on {brand}."),
		Preview: one(func(src copySource) mail.Email { return purchaseReceiptMail(src, samplePurchase(), "PayHere") }),
	},
}

// vendorStatusTemplate is one of the five status-change emails.
func vendorStatusTemplate(key string, slots []copySlot) *emailTemplateDef {
	return &emailTemplateDef{
		Key:   key,
		Vars:  []copyVar{varBusiness},
		Slots: slots,
		Preview: func(src copySource) []templatePreview {
			return []templatePreview{
				{"With a note from the team", "subject", vendorStatusMail(src, key, sampleBusiness, "Please add a photo of your shop front.", samplePortalURL)},
				{"Without a note", "subject", vendorStatusMail(src, key, sampleBusiness, "", samplePortalURL)},
			}
		},
	}
}

// emailTemplateByKey is filled in init: the definitions' previews call the
// builders, which look definitions up here.
var emailTemplateByKey map[string]*emailTemplateDef

func init() {
	emailTemplateByKey = make(map[string]*emailTemplateDef, len(emailTemplates))
	for _, d := range emailTemplates {
		emailTemplateByKey[d.Key] = d
	}
}

// previewTemplate renders every look of an email with sample data and src.
type renderedPreview struct {
	Label   string `json:"label,omitempty"`
	Subject string `json:"subject"`
	HTML    string `json:"html"`
	Text    string `json:"text"`
}

func previewTemplate(def *emailTemplateDef, src copySource) []renderedPreview {
	vars := def.sampleVars()
	c := copyOf(src, def.Key, vars)
	var out []renderedPreview
	for _, p := range def.Preview(src) {
		html := renderEmail(p.Email)
		out = append(out, renderedPreview{Label: p.Label, Subject: c.T(p.SubjectSlot), HTML: html, Text: mail.HTMLToText(html)})
	}
	return out
}
