package httpapi

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"firebase.google.com/go/v4/messaging"
	"github.com/go-chi/chi/v5"

	"github.com/spotto/server/internal/auth"
	"github.com/spotto/server/internal/bgjobs"
	"github.com/spotto/server/internal/domain"
	"github.com/spotto/server/internal/store/postgres"
)

// Push composer (ClickUp "Push notification composer"): admins write a
// notification, pick who gets it, test it on one account, then send it now
// or at a set time.
//
// Scheduling: push_campaigns is its own queue. RunDuePushCampaigns claims
// due rows with SKIP LOCKED and sends them; the worker runs it every minute
// as the push_campaigns scheduled task (river_jobs.go). "Send now" queues a
// push.campaign River job, so the send runs in the worker, not the API.

const (
	pushTitleMax      = 65
	pushBodyMax       = 240
	pushBatchSize     = 500         // FCM's limit per multicast call
	pushSchedulerTick = time.Minute // JOB_INTERVAL_PUSH_CAMPAIGNS overrides
	pushStaleAfter    = 30 * time.Minute
	pushMaxScheduleIn = 60 * 24 * time.Hour
)

// pushRouteRe: a screen inside the app, traveller (/t) or vendor (/v).
var pushRouteRe = regexp.MustCompile(`^/(t|v)(/[A-Za-z0-9_\-./]*)?(\?[A-Za-z0-9_\-=&.%]*)?$`)

// PushMessage is what a device receives.
type PushMessage struct {
	Title string
	Body  string
	Data  map[string]string
}

// PushBatchResult reports one batch send.
type PushBatchResult struct {
	Sent       int
	Failed     int
	DeadTokens []string // tokens FCM says are gone; deleted afterwards
	// Outcomes, when set, has one entry per token in the order sent, for
	// the delivery log (admin_push_log.go). Senders may leave it nil.
	Outcomes []PushTokenOutcome
}

// PushTokenOutcome is what happened to one token in a batch: Status is
// domain.PushLogSent, PushLogFailed or PushLogPruned (FCM says the device
// is gone), ErrorCode FCM's error name.
type PushTokenOutcome struct {
	Status    string
	ErrorCode string
}

// PushSender sends one message to up to pushBatchSize device tokens. The
// FCM one is used unless a test sets Server.PushSender.
type PushSender interface {
	SendPush(ctx context.Context, tokens []string, msg PushMessage) (PushBatchResult, error)
}

var errPushNotConfigured = errors.New("push notifications aren't set up on this server (Firebase credentials missing)")

type fcmPushSender struct{ client *messaging.Client }

func (f fcmPushSender) SendPush(ctx context.Context, tokens []string, msg PushMessage) (PushBatchResult, error) {
	resp, err := f.client.SendEachForMulticast(ctx, &messaging.MulticastMessage{
		Tokens:       tokens,
		Notification: &messaging.Notification{Title: msg.Title, Body: msg.Body},
		Data:         msg.Data,
		Android:      &messaging.AndroidConfig{Priority: "normal"},
	})
	if err != nil {
		// Not wrapped: fcmErrorCode reads FCM's error type directly.
		return PushBatchResult{}, err
	}
	out := PushBatchResult{Sent: resp.SuccessCount, Failed: resp.FailureCount, Outcomes: make([]PushTokenOutcome, len(tokens))}
	for i := range tokens {
		if i >= len(resp.Responses) {
			out.Outcomes[i] = PushTokenOutcome{Status: domain.PushLogFailed, ErrorCode: "NO_RESPONSE"}
			continue
		}
		r := resp.Responses[i]
		switch {
		case r.Success:
			out.Outcomes[i] = PushTokenOutcome{Status: domain.PushLogSent}
		case messaging.IsRegistrationTokenNotRegistered(r.Error) || messaging.IsUnregistered(r.Error):
			out.DeadTokens = append(out.DeadTokens, tokens[i])
			out.Outcomes[i] = PushTokenOutcome{Status: domain.PushLogPruned, ErrorCode: fcmErrorCode(r.Error)}
		default:
			out.Outcomes[i] = PushTokenOutcome{Status: domain.PushLogFailed, ErrorCode: fcmErrorCode(r.Error)}
		}
	}
	return out, nil
}

// pushSender returns the sender to use, or errPushNotConfigured.
func (s *Server) pushSender(ctx context.Context) (PushSender, error) {
	if s.PushSender != nil {
		return s.PushSender, nil
	}
	if s.FirebaseApp == nil {
		return nil, errPushNotConfigured
	}
	client, err := s.FirebaseApp.Messaging(ctx)
	if err != nil {
		return nil, fmt.Errorf("firebase messaging: %w", err)
	}
	return fcmPushSender{client: client}, nil
}

// pushSenderProblem is the admin-facing sentence for a pushSender error:
// "not set up" says so by name; anything else is Firebase's own trouble,
// which goes to the log, not the page.
func pushSenderProblem(err error) string {
	if errors.Is(err, errPushNotConfigured) {
		return "Push notifications aren't set up on this server (Firebase credentials missing)."
	}
	return "Couldn't connect to Firebase. Try again in a minute."
}

// writePushSenderErr answers a request that needs a sender but has none.
func writePushSenderErr(w http.ResponseWriter, err error, op string) {
	if errors.Is(err, errPushNotConfigured) {
		writeErr(w, http.StatusServiceUnavailable, pushSenderProblem(err))
		return
	}
	writeUpstreamErr(w, http.StatusServiceUnavailable, err, op, pushSenderProblem(err))
}

// pushCampaignInput is the admin's draft as sent from the composer.
type pushCampaignInput struct {
	Title    string              `json:"title"`
	Body     string              `json:"body"`
	Route    string              `json:"route"`
	Audience domain.PushAudience `json:"audience"`
}

// normalize trims and validates the draft, returning a message for the
// admin when something is off.
func (in *pushCampaignInput) normalize() string {
	in.Title = strings.TrimSpace(in.Title)
	in.Body = strings.TrimSpace(in.Body)
	in.Route = strings.TrimSpace(in.Route)
	switch {
	case in.Title == "":
		return "Add a title."
	case utf8.RuneCountInString(in.Title) > pushTitleMax:
		return fmt.Sprintf("Keep the title to %d characters so phones don't cut it off.", pushTitleMax)
	case in.Body == "":
		return "Add the message text."
	case utf8.RuneCountInString(in.Body) > pushBodyMax:
		return fmt.Sprintf("Keep the message to %d characters.", pushBodyMax)
	case in.Route != "" && (len(in.Route) > 200 || strings.Contains(in.Route, "..") || !pushRouteRe.MatchString(in.Route)):
		return "The screen to open must be an app path starting with /t/ (traveller) or /v/ (vendor), like /t/events."
	}
	a := &in.Audience
	seenRole := map[domain.Role]bool{}
	roles := a.Roles[:0]
	for _, r := range a.Roles {
		if r != domain.RoleTraveller && r != domain.RoleVendor {
			return "Audience can be travellers, vendors or both."
		}
		if !seenRole[r] {
			seenRole[r] = true
			roles = append(roles, r)
		}
	}
	a.Roles = roles
	if len(a.Roles) == 0 {
		return "Pick at least one audience: travellers or vendors."
	}
	seenPlat := map[string]bool{}
	plats := []string{}
	for _, p := range a.Platforms {
		p = strings.ToLower(strings.TrimSpace(p))
		if p != "android" && p != "ios" {
			return "Platforms can be android, ios or both."
		}
		if !seenPlat[p] {
			seenPlat[p] = true
			plats = append(plats, p)
		}
	}
	if len(plats) == 2 {
		plats = nil // both means everyone
	}
	a.Platforms = plats
	if a.LastActiveDays < 0 || a.LastActiveDays > 365 {
		return "Active within must be between 0 (everyone) and 365 days."
	}
	return ""
}

func pushStoreErr(w http.ResponseWriter, err error) {
	if errors.Is(err, postgres.ErrPushState) {
		writeErr(w, http.StatusConflict, "This notification has already been sent, scheduled or cancelled, so it can't do that now.")
		return
	}
	storeErr(w, err)
}

func (s *Server) handleAdminPushCampaigns(w http.ResponseWriter, r *http.Request) {
	list, err := s.Store.PushCampaigns(r.Context(), 100)
	if err != nil {
		storeErr(w, err)
		return
	}
	_, senderErr := s.pushSender(r.Context())
	writeJSON(w, http.StatusOK, map[string]any{
		"campaigns":  list,
		"configured": senderErr == nil,
		"limits":     map[string]int{"title": pushTitleMax, "body": pushBodyMax},
	})
}

func (s *Server) handleAdminPushAudience(w http.ResponseWriter, r *http.Request) {
	in := pushCampaignInput{Title: "x", Body: "x"}
	if !readJSON(w, r, &in.Audience) {
		return
	}
	if msg := in.normalize(); msg != "" {
		writeErr(w, http.StatusBadRequest, msg)
		return
	}
	users, devices, err := s.Store.PushAudienceSize(r.Context(), in.Audience)
	if err != nil {
		storeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]int{"users": users, "devices": devices})
}

func (s *Server) handleAdminCreatePushCampaign(w http.ResponseWriter, r *http.Request) {
	var in pushCampaignInput
	if !readJSON(w, r, &in) {
		return
	}
	if msg := in.normalize(); msg != "" {
		writeErr(w, http.StatusBadRequest, msg)
		return
	}
	c := domain.PushCampaign{
		ID: newID("push"), Title: in.Title, Body: in.Body, Route: in.Route,
		Audience: in.Audience, Status: domain.PushDraft,
	}
	if cl := auth.FromContext(r.Context()); cl != nil {
		c.CreatedBy = cl.Subject
	}
	if err := s.Store.CreatePushCampaign(r.Context(), c); err != nil {
		storeErr(w, err)
		return
	}
	s.logAdminAction(r.Context(), "push.create", "push_campaign", c.ID, map[string]any{"title": c.Title, "audience": c.Audience})
	saved, err := s.Store.PushCampaign(r.Context(), c.ID)
	if err != nil {
		storeErr(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, saved)
}

func (s *Server) handleAdminUpdatePushCampaign(w http.ResponseWriter, r *http.Request) {
	var in pushCampaignInput
	if !readJSON(w, r, &in) {
		return
	}
	if msg := in.normalize(); msg != "" {
		writeErr(w, http.StatusBadRequest, msg)
		return
	}
	id := chi.URLParam(r, "id")
	c := domain.PushCampaign{ID: id, Title: in.Title, Body: in.Body, Route: in.Route, Audience: in.Audience}
	if err := s.Store.UpdatePushCampaignDraft(r.Context(), c); err != nil {
		pushStoreErr(w, err)
		return
	}
	s.logAdminAction(r.Context(), "push.update", "push_campaign", id, map[string]any{"title": c.Title, "audience": c.Audience})
	saved, err := s.Store.PushCampaign(r.Context(), id)
	if err != nil {
		storeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, saved)
}

// handleAdminTestPushCampaign sends the draft to one account's devices
// (by email) so the admin can see it on a real phone first.
func (s *Server) handleAdminTestPushCampaign(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Email string `json:"email"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	c, err := s.Store.PushCampaign(r.Context(), chi.URLParam(r, "id"))
	if err != nil {
		storeErr(w, err)
		return
	}
	u, err := s.Store.UserByEmail(r.Context(), strings.TrimSpace(req.Email))
	if errors.Is(err, postgres.ErrNotFound) {
		writeErr(w, http.StatusNotFound, "No account uses that email.")
		return
	}
	if err != nil {
		writeInternalErr(w, err, "push test: look up test account campaign="+c.ID)
		return
	}
	devices, err := s.Store.UserPushDevices(r.Context(), u.ID)
	if err != nil {
		storeErr(w, err)
		return
	}
	if len(devices) == 0 {
		writeErr(w, http.StatusConflict, "That account has no phone registered for notifications. Sign in to the app with it and allow notifications first.")
		return
	}
	sender, err := s.pushSender(r.Context())
	if err != nil {
		writePushSenderErr(w, err, "push test: get sender campaign="+c.ID)
		return
	}
	msg := pushCampaignMessage(c)
	msg.Title = "[Test] " + msg.Title
	targets := pushTargetsOf(devices)
	tokens := make([]string, len(targets))
	for i, t := range targets {
		tokens[i] = t.Token
	}
	res, err := sender.SendPush(r.Context(), tokens, msg)
	if err != nil {
		s.writePushLog(r.Context(), campaignDeliveryLog(targets, res, err, false, "campaign_test"))
		writeUpstreamErr(w, http.StatusBadGateway, err, "push test: send campaign="+c.ID+" user="+u.ID, "Firebase didn't accept the test. Try again in a minute.")
		return
	}
	removed := true
	if len(res.DeadTokens) > 0 {
		_, delErr := s.Store.DeletePushTokensByValue(r.Context(), res.DeadTokens)
		removed = delErr == nil
	}
	s.writePushLog(r.Context(), campaignDeliveryLog(targets, res, nil, removed, "campaign_test"))
	s.logAdminAction(r.Context(), "push.test", "push_campaign", c.ID, map[string]any{"to": u.ID, "sent": res.Sent, "failed": res.Failed})
	writeJSON(w, http.StatusOK, map[string]int{"devices": len(tokens), "sent": res.Sent, "failed": res.Failed})
}

// handleAdminSendPushCampaign sends a draft now. The admin confirms the
// device count they saw, so a list that grew a lot since sends nothing.
func (s *Server) handleAdminSendPushCampaign(w http.ResponseWriter, r *http.Request) {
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
	if _, err := s.pushSender(r.Context()); err != nil {
		writePushSenderErr(w, err, "push send: get sender campaign="+chi.URLParam(r, "id"))
		return
	}
	c, err := s.Store.ClaimPushCampaign(r.Context(), chi.URLParam(r, "id"))
	if err != nil {
		pushStoreErr(w, err)
		return
	}
	s.logAdminAction(r.Context(), "push.send", "push_campaign", c.ID, map[string]any{"title": c.Title, "audience": c.Audience})
	// Sending can take a while for a big list, so the worker does it; the
	// page polls the status. If the queue insert fails the campaign stays
	// in "sending" and the stale sweep marks it failed.
	s.enqueue(r.Context(), bgjobs.PushCampaign{CampaignID: c.ID}, nil)
	writeJSON(w, http.StatusAccepted, c)
}

func (s *Server) handleAdminSchedulePushCampaign(w http.ResponseWriter, r *http.Request) {
	var req struct {
		SendAt time.Time `json:"sendAt"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	now := time.Now()
	if req.SendAt.Before(now.Add(time.Minute)) {
		writeErr(w, http.StatusBadRequest, "Pick a time at least a minute from now, or use Send now.")
		return
	}
	if req.SendAt.After(now.Add(pushMaxScheduleIn)) {
		writeErr(w, http.StatusBadRequest, "Schedule up to 60 days ahead.")
		return
	}
	id := chi.URLParam(r, "id")
	if err := s.Store.SchedulePushCampaign(r.Context(), id, req.SendAt); err != nil {
		pushStoreErr(w, err)
		return
	}
	s.logAdminAction(r.Context(), "push.schedule", "push_campaign", id, map[string]any{"sendAt": req.SendAt})
	c, err := s.Store.PushCampaign(r.Context(), id)
	if err != nil {
		storeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, c)
}

// handleAdminCancelPushCampaign un-schedules a scheduled campaign (back to
// draft) or cancels a draft.
func (s *Server) handleAdminCancelPushCampaign(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	status, err := s.Store.CancelPushCampaign(r.Context(), id)
	if err != nil {
		pushStoreErr(w, err)
		return
	}
	s.logAdminAction(r.Context(), "push.cancel", "push_campaign", id, map[string]string{"status": status})
	c, err := s.Store.PushCampaign(r.Context(), id)
	if err != nil {
		storeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, c)
}

func pushCampaignMessage(c domain.PushCampaign) PushMessage {
	data := map[string]string{"type": "campaign", "campaignId": c.ID}
	if c.Route != "" {
		data["route"] = c.Route
	}
	return PushMessage{Title: c.Title, Body: c.Body, Data: data}
}

// deliverPushCampaign sends a claimed campaign to its audience in batches,
// saving counts as it goes, and drops tokens FCM reports as gone.
func (s *Server) deliverPushCampaign(ctx context.Context, c domain.PushCampaign) {
	finish := func(status, msg string) {
		c.Status, c.Error = status, msg
		if err := s.Store.FinishPushCampaign(ctx, c); err != nil {
			log.Printf("push campaign: save result failed (campaign_id=%s status=%s): %v", c.ID, status, err)
		}
	}
	sender, err := s.pushSender(ctx)
	if err != nil {
		log.Printf("push campaign: no sender, campaign failed (campaign_id=%s): %v", c.ID, err)
		finish(domain.PushFailed, pushSenderProblem(err))
		return
	}
	targets, err := s.Store.PushAudienceTargets(ctx, c.Audience)
	if err != nil {
		log.Printf("push campaign: load audience failed (campaign_id=%s): %v", c.ID, err)
		finish(domain.PushFailed, "Couldn't load the audience.")
		return
	}
	users := map[string]bool{}
	tokens := make([]string, 0, len(targets)) // tokens[i] is targets[i].Token
	for _, t := range targets {
		users[t.UserID] = true
		tokens = append(tokens, t.Token)
	}
	c.Recipients, c.Devices = len(users), len(tokens)
	msg := pushCampaignMessage(c)
	var batchErr error
	for start := 0; start < len(tokens); start += pushBatchSize {
		end := min(start+pushBatchSize, len(tokens))
		res, err := sender.SendPush(ctx, tokens[start:end], msg)
		if err != nil {
			// A whole batch refused (auth, quota): count it and keep going,
			// the next batch may get through.
			log.Printf("push campaign: batch refused (campaign_id=%s devices=%d-%d): %v", c.ID, start, end, err)
			batchErr = err
			c.FailedCount += end - start
			s.writePushLog(ctx, campaignDeliveryLog(targets[start:end], res, err, false, "campaign"))
		} else {
			c.SentCount += res.Sent
			c.FailedCount += res.Failed
			n, delErr := s.Store.DeletePushTokensByValue(ctx, res.DeadTokens)
			if delErr == nil {
				c.RemovedTokens += int(n)
			}
			s.writePushLog(ctx, campaignDeliveryLog(targets[start:end], res, nil, delErr == nil, "campaign"))
		}
		if err := s.Store.UpdatePushCampaignProgress(ctx, c); err != nil {
			log.Printf("push campaign: save progress failed (campaign_id=%s): %v", c.ID, err)
		}
	}
	switch {
	case c.Devices > 0 && c.SentCount == 0 && batchErr != nil:
		finish(domain.PushFailed, "Firebase refused every batch. Check the server's Firebase credentials.")
	default:
		finish(domain.PushSent, "")
	}
}

// RunDuePushCampaigns sends every scheduled campaign whose time has come
// and fails ones stuck mid-send. Safe to run from several processes.
func (s *Server) RunDuePushCampaigns(ctx context.Context) (int, error) {
	if n, err := s.Store.FailStalePushCampaigns(ctx, pushStaleAfter); err != nil {
		log.Printf("push scheduler: mark stuck campaigns failed: %v", err)
	} else if n > 0 {
		log.Printf("push scheduler: %d campaign(s) stopped mid-send marked failed", n)
	}
	ids, err := s.Store.ClaimDuePushCampaigns(ctx, time.Now())
	if err != nil {
		return 0, fmt.Errorf("claim due campaigns: %w", err)
	}
	for _, id := range ids {
		c, err := s.Store.PushCampaign(ctx, id)
		if err != nil {
			log.Printf("push scheduler: load claimed campaign failed (campaign_id=%s): %v", id, err)
			continue
		}
		s.deliverPushCampaign(ctx, c)
	}
	return len(ids), nil
}

// DeliverPushCampaign sends a campaign that "send now" claimed. The
// worker's push.campaign job calls it; tests call it in place of the worker.
func (s *Server) DeliverPushCampaign(ctx context.Context, id string) error {
	c, err := s.Store.PushCampaign(ctx, id)
	if err != nil {
		return fmt.Errorf("push campaign %s: %w", id, err)
	}
	s.deliverPushCampaign(ctx, c)
	return nil
}

// runPushCampaigns is the push_campaigns scheduled task.
func (s *Server) runPushCampaigns(ctx context.Context) error {
	n, err := s.RunDuePushCampaigns(ctx)
	if err != nil {
		return fmt.Errorf("push scheduler: %w", err)
	}
	if n > 0 {
		log.Printf("push scheduler: sent %d scheduled campaign(s)", n)
	}
	return nil
}
