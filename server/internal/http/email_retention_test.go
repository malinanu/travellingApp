package httpapi_test

import (
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/spotto/server/internal/auth"
	"github.com/spotto/server/internal/config"
	"github.com/spotto/server/internal/domain"
	"github.com/spotto/server/internal/store/postgres"
)

const retentionAPIBase = "https://api.retention.test"

// retentionFixture is a booking fixture with an https API URL (so emails
// carry links) and a super-admin token.
func retentionFixture(t *testing.T) (*bookingFixture, string, string) {
	t.Helper()
	superEmail := fmt.Sprintf("super_ret_%d@fixture.test", time.Now().UnixNano())
	f := newBookingFixture(t, "gyms", func(c *config.Config) {
		c.SuperAdminEmails = []string{superEmail}
		c.PublicAPIURL = retentionAPIBase
	})
	pw, _ := auth.HashPassword("testpass123")
	superID := "usr_super_ret_" + f.suffix
	must(t, f.store.CreateUser(f.ctx, domain.User{ID: superID, Email: superEmail, PasswordHash: pw, Role: domain.RoleAdmin, CreatedAt: time.Now()}))
	t.Cleanup(func() { f.store.Pool.Exec(f.ctx, `DELETE FROM users WHERE id = $1`, superID) })
	return f, superEmail, loginAs(t, f.srv, superEmail, "testpass123")
}

// emailsTo returns the subject and HTML of every logged email with key to
// address, oldest first, and removes them (and their jobs) at the end.
func emailsTo(t *testing.T, f *bookingFixture, key, to string) [][2]string {
	t.Helper()
	t.Cleanup(func() {
		f.store.Pool.Exec(f.ctx, `DELETE FROM river_job WHERE kind = 'email.message' AND args->>'message_id' IN
			(SELECT id FROM email_messages WHERE to_address = $1)`, to)
		f.store.Pool.Exec(f.ctx, `DELETE FROM email_messages WHERE to_address = $1`, to)
	})
	rows, err := f.store.Pool.Query(f.ctx, `SELECT subject, html FROM email_messages WHERE email_key = $1 AND to_address = $2 ORDER BY created_at`, key, to)
	must(t, err)
	defer rows.Close()
	var out [][2]string
	for rows.Next() {
		var s, h string
		must(t, rows.Scan(&s, &h))
		out = append(out, [2]string{s, h})
	}
	return out
}

func TestWeMissYouEmails(t *testing.T) {
	f, _, superTk := retentionFixture(t)
	ctx := f.ctx
	key := "traveller.we_miss_you"
	// Settings are changed through the admin API, which clears the cache.
	setAuto := func(body map[string]any) {
		t.Helper()
		if code, out := doJSON(t, http.MethodPut, f.url("/admin/email-automations/"+key), superTk, body); code != http.StatusOK {
			t.Fatalf("save automation: %d %v", code, out)
		}
	}
	mk := func(name string, optedIn, verified bool) (string, string) {
		id, email := "usr_wmy_"+name+"_"+f.suffix, "wmy_"+name+"_"+f.suffix+"@fixture.test"
		must(t, f.store.CreateUser(ctx, domain.User{ID: id, Email: email, Name: strings.ToUpper(name[:1]) + name[1:] + " Perera", Role: domain.RoleTraveller, CreatedAt: time.Now()}))
		_, err := f.store.Pool.Exec(ctx, `UPDATE users SET created_at = now() - interval '60 days', personalised_offers = $2,
			email_verified_at = CASE WHEN $3 THEN now() END WHERE id = $1`, id, optedIn, verified)
		must(t, err)
		t.Cleanup(func() { f.store.Pool.Exec(ctx, `DELETE FROM users WHERE id = $1`, id) })
		return id, email
	}
	session := func(userID string, lastUsed time.Time) {
		_, err := f.store.Pool.Exec(ctx, `INSERT INTO user_sessions (id, user_id, refresh_hash, client, last_used_at, expires_at)
			VALUES ($1, $2, $3, 'app', $4, now() + interval '30 days')`,
			fmt.Sprintf("ses_wmy_%d", time.Now().UnixNano()), userID, fmt.Sprintf("hash_%d", time.Now().UnixNano()), lastUsed)
		must(t, err)
	}
	quietID, quiet := mk("quiet", true, true)
	_, noConsent := mk("noconsent", false, true)
	outID, unsubscribed := mk("unsub", true, true)
	must(t, f.store.AddEmailUnsubscribe(ctx, outID, postgres.EmailMarketing, "test"))
	activeID, active := mk("active", true, true)
	session(activeID, time.Now().Add(-2*time.Hour))
	_, unverified := mk("unverified", true, false)
	t.Cleanup(func() {
		f.store.Pool.Exec(ctx, `DELETE FROM email_automation_settings WHERE email_key = $1`, key)
	})

	now := time.Now()
	if h := now.In(domain.ColomboTZ).Hour(); h < 10 {
		// Before the default send hour nothing goes; check that, then
		// pretend it's noon today.
		must(t, f.api.RunWinbackEmails(ctx, now))
		if got := emailsTo(t, f, key, quiet); len(got) != 0 {
			t.Fatalf("before the send hour nothing should go, got %d", len(got))
		}
		y, m, d := now.In(domain.ColomboTZ).Date()
		now = time.Date(y, m, d, 12, 0, 0, 0, domain.ColomboTZ)
	}
	must(t, f.api.RunWinbackEmails(ctx, now))
	got := emailsTo(t, f, key, quiet)
	if len(got) != 1 || got[0][0] != "We miss you on Spotto" || !strings.Contains(got[0][1], "We miss you, Quiet") {
		t.Fatalf("the quiet, opted-in traveller should get one email: %v", got)
	}
	if !strings.Contains(got[0][1], retentionAPIBase+"/unsubscribe") {
		t.Error("marketing email should carry the unsubscribe link")
	}
	for name, to := range map[string]string{"no consent": noConsent, "unsubscribed": unsubscribed, "active": active, "unverified": unverified} {
		if n := len(emailsTo(t, f, key, to)); n != 0 {
			t.Errorf("%s: should get nothing, got %d", name, n)
		}
	}

	// Another pass in the same quiet spell sends nothing more.
	must(t, f.api.RunWinbackEmails(ctx, now))
	if n := len(emailsTo(t, f, key, quiet)); n != 1 {
		t.Fatalf("one email per quiet spell, got %d", n)
	}

	// They came back 40 days ago and went quiet again: a new spell, but
	// today's limit (set to 1 by an admin) is used up.
	session(quietID, time.Now().AddDate(0, 0, -40))
	setAuto(map[string]any{"enabled": true, "timings": map[string]int{"daily_limit": 1}})
	must(t, f.api.RunWinbackEmails(ctx, now))
	if n := len(emailsTo(t, f, key, quiet)); n != 1 {
		t.Fatalf("the daily limit should hold the second email, got %d", n)
	}
	setAuto(map[string]any{"timings": map[string]int{"daily_limit": 10}})
	must(t, f.api.RunWinbackEmails(ctx, now))
	if n := len(emailsTo(t, f, key, quiet)); n != 2 {
		t.Fatalf("a new quiet spell gets a new email, got %d", n)
	}

	// Switched off on the Email automations page: nothing.
	session(quietID, time.Now().AddDate(0, 0, -35))
	setAuto(map[string]any{"enabled": false})
	must(t, f.api.RunWinbackEmails(ctx, now))
	if n := len(emailsTo(t, f, key, quiet)); n != 2 {
		t.Fatalf("a switched-off email isn't sent, got %d", n)
	}
}

func TestMonthlyVendorStatement(t *testing.T) {
	f, _, _ := retentionFixture(t)
	ctx := f.ctx
	key := "vendor.monthly_statement"
	owner := "v_" + f.suffix + "@fixture.test"
	must(t, f.store.SetVendorStatus(ctx, f.vendor.ID, domain.VendorApproved))
	svc := f.service(domain.BookableService{Type: domain.BookingTypeSession, DurationMins: 60, Capacity: 10,
		PartySizeMin: 1, PartySizeMax: 4, PricingMode: domain.PricingPerPerson, PriceMinor: 500000, Currency: "LKR"})

	col := domain.ColomboTZ
	nov := func(day, hour int) time.Time { return time.Date(2026, 11, day, hour, 0, 0, 0, col) }
	exec := func(q string, args ...any) {
		t.Helper()
		_, err := f.store.Pool.Exec(ctx, q, args...)
		must(t, err)
	}
	booking := func(id, status string, start time.Time, party int, amount, commission int64) {
		exec(`INSERT INTO bookings (id, code, vendor_id, service_id, type, start_at, end_at, party_size, status, amount_minor, commission_minor, vendor_net_minor, payment_status, created_at)
			VALUES ($1, $1, $2, $3, 'session', $4::timestamptz, $4::timestamptz + interval '1 hour', $5, $6, $7::bigint, $8::bigint, $7::bigint - $8::bigint, 'paid', $4::timestamptz - interval '3 days')`,
			id, f.vendor.ID, svc.ID, start, party, status, amount, commission)
	}
	b1, b2, b3 := "stm1_"+f.suffix, "stm2_"+f.suffix, "stm3_"+f.suffix
	booking(b1, "completed", nov(10, 10), 2, 1000000, 100000)
	booking(b2, "cancelled", nov(12, 10), 1, 0, 0)
	booking(b3, "confirmed", nov(28, 18), 3, 1500000, 150000) // paid in November, takes place in November
	payout := "po_stm_" + f.suffix
	exec(`INSERT INTO payouts (id, vendor_id, amount_minor, currency, period_end, status, paid_at, bank_reference)
		VALUES ($1, $2, 900000, 'LKR', $3, 'paid', $3, 'BANK-REF-77')`, payout, f.vendor.ID, nov(20, 9))
	exec(`INSERT INTO ledger_entries (id, vendor_id, booking_id, payout_id, kind, amount_minor, currency, payable_at, created_at)
		VALUES ($1, $2, $3, $4, 'booking_net', 900000, 'LKR', $5, $6)`, "led1_"+f.suffix, f.vendor.ID, b1, payout, nov(10, 11), nov(7, 10))
	exec(`INSERT INTO ledger_entries (id, vendor_id, booking_id, kind, amount_minor, currency, payable_at, created_at)
		VALUES ($1, $2, $3, 'booking_net', 1350000, 'LKR', $4, $5)`, "led2_"+f.suffix, f.vendor.ID, b3, nov(28, 19), nov(25, 10))
	exec(`INSERT INTO ledger_entries (id, vendor_id, kind, amount_minor, currency, payable_at, created_at, memo)
		VALUES ($1, $2, 'per_guest_fee', -20000, 'LKR', $3, $3, 'fee')`, "led3_"+f.suffix, f.vendor.ID, nov(15, 10))
	// December money isn't on November's statement, nor in its balance.
	exec(`INSERT INTO ledger_entries (id, vendor_id, kind, amount_minor, currency, payable_at, created_at, memo)
		VALUES ($1, $2, 'adjustment', 5000, 'LKR', $3, $3, 'later')`, "led4_"+f.suffix, f.vendor.ID, time.Date(2026, 12, 2, 10, 0, 0, 0, col))
	t.Cleanup(func() { f.store.Pool.Exec(ctx, `DELETE FROM vendor_statement_sends WHERE vendor_id = $1`, f.vendor.ID) })

	// Before the 1st at 09:00 nothing goes.
	f.api.RunVendorStatements(ctx, time.Date(2026, 12, 1, 8, 0, 0, 0, col))
	if n := len(emailsTo(t, f, key, owner)); n != 0 {
		t.Fatalf("too early: %d", n)
	}
	sendAt := time.Date(2026, 12, 1, 9, 30, 0, 0, col)
	f.api.RunVendorStatements(ctx, sendAt)
	f.api.RunVendorStatements(ctx, sendAt.Add(time.Hour)) // the next hourly pass
	got := emailsTo(t, f, key, owner)
	if len(got) != 1 {
		t.Fatalf("one statement for November, got %d", len(got))
	}
	subject, body := got[0][0], got[0][1]
	if subject != "Your Spotto statement for November 2026 — "+f.vendor.Name {
		t.Errorf("subject %q", subject)
	}
	for _, want := range []string{
		"Bookings that took place", ">2<", // completed + confirmed
		"Paid bookings (2), total paid by guests", "LKR 25,000", // gross
		"-LKR 2,500",                      // commission
		"LKR 22,500",                      // their share
		"-LKR 200",                        // per-guest fee
		"LKR 22,300",                      // net
		"LKR 9,000",                       // payout
		"LKR 13,300",                      // owed at month end: 22,300 - 9,000
		retentionAPIBase + "/unsubscribe", // notification email, with the payout-emails switch
	} {
		if !strings.Contains(body, want) {
			t.Errorf("statement email should contain %q", want)
		}
	}

	// The PDF link in the email works (served by this test server).
	link := regexp.MustCompile(regexp.QuoteMeta(retentionAPIBase) + `/vendor-statements/pdf\?[^"]+`).FindString(body)
	if link == "" {
		t.Fatal("no PDF link in the email")
	}
	link = strings.ReplaceAll(strings.Replace(link, retentionAPIBase, f.srv.URL, 1), "&amp;", "&")
	resp, err := http.Get(link)
	must(t, err)
	pdf, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || resp.Header.Get("Content-Type") != "application/pdf" || !strings.HasPrefix(string(pdf), "%PDF-") ||
		!strings.Contains(string(pdf), "BANK-REF-77") || resp.Header.Get("Cache-Control") != "private, no-store" {
		t.Fatalf("PDF link: %d %s %q", resp.StatusCode, resp.Header.Get("Content-Type"), string(pdf[:min(len(pdf), 200)]))
	}
	if resp, err := http.Get(strings.Replace(link, "m=2026-11", "m=2026-10", 1)); err == nil {
		if resp.StatusCode != http.StatusNotFound {
			t.Errorf("a changed link should be refused, got %d", resp.StatusCode)
		}
		resp.Body.Close()
	}

	// The portal reads the same numbers, and the PDF.
	code, js := doJSON(t, http.MethodGet, f.url("/vendor/monthly-statement?month=2026-11"), f.vendorTk, nil)
	if code != http.StatusOK || js["bookings"].(float64) != 2 || js["cancelled"].(float64) != 1 || js["guests"].(float64) != 5 ||
		js["commissionMinor"].(float64) != 250000 || js["paidOutMinor"].(float64) != 900000 || js["balanceMinor"].(float64) != 1330000 {
		t.Fatalf("portal statement: %d %v", code, js)
	}
	req, _ := http.NewRequest(http.MethodGet, f.url("/vendor/monthly-statement?month=2026-11&format=pdf"), nil)
	req.Header.Set("Authorization", "Bearer "+f.vendorTk)
	resp, err = http.DefaultClient.Do(req)
	must(t, err)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || resp.Header.Get("Content-Type") != "application/pdf" {
		t.Errorf("portal PDF: %d %s", resp.StatusCode, resp.Header.Get("Content-Type"))
	}
	if code, _ := doJSON(t, http.MethodGet, f.url("/vendor/monthly-statement?month=2999-01"), f.vendorTk, nil); code != http.StatusBadRequest {
		t.Errorf("a future month: want 400, got %d", code)
	}
	if code, _ := doJSON(t, http.MethodGet, f.url("/vendor/monthly-statement?month=2026-11"), f.travATk, nil); code == http.StatusOK {
		t.Error("a traveller can't read a statement")
	}

	// An owner who turned payout emails off gets no statement.
	must(t, f.store.SetNotificationPref(ctx, "usr_v_"+f.suffix, "payouts", false))
	f.store.Pool.Exec(ctx, `DELETE FROM vendor_statement_sends WHERE vendor_id = $1`, f.vendor.ID)
	f.store.Pool.Exec(ctx, `DELETE FROM river_job WHERE kind = 'email.message' AND args->>'message_id' IN
		(SELECT id FROM email_messages WHERE to_address = $1)`, owner)
	f.store.Pool.Exec(ctx, `DELETE FROM email_messages WHERE to_address = $1`, owner)
	f.api.RunVendorStatements(ctx, time.Date(2026, 12, 1, 12, 0, 0, 0, col))
	if n := len(emailsTo(t, f, key, owner)); n != 0 {
		t.Errorf("payout emails off: no statement, got %d", n)
	}
}

func TestGrowthTipsBroadcast(t *testing.T) {
	f, superEmail, superTk := retentionFixture(t)
	ctx := f.ctx
	key := "vendor.growth_tips"
	owner := "v_" + f.suffix + "@fixture.test"
	must(t, f.store.SetVendorStatus(ctx, f.vendor.ID, domain.VendorApproved))
	t.Cleanup(func() {
		f.store.Pool.Exec(ctx, `DELETE FROM vendor_tip_broadcasts WHERE subject LIKE $1`, "%"+f.suffix+"%")
		f.store.Pool.Exec(ctx, `DELETE FROM email_automation_settings WHERE email_key = $1`, key)
	})
	path := f.url("/admin/email-broadcasts/growth-tips")
	subject := "Three quick wins " + f.suffix
	tips := map[string]any{"subject": subject, "body": "Add a photo of your best dish.\n\nRun a quiet-hour deal.",
		"buttonLabel": "Open your offers", "buttonUrl": "https://vendor.example.com/offers"}

	if code, _ := doJSON(t, http.MethodPost, path, f.vendorTk, tips); code != http.StatusForbidden && code != http.StatusUnauthorized {
		t.Errorf("a vendor can't send growth tips: %d", code)
	}
	if code, _ := doJSON(t, http.MethodPost, path, superTk, map[string]any{"subject": "", "body": "x"}); code != http.StatusBadRequest {
		t.Errorf("no subject: want 400, got %d", code)
	}

	// A test goes only to the admin.
	test := map[string]any{}
	for k, v := range tips {
		test[k] = v
	}
	test["test"] = true
	if code, out := doJSON(t, http.MethodPost, path, superTk, test); code != http.StatusOK || out["to"] != superEmail {
		t.Fatalf("test send: %d %v", code, out)
	}
	if got := emailsTo(t, f, key, superEmail); len(got) != 1 || got[0][0] != "[Test] "+subject {
		t.Fatalf("test email: %v", got)
	}

	// The owner hasn't turned Growth tips on (off by default): nothing.
	if code, out := doJSON(t, http.MethodPost, path, superTk, tips); code != http.StatusOK {
		t.Fatalf("send: %d %v", code, out)
	}
	must(t, f.api.RunGrowthTipsBroadcasts(ctx))
	if n := len(emailsTo(t, f, key, owner)); n != 0 {
		t.Fatalf("growth tips are opt-in, got %d", n)
	}

	must(t, f.store.SetNotificationPref(ctx, "usr_v_"+f.suffix, "growth_tips", true))
	_, out := doJSON(t, http.MethodPost, path, superTk, tips)
	b, _ := out["broadcast"].(map[string]any)
	if b == nil || b["status"] != "queued" {
		t.Fatalf("queued broadcast: %v", out)
	}
	must(t, f.api.RunGrowthTipsBroadcasts(ctx))
	must(t, f.api.RunGrowthTipsBroadcasts(ctx)) // nothing left: no second copy
	got := emailsTo(t, f, key, owner)
	if len(got) != 1 || got[0][0] != subject || !strings.Contains(got[0][1], "Run a quiet-hour deal.") ||
		!strings.Contains(got[0][1], "https://vendor.example.com/offers") || !strings.Contains(got[0][1], f.vendor.Name) {
		t.Fatalf("owner's growth tips email: %v", got)
	}
	var status string
	var recipients int
	must(t, f.store.Pool.QueryRow(ctx, `SELECT status, recipients FROM vendor_tip_broadcasts WHERE id = $1`, b["id"]).Scan(&status, &recipients))
	if status != "sent" || recipients < 1 {
		t.Errorf("broadcast should be sent: %s %d", status, recipients)
	}
	var audited int
	must(t, f.store.Pool.QueryRow(ctx, `SELECT COUNT(*) FROM admin_audit_log WHERE action = 'email.growth_tips_broadcast' AND target_id = $1`, b["id"]).Scan(&audited))
	if audited != 1 {
		t.Errorf("the broadcast should be in the audit log, got %d", audited)
	}
	code, list := doJSON(t, http.MethodGet, path, superTk, nil)
	if code != http.StatusOK || list["enabled"] != true || list["recipients"].(float64) < 1 {
		t.Errorf("list: %d %v", code, list)
	}

	// Switched off on the Email automations page: sending is refused.
	if code, out := doJSON(t, http.MethodPut, f.url("/admin/email-automations/"+key), superTk, map[string]any{"enabled": false}); code != http.StatusOK {
		t.Fatalf("switch off: %d %v", code, out)
	}
	if code, _ := doJSON(t, http.MethodPost, path, superTk, tips); code != http.StatusConflict {
		t.Errorf("switched off: want 409, got %d", code)
	}
}
