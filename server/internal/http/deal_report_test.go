package httpapi_test

// Deals 7/8: the monthly deals report. Once per vendor per month, after
// the set day and hour; only to vendors with a paid plan or in their free
// period for deals; staff-scanned visits with the other two numbers apart;
// hour and day buckets and new vs returning, totals only, with small
// counts suppressed; the same report in the portal as JSON and CSV.

import (
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/spotto/server/internal/domain"
)

func TestMonthlyDealReport(t *testing.T) {
	f, _, superTk := retentionFixture(t)
	ctx := f.ctx
	key := "vendor.monthly_deal_report"
	owner := "v_" + f.suffix + "@fixture.test"
	col := domain.ColomboTZ
	exec := func(q string, args ...any) {
		t.Helper()
		_, err := f.store.Pool.Exec(ctx, q, args...)
		must(t, err)
	}
	t.Cleanup(func() {
		f.store.Pool.Exec(ctx, `DELETE FROM vendor_deal_report_sends WHERE vendor_id = $1`, f.vendor.ID)
		f.store.Pool.Exec(ctx, `DELETE FROM claims WHERE vendor_id = $1`, f.vendor.ID)
		f.store.Pool.Exec(ctx, `DELETE FROM offers WHERE vendor_id = $1`, f.vendor.ID)
		f.store.Pool.Exec(ctx, `DELETE FROM users WHERE id LIKE $1`, "usr_dr7_%"+f.suffix)
		f.store.Pool.Exec(ctx, `DELETE FROM email_automation_settings WHERE email_key = $1`, key)
	})
	f.store.Pool.Exec(ctx, `DELETE FROM email_automation_settings WHERE email_key = $1`, key)

	// A free-package vendor whose only deal is still a draft: no plan, no
	// free period yet.
	exec(`UPDATE vendors SET tier = 'starter' WHERE id = $1`, f.vendor.ID)
	st, en := time.Date(2026, 10, 1, 0, 0, 0, 0, col), time.Date(2027, 3, 1, 0, 0, 0, 0, col)
	offerID := "off_dr7_" + f.suffix
	must(t, f.store.UpsertOffer(ctx, domain.Offer{ID: offerID, VendorID: f.vendor.ID, Title: "Free dessert", Type: "Freebie",
		Value: "Free dessert", Status: domain.OfferDraft, StartsAt: &st, EndsAt: &en, Limit: 500}))

	travellers := make([]string, 8)
	for i := range travellers {
		travellers[i] = fmt.Sprintf("usr_dr7_%d_%s", i, f.suffix)
		must(t, f.store.CreateUser(ctx, domain.User{ID: travellers[i], Email: fmt.Sprintf("dr7_%d_%s@fixture.test", i, f.suffix),
			Role: domain.RoleTraveller, CreatedAt: st}))
	}
	n := 0
	coupon := func(who int, claimed time.Time, scanned *time.Time, said *bool) {
		t.Helper()
		n++
		status := domain.ClaimClaimed
		if scanned != nil {
			status = domain.ClaimRedeemed
		}
		v, o := f.vendor.ID, offerID
		must(t, f.store.CreateClaim(ctx, domain.Claim{ID: fmt.Sprintf("clm_dr7_%02d_%s", n, f.suffix), Code: fmt.Sprintf("SPOTTO-R%02d%d", n, time.Now().UnixNano()%100000),
			PlaceID: f.placeID, VendorID: &v, OfferID: &o, OfferLabel: "Free dessert", TravellerID: travellers[who],
			Status: status, ClaimedAt: claimed, RedeemedAt: scanned}))
		if said != nil {
			exec(`UPDATE claims SET confirmed_by_customer = $2, customer_asked_at = $3 WHERE id = $1`,
				fmt.Sprintf("clm_dr7_%02d_%s", n, f.suffix), *said, claimed.Add(3*time.Hour))
		}
	}
	at := func(m time.Month, d, h int) *time.Time { x := time.Date(2026, m, d, h, 15, 0, 0, col); return &x }
	yes := true
	// October: traveller 0 visited before (so is returning in November).
	coupon(0, *at(10, 20, 17), at(10, 20, 18), nil)
	// November (Friday 6th and Saturday 7th; 6pm busiest):
	// 6 scanned visits: five 6pm-7pm (Fri 3, Sat 2), one 12pm-1pm (Sat);
	// 2 claims not scanned, one the customer says they used.
	for i, d := range []int{6, 6, 6, 7, 7} {
		coupon(i, *at(11, d, 17), at(11, d, 18), &yes)
	}
	coupon(5, *at(11, 7, 11), at(11, 7, 12), nil)
	coupon(6, *at(11, 8, 10), nil, &yes)
	coupon(7, *at(11, 8, 10), nil, nil)
	// December isn't in November's report.
	coupon(1, *at(12, 1, 10), at(12, 1, 11), nil)

	sendAt := time.Date(2026, 12, 2, 9, 30, 0, 0, col)
	setAuto := func(body map[string]any) {
		t.Helper()
		if code := doReqJSON(t, f.srv, http.MethodPut, "/admin/email-automations/"+key, superTk, body, nil); code != http.StatusOK {
			t.Fatalf("email automation %v: %d", body, code)
		}
	}
	run := func(at time.Time) int {
		t.Helper()
		got, err := f.api.RunVendorDealReports(ctx, at)
		must(t, err)
		return got
	}
	if run(time.Date(2026, 12, 2, 8, 0, 0, 0, col)) != 0 || len(emailsTo(t, f, key, owner)) != 0 {
		t.Fatal("sent before the 2nd at 09:00")
	}

	// Not eligible: nothing sent, and the month isn't marked done.
	if run(sendAt) != 0 || len(emailsTo(t, f, key, owner)) != 0 {
		t.Fatal("sent to a vendor without a plan or a free period")
	}
	if code := doReqJSON(t, f.srv, http.MethodGet, "/vendor/deal-report?month=2026-11", f.vendorTk, nil, nil); code != http.StatusPaymentRequired {
		t.Errorf("portal report without a plan: %d, want 402", code)
	}

	// The deal goes out: the vendor is in its free period.
	exec(`UPDATE offers SET status = 'live' WHERE id = $1`, offerID)
	if got := run(sendAt.Add(time.Hour)); got != 1 {
		t.Fatalf("free period: %d reports, want 1", got)
	}
	run(sendAt.Add(2 * time.Hour)) // the next hourly pass
	mails := emailsTo(t, f, key, owner)
	if len(mails) != 1 {
		t.Fatalf("one report for November, got %d", len(mails))
	}
	subject, body := mails[0][0], mails[0][1]
	if subject != "Your deals on Spotto in November 2026 — "+f.vendor.Name {
		t.Errorf("subject = %q", subject)
	}
	// The hours: noon (1) is hidden, so 6pm is too (see below).
	for _, want := range []string{"Visits scanned by staff", ">6<", "Coupons claimed", ">8<",
		"Customers who said they used a deal", "New customers", "Returning customers", "fewer than 3",
		"not enough visits to show", "Friday (3)", "Saturday (3)", "Free dessert"} {
		if !strings.Contains(body, want) {
			t.Errorf("report body lacks %q", want)
		}
	}
	for _, leak := range travellers {
		if strings.Contains(body, leak) {
			t.Errorf("report names a customer (%s)", leak)
		}
	}

	t.Run("portal JSON and CSV, same numbers", func(t *testing.T) {
		var rep struct {
			Month  string `json:"month"`
			Totals struct {
				Claimed, CustomerConfirmed, StaffScanned int
			} `json:"totals"`
			Hours              []*int `json:"hours"`
			Weekdays           []*int `json:"weekdays"`
			NewCustomers       *int   `json:"newCustomers"`
			ReturningCustomers *int   `json:"returningCustomers"`
			MinCount           int    `json:"minCount"`
		}
		if code := doReqJSON(t, f.srv, http.MethodGet, "/vendor/deal-report?month=2026-11", f.vendorTk, nil, &rep); code != http.StatusOK {
			t.Fatalf("status %d", code)
		}
		if rep.Totals.Claimed != 8 || rep.Totals.StaffScanned != 6 || rep.Totals.CustomerConfirmed != 6 {
			t.Errorf("totals = %+v", rep.Totals)
		}
		// 6pm: 5 shown; noon: 1, hidden; the next smallest (6pm, the only
		// other non-zero hour) is hidden too, so noon can't be worked out
		// from the total.
		if rep.Hours[12] != nil || rep.Hours[18] != nil || rep.Hours[3] == nil || *rep.Hours[3] != 0 {
			t.Errorf("hours 12/18/3 = %v %v %v", rep.Hours[12], rep.Hours[18], rep.Hours[3])
		}
		// Friday 3, Saturday 3 (two 6pm, one noon).
		if rep.Weekdays[4] == nil || *rep.Weekdays[4] != 3 || rep.Weekdays[5] == nil || *rep.Weekdays[5] != 3 {
			t.Errorf("weekdays = %v %v", rep.Weekdays[4], rep.Weekdays[5])
		}
		// 6 visitors: 5 new, 1 returning (traveller 0), hidden.
		if rep.NewCustomers == nil || *rep.NewCustomers != 5 || rep.ReturningCustomers != nil || rep.MinCount != 3 {
			t.Errorf("new %v returning %v min %d", rep.NewCustomers, rep.ReturningCustomers, rep.MinCount)
		}
		req, _ := http.NewRequest(http.MethodGet, f.srv.URL+"/vendor/deal-report?month=2026-11&format=csv", nil)
		req.Header.Set("Authorization", "Bearer "+f.vendorTk)
		res, err := http.DefaultClient.Do(req)
		must(t, err)
		defer res.Body.Close()
		raw, _ := io.ReadAll(res.Body)
		csv := string(raw)
		if res.StatusCode != http.StatusOK || !strings.HasPrefix(res.Header.Get("Content-Type"), "text/csv") {
			t.Fatalf("csv: %d %s", res.StatusCode, res.Header.Get("Content-Type"))
		}
		for _, want := range []string{"Month,2026-11", "Visits scanned by staff,6", "Coupons claimed,8",
			"Returning customers,fewer than 3", "12pm–1pm,fewer than 3", "Friday,3", `"Free dessert",6,8,6`} {
			if !strings.Contains(csv, want) {
				t.Errorf("csv lacks %q", want)
			}
		}
		if code := doReqJSON(t, f.srv, http.MethodGet, "/vendor/deal-report?month=2099-01", f.vendorTk, nil, nil); code != http.StatusBadRequest {
			t.Errorf("future month: %d", code)
		}
	})

	t.Run("not once the free period has ended", func(t *testing.T) {
		exec(`DELETE FROM vendor_deal_report_sends WHERE vendor_id = $1`, f.vendor.ID)
		exec(`INSERT INTO vendor_free_periods (vendor_id, first_deal_at, ended_at, end_reason)
			VALUES ($1, $2, $3, 'visits') ON CONFLICT (vendor_id) DO UPDATE
			SET first_deal_at = EXCLUDED.first_deal_at, ended_at = EXCLUDED.ended_at, end_reason = EXCLUDED.end_reason`,
			f.vendor.ID, st, time.Date(2026, 11, 20, 0, 0, 0, 0, col))
		t.Cleanup(func() { f.store.Pool.Exec(ctx, `DELETE FROM vendor_free_periods WHERE vendor_id = $1`, f.vendor.ID) })
		if got := run(sendAt.Add(3 * time.Hour)); got != 0 {
			t.Errorf("ended free period, no subscription: %d sent", got)
		}
		if code := doReqJSON(t, f.srv, http.MethodGet, "/vendor/deal-report?month=2026-11", f.vendorTk, nil, nil); code != http.StatusPaymentRequired {
			t.Errorf("portal report after the free period: %d, want 402", code)
		}
		exec(`DELETE FROM vendor_free_periods WHERE vendor_id = $1`, f.vendor.ID)
	})

	t.Run("the minimum is admin-settable", func(t *testing.T) {
		setAuto(map[string]any{"enabled": true, "timings": map[string]int{"min_count": 6}})
		var rep struct {
			NewCustomers *int `json:"newCustomers"`
			MinCount     int  `json:"minCount"`
		}
		doReqJSON(t, f.srv, http.MethodGet, "/vendor/deal-report?month=2026-11", f.vendorTk, nil, &rep)
		if rep.MinCount != 6 || rep.NewCustomers != nil {
			t.Errorf("min 6: min %d new %v", rep.MinCount, rep.NewCustomers)
		}
	})

	t.Run("switched off by admin or by the owner", func(t *testing.T) {
		exec(`DELETE FROM vendor_deal_report_sends WHERE vendor_id = $1`, f.vendor.ID)
		setAuto(map[string]any{"enabled": false})
		if got := run(sendAt.Add(3 * time.Hour)); got != 0 {
			t.Errorf("admin switch off: %d sent", got)
		}
		setAuto(map[string]any{"enabled": true})
		exec(`UPDATE users SET notify_weekly_report = false WHERE email = $1`, owner)
		if got := run(sendAt.Add(4 * time.Hour)); got != 0 {
			t.Errorf("owner's report emails off: %d sent", got)
		}
		exec(`UPDATE users SET notify_weekly_report = true WHERE email = $1`, owner)
	})
}
