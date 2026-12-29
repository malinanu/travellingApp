package httpapi

// Email broadcast composer (email plan E14, ClickUp "Broadcast composer
// with segments, scheduling and stats").
//
// An admin writes an announcement or newsletter from the template blocks
// (subject, inbox preview, heading, paragraphs, one button, small print),
// picks one opt-in audience, previews it, sends a test to their own
// address, then sends it now or schedules it.
//
// Audiences (domain.AudienceSegment) only ever hold people who opted in:
// travellers with "News and offers" on, vendor owners with "Growth tips"
// on, and confirmed newsletter subscribers. Suppressed addresses are left
// out. Filters narrow that: travellers by trip area, home country,
// interest or last active; vendors by plan, category or status.
//
// Sending: starting a broadcast (send now, or the scheduler when its time
// comes) snapshots the audience into email_broadcast_recipients. The
// worker's email_broadcasts task then queues the recipients through the
// normal email pipeline (email_messages + email.message jobs), spaced out
// at BROADCAST_SEND_PER_MINUTE on a per-broadcast send clock, at the
// lowest job priority. The worker still checks suppression and opt-outs at
// send time. Broadcast mail is the marketing category, so it goes from
// EMAIL_MARKETING_FROM (the marketing subdomain) when that is set.
//
// Unsubscribing: every broadcast email carries its own signed
// List-Unsubscribe link (RFC 8058) and footer link to
// /unsubscribe/broadcast, naming the broadcast and the recipient. Using it
// turns off the person's News and offers (traveller), Growth tips
// (vendor) or newsletter subscription, and is counted against that
// broadcast. Stats per broadcast come from the email log.

import (
	"context"
	"crypto/hmac"
	"encoding/base64"
	"errors"
	"fmt"
	"html/template"
	"log"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/go-chi/chi/v5"

	"github.com/spotto/server/internal/auth"
	"github.com/spotto/server/internal/brand"
	"github.com/spotto/server/internal/domain"
	"github.com/spotto/server/internal/mail"
	"github.com/spotto/server/internal/store/postgres"
)

const (
	PermBroadcastView = "email_broadcasts.view"
	PermBroadcastSend = "email_broadcasts.send"

	emailBroadcastTraveller  = "broadcast.traveller"
	emailBroadcastVendor     = "broadcast.vendor"
	emailBroadcastNewsletter = "broadcast.newsletter"
	emailBroadcastTest       = "broadcast.test"

	broadcastUnsubscribePath = "/unsubscribe/broadcast"
	broadcastTokenVersion    = "b1"
	broadcastIdemPrefix      = "broadcast:"
	broadcastTaskName        = "email_broadcasts"

	// broadcastLookahead is how far ahead of now each pass queues on the
	// send clock; longer than the task's interval so sending never stalls.
	broadcastLookahead = 3 * time.Minute
	broadcastTick      = time.Minute

	// Field lengths (what fits an inbox and the layout, not a business limit).
	broadcastSubjectMax   = 150
	broadcastPreheaderMax = 200
	broadcastTitleMax     = 150
	broadcastBodyMax      = 10000
	broadcastButtonMax    = 40
	broadcastURLMax       = 500
	broadcastNoteMax      = 500
	broadcastFilterMax    = 100 // values per filter
)

// broadcastConfig is the composer's tunables, from the environment.
type broadcastConfig struct {
	// PerMinute (BROADCAST_SEND_PER_MINUTE, default 100) is the pace one
	// broadcast is handed to the provider at. Resend's default limit is 2
	// requests a second for everything, so the default leaves room for
	// transactional email.
	PerMinute int
	// MaxScheduleDays (BROADCAST_MAX_SCHEDULE_DAYS, default 60) is how far
	// ahead a broadcast can be scheduled.
	MaxScheduleDays int
	// MaxBatch (BROADCAST_MAX_BATCH, default 1000) caps the emails queued
	// in one pass, so one transaction stays small.
	MaxBatch int
	// VerifiedOnly (BROADCAST_VERIFIED_ONLY, default false) leaves out
	// travellers who never confirmed their email. Accounts from before
	// email verification all count as unconfirmed, so it starts off.
	VerifiedOnly bool
	// MarketingFrom (EMAIL_MARKETING_FROM) is the From for marketing email,
	// e.g. "Spotto <news@news.spotto.app>", so a campaign can't hurt the
	// transactional domain's reputation. Empty uses EMAIL_FROM.
	MarketingFrom string
}

func broadcastConfigFromEnv(get func(string) string) broadcastConfig {
	num := func(key string, def, lo, hi int) int {
		if n, err := strconv.Atoi(strings.TrimSpace(get(key))); err == nil && n >= lo && n <= hi {
			return n
		}
		return def
	}
	verified, _ := strconv.ParseBool(strings.TrimSpace(get("BROADCAST_VERIFIED_ONLY")))
	return broadcastConfig{
		PerMinute:       num("BROADCAST_SEND_PER_MINUTE", 100, 1, 6000),
		MaxScheduleDays: num("BROADCAST_MAX_SCHEDULE_DAYS", 60, 1, 365),
		MaxBatch:        num("BROADCAST_MAX_BATCH", 1000, 10, 20000),
		VerifiedOnly:    verified,
		MarketingFrom:   strings.TrimSpace(get("EMAIL_MARKETING_FROM")),
	}
}

func (s *Server) broadcastConfig() broadcastConfig { return broadcastConfigFromEnv(os.Getenv) }

func init() {
	for _, k := range []emailKind{
		{emailBroadcastTraveller, postgres.EmailMarketing, "traveller", "Admin broadcast to travellers with News and offers on"},
		{emailBroadcastVendor, postgres.EmailMarketing, "vendor", "Admin broadcast to vendor owners with Growth tips on"},
		{emailBroadcastNewsletter, postgres.EmailMarketing, "subscriber", "Newsletter to confirmed website subscribers"},
		{emailBroadcastTest, postgres.EmailTransactional, "admin", "Test send from the broadcast composer"},
	} {
		emailCatalog = append(emailCatalog, k)
		emailCatalogByKey[k.Key] = k
	}
	MasterCommandCenterFeatures = append(MasterCommandCenterFeatures, domain.CommandCenterFeature{
		ID:          "email_broadcasts",
		Name:        "Email Broadcasts",
		Description: "Write announcements and newsletters, pick an opt-in audience, test, schedule and see delivery and unsubscribe stats.",
		Category:    "operations",
		Icon:        "Mail",
		SubPermissions: []domain.CommandCenterPermission{
			{ID: PermBroadcastView, FeatureID: "email_broadcasts", Name: "View broadcasts", Description: "See broadcasts, their audiences and stats, and preview them", Risk: "low"},
			{ID: PermBroadcastSend, FeatureID: "email_broadcasts", Name: "Write & send broadcasts", Description: "Write, test, schedule, send and stop broadcasts to travellers, vendors and newsletter subscribers", Risk: "high"},
		},
	})
	taskIntervalBounds[broadcastTaskName] = intervalBounds{30 * time.Second, 2 * time.Minute} // default 1m; must stay under broadcastLookahead
}

func isBroadcastKey(key string) bool { return strings.HasPrefix(key, "broadcast.") }

// broadcastEmailKey is the catalogue key for an audience's mail.
func broadcastEmailKey(kind string) string {
	switch kind {
	case domain.AudienceVendors:
		return emailBroadcastVendor
	case domain.AudienceNewsletter:
		return emailBroadcastNewsletter
	}
	return emailBroadcastTraveller
}

// broadcastTopic is the user switch a broadcast's unsubscribe turns off
// ("" for newsletter subscribers, who have no account).
func broadcastTopic(kind string) string {
	switch kind {
	case domain.AudienceTravellers:
		return topicMarketing
	case domain.AudienceVendors:
		return topicGrowthTips
	}
	return ""
}

// broadcastFooter says why the person got it.
func broadcastFooter(kind string) string {
	switch kind {
	case domain.AudienceVendors:
		return "You're getting this because Growth tips is on for your " + brand.Name + " business account."
	case domain.AudienceNewsletter:
		return "You're getting this because you signed up for the " + brand.Name + " newsletter."
	}
	return "You're getting this because News and offers is on in your " + brand.Name + " account."
}

// ---- the draft ----

type broadcastInput struct {
	Subject     string                 `json:"subject"`
	Preheader   string                 `json:"preheader"`
	Title       string                 `json:"title"`
	Body        string                 `json:"body"`
	ButtonLabel string                 `json:"buttonLabel"`
	ButtonURL   string                 `json:"buttonUrl"`
	Note        string                 `json:"note"`
	Audience    domain.AudienceSegment `json:"audience"`
}

var (
	broadcastSlugRe      = regexp.MustCompile(`^[A-Za-z0-9_\-]{1,40}$`)
	broadcastParagraphRe = regexp.MustCompile(`\n\s*\n`)
)

// normalize trims and checks the draft, returning a message for the admin
// when something is off.
func (in *broadcastInput) normalize() string {
	for _, f := range []*string{&in.Subject, &in.Preheader, &in.Title, &in.ButtonLabel, &in.ButtonURL, &in.Note} {
		*f = strings.Join(strings.Fields(*f), " ") // one line each
	}
	in.Body = strings.TrimSpace(strings.ReplaceAll(in.Body, "\r\n", "\n"))
	runes := utf8.RuneCountInString
	switch {
	case in.Subject == "":
		return "Add a subject."
	case runes(in.Subject) > broadcastSubjectMax:
		return fmt.Sprintf("Keep the subject to %d characters.", broadcastSubjectMax)
	case runes(in.Preheader) > broadcastPreheaderMax:
		return fmt.Sprintf("Keep the inbox preview to %d characters.", broadcastPreheaderMax)
	case runes(in.Title) > broadcastTitleMax:
		return fmt.Sprintf("Keep the heading to %d characters.", broadcastTitleMax)
	case in.Body == "":
		return "Add the main text."
	case runes(in.Body) > broadcastBodyMax:
		return fmt.Sprintf("Keep the main text to %d characters.", broadcastBodyMax)
	case runes(in.Note) > broadcastNoteMax:
		return fmt.Sprintf("Keep the small print to %d characters.", broadcastNoteMax)
	case (in.ButtonLabel == "") != (in.ButtonURL == ""):
		return "A button needs both a label and a link, or leave both empty."
	case runes(in.ButtonLabel) > broadcastButtonMax:
		return fmt.Sprintf("Keep the button label to %d characters.", broadcastButtonMax)
	}
	if in.ButtonURL != "" {
		u, err := url.Parse(in.ButtonURL)
		if err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil || len(in.ButtonURL) > broadcastURLMax {
			return "The button link must be a full https:// web address."
		}
	}
	return normalizeSegment(&in.Audience)
}

// cleanList trims, drops empties and repeats, and caps a filter list.
func cleanList(in []string, valid func(string) bool) ([]string, bool) {
	seen := map[string]bool{}
	out := []string{}
	for _, v := range in {
		v = strings.TrimSpace(v)
		if v == "" || seen[v] {
			continue
		}
		if len(v) > 80 || (valid != nil && !valid(v)) {
			return nil, false
		}
		seen[v] = true
		out = append(out, v)
	}
	if len(out) > broadcastFilterMax {
		return nil, false
	}
	if len(out) == 0 {
		return nil, true
	}
	return out, true
}

func validVendorStatus(v string) bool {
	switch domain.VendorStatus(v) {
	case domain.VendorPending, domain.VendorApproved, domain.VendorRejected, domain.VendorEdits, domain.VendorSuspended:
		return true
	}
	return false
}

// normalizeSegment checks an audience and drops filters that don't apply
// to its kind.
func normalizeSegment(a *domain.AudienceSegment) string {
	bad := "One of the audience filters has a value that isn't allowed."
	var ok bool
	switch a.Kind {
	case domain.AudienceTravellers:
		if a.Areas, ok = cleanList(a.Areas, broadcastSlugRe.MatchString); !ok {
			return bad
		}
		if a.Countries, ok = cleanList(a.Countries, nil); !ok {
			return bad
		}
		if a.Interests, ok = cleanList(a.Interests, nil); !ok {
			return bad
		}
		if a.LastActiveDays < 0 || a.LastActiveDays > 365 {
			return "Active within must be between 0 (everyone) and 365 days."
		}
		a.Plans, a.Categories, a.Statuses = nil, nil, nil
	case domain.AudienceVendors:
		if a.Plans, ok = cleanList(a.Plans, broadcastSlugRe.MatchString); !ok {
			return bad
		}
		if a.Categories, ok = cleanList(a.Categories, nil); !ok {
			return bad
		}
		if a.Statuses, ok = cleanList(a.Statuses, validVendorStatus); !ok {
			return bad
		}
		a.Areas, a.Countries, a.Interests, a.LastActiveDays = nil, nil, nil, 0
	case domain.AudienceNewsletter:
		*a = domain.AudienceSegment{Kind: domain.AudienceNewsletter}
	default:
		return "Pick who gets it: travellers, vendors or newsletter subscribers."
	}
	return ""
}

func (in broadcastInput) broadcast() domain.EmailBroadcast {
	return domain.EmailBroadcast{
		Subject: in.Subject, Preheader: in.Preheader, Title: in.Title, Body: in.Body,
		ButtonLabel: in.ButtonLabel, ButtonURL: in.ButtonURL, Note: in.Note, Audience: in.Audience,
	}
}

// broadcastParagraphs splits the main text on blank lines.
func broadcastParagraphs(body string) []string {
	var out []string
	for _, p := range broadcastParagraphRe.Split(body, -1) {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}

// broadcastMail lays a broadcast out with the branded template. The
// heading falls back to the subject.
func broadcastMail(b domain.EmailBroadcast) mail.Email {
	title := b.Title
	if title == "" {
		title = b.Subject
	}
	return mail.Email{
		Preheader: b.Preheader,
		Title:     title,
		Intro:     broadcastParagraphs(b.Body),
		Button:    mail.Button{Label: b.ButtonLabel, URL: b.ButtonURL},
		Note:      b.Note,
		Footer:    broadcastFooter(b.Audience.Kind),
	}
}

// ---- unsubscribe tokens ----

func (s *Server) broadcastKey() []byte { return s.Tokens.DeriveKey("email-broadcast-unsubscribe") }

func signBroadcastToken(key []byte, broadcastID, recipientKey string) string {
	payload := broadcastTokenVersion + "|" + broadcastID + "|" + recipientKey
	enc := base64.RawURLEncoding
	return enc.EncodeToString([]byte(payload)) + "." + enc.EncodeToString(unsubscribeMAC(key, payload))
}

func parseBroadcastToken(key []byte, token string) (broadcastID, recipientKey string, err error) {
	if len(key) == 0 || len(token) > 512 {
		return "", "", errBadUnsubscribeToken
	}
	p, sig, ok := strings.Cut(strings.TrimSpace(token), ".")
	if !ok {
		return "", "", errBadUnsubscribeToken
	}
	enc := base64.RawURLEncoding
	raw, err1 := enc.DecodeString(p)
	mac, err2 := enc.DecodeString(sig)
	if err1 != nil || err2 != nil || !hmac.Equal(mac, unsubscribeMAC(key, string(raw))) {
		return "", "", errBadUnsubscribeToken
	}
	parts := strings.Split(string(raw), "|")
	if len(parts) != 3 || parts[0] != broadcastTokenVersion || parts[1] == "" || !validRecipientKey(parts[2]) {
		return "", "", errBadUnsubscribeToken
	}
	return parts[1], parts[2], nil
}

func validRecipientKey(k string) bool {
	return len(k) > 2 && (strings.HasPrefix(k, "u:") || strings.HasPrefix(k, "l:"))
}

// broadcastUnsubscribeReady reports whether broadcast mail can carry a
// working unsubscribe link: a signing key and a public https API URL.
// Broadcasts don't start without one.
func (s *Server) broadcastUnsubscribeReady() bool {
	return len(s.broadcastKey()) > 0 && strings.HasPrefix(s.PublicAPIURL, "https://")
}

func (s *Server) broadcastUnsubscribeURL(broadcastID, recipientKey string) string {
	if !s.broadcastUnsubscribeReady() {
		return ""
	}
	return strings.TrimRight(s.PublicAPIURL, "/") + broadcastUnsubscribePath + "?token=" +
		url.QueryEscape(signBroadcastToken(s.broadcastKey(), broadcastID, recipientKey))
}

// broadcastIdemKey ties a logged email to its broadcast and recipient;
// applyBroadcastMessage reads it back at send time.
func broadcastIdemKey(broadcastID, recipientKey string) string {
	return broadcastIdemPrefix + broadcastID + ":" + recipientKey
}

func parseBroadcastIdemKey(k string) (broadcastID, recipientKey string, ok bool) {
	rest, found := strings.CutPrefix(k, broadcastIdemPrefix)
	if !found {
		return "", "", false
	}
	broadcastID, recipientKey, ok = strings.Cut(rest, ":")
	return broadcastID, recipientKey, ok && broadcastID != "" && validRecipientKey(recipientKey)
}

// applyBroadcastMessage finishes a broadcast email for the provider:
// marketing mail goes from EMAIL_MARKETING_FROM, and broadcast mail gets
// its own one-click unsubscribe link in place of the generic one, so the
// opt-out is counted against the broadcast. outgoingEmail calls it.
func (s *Server) applyBroadcastMessage(msg *mail.Message, e postgres.NewEmail) {
	if e.Category == postgres.EmailMarketing || isBroadcastKey(e.Key) {
		if from := s.broadcastConfig().MarketingFrom; from != "" {
			msg.From = from
		}
	}
	bid, rkey, ok := parseBroadcastIdemKey(e.IdempotencyKey)
	if !ok || !isBroadcastKey(e.Key) {
		return
	}
	link := s.broadcastUnsubscribeURL(bid, rkey)
	if link == "" {
		return
	}
	value := "<" + link + ">"
	if to := strings.TrimSpace(s.UnsubscribeMailto); to != "" && strings.Contains(to, "@") && !strings.ContainsAny(to, "<>,\r\n ") {
		value += ", <mailto:" + to + "?subject=unsubscribe>"
	}
	if msg.Headers == nil {
		msg.Headers = map[string]string{}
	}
	msg.Headers["List-Unsubscribe"] = value
	msg.Headers["List-Unsubscribe-Post"] = "List-Unsubscribe=One-Click"
}

// broadcastFooterLinks are the visible links at the bottom of one
// recipient's email.
func (s *Server) broadcastFooterLinks(b domain.EmailBroadcast, rec domain.BroadcastRecipient) []mail.Button {
	link := s.broadcastUnsubscribeURL(b.ID, rec.Key)
	if link == "" {
		return nil
	}
	links := []mail.Button{{Label: "Unsubscribe from these emails", URL: link}}
	if topic := broadcastTopic(b.Audience.Kind); topic != "" && rec.UserID != "" {
		if key := s.unsubscribeKey(); len(key) > 0 {
			links = append(links, mail.Button{Label: "Email preferences", URL: strings.TrimRight(s.PublicAPIURL, "/") +
				emailPreferencesPath + "?token=" + url.QueryEscape(signUnsubscribeToken(key, rec.UserID, topic))})
		}
	}
	return links
}

// broadcastEmail builds one recipient's email from the rendered body.
func (s *Server) broadcastEmail(b domain.EmailBroadcast, body string, rec domain.BroadcastRecipient) postgres.NewEmail {
	html := mail.InsertFooterLinks(body, s.broadcastFooterLinks(b, rec))
	return postgres.NewEmail{
		Key: broadcastEmailKey(b.Audience.Kind), Category: postgres.EmailMarketing,
		To: rec.Address, ToUserID: rec.UserID, Subject: b.Subject,
		HTML: html, Text: mail.HTMLToText(html), IdempotencyKey: broadcastIdemKey(b.ID, rec.Key),
	}
}

// ---- sending (worker) ----

// runEmailBroadcasts is the email_broadcasts scheduled task: start the
// broadcasts whose time has come, then queue the next stretch of each one
// that is sending.
func (s *Server) runEmailBroadcasts(ctx context.Context) error {
	_, err := s.RunEmailBroadcasts(ctx, time.Now())
	return err
}

// RunEmailBroadcasts does one pass and returns how many emails it queued.
// Safe to run from several workers: starting and queueing are claimed in
// the database.
func (s *Server) RunEmailBroadcasts(ctx context.Context, now time.Time) (int, error) {
	cfg := s.broadcastConfig()
	due, err := s.Store.DueEmailBroadcasts(ctx, now)
	if err != nil {
		return 0, fmt.Errorf("broadcasts: due: %w", err)
	}
	for _, id := range due {
		n, err := s.Store.StartEmailBroadcast(ctx, id, domain.BroadcastScheduled, now, cfg.VerifiedOnly)
		switch {
		case errors.Is(err, postgres.ErrBroadcastState) || errors.Is(err, postgres.ErrNotFound):
			// Unscheduled meanwhile, or another worker started it.
		case err != nil:
			log.Printf("broadcasts: start broadcast_id=%s: %v", id, err)
		default:
			log.Printf("broadcasts: started broadcast_id=%s for %d recipients", id, n)
		}
	}
	sending, err := s.Store.SendingEmailBroadcasts(ctx)
	if err != nil {
		return 0, fmt.Errorf("broadcasts: sending: %w", err)
	}
	spacing := time.Minute / time.Duration(cfg.PerMinute)
	total := 0
	var firstErr error
	for _, id := range sending {
		n, err := s.queueBroadcastBatch(ctx, id, now, spacing, cfg.MaxBatch)
		total += n
		if err != nil {
			log.Printf("broadcasts: queue batch for broadcast_id=%s: %v", id, err)
			if firstErr == nil {
				firstErr = err
			}
		}
	}
	return total, firstErr
}

func (s *Server) queueBroadcastBatch(ctx context.Context, id string, now time.Time, spacing time.Duration, maxBatch int) (int, error) {
	b, err := s.Store.EmailBroadcast(ctx, id)
	if err != nil {
		return 0, fmt.Errorf("load broadcast: %w", err)
	}
	body, err := mail.Render(broadcastMail(b))
	if err != nil {
		return 0, fmt.Errorf("render broadcast email: %w", err)
	}
	n, more, err := s.Store.QueueBroadcastBatch(ctx, id, now, spacing, broadcastLookahead, maxBatch,
		func(rec domain.BroadcastRecipient) postgres.NewEmail { return s.broadcastEmail(b, body, rec) })
	if err != nil {
		return n, fmt.Errorf("queue recipients (%d queued before the failure): %w", n, err)
	}
	if !more {
		if done, err := s.Store.FinishEmailBroadcastIfDone(ctx, id); err != nil {
			return n, fmt.Errorf("mark broadcast finished: %w", err)
		} else if done {
			log.Printf("broadcasts: broadcast_id=%s fully queued", id)
		}
	}
	return n, nil
}

// ---- admin API ----

func (s *Server) registerBroadcastAdminRoutes(r chi.Router) {
	r.Group(func(r chi.Router) {
		r.Use(s.RequireAdminPermission(PermBroadcastView, PermBroadcastSend))
		r.Get("/admin/email-broadcasts", s.handleAdminBroadcasts)
		r.Get("/admin/email-broadcasts/options", s.handleAdminBroadcastOptions)
		r.Post("/admin/email-broadcasts/audience", s.handleAdminBroadcastAudience)
		r.Post("/admin/email-broadcasts/preview", s.handleAdminBroadcastPreview)
	})
	r.Group(func(r chi.Router) {
		r.Use(s.RequireAdminPermission(PermBroadcastSend))
		r.Post("/admin/email-broadcasts", s.handleAdminCreateBroadcast)
		r.Put("/admin/email-broadcasts/{id}", s.handleAdminUpdateBroadcast)
		r.Post("/admin/email-broadcasts/{id}/test", s.handleAdminTestBroadcast)
		r.Post("/admin/email-broadcasts/{id}/send", s.handleAdminSendBroadcast)
		r.Post("/admin/email-broadcasts/{id}/schedule", s.handleAdminScheduleBroadcast)
		r.Post("/admin/email-broadcasts/{id}/cancel", s.handleAdminCancelBroadcast)
	})
}

func broadcastStoreErr(w http.ResponseWriter, err error) {
	if errors.Is(err, postgres.ErrBroadcastState) {
		writeErr(w, http.StatusConflict, "This broadcast has already been sent, scheduled or cancelled, so it can't do that now.")
		return
	}
	storeErr(w, err)
}

// broadcastBlocker says why broadcasts can't go out on this server, or "".
func (s *Server) broadcastBlocker() string {
	switch {
	case s.Mail == nil || !s.Mail.Enabled():
		return "No email provider is set up on this server, so broadcasts can be drafted but not sent."
	case !s.broadcastUnsubscribeReady():
		// The missing setting is PUBLIC_API_URL (an https:// address); the
		// admin panel is told what's missing, not which variable.
		return "Broadcasts can't be sent yet: the server's public https address for unsubscribe links isn't set up."
	}
	return ""
}

func (s *Server) handleAdminBroadcasts(w http.ResponseWriter, r *http.Request) {
	list, err := s.Store.EmailBroadcasts(r.Context(), 100)
	if err != nil {
		storeErr(w, err)
		return
	}
	cfg := s.broadcastConfig()
	blocker := s.broadcastBlocker()
	writeJSON(w, http.StatusOK, map[string]any{
		"broadcasts":      list,
		"configured":      blocker == "",
		"blocker":         blocker,
		"perMinute":       cfg.PerMinute,
		"maxScheduleDays": cfg.MaxScheduleDays,
		"limits": map[string]int{
			"subject": broadcastSubjectMax, "preheader": broadcastPreheaderMax, "title": broadcastTitleMax,
			"body": broadcastBodyMax, "buttonLabel": broadcastButtonMax, "note": broadcastNoteMax,
		},
	})
}

func (s *Server) handleAdminBroadcastOptions(w http.ResponseWriter, r *http.Request) {
	opts, err := s.Store.BroadcastAudienceOptions(r.Context())
	if err != nil {
		storeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, opts)
}

func (s *Server) handleAdminBroadcastAudience(w http.ResponseWriter, r *http.Request) {
	var seg domain.AudienceSegment
	if !readJSON(w, r, &seg) {
		return
	}
	if msg := normalizeSegment(&seg); msg != "" {
		writeErr(w, http.StatusBadRequest, msg)
		return
	}
	n, err := s.Store.BroadcastAudienceSize(r.Context(), seg, s.broadcastConfig().VerifiedOnly)
	if err != nil {
		storeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]int{"recipients": n})
}

// handleAdminBroadcastPreview renders a draft (saved or not) as a
// recipient would see it, with example footer links.
func (s *Server) handleAdminBroadcastPreview(w http.ResponseWriter, r *http.Request) {
	var in broadcastInput
	if !readJSON(w, r, &in) {
		return
	}
	if msg := in.normalize(); msg != "" {
		writeErr(w, http.StatusBadRequest, msg)
		return
	}
	html, err := broadcastPreviewHTML(in.broadcast())
	if err != nil {
		writeInternalErr(w, err, "render broadcast preview")
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"subject": in.Subject, "html": html, "text": mail.HTMLToText(html)})
}

// broadcastPreviewHTML is the email with placeholder footer links, for
// previews and test sends.
func broadcastPreviewHTML(b domain.EmailBroadcast) (string, error) {
	body, err := mail.Render(broadcastMail(b))
	if err != nil {
		return "", err
	}
	links := []mail.Button{{Label: "Unsubscribe from these emails", URL: "#unsubscribe"}}
	if broadcastTopic(b.Audience.Kind) != "" {
		links = append(links, mail.Button{Label: "Email preferences", URL: "#preferences"})
	}
	return mail.InsertFooterLinks(body, links), nil
}

func (s *Server) handleAdminCreateBroadcast(w http.ResponseWriter, r *http.Request) {
	var in broadcastInput
	if !readJSON(w, r, &in) {
		return
	}
	if msg := in.normalize(); msg != "" {
		writeErr(w, http.StatusBadRequest, msg)
		return
	}
	b := in.broadcast()
	b.ID = newID("bc_")
	if c := auth.FromContext(r.Context()); c != nil {
		b.CreatedBy = c.Subject
	}
	if err := s.Store.CreateEmailBroadcast(r.Context(), b); err != nil {
		storeErr(w, err)
		return
	}
	s.logAdminAction(r.Context(), "email_broadcast.create", "email_broadcast", b.ID, map[string]any{"subject": b.Subject, "audience": b.Audience})
	s.writeBroadcast(w, r, b.ID, http.StatusCreated)
}

func (s *Server) handleAdminUpdateBroadcast(w http.ResponseWriter, r *http.Request) {
	var in broadcastInput
	if !readJSON(w, r, &in) {
		return
	}
	if msg := in.normalize(); msg != "" {
		writeErr(w, http.StatusBadRequest, msg)
		return
	}
	b := in.broadcast()
	b.ID = chi.URLParam(r, "id")
	before, err := s.Store.EmailBroadcast(r.Context(), b.ID)
	if err != nil {
		storeErr(w, err)
		return
	}
	if err := s.Store.UpdateEmailBroadcastDraft(r.Context(), b); err != nil {
		broadcastStoreErr(w, err)
		return
	}
	s.logAdminAction(r.Context(), "email_broadcast.update", "email_broadcast", b.ID, map[string]any{
		"before": map[string]any{"subject": before.Subject, "body": before.Body, "audience": before.Audience},
		"after":  map[string]any{"subject": b.Subject, "body": b.Body, "audience": b.Audience},
	})
	s.writeBroadcast(w, r, b.ID, http.StatusOK)
}

func (s *Server) writeBroadcast(w http.ResponseWriter, r *http.Request, id string, status int) {
	b, err := s.Store.EmailBroadcast(r.Context(), id)
	if err != nil {
		storeErr(w, err)
		return
	}
	writeJSON(w, status, b)
}

// handleAdminTestBroadcast sends the saved draft to the admin's own
// address, marked [Test]. It shares the template manager's hourly cap.
func (s *Server) handleAdminTestBroadcast(w http.ResponseWriter, r *http.Request) {
	c := auth.FromContext(r.Context())
	if c == nil {
		writeErr(w, http.StatusForbidden, "You don't have permission to do this.")
		return
	}
	b, err := s.Store.EmailBroadcast(r.Context(), chi.URLParam(r, "id"))
	if err != nil {
		storeErr(w, err)
		return
	}
	me, err := s.Store.UserByID(r.Context(), c.Subject)
	if err != nil {
		storeErr(w, err)
		return
	}
	if strings.TrimSpace(me.Email) == "" {
		writeErr(w, http.StatusConflict, "Your account has no email address to send the test to.")
		return
	}
	if s.emailTestLimit != nil && !s.emailTestLimit.allowInc(c.Subject) {
		writeErr(w, http.StatusTooManyRequests, "You've sent a lot of test emails this hour. Try again later.")
		return
	}
	html, err := broadcastPreviewHTML(b)
	if err != nil {
		writeInternalErr(w, err, "render broadcast test email "+b.ID)
		return
	}
	err = s.sendEmailNow(r.Context(), outEmail{Key: emailBroadcastTest, To: me.Email, ToUserID: me.ID,
		Subject: "[Test] " + b.Subject, HTML: html})
	switch {
	case errors.Is(err, mail.ErrNotConfigured):
		writeErr(w, http.StatusServiceUnavailable, "No email provider is set up, so nothing was sent. The preview shows what it would look like.")
		return
	case errors.Is(err, errEmailSuppressed):
		writeErr(w, http.StatusConflict, "Your address is on the suppression list, so the test wasn't sent.")
		return
	case err != nil:
		log.Printf("broadcasts: test send broadcast_id=%s to user=%s: %v", b.ID, me.ID, err)
		writeErr(w, http.StatusBadGateway, "The test email couldn't be sent. Try again in a minute.")
		return
	}
	s.logAdminAction(r.Context(), "email_broadcast.test_send", "email_broadcast", b.ID, map[string]string{"to": me.Email})
	writeJSON(w, http.StatusOK, map[string]string{"sentTo": me.Email})
}

// handleAdminSendBroadcast starts a draft now: the audience is taken as
// it is this moment, and the worker starts handing emails to the provider
// within a minute. The admin has to confirm.
func (s *Server) handleAdminSendBroadcast(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Confirm bool `json:"confirm"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	if !req.Confirm {
		writeErr(w, http.StatusBadRequest, "Confirm the send first.")
		return
	}
	if msg := s.broadcastBlocker(); msg != "" {
		writeErr(w, http.StatusServiceUnavailable, msg)
		return
	}
	id := chi.URLParam(r, "id")
	n, err := s.Store.StartEmailBroadcast(r.Context(), id, domain.BroadcastDraft, time.Now(), s.broadcastConfig().VerifiedOnly)
	if err != nil {
		broadcastStoreErr(w, err)
		return
	}
	s.logAdminAction(r.Context(), "email_broadcast.send", "email_broadcast", id, map[string]int{"recipients": n})
	s.writeBroadcast(w, r, id, http.StatusAccepted)
}

func (s *Server) handleAdminScheduleBroadcast(w http.ResponseWriter, r *http.Request) {
	var req struct {
		SendAt time.Time `json:"sendAt"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	if msg := s.broadcastBlocker(); msg != "" {
		writeErr(w, http.StatusServiceUnavailable, msg)
		return
	}
	now := time.Now()
	maxDays := s.broadcastConfig().MaxScheduleDays
	if req.SendAt.Before(now.Add(time.Minute)) {
		writeErr(w, http.StatusBadRequest, "Pick a time at least a minute from now, or use Send now.")
		return
	}
	if req.SendAt.After(now.AddDate(0, 0, maxDays)) {
		writeErr(w, http.StatusBadRequest, fmt.Sprintf("Schedule up to %d days ahead.", maxDays))
		return
	}
	id := chi.URLParam(r, "id")
	if err := s.Store.ScheduleEmailBroadcast(r.Context(), id, req.SendAt); err != nil {
		broadcastStoreErr(w, err)
		return
	}
	s.logAdminAction(r.Context(), "email_broadcast.schedule", "email_broadcast", id, map[string]any{"sendAt": req.SendAt})
	s.writeBroadcast(w, r, id, http.StatusOK)
}

// handleAdminCancelBroadcast unschedules (back to draft), cancels a
// draft, or stops one that is sending.
func (s *Server) handleAdminCancelBroadcast(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	status, err := s.Store.CancelEmailBroadcast(r.Context(), id)
	if err != nil {
		broadcastStoreErr(w, err)
		return
	}
	s.logAdminAction(r.Context(), "email_broadcast.cancel", "email_broadcast", id, map[string]string{"status": status})
	s.writeBroadcast(w, r, id, http.StatusOK)
}

// ---- unsubscribe page ----

func (s *Server) registerBroadcastPublicRoutes(r chi.Router) {
	r.Get(broadcastUnsubscribePath, s.handleBroadcastUnsubscribe)
	r.Post(broadcastUnsubscribePath, s.handleBroadcastUnsubscribe)
}

type broadcastUnsubscribeData struct {
	Token  string
	What   string
	Error  string
	Done   bool
	Undone bool
	Prefs  template.HTML
}

// handleBroadcastUnsubscribe serves a broadcast's unsubscribe link. Like
// /unsubscribe/one-click, a POST (a mail client's one-click, or the page's
// button) unsubscribes and a GET only shows the button, so link scanners
// can't unsubscribe anyone. action=resubscribe is the Undo button.
func (s *Server) handleBroadcastUnsubscribe(w http.ResponseWriter, r *http.Request) {
	token := r.URL.Query().Get("token")
	if r.Method == http.MethodPost {
		r.Body = http.MaxBytesReader(w, r.Body, 16<<10)
		if token == "" {
			token = r.FormValue("token")
		}
	}
	data := broadcastUnsubscribeData{Token: token}
	status := http.StatusOK
	fail := func(code int, msg string) { status, data.Error = code, msg }
	bid, rkey, err := parseBroadcastToken(s.broadcastKey(), token)
	var link postgres.BroadcastRecipientLink
	if err == nil && s.Store != nil {
		link, err = s.Store.BroadcastRecipient(r.Context(), bid, rkey)
	}
	switch {
	case errors.Is(err, errBadUnsubscribeToken):
		fail(http.StatusBadRequest, "This unsubscribe link isn't valid. Open the newest email from "+brand.Name+" and use the link in it.")
	case errors.Is(err, postgres.ErrNotFound):
		fail(http.StatusNotFound, "We couldn't find you on this list any more, so there's nothing to unsubscribe from.")
	case err != nil || s.Store == nil:
		if err != nil {
			log.Printf("broadcast unsubscribe: look up recipient broadcast_id=%s: %v", bid, err)
		}
		fail(http.StatusServiceUnavailable, "We couldn't do that just now. Please try again in a minute.")
	default:
		topic := broadcastTopic(link.Kind)
		data.What = "the " + brand.Name + " newsletter"
		if link.UserID != "" && topic != "" {
			data.What = emailTopicLabel(topic)
			if key := s.unsubscribeKey(); len(key) > 0 {
				data.Prefs = prefsLinkHTML(signUnsubscribeToken(key, link.UserID, topic))
			}
		}
		if r.Method != http.MethodPost {
			break
		}
		resubscribe := r.PostFormValue("action") == "resubscribe"
		if err := s.setBroadcastOptOut(r.Context(), link, topic, !resubscribe, unsubscribeSource(r)); err != nil {
			log.Printf("broadcast unsubscribe: save opt-out broadcast_id=%s recipient=%s resubscribe=%v: %v", bid, rkey, resubscribe, err)
			fail(http.StatusInternalServerError, "We couldn't save that just now. Please try again in a minute.")
			break
		}
		if err := s.Store.SetBroadcastRecipientUnsubscribed(r.Context(), bid, rkey, !resubscribe); err != nil {
			log.Printf("broadcast unsubscribe: update recipient count broadcast_id=%s recipient=%s: %v", bid, rkey, err) // the opt-out itself is saved
		}
		data.Done, data.Undone = !resubscribe, resubscribe
	}
	writeBrandPageHeaders(w)
	w.WriteHeader(status)
	if err := broadcastUnsubscribeTmpl.Execute(w, data); err != nil {
		log.Printf("broadcast unsubscribe: render page broadcast_id=%s: %v", bid, err)
	}
}

// setBroadcastOptOut turns the recipient's subscription off (or back on).
func (s *Server) setBroadcastOptOut(ctx context.Context, link postgres.BroadcastRecipientLink, topic string, off bool, source string) error {
	if link.LeadID != "" {
		return s.Store.SetNewsletterUnsubscribed(ctx, link.LeadID, off, source)
	}
	if link.UserID == "" || topic == "" {
		return errors.New("broadcast recipient has no subscription to change")
	}
	return s.setEmailTopic(ctx, link.UserID, topic, !off, source)
}

var broadcastUnsubscribeTmpl = template.Must(template.New("broadcast-unsubscribe").Parse(`<!doctype html>
<html lang="en">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<meta name="robots" content="noindex">
<meta name="color-scheme" content="light">
<title>Unsubscribe · ` + brand.Name + `</title>
<link rel="preconnect" href="https://fonts.googleapis.com">
<link rel="preconnect" href="https://fonts.gstatic.com" crossorigin>
<link rel="stylesheet" href="https://fonts.googleapis.com/css2?family=Fredoka:wght@500;600;700&family=Nunito:wght@400;600;700;800&display=swap">
` + brandPageStyle + `
</head>
<body>
<main>
  <header><p class="brand">` + brand.Name + `<span>.</span></p></header>
  <div class="body">
  {{if .Done}}
    <div class="done">
      <div class="badge" aria-hidden="true">&#10003;</div>
      <h1>You're unsubscribed</h1>
      <p class="lead">We won't send you any more {{.What}}. Emails about your account's security, bookings and payments still come, because you need those.</p>
    </div>
    <form method="post" action="` + broadcastUnsubscribePath + `">
      <input type="hidden" name="token" value="{{.Token}}">
      <input type="hidden" name="action" value="resubscribe">
      <button type="submit">Undo</button>
    </form>
    {{.Prefs}}
  {{else if .Undone}}
    <div class="done">
      <div class="badge" aria-hidden="true">&#10003;</div>
      <h1>You're subscribed again</h1>
      <p class="lead">We'll keep sending you {{.What}}.</p>
    </div>
    {{.Prefs}}
  {{else}}
    <h1>Unsubscribe</h1>
    {{with .Error}}<p class="err" role="alert">{{.}}</p>{{else}}
    <p class="lead">Stop getting {{.What}} from ` + brand.Name + `?</p>
    <form method="post" action="` + broadcastUnsubscribePath + `">
      <input type="hidden" name="token" value="{{.Token}}">
      <button type="submit">Unsubscribe</button>
    </form>
    {{.Prefs}}
    {{end}}
  {{end}}
  </div>
  <footer>` + brand.Name + ` · Sri Lanka travel, local spots</footer>
</main>
</body>
</html>
`))
