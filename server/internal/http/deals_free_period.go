package httpapi

// Deals 6/8: the free period for deals.
//
// Listing a business is always free. Deals are free until the vendor
// reaches the admin-set staff-scanned visits in one calendar month (default
// 30) or the admin-set months after its first deal (default 6), whichever
// comes first (domain/deals_free_period.go). After that, new deals need the
// vendor's tier subscription; the listing stays. A vendor without one:
//   - keeps its listing, profile, menu and reviews;
//   - can't publish or schedule a new deal, or put an ended or draft deal
//     back out (drafts can still be saved, ready for when it subscribes);
//   - keeps its running deals until their end date, but can't move that
//     date later; a running deal with no end date gets one
//     DealsSettings.OpenEndedDealDays after the free period ended (0 lets
//     it run on).
//
// The period ends on the scan that reaches the visits (validateCoupon calls
// checkFreePeriod) or in the hourly deals_free_period sweep (the months, a
// lowered limit). Ending it tells the vendor (email, portal notification
// and push) and the ops inbox once; a heads-up goes to the vendor once a
// month when its visits come close and once when the months nearly run out.

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/spotto/server/internal/bgjobs"
	"github.com/spotto/server/internal/domain"
	"github.com/spotto/server/internal/mail"
	"github.com/spotto/server/internal/observability"
	"github.com/spotto/server/internal/store/postgres"
)

const (
	dealsFreePeriodTask     = "deals_free_period"
	dealsFreePeriodInterval = time.Hour
)

// Email catalogue keys of the free period.
const (
	emailVendorDealsFreeEnding = "vendor.deals_free_ending"
	emailVendorDealsFreeEnded  = "vendor.deals_free_ended"
	emailOpsDealsFreeEnded     = "ops.deals_free_ended"
)

// dealsSettings returns the admin's deals settings, or the defaults when
// they can't be read.
func (s *Server) dealsSettings(ctx context.Context) domain.DealsSettings {
	cfg, err := s.Store.DealsSettings(ctx)
	if err != nil {
		log.Printf("deals settings: load failed, using the defaults: %v", err)
		return domain.DealsSettingsDefaults()
	}
	return cfg
}

// tierPricing is the vendor's tier name and monthly price.
func (s *Server) tierPricing(ctx context.Context, tier string) (string, int) {
	cfg := domain.DefaultPackagesConfig()
	if loaded, err := s.Store.GetVendorPackages(ctx); err == nil && len(loaded.Packages) > 0 {
		cfg = loaded
	}
	pkg, _ := cfg.Tier(tier)
	return pkg.Name, pkg.Price(domain.IntervalMonthly)
}

// VendorDealsAccess says whether the vendor may offer new deals now and
// how close it is to the end of its free period: the one place the rules
// are applied, for the offer editor, the scanner, the portal and admin.
func (s *Server) VendorDealsAccess(ctx context.Context, vendorID string) (domain.VendorDealsAccess, error) {
	return s.vendorDealsAccessAt(ctx, vendorID, time.Now())
}

func (s *Server) vendorDealsAccessAt(ctx context.Context, vendorID string, now time.Time) (domain.VendorDealsAccess, error) {
	v, err := s.Store.VendorByID(ctx, vendorID)
	if err != nil {
		return domain.VendorDealsAccess{}, err
	}
	rows, err := s.Store.DealsAccessRows(ctx, []string{vendorID}, domain.ColomboMonthStart(now), now)
	if err != nil {
		return domain.VendorDealsAccess{}, err
	}
	row := rows[vendorID]
	a := domain.EvalDealsAccess(row.State, s.dealsSettings(ctx), row.ScannedThisMonth, row.Subscribed, now)
	a.TierName, a.MonthlyPrice = s.tierPricing(ctx, v.Tier)
	return a, nil
}

// publishesDeal reports whether an offer in status st is out (or due out)
// to travellers.
func publishesDeal(st domain.OfferStatus) bool {
	return st == domain.OfferLive || st == domain.OfferScheduled || st == domain.OfferEnding
}

// dealsLockedMessage is what the offer editor shows a vendor whose free
// period is over and that has no subscription.
func dealsLockedMessage(a domain.VendorDealsAccess) string {
	plan := "your plan"
	if a.TierName != "" {
		plan = "your " + a.TierName + " plan"
	}
	if a.MonthlyPrice > 0 {
		plan += " (" + formatLKR(int64(a.MonthlyPrice)*100) + " a month)"
	}
	return "Your free period for deals has ended. Pay for " + plan + " in Plan & billing to put out new deals. " +
		"Your listing stays live, and deals already running keep going until they end."
}

// dealPublishAllowed refuses, with a 402, a save that would put out a new
// deal (or move a running deal's end later) when the vendor may not offer
// deals. existing is the offer being changed (nil for a new one); endsAt
// is the end the save asks for, when it can change it.
func (s *Server) dealPublishAllowed(w http.ResponseWriter, r *http.Request, v domain.Vendor, next domain.OfferStatus,
	existing *domain.Offer, endsAt *time.Time, changesEnd bool) bool {
	if !publishesDeal(next) {
		return true
	}
	a, err := s.VendorDealsAccess(r.Context(), v.ID)
	if err != nil {
		storeErr(w, err)
		return false
	}
	if a.CanOfferDeals {
		return true
	}
	running := existing != nil && publishesDeal(existing.Status)
	if !running {
		writeErr(w, http.StatusPaymentRequired, dealsLockedMessage(a))
		return false
	}
	if changesEnd && existing.EndsAt != nil && (endsAt == nil || endsAt.After(*existing.EndsAt)) {
		writeErr(w, http.StatusPaymentRequired, "Your free period for deals has ended, so a running deal can't run longer than it was set to. "+
			"Pay for your plan in Plan & billing to extend it.")
		return false
	}
	return true
}

// noteDealPublished starts the free period's months when the vendor's
// first deal goes out.
func (s *Server) noteDealPublished(ctx context.Context, vendorID string, st domain.OfferStatus) {
	if !publishesDeal(st) {
		return
	}
	if err := s.Store.MarkFirstDeal(ctx, vendorID, time.Now()); err != nil {
		log.Printf("free period first deal vendor=%s: %v", vendorID, err)
	}
}

// checkFreePeriod ends the vendor's free period if it is over at now,
// tells the vendor and admins once, gives running open-ended deals an end
// date when it has no subscription, and sends a heads-up when one is due.
// Safe to run any number of times.
func (s *Server) checkFreePeriod(ctx context.Context, vendorID string, now time.Time) {
	cfg := s.dealsSettings(ctx)
	a, err := s.vendorDealsAccessAt(ctx, vendorID, now)
	if err != nil {
		if !errors.Is(err, postgres.ErrNotFound) {
			log.Printf("free period vendor=%s: %v", vendorID, err)
		}
		return
	}
	if a.InFreePeriod {
		s.freePeriodHeadsUp(ctx, vendorID, a, cfg, now)
		return
	}
	if a.EndedAt == nil {
		return
	}
	if _, err := s.Store.EndFreePeriod(ctx, vendorID, *a.EndedAt, a.EndReason); err != nil {
		log.Printf("free period end vendor=%s: %v", vendorID, err)
		return
	}
	var openEndedUntil *time.Time
	if !a.Subscribed && cfg.OpenEndedDealDays > 0 {
		until := now.Add(time.Duration(cfg.OpenEndedDealDays) * 24 * time.Hour)
		n, err := s.Store.EndOpenEndedOffers(ctx, vendorID, until)
		if err != nil {
			log.Printf("free period open-ended deals vendor=%s: %v", vendorID, err)
		} else if n > 0 {
			openEndedUntil = &until
			s.resyncVendorPlaceByID(ctx, vendorID)
		}
	}
	if first, err := s.Store.MarkFreePeriodEndNotified(ctx, vendorID, now); err != nil {
		log.Printf("free period notified vendor=%s: %v", vendorID, err)
	} else if first {
		s.notifyFreePeriodEnded(ctx, vendorID, a, openEndedUntil)
	}
}

// freePeriodHeadsUp sends the vendor a heads-up that the free period is
// close to ending: once a month about visits, once about the months.
func (s *Server) freePeriodHeadsUp(ctx context.Context, vendorID string, a domain.VendorDealsAccess, cfg domain.DealsSettings, now time.Time) {
	kind := domain.FreePeriodHeadsUp(a, cfg, now)
	if kind == "" || a.Subscribed {
		return
	}
	month := now.In(domain.ColomboTZ).Format("2006-01")
	first, err := s.Store.MarkFreePeriodWarned(ctx, vendorID, kind, month, now)
	if err != nil {
		log.Printf("free period heads-up vendor=%s: %v", vendorID, err)
		return
	}
	if !first {
		return
	}
	v, err := s.Store.VendorByID(ctx, vendorID)
	if err != nil {
		log.Printf("free period heads-up: load vendor=%s: %v (heads-up not sent)", vendorID, err)
		return
	}
	vars := freeEndingVars(v.Name, a)
	title := "Free deals end soon"
	sub := fmt.Sprintf("%d of %d staff-scanned visits this month. Deals then need your plan.", a.ScannedThisMonth, a.VisitLimit)
	if kind == "days" {
		sub = "Your free period for deals ends on " + vars["date"] + ". Deals then need your plan."
	}
	s.vendorFreePeriodNotice(ctx, vendorID, "Clock", "sun", title, sub)
	key := emailVendorDealsFreeEnding + ":" + vendorID + ":" + kind
	if kind == "visits" {
		key += ":" + month
	}
	s.emailVendorOwner(ctx, vendorID, outEmail{Key: emailVendorDealsFreeEnding,
		Subject:        copyOf(defaultCopy{}, emailVendorDealsFreeEnding, vars).T("subject_" + kind),
		HTML:           renderEmail(freeEndingMail(liveEmailCopy, kind, vars, s.VendorAppURL+"/subscription")),
		IdempotencyKey: key})
}

// notifyFreePeriodEnded tells the vendor (email, portal notification and
// push) and the ops inbox that the free period ended.
func (s *Server) notifyFreePeriodEnded(ctx context.Context, vendorID string, a domain.VendorDealsAccess, openEndedUntil *time.Time) {
	v, err := s.Store.VendorByID(ctx, vendorID)
	if err != nil {
		log.Printf("free period ended vendor=%s: %v", vendorID, err)
		return
	}
	look := freeEndedLook(a)
	vars := freeEndedVars(v.Name, a)
	sub := "Your listing stays free. New deals now need your plan."
	if a.Subscribed {
		sub = "Your plan covers your deals, so nothing changes."
	}
	s.vendorFreePeriodNotice(ctx, vendorID, "Tag", "coral", "Free period for deals ended", sub)
	s.emailVendorOwner(ctx, vendorID, outEmail{Key: emailVendorDealsFreeEnded,
		Subject:        copyOf(defaultCopy{}, emailVendorDealsFreeEnded, vars).T("subject"),
		HTML:           renderEmail(freeEndedMail(liveEmailCopy, look, vars, openEndedUntil, s.VendorAppURL+"/subscription")),
		IdempotencyKey: emailVendorDealsFreeEnded + ":" + vendorID})
	body := renderEmail(opsFreeEndedMail(liveEmailCopy, v.Name, a, s.AdminAppURL+"/vendors"))
	subject := copyOf(defaultCopy{}, emailOpsDealsFreeEnded, copyVars{"business": v.Name}).T("subject")
	for _, to := range s.opsInboxRecipients() {
		if err := s.queueEmail(ctx, outEmail{Key: emailOpsDealsFreeEnded, To: to, Subject: subject, HTML: body,
			IdempotencyKey: emailOpsDealsFreeEnded + ":" + vendorID + ":" + to}); err != nil {
			log.Printf("free period ended: queue ops email vendor=%s to=%s: %v", vendorID, observability.MaskEmail(to), err)
		}
	}
}

// vendorFreePeriodNotice puts a notification in the vendor portal and
// pushes it to the team members who get offer pushes.
func (s *Server) vendorFreePeriodNotice(ctx context.Context, vendorID, icon, tone, title, sub string) {
	n := newVendorNotification(icon, tone, title, sub)
	if err := s.Store.UpsertVendorNotification(ctx, vendorID, n); err != nil {
		log.Printf("free period notification vendor=%s: %v", vendorID, err)
		return
	}
	s.dispatchVendorPush(ctx, vendorID, bgjobs.PushPrefRedemptions, title, sub, map[string]string{"type": "deals_free_period"})
}

// runDealsFreePeriod is the hourly sweep: it ends free periods whose months
// ran out (or whose visits passed a lowered limit), announces ends not yet
// announced, caps open-ended deals of vendors without a plan and sends
// heads-ups.
func (s *Server) runDealsFreePeriod(ctx context.Context) error {
	return s.RunDealsFreePeriod(ctx, time.Now())
}

// RunDealsFreePeriod runs one sweep at now. Exported for tests.
func (s *Server) RunDealsFreePeriod(ctx context.Context, now time.Time) error {
	ids, err := s.Store.FreePeriodSweepIDs(ctx)
	if err != nil {
		return err
	}
	for _, id := range ids {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		s.checkFreePeriod(ctx, id, now)
	}
	return nil
}

// ---- HTTP ----

// handleVendorDealsAccess: GET /vendor/deals-access, the vendor's own free
// period and whether it can put out new deals.
func (s *Server) handleVendorDealsAccess(w http.ResponseWriter, r *http.Request) {
	v, ok := s.requireVendor(w, r)
	if !ok {
		return
	}
	a, err := s.VendorDealsAccess(r.Context(), v.ID)
	if err != nil {
		storeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, a)
}

// handleAdminVendorDealsAccess: GET /admin/vendors/{id}/deals-access.
func (s *Server) handleAdminVendorDealsAccess(w http.ResponseWriter, r *http.Request) {
	a, err := s.VendorDealsAccess(r.Context(), chi.URLParam(r, "id"))
	if err != nil {
		storeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, a)
}

// fillDealsAccess sets DealsAccess on every vendor, for the admin list.
func (s *Server) fillDealsAccess(ctx context.Context, vendors []domain.Vendor) error {
	now := time.Now()
	rows, err := s.Store.DealsAccessRows(ctx, nil, domain.ColomboMonthStart(now), now)
	if err != nil {
		return err
	}
	cfg := s.dealsSettings(ctx)
	pkgs := domain.DefaultPackagesConfig()
	if loaded, err := s.Store.GetVendorPackages(ctx); err == nil && len(loaded.Packages) > 0 {
		pkgs = loaded
	}
	for i := range vendors {
		row := rows[vendors[i].ID]
		a := domain.EvalDealsAccess(row.State, cfg, row.ScannedThisMonth, row.Subscribed, now)
		pkg, _ := pkgs.Tier(vendors[i].Tier)
		a.TierName, a.MonthlyPrice = pkg.Name, pkg.Price(domain.IntervalMonthly)
		vendors[i].DealsAccess = &a
	}
	return nil
}

type adminDealsSettings struct {
	Config   domain.DealsSettings `json:"config"`
	Defaults domain.DealsSettings `json:"defaults"`
}

func (s *Server) registerDealsSettingsRoutes(r chi.Router) {
	r.With(s.RequireAdminPermission("packages.view")).Get("/admin/settings/deals", s.handleAdminDealsSettings)
	r.With(s.RequireAdminPermission("packages.manage")).Put("/admin/settings/deals", s.handleAdminPutDealsSettings)
}

// handleAdminDealsSettings: GET /admin/settings/deals.
func (s *Server) handleAdminDealsSettings(w http.ResponseWriter, r *http.Request) {
	cfg, err := s.Store.DealsSettings(r.Context())
	if err != nil {
		storeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, adminDealsSettings{Config: cfg, Defaults: domain.DealsSettingsDefaults()})
}

// handleAdminPutDealsSettings: PUT /admin/settings/deals. Keys left out of
// the body keep their defaults.
func (s *Server) handleAdminPutDealsSettings(w http.ResponseWriter, r *http.Request) {
	cfg := domain.DealsSettingsDefaults()
	if !readJSON(w, r, &cfg) {
		return
	}
	if err := cfg.Validate(); err != nil {
		writeErr(w, http.StatusBadRequest, sentence(err.Error()))
		return
	}
	before, err := s.Store.DealsSettings(r.Context())
	if err != nil {
		storeErr(w, err)
		return
	}
	if err := s.Store.SetDealsSettings(r.Context(), cfg); err != nil {
		storeErr(w, err)
		return
	}
	s.logAdminAction(r.Context(), "settings.deals", "settings", domain.DealsSettingsKey, map[string]any{"from": before, "to": cfg})
	s.handleAdminDealsSettings(w, r)
}

// publicFreePeriod is what the website's pricing page says about the free
// period.
type publicFreePeriod struct {
	VisitsPerMonth int `json:"visitsPerMonth"`
	Months         int `json:"months"`
}

// ---- emails ----

func freeEndingVars(business string, a domain.VendorDealsAccess) copyVars {
	date := ""
	if a.FreeEndsAt != nil {
		date = inSriLanka(*a.FreeEndsAt).Format("2 January 2006")
	}
	return copyVars{"business": business, "visits": fmt.Sprint(a.ScannedThisMonth), "limit": fmt.Sprint(a.VisitLimit),
		"date": date, "price": planPriceLabel(a)}
}

func planPriceLabel(a domain.VendorDealsAccess) string {
	if a.MonthlyPrice <= 0 {
		return "your plan's price"
	}
	return formatLKR(int64(a.MonthlyPrice)*100) + " a month"
}

// freeEndingMail is the heads-up; kind is "visits" or "days".
func freeEndingMail(src copySource, kind string, vars copyVars, url string) mail.Email {
	c := copyOf(src, emailVendorDealsFreeEnding, vars)
	return mail.Email{Preheader: c.T("subject_" + kind), Title: c.T("title_" + kind), Intro: c.P("intro_" + kind),
		Button: mail.Button{Label: c.T("button"), URL: url}, Note: c.T("note"), Footer: c.T("footer")}
}

// freeEndedLook picks the ended email's main text: "subscribed" when a
// plan covers deals, else why it ended.
func freeEndedLook(a domain.VendorDealsAccess) string {
	switch {
	case a.Subscribed:
		return "subscribed"
	case a.EndReason == domain.FreePeriodEndVisits:
		return "visits"
	}
	return "months"
}

func freeEndedVars(business string, a domain.VendorDealsAccess) copyVars {
	plan := a.TierName
	if plan == "" {
		plan = "your"
	}
	return copyVars{"business": business, "limit": fmt.Sprint(a.VisitLimit), "months": fmt.Sprint(a.FreeMonths),
		"plan": plan, "price": planPriceLabel(a)}
}

func freeEndedMail(src copySource, look string, vars copyVars, openEndedUntil *time.Time, url string) mail.Email {
	c := copyOf(src, emailVendorDealsFreeEnded, vars)
	e := mail.Email{Preheader: c.T("subject"), Title: c.T("title"), Intro: c.P("intro_" + look),
		Button: mail.Button{Label: c.T("button"), URL: url}, Footer: c.T("footer")}
	if look != "subscribed" {
		e.Note = c.T("note")
		if openEndedUntil != nil {
			e.Details = []mail.Detail{{Label: "Deals with no end date end on", Value: inSriLanka(*openEndedUntil).Format("2 January 2006")}}
		}
	}
	return e
}

func opsFreeEndedMail(src copySource, business string, a domain.VendorDealsAccess, url string) mail.Email {
	c := copyOf(src, emailOpsDealsFreeEnded, copyVars{"business": business})
	reason := fmt.Sprintf("%d staff-scanned visits in a month", a.VisitLimit)
	if a.EndReason == domain.FreePeriodEndMonths {
		reason = fmt.Sprintf("%d months since the first deal", a.FreeMonths)
	}
	paid := "No"
	if a.Subscribed {
		paid = "Yes"
	}
	details := []mail.Detail{{Label: "Business", Value: business}, {Label: "Ended by", Value: reason}, {Label: "Paid plan", Value: paid}}
	if a.TierName != "" {
		details = append(details, mail.Detail{Label: "Tier", Value: a.TierName + ", " + planPriceLabel(a)})
	}
	return mail.Email{Preheader: c.T("preheader"), Title: c.T("title"), Intro: c.P("intro"), Details: details,
		Button: mail.Button{Label: c.T("button"), URL: url}, Footer: c.T("footer")}
}

var dealsFreePeriodEmailCatalog = []emailKind{
	{emailVendorDealsFreeEnding, postgres.EmailTransactional, "vendor", "Free period for deals ends soon: visits this month close to the limit, or the months nearly over"},
	{emailVendorDealsFreeEnded, postgres.EmailTransactional, "vendor", "Free period for deals ended; new deals need the tier's plan"},
	{emailOpsDealsFreeEnded, postgres.EmailTransactional, "admin", "A vendor's free period for deals ended"},
}

func sampleDealsAccess() domain.VendorDealsAccess {
	end := sampleTime
	return domain.VendorDealsAccess{ScannedThisMonth: 26, VisitLimit: 30, FreeMonths: 6, FreeEndsAt: &end,
		TierName: "Small cafe", MonthlyPrice: 3000, EndReason: domain.FreePeriodEndVisits}
}

var dealsFreePeriodEmailTemplates = []*emailTemplateDef{
	{
		Key: emailVendorDealsFreeEnding,
		Vars: []copyVar{varBusiness,
			{"visits", "Staff-scanned visits so far this month", "26"},
			{"limit", "Visits a month that end the free period", "30"},
			{"date", "When the free months run out", "15 January 2027"},
			{"price", "The tier's monthly price", "LKR 3,000 a month"}},
		Slots: []copySlot{
			variant("subject_visits", "Subject line when visits are close", "{business} is close to the end of free deals on {brand}", false),
			variant("title_visits", "Heading when visits are close", "Free deals end soon", false),
			variant("intro_visits", "Main text when visits are close", "Staff have scanned {visits} of {limit} visits at {business} this month. When you reach {limit} in a month, your free period for deals ends.\n\nAfter that, new deals need your plan ({price}). Your listing stays free.", true),
			variant("subject_days", "Subject line when the months are nearly over", "Free deals for {business} end on {date}", false),
			variant("title_days", "Heading when the months are nearly over", "Free deals end soon", false),
			variant("intro_days", "Main text when the months are nearly over", "Your free period for deals on {brand} ends on {date}.\n\nAfter that, new deals need your plan ({price}). Your listing stays free.", true),
			slotOf("button", "Open Plan & billing"),
			slotOf("note", "Deals already running keep going until they end."),
			slotOf("footer", "You're receiving this because you own a business on {brand}."),
		},
		Preview: func(src copySource) []templatePreview {
			vars := freeEndingVars(sampleBusiness, sampleDealsAccess())
			return []templatePreview{
				{"Visits close", "subject_visits", freeEndingMail(src, "visits", vars, samplePortalURL+"/subscription")},
				{"Months nearly over", "subject_days", freeEndingMail(src, "days", vars, samplePortalURL+"/subscription")},
			}
		},
	},
	{
		Key: emailVendorDealsFreeEnded,
		Vars: []copyVar{varBusiness,
			{"limit", "Visits a month that end the free period", "30"},
			{"months", "Months the free period lasts", "6"},
			{"plan", "The tier's name", "Small cafe"},
			{"price", "The tier's monthly price", "LKR 3,000 a month"}},
		Slots: []copySlot{
			slotOf("subject", "The free period for deals at {business} has ended"),
			slotOf("title", "Your free period for deals has ended"),
			variant("intro_visits", "Main text when it ended on visits", "Staff scanned {limit} visits at {business} in one month, so your free period for deals has ended.\n\nTo put out new deals, pay for your {plan} plan ({price}) in Plan & billing. Your listing stays free and live.", true),
			variant("intro_months", "Main text when it ended on months", "It's been {months} months since your first deal, so your free period for deals at {business} has ended.\n\nTo put out new deals, pay for your {plan} plan ({price}) in Plan & billing. Your listing stays free and live.", true),
			variant("intro_subscribed", "Main text when a plan already covers deals", "Your free period for deals at {business} has ended. Your {plan} plan covers your deals, so nothing changes.", true),
			slotOf("button", "Open Plan & billing"),
			slotOf("note", "Deals already running keep going until their end date."),
			slotOf("footer", "You're receiving this because you own a business on {brand}."),
		},
		Preview: func(src copySource) []templatePreview {
			a := sampleDealsAccess()
			vars := freeEndedVars(sampleBusiness, a)
			until := sampleTime
			url := samplePortalURL + "/subscription"
			return []templatePreview{
				{"Visits", "subject", freeEndedMail(src, "visits", vars, &until, url)},
				{"Months", "subject", freeEndedMail(src, "months", vars, nil, url)},
				{"Plan covers deals", "subject", freeEndedMail(src, "subscribed", vars, nil, url)},
			}
		},
	},
	{
		Key:  emailOpsDealsFreeEnded,
		Vars: []copyVar{varBusiness},
		Slots: standard("[{brand}] Free period for deals ended: {business}",
			"{business}'s free period for deals has ended.",
			"Free period for deals ended",
			"{business}'s free period for deals has ended. Without a paid plan it keeps its listing but can't put out new deals.",
			"Open vendors", "",
			"You're receiving this because you look after {brand} vendors."),
		Preview: one(func(src copySource) mail.Email {
			return opsFreeEndedMail(src, sampleBusiness, sampleDealsAccess(), sampleAdminURL+"/vendors")
		}),
	},
}

func init() {
	for _, k := range dealsFreePeriodEmailCatalog {
		emailCatalog = append(emailCatalog, k)
		emailCatalogByKey[k.Key] = k
	}
	for _, d := range dealsFreePeriodEmailTemplates {
		emailTemplates = append(emailTemplates, d)
		if emailTemplateByKey != nil {
			emailTemplateByKey[d.Key] = d
		}
	}
}
