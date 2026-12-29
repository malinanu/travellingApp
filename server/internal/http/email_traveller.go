package httpapi

// Traveller and security emails (email plan E6): confirm your email (T1),
// booking cancelled with what happens to the money (T5), refund sent (T7),
// paid-content receipt (T8) and account deleted (T9). Account suspended or
// reinstated (T10) is sendAccountStatusEmail, with the suspend and ban
// controls.

import (
	"context"
	"errors"
	"log"
	"net/http"
	"strings"
	"time"

	"github.com/spotto/server/internal/auth"
	"github.com/spotto/server/internal/brand"
	"github.com/spotto/server/internal/domain"
	"github.com/spotto/server/internal/mail"
	"github.com/spotto/server/internal/store/postgres"
)

// ---- T1: confirm your email ----

const (
	// emailVerifyTTL is how long a confirm link works.
	emailVerifyTTL = 48 * time.Hour
	// emailVerifyResendGap is how soon after one link another may be asked for.
	emailVerifyResendGap = time.Minute
)

// errVerifyNotConfigured means PUBLIC_API_URL is unset, so there is no page
// for the link to open.
var errVerifyNotConfigured = errors.New("email verification needs PUBLIC_API_URL")

// noRealInbox reports addresses that never get mail: the seeded demo and
// staff accounts on spotto.dev, and the stand-in address an Apple sign-in
// gets when Apple shares no email.
func noRealInbox(email string) bool {
	e := strings.ToLower(email)
	return e == "" || strings.HasSuffix(e, "@spotto.dev") ||
		(strings.HasPrefix(e, "apple_") && strings.HasSuffix(e, "@privaterelay.appleid.com"))
}

// trustProviderEmail records that Google or Apple vouched for email at
// sign-in, when that is the account's address, and updates u to match.
func (s *Server) trustProviderEmail(ctx context.Context, u *domain.User, email string) {
	if u.EmailVerified || email == "" || !strings.EqualFold(u.Email, email) {
		return
	}
	if err := s.Store.MarkEmailVerified(ctx, u.ID, email); err != nil {
		log.Printf("email verification: mark user=%s from sign-in: %v", u.ID, err)
		return
	}
	u.EmailVerified = true
}

// sendEmailVerification mails u a link that confirms their current email.
// It does nothing for an address that is already confirmed or never gets
// mail.
func (s *Server) sendEmailVerification(ctx context.Context, u domain.User) error {
	if u.EmailVerified || noRealInbox(u.Email) {
		return nil
	}
	if s.PublicAPIURL == "" {
		log.Printf("email verification: PUBLIC_API_URL is not set, so no confirm link was sent to user=%s", u.ID)
		return errVerifyNotConfigured
	}
	raw, id := newResetToken(), newID("evt")
	if err := s.Store.CreateEmailVerificationToken(ctx, id, u.ID, u.Email, hashResetToken(raw), time.Now().Add(emailVerifyTTL)); err != nil {
		// Most callers ignore the result (sign-up, email change), so log here.
		log.Printf("email verification: store link user=%s: %v", u.ID, err)
		return err
	}
	link := strings.TrimRight(s.PublicAPIURL, "/") + "/verify-email?token=" + raw
	return s.queueEmail(ctx, outEmail{Key: emailVerifyEmail, To: u.Email, ToUserID: u.ID,
		Subject: "Confirm your email for " + brand.Name, HTML: verifyEmailHTML(link),
		IdempotencyKey: emailVerifyEmail + ":" + id})
}

// verifyEmail applies a confirm link. It returns http.StatusOK on success,
// otherwise the status and a user-facing message. Shared by the JSON
// endpoint and the browser page.
func (s *Server) verifyEmail(ctx context.Context, token string) (int, string) {
	if token == "" {
		return http.StatusBadRequest, "This link is incomplete. Ask the app for a new one."
	}
	_, err := s.Store.VerifyEmailByTokenHash(ctx, hashResetToken(token))
	switch {
	case err == nil:
		return http.StatusOK, ""
	case errors.Is(err, postgres.ErrNotFound):
		return http.StatusBadRequest, "This link is invalid, already used, or expired. Ask the app for a new one."
	case errors.Is(err, postgres.ErrEmailVerificationStale):
		return http.StatusBadRequest, "This link was for an email address your account no longer uses."
	default:
		log.Printf("email verification: apply confirm link: %v", err)
		return http.StatusInternalServerError, msgInternal
	}
}

// handleVerifyEmail is POST /auth/verify-email {token}, for an app that
// opens the link itself.
func (s *Server) handleVerifyEmail(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Token string `json:"token"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	if status, msg := s.verifyEmail(r.Context(), req.Token); status != http.StatusOK {
		writeErr(w, status, msg)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"verified": true})
}

// handleResendEmailVerification is POST /me/email/verification: mail the
// signed-in user a fresh confirm link.
func (s *Server) handleResendEmailVerification(w http.ResponseWriter, r *http.Request) {
	c := auth.FromContext(r.Context())
	u, err := s.Store.UserByID(r.Context(), c.Subject)
	if err != nil {
		storeErr(w, err)
		return
	}
	if u.EmailVerified {
		writeJSON(w, http.StatusOK, map[string]bool{"verified": true})
		return
	}
	if noRealInbox(u.Email) {
		writeErr(w, http.StatusConflict, "This account's email address can't receive mail, so there's nothing to confirm.")
		return
	}
	if at, err := s.Store.LatestEmailVerificationSentAt(r.Context(), u.ID); err != nil {
		storeErr(w, err)
		return
	} else if at != nil && time.Since(*at) < emailVerifyResendGap {
		writeTooManyRequests(w)
		return
	}
	switch err := s.sendEmailVerification(r.Context(), u); {
	case errors.Is(err, errVerifyNotConfigured):
		writeErr(w, http.StatusServiceUnavailable, "Email confirmation isn't available yet. Please try again later.")
		return
	case err != nil:
		writeInternalErr(w, err, "send email confirmation link user="+u.ID)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"sent": true})
}

func verifyEmailHTML(link string) string { return renderEmail(verifyMail(liveEmailCopy, link)) }

func verifyMail(src copySource, link string) mail.Email {
	c := copyOf(src, emailVerifyEmail, nil)
	return mail.Email{
		Preheader: c.T("preheader"),
		Title:     c.T("title"),
		Intro:     c.P("intro"),
		Button:    mail.Button{Label: c.T("button"), URL: link},
		Note:      c.T("note"),
		Footer:    c.T("footer"),
	}
}

// ---- T5: booking cancelled ----

// emailBookingCancelledTraveller tells the traveller their booking was
// cancelled, by whom, and what happens to their money. refundStatus is
// what the gateway did with the refund ("" when there is none).
func (s *Server) emailBookingCancelledTraveller(ctx context.Context, b domain.Booking, by string, refund postgres.Refund, refundStatus string) {
	me, err := s.Store.UserByID(ctx, b.TravellerID)
	if err != nil {
		log.Printf("email: booking cancelled email, load traveller=%s booking=%s: %v", b.TravellerID, b.ID, err)
		return
	}
	if me.Email == "" {
		return
	}
	_ = s.queueEmail(ctx, outEmail{Key: emailBookingCancelled, To: me.Email, ToUserID: me.ID,
		Subject: "Your " + brand.Name + " booking was cancelled", HTML: bookingCancelledEmailHTML(b, b.ServiceName, by, refund, refundStatus),
		IdempotencyKey: emailBookingCancelled + ":" + b.ID})
}

// refundAmountLabel is the refund in the currency it goes back in.
func refundAmountLabel(rf postgres.Refund) string {
	if rf.GatewayCurrency != "" && rf.GatewayCurrency != rf.Currency && rf.GatewayAmountMinor > 0 {
		return formatMoney(rf.GatewayAmountMinor, rf.GatewayCurrency)
	}
	return formatMoney(rf.AmountMinor, rf.Currency)
}

// cancelMoneyLine says what happens to the traveller's money after a
// cancellation, or "" when there was nothing to pay.
func cancelMoneyLine(b domain.Booking, refund postgres.Refund, refundStatus string) string {
	if refund.AmountMinor > 0 {
		amount := refundAmountLabel(refund)
		part := ""
		if refund.AmountMinor < b.AmountMinor {
			part = ", part of what you paid under this booking's cancellation policy,"
		}
		if refundStatus == "succeeded" {
			return "We've refunded " + amount + part + " to the card or account you paid with. Banks usually take a few working days to show it."
		}
		return "We're refunding " + amount + part + " to the card or account you paid with. We'll email you again when it's on its way."
	}
	switch b.PaymentStatus {
	case domain.PaymentPaid, domain.PaymentPartiallyRefunded:
		// Only a traveller's own cancellation can leave a paid booking
		// with nothing back: vendor and Spotto cancellations refund in full.
		return "This cancellation was too close to the start time for a refund under this booking's cancellation policy."
	case domain.PaymentFailed:
		if b.AmountMinor > 0 {
			return "The payment for this booking wasn't completed, so you haven't been charged."
		}
	}
	return ""
}

// ---- T7: refund sent ----

// emailRefundProcessed tells the traveller a refund has been paid back:
// by the gateway, or by hand by the finance team. It reloads the refund
// so the email shows what was recorded.
func (s *Server) emailRefundProcessed(ctx context.Context, refundID string) {
	rf, err := s.Store.RefundByID(ctx, refundID)
	if err != nil {
		log.Printf("refund email: load refund=%s: %v", refundID, err)
		return
	}
	if rf.Status != "succeeded" && rf.Status != "manual_done" {
		return
	}
	b, err := s.Store.BookingByID(ctx, rf.BookingID)
	if err != nil {
		log.Printf("refund email: load booking=%s for refund=%s: %v", rf.BookingID, refundID, err)
		return
	}
	me, err := s.Store.UserByID(ctx, b.TravellerID)
	if err != nil {
		log.Printf("refund email: load traveller=%s for refund=%s: %v", b.TravellerID, refundID, err)
		return
	}
	if me.Email == "" {
		return
	}
	note := s.documentEmailLink("Download your refund note (PDF)", func() (postgres.Document, error) { return s.issueRefundNote(ctx, rf, b) })
	_ = s.queueEmail(ctx, outEmail{Key: emailRefundProcessed, To: me.Email, ToUserID: me.ID,
		Subject: "Your " + brand.Name + " refund is on its way", HTML: refundProcessedEmailHTML(rf, b, note),
		IdempotencyKey: emailRefundProcessed + ":" + rf.ID})
}

// refundReasonLine explains a refund the traveller didn't ask for.
func refundReasonLine(reason string) string {
	switch reason {
	case "duplicate payment":
		return "You paid twice for the same booking, so we've sent the second payment back. Your booking is still confirmed."
	case "booking no longer available when payment arrived":
		return "Your payment came through after the place you were booking was no longer available, so the booking didn't go ahead and we've sent the money back."
	}
	return ""
}

// note links the PDF refund note (documents.go), empty for none.
func refundProcessedEmailHTML(rf postgres.Refund, b domain.Booking, note mail.Button) string {
	e := refundProcessedMail(liveEmailCopy, rf, b)
	e.Document = note
	return renderEmail(e)
}

func refundProcessedMail(src copySource, rf postgres.Refund, b domain.Booking) mail.Email {
	amount := refundAmountLabel(rf)
	c := copyOf(src, emailRefundProcessed, copyVars{"amount": amount})
	intro := c.P("intro")
	if line := refundReasonLine(rf.Reason); line != "" {
		intro = append(intro, line)
	}
	details := []mail.Detail{{Label: "Refund", Value: amount}}
	if b.ServiceName != "" {
		details = append(details, mail.Detail{Label: "Booking", Value: b.ServiceName})
	}
	if rf.BookingCode != "" {
		details = append(details, mail.Detail{Label: "Booking code", Value: rf.BookingCode})
	}
	return mail.Email{
		Preheader: c.T("preheader"),
		Title:     c.T("title"),
		Intro:     intro,
		Details:   details,
		Note:      c.T("note"),
		Footer:    c.T("footer"),
	}
}

// ---- T8: paid-content receipt ----

// applyPurchaseEvent records a gateway event for a one-off purchase and,
// the first time a paid-content purchase is paid, emails the buyer a
// receipt.
func (s *Server) applyPurchaseEvent(ctx context.Context, ev postgres.PurchaseEvent) (postgres.PurchaseOutcome, error) {
	out, err := s.Store.ApplyPurchaseEvent(ctx, ev)
	if err == nil && out.NewlyPaid && out.Purchase.Purpose == postgres.PurchaseContent {
		s.emailPurchaseReceipt(ctx, out.Purchase)
	}
	if err == nil && out.NewlyPaid && out.Purchase.Purpose == postgres.PurchaseVendorBoost {
		if b, berr := s.Store.BoostByID(ctx, out.Purchase.SubjectID); berr == nil {
			s.resyncVendorPlaceByID(ctx, b.VendorID)
		}
	}
	return out, err
}

func (s *Server) emailPurchaseReceipt(ctx context.Context, p postgres.Purchase) {
	me, err := s.Store.UserByID(ctx, p.UserID)
	if err != nil {
		log.Printf("email: purchase receipt, load user=%s purchase=%s: %v", p.UserID, p.ID, err)
		return
	}
	if noRealInbox(me.Email) {
		return
	}
	receipt := s.documentEmailLink("Download your receipt (PDF)", func() (postgres.Document, error) { return s.issuePurchaseReceipt(ctx, p) })
	_ = s.queueEmail(ctx, outEmail{Key: emailPurchaseReceipt, To: me.Email, ToUserID: me.ID,
		Subject: "Your " + brand.Name + " receipt", HTML: purchaseReceiptEmailHTML(p, s.gatewayLabel(p.Gateway), receipt),
		IdempotencyKey: emailPurchaseReceipt + ":" + p.ID})
}

// paidWith is the gateway's display name ("" to leave it out); receipt
// links the PDF receipt (documents.go), empty for none.
func purchaseReceiptEmailHTML(p postgres.Purchase, paidWith string, receipt mail.Button) string {
	e := purchaseReceiptMail(liveEmailCopy, p, paidWith)
	e.Document = receipt
	return renderEmail(e)
}

func purchaseReceiptMail(src copySource, p postgres.Purchase, paidWith string) mail.Email {
	item := strings.TrimPrefix(p.Description, brand.Name+": ")
	paidAt := p.CreatedAt
	if p.PaidAt != nil {
		paidAt = *p.PaidAt
	}
	amount := formatMoney(p.AmountMinor, p.Currency)
	details := []mail.Detail{
		{Label: "Item", Value: item},
		{Label: "Paid", Value: amount},
		{Label: "Date", Value: inSriLanka(paidAt).Format("Jan 2, 2006 · 3:04 PM")},
		{Label: "Receipt number", Value: p.ID},
	}
	if paidWith != "" {
		details = append(details, mail.Detail{Label: "Paid with", Value: paidWith})
	}
	c := copyOf(src, emailPurchaseReceipt, copyVars{"item": item})
	return mail.Email{
		Preheader: c.T("preheader"),
		Title:     c.T("title"),
		Intro:     c.P("intro"),
		Details:   details,
		Note:      c.T("note"),
		Footer:    c.T("footer"),
	}
}

// gatewayLabel is a payment gateway's name as travellers see it.
func (s *Server) gatewayLabel(name string) string {
	if s.Payments != nil {
		if gw, ok := s.Payments.Get(name); ok {
			return gw.DisplayName()
		}
	}
	return name
}

// ---- T9: account deleted ----

// emailAccountDeleted confirms to u's address that the account is gone.
// u is the account as it was just before the delete.
func (s *Server) emailAccountDeleted(ctx context.Context, u domain.User) {
	if noRealInbox(u.Email) {
		return
	}
	_ = s.queueEmail(ctx, outEmail{Key: emailAccountDeleted, To: u.Email, ToUserID: u.ID,
		Subject: "Your " + brand.Name + " account was deleted", HTML: accountDeletedEmailHTML(),
		IdempotencyKey: emailAccountDeleted + ":" + u.ID})
}

func accountDeletedEmailHTML() string { return renderEmail(accountDeletedMail(liveEmailCopy)) }

func accountDeletedMail(src copySource) mail.Email {
	c := copyOf(src, emailAccountDeleted, nil)
	return mail.Email{
		Preheader: c.T("preheader"),
		Title:     c.T("title"),
		Intro:     c.P("intro"),
		Note:      c.T("note"),
		Footer:    c.T("footer"),
	}
}
