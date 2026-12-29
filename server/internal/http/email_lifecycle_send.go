package httpapi

// What triggers the lifecycle, digest and alert emails (email plan E12;
// the emails themselves are in email_lifecycle.go).
//
// Event emails are queued by the request or job that caused them, each
// with an idempotency key so a retried request or a double click sends
// one email. The time-based ones (review requests, the claims digest,
// renewal notices, the ops digest) run in the hourly scheduled task
// lifecycle_emails on the worker (river_jobs.go), and read their switch
// and timing from the Email automations page on every pass.

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"regexp"
	"strings"
	"time"

	"github.com/spotto/server/internal/auth"
	"github.com/spotto/server/internal/brand"
	"github.com/spotto/server/internal/domain"
	"github.com/spotto/server/internal/store/postgres"
)

const (
	// lifecycleEmailsInterval is how often the scheduled task runs
	// (JOB_INTERVAL_LIFECYCLE_EMAILS changes it, or "off" stops it).
	lifecycleEmailsInterval = time.Hour

	// reviewRequestLookback is how far past the review delay a booking
	// still gets its request, so a worker that was down for a while
	// catches up without asking about visits from weeks ago.
	reviewRequestLookback = 48 * time.Hour

	// reviewRequestBatch caps the review requests one pass queues.
	reviewRequestBatch = 500
)

// RunLifecycleEmails is one pass of the lifecycle_emails task. Exported
// so tests can drive it with a fixed clock.
func (s *Server) RunLifecycleEmails(ctx context.Context, now time.Time) error {
	return errors.Join(
		s.runReviewRequests(ctx, now),
		s.runClaimsDigest(ctx, now),
		s.runRenewalNotices(ctx, now),
		s.runOpsDigest(ctx, now),
	)
}

// ---- T11 welcome ----

// emailWelcome welcomes a traveller after their first sign-up.
func (s *Server) emailWelcome(ctx context.Context, u domain.User) {
	if u.Role != domain.RoleTraveller || noRealInbox(u.Email) {
		return
	}
	_ = s.queueEmail(ctx, outEmail{Key: emailWelcome, To: u.Email, ToUserID: u.ID,
		Subject:        lifecycleSubject(emailWelcome, "subject", nil),
		HTML:           renderEmail(welcomeMail(liveEmailCopy, firstNameOr(u.Name, "there"))),
		IdempotencyKey: emailWelcome + ":" + u.ID})
}

// ---- T12 review request ----

func (s *Server) runReviewRequests(ctx context.Context, now time.Time) error {
	auto := s.emailAutomation(ctx)
	if !auto.enabled(emailReviewRequest) {
		return nil
	}
	delay := time.Duration(auto.timing(emailReviewRequest, timingHoursAfter)) * time.Hour
	prefix := emailReviewRequest + ":"
	due, err := s.Store.BookingsForReviewRequest(ctx, now.Add(-delay-reviewRequestLookback), now.Add(-delay), prefix, reviewRequestBatch)
	if err != nil {
		return fmt.Errorf("review requests: %w", err)
	}
	var errs []error
	for _, b := range due {
		service := b.ServiceName
		if service == "" {
			service = "your booking"
		}
		business := b.VendorName
		if business == "" {
			business = "the business"
		}
		if err := s.queueEmail(ctx, outEmail{Key: emailReviewRequest, To: b.TravellerEmail, ToUserID: b.TravellerID,
			Subject:        lifecycleSubject(emailReviewRequest, "subject", copyVars{"service": service}),
			HTML:           renderEmail(reviewRequestMail(liveEmailCopy, b, service, business)),
			IdempotencyKey: prefix + b.ID}); err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

// ---- T13 / A7 new sign-in ----

// newSignInAlertsOn reports whether new-device alerts are on. They are
// unless EMAIL_NEW_SIGNIN_ALERTS is "off" (security emails can't be
// switched off on the Email automations page, so this is the way out if
// they ever misfire).
func newSignInAlertsOn() bool {
	switch strings.ToLower(strings.TrimSpace(os.Getenv("EMAIL_NEW_SIGNIN_ALERTS"))) {
	case "off", "false", "0":
		return false
	}
	return true
}

// alertNewSignIn emails the user when sess signed in from a device the
// account hasn't used before: T13 for travellers and vendors, A7 for
// admins. The account's first sign-in is no alert, and neither is a
// signed-in device trading an old token for a session.
func (s *Server) alertNewSignIn(r *http.Request, u domain.User, sess domain.Session) {
	if !newSignInAlertsOn() || s.Store == nil || noRealInbox(u.Email) {
		return
	}
	if auth.FromContext(r.Context()) != nil {
		return // session upgrade of a device that was already signed in
	}
	ctx := context.WithoutCancel(r.Context())
	devices, err := s.Store.OtherSessionDevices(ctx, u.ID, sess.ID, 200)
	if err != nil {
		log.Printf("email: new sign-in alert, list other devices user=%s: %v", u.ID, err)
		return
	}
	if !isNewSignInDevice(devices, sess.Client, sess.DeviceLabel) {
		return
	}
	key := emailNewSignIn
	if u.Role == domain.RoleAdmin {
		key = emailAdminSecurityAlert
	}
	device := deviceSummary(sess.DeviceLabel)
	_ = s.queueEmail(ctx, outEmail{Key: key, To: u.Email, ToUserID: u.ID,
		Subject:        lifecycleSubject(key, "subject", nil),
		HTML:           renderEmail(newSignInMail(liveEmailCopy, key, device, sessionClientLabel(sess.Client), time.Now(), clientIP(r))),
		IdempotencyKey: key + ":" + sess.ID})
}

// isNewSignInDevice reports whether (client, label) is new among the
// account's earlier devices. No earlier device at all is the account's
// first sign-in, which isn't news.
func isNewSignInDevice(earlier []postgres.SessionDevice, client, label string) bool {
	if len(earlier) == 0 {
		return false
	}
	k := deviceKey(label)
	for _, d := range earlier {
		if d.Client == client && deviceKey(d.DeviceLabel) == k {
			return false
		}
	}
	return true
}

var uaVersionRe = regexp.MustCompile(`[0-9][0-9._]*`)

// deviceKey is what two sign-ins must share to count as the same device.
// Browsers send a user agent whose version numbers change with every
// update, so for those the numbers are left out.
func deviceKey(label string) string {
	l := strings.ToLower(strings.TrimSpace(label))
	if strings.Contains(l, "mozilla/") {
		l = uaVersionRe.ReplaceAllString(l, "#")
	}
	return l
}

// deviceSummary turns a browser's user agent into "Chrome on Windows";
// anything else (the app's own device name) is shown as it is.
func deviceSummary(label string) string {
	l := strings.ToLower(label)
	if !strings.Contains(l, "mozilla/") {
		if label == "" {
			return "Unknown device"
		}
		return label
	}
	browser := "A browser"
	switch {
	case strings.Contains(l, "edg/"):
		browser = "Edge"
	case strings.Contains(l, "opr/"):
		browser = "Opera"
	case strings.Contains(l, "firefox/"), strings.Contains(l, "fxios/"):
		browser = "Firefox"
	case strings.Contains(l, "chrome/"), strings.Contains(l, "crios/"):
		browser = "Chrome"
	case strings.Contains(l, "safari/"):
		browser = "Safari"
	}
	os := ""
	switch {
	case strings.Contains(l, "iphone"), strings.Contains(l, "ipad"):
		os = "iOS"
	case strings.Contains(l, "android"):
		os = "Android"
	case strings.Contains(l, "windows"):
		os = "Windows"
	case strings.Contains(l, "mac os x"), strings.Contains(l, "macintosh"):
		os = "macOS"
	case strings.Contains(l, "linux"):
		os = "Linux"
	}
	if os == "" {
		return browser
	}
	return browser + " on " + os
}

func sessionClientLabel(client string) string {
	switch client {
	case "admin":
		return "Command Center"
	case "vendor":
		return "Vendor portal"
	}
	return brand.Name + " app"
}

// ---- A7 access changed ----

// alertAdminAccessChanged tells an admin that their Command Center access
// was changed by someone else.
func (s *Server) alertAdminAccessChanged(ctx context.Context, userID, group string) {
	u, err := s.Store.UserByID(ctx, userID)
	if err != nil {
		log.Printf("email: admin access changed alert, load user=%s: %v", userID, err)
		return
	}
	if u.Role != domain.RoleAdmin || noRealInbox(u.Email) {
		return
	}
	by := s.adminEmailFromContext(ctx)
	if strings.EqualFold(by, u.Email) {
		return // their own change
	}
	n := -1
	if perms, err := s.Store.AdminPermissions(ctx, userID); err == nil {
		n = len(perms)
	}
	_ = s.queueEmail(ctx, outEmail{Key: emailAdminSecurityAlert, To: u.Email, ToUserID: u.ID,
		Subject: lifecycleSubject(emailAdminSecurityAlert, "subject_access", nil),
		HTML:    renderEmail(adminAccessChangedMail(liveEmailCopy, group, n, by, time.Now()))})
}

// alertAdminGroupChanged is alertAdminAccessChanged for a move to another
// access group (nil: taken out of every group).
func (s *Server) alertAdminGroupChanged(ctx context.Context, userID string, groupID *string) {
	group := "No group"
	if groupID != nil {
		group = *groupID
		if g, err := s.Store.AdminGroupByID(ctx, *groupID); err == nil && g.Name != "" {
			group = g.Name
		}
	}
	s.alertAdminAccessChanged(ctx, userID, group)
}

// ---- T14 traveller support ----

// emailTravellerTicketReceived confirms a traveller's support question.
// The traveller support inbox calls it when a ticket is opened.
func (s *Server) emailTravellerTicketReceived(ctx context.Context, tkt domain.SupportTicket, toEmail string) {
	if noRealInbox(toEmail) {
		return
	}
	_ = s.queueEmail(ctx, outEmail{Key: emailTravellerTicketReceived, To: toEmail, ToUserID: tkt.UserID,
		Subject:        lifecycleSubject(emailTravellerTicketReceived, "subject", copyVars{"question": tkt.Subject}),
		HTML:           renderEmail(travellerTicketReceivedMail(liveEmailCopy, tkt.Subject, tkt.Message)),
		IdempotencyKey: emailTravellerTicketReceived + ":" + tkt.ID})
}

// emailTravellerTicketReply sends support's reply to a traveller's ticket
// (one with no business).
func (s *Server) emailTravellerTicketReply(ctx context.Context, tkt domain.SupportTicket, reply string) {
	if noRealInbox(tkt.UserEmail) {
		return
	}
	_ = s.queueEmail(ctx, outEmail{Key: emailTravellerTicketReply, To: tkt.UserEmail, ToUserID: tkt.UserID,
		Subject: lifecycleSubject(emailTravellerTicketReply, "subject", copyVars{"question": tkt.Subject}),
		HTML:    renderEmail(travellerTicketReplyMail(liveEmailCopy, tkt.Subject, reply))})
}

// ---- V18 new review ----

// emailVendorNewReview tells the owner about a new review, once per
// review (an edit of it sends nothing), if their review switch is on.
func (s *Server) emailVendorNewReview(ctx context.Context, vendorID, reviewID string, rating int, text string) {
	v, err := s.Store.VendorByID(ctx, vendorID)
	if err != nil {
		log.Printf("email: new review email, load vendor=%s review=%s: %v", vendorID, reviewID, err)
		return
	}
	s.emailVendorOwnerIf(ctx, vendorID, func(u domain.User) bool { return u.NotifyReviews }, outEmail{Key: emailVendorNewReview,
		Subject:        lifecycleSubject(emailVendorNewReview, "subject", copyVars{"business": v.Name, "rating": fmt.Sprint(rating)}),
		HTML:           renderEmail(vendorNewReviewMail(liveEmailCopy, v.Name, rating, text, s.VendorAppURL+"/dashboard")),
		IdempotencyKey: emailVendorNewReview + ":" + reviewID})
}

// ---- V19 claims digest ----

func (s *Server) runClaimsDigest(ctx context.Context, now time.Time) error {
	auto := s.emailAutomation(ctx)
	if !auto.enabled(emailVendorClaimsDigest) {
		return nil
	}
	today := colomboToday(now)
	if now.Before(today.Add(time.Duration(auto.timing(emailVendorClaimsDigest, timingSendHour)) * time.Hour)) {
		return nil
	}
	day := today.AddDate(0, 0, -1)
	if done, err := s.Store.EmailDigestDone(ctx, emailVendorClaimsDigest, day); err != nil || done {
		return err
	}
	rows, err := s.Store.VendorClaimsForDay(ctx, day, today)
	if err != nil {
		return fmt.Errorf("claims digest: %w", err)
	}
	var errs []error
	for _, d := range rows {
		owner, err := s.Store.VendorOwner(ctx, d.VendorID)
		if errors.Is(err, postgres.ErrNotFound) {
			continue
		}
		if err != nil {
			errs = append(errs, err)
			continue
		}
		if !owner.NotifyRedemptions || noRealInbox(owner.Email) {
			continue
		}
		dayLabel := day.Format("Mon 2 Jan")
		if err := s.queueEmail(ctx, outEmail{Key: emailVendorClaimsDigest, To: owner.Email, ToUserID: owner.ID,
			Subject:        lifecycleSubject(emailVendorClaimsDigest, "subject", copyVars{"business": d.VendorName, "claimed": fmt.Sprint(d.Claimed), "day": dayLabel}),
			HTML:           renderEmail(claimsDigestMail(liveEmailCopy, d, day, s.VendorAppURL+"/offers")),
			IdempotencyKey: emailVendorClaimsDigest + ":" + d.VendorID + ":" + day.Format("2006-01-02")}); err != nil {
			errs = append(errs, err)
		}
	}
	if len(errs) > 0 {
		return fmt.Errorf("claims digest: %w", errors.Join(errs...)) // next pass retries; sent ones are deduped
	}
	return s.Store.MarkEmailDigestDone(ctx, emailVendorClaimsDigest, day)
}

// ---- V20 ad decision ----

// emailAdDecision tells the advertiser an admin approved (status is the
// campaign's new status) or sent back (domain.AdRejected, with the reason)
// their campaign.
func (s *Server) emailAdDecision(ctx context.Context, camp domain.AdCampaign, status, reason string) {
	if camp.AdvertiserVendorID == "" {
		return
	}
	approved := status != domain.AdRejected
	decision := "approved"
	if !approved {
		decision = "rejected:" + fmt.Sprint(time.Now().Unix()) // each send-back is its own email
	}
	s.emailVendorOwner(ctx, camp.AdvertiserVendorID, outEmail{Key: emailVendorAdDecision,
		Subject:        adDecisionSubject(camp.Name, approved),
		HTML:           renderEmail(adDecisionMail(liveEmailCopy, camp, status, reason, s.VendorAppURL+"/ads")),
		IdempotencyKey: emailVendorAdDecision + ":" + camp.ID + ":" + decision})
}

// ---- V21 payout account ----

// emailPayoutAccountVerified tells the owner their bank details were
// verified (once per set of details).
func (s *Server) emailPayoutAccountVerified(ctx context.Context, vendorID string) {
	a, err := s.Store.PayoutAccount(ctx, vendorID)
	if err != nil {
		log.Printf("email: payout account verified email, load account vendor=%s: %v", vendorID, err)
		return
	}
	v, err := s.Store.VendorByID(ctx, vendorID)
	if err != nil {
		log.Printf("email: payout account verified email, load vendor=%s: %v", vendorID, err)
		return
	}
	s.emailVendorOwner(ctx, vendorID, outEmail{Key: emailVendorPayoutAccount,
		Subject:        payoutAccountSubject(v.Name, true),
		HTML:           renderEmail(payoutAccountMail(liveEmailCopy, true, v.Name, a.AccountLast4, s.VendorAppURL+"/earnings")),
		IdempotencyKey: emailVendorPayoutAccount + ":verified:" + vendorID + ":" + fmt.Sprint(a.UpdatedAt.UnixMilli())})
}

// emailPayoutAccountAttention tells each vendor whose money a payout run
// couldn't draft for lack of verified bank details (once per run).
func (s *Server) emailPayoutAccountAttention(ctx context.Context, runID string, vendorIDs []string) {
	for _, id := range vendorIDs {
		v, err := s.Store.VendorByID(ctx, id)
		if err != nil {
			log.Printf("email: payout account attention email run=%s, load vendor=%s: %v", runID, id, err)
			continue
		}
		s.emailVendorOwner(ctx, id, outEmail{Key: emailVendorPayoutAccount,
			Subject:        payoutAccountSubject(v.Name, false),
			HTML:           renderEmail(payoutAccountMail(liveEmailCopy, false, v.Name, "", s.VendorAppURL+"/earnings")),
			IdempotencyKey: emailVendorPayoutAccount + ":attention:" + id + ":" + runID})
	}
}

// ---- V22 renewal notices ----

func (s *Server) runRenewalNotices(ctx context.Context, now time.Time) error {
	auto := s.emailAutomation(ctx)
	if !auto.enabled(emailBillingRenewalSoon) {
		return nil
	}
	ahead := time.Duration(auto.timing(emailBillingRenewalSoon, timingHoursBefore)) * time.Hour
	prefix := emailBillingRenewalSoon + ":"
	subs, err := s.Store.SubscriptionsEndingBetween(ctx, now, now.Add(ahead), prefix)
	if err != nil {
		return fmt.Errorf("renewal notices: %w", err)
	}
	for _, sub := range subs {
		if sub.CurrentPeriodEnd == nil {
			continue
		}
		s.emailVendorOwner(ctx, sub.VendorID, outEmail{Key: emailBillingRenewalSoon,
			Subject:        renewalSoonSubject(sub),
			HTML:           renderEmail(renewalSoonMail(liveEmailCopy, sub, s.VendorAppURL+"/subscription")),
			IdempotencyKey: prefix + sub.VendorID + ":" + sub.CurrentPeriodEnd.UTC().Format("2006-01-02")})
	}
	return nil
}

// ---- V23 business registration ----

// emailBRCertResult tells the owner how the registry check of their
// certificate number ended (once per number and result).
func (s *Server) emailBRCertResult(ctx context.Context, v domain.Vendor, verified bool) {
	result := "failed"
	if verified {
		result = "verified"
	}
	s.emailVendorOwner(ctx, v.ID, outEmail{Key: emailVendorBRCert,
		Subject:        brCertSubject(v.Name, verified),
		HTML:           renderEmail(brCertMail(liveEmailCopy, verified, v.Name, v.BRCertNumber, s.VendorAppURL+"/profile")),
		IdempotencyKey: emailVendorBRCert + ":" + v.ID + ":" + result + ":" + v.BRCertNumber})
}

// ---- A5 ops digest ----

func (s *Server) runOpsDigest(ctx context.Context, now time.Time) error {
	auto := s.emailAutomation(ctx)
	if !auto.enabled(emailOpsDailyDigest) {
		return nil
	}
	today := colomboToday(now)
	if now.Before(today.Add(time.Duration(auto.timing(emailOpsDailyDigest, timingSendHour)) * time.Hour)) {
		return nil
	}
	if done, err := s.Store.EmailDigestDone(ctx, emailOpsDailyDigest, today); err != nil || done {
		return err
	}
	counts, err := s.Store.OpsDigestCounts(ctx, now.Add(-24*time.Hour))
	if err != nil {
		return fmt.Errorf("ops digest: %w", err)
	}
	day := today.Format("2006-01-02")
	html := renderEmail(opsDigestMail(liveEmailCopy, counts, now, s.AdminAppURL))
	subject := lifecycleSubject(emailOpsDailyDigest, "subject", copyVars{"day": inSriLanka(now).Format("Mon 2 Jan")})
	var errs []error
	for _, to := range s.opsInboxRecipients() {
		if err := s.queueEmail(ctx, outEmail{Key: emailOpsDailyDigest, To: to, Subject: subject, HTML: html,
			IdempotencyKey: emailOpsDailyDigest + ":" + day + ":" + to}); err != nil {
			errs = append(errs, err)
		}
	}
	if len(errs) > 0 {
		return fmt.Errorf("ops digest: %w", errors.Join(errs...))
	}
	return s.Store.MarkEmailDigestDone(ctx, emailOpsDailyDigest, today)
}

// ---- A6 payment alerts ----

// alertRefundFailed tells finance a refund failed at the gateway.
func (s *Server) alertRefundFailed(ctx context.Context, rf postgres.Refund) {
	html := renderEmail(refundFailedMail(liveEmailCopy, rf, s.AdminAppURL+"/finance"))
	subject := lifecycleSubject(emailFinancePaymentAlert, "subject_refund", nil)
	for _, to := range s.payoutAlertRecipients(ctx) {
		_ = s.queueEmail(ctx, outEmail{Key: emailFinancePaymentAlert, To: to, Subject: subject, HTML: html,
			IdempotencyKey: emailFinancePaymentAlert + ":refund:" + rf.ID + ":" + to})
	}
}

// alertPaymentIssues tells finance the daily payment check opened new
// issues (at most one email a day).
func (s *Server) alertPaymentIssues(ctx context.Context, newFlags int, now time.Time) {
	if newFlags <= 0 {
		return
	}
	n := fmt.Sprint(newFlags)
	html := renderEmail(paymentIssuesMail(liveEmailCopy, newFlags, s.AdminAppURL+"/finance"))
	subject := lifecycleSubject(emailFinancePaymentAlert, "subject_recon", copyVars{"count": n})
	day := colomboToday(now).Format("2006-01-02")
	for _, to := range s.payoutAlertRecipients(ctx) {
		_ = s.queueEmail(ctx, outEmail{Key: emailFinancePaymentAlert, To: to, Subject: subject, HTML: html,
			IdempotencyKey: emailFinancePaymentAlert + ":recon:" + day + ":" + to})
	}
}

// ---- A8 content report ----

// emailContentReport tells the ops inbox about a new report.
func (s *Server) emailContentReport(ctx context.Context, rep domain.ContentReport) {
	html := renderEmail(contentReportMail(liveEmailCopy, rep, s.AdminAppURL+"/reports"))
	subject := lifecycleSubject(emailOpsContentReport, "subject", copyVars{"target": rep.TargetType})
	for _, to := range s.opsInboxRecipients() {
		_ = s.queueEmail(ctx, outEmail{Key: emailOpsContentReport, To: to, Subject: subject, HTML: html,
			IdempotencyKey: emailOpsContentReport + ":" + rep.ID + ":" + to})
	}
}
