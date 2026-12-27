package httpapi_test

import (
	"context"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/spotto/server/internal/auth"
	"github.com/spotto/server/internal/config"
	"github.com/spotto/server/internal/domain"
	httpapi "github.com/spotto/server/internal/http"
	"github.com/spotto/server/internal/payments"
	"github.com/spotto/server/internal/store/postgres"
)

// Every booking notification is logged, and an admin can replay one that
// wasn't applied: it is verified again, applied once, and a second replay
// (or a gateway retry) never credits the vendor twice.
func TestWebhookLogAndIdempotentReplay(t *testing.T) {
	adminEmail := "super_" + time.Now().Format("150405.000000") + "@whlog.test"
	f := newBookingFixture(t, "gyms", func(c *config.Config) { c.SuperAdminEmails = []string{adminEmail} })
	gw := fakeGateway(t, f)
	svc := f.service(domain.BookableService{Type: domain.BookingTypeSession, DurationMins: 60, Capacity: 5,
		PartySizeMin: 1, PartySizeMax: 4, PricingMode: domain.PricingPerPerson, PriceMinor: 200000, Currency: "LKR",
		FreeCancelHours: 24, LateCancelRefundPct: 50})
	pw, _ := auth.HashPassword("testpass123")
	adminID := "usr_whlog_" + f.suffix
	must(t, f.store.CreateUser(f.ctx, domain.User{ID: adminID, Email: adminEmail, PasswordHash: pw, Role: domain.RoleAdmin, CreatedAt: time.Now()}))
	b, status := f.bookPaid(t, f.travATk, svc.ID, slot(3), 2)
	if status != http.StatusCreated {
		t.Fatalf("book: %d", status)
	}
	t.Cleanup(func() {
		ctx := context.Background()
		f.store.Pool.Exec(ctx, `DELETE FROM payment_webhook_log WHERE order_ref = $1`, b.paymentID)
		f.store.Pool.Exec(ctx, `DELETE FROM payment_webhook_rejections WHERE order_ref = $1`, b.paymentID)
		f.store.Pool.Exec(ctx, `DELETE FROM admin_audit_log WHERE actor_id = $1`, adminID)
		f.store.Pool.Exec(ctx, `DELETE FROM users WHERE id = $1`, adminID)
	})
	adminTk := loginAs(t, f.srv, adminEmail, "testpass123")

	entries := func(q string) []map[string]any {
		t.Helper()
		st, out := doJSON(t, http.MethodGet, f.url("/admin/finance/webhooks?order="+url.QueryEscape(b.paymentID)+q), adminTk, nil)
		if st != http.StatusOK {
			t.Fatalf("list: %d %v", st, out)
		}
		raw, _ := out["entries"].([]any)
		list := make([]map[string]any, 0, len(raw))
		for _, e := range raw {
			list = append(list, e.(map[string]any))
		}
		return list
	}
	replay := func(id float64) (int, map[string]any) {
		return doJSON(t, http.MethodPost, f.url("/admin/finance/webhooks/"+strconv.FormatInt(int64(id), 10)+"/replay"), adminTk, nil)
	}

	// A forged notification is logged with its signature result; a replay
	// is checked again and still changes nothing.
	if got := f.notify(t, gw, b.paymentID, "succeeded", "ev_forged", b.amount, false); got != http.StatusBadRequest {
		t.Fatalf("forged: %d", got)
	}
	list := entries("&outcome=bad_signature")
	if len(list) != 1 || list[0]["signature"] != "invalid" || list[0]["replayable"] != true || list[0]["bookingCode"] != b.code {
		t.Fatalf("forged entry: %v", list)
	}
	if st, out := replay(list[0]["id"].(float64)); st != http.StatusOK || out["outcome"] != "bad_signature" || out["resolved"] != false {
		t.Fatalf("replay forged: %d %v", st, out)
	}
	if row := f.bookingRow(t, b.id); row.Status != domain.BookingAwaitingPayment {
		t.Fatalf("a replayed forgery changed the booking: %s", row.Status)
	}

	// A genuine notification that failed when it came in (say the database
	// was down) is stored with a sealed copy of the request.
	fields := map[string]string{"order_id": b.paymentID, "payment_id": "gwpay_" + b.paymentID, "status": "succeeded",
		"amount": payments.FormatAmount(b.amount), "currency": "LKR", "event_id": "ev_failed"}
	fields["signature"] = gw.Sign(fields)
	form := url.Values{}
	for k, v := range fields {
		form.Set(k, v)
	}
	sealed := httpapi.SealWebhookOriginalForTest(make([]byte, 32), "/payments/fake/notify",
		map[string]string{"Content-Type": "application/x-www-form-urlencoded"}, []byte(form.Encode()))
	failed := func() int64 {
		id, err := f.store.RecordWebhookLog(f.ctx, postgres.WebhookLogEntry{Endpoint: "bookings", Gateway: "fake",
			Path: "/payments/fake/notify", Signature: "valid", Outcome: "failed", HTTPStatus: 500, OrderRef: b.paymentID, ReplayEnc: sealed})
		must(t, err)
		return id
	}
	firstID := failed()

	// Only admins with the permission can replay.
	if st, _ := doJSON(t, http.MethodPost, f.url("/admin/finance/webhooks/"+strconv.FormatInt(firstID, 10)+"/replay"), f.travATk, nil); st != http.StatusForbidden && st != http.StatusUnauthorized {
		t.Fatalf("traveller replay: %d", st)
	}

	st, out := replay(float64(firstID))
	if st != http.StatusOK || out["outcome"] != "applied" || out["resolved"] != true || out["signature"] != "valid" {
		t.Fatalf("replay: %d %v", st, out)
	}
	row := f.bookingRow(t, b.id)
	if row.Status != domain.BookingConfirmed || row.PaymentStatus != domain.PaymentPaid {
		t.Fatalf("after replay: %s / %s", row.Status, row.PaymentStatus)
	}
	if _, n := f.ledgerSum(t, b.id, "booking_net"); n != 1 {
		t.Fatalf("ledger entries after replay: %d, want 1", n)
	}

	// The same entry can't be replayed again.
	if st, _ := replay(float64(firstID)); st != http.StatusConflict {
		t.Fatalf("second replay of an applied entry: %d, want 409", st)
	}
	// Another stored copy of the same notification replays as a duplicate.
	secondID := failed()
	if st, out := replay(float64(secondID)); st != http.StatusOK || out["outcome"] != "duplicate" || out["resolved"] != false {
		t.Fatalf("replay of a copy: %d %v", st, out)
	}
	// So does the gateway's own retry.
	if got := f.notify(t, gw, b.paymentID, "succeeded", "ev_failed", b.amount, true); got != http.StatusOK {
		t.Fatalf("gateway retry: %d", got)
	}
	if _, n := f.ledgerSum(t, b.id, "booking_net"); n != 1 {
		t.Fatalf("ledger entries after replays and a retry: %d, want 1", n)
	}
	if dup := entries("&outcome=duplicate"); len(dup) < 2 {
		t.Fatalf("duplicates logged: %v", dup)
	}

	// The entry shows its replays and a masked payload; the replay is audited.
	st, detail := doJSON(t, http.MethodGet, f.url("/admin/finance/webhooks/"+strconv.FormatInt(firstID, 10)), adminTk, nil)
	if st != http.StatusOK {
		t.Fatalf("detail: %d", st)
	}
	if reps, _ := detail["replays"].([]any); len(reps) != 1 {
		t.Fatalf("replays of the first entry: %v", detail["replays"])
	}
	entry := detail["entry"].(map[string]any)
	if entry["resolvedAt"] == nil || entry["lastReplayOutcome"] != "applied" || entry["replayable"] != false {
		t.Fatalf("first entry after replay: %v", entry)
	}
	var audits int
	must(t, f.store.Pool.QueryRow(f.ctx, `SELECT count(*) FROM admin_audit_log WHERE actor_id=$1 AND action='payment_webhook.replay'`, adminID).Scan(&audits))
	if audits != 3 {
		t.Fatalf("audit entries: %d, want 3", audits)
	}
	if list := entries("&outcome=needs_attention"); len(list) == 0 {
		t.Fatal("needs_attention filter found nothing (the forged and the duplicate copy are still open)")
	} else {
		for _, e := range list {
			if e["outcome"] == "applied" || e["outcome"] == "duplicate" {
				t.Fatalf("needs_attention listed a settled entry: %v", e)
			}
		}
	}

	// Pruning keeps recent entries.
	if _, err := f.store.PruneWebhookLog(f.ctx, time.Now().Add(-time.Hour)); err != nil {
		t.Fatal(err)
	}
	if len(entries("")) == 0 {
		t.Fatal("recent entries were pruned")
	}
}

// Logged payloads never hold a saved-card token in the clear.
func TestWebhookLogMasksPayHereToken(t *testing.T) {
	f := newBookingFixture(t, "gyms", nil)
	ref := "ord_whmask_" + f.suffix
	t.Cleanup(func() {
		f.store.Pool.Exec(context.Background(), `DELETE FROM payment_webhook_log WHERE order_ref = $1`, ref)
		f.store.Pool.Exec(context.Background(), `DELETE FROM payment_webhook_rejections WHERE order_ref = $1`, ref)
	})
	form := url.Values{"order_id": {ref}, "customer_token": {"tok_live_secret"}, "status": {"succeeded"}, "signature": {"forged"}}
	res, err := http.Post(f.url("/payments/fake/notify"), "application/x-www-form-urlencoded", strings.NewReader(form.Encode()))
	must(t, err)
	res.Body.Close()
	list, err := f.store.WebhookLogs(f.ctx, postgres.WebhookLogFilter{OrderRef: ref})
	must(t, err)
	if len(list) != 1 {
		t.Fatalf("entries: %v", list)
	}
	e, err := f.store.WebhookLogByID(f.ctx, list[0].ID)
	must(t, err)
	if strings.Contains(e.Payload, "tok_live_secret") || !strings.Contains(e.Payload, "[masked]") {
		t.Fatalf("payload not masked: %s", e.Payload)
	}
	if strings.Contains(e.ReplayEnc, "tok_live_secret") {
		t.Fatal("sealed copy is in the clear")
	}
}

// A PayHere subscription payment that failed when it came in can be
// replayed once from the log; another copy replays as a duplicate and the
// vendor's plan is extended only once.
func TestWebhookLogReplaysPayHereBillingOnce(t *testing.T) {
	f := newBillingFixture(t, true)
	ctx := context.Background()
	t.Cleanup(func() {
		f.store.Pool.Exec(context.Background(), `DELETE FROM payment_webhook_log WHERE endpoint = 'billing' AND order_ref IN
			(SELECT order_id FROM payment_orders WHERE vendor_id = $1)`, f.vendorID)
		f.store.Pool.Exec(context.Background(), `DELETE FROM admin_audit_log WHERE actor_id = $1`, bilPrefix+"super")
	})
	f.setTier(t, "growth")
	status, fields := f.checkout(t, "growth", "monthly")
	if status != http.StatusOK {
		t.Fatalf("checkout: %d", status)
	}
	orderID := fields["order_id"]
	form := url.Values{"merchant_id": {testMerchantID}, "payhere_currency": {"LKR"}, "order_id": {orderID},
		"payment_id": {"wh_p1"}, "payhere_amount": {"6000.00"}, "status_code": {"2"}, "subscription_id": {"wh_s1"},
		"recurring": {"1"}, "method": {"VISA"}}
	form.Set("md5sig", f.ph.SignForTest(form))

	// A forged callback is logged with an invalid signature.
	if s := f.notify(t, map[string]string{"order_id": orderID, "payment_id": "wh_forged", "payhere_amount": "6000.00", "status_code": "2"}, false); s != http.StatusForbidden {
		t.Fatalf("forged: %d", s)
	}
	list, err := f.store.WebhookLogs(ctx, postgres.WebhookLogFilter{OrderRef: orderID})
	must(t, err)
	if len(list) != 1 || list[0].Signature != "invalid" || list[0].Outcome != "bad_signature" || list[0].Endpoint != "billing" || list[0].OrderKind != "vendor_subscription" {
		t.Fatalf("forged entry: %+v", list)
	}

	record := func() int64 {
		sealed := httpapi.SealWebhookOriginalForTest(f.totpKey, "/billing/payhere/notify",
			map[string]string{"Content-Type": "application/x-www-form-urlencoded"}, []byte(form.Encode()))
		id, err := f.store.RecordWebhookLog(ctx, postgres.WebhookLogEntry{Endpoint: "billing", Gateway: "payhere",
			Path: "/billing/payhere/notify", Signature: "valid", Outcome: "failed", HTTPStatus: 500, OrderRef: orderID, ReplayEnc: sealed})
		must(t, err)
		return id
	}
	replay := func(id int64) map[string]any {
		t.Helper()
		st, out := doJSON(t, http.MethodPost, f.srv.URL+"/admin/finance/webhooks/"+strconv.FormatInt(id, 10)+"/replay", f.superTok, nil)
		if st != http.StatusOK {
			t.Fatalf("replay %d: %d %v", id, st, out)
		}
		return out
	}
	if out := replay(record()); out["outcome"] != "applied" || out["resolved"] != true {
		t.Fatalf("first replay: %v", out)
	}
	sub := f.sub(t)
	if f.tier(t) != "growth" || sub.Status != domain.SubActive {
		t.Fatalf("after replay: tier %s, sub %+v", f.tier(t), sub)
	}
	end := *sub.CurrentPeriodEnd
	if out := replay(record()); out["outcome"] != "duplicate" || out["resolved"] != false {
		t.Fatalf("second copy: %v", out)
	}
	if got := *f.sub(t).CurrentPeriodEnd; !got.Equal(end) {
		t.Fatalf("a duplicate replay moved the period end to %v", got)
	}
	var n int
	must(t, f.store.Pool.QueryRow(ctx, `SELECT count(*) FROM payment_transactions WHERE order_id = $1 AND status = 'succeeded'`, orderID).Scan(&n))
	if n != 1 {
		t.Fatalf("%d succeeded transactions after two replays, want 1", n)
	}
}
