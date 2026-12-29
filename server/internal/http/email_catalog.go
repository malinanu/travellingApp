package httpapi

// Every email Spotto sends, and how it gets sent.
//
// Each email has a catalogue key. queueEmail writes the email to the email
// log (email_messages) and queues a River job carrying only the log id,
// in one transaction; the worker (emailMessageWorker) checks the
// suppression list, sends through the configured provider and records the
// result. The provider's delivery webhooks (/webhooks/resend) then move
// the log row on to delivered, bounced or complained, and a hard bounce or
// complaint puts the address on the suppression list.
//
// sendEmailNow is for the few emails whose result the request needs at
// once (setup links an admin may have to pass on by hand); it logs the
// same way but sends in the request.

import (
	"context"
	"errors"
	"fmt"
	"log"
	"sort"
	"strings"
	"time"

	"github.com/riverqueue/river"

	"github.com/spotto/server/internal/bgjobs"
	"github.com/spotto/server/internal/brand"
	"github.com/spotto/server/internal/mail"
	"github.com/spotto/server/internal/observability"
	"github.com/spotto/server/internal/store/postgres"
)

// emailKind is one entry of the catalogue.
type emailKind struct {
	Key      string `json:"key"`
	Category string `json:"category"`
	Audience string `json:"audience"`
	About    string `json:"about"`
}

// Catalogue keys.
const (
	emailPasswordReset      = "auth.password_reset"
	emailLoginEmailChanged  = "auth.email_changed"
	emailVendorAccountSetup = "vendor.account_setup"
	emailVendorLoginChanged = "vendor.login_changed"
	emailOperatorSetup      = "admin.operator_setup"
	emailProfilePin         = "vendor.profile_pin"
	emailTeamInvite         = "vendor.team_invite"
	emailBookingConfirmed   = "booking.confirmed"
	emailBookingCancelled   = "booking.cancelled"
	emailBookingReminder    = "booking.reminder"
	emailAccountStatus      = "account.status_changed"
	emailBillingPlanActive  = "billing.plan_active"
	emailBillingFailed      = "billing.payment_failed"
	emailBillingPlanEnded   = "billing.plan_ended"
	emailSupportTicketNew   = "support.ticket_opened"
	emailSupportReply       = "support.ticket_reply"
	emailVendorWeeklyReport = "vendor.weekly_report"

	emailVendorApplicationReceived = "vendor.application_received"
	emailVendorApproved            = "vendor.approved"
	emailVendorChangesRequested    = "vendor.changes_requested"
	emailVendorRejected            = "vendor.rejected"
	emailVendorSuspended           = "vendor.suspended"
	emailVendorReinstated          = "vendor.reinstated"
	emailVendorNewBooking          = "vendor.new_booking"
	emailVendorBookingCancelled    = "vendor.booking_cancelled"
	emailVendorOfferTakenDown      = "vendor.offer_taken_down"
	emailVendorServiceTakenDown    = "vendor.service_taken_down"
	emailVendorServiceReinstated   = "vendor.service_reinstated"
	emailVendorPayoutPaid          = "vendor.payout_paid"
	emailOpsVendorApplication      = "ops.vendor_application"
	emailOpsContactMessage         = "ops.contact_message"

	emailVerifyEmail     = "auth.verify_email"
	emailAccountDeleted  = "auth.account_deleted"
	emailRefundProcessed = "refund.processed"
	emailPurchaseReceipt = "purchase.receipt"
)

var emailCatalog = []emailKind{
	{emailPasswordReset, postgres.EmailSecurity, "everyone", "Password reset link"},
	{emailLoginEmailChanged, postgres.EmailSecurity, "everyone", "Tells the old address that the login email changed"},
	{emailVendorAccountSetup, postgres.EmailSecurity, "vendor", "Set-password link after support moves a vendor login"},
	{emailVendorLoginChanged, postgres.EmailSecurity, "vendor", "Tells the old address that support moved the vendor login"},
	{emailOperatorSetup, postgres.EmailSecurity, "admin", "Set-password link for a new Command Center operator"},
	{emailProfilePin, postgres.EmailSecurity, "vendor", "Temporary Business Profile access PIN"},
	{emailTeamInvite, postgres.EmailTransactional, "vendor", "Invite to join a vendor team"},
	{emailBookingConfirmed, postgres.EmailTransactional, "traveller", "Booking confirmed"},
	{emailBookingCancelled, postgres.EmailTransactional, "traveller", "Booking cancelled, by the traveller, the vendor or " + brand.Name + ", with what happens to the money"},
	{emailBookingReminder, postgres.EmailTransactional, "traveller", "Upcoming booking reminder"},
	{emailAccountStatus, postgres.EmailTransactional, "traveller", "Account suspended, closed or active again"},
	{emailBillingPlanActive, postgres.EmailTransactional, "vendor", "Paid plan is active"},
	{emailBillingFailed, postgres.EmailTransactional, "vendor", "Plan payment failed"},
	{emailBillingPlanEnded, postgres.EmailTransactional, "vendor", "Paid plan ended"},
	{emailSupportTicketNew, postgres.EmailTransactional, "admin", "New vendor support question"},
	{emailSupportReply, postgres.EmailTransactional, "vendor", "Support replied to a ticket"},
	{emailVendorWeeklyReport, postgres.EmailNotification, "vendor", "Weekly performance report"},
	{emailVendorApplicationReceived, postgres.EmailTransactional, "vendor", "Business registration received, under review"},
	{emailVendorApproved, postgres.EmailTransactional, "vendor", "Business approved"},
	{emailVendorChangesRequested, postgres.EmailTransactional, "vendor", "Changes needed before approval, with the admin's note"},
	{emailVendorRejected, postgres.EmailTransactional, "vendor", "Application declined, with the admin's note"},
	{emailVendorSuspended, postgres.EmailTransactional, "vendor", "Business suspended, with the admin's note"},
	{emailVendorReinstated, postgres.EmailTransactional, "vendor", "Business reinstated"},
	{emailVendorNewBooking, postgres.EmailNotification, "vendor", "New booking"},
	{emailVendorBookingCancelled, postgres.EmailNotification, "vendor", "Traveller cancelled a booking"},
	{emailVendorOfferTakenDown, postgres.EmailTransactional, "vendor", "Offer taken down by " + brand.Name + ", with the admin's note"},
	{emailVendorServiceTakenDown, postgres.EmailTransactional, "vendor", "Bookable listing taken down by " + brand.Name + ", with the admin's note"},
	{emailVendorServiceReinstated, postgres.EmailTransactional, "vendor", "Taken-down bookable listing reinstated"},
	{emailVendorPayoutPaid, postgres.EmailNotification, "vendor", "Payout sent to the bank"},
	{emailOpsVendorApplication, postgres.EmailTransactional, "admin", "New vendor application waiting for review"},
	{emailOpsContactMessage, postgres.EmailTransactional, "admin", "New message from the website contact form"},
	{emailFinancePayoutDrafts, postgres.EmailTransactional, "admin", "Automatic payout run drafted payouts, or found vendors waiting on bank details"},
	{emailFinancePayoutRunFailed, postgres.EmailTransactional, "admin", "Automatic payout run failed or was interrupted"},
	{emailOpsEmailHealth, postgres.EmailTransactional, "admin", "Bounce or spam complaint rate passed its limit (email_health.go)"},
	{emailOpsAlert, postgres.EmailTransactional, "admin", "Internal alert: failing jobs, payment webhook spikes, payout runs, stale exchange rates, SMS failures, reel cookies"},
	{emailVerifyEmail, postgres.EmailSecurity, "everyone", "Confirm-your-email link after sign-up or an email change"},
	{emailAccountDeleted, postgres.EmailSecurity, "everyone", "Account deleted at the user's request"},
	{emailRefundProcessed, postgres.EmailTransactional, "traveller", "Refund sent back to the card or account"},
	{emailPurchaseReceipt, postgres.EmailTransactional, "traveller", "Receipt for paid content"},
	{emailTemplateTest, postgres.EmailTransactional, "admin", "Test send from the email template manager"},
}

var emailCatalogByKey = func() map[string]emailKind {
	m := make(map[string]emailKind, len(emailCatalog))
	for _, k := range emailCatalog {
		m[k.Key] = k
	}
	return m
}()

func emailCategory(key string) string {
	if k, ok := emailCatalogByKey[key]; ok {
		return k.Category
	}
	log.Printf("email: %q is not in the catalogue; treating it as transactional", key)
	return postgres.EmailTransactional
}

// outEmail is one email to send.
type outEmail struct {
	Key      string // catalogue key
	To       string
	ToUserID string
	Subject  string
	HTML     string
	// IdempotencyKey stops the same email being queued twice when the
	// code that sends it can run twice (a repeated webhook, a scheduler
	// pass). Leave empty for one-off emails.
	IdempotencyKey string
}

func (e outEmail) record() postgres.NewEmail {
	e.Subject = applySubjectCopy(liveEmailCopy, e.Key, e.Subject) // edited subject (email_copy.go)
	return postgres.NewEmail{
		Key: e.Key, Category: emailCategory(e.Key), To: e.To, ToUserID: e.ToUserID,
		Subject: e.Subject, HTML: e.HTML, Text: mail.HTMLToText(e.HTML), IdempotencyKey: e.IdempotencyKey,
	}
}

// queueEmail logs an email and queues it for the worker. A failure is
// logged and returned; most callers email as a side effect and ignore it.
func (s *Server) queueEmail(ctx context.Context, e outEmail) error {
	if strings.TrimSpace(e.To) == "" {
		return nil
	}
	if s.Store == nil || s.Store.Jobs == nil {
		log.Printf("email: no job queue configured, dropping %s to=%s user=%s", e.Key, observability.MaskEmail(e.To), orDash(e.ToUserID))
		return postgres.ErrNoJobQueue
	}
	// The request may be finishing; the insert shouldn't fail with it.
	qctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	if _, _, err := s.Store.QueueEmail(qctx, s.emailRecord(e)); err != nil {
		log.Printf("email: queue %s to=%s user=%s: %v", e.Key, observability.MaskEmail(e.To), orDash(e.ToUserID), err)
		return err
	}
	return nil
}

// errEmailSuppressed is returned by sendEmailNow for a suppressed address.
var errEmailSuppressed = errors.New("email: address is on the suppression list")

// sendEmailNow logs and sends an email in the request, for the few
// emails whose result the caller needs straight away. With no provider
// configured it returns mail.ErrNotConfigured.
func (s *Server) sendEmailNow(ctx context.Context, e outEmail) error {
	if s.Store == nil {
		return s.Mail.Send(e.To, e.Subject, e.HTML)
	}
	rec := s.emailRecord(e)
	id, err := s.Store.LogDirectEmail(ctx, rec)
	if err != nil {
		log.Printf("email: record direct send %s user=%s in the email log: %v", e.Key, orDash(e.ToUserID), err)
		return err
	}
	// The log row exists now; a failure to update it leaves it "queued" in
	// the admin email log, so say so rather than drop it.
	markNotSent := func(status, detail string) {
		if err := s.Store.MarkEmailNotSent(context.WithoutCancel(ctx), id, status, detail); err != nil {
			log.Printf("email: mark %s email_id=%s as %s: %v", e.Key, id, status, err)
		}
	}
	reason, err := s.Store.EmailSuppression(ctx, e.To)
	if err != nil {
		return fmt.Errorf("check suppression for %s email_id=%s: %w", e.Key, id, err)
	}
	if postgres.SuppressionBlocks(reason, rec.Category) {
		markNotSent(postgres.EmailSuppressed, "address suppressed: "+reason)
		return errEmailSuppressed
	}
	if out, err := s.emailOptedOut(ctx, rec.ToUserID, rec.Key, rec.Category); err != nil {
		return fmt.Errorf("check opt-out for %s email_id=%s: %w", e.Key, id, err)
	} else if out {
		markNotSent(postgres.EmailSuppressed, unsubscribedDetail(rec.Category))
		return errEmailSuppressed
	}
	if !s.Mail.Enabled() {
		markNotSent(postgres.EmailSkipped, "no email provider configured")
		return mail.ErrNotConfigured
	}
	if err := s.Store.StartEmailAttempt(ctx, id); err != nil {
		log.Printf("email: start attempt %s email_id=%s: %v", e.Key, id, err)
	}
	sctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	pid, err := s.Mail.SendMessage(sctx, s.outgoingEmail(id, rec))
	if err != nil {
		if merr := s.Store.MarkEmailFailed(context.WithoutCancel(ctx), id, s.Mail.Provider(), err.Error(), true); merr != nil {
			log.Printf("email: record failed send %s email_id=%s: %v", e.Key, id, merr)
		}
		return fmt.Errorf("send %s email_id=%s via %s: %w", e.Key, id, s.Mail.Provider(), err)
	}
	if err := s.Store.MarkEmailSent(context.WithoutCancel(ctx), id, s.Mail.Provider(), pid); err != nil {
		return fmt.Errorf("record sent %s email_id=%s: %w", e.Key, id, err)
	}
	return nil
}

func emailToMessage(id string, e postgres.NewEmail) mail.Message {
	return mail.Message{
		To: e.To, Subject: e.Subject, HTML: e.HTML, Text: e.Text,
		// The log id: Resend drops a second send with the same key, so a
		// worker that crashes after sending and retries doesn't email twice.
		IdempotencyKey: id,
		Tags:           map[string]string{"email": e.Key, "category": e.Category},
	}
}

// emailVendorOwner queues an email to the vendor's owner, looked up now.
func (s *Server) emailVendorOwner(ctx context.Context, vendorID string, e outEmail) {
	owner, err := s.Store.VendorOwner(ctx, vendorID)
	if errors.Is(err, postgres.ErrNotFound) {
		return
	}
	if err != nil {
		log.Printf("email: load owner of vendor=%s for %s: %v", vendorID, e.Key, err)
		return
	}
	e.To, e.ToUserID = owner.Email, owner.ID
	_ = s.queueEmail(ctx, e)
}

// opsRecipients is who hears about new support tickets: every super-admin
// plus EMAIL_OPS_INBOX, sorted so the order is stable.
func (s *Server) opsRecipients() []string {
	seen := map[string]bool{}
	var out []string
	add := func(a string) {
		a = strings.ToLower(strings.TrimSpace(a))
		if a != "" && !seen[a] {
			seen[a] = true
			out = append(out, a)
		}
	}
	for a := range s.SuperAdminEmails {
		add(a)
	}
	add(s.OpsInbox)
	sort.Strings(out)
	return out
}

// ---- worker ----

type emailMessageWorker struct {
	river.WorkerDefaults[bgjobs.EmailMessage]
	s *Server
}

func (w *emailMessageWorker) Timeout(*river.Job[bgjobs.EmailMessage]) time.Duration {
	return bgjobs.DefaultTimeout
}

func (w *emailMessageWorker) Work(ctx context.Context, job *river.Job[bgjobs.EmailMessage]) error {
	st := w.s.Store
	m, err := st.EmailByID(ctx, job.Args.MessageID)
	if errors.Is(err, postgres.ErrNotFound) {
		return nil // pruned
	}
	if err != nil {
		return fmt.Errorf("load email_id=%s: %w", job.Args.MessageID, err)
	}
	if m.Status != postgres.EmailQueued {
		return nil // already sent, or settled by an earlier attempt
	}
	if done, err := w.s.applyEmailAutomation(ctx, m, time.Now()); done {
		return err // switched off, or held by quiet hours (email_automation.go)
	}
	reason, err := st.EmailSuppression(ctx, m.To)
	if err != nil {
		return fmt.Errorf("check suppression for email_id=%s: %w", m.ID, err)
	}
	if postgres.SuppressionBlocks(reason, m.Category) {
		return st.MarkEmailNotSent(ctx, m.ID, postgres.EmailSuppressed, "address suppressed: "+reason)
	}
	// The recipient used the List-Unsubscribe link for this category.
	if out, err := w.s.emailOptedOut(ctx, m.ToUserID, m.Key, m.Category); err != nil {
		return fmt.Errorf("check opt-out for email_id=%s: %w", m.ID, err)
	} else if out {
		return st.MarkEmailNotSent(ctx, m.ID, postgres.EmailSuppressed, unsubscribedDetail(m.Category))
	}
	if !w.s.Mail.Enabled() {
		return st.MarkEmailNotSent(ctx, m.ID, postgres.EmailSkipped, "no email provider configured")
	}
	if err := st.StartEmailAttempt(ctx, m.ID); err != nil {
		return fmt.Errorf("start attempt for email_id=%s: %w", m.ID, err)
	}
	pid, sendErr := w.s.Mail.SendMessage(ctx, w.s.outgoingEmail(m.ID, postgres.NewEmail{
		Key: m.Key, Category: m.Category, To: m.To, ToUserID: m.ToUserID, Subject: m.Subject, HTML: m.HTML, Text: m.Text,
		IdempotencyKey: m.IdempotencyKey, // broadcast mail reads its recipient from it (email_broadcasts.go)
	}))
	// Record the result even if the job's context is ending.
	rctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()
	if sendErr == nil {
		return st.MarkEmailSent(rctx, m.ID, w.s.Mail.Provider(), pid)
	}
	permanent := mail.IsPermanent(sendErr)
	final := permanent || job.Attempt >= job.MaxAttempts
	if err := st.MarkEmailFailed(rctx, m.ID, w.s.Mail.Provider(), sendErr.Error(), final); err != nil {
		log.Printf("email: record failed send %s email_id=%s: %v", m.Key, m.ID, err)
	}
	if permanent {
		return river.JobCancel(sendErr)
	}
	return fmt.Errorf("send %s email_id=%s (attempt %d of %d): %w", m.Key, m.ID, job.Attempt, job.MaxAttempts, sendErr)
}
