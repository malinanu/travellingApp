package httpapi

// Retention emails (email plan E16):
//
//   - T15 "We miss you" (traveller.we_miss_you, marketing): a traveller who
//     hasn't used the app for the set number of days gets one email per
//     quiet spell. Marketing needs an opt-in, so it only goes to travellers
//     with the app's Personalised offers switch on (their marketing
//     consent) who haven't turned off News and offers emails.
//   - V25 growth tips (vendor.growth_tips, marketing): an admin writes
//     tips and the worker sends them to every approved business whose owner
//     has Growth tips switched on (growth_tips_broadcast.go).
//   - V24 monthly statement (vendor.monthly_statement, notification): on
//     the set day each month, each business with activity gets last
//     month's bookings, commission and payouts, with a PDF
//     (vendor_statement.go).
//
// All three can be switched off and timed on the admin Email automations
// page; nothing here is hard-coded beyond the defaults.
//
// The emails, their timings and templates are added to the shared
// registries from this file (see the var block below) instead of editing
// the shared lists, because other email work changes those files in
// parallel.

import (
	"context"
	"log"
	"strings"
	"time"

	"github.com/spotto/server/internal/brand"
	"github.com/spotto/server/internal/mail"
	"github.com/spotto/server/internal/store/postgres"
)

// Catalogue keys.
const (
	emailTravellerWinback       = "traveller.we_miss_you"
	emailVendorGrowthTips       = "vendor.growth_tips"
	emailVendorMonthlyStatement = "vendor.monthly_statement"
)

// Timing names of these emails (the others are in email_automation.go).
const (
	timingInactiveDays = "inactive_days"
	timingDailyLimit   = "daily_limit"
	timingSendDay      = "send_day"
	timingLinkDays     = "link_days"

	timingDays       = "days"         // a number of days
	timingCount      = "count"        // a number of emails
	timingDayOfMonth = "day_of_month" // 1-28
)

var retentionEmailKinds = []emailKind{
	{emailTravellerWinback, postgres.EmailMarketing, "traveller", "We miss you: travellers who opted in to offers and haven't opened the app for a while"},
	{emailVendorGrowthTips, postgres.EmailMarketing, "vendor", "Growth tips written on the admin panel, to owners who turned Growth tips on"},
	{emailVendorMonthlyStatement, postgres.EmailNotification, "vendor", "Monthly statement: last month's bookings, commission and payouts, with a PDF"},
}

var retentionTimingDefs = map[string][]emailTimingDef{
	emailTravellerWinback: {
		{Name: timingInactiveDays, Label: "Days without opening the app", Unit: timingDays,
			Help:    "A traveller who hasn't used the app for this many days gets one email. They get another only after they come back and go quiet again.",
			Default: 30, Min: 7, Max: 365},
		{Name: timingSendHour, Label: "Send from", Unit: timingHour,
			Help:    "Colombo time. Emails start going out at this hour.",
			Default: 10, Min: 0, Max: 23},
		{Name: timingDailyLimit, Label: "Most emails a day", Unit: timingCount,
			Help:    "Caps how many go out in one day, so a backlog of quiet accounts goes out over several days.",
			Default: 500, Min: 1, Max: 20000},
	},
	emailVendorMonthlyStatement: {
		{Name: timingSendDay, Label: "Day of the month", Unit: timingDayOfMonth,
			Help:    "Statements for the month before go out on this day.",
			Default: 1, Min: 1, Max: 28},
		{Name: timingSendHour, Label: "Send from", Unit: timingHour,
			Help:    "Colombo time. Statements start going out at this hour.",
			Default: 9, Min: 0, Max: 23},
		{Name: timingLinkDays, Label: "Days the PDF link works", Unit: timingDays,
			Help:    "The download link in the email stops working after this many days; the portal can always make a new one.",
			Default: 90, Min: 7, Max: 365},
	},
}

// Registering into the shared lists happens during package variable
// initialisation: this expression depends on the lists, so Go runs it
// after they are built and before any init function (the template map is
// built in an init function in email_templates.go).
var _ = registerRetentionEmails()

func registerRetentionEmails() bool {
	for _, k := range retentionEmailKinds {
		if _, ok := emailCatalogByKey[k.Key]; ok {
			continue
		}
		emailCatalog = append(emailCatalog, k)
		emailCatalogByKey[k.Key] = k
	}
	for k, defs := range retentionTimingDefs {
		emailTimingDefs[k] = defs
	}
	// The statement is about money paid out, so the portal's Payout emails
	// switch turns it off. Growth tips (vendor marketing) already map to
	// the Growth tips switch.
	emailKindTopic[emailVendorMonthlyStatement] = topicPayouts
	emailTemplates = append(emailTemplates, winbackTemplate(), statementTemplate())
	return true
}

// ---- T15 "We miss you" ----

func winbackTemplate() *emailTemplateDef {
	return &emailTemplateDef{
		Key:  emailTravellerWinback,
		Vars: []copyVar{{"name", "The traveller's first name, or \"there\"", "Amaya"}},
		Slots: standard("We miss you on {brand}",
			"New spots, offers and events have been added since your last visit.",
			"We miss you, {name}",
			"It's been a while since you opened {brand}. New spots, offers and events have been added since your last visit, so there's plenty to find near you.\n\nOpen the app to see what's on around you right now.",
			"See what's new", "",
			"You're receiving this because you turned on personalised offers in {brand}. You can stop these emails with the links below."),
		Preview: one(func(src copySource) mail.Email { return winbackMail(src, "Amaya", winbackLink()) }),
	}
}

// winbackLink opens the website, which hands over to the app.
func winbackLink() string { return "https://" + brand.Domain + "/" }

// firstNameOr is the first word of name, or fallback when it's empty.
func firstNameOr(name, fallback string) string {
	if f := strings.Fields(name); len(f) > 0 {
		return f[0]
	}
	return fallback
}

func winbackMail(src copySource, name, link string) mail.Email {
	c := copyOf(src, emailTravellerWinback, copyVars{"name": firstNameOr(name, "there")})
	return mail.Email{
		Preheader: c.T("preheader"),
		Title:     c.T("title"),
		Intro:     c.P("intro"),
		Button:    mail.Button{Label: c.T("button"), URL: link},
		Footer:    c.T("footer"),
	}
}

// RunWinbackEmails sends the "We miss you" emails due at now: from the
// send hour on, up to the day's limit. Exported so tests can drive it.
func (s *Server) RunWinbackEmails(ctx context.Context, now time.Time) error {
	auto := s.emailAutomation(ctx)
	if !auto.enabled(emailTravellerWinback) {
		return nil
	}
	if inSriLanka(now).Hour() < auto.timing(emailTravellerWinback, timingSendHour) {
		return nil
	}
	sent, err := s.Store.WinbacksSentSince(ctx, colomboToday(now))
	if err != nil {
		return err
	}
	left := auto.timing(emailTravellerWinback, timingDailyLimit) - sent
	if left <= 0 {
		return nil
	}
	quietSince := now.AddDate(0, 0, -auto.timing(emailTravellerWinback, timingInactiveDays))
	cands, err := s.Store.WinbackCandidates(ctx, quietSince, left)
	if err != nil {
		return err
	}
	queued := 0
	for _, c := range cands {
		if ctx.Err() != nil {
			break
		}
		ok, err := s.Store.ClaimWinback(ctx, c.UserID, c.LastActiveAt)
		if err != nil {
			log.Printf("we miss you: claim user=%s: %v", c.UserID, err)
			continue
		}
		if !ok {
			continue
		}
		err = s.queueEmail(ctx, outEmail{Key: emailTravellerWinback, To: c.Email, ToUserID: c.UserID,
			Subject:        "We miss you on " + brand.Name,
			HTML:           renderEmail(winbackMail(liveEmailCopy, c.Name, winbackLink())),
			IdempotencyKey: emailTravellerWinback + ":" + c.UserID + ":" + c.LastActiveAt.UTC().Format(time.RFC3339)})
		if err != nil {
			if rerr := s.Store.ReleaseWinback(ctx, c.UserID); rerr != nil {
				log.Printf("we miss you: release user=%s: %v", c.UserID, rerr)
			}
			continue
		}
		queued++
	}
	if queued > 0 {
		log.Printf("we miss you: queued %d email(s)", queued)
	}
	return nil
}

// runRetentionEmails is the hourly scheduled pass for the "We miss you"
// emails and the monthly statements.
func (s *Server) runRetentionEmails(ctx context.Context) error {
	now := time.Now()
	err := s.RunWinbackEmails(ctx, now)
	s.RunVendorStatements(ctx, now)
	return err
}
