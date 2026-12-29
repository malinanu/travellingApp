package httpapi

// Payment webhook log (BG7). Every notification that reaches
// /billing/payhere/notify, /payments/{gateway}/notify or
// /purchases/{gateway}/notify is stored in payment_webhook_log: the
// payload with secrets masked, whether its signature checked out, the
// order or subscription it named and what the API did with it. Finance
// reads the log in admin (Finance > Webhook log) and can replay an entry
// that wasn't applied.
//
// A replay sends the original request back through the same handler, so
// it is verified again exactly like the first time and applied through the
// same idempotent store calls (payment_events.event_key, the billing
// ledger's (payment id, status) key, a purchase's paid status under a row
// lock). A notification that was already applied therefore reports
// "duplicate" and changes nothing. On top of that an entry can be claimed
// by one replay at a time, and an entry a replay applied can't be replayed
// again.

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log"
	"mime"
	"net/http"
	"net/url"
	"os"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/go-chi/chi/v5"
	"golang.org/x/time/rate"

	"github.com/spotto/server/internal/auth"
	"github.com/spotto/server/internal/store/postgres"
)

// PermFinanceWebhooks lets an admin replay a payment notification.
// Reading the log needs finance.view.
const PermFinanceWebhooks = "finance.webhooks"

// Signature results.
const (
	sigValid   = "valid"   // checked and genuine
	sigInvalid = "invalid" // checked and refused
	sigError   = "error"   // couldn't be checked (the gateway's API was down)
	sigNone    = "none"    // never got that far (bad form, unknown gateway)
)

// Outcomes besides the rejection reasons in webhook_rejections.go.
const (
	webhookApplied   = "applied"
	webhookDuplicate = "duplicate"
	webhookIgnored   = "ignored"
	webhookFailed    = "failed"   // 5xx: the gateway retries
	webhookRejected  = "rejected" // another 4xx
)

const (
	// webhookLogMaxBody is how much of a body is kept (the handlers refuse
	// anything bigger anyway).
	webhookLogMaxBody = maxNotifyBody
	// webhookReplayClaimTTL: a replay that hasn't finished in this long is
	// assumed dead and its entry can be claimed again.
	webhookReplayClaimTTL = 2 * time.Minute
	webhookReplayTimeout  = 45 * time.Second
)

// envPositiveInt reads a positive integer setting, falling back on a
// missing or bad value.
func envPositiveInt(key string, fallback int) int {
	v := strings.TrimSpace(os.Getenv(key))
	if v == "" {
		return fallback
	}
	n, err := strconv.Atoi(v)
	if err != nil || n <= 0 {
		log.Printf("config: %s=%q is not a positive integer, using %d", key, v, fallback)
		return fallback
	}
	return n
}

// webhookLogRetention is how long entries are kept
// (WEBHOOK_LOG_RETENTION_DAYS, default 90).
func webhookLogRetention() time.Duration {
	return time.Duration(envPositiveInt("WEBHOOK_LOG_RETENTION_DAYS", 90)) * 24 * time.Hour
}

// Entries whose signature didn't check out can be sent by anyone, so they
// are stored within a limit (WEBHOOK_LOG_UNVERIFIED_PER_MINUTE, default
// 60, in bursts of as many); past it they are only logged. Genuine
// notifications are always stored.
var (
	unverifiedWebhookLimiterOnce sync.Once
	unverifiedWebhookLimiter     *rate.Limiter
)

func allowUnverifiedWebhookLog() bool {
	unverifiedWebhookLimiterOnce.Do(func() {
		n := envPositiveInt("WEBHOOK_LOG_UNVERIFIED_PER_MINUTE", 60)
		unverifiedWebhookLimiter = rate.NewLimiter(rate.Limit(float64(n)/60), n)
	})
	return unverifiedWebhookLimiter.Allow()
}

// ---- notes from the handlers ----

// webhookNote is what a notify handler tells the log about one request.
type webhookNote struct {
	signature string
	outcome   string
	detail    string
	orderRef  string
	subRef    string
	eventKey  string
}

type webhookNoteKey struct{}

func contextWithNote(r *http.Request, n *webhookNote) context.Context {
	return context.WithValue(r.Context(), webhookNoteKey{}, n)
}

func webhookNoteFrom(r *http.Request) *webhookNote {
	n, _ := r.Context().Value(webhookNoteKey{}).(*webhookNote)
	return n
}

// noteWebhookVerified records that the notification's signature checked
// out, and what it names. Empty values keep what was noted before.
func noteWebhookVerified(r *http.Request, orderRef, subscriptionRef, eventKey string) {
	n := webhookNoteFrom(r)
	if n == nil {
		return
	}
	n.signature = sigValid
	if orderRef != "" {
		n.orderRef = orderRef
	}
	if subscriptionRef != "" {
		n.subRef = subscriptionRef
	}
	if eventKey != "" {
		n.eventKey = eventKey
	}
}

// noteWebhookOutcome sets the outcome the response alone can't tell
// (a mismatch or unknown order still answers 200 so the gateway stops).
func noteWebhookOutcome(r *http.Request, outcome, detail string) {
	if n := webhookNoteFrom(r); n != nil {
		n.outcome, n.detail = outcome, detail
	}
}

// noteWebhookRejected is recordWebhookRejection's note: the reason is the
// outcome, and it says how far the signature check got.
func noteWebhookRejected(r *http.Request, reason, orderRef, detail string) {
	n := webhookNoteFrom(r)
	if n == nil {
		return
	}
	switch reason {
	case rejectBadSignature:
		n.signature = sigInvalid
	case rejectUnverified:
		n.signature = sigError
	case rejectUnknownOrder, rejectAmountMismatch:
		n.signature = sigValid
	}
	n.outcome, n.detail = reason, detail
	if orderRef != "" && n.orderRef == "" {
		n.orderRef = orderRef
	}
}

// noteBookingPaymentApplied turns ApplyPaymentEvent's result into an outcome.
func noteBookingPaymentApplied(r *http.Request, out postgres.PaymentOutcome, err error) {
	switch {
	case errors.Is(err, postgres.ErrPaymentMismatch):
		noteWebhookOutcome(r, rejectAmountMismatch, out.Problem)
	case err != nil:
		noteWebhookOutcome(r, webhookFailed, err.Error())
	case out.Duplicate:
		noteWebhookOutcome(r, webhookDuplicate, "")
	case out.Problem == "unknown order":
		noteWebhookOutcome(r, rejectUnknownOrder, out.Problem)
	default:
		noteWebhookOutcome(r, webhookApplied, out.Problem)
	}
}

// webhookOutcome decides an entry's outcome: what the handler noted, else
// what its response says.
func webhookOutcome(n *webhookNote, status int, body []byte) string {
	if n != nil && n.outcome != "" {
		return n.outcome
	}
	switch {
	case status >= 500:
		return webhookFailed
	case status >= 400:
		return webhookRejected
	}
	var resp struct {
		Status    string `json:"status"`
		Duplicate bool   `json:"duplicate"`
	}
	_ = json.Unmarshal(body, &resp)
	switch resp.Status {
	case "ignored":
		return webhookIgnored
	case "mismatch":
		return rejectAmountMismatch
	}
	if resp.Duplicate {
		return webhookDuplicate
	}
	return webhookApplied
}

// ---- masking ----

// sensitiveWebhookKey reports whether a field's value is a secret that
// mustn't be stored in the clear (a saved-card token, a key, a password).
func sensitiveWebhookKey(k string) bool {
	k = strings.ToLower(k)
	for _, s := range []string{"token", "secret", "password", "passwd", "apikey", "api_key", "authorization", "cookie",
		"cvv", "cvc", "card_number", "cardnumber", "private", "access_key"} {
		if strings.Contains(k, s) {
			return true
		}
	}
	return k == "pan"
}

const maskedValue = "[masked]"

// maskCardNumber keeps only the last four digits of a card number field
// (PayHere already masks card_no, this keeps it that way whatever comes).
func maskCardNumber(v string) string {
	digits := strings.Map(func(r rune) rune {
		if r >= '0' && r <= '9' {
			return r
		}
		return -1
	}, v)
	if len(digits) > 4 {
		digits = digits[len(digits)-4:]
	}
	if digits == "" {
		return ""
	}
	return "****" + digits
}

func maskWebhookField(k, v string) string {
	switch {
	case sensitiveWebhookKey(k):
		if v == "" {
			return ""
		}
		return maskedValue
	case strings.EqualFold(k, "card_no"):
		return maskCardNumber(v)
	}
	return v
}

func maskJSONValue(key string, v any) any {
	switch t := v.(type) {
	case map[string]any:
		for k, child := range t {
			t[k] = maskJSONValue(k, child)
		}
		return t
	case []any:
		for i, child := range t {
			t[i] = maskJSONValue(key, child)
		}
		return t
	case string:
		return maskWebhookField(key, t)
	default:
		if key != "" && sensitiveWebhookKey(key) && v != nil {
			return maskedValue
		}
		return v
	}
}

// maskWebhookPayload is the body as stored for people to read: a form as
// a JSON object of its fields, JSON as it came, secrets masked in both.
// Anything else isn't kept, since it can't be masked.
func maskWebhookPayload(contentType string, body []byte) string {
	if len(body) == 0 {
		return ""
	}
	mt, _, _ := mime.ParseMediaType(contentType)
	switch {
	case mt == "application/x-www-form-urlencoded":
		form, err := url.ParseQuery(string(body))
		if err != nil {
			break
		}
		fields := map[string]string{}
		keys := make([]string, 0, len(form))
		for k := range form {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			fields[k] = maskWebhookField(k, strings.Join(form[k], ","))
		}
		out, _ := json.Marshal(fields)
		return string(out)
	case mt == "application/json" || strings.HasSuffix(mt, "+json") || (mt == "" && json.Valid(body)):
		dec := json.NewDecoder(bytes.NewReader(body))
		dec.UseNumber()
		var v any
		if err := dec.Decode(&v); err != nil {
			break
		}
		out, _ := json.Marshal(maskJSONValue("", v))
		return string(out)
	}
	return "[" + strconv.Itoa(len(body)) + "-byte " + mt + " body not kept: it can't be masked]"
}

// webhookHeaderAllow are the request headers kept, for reading and for a
// replay: the body's type and what PayPal signs a webhook with.
var webhookHeaderAllow = []string{"Content-Type", "User-Agent", "Paypal-Auth-Algo", "Paypal-Cert-Url",
	"Paypal-Transmission-Id", "Paypal-Transmission-Sig", "Paypal-Transmission-Time", "Paypal-Auth-Version"}

func keptWebhookHeaders(h http.Header) map[string]string {
	out := map[string]string{}
	for _, k := range webhookHeaderAllow {
		if v := h.Get(k); v != "" {
			out[k] = v
		}
	}
	return out
}

func maskWebhookHeaders(h map[string]string) map[string]string {
	out := make(map[string]string, len(h))
	for k, v := range h {
		out[k] = maskWebhookField(k, v)
	}
	return out
}

// ---- the sealed original, for replays ----

type webhookOriginal struct {
	Path    string            `json:"path"`
	Headers map[string]string `json:"headers"`
	Body    []byte            `json:"body"`
}

// sealWebhookOriginal encrypts the request for a later replay. With no
// usable key nothing is sealed and the entry simply can't be replayed.
func sealWebhookOriginal(key []byte, o webhookOriginal) string {
	if len(key) == 0 {
		return ""
	}
	raw, err := json.Marshal(o)
	if err != nil {
		log.Printf("webhook log: encode original for replay failed, it can't be replayed (path=%s): %v", o.Path, err)
		return ""
	}
	enc, err := auth.EncryptSecret(key, string(raw))
	if err != nil {
		log.Printf("webhook log: encrypt original for replay failed, it can't be replayed (path=%s): %v", o.Path, err)
		return ""
	}
	return enc
}

func openWebhookOriginal(key []byte, sealed string) (webhookOriginal, error) {
	var o webhookOriginal
	raw, err := auth.DecryptSecret(key, sealed)
	if err != nil {
		return o, err
	}
	if raw == "" {
		return o, errors.New("no original kept")
	}
	err = json.Unmarshal([]byte(raw), &o)
	return o, err
}

// ---- capturing the response ----

// webhookResponseWriter holds a notify handler's response: its headers,
// status and body (up to webhookResponseMax). Nothing reaches the gateway
// until flush, which sends it with a fixed non-HTML content type, so a
// handler can never reflect the sender's input back as a page.
type webhookResponseWriter struct {
	header http.Header
	status int
	body   bytes.Buffer
}

// webhookResponseMax caps what is kept of a notify response; the handlers
// answer with a few bytes of JSON.
const webhookResponseMax = 64 << 10

func (c *webhookResponseWriter) Header() http.Header {
	if c.header == nil {
		c.header = http.Header{}
	}
	return c.header
}

func (c *webhookResponseWriter) WriteHeader(status int) {
	if c.status == 0 {
		c.status = status
	}
}

func (c *webhookResponseWriter) Write(p []byte) (int, error) {
	if c.status == 0 {
		c.status = http.StatusOK
	}
	if room := webhookResponseMax - c.body.Len(); room > 0 {
		c.body.Write(p[:min(room, len(p))])
	}
	return len(p), nil
}

// logged is the start of the body that goes into the webhook log.
func (c *webhookResponseWriter) logged() []byte {
	b := c.body.Bytes()
	return b[:min(len(b), 4096)]
}

// flush sends the held response to the gateway as JSON when the handler
// wrote JSON and as plain text otherwise, never as HTML.
func (c *webhookResponseWriter) flush(w http.ResponseWriter, status int) {
	h := w.Header()
	for k, v := range c.header {
		if k == "Content-Type" || k == "Content-Length" {
			continue
		}
		h[k] = v
	}
	if strings.HasPrefix(c.header.Get("Content-Type"), "application/json") {
		h.Set("Content-Type", "application/json")
	} else {
		h.Set("Content-Type", "text/plain; charset=utf-8")
	}
	h.Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(status)
	_, _ = w.Write(c.body.Bytes())
}

// ---- the middleware ----

// replayMeta marks a request as an admin's replay of an entry.
type replayMeta struct {
	of int64
	by string
}

// webhookLog logs every request to a notify endpoint. gateway is fixed
// for /billing/payhere/notify and read from the URL otherwise.
func (s *Server) webhookLog(endpoint, gateway string) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			s.serveLoggedWebhook(w, r, endpoint, gateway, next, nil)
		})
	}
}

// serveLoggedWebhook runs a notify handler and stores what happened. It
// returns the stored entry (ID 0 when it wasn't stored).
func (s *Server) serveLoggedWebhook(w http.ResponseWriter, r *http.Request, endpoint, gateway string, next http.Handler, replay *replayMeta) postgres.WebhookLogEntry {
	if gateway == "" {
		gateway = chi.URLParam(r, "gateway")
	}
	var body []byte
	truncated := false
	if r.Body != nil {
		var rerr error
		body, rerr = io.ReadAll(io.LimitReader(r.Body, webhookLogMaxBody+1))
		if rerr != nil {
			// The handler sees the same broken body and answers it.
			log.Printf("webhook log: read request body failed (endpoint=%s gateway=%s read=%d bytes): %v", endpoint, gateway, len(body), rerr)
		}
		if len(body) > webhookLogMaxBody {
			truncated = true
		}
		// The handler reads the whole body (and applies its own limit).
		r.Body = io.NopCloser(io.MultiReader(bytes.NewReader(body), r.Body))
		if truncated {
			body = body[:webhookLogMaxBody]
		}
	}
	headers := keptWebhookHeaders(r.Header)
	note := &webhookNote{}
	rw := &webhookResponseWriter{}
	// The handler parses the form on this request, so read it back from it.
	r = r.WithContext(contextWithNote(r, note))
	next.ServeHTTP(rw, r)
	status := rw.status
	if status == 0 {
		status = http.StatusOK
	}
	if w != nil {
		rw.flush(w, status)
	}
	if note.orderRef == "" {
		note.orderRef = notifyOrderRef(r)
	}
	if note.signature == "" {
		note.signature = sigNone
	}
	e := postgres.WebhookLogEntry{
		Endpoint: endpoint, Gateway: gateway, Path: r.URL.Path, Signature: note.signature,
		Outcome: webhookOutcome(note, status, rw.logged()), Detail: note.detail, HTTPStatus: status,
		OrderRef: note.orderRef, SubscriptionRef: note.subRef, EventKey: note.eventKey,
		ContentType: r.Header.Get("Content-Type"), Headers: maskWebhookHeaders(headers),
		Payload: maskWebhookPayload(r.Header.Get("Content-Type"), body), PayloadTruncated: truncated,
		RemoteIP: clientIP(r),
	}
	if replay != nil {
		e.ReplayOf, e.ReplayedBy, e.RemoteIP = &replay.of, replay.by, "replay"
	} else if !truncated && !postgres.WebhookSettled(e.Outcome) {
		e.ReplayEnc = sealWebhookOriginal(s.TOTPKey, webhookOriginal{Path: r.URL.Path, Headers: headers, Body: body})
	}
	log.Printf("webhook endpoint=%s gateway=%s outcome=%s signature=%s status=%d order=%q", endpoint, gateway, e.Outcome, e.Signature, status, e.OrderRef)
	if s.Store == nil || (replay == nil && e.Signature != sigValid && !allowUnverifiedWebhookLog()) {
		return e
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), 3*time.Second)
	defer cancel()
	id, err := s.Store.RecordWebhookLog(ctx, e)
	if err != nil {
		log.Printf("webhook log: save entry failed (endpoint=%s gateway=%s outcome=%s order=%q): %v", endpoint, gateway, e.Outcome, e.OrderRef, err)
		return e
	}
	e.ID = id
	return e
}

// webhookHandler is the notify handler for an endpoint.
func (s *Server) webhookHandler(endpoint string) http.HandlerFunc {
	switch endpoint {
	case webhookBookings:
		return s.handlePaymentNotify
	case webhookBilling:
		return s.handlePayHereNotify
	case webhookPurchases:
		return s.handlePurchaseNotify
	}
	return nil
}

// ---- admin ----

// registerWebhookLogRoutes adds the admin log and replay routes; r is the
// admin router (signed in as an admin).
func (s *Server) registerWebhookLogRoutes(r chi.Router) {
	r.With(s.RequireAdminPermission(PermFinanceView)).Get("/admin/finance/webhooks", s.handleAdminWebhookLog)
	r.With(s.RequireAdminPermission(PermFinanceView)).Get("/admin/finance/webhooks/{id}", s.handleAdminWebhookEntry)
	r.With(s.RequireAdminPermission(PermFinanceWebhooks)).Post("/admin/finance/webhooks/{id}/replay", s.handleAdminReplayWebhook)
}

// handleAdminWebhookLog lists notifications, newest first. Filters:
// gateway, endpoint, outcome (or needs_attention), order, from/to
// (YYYY-MM-DD, Sri Lankan days), before (an id, for the next page).
func (s *Server) handleAdminWebhookLog(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	// Default: the last 7 days up to now; ?to is inclusive.
	from, to := parseRange(r, time.Now().AddDate(0, 0, -7), time.Time{})
	f := postgres.WebhookLogFilter{
		Gateway: q.Get("gateway"), Endpoint: q.Get("endpoint"), Outcome: q.Get("outcome"),
		OrderRef: strings.TrimSpace(q.Get("order")), Since: from, Until: to, Limit: 100,
	}
	if id, err := strconv.ParseInt(q.Get("before"), 10, 64); err == nil && id > 0 {
		f.BeforeID = id
	}
	list, err := s.Store.WebhookLogs(r.Context(), f)
	if err != nil {
		storeErr(w, err)
		return
	}
	counts, err := s.Store.WebhookLogCounts(r.Context(), f.Since)
	if err != nil {
		storeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"entries": list, "counts": counts,
		"retentionDays": int(webhookLogRetention() / (24 * time.Hour))})
}

// handleAdminWebhookEntry is one entry with its masked payload and replays.
func (s *Server) handleAdminWebhookEntry(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(chi.URLParam(r, "id"), 10, 64)
	if err != nil {
		writeErr(w, http.StatusNotFound, "The requested item could not be found.")
		return
	}
	e, err := s.Store.WebhookLogByID(r.Context(), id)
	if err != nil {
		storeErr(w, err)
		return
	}
	replays, err := s.Store.WebhookReplays(r.Context(), id)
	if err != nil {
		storeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"entry": e, "replays": replays})
}

// handleAdminReplayWebhook sends a stored notification back through its
// handler. It is verified again and applied at most once; the replay is
// logged as its own entry and in the admin audit log.
func (s *Server) handleAdminReplayWebhook(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(chi.URLParam(r, "id"), 10, 64)
	if err != nil {
		writeErr(w, http.StatusNotFound, "The requested item could not be found.")
		return
	}
	ctx := r.Context()
	e, err := s.Store.ClaimWebhookReplay(ctx, id, webhookReplayClaimTTL)
	switch {
	case errors.Is(err, postgres.ErrWebhookNotReplayable):
		writeErr(w, http.StatusConflict, "This notification can't be replayed: it was already applied, no copy of it was kept, or a replay is running.")
		return
	case err != nil:
		storeErr(w, err)
		return
	}
	actor := ""
	if c := auth.FromContext(ctx); c != nil {
		actor = c.Subject
	}
	finish := func(outcome string, resolved bool) {
		if err := s.Store.FinishWebhookReplay(context.WithoutCancel(ctx), id, outcome, resolved); err != nil {
			log.Printf("webhook replay: save result failed (entry_id=%d outcome=%s): %v", id, outcome, err)
		}
	}
	handler := s.webhookHandler(e.Endpoint)
	orig, err := openWebhookOriginal(s.TOTPKey, e.ReplayEnc)
	if handler == nil || err != nil {
		log.Printf("webhook replay: stored copy can't be used (entry_id=%d endpoint=%s handler_found=%t): %v", id, e.Endpoint, handler != nil, err)
		finish("replay_error", false)
		writeErr(w, http.StatusUnprocessableEntity, "The stored copy of this notification can't be read, so it can't be replayed.")
		return
	}
	rctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), webhookReplayTimeout)
	defer cancel()
	route := chi.NewRouteContext()
	if e.Endpoint != webhookBilling {
		route.URLParams.Add("gateway", e.Gateway)
	}
	req, err := http.NewRequestWithContext(context.WithValue(rctx, chi.RouteCtxKey, route), http.MethodPost, orig.Path, bytes.NewReader(orig.Body))
	if err != nil {
		log.Printf("webhook replay: build request failed (entry_id=%d path=%s): %v", id, orig.Path, err)
		finish("replay_error", false)
		writeErr(w, http.StatusUnprocessableEntity, "The stored copy of this notification can't be replayed.")
		return
	}
	for k, v := range orig.Headers {
		req.Header.Set(k, v)
	}
	req.RemoteAddr = "replay:0"
	out := s.serveLoggedWebhook(nil, req, e.Endpoint, e.Gateway, handler, &replayMeta{of: id, by: actor})
	resolved := out.Outcome == webhookApplied
	finish(out.Outcome, resolved)
	s.logAdminAction(ctx, "payment_webhook.replay", "payment_webhook", strconv.FormatInt(id, 10), map[string]any{
		"endpoint": e.Endpoint, "gateway": e.Gateway, "orderRef": e.OrderRef, "previousOutcome": e.Outcome,
		"outcome": out.Outcome, "signature": out.Signature, "httpStatus": out.HTTPStatus, "replayEntryId": out.ID,
	})
	writeJSON(w, http.StatusOK, map[string]any{"outcome": out.Outcome, "signature": out.Signature,
		"httpStatus": out.HTTPStatus, "detail": out.Detail, "replayId": out.ID, "resolved": resolved})
}

// pruneWebhookLog is housekeeping's pass over the log.
func (s *Server) pruneWebhookLog(ctx context.Context, now time.Time) {
	if n, err := s.Store.PruneWebhookLog(ctx, now.Add(-webhookLogRetention())); err != nil {
		log.Printf("housekeeping: prune webhook log failed: %v", err)
	} else if n > 0 {
		log.Printf("housekeeping: pruned %d webhook log entries", n)
	}
}
