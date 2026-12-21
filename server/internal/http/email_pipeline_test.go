package httpapi

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/riverqueue/river"
	"github.com/riverqueue/river/rivertype"

	"github.com/spotto/server/internal/bgjobs"
	"github.com/spotto/server/internal/mail"
	"github.com/spotto/server/internal/store/postgres"
)

// fakeMailer records sends and fails on demand.
type fakeMailer struct {
	mu      sync.Mutex
	sent    []mail.Message
	err     error
	enabled bool
}

func (f *fakeMailer) Send(to, subject, html string) error {
	_, err := f.SendMessage(context.Background(), mail.Message{To: to, Subject: subject, HTML: html})
	return err
}

func (f *fakeMailer) SendMessage(_ context.Context, m mail.Message) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.err != nil {
		return "", f.err
	}
	f.sent = append(f.sent, m)
	return fmt.Sprintf("prov_%d_%d", time.Now().UnixNano(), len(f.sent)), nil
}

func (f *fakeMailer) Enabled() bool    { return f.enabled }
func (f *fakeMailer) Provider() string { return "fake" }

func (f *fakeMailer) count() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.sent)
}

// emailTestServer is a Server with a real store and job inserter and a
// fake mailer. Addresses it uses end in the returned domain, and are
// cleaned up afterwards.
func emailTestServer(t *testing.T) (*Server, *fakeMailer, string) {
	t.Helper()
	store := connectTestStore(t)
	t.Cleanup(store.Close)
	newInsertOnlyClient(store)
	domain := newID("emltest") + ".example"
	cleanup := func() {
		ctx := context.Background()
		_, _ = store.Pool.Exec(ctx, `DELETE FROM river_job WHERE kind = 'email.message' AND args->>'message_id' IN
			(SELECT id FROM email_messages WHERE to_address LIKE '%@'||$1)`, domain)
		_, _ = store.Pool.Exec(ctx, `DELETE FROM email_messages WHERE to_address LIKE '%@'||$1`, domain)
		_, _ = store.Pool.Exec(ctx, `DELETE FROM email_suppressions WHERE address LIKE '%@'||$1`, domain)
	}
	cleanup()
	t.Cleanup(cleanup)
	fm := &fakeMailer{enabled: true}
	return &Server{Store: store, Mail: fm}, fm, domain
}

func emailJob(id string, attempt, max int) *river.Job[bgjobs.EmailMessage] {
	return &river.Job[bgjobs.EmailMessage]{
		JobRow: &rivertype.JobRow{Attempt: attempt, MaxAttempts: max},
		Args:   bgjobs.EmailMessage{MessageID: id},
	}
}

func queuedEmailID(t *testing.T, s *Server, to string) string {
	t.Helper()
	var id string
	if err := s.Store.Pool.QueryRow(context.Background(),
		`SELECT id FROM email_messages WHERE to_address = $1 ORDER BY created_at DESC LIMIT 1`, to).Scan(&id); err != nil {
		t.Fatalf("no logged email to %s: %v", to, err)
	}
	return id
}

// Queueing writes the log row and one job carrying only the row's id; the
// same idempotency key twice queues once.
func TestQueueEmailLogsAndQueuesOnce(t *testing.T) {
	s, _, dom := emailTestServer(t)
	ctx := context.Background()
	to := "guest@" + dom
	e := outEmail{Key: emailBookingConfirmed, To: to, Subject: "Booked", HTML: "<p>Your <b>table</b> is booked</p>",
		IdempotencyKey: "test:" + dom}
	for i := 0; i < 2; i++ {
		if err := s.queueEmail(ctx, e); err != nil {
			t.Fatal(err)
		}
	}
	var rows, jobs int
	var args, text, category string
	mustOK(t, s.Store.Pool.QueryRow(ctx, `SELECT count(*), max(text_body), max(category) FROM email_messages WHERE to_address = $1`, to).
		Scan(&rows, &text, &category))
	mustOK(t, s.Store.Pool.QueryRow(ctx, `SELECT count(*), max(args::text) FROM river_job WHERE kind = 'email.message'
		AND args->>'message_id' IN (SELECT id FROM email_messages WHERE to_address = $1)`, to).Scan(&jobs, &args))
	if rows != 1 || jobs != 1 {
		t.Fatalf("rows=%d jobs=%d, want 1 and 1", rows, jobs)
	}
	if strings.Contains(args, "booked") || strings.Contains(args, to) {
		t.Errorf("job args carry email content: %s", args)
	}
	if text != "Your table is booked" || category != postgres.EmailTransactional {
		t.Errorf("text %q category %q", text, category)
	}
}

func TestEmailWorker(t *testing.T) {
	s, fm, dom := emailTestServer(t)
	ctx := context.Background()
	w := &emailMessageWorker{s: s}
	status := func(id string) (st, errText string, attempts int) {
		mustOK(t, s.Store.Pool.QueryRow(ctx, `SELECT status, error, attempts FROM email_messages WHERE id = $1`, id).
			Scan(&st, &errText, &attempts))
		return
	}
	queue := func(key, to string) string {
		mustOK(t, s.queueEmail(ctx, outEmail{Key: key, To: to, Subject: "S", HTML: "<p>x</p>"}))
		return queuedEmailID(t, s, to)
	}

	t.Run("sends once", func(t *testing.T) {
		id := queue(emailBookingConfirmed, "ok@"+dom)
		mustOK(t, w.Work(ctx, emailJob(id, 1, 10)))
		mustOK(t, w.Work(ctx, emailJob(id, 2, 10))) // a retry after it was sent
		if fm.count() != 1 {
			t.Fatalf("sent %d times", fm.count())
		}
		if st, _, n := status(id); st != postgres.EmailSent || n != 1 {
			t.Fatalf("status %s attempts %d", st, n)
		}
		last := fm.sent[len(fm.sent)-1]
		if last.IdempotencyKey != id || last.Tags["email"] != emailBookingConfirmed {
			t.Errorf("message %+v", last)
		}
	})

	t.Run("suppression", func(t *testing.T) {
		bounced, complained := "bounced@"+dom, "complained@"+dom
		mustOK(t, s.Store.AddEmailSuppression(ctx, bounced, postgres.SuppressHardBounce, "test", "", ""))
		mustOK(t, s.Store.AddEmailSuppression(ctx, strings.ToUpper(complained), postgres.SuppressComplaint, "test", "", ""))
		before := fm.count()
		for _, c := range []struct {
			key, to, want string
		}{
			{emailPasswordReset, bounced, postgres.EmailSuppressed},       // hard bounce blocks everything
			{emailBookingConfirmed, complained, postgres.EmailSuppressed}, // complaint blocks transactional
			{emailPasswordReset, complained, postgres.EmailSent},          // but not security
		} {
			id := queue(c.key, c.to)
			mustOK(t, w.Work(ctx, emailJob(id, 1, 10)))
			if st, _, _ := status(id); st != c.want {
				t.Errorf("%s to %s: %s, want %s", c.key, c.to, st, c.want)
			}
		}
		if fm.count() != before+1 {
			t.Errorf("sent %d, want 1", fm.count()-before)
		}
		// A complaint doesn't replace a hard bounce; a hard bounce replaces a complaint.
		mustOK(t, s.Store.AddEmailSuppression(ctx, bounced, postgres.SuppressComplaint, "test", "", ""))
		mustOK(t, s.Store.AddEmailSuppression(ctx, complained, postgres.SuppressHardBounce, "test", "", ""))
		for addr, want := range map[string]string{bounced: postgres.SuppressHardBounce, complained: postgres.SuppressHardBounce} {
			if got, _ := s.Store.EmailSuppression(ctx, addr); got != want {
				t.Errorf("%s suppression %q, want %q", addr, got, want)
			}
		}
	})

	t.Run("retryable then final failure", func(t *testing.T) {
		id := queue(emailBookingConfirmed, "flaky@"+dom)
		fm.err = errors.New("resend: 503")
		defer func() { fm.err = nil }()
		if err := w.Work(ctx, emailJob(id, 1, 3)); err == nil {
			t.Fatal("want an error so River retries")
		}
		if st, e, _ := status(id); st != postgres.EmailQueued || !strings.Contains(e, "503") {
			t.Fatalf("after attempt 1: %s %q", st, e)
		}
		if err := w.Work(ctx, emailJob(id, 3, 3)); err == nil {
			t.Fatal("want an error on the last attempt")
		}
		if st, _, n := status(id); st != postgres.EmailFailed || n != 2 {
			t.Fatalf("after last attempt: %s attempts %d", st, n)
		}
	})

	t.Run("permanent failure cancels", func(t *testing.T) {
		id := queue(emailBookingConfirmed, "bad@"+dom)
		fm.err = mail.Permanent(errors.New("resend: 422 invalid to"))
		defer func() { fm.err = nil }()
		err := w.Work(ctx, emailJob(id, 1, 10))
		var cancelErr *rivertype.JobCancelError
		if !errors.As(err, &cancelErr) {
			t.Fatalf("want a job cancel, got %v", err)
		}
		if st, _, _ := status(id); st != postgres.EmailFailed {
			t.Fatalf("status %s", st)
		}
	})

	t.Run("no provider", func(t *testing.T) {
		id := queue(emailBookingConfirmed, "nobody@"+dom)
		fm.enabled = false
		defer func() { fm.enabled = true }()
		mustOK(t, w.Work(ctx, emailJob(id, 1, 10)))
		if st, _, _ := status(id); st != postgres.EmailSkipped {
			t.Fatalf("status %s", st)
		}
	})

	t.Run("send now", func(t *testing.T) {
		to := "now@" + dom
		mustOK(t, s.sendEmailNow(ctx, outEmail{Key: emailOperatorSetup, To: to, Subject: "Setup", HTML: "<p>link</p>"}))
		if st, _, _ := status(queuedEmailID(t, s, to)); st != postgres.EmailSent {
			t.Fatalf("status %s", st)
		}
		mustOK(t, s.Store.AddEmailSuppression(ctx, to, postgres.SuppressManual, "test", "", ""))
		if err := s.sendEmailNow(ctx, outEmail{Key: emailOperatorSetup, To: to, Subject: "Setup", HTML: "<p>link</p>"}); !errors.Is(err, errEmailSuppressed) {
			t.Fatalf("suppressed send now: %v", err)
		}
	})
}

func signedResendRequest(t *testing.T, secret string, body string) *http.Request {
	t.Helper()
	ts := time.Now().Unix()
	req := httptest.NewRequest(http.MethodPost, "/webhooks/resend", strings.NewReader(body))
	req.Header.Set("svix-id", "msg_"+strconv.FormatInt(time.Now().UnixNano(), 10))
	req.Header.Set("svix-timestamp", strconv.FormatInt(ts, 10))
	req.Header.Set("svix-signature", mail.SignWebhook(secret, req.Header.Get("svix-id"), ts, []byte(body)))
	return req
}

func TestResendWebhook(t *testing.T) {
	s, _, dom := emailTestServer(t)
	ctx := context.Background()
	secret := "whsec_" + base64.StdEncoding.EncodeToString([]byte("webhook-test-key"))

	// Off until a secret is set.
	rec := httptest.NewRecorder()
	s.handleResendWebhook(rec, signedResendRequest(t, secret, `{}`))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("no secret: %d", rec.Code)
	}
	s.ResendWebhookSecret = secret

	to := "hook@" + dom
	mustOK(t, s.queueEmail(ctx, outEmail{Key: emailBookingConfirmed, To: to, Subject: "S", HTML: "x"}))
	id := queuedEmailID(t, s, to)
	pid := "re_" + newID("x")
	mustOK(t, s.Store.MarkEmailSent(ctx, id, "resend", pid))

	post := func(body string) int {
		rec := httptest.NewRecorder()
		s.handleResendWebhook(rec, signedResendRequest(t, secret, body))
		return rec.Code
	}
	statusOf := func() (st string) {
		mustOK(t, s.Store.Pool.QueryRow(ctx, `SELECT status FROM email_messages WHERE id = $1`, id).Scan(&st))
		return
	}
	event := func(typ, extra string) string {
		return fmt.Sprintf(`{"type":%q,"created_at":"2026-12-21T10:00:00Z","data":{"email_id":%q,"to":[%q]%s}}`, typ, pid, to, extra)
	}

	// A forged request is refused.
	bad := signedResendRequest(t, secret, event("email.delivered", ""))
	bad.Header.Set("svix-signature", "v1,"+base64.StdEncoding.EncodeToString([]byte("nope")))
	rec = httptest.NewRecorder()
	s.handleResendWebhook(rec, bad)
	if rec.Code != http.StatusUnauthorized || statusOf() != postgres.EmailSent {
		t.Fatalf("forged webhook: %d, status %s", rec.Code, statusOf())
	}

	if c := post(event("email.delivered", "")); c != http.StatusOK || statusOf() != postgres.EmailDelivered {
		t.Fatalf("delivered: %d %s", c, statusOf())
	}
	// A late "sent" doesn't move it back.
	if c := post(event("email.sent", "")); c != http.StatusOK || statusOf() != postgres.EmailDelivered {
		t.Fatalf("late sent: %d %s", c, statusOf())
	}
	// A soft bounce is recorded but doesn't suppress.
	post(event("email.bounced", `,"bounce":{"type":"Transient","subType":"MailboxFull","message":"full"}`))
	if statusOf() != postgres.EmailBounced {
		t.Fatalf("soft bounce status %s", statusOf())
	}
	if r, _ := s.Store.EmailSuppression(ctx, to); r != "" {
		t.Fatalf("soft bounce suppressed the address (%s)", r)
	}
	// A hard bounce suppresses, even for an email the log doesn't know.
	other := "unknown@" + dom
	body := fmt.Sprintf(`{"type":"email.bounced","data":{"email_id":"re_unknown","to":[%q],"bounce":{"type":"Permanent","subType":"General","message":"no mailbox"}}}`, other)
	if c := post(body); c != http.StatusOK {
		t.Fatalf("unknown email bounce: %d", c)
	}
	if r, _ := s.Store.EmailSuppression(ctx, other); r != postgres.SuppressHardBounce {
		t.Fatalf("hard bounce suppression %q", r)
	}
	// A complaint suppresses and is the furthest state.
	post(event("email.complained", ""))
	if r, _ := s.Store.EmailSuppression(ctx, to); r != postgres.SuppressComplaint || statusOf() != postgres.EmailComplained {
		t.Fatalf("complaint: suppression %q status %s", r, statusOf())
	}
}

func TestOpsRecipients(t *testing.T) {
	s := &Server{SuperAdminEmails: map[string]bool{"b@x.co": true, "a@x.co": true}, OpsInbox: " A@x.co "}
	got := strings.Join(s.opsRecipients(), ",")
	if got != "a@x.co,b@x.co" {
		t.Fatalf("recipients %s", got)
	}
	s.OpsInbox = "ops@x.co"
	if got := strings.Join(s.opsRecipients(), ","); got != "a@x.co,b@x.co,ops@x.co" {
		t.Fatalf("recipients %s", got)
	}
}

func TestEmailLogRetention(t *testing.T) {
	s, _, dom := emailTestServer(t)
	ctx := context.Background()
	old, recent, ancient := "old@"+dom, "recent@"+dom, "ancient@"+dom
	for _, to := range []string{old, recent, ancient} {
		mustOK(t, s.queueEmail(ctx, outEmail{Key: emailPasswordReset, To: to, Subject: "S", HTML: "<p>secret link</p>"}))
	}
	execOK(t)(s.Store.Pool.Exec(ctx, `UPDATE email_messages SET created_at = now() - interval '31 days' WHERE to_address = $1`, old))
	execOK(t)(s.Store.Pool.Exec(ctx, `UPDATE email_messages SET created_at = now() - interval '400 days' WHERE to_address = $1`, ancient))
	mustOK(t, s.runEmailRetention(ctx))
	var oldHTML, recentHTML string
	mustOK(t, s.Store.Pool.QueryRow(ctx, `SELECT html FROM email_messages WHERE to_address = $1`, old).Scan(&oldHTML))
	mustOK(t, s.Store.Pool.QueryRow(ctx, `SELECT html FROM email_messages WHERE to_address = $1`, recent).Scan(&recentHTML))
	var n int
	mustOK(t, s.Store.Pool.QueryRow(ctx, `SELECT count(*) FROM email_messages WHERE to_address = $1`, ancient).Scan(&n))
	if oldHTML != "" || recentHTML == "" || n != 0 {
		t.Fatalf("old body %q, recent body %q, ancient rows %d", oldHTML, recentHTML, n)
	}
}

func execOK(t *testing.T) func(any, error) {
	return func(_ any, err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
}

func mustOK(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}
