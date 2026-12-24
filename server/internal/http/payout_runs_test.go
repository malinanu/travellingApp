package httpapi_test

import (
	"context"
	"net/http"
	"testing"
	"time"

	"github.com/spotto/server/internal/store/postgres"
)

// A missed Monday is caught up once the grace period has passed, exactly
// once: later catch-up checks and a late scheduled run draft nothing more.
// Finance is emailed, and the run shows in the admin history.
func TestPayoutCatchUpRunsOnceAndAlertsFinance(t *testing.T) {
	f, superTk, plainAdminTk := financeFixture(t)
	f.owe(t, 500000, "credit owed to the vendor") // LKR 5,000 payable now
	if code, out := doJSON(t, http.MethodPut, f.url("/vendor/payout-account"), f.vendorTk, map[string]any{
		"accountHolder": "Fixture Pvt Ltd", "bankName": "Commercial Bank", "branch": "Kollupitiya", "accountNumber": "8001-2345-6789"}); code != http.StatusOK {
		t.Fatalf("save account: %d %v", code, out)
	}
	doJSON(t, http.MethodPost, f.url("/admin/vendors/"+f.vendor.ID+"/payout-account/verify"), superTk, nil)

	// A Monday 03:00 (Colombo) far ahead, unique to this test, so no other
	// run in a shared database counts as this week's.
	// 2026-12-21 03:00 Colombo plus a whole number of weeks (Sri Lanka has
	// no daylight saving, so it stays Monday 03:00).
	week := time.Date(2026, 12, 20, 21, 30, 0, 0, time.UTC).AddDate(0, 0, 7*(15000+int(time.Now().UnixNano()%20000)))
	ctx := context.Background()
	t.Cleanup(func() {
		f.store.Pool.Exec(ctx, `DELETE FROM email_messages WHERE email_key LIKE 'finance.payout%'
			AND split_part(idempotency_key, ':', 2) IN (SELECT id FROM payout_runs WHERE period_start=$1)`, week)
		f.store.Pool.Exec(ctx, `UPDATE payouts SET run_id=NULL WHERE run_id IN (SELECT id FROM payout_runs WHERE period_start=$1)`, week)
		f.store.Pool.Exec(ctx, `DELETE FROM payout_runs WHERE period_start=$1`, week)
	})
	vendorPayouts := func() []postgres.Payout {
		list, err := f.store.Payouts(ctx, f.vendor.ID, "", 50)
		must(t, err)
		return list
	}

	// Ten minutes after the slot the scheduled run may still be on its way.
	must(t, f.api.RunPayoutPeriodAsOf(ctx, postgres.PayoutTriggerCatchUp, week.Add(10*time.Minute), time.Now()))
	if n := len(vendorPayouts()); n != 0 {
		t.Fatalf("catch-up inside the grace period drafted %d payouts", n)
	}

	// An hour after it, the week is caught up.
	must(t, f.api.RunPayoutPeriodAsOf(ctx, postgres.PayoutTriggerCatchUp, week.Add(time.Hour), time.Now()))
	list := vendorPayouts()
	if len(list) != 1 || list[0].AmountMinor != 500000 || list[0].Status != "draft" {
		t.Fatalf("after catch-up: %+v", list)
	}
	var runID, trigger, status string
	var drafted int
	must(t, f.store.Pool.QueryRow(ctx, `SELECT id, trigger, status, drafted_count FROM payout_runs WHERE period_start=$1`, week).
		Scan(&runID, &trigger, &status, &drafted))
	if trigger != postgres.PayoutTriggerCatchUp || status != postgres.PayoutRunSucceeded || drafted < 1 {
		t.Fatalf("run = %s %s %d", trigger, status, drafted)
	}
	var tagged string
	must(t, f.store.Pool.QueryRow(ctx, `SELECT COALESCE(run_id,'') FROM payouts WHERE id=$1`, list[0].ID).Scan(&tagged))
	if tagged != runID {
		t.Errorf("draft run_id = %q, want %q", tagged, runID)
	}

	// More money becomes payable, but the week is done: neither another
	// catch-up check nor a late scheduled run drafts again.
	f.owe(t, 300000, "another credit")
	must(t, f.api.RunPayoutPeriodAsOf(ctx, postgres.PayoutTriggerCatchUp, week.Add(2*time.Hour), time.Now()))
	must(t, f.api.RunPayoutPeriodAsOf(ctx, postgres.PayoutTriggerScheduled, week.Add(3*time.Hour), time.Now()))
	if n := len(vendorPayouts()); n != 1 {
		t.Fatalf("the week ran again: %d payouts", n)
	}
	var runs int
	must(t, f.store.Pool.QueryRow(ctx, `SELECT count(*) FROM payout_runs WHERE period_start=$1`, week).Scan(&runs))
	if runs != 1 {
		t.Fatalf("%d runs recorded for the week, want 1", runs)
	}

	// Finance heard about the drafts, once per recipient.
	var alerts int
	must(t, f.store.Pool.QueryRow(ctx, `SELECT count(*) FROM email_messages WHERE email_key='finance.payout_drafts_ready' AND idempotency_key LIKE '%:' || $1 || ':%'`, runID).Scan(&alerts))
	if alerts == 0 {
		t.Error("no finance alert queued for the drafts")
	}

	// The history is on the admin Payouts page, for finance viewers only.
	if code, _ := doJSON(t, http.MethodGet, f.url("/admin/payout-runs"), plainAdminTk, nil); code != http.StatusForbidden {
		t.Errorf("run history without finance.view: want 403, got %d", code)
	}
	code, out := doJSON(t, http.MethodGet, f.url("/admin/payout-runs?limit=500"), superTk, nil)
	if code != http.StatusOK || out["nextRunAt"] == nil || out["catchUpActive"] != true {
		t.Fatalf("run history: %d %v", code, out)
	}
	var listed bool
	for _, r := range out["runs"].([]any) {
		listed = listed || r.(map[string]any)["id"] == runID
	}
	if !listed {
		t.Error("the catch-up run is missing from the history")
	}

	// "Run now" is recorded as a manual run and still drafts the new credit.
	_, run := doJSON(t, http.MethodPost, f.url("/admin/payouts/run"), superTk, nil)
	var manualDrafted bool
	for _, p := range run["created"].([]any) {
		manualDrafted = manualDrafted || p.(map[string]any)["vendorId"] == f.vendor.ID
	}
	if !manualDrafted {
		t.Fatalf("manual run should draft the new credit: %v", run)
	}
	var manualRun string
	must(t, f.store.Pool.QueryRow(ctx, `SELECT COALESCE(p.run_id,'') FROM payouts p WHERE p.vendor_id=$1 ORDER BY p.created_at DESC LIMIT 1`, f.vendor.ID).Scan(&manualRun))
	var manualTrigger string
	must(t, f.store.Pool.QueryRow(ctx, `SELECT trigger FROM payout_runs WHERE id=$1`, manualRun).Scan(&manualTrigger))
	if manualTrigger != postgres.PayoutTriggerManual {
		t.Errorf("manual draft's run trigger = %q", manualTrigger)
	}
	t.Cleanup(func() { f.store.Pool.Exec(ctx, `DELETE FROM payout_runs WHERE id=$1`, manualRun) })
}
