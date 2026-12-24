package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/riverqueue/river"

	"github.com/spotto/server/internal/cache"
	"github.com/spotto/server/internal/domain"
	"github.com/spotto/server/internal/store/postgres"
)

func autoState(rows ...postgres.EmailAutomationSetting) emailAutomationState {
	return newEmailAutomationState(rows)
}

func TestEmailAutomationEnabled(t *testing.T) {
	st := autoState(
		postgres.EmailAutomationSetting{Key: emailVendorWeeklyReport, Enabled: false},
		postgres.EmailAutomationSetting{Key: emailPasswordReset, Enabled: false}, // can't happen via the API
		postgres.EmailAutomationSetting{Key: emailBookingConfirmed, Enabled: true},
	)
	cases := map[string]bool{
		emailVendorWeeklyReport: false, // turned off
		emailPasswordReset:      true,  // security: always on, whatever is stored
		emailBookingConfirmed:   true,
		emailVendorNewBooking:   true, // never saved: default on
	}
	for key, want := range cases {
		if got := st.enabled(key); got != want {
			t.Errorf("enabled(%s) = %v, want %v", key, got, want)
		}
	}
	if emailCanTurnOff(emailVerifyEmail) || emailCanTurnOff("no.such_email") || !emailCanTurnOff(emailBillingFailed) {
		t.Error("emailCanTurnOff: security and unknown emails must be locked on; others switchable")
	}
}

func TestEmailAutomationTimings(t *testing.T) {
	if got := autoState().timing(emailBookingReminder, timingHoursBefore); got != 24 {
		t.Fatalf("default reminder hours = %d, want 24", got)
	}
	st := autoState(postgres.EmailAutomationSetting{Key: emailBookingReminder, Enabled: true,
		Timings: map[string]int{timingHoursBefore: 6}})
	if got := st.timing(emailBookingReminder, timingHoursBefore); got != 6 {
		t.Fatalf("saved reminder hours = %d, want 6", got)
	}
	// Out of range (say, the allowed range narrowed after it was saved):
	// the default applies.
	st = autoState(postgres.EmailAutomationSetting{Key: emailBookingReminder, Enabled: true,
		Timings: map[string]int{timingHoursBefore: 5000}})
	if got := st.timing(emailBookingReminder, timingHoursBefore); got != 24 {
		t.Fatalf("out-of-range reminder hours = %d, want default 24", got)
	}
	if got := autoState().timing(emailBookingReminder, "nope"); got != 0 {
		t.Fatalf("unknown timing = %d, want 0", got)
	}
	if d := autoState().timing(emailVendorWeeklyReport, timingSendWeekday); d != 1 {
		t.Fatalf("default weekday %d, want 1 (Monday)", d)
	}
}

func TestMergeTimings(t *testing.T) {
	defs := emailTimingDefs[emailVendorWeeklyReport]
	cur := timingViews(defs, postgres.EmailAutomationSetting{}, false)
	got, msg := mergeTimings(defs, cur, map[string]int{timingSendHour: 10})
	if msg != "" || got[timingSendHour] != 10 || got[timingSendWeekday] != 1 {
		t.Fatalf("merge = %v %q", got, msg)
	}
	if _, msg := mergeTimings(defs, cur, map[string]int{timingSendHour: 24}); msg == "" {
		t.Error("hour 24 accepted")
	}
	if _, msg := mergeTimings(defs, cur, map[string]int{"bogus": 1}); msg == "" {
		t.Error("unknown timing accepted")
	}
	if _, msg := mergeTimings(nil, nil, map[string]int{timingHoursBefore: 3}); msg == "" {
		t.Error("timing accepted for an email that has none")
	}
}

func colombo(y int, m time.Month, d, h, min int) time.Time {
	return time.Date(y, m, d, h, min, 0, 0, domain.ColomboTZ)
}

func TestQuietHoursHoldFor(t *testing.T) {
	overnight := emailQuietHours{Enabled: true, StartHour: 21, EndHour: 7}
	cases := []struct {
		q    emailQuietHours
		now  time.Time
		want time.Duration
	}{
		{overnight, colombo(2027, 1, 5, 20, 59), 0},
		{overnight, colombo(2027, 1, 5, 21, 0), 10 * time.Hour},
		{overnight, colombo(2027, 1, 5, 23, 30), 7*time.Hour + 30*time.Minute},
		{overnight, colombo(2027, 1, 6, 6, 45), 15 * time.Minute},
		{overnight, colombo(2027, 1, 6, 7, 0), 0},
		{emailQuietHours{Enabled: true, StartHour: 13, EndHour: 15}, colombo(2027, 1, 5, 14, 0), time.Hour},
		{emailQuietHours{Enabled: true, StartHour: 13, EndHour: 15}, colombo(2027, 1, 5, 15, 0), 0},
		{emailQuietHours{Enabled: false, StartHour: 21, EndHour: 7}, colombo(2027, 1, 5, 23, 0), 0},
		{emailQuietHours{Enabled: true, StartHour: 8, EndHour: 8}, colombo(2027, 1, 5, 8, 0), 0},
	}
	for _, c := range cases {
		// The clock may be in any zone; the window is Colombo time.
		if got := c.q.holdFor(c.now.UTC()); got != c.want {
			t.Errorf("%+v at %s: hold %s, want %s", c.q, c.now.Format("15:04"), got, c.want)
		}
	}
	// Saved row resolves; equal hours switch it off.
	st := autoState(postgres.EmailAutomationSetting{Key: emailQuietHoursKey, Enabled: true,
		Timings: map[string]int{timingStartHour: 22, timingEndHour: 6}})
	if q := st.quietHours(); !q.Enabled || q.StartHour != 22 || q.EndHour != 6 {
		t.Errorf("quiet hours %+v", q)
	}
	if q := autoState().quietHours(); q.Enabled || q.StartHour != 21 || q.EndHour != 7 {
		t.Errorf("default quiet hours %+v, want off 21-7", q)
	}
	if emailQuietable(postgres.EmailTransactional) || emailQuietable(postgres.EmailSecurity) || !emailQuietable(postgres.EmailNotification) {
		t.Error("only optional email should wait for quiet hours")
	}
}

func TestReportWeekStartSendDay(t *testing.T) {
	// Wednesday 6 Jan 2027, 09:00 Colombo. The last full week began Monday
	// 28 Dec 2026.
	now := colombo(2027, 1, 6, 9, 0)
	wantWeek := colombo(2026, 12, 28, 0, 0)
	for _, c := range []struct {
		weekday, hour int
		due           bool
	}{
		{1, 8, true},   // Monday 08:00 passed
		{3, 9, true},   // Wednesday 09:00, just now
		{3, 10, false}, // later today
		{5, 8, false},  // Friday
	} {
		week, due := reportWeekStart(now, c.weekday, c.hour)
		if !week.Equal(wantWeek) || due != c.due {
			t.Errorf("day %d hour %d: week %s due %v, want %s %v", c.weekday, c.hour, week, due, wantWeek, c.due)
		}
	}
}

// The settings are read from the cache when it has them, without a store.
func TestEmailAutomationReadsCache(t *testing.T) {
	mem := cache.NewMemoryStore()
	raw, _ := json.Marshal([]postgres.EmailAutomationSetting{{Key: emailVendorPayoutPaid, Enabled: false}})
	ctx := context.Background()
	if err := mem.Set(ctx, emailAutomationCacheKey(), raw, time.Minute); err != nil {
		t.Fatal(err)
	}
	s := &Server{Cache: mem}
	if s.emailEnabled(ctx, emailVendorPayoutPaid) {
		t.Fatal("cached switch ignored")
	}
	s.invalidateEmailAutomation(ctx)
	// No cache entry and no store: the code defaults apply.
	if !s.emailEnabled(ctx, emailVendorPayoutPaid) {
		t.Fatal("defaults not used when nothing is saved or reachable")
	}
}

// Every timing default must sit inside its own range, or the default
// itself would be rejected on save.
func TestEmailTimingDefsValid(t *testing.T) {
	all := map[string][]emailTimingDef{emailQuietHoursKey: emailQuietHoursDefs}
	for k, v := range emailTimingDefs {
		if _, ok := emailCatalogByKey[k]; !ok {
			t.Errorf("timings for %s, which is not in the catalogue", k)
		}
		all[k] = v
	}
	for k, defs := range all {
		for _, d := range defs {
			if d.Default < d.Min || d.Default > d.Max || d.Label == "" || d.Unit == "" {
				t.Errorf("%s.%s: bad definition %+v", k, d.Name, d)
			}
		}
	}
}

// ---- with a database ----

func cleanEmailAutomation(t *testing.T, s *Server) {
	t.Helper()
	clean := func() {
		_, _ = s.Store.Pool.Exec(context.Background(), `DELETE FROM email_automation_settings`)
	}
	clean()
	t.Cleanup(clean)
}

func TestEmailWorkerAutomation(t *testing.T) {
	s, fm, dom := emailTestServer(t)
	cleanEmailAutomation(t, s)
	ctx := context.Background()
	w := &emailMessageWorker{s: s}
	queue := func(key, to string) string {
		mustOK(t, s.queueEmail(ctx, outEmail{Key: key, To: to, Subject: "S", HTML: "<p>x</p>"}))
		return queuedEmailID(t, s, to)
	}
	status := func(id string) (st, detail string) {
		mustOK(t, s.Store.Pool.QueryRow(ctx, `SELECT status, detail FROM email_messages WHERE id = $1`, id).Scan(&st, &detail))
		return
	}

	// Queued while on, switched off before the worker got to it: skipped.
	id := queue(emailVendorNewBooking, "vendor@"+dom)
	_, err := s.Store.SaveEmailAutomationSetting(ctx, postgres.EmailAutomationSetting{Key: emailVendorNewBooking, Enabled: false})
	mustOK(t, err)
	before := fm.count()
	mustOK(t, w.Work(ctx, emailJob(id, 1, 10)))
	if st, detail := status(id); st != postgres.EmailSkipped || detail != emailSkippedOffDetail {
		t.Fatalf("switched-off email: %s %q", st, detail)
	}
	if fm.count() != before {
		t.Fatal("switched-off email was sent")
	}

	// A stored "off" on a security email is ignored.
	_, err = s.Store.SaveEmailAutomationSetting(ctx, postgres.EmailAutomationSetting{Key: emailPasswordReset, Enabled: false})
	mustOK(t, err)
	id = queue(emailPasswordReset, "reset@"+dom)
	mustOK(t, w.Work(ctx, emailJob(id, 1, 10)))
	if st, _ := status(id); st != postgres.EmailSent {
		t.Fatalf("security email: %s, want sent", st)
	}

	// Quiet hours covering the whole day except one hour hold a
	// notification email but not a transactional one.
	h := time.Now().In(domain.ColomboTZ).Hour()
	_, err = s.Store.SaveEmailAutomationSetting(ctx, postgres.EmailAutomationSetting{Key: emailQuietHoursKey, Enabled: true,
		Timings: map[string]int{timingStartHour: h, timingEndHour: (h + 23) % 24}})
	mustOK(t, err)
	id = queue(emailVendorWeeklyReport, "report@"+dom)
	var snooze *river.JobSnoozeError
	if err := w.Work(ctx, emailJob(id, 1, 10)); !errors.As(err, &snooze) {
		t.Fatalf("notification in quiet hours: err %v, want a snooze", err)
	}
	if st, _ := status(id); st != postgres.EmailQueued {
		t.Fatalf("held email: %s, want still queued", st)
	}
	id = queue(emailBookingConfirmed, "guest@"+dom)
	mustOK(t, w.Work(ctx, emailJob(id, 1, 10)))
	if st, _ := status(id); st != postgres.EmailSent {
		t.Fatalf("transactional email in quiet hours: %s, want sent", st)
	}
}

func TestAdminEmailAutomationHandlers(t *testing.T) {
	s, _, _ := emailTestServer(t)
	cleanEmailAutomation(t, s)
	r := chi.NewRouter()
	r.Get("/admin/email-automations", s.handleAdminEmailAutomations)
	r.Put("/admin/email-automations/quiet-hours", s.handleAdminUpdateEmailQuietHours)
	r.Put("/admin/email-automations/{key}", s.handleAdminUpdateEmailAutomation)
	do := func(method, path, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, bytes.NewBufferString(body))
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)
		return rec
	}

	if rec := do(http.MethodPut, "/admin/email-automations/"+emailPasswordReset, `{"enabled":false}`); rec.Code != http.StatusBadRequest {
		t.Fatalf("turning off a security email: %d", rec.Code)
	}
	if rec := do(http.MethodPut, "/admin/email-automations/nope.nope", `{"enabled":false}`); rec.Code != http.StatusNotFound {
		t.Fatalf("unknown email: %d", rec.Code)
	}
	if rec := do(http.MethodPut, "/admin/email-automations/"+emailBookingReminder, `{"timings":{"hours_before":0}}`); rec.Code != http.StatusBadRequest {
		t.Fatalf("out-of-range timing: %d", rec.Code)
	}
	rec := do(http.MethodPut, "/admin/email-automations/"+emailBookingReminder, `{"timings":{"hours_before":48}}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("save timing: %d %s", rec.Code, rec.Body)
	}
	var v emailAutomationView
	mustOK(t, json.Unmarshal(rec.Body.Bytes(), &v))
	if !v.Enabled || !v.Changed || len(v.Timings) != 1 || v.Timings[0].Value != 48 {
		t.Fatalf("saved view %+v", v)
	}
	if got := s.emailTiming(context.Background(), emailBookingReminder, timingHoursBefore); got != 48 {
		t.Fatalf("worker reads %d hours, want 48", got)
	}
	// Turning it off keeps the timing.
	rec = do(http.MethodPut, "/admin/email-automations/"+emailBookingReminder, `{"enabled":false}`)
	mustOK(t, json.Unmarshal(rec.Body.Bytes(), &v))
	if v.Enabled || v.Timings[0].Value != 48 {
		t.Fatalf("after switching off: %+v", v)
	}

	if rec := do(http.MethodPut, "/admin/email-automations/quiet-hours", `{"enabled":true,"startHour":9,"endHour":9}`); rec.Code != http.StatusBadRequest {
		t.Fatalf("empty quiet window: %d", rec.Code)
	}
	if rec := do(http.MethodPut, "/admin/email-automations/quiet-hours", `{"enabled":true,"startHour":22,"endHour":6}`); rec.Code != http.StatusOK {
		t.Fatalf("save quiet hours: %d %s", rec.Code, rec.Body)
	}

	rec = do(http.MethodGet, "/admin/email-automations", "")
	var resp emailAutomationsResponse
	mustOK(t, json.Unmarshal(rec.Body.Bytes(), &resp))
	if len(resp.Emails) != len(emailCatalog) {
		t.Fatalf("listed %d emails, want %d", len(resp.Emails), len(emailCatalog))
	}
	if q := resp.QuietHours; !q.Enabled || q.StartHour != 22 || q.EndHour != 6 {
		t.Fatalf("quiet hours %+v", q)
	}
	for _, e := range resp.Emails {
		if e.Key == emailBookingReminder && e.Enabled {
			t.Error("reminder listed as on")
		}
		if e.Category == postgres.EmailSecurity && (e.CanOff || !e.Enabled) {
			t.Errorf("%s: security email shown as switchable or off", e.Key)
		}
	}
}
