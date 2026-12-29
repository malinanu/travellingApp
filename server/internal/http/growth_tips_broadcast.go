package httpapi

// Growth tips for vendors (email plan E16, V25).
//
// An admin with email_automation.manage writes the tips (a subject, a few
// paragraphs and an optional button) and can first send a test to their
// own address. Sending queues a broadcast; the worker's
// growth_tips_broadcasts pass fans it out to the owner of every approved
// business who switched Growth tips on in the vendor portal (it is off by
// default, so this is opt-in). Each email is keyed by broadcast and
// business, so a pass that stops halfway and runs again emails nobody
// twice. The email worker checks the owner's switch, the suppression list
// and the Email automations switch again just before sending.

import (
	"context"
	"fmt"
	"log"
	"net/http"
	"net/url"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/go-chi/chi/v5"

	"github.com/spotto/server/internal/brand"
	"github.com/spotto/server/internal/mail"
	"github.com/spotto/server/internal/store/postgres"
)

const (
	growthTipsPath          = "/admin/email-broadcasts/growth-tips"
	growthTipsSubjectMax    = 150
	growthTipsBodyMax       = 5000
	growthTipsButtonMax     = 40
	growthTipsURLMax        = 500
	growthTipsTaskInterval  = 2 * time.Minute
	growthTipsStaleAfter    = 30 * time.Minute // a pass longer than its timeout has died
	growthTipsBroadcastTask = "growth_tips_broadcasts"
)

func (s *Server) registerGrowthTipsRoutes(r chi.Router) {
	r.With(s.RequireAdminPermission(PermEmailAutomationView, PermEmailAutomationManage)).Get(growthTipsPath, s.handleAdminGrowthTips)
	r.With(s.RequireAdminPermission(PermEmailAutomationManage)).Post(growthTipsPath, s.handleAdminSendGrowthTips)
}

// growthTipsInput is what the admin page posts. Test sends it only to the
// signed-in admin.
type growthTipsInput struct {
	Subject     string `json:"subject"`
	Body        string `json:"body"`
	ButtonLabel string `json:"buttonLabel"`
	ButtonURL   string `json:"buttonUrl"`
	Test        bool   `json:"test"`
}

// validate trims the input and returns a message for the admin when it
// can't be sent.
func (in *growthTipsInput) validate() string {
	in.Subject = strings.TrimSpace(in.Subject)
	in.Body = strings.TrimSpace(strings.ReplaceAll(in.Body, "\r\n", "\n"))
	in.ButtonLabel = strings.TrimSpace(in.ButtonLabel)
	in.ButtonURL = strings.TrimSpace(in.ButtonURL)
	switch {
	case in.Subject == "":
		return "Add a subject."
	case strings.ContainsAny(in.Subject, "\r\n"):
		return "Keep the subject on one line."
	case utf8.RuneCountInString(in.Subject) > growthTipsSubjectMax:
		return fmt.Sprintf("Keep the subject under %d characters.", growthTipsSubjectMax)
	case in.Body == "":
		return "Add the tips."
	case utf8.RuneCountInString(in.Body) > growthTipsBodyMax:
		return fmt.Sprintf("Keep the tips under %d characters.", growthTipsBodyMax)
	case (in.ButtonLabel == "") != (in.ButtonURL == ""):
		return "A button needs both a label and a link."
	case utf8.RuneCountInString(in.ButtonLabel) > growthTipsButtonMax:
		return fmt.Sprintf("Keep the button label under %d characters.", growthTipsButtonMax)
	}
	if in.ButtonURL != "" {
		u, err := url.Parse(in.ButtonURL)
		if err != nil || u.Scheme != "https" || u.Host == "" || len(in.ButtonURL) > growthTipsURLMax {
			return "The button link must be a full https:// address."
		}
	}
	return ""
}

// growthTipsMail lays out one broadcast for one business.
func growthTipsMail(b postgres.TipBroadcast, business string) mail.Email {
	paras := copyParagraphs(b.Body)
	e := mail.Email{
		Title:  b.Subject,
		Intro:  paras,
		Footer: "You're receiving growth tips because you turned them on for " + business + " on " + brand.Name + ". Turn them off under Account > Notifications > Growth tips.",
	}
	if len(paras) > 0 {
		e.Preheader = truncateRunes(paras[0], 119)
	}
	if b.ButtonURL != "" {
		e.Button = mail.Button{Label: b.ButtonLabel, URL: b.ButtonURL}
	}
	return e
}

// handleAdminGrowthTips lists past broadcasts, how many owners would get
// one now, and whether the email is switched on.
func (s *Server) handleAdminGrowthTips(w http.ResponseWriter, r *http.Request) {
	list, err := s.Store.TipBroadcasts(r.Context(), 50)
	if err != nil {
		storeErr(w, err)
		return
	}
	recips, err := s.Store.GrowthTipRecipients(r.Context())
	if err != nil {
		storeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"broadcasts": list, "recipients": len(recips), "enabled": s.emailEnabled(r.Context(), emailVendorGrowthTips),
	})
}

// handleAdminSendGrowthTips sends a test to the admin, or queues the
// broadcast for every opted-in owner.
func (s *Server) handleAdminSendGrowthTips(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 64<<10)
	var in growthTipsInput
	if !readJSON(w, r, &in) {
		return
	}
	if msg := in.validate(); msg != "" {
		writeErr(w, http.StatusBadRequest, msg)
		return
	}
	admin := s.adminEmailFromContext(r.Context())
	if in.Test {
		if admin == "" {
			writeErr(w, http.StatusBadRequest, "Your account has no email address to send a test to.")
			return
		}
		b := postgres.TipBroadcast{Subject: in.Subject, Body: in.Body, ButtonLabel: in.ButtonLabel, ButtonURL: in.ButtonURL}
		err := s.queueEmail(r.Context(), outEmail{Key: emailVendorGrowthTips, To: admin,
			Subject: "[Test] " + in.Subject, HTML: renderEmail(growthTipsMail(b, sampleBusiness))})
		if err != nil {
			// queueEmail has logged the cause.
			writeErr(w, http.StatusServiceUnavailable, "The test couldn't be queued. Please try again in a minute.")
			return
		}
		s.logAdminAction(r.Context(), "email.growth_tips_test", "vendor_tip_broadcast", "", map[string]any{"subject": in.Subject, "to": admin})
		writeJSON(w, http.StatusOK, map[string]any{"test": true, "to": admin})
		return
	}
	if !s.emailEnabled(r.Context(), emailVendorGrowthTips) {
		writeErr(w, http.StatusConflict, "Growth tips emails are turned off on the Email automations page. Turn them on there first.")
		return
	}
	b, err := s.Store.CreateTipBroadcast(r.Context(), postgres.TipBroadcast{
		Subject: in.Subject, Body: in.Body, ButtonLabel: in.ButtonLabel, ButtonURL: in.ButtonURL, CreatedBy: admin,
	})
	if err != nil {
		storeErr(w, err)
		return
	}
	recips, err := s.Store.GrowthTipRecipients(r.Context())
	if err != nil {
		log.Printf("growth tips: count recipients for broadcast=%s (reported as 0): %v", b.ID, err)
	}
	s.logAdminAction(r.Context(), "email.growth_tips_broadcast", "vendor_tip_broadcast", b.ID,
		map[string]any{"subject": b.Subject, "recipients": len(recips)})
	writeJSON(w, http.StatusOK, map[string]any{"broadcast": b, "recipients": len(recips)})
}

// RunGrowthTipsBroadcasts sends every queued broadcast. Exported so tests
// can drive it.
func (s *Server) RunGrowthTipsBroadcasts(ctx context.Context) error {
	for ctx.Err() == nil {
		b, ok, err := s.Store.ClaimNextTipBroadcast(ctx, growthTipsStaleAfter)
		if err != nil {
			return fmt.Errorf("growth tips: claim next broadcast: %w", err)
		}
		if !ok {
			return nil
		}
		n, sendErr := s.sendGrowthTips(ctx, b)
		errText := ""
		if sendErr != nil {
			errText = sendErr.Error()
		}
		// Record the end even if the pass's context is ending.
		fctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
		err = s.Store.FinishTipBroadcast(fctx, b.ID, n, errText)
		cancel()
		if err != nil {
			return fmt.Errorf("growth tips: record end of broadcast=%s (%d queued): %w", b.ID, n, err)
		}
		if sendErr != nil {
			log.Printf("growth tips: broadcast=%s queued for %d owner(s) with errors: %v", b.ID, n, sendErr)
		} else {
			log.Printf("growth tips: broadcast=%s queued for %d owner(s)", b.ID, n)
		}
	}
	return ctx.Err()
}

func (s *Server) sendGrowthTips(ctx context.Context, b postgres.TipBroadcast) (int, error) {
	recips, err := s.Store.GrowthTipRecipients(ctx)
	if err != nil {
		return 0, fmt.Errorf("list recipients: %w", err)
	}
	n, failed := 0, 0
	var lastErr error
	for _, rc := range recips {
		if ctx.Err() != nil {
			return n, ctx.Err()
		}
		err := s.queueEmail(ctx, outEmail{Key: emailVendorGrowthTips, To: rc.Email, ToUserID: rc.UserID,
			Subject:        b.Subject,
			HTML:           renderEmail(growthTipsMail(b, rc.VendorName)),
			IdempotencyKey: emailVendorGrowthTips + ":" + b.ID + ":" + rc.VendorID})
		if err != nil {
			failed++
			lastErr = err
			continue
		}
		n++
	}
	if failed > 0 {
		return n, fmt.Errorf("%d of %d emails couldn't be queued: %w", failed, len(recips), lastErr)
	}
	return n, nil
}
