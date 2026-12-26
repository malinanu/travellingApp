package httpapi

// Lifecycle, digest and website emails (email plan E12): their catalogue
// entries, editable copy and bodies. What triggers each one is in
// email_lifecycle_send.go; the website pair in newsletter_confirm.go.
//
//	Traveller  T11 welcome, T12 review request, T13 new sign-in alert,
//	           T14 support ticket received and replied
//	Vendor     V18 new review, V19 daily claims digest, V20 ad approved or
//	           rejected, V21 payout account verified or needs attention,
//	           V22 plan renewing or ending soon, V23 business registration
//	           verified or failed
//	Ops        A5 daily ops digest, A6 payment or refund failure alert,
//	           A7 admin security alert, A8 new content report
//	Website    W1 contact auto-reply, W2 newsletter double opt-in
//
// They join the shared catalogue, copy templates, timings and preference
// topics in init below, so the admin pages (Email automations, templates,
// log) list them like every other email.

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/spotto/server/internal/domain"
	"github.com/spotto/server/internal/mail"
	"github.com/spotto/server/internal/store/postgres"
)

// Catalogue keys.
const (
	emailWelcome                 = "auth.welcome"
	emailReviewRequest           = "booking.review_request"
	emailNewSignIn               = "auth.new_sign_in"
	emailTravellerTicketReceived = "support.traveller_ticket_received"
	emailTravellerTicketReply    = "support.traveller_ticket_reply"

	emailVendorNewReview     = "vendor.new_review"
	emailVendorClaimsDigest  = "vendor.claims_digest"
	emailVendorAdDecision    = "vendor.ad_decision"
	emailVendorPayoutAccount = "vendor.payout_account"
	emailBillingRenewalSoon  = "billing.renewal_soon"
	emailVendorBRCert        = "vendor.br_cert"

	emailOpsDailyDigest      = "ops.daily_digest"
	emailFinancePaymentAlert = "finance.payment_alert"
	emailAdminSecurityAlert  = "admin.security_alert"
	emailOpsContentReport    = "ops.content_report"

	emailWebContactAutoReply  = "web.contact_autoreply"
	emailWebNewsletterConfirm = "web.newsletter_confirm"
)

var lifecycleEmailCatalog = []emailKind{
	{emailWelcome, postgres.EmailNotification, "traveller", "Welcome after a traveller's first sign-up, by email, Google or Apple"},
	{emailReviewRequest, postgres.EmailNotification, "traveller", "Asks for a review a while after a finished booking"},
	{emailNewSignIn, postgres.EmailSecurity, "everyone", "Sign-in from a device the account hasn't used before"},
	{emailTravellerTicketReceived, postgres.EmailTransactional, "traveller", "Traveller's support question received"},
	{emailTravellerTicketReply, postgres.EmailTransactional, "traveller", "Support replied to a traveller's question"},
	{emailVendorNewReview, postgres.EmailNotification, "vendor", "New review of the business (follows the owner's review notifications switch)"},
	{emailVendorClaimsDigest, postgres.EmailNotification, "vendor", "Yesterday's offer claims, once a day when there were any (follows the owner's redemptions switch)"},
	{emailVendorAdDecision, postgres.EmailTransactional, "vendor", "Ad campaign approved, or sent back with the team's reason"},
	{emailVendorPayoutAccount, postgres.EmailTransactional, "vendor", "Bank details verified, or money waiting on bank details"},
	{emailBillingRenewalSoon, postgres.EmailTransactional, "vendor", "Paid plan renews or ends soon"},
	{emailVendorBRCert, postgres.EmailTransactional, "vendor", "Business registration certificate verified, or couldn't be verified"},
	{emailOpsDailyDigest, postgres.EmailTransactional, "admin", "Morning ops digest: queues, refunds, payouts, bounces, reports"},
	{emailFinancePaymentAlert, postgres.EmailTransactional, "admin", "A refund failed at the gateway, or the daily payment check found new issues"},
	{emailAdminSecurityAlert, postgres.EmailSecurity, "admin", "Admin sign-in from a new device, or a change to an admin's access"},
	{emailOpsContentReport, postgres.EmailTransactional, "admin", "A traveller reported a place, review or photo"},
	{emailWebContactAutoReply, postgres.EmailTransactional, "everyone", "Auto-reply to a website contact message"},
	{emailWebNewsletterConfirm, postgres.EmailTransactional, "everyone", "Confirm link for a website newsletter sign-up"},
}

// Timing names these emails add.
const timingHoursAfter = "hours_after"

// Defaults for the timings, changeable on the Email automations page.
const (
	defaultReviewRequestHours = 4
	defaultClaimsDigestHour   = 9
	defaultRenewalNoticeHours = 72
	defaultOpsDigestHour      = 8
)

var lifecycleEmailTimings = map[string][]emailTimingDef{
	emailReviewRequest: {{
		Name: timingHoursAfter, Label: "Hours after the booking ends", Unit: timingHours,
		Help:    "A finished booking (completed or checked in) gets the review request once this long has passed since it ended, unless they already reviewed the place.",
		Default: defaultReviewRequestHours, Min: 1, Max: 168,
	}},
	emailVendorClaimsDigest: {{
		Name: timingSendHour, Label: "Send from", Unit: timingHour,
		Help:    "Colombo time. The digest covers the day before and goes out from this hour.",
		Default: defaultClaimsDigestHour, Min: 0, Max: 23,
	}},
	emailBillingRenewalSoon: {{
		Name: timingHoursBefore, Label: "Hours before the plan renews or ends", Unit: timingHours,
		Help:    "A paid plan gets this email once its current period is this close to ending.",
		Default: defaultRenewalNoticeHours, Min: 24, Max: 336,
	}},
	emailOpsDailyDigest: {{
		Name: timingSendHour, Label: "Send from", Unit: timingHour,
		Help:    "Colombo time. The digest goes to the ops inbox from this hour.",
		Default: defaultOpsDigestHour, Min: 0, Max: 23,
	}},
}

// lifecycleEmailTopics puts the vendor emails behind the toggles the
// vendor portal already has.
var lifecycleEmailTopics = map[string]string{
	emailVendorNewReview:    topicReviews,
	emailVendorClaimsDigest: topicRedemptions,
}

func init() {
	for _, k := range lifecycleEmailCatalog {
		emailCatalog = append(emailCatalog, k)
		emailCatalogByKey[k.Key] = k
	}
	// email_templates.go's init builds emailTemplateByKey from
	// emailTemplates; whichever init runs first, both end up holding these.
	for _, d := range lifecycleEmailTemplates {
		emailTemplates = append(emailTemplates, d)
		if emailTemplateByKey != nil {
			emailTemplateByKey[d.Key] = d
		}
	}
	for k, defs := range lifecycleEmailTimings {
		emailTimingDefs[k] = defs
	}
	for k, t := range lifecycleEmailTopics {
		emailKindTopic[k] = t
	}
}

// ---- samples for previews ----

const (
	sampleTravellerName = "Ama"
	sampleDevice        = "Chrome on Windows"
	sampleCampaign      = "Weekend brunch push"
)

// ---- copy ----

var lifecycleEmailTemplates = []*emailTemplateDef{
	{
		Key:  emailWelcome,
		Vars: []copyVar{{"name", "The traveller's first name, or \"there\" when we don't know it", sampleTravellerName}},
		Slots: standard("Welcome to {brand}",
			"Places, deals and things to do near you.",
			"Welcome to {brand}, {name}!",
			"Thanks for joining. {brand} shows you what's around you right now: places worth a visit, deals you can claim on the spot and things to do today.\n\nSave places you like, plan a trip day by day, and book tours and tables straight from the app.",
			"",
			"Turn on location in the app to see what's nearby.",
			"You're receiving this because you just created a {brand} account."),
		Preview: one(func(src copySource) mail.Email { return welcomeMail(src, sampleTravellerName) }),
	},
	{
		Key:  emailReviewRequest,
		Vars: []copyVar{varService, varBusiness},
		Slots: standard("How was {service}?",
			"Tell others what {business} was like.",
			"How was your visit?",
			"We hope you enjoyed {service} at {business}. A quick rating in the {brand} app helps other travellers choose, and helps {business} know what went well.",
			"", "",
			"You're receiving this because you finished a booking on {brand}."),
		Preview: one(func(src copySource) mail.Email {
			return reviewRequestMail(src, sampleBooking(), sampleService, sampleBusiness)
		}),
	},
	{
		Key:  emailNewSignIn,
		Vars: []copyVar{{"device", "The device or browser that signed in", sampleDevice}},
		Slots: standard("New sign-in to your {brand} account",
			"Your account was used on {device}.",
			"New sign-in to your account",
			"Your {brand} account was just signed in on a device it hasn't used before.",
			"",
			"If this was you, there's nothing to do. If it wasn't, change your password straight away and sign out the devices you don't know from your account's security settings.",
			"You're receiving this because it's about the security of your {brand} account."),
		Preview: one(func(src copySource) mail.Email {
			return newSignInMail(src, emailNewSignIn, sampleDevice, "Vendor portal", sampleTime, "203.0.113.7")
		}),
	},
	{
		Key:  emailTravellerTicketReceived,
		Vars: []copyVar{{"question", "The question's subject, as the traveller typed it", "Refund for my tour"}},
		Slots: standard("We got your question: {question}",
			"Our team will reply by email.",
			"We got your question",
			"Thanks for getting in touch. Our team reads every question and usually replies within one working day. We'll email you here when we do.",
			"", "",
			"You're receiving this because you asked {brand} support a question."),
		Preview: one(func(src copySource) mail.Email {
			return travellerTicketReceivedMail(src, "Refund for my tour", "My tour was cancelled, when will I get my money back?")
		}),
	},
	{
		Key:  emailTravellerTicketReply,
		Vars: []copyVar{{"question", "The question's subject, as the traveller typed it", "Refund for my tour"}},
		Slots: standard("Re: {question}",
			"We've replied to your question: {question}",
			"{brand} Support replied",
			"",
			"",
			"You can see the conversation under Help in the {brand} app.",
			"You're receiving this because you asked {brand} support a question."),
		Preview: one(func(src copySource) mail.Email {
			return travellerTicketReplyMail(src, "Refund for my tour", "Refunds reach your card within 5 to 10 working days.")
		}),
	},
	{
		Key:  emailVendorNewReview,
		Vars: []copyVar{varBusiness, {"rating", "The star rating, 1 to 5", "5"}},
		Slots: standard("New {rating}-star review for {business}",
			"A guest rated {business} {rating} stars.",
			"You have a new review",
			"A guest just left {business} a {rating}-star review on {brand}.",
			"See your reviews",
			"Replying to reviews, good or bad, shows people you care.",
			"You're receiving this because you own a business on {brand}. Turn review emails off under Account > Notifications."),
		Preview: one(func(src copySource) mail.Email {
			return vendorNewReviewMail(src, sampleBusiness, 5, "Lovely staff and the best coffee in town.", samplePortalURL+"/dashboard")
		}),
	},
	{
		Key: emailVendorClaimsDigest,
		Vars: []copyVar{varBusiness,
			{"claimed", "How many offers were claimed", "12"},
			{"day", "The day the digest covers", "Thu 14 Jan"}},
		Slots: standard("{claimed} offer claims at {business} yesterday",
			"Your {brand} claims for {day}.",
			"Yesterday's claims",
			"Here's how your offers did on {day}.",
			"See your offers",
			"Codes not yet redeemed can still be scanned at the counter until they expire.",
			"You're receiving this daily digest as the owner of a {brand} business. Turn it off under Account > Notifications > Redemptions."),
		Preview: one(func(src copySource) mail.Email {
			return claimsDigestMail(src, postgres.VendorClaimsDay{VendorName: sampleBusiness, Claimed: 12, Redeemed: 8, TopOffer: sampleOfferTitle, TopOfferN: 7},
				sampleTime, samplePortalURL+"/offers")
		}),
	},
	{
		Key:  emailVendorAdDecision,
		Vars: []copyVar{{"campaign", "The ad campaign's name", sampleCampaign}},
		Slots: []copySlot{
			variant("subject_approved", "Subject line when approved", "Your {brand} ad is approved: {campaign}", false),
			variant("title_approved", "Heading when approved", "Your ad is approved", false),
			variant("intro_approved", "Main text when approved and scheduled", "Good news: we've approved \u201c{campaign}\u201d. It's scheduled and goes live on the start date below.", true),
			variant("intro_pay", "Main text when approved and waiting for payment", "Good news: we've approved \u201c{campaign}\u201d. Pay for it under Ads in the vendor portal and it will be scheduled for the start date below.", true),
			variant("subject_rejected", "Subject line when sent back", "Your {brand} ad needs changes: {campaign}", false),
			variant("title_rejected", "Heading when sent back", "Your ad needs a few changes", false),
			variant("intro_rejected", "Main text when sent back", "We couldn't approve \u201c{campaign}\u201d as it is. Here's what to change, then submit it again:", true),
			slotOf("button", "Open Ads"),
			slotOf("note", vendorSupportNote),
			slotOf("footer", "You're receiving this because you advertise on {brand}."),
		},
		Preview: func(src copySource) []templatePreview {
			c := domain.AdCampaign{Name: sampleCampaign, StartsAt: sampleTime}
			return []templatePreview{
				{"Approved and scheduled", "subject_approved", adDecisionMail(src, c, domain.AdScheduled, "", samplePortalURL+"/ads")},
				{"Approved, waiting for payment", "subject_approved", adDecisionMail(src, c, domain.AdPendingPayment, "", samplePortalURL+"/ads")},
				{"Sent back", "subject_rejected", adDecisionMail(src, c, domain.AdRejected, "The image has too much text on it.", samplePortalURL+"/ads")},
			}
		},
	},
	{
		Key:  emailVendorPayoutAccount,
		Vars: []copyVar{varBusiness},
		Slots: []copySlot{
			variant("subject_verified", "Subject line when verified", "Your {brand} bank details are verified", false),
			variant("title_verified", "Heading when verified", "Bank details verified", false),
			variant("intro_verified", "Main text when verified", "We've checked the bank details for {business}. Payouts will go to this account from the next payout run.", true),
			variant("subject_attention", "Subject line when money is waiting", "Your {brand} payout is waiting on bank details", false),
			variant("title_attention", "Heading when money is waiting", "Your payout needs your bank details", false),
			variant("intro_attention", "Main text when money is waiting", "{business} has money due from {brand}, but we can't pay it yet because there are no verified bank details on file.\n\nAdd or check your bank details under Earnings. Once our team has verified them, the money goes out in the next payout run.", true),
			slotOf("button", "Open Earnings"),
			slotOf("note", "If you change your bank details later, we check them again before the next payout."),
			slotOf("footer", "You're receiving this because you own a business on {brand}."),
		},
		Preview: func(src copySource) []templatePreview {
			return []templatePreview{
				{"Verified", "subject_verified", payoutAccountMail(src, true, sampleBusiness, "1234", samplePortalURL+"/earnings")},
				{"Money waiting on bank details", "subject_attention", payoutAccountMail(src, false, sampleBusiness, "", samplePortalURL+"/earnings")},
			}
		},
	},
	{
		Key: emailBillingRenewalSoon,
		Vars: []copyVar{
			{"plan", "The plan's name", "Growth"},
			{"date", "When it renews or ends", "15 January 2027"}},
		Slots: []copySlot{
			variant("subject_renewing", "Subject line when renewing", "Your {brand} {plan} plan renews on {date}", false),
			variant("title_renewing", "Heading when renewing", "Your plan renews soon", false),
			variant("intro_renewing", "Main text when renewing", "Your {brand} {plan} plan renews on {date}, and PayHere will charge the card you pay with.\n\nIf that card has expired or changed, update it at PayHere before then so your features don't pause. To change or cancel your plan, open Plan & billing.", true),
			variant("subject_ending", "Subject line when ending", "Your {brand} {plan} plan ends on {date}", false),
			variant("title_ending", "Heading when ending", "Your plan ends soon", false),
			variant("intro_ending", "Main text when ending", "Your {brand} {plan} plan won't renew, so it ends on {date}. After that your business moves to the Free plan: your listing stays live, and paid features like extra offers and flash sales pause.\n\nWant to keep them? Choose a plan again from Plan & billing.", true),
			slotOf("button", "Open Plan & billing"),
			slotOf("footer", billingFooter),
		},
		Preview: func(src copySource) []templatePreview {
			end := sampleTime
			sub := domain.VendorSubscription{PackageSlug: "growth", Interval: domain.IntervalMonthly, Amount: 4500, CurrentPeriodEnd: &end, Provider: "payhere"}
			ending := sub
			ending.CancelAtPeriodEnd = true
			return []templatePreview{
				{"Renewing", "subject_renewing", renewalSoonMail(src, sub, samplePortalURL+"/subscription")},
				{"Ending", "subject_ending", renewalSoonMail(src, ending, samplePortalURL+"/subscription")},
			}
		},
	},
	{
		Key:  emailVendorBRCert,
		Vars: []copyVar{varBusiness},
		Slots: []copySlot{
			variant("subject_verified", "Subject line when verified", "{business}'s business registration is verified", false),
			variant("title_verified", "Heading when verified", "Business registration verified", false),
			variant("intro_verified", "Main text when verified", "We checked your Business Registration certificate against the government registry and it matches. {business} now shows as a verified business.", true),
			variant("subject_failed", "Subject line when it couldn't be verified", "We couldn't verify {business}'s business registration", false),
			variant("title_failed", "Heading when it couldn't be verified", "We couldn't verify your registration", false),
			variant("intro_failed", "Main text when it couldn't be verified", "We checked the certificate number for {business} against the government registry, but it didn't match a registered business.\n\nCheck the number on your certificate, correct it on your profile and we'll check again.", true),
			slotOf("button", "Open your profile"),
			slotOf("note", vendorSupportNote),
			slotOf("footer", vendorStatusFooter),
		},
		Preview: func(src copySource) []templatePreview {
			return []templatePreview{
				{"Verified", "subject_verified", brCertMail(src, true, sampleBusiness, "PV 00012345", samplePortalURL+"/profile")},
				{"Couldn't be verified", "subject_failed", brCertMail(src, false, sampleBusiness, "PV 00012345", samplePortalURL+"/profile")},
			}
		},
	},
	{
		Key:  emailOpsDailyDigest,
		Vars: []copyVar{{"day", "Today's date", "Fri 15 Jan"}},
		Slots: standard("[{brand}] Ops digest for {day}",
			"What needs the team today.",
			"Good morning: today's ops digest",
			"Here's what's waiting for the team this morning. Counts of bounces and failures cover the last 24 hours; the rest is what is open right now.",
			"Open the Command Center", "",
			"You're receiving this because you look after the {brand} ops inbox. It can be turned off on the Email automations page."),
		Preview: one(func(src copySource) mail.Email {
			return opsDigestMail(src, postgres.OpsDigestCounts{VendorApplications: 3, OpenReports: 2, OpenSupport: 4, RefundsToAction: 1, PayoutDrafts: 5, EmailsBounced: 2, JobBacklog: 12},
				sampleTime, sampleAdminURL)
		}),
	},
	{
		Key:  emailFinancePaymentAlert,
		Vars: []copyVar{{"count", "How many new payment issues", "3"}},
		Slots: []copySlot{
			variant("subject_refund", "Subject line when a refund failed", "[{brand} Finance] A refund failed at the gateway", false),
			variant("title_refund", "Heading when a refund failed", "A refund failed", false),
			variant("intro_refund", "Main text when a refund failed", "The payment gateway refused a refund, so the money hasn't gone back to the traveller yet. Retry it or pay it back by hand from Finance, and let the traveller know.", true),
			variant("subject_recon", "Subject line for new payment issues", "[{brand} Finance] {count} new payment issue(s) to check", false),
			variant("title_recon", "Heading for new payment issues", "New payment issues", false),
			variant("intro_recon", "Main text for new payment issues", "Today's payment check found {count} new payment(s) left half-way, for example paid at the gateway but not recorded, or charged more than once. Each one says what to do on Finance > Payment issues.", true),
			slotOf("button", "Open Finance"),
			slotOf("footer", "You're receiving this because you look after payouts and payments in the {brand} Command Center."),
		},
		Preview: func(src copySource) []templatePreview {
			return []templatePreview{
				{"Refund failed", "subject_refund", refundFailedMail(src, sampleRefund(), sampleAdminURL+"/finance")},
				{"New payment issues", "subject_recon", paymentIssuesMail(src, 3, sampleAdminURL+"/finance")},
			}
		},
	},
	{
		Key:  emailAdminSecurityAlert,
		Vars: []copyVar{{"device", "The device or browser that signed in", sampleDevice}},
		Slots: []copySlot{
			variant("subject", "Subject line for a new sign-in", "New sign-in to your {brand} Command Center account", false),
			variant("title", "Heading for a new sign-in", "New Command Center sign-in", false),
			variant("intro", "Main text for a new sign-in", "Your Command Center account was just signed in on a device it hasn't used before.", true),
			variant("note", "Small print for a new sign-in", "If this wasn't you, change your password now, sign out other devices and tell a super-admin.", false),
			variant("subject_access", "Subject line when access changed", "Your {brand} Command Center access changed", false),
			variant("title_access", "Heading when access changed", "Your access changed", false),
			variant("intro_access", "Main text when access changed", "An admin changed what you can do in the {brand} Command Center. Sign out and back in if a page you need is missing.", true),
			variant("note_access", "Small print when access changed", "If you didn't expect this, tell a super-admin straight away.", false),
			slotOf("footer", "You're receiving this because it's about the security of your {brand} Command Center account."),
		},
		Preview: func(src copySource) []templatePreview {
			return []templatePreview{
				{"New sign-in", "subject", newSignInMail(src, emailAdminSecurityAlert, sampleDevice, "Command Center", sampleTime, "203.0.113.7")},
				{"Access changed", "subject_access", adminAccessChangedMail(src, "Finance team", 6, "super@example.com", sampleTime)},
			}
		},
	},
	{
		Key:  emailOpsContentReport,
		Vars: []copyVar{{"target", "What was reported (place, review or photo)", "review"}},
		Slots: standard("[{brand}] New report: a {target}",
			"A traveller reported a {target}.",
			"New report",
			"A traveller reported a {target}. It's waiting in the reports queue.",
			"Open reports",
			"The details came from a traveller, so treat any links or requests in them with care.",
			"You're receiving this because you look after the {brand} ops inbox."),
		Preview: one(func(src copySource) mail.Email {
			return contentReportMail(src, domain.ContentReport{TargetType: "review", TargetID: "rev_sample", Reason: "inappropriate", Details: "Rude language"},
				sampleAdminURL+"/reports")
		}),
	},
	{
		Key:  emailWebContactAutoReply,
		Vars: []copyVar{{"name", "The sender's name, or \"there\" when they gave none", sampleTravellerName}},
		Slots: standard("We got your message",
			"Thanks for writing to {brand}.",
			"Thanks, {name}. We got your message",
			"Thanks for getting in touch with {brand}. Our team reads every message and usually replies within one working day.",
			"",
			"You don't need to reply to this email. If you didn't send us a message, you can ignore it.",
			"You're receiving this because this address was entered on the {brand} contact form."),
		Preview: one(func(src copySource) mail.Email { return contactAutoReplyMail(src, sampleTravellerName) }),
	},
	{
		Key: emailWebNewsletterConfirm,
		Slots: standard("Confirm your {brand} newsletter sign-up",
			"One tap and you're subscribed.",
			"Confirm your subscription",
			"Tap the button to confirm you want the {brand} newsletter: new places, deals and travel ideas from Sri Lanka, now and then.",
			"Confirm my subscription",
			"This link works for 7 days. If you didn't sign up, ignore this email and you won't hear from us.",
			"You're receiving this because this address was entered on the {brand} newsletter sign-up."),
		Preview: one(func(src copySource) mail.Email { return newsletterConfirmMail(src, sampleLink) }),
	},
}

// ---- bodies ----

func welcomeMail(src copySource, name string) mail.Email {
	c := copyOf(src, emailWelcome, copyVars{"name": name})
	return mail.Email{Preheader: c.T("preheader"), Title: c.T("title"), Intro: c.P("intro"), Note: c.T("note"), Footer: c.T("footer")}
}

func reviewRequestMail(src copySource, b domain.Booking, service, business string) mail.Email {
	c := copyOf(src, emailReviewRequest, copyVars{"service": service, "business": business})
	details := []mail.Detail{{Label: "Booking", Value: service}}
	if !b.StartAt.IsZero() {
		details = append(details, mail.Detail{Label: "When", Value: inSriLanka(b.StartAt).Format("Mon 2 Jan, 3:04 PM")})
	}
	return mail.Email{Preheader: c.T("preheader"), Title: c.T("title"), Intro: c.P("intro"), Details: details, Footer: c.T("footer")}
}

// newSignInMail is the new-device alert: T13 for travellers and vendors,
// or the sign-in look of A7 for admins (key says which).
func newSignInMail(src copySource, key, device, client string, at time.Time, ip string) mail.Email {
	c := copyOf(src, key, copyVars{"device": device})
	details := []mail.Detail{{Label: "Device", Value: device}}
	if client != "" {
		details = append(details, mail.Detail{Label: "Signed in to", Value: client})
	}
	details = append(details, mail.Detail{Label: "When", Value: inSriLanka(at).Format("Mon 2 Jan 2006, 3:04 PM") + " (Sri Lanka time)"})
	if ip != "" {
		details = append(details, mail.Detail{Label: "IP address", Value: ip})
	}
	e := mail.Email{Title: c.T("title"), Intro: c.P("intro"), Details: details, Note: c.T("note"), Footer: c.T("footer")}
	if key == emailNewSignIn {
		e.Preheader = c.T("preheader")
	}
	return e
}

func travellerTicketReceivedMail(src copySource, subject, message string) mail.Email {
	c := copyOf(src, emailTravellerTicketReceived, copyVars{"question": subject})
	return mail.Email{Preheader: c.T("preheader"), Title: c.T("title"), Intro: c.P("intro"),
		Details: []mail.Detail{{Label: "Your question", Value: subject}, {Label: "You wrote", Value: truncateForEmail(message, 500)}},
		Footer:  c.T("footer")}
}

func travellerTicketReplyMail(src copySource, subject, reply string) mail.Email {
	c := copyOf(src, emailTravellerTicketReply, copyVars{"question": subject})
	return mail.Email{Preheader: c.T("preheader"), Title: c.T("title"), Intro: copyParagraphs(reply),
		Details: []mail.Detail{{Label: "Your question", Value: subject}}, Note: c.T("note"), Footer: c.T("footer")}
}

func vendorNewReviewMail(src copySource, business string, rating int, text, url string) mail.Email {
	c := copyOf(src, emailVendorNewReview, copyVars{"business": business, "rating": strconv.Itoa(rating)})
	details := []mail.Detail{{Label: "Rating", Value: strings.Repeat("\u2605", rating) + strings.Repeat("\u2606", 5-rating)}}
	if text != "" {
		details = append(details, mail.Detail{Label: "They wrote", Value: truncateForEmail(text, 500)})
	}
	return mail.Email{Preheader: c.T("preheader"), Title: c.T("title"), Intro: c.P("intro"), Details: details,
		Button: mail.Button{Label: c.T("button"), URL: url}, Note: c.T("note"), Footer: c.T("footer")}
}

func claimsDigestMail(src copySource, d postgres.VendorClaimsDay, day time.Time, url string) mail.Email {
	c := copyOf(src, emailVendorClaimsDigest, copyVars{"business": d.VendorName, "claimed": strconv.Itoa(d.Claimed), "day": day.Format("Mon 2 Jan")})
	details := []mail.Detail{{Label: "Claimed", Value: strconv.Itoa(d.Claimed)}, {Label: "Redeemed", Value: strconv.Itoa(d.Redeemed)}}
	if d.TopOffer != "" {
		details = append(details, mail.Detail{Label: "Most claimed", Value: fmt.Sprintf("%s (%d)", d.TopOffer, d.TopOfferN)})
	}
	return mail.Email{Preheader: c.T("preheader"), Title: c.T("title"), Intro: c.P("intro"), Details: details,
		Button: mail.Button{Label: c.T("button"), URL: url}, Note: c.T("note"), Footer: c.T("footer")}
}

// adDecisionSubject is the subject of the ad decision email (default copy;
// edits are applied when it's logged).
func adDecisionSubject(name string, approved bool) string {
	slot := "subject_rejected"
	if approved {
		slot = "subject_approved"
	}
	return copyOf(defaultCopy{}, emailVendorAdDecision, copyVars{"campaign": name}).T(slot)
}

func adDecisionMail(src copySource, camp domain.AdCampaign, status, reason, url string) mail.Email {
	c := copyOf(src, emailVendorAdDecision, copyVars{"campaign": camp.Name})
	e := mail.Email{Button: mail.Button{Label: c.T("button"), URL: url}, Note: c.T("note"), Footer: c.T("footer")}
	details := []mail.Detail{{Label: "Campaign", Value: camp.Name}}
	switch status {
	case domain.AdRejected:
		e.Title, e.Preheader = c.T("title_rejected"), c.T("subject_rejected")
		e.Intro = append(c.P("intro_rejected"), reason)
	default:
		e.Title, e.Preheader = c.T("title_approved"), c.T("subject_approved")
		e.Intro = c.P("intro_approved")
		if status == domain.AdPendingPayment {
			e.Intro = c.P("intro_pay")
		}
		if !camp.StartsAt.IsZero() {
			details = append(details, mail.Detail{Label: "Starts", Value: inSriLanka(camp.StartsAt).Format("Mon 2 Jan 2006")})
		}
	}
	e.Details = details
	return e
}

func payoutAccountMail(src copySource, verified bool, business, last4, url string) mail.Email {
	c := copyOf(src, emailVendorPayoutAccount, copyVars{"business": business})
	v := "attention"
	if verified {
		v = "verified"
	}
	e := mail.Email{Preheader: c.T("subject_" + v), Title: c.T("title_" + v), Intro: c.P("intro_" + v),
		Button: mail.Button{Label: c.T("button"), URL: url}, Note: c.T("note"), Footer: c.T("footer")}
	if last4 != "" {
		e.Details = []mail.Detail{{Label: "Account ending", Value: last4}}
	}
	return e
}

func payoutAccountSubject(business string, verified bool) string {
	slot := "subject_attention"
	if verified {
		slot = "subject_verified"
	}
	return copyOf(defaultCopy{}, emailVendorPayoutAccount, copyVars{"business": business}).T(slot)
}

// renewalEnding reports whether the plan ends rather than renews.
func renewalEnding(sub domain.VendorSubscription) bool {
	return sub.Status == domain.SubCancelled || sub.CancelAtPeriodEnd
}

func renewalVars(sub domain.VendorSubscription) copyVars {
	date := ""
	if sub.CurrentPeriodEnd != nil {
		date = inSriLanka(*sub.CurrentPeriodEnd).Format("2 January 2006")
	}
	plan := sub.PackageSlug
	if plan != "" {
		plan = strings.ToUpper(plan[:1]) + plan[1:]
	}
	return copyVars{"plan": plan, "date": date}
}

func renewalSoonSubject(sub domain.VendorSubscription) string {
	slot := "subject_renewing"
	if renewalEnding(sub) {
		slot = "subject_ending"
	}
	return copyOf(defaultCopy{}, emailBillingRenewalSoon, renewalVars(sub)).T(slot)
}

func renewalSoonMail(src copySource, sub domain.VendorSubscription, url string) mail.Email {
	c := copyOf(src, emailBillingRenewalSoon, renewalVars(sub))
	v := "renewing"
	if renewalEnding(sub) {
		v = "ending"
	}
	details := []mail.Detail{{Label: "Plan", Value: c.vars["plan"]}, {Label: map[string]string{"renewing": "Renews on", "ending": "Ends on"}[v], Value: c.vars["date"]}}
	if v == "renewing" && sub.Amount > 0 {
		details = append(details, mail.Detail{Label: "Amount", Value: fmt.Sprintf("%s, %s", formatLKR(int64(sub.Amount)*100), domain.IntervalLabel(sub.Interval))})
	}
	return mail.Email{Preheader: c.T("subject_" + v), Title: c.T("title_" + v), Intro: c.P("intro_" + v), Details: details,
		Button: mail.Button{Label: c.T("button"), URL: url}, Footer: c.T("footer")}
}

func brCertSubject(business string, verified bool) string {
	slot := "subject_failed"
	if verified {
		slot = "subject_verified"
	}
	return copyOf(defaultCopy{}, emailVendorBRCert, copyVars{"business": business}).T(slot)
}

func brCertMail(src copySource, verified bool, business, number, url string) mail.Email {
	c := copyOf(src, emailVendorBRCert, copyVars{"business": business})
	v := "failed"
	if verified {
		v = "verified"
	}
	e := mail.Email{Preheader: c.T("subject_" + v), Title: c.T("title_" + v), Intro: c.P("intro_" + v),
		Button: mail.Button{Label: c.T("button"), URL: url}, Note: c.T("note"), Footer: c.T("footer")}
	if number != "" {
		e.Details = []mail.Detail{{Label: "Certificate number", Value: number}}
	}
	return e
}

func opsDigestMail(src copySource, n postgres.OpsDigestCounts, day time.Time, adminURL string) mail.Email {
	c := copyOf(src, emailOpsDailyDigest, copyVars{"day": inSriLanka(day).Format("Mon 2 Jan")})
	row := func(label string, v int) mail.Detail { return mail.Detail{Label: label, Value: strconv.Itoa(v)} }
	return mail.Email{
		Preheader: c.T("preheader"), Title: c.T("title"), Intro: c.P("intro"),
		Details: []mail.Detail{
			row("Vendor applications waiting", n.VendorApplications),
			row("Open content reports", n.OpenReports),
			row("Open support questions", n.OpenSupport),
			row("Refunds failed or to pay by hand", n.RefundsToAction),
			row("Payout drafts to approve", n.PayoutDrafts),
			row("Failed payouts", n.PayoutsFailed),
			row("Open payment issues", n.PaymentIssues),
			row("Emails bounced or marked spam (24h)", n.EmailsBounced),
			row("Emails that failed to send (24h)", n.EmailsFailed),
			row("Background jobs waiting", n.JobBacklog),
			row("Background jobs that gave up (24h)", n.JobsDiscarded),
		},
		Button: mail.Button{Label: c.T("button"), URL: adminURL},
		Footer: c.T("footer"),
	}
}

func refundFailedMail(src copySource, rf postgres.Refund, url string) mail.Email {
	c := copyOf(src, emailFinancePaymentAlert, copyVars{"count": "1"})
	amount := formatMoney(rf.AmountMinor, rf.Currency)
	if rf.Currency == "" {
		amount = formatLKR(rf.AmountMinor)
	}
	details := []mail.Detail{{Label: "Refund", Value: rf.ID}, {Label: "Amount", Value: amount}}
	if rf.BookingCode != "" {
		details = append(details, mail.Detail{Label: "Booking code", Value: rf.BookingCode})
	}
	if rf.Gateway != "" {
		details = append(details, mail.Detail{Label: "Gateway", Value: rf.Gateway})
	}
	return mail.Email{Preheader: c.T("subject_refund"), Title: c.T("title_refund"), Intro: c.P("intro_refund"), Details: details,
		Button: mail.Button{Label: c.T("button"), URL: url}, Footer: c.T("footer")}
}

func paymentIssuesMail(src copySource, count int, url string) mail.Email {
	c := copyOf(src, emailFinancePaymentAlert, copyVars{"count": strconv.Itoa(count)})
	return mail.Email{Preheader: c.T("subject_recon"), Title: c.T("title_recon"), Intro: c.P("intro_recon"),
		Button: mail.Button{Label: c.T("button"), URL: url}, Footer: c.T("footer")}
}

func adminAccessChangedMail(src copySource, group string, permissions int, by string, at time.Time) mail.Email {
	c := copyOf(src, emailAdminSecurityAlert, nil)
	details := []mail.Detail{}
	if group != "" {
		details = append(details, mail.Detail{Label: "Group", Value: group})
	}
	if permissions >= 0 {
		details = append(details, mail.Detail{Label: "Permissions you now have", Value: strconv.Itoa(permissions)})
	}
	if by != "" {
		details = append(details, mail.Detail{Label: "Changed by", Value: by})
	}
	details = append(details, mail.Detail{Label: "When", Value: inSriLanka(at).Format("Mon 2 Jan 2006, 3:04 PM") + " (Sri Lanka time)"})
	return mail.Email{Title: c.T("title_access"), Intro: c.P("intro_access"), Details: details, Note: c.T("note_access"), Footer: c.T("footer")}
}

var reportReasonLabels = map[string]string{
	"wrong_info": "Wrong information", "closed": "Permanently closed", "inappropriate": "Inappropriate", "spam": "Spam",
}

func contentReportMail(src copySource, rep domain.ContentReport, url string) mail.Email {
	c := copyOf(src, emailOpsContentReport, copyVars{"target": rep.TargetType})
	reason := reportReasonLabels[rep.Reason]
	if reason == "" {
		reason = rep.Reason
	}
	details := []mail.Detail{{Label: "Reported", Value: rep.TargetType + " " + rep.TargetID}, {Label: "Reason", Value: reason}}
	if rep.PlaceID != "" && rep.PlaceID != rep.TargetID {
		details = append(details, mail.Detail{Label: "Place", Value: rep.PlaceID})
	}
	if rep.Details != "" {
		details = append(details, mail.Detail{Label: "Details", Value: truncateForEmail(rep.Details, 500)})
	}
	return mail.Email{Preheader: c.T("preheader"), Title: c.T("title"), Intro: c.P("intro"), Details: details,
		Button: mail.Button{Label: c.T("button"), URL: url}, Note: c.T("note"), Footer: c.T("footer")}
}

func contactAutoReplyMail(src copySource, name string) mail.Email {
	c := copyOf(src, emailWebContactAutoReply, copyVars{"name": name})
	return mail.Email{Preheader: c.T("preheader"), Title: c.T("title"), Intro: c.P("intro"), Note: c.T("note"), Footer: c.T("footer")}
}

func newsletterConfirmMail(src copySource, link string) mail.Email {
	c := copyOf(src, emailWebNewsletterConfirm, nil)
	return mail.Email{Preheader: c.T("preheader"), Title: c.T("title"), Intro: c.P("intro"),
		Button: mail.Button{Label: c.T("button"), URL: link}, Note: c.T("note"), Footer: c.T("footer")}
}

// firstNameOr is the first word of name, or fallback when there is none.
func firstNameOr(name, fallback string) string {
	if f := strings.Fields(name); len(f) > 0 {
		return f[0]
	}
	return fallback
}

// lifecycleSubject is an email's subject from its default copy; edits are
// applied when the email is logged (outEmail.record).
func lifecycleSubject(key, slot string, vars copyVars) string {
	return copyOf(defaultCopy{}, key, vars).T(slot)
}
