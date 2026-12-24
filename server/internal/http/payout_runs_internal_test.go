package httpapi

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/spotto/server/internal/store/postgres"
)

func colomboTime(t *testing.T, s string) time.Time {
	t.Helper()
	loc := time.FixedZone("SLT", 5*3600+1800)
	v, err := time.ParseInLocation("2006-01-02 15:04", s, loc)
	if err != nil {
		t.Fatal(err)
	}
	return v
}

// The week's slot is the latest Monday 03:00 Sri Lanka time at or before now.
func TestLastPayoutSlot(t *testing.T) {
	cases := []struct{ now, want string }{
		{"2026-12-21 03:00", "2026-12-21 03:00"}, // exactly at the slot
		{"2026-12-21 02:59", "2026-12-14 03:00"}, // a minute before: last week's
		{"2026-12-23 18:30", "2026-12-21 03:00"}, // Wednesday
		{"2026-12-27 23:59", "2026-12-21 03:00"}, // Sunday night
		{"2026-12-28 03:01", "2026-12-28 03:00"}, // next Monday
	}
	for _, c := range cases {
		got := lastPayoutSlot(colomboTime(t, c.now))
		if !got.Equal(colomboTime(t, c.want)) {
			t.Errorf("lastPayoutSlot(%s) = %s, want %s", c.now, inSriLanka(got).Format("2006-01-02 15:04"), c.want)
		}
	}
}

// The catch-up leaves the scheduled run its grace period; the scheduled
// run never waits.
func TestPayoutRunDue(t *testing.T) {
	slot := colomboTime(t, "2026-12-21 03:00")
	grace := 30 * time.Minute
	if payoutRunDue(postgres.PayoutTriggerCatchUp, slot.Add(10*time.Minute), slot, grace) {
		t.Error("catch-up 10 minutes after the slot should wait for the scheduled run")
	}
	if !payoutRunDue(postgres.PayoutTriggerCatchUp, slot.Add(30*time.Minute), slot, grace) {
		t.Error("catch-up once the grace has passed should run")
	}
	if !payoutRunDue(postgres.PayoutTriggerCatchUp, slot.Add(4*24*time.Hour), slot, grace) {
		t.Error("catch-up days later should run")
	}
	if !payoutRunDue(postgres.PayoutTriggerScheduled, slot, slot, grace) {
		t.Error("the scheduled run is always due")
	}
}

func TestPayoutRunSettingsFromEnv(t *testing.T) {
	st := loadPayoutRunSettings()
	if st.grace != defaultPayoutCatchupGrace || st.maxAttempts != defaultPayoutRunMaxAttempts || st.staleAfter != defaultPayoutRunStaleAfter {
		t.Fatalf("defaults = %+v", st)
	}
	t.Setenv("PAYOUT_CATCHUP_GRACE", "2h")
	t.Setenv("PAYOUT_RUN_MAX_ATTEMPTS", "3")
	t.Setenv("PAYOUT_RUN_STALE_AFTER", "90m")
	st = loadPayoutRunSettings()
	if st.grace != 2*time.Hour || st.maxAttempts != 3 || st.staleAfter != 90*time.Minute {
		t.Fatalf("overrides = %+v", st)
	}
	// Bad values fall back; a stale limit shorter than a run is refused,
	// or a run still working would be marked interrupted.
	t.Setenv("PAYOUT_CATCHUP_GRACE", "soon")
	t.Setenv("PAYOUT_RUN_MAX_ATTEMPTS", "0")
	t.Setenv("PAYOUT_RUN_STALE_AFTER", "10m")
	st = loadPayoutRunSettings()
	if st.grace != defaultPayoutCatchupGrace || st.maxAttempts != defaultPayoutRunMaxAttempts || st.staleAfter != defaultPayoutRunStaleAfter {
		t.Fatalf("bad values should fall back: %+v", st)
	}
}

// Both the Monday run and its catch-up are scheduled tasks; the catch-up's
// interval can be changed or switched off like any other.
func TestPayoutTasksScheduled(t *testing.T) {
	s := &Server{}
	names := map[string]scheduledTask{}
	for _, task := range s.scheduledTasks() {
		names[task.name] = task
	}
	if _, ok := names["payouts"]; !ok {
		t.Fatal("payouts task missing")
	}
	c, ok := names["payout_catchup"]
	if !ok || !c.runOnStart || c.every != payoutCatchupInterval {
		t.Fatalf("payout_catchup = %+v (present %v)", c, ok)
	}
	if !payoutCatchupOn() {
		t.Error("catch-up should be on by default")
	}
	t.Setenv("JOB_INTERVAL_PAYOUT_CATCHUP", "off")
	if payoutCatchupOn() {
		t.Error("JOB_INTERVAL_PAYOUT_CATCHUP=off should switch the catch-up off")
	}
}

func TestPayoutAlertEmails(t *testing.T) {
	week := colomboTime(t, "2026-12-21 03:00")
	ready := payoutDraftsReadyEmailHTML(postgres.PayoutRun{ID: "prun_1", Trigger: postgres.PayoutTriggerCatchUp, PeriodStart: &week,
		DraftedCount: 3, DraftedTotalMinor: 4500000, NoAccountCount: 2}, "https://admin.example/payouts")
	for _, want := range []string{"Payout drafts are ready", "LKR", "45,000", "Catch-up of a missed Monday run", "21 Dec 2026", "no verified bank details", "https://admin.example/payouts", "Nothing has been sent to any bank"} {
		if !strings.Contains(ready, want) {
			t.Errorf("drafts email missing %q", want)
		}
	}

	retry := payoutRunFailedEmailHTML(postgres.PayoutRun{Trigger: postgres.PayoutTriggerScheduled, PeriodStart: &week, Attempt: 1,
		Error: "db: connection refused"}, 5, "https://admin.example/payouts")
	if !strings.Contains(retry, "try again") || !strings.Contains(retry, "1 of 5") || !strings.Contains(retry, "connection refused") {
		t.Errorf("first failure email should say it retries and show the error: %s", retry)
	}
	last := payoutRunFailedEmailHTML(postgres.PayoutRun{Trigger: postgres.PayoutTriggerScheduled, PeriodStart: &week, Attempt: 5,
		Error: errors.New(strings.Repeat("x", 400)).Error()}, 5, "https://admin.example/payouts")
	if !strings.Contains(last, "stopped trying") || !strings.Contains(last, "Run now") {
		t.Errorf("last failure email should hand over to finance: %s", last)
	}
	if strings.Contains(last, strings.Repeat("x", 301)) {
		t.Error("a long error should be shortened in the email")
	}
}

func TestPayoutAlertKeysInCatalog(t *testing.T) {
	for _, k := range []string{emailFinancePayoutDrafts, emailFinancePayoutRunFailed} {
		if _, ok := emailCatalogByKey[k]; !ok {
			t.Errorf("%s is not in the email catalogue", k)
		}
	}
}
