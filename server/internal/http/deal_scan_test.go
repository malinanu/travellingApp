package httpapi_test

// Deals 3/8: staff scan the traveller's coupon QR (or type its code) to
// confirm a visit. A valid scan counts once, records who scanned it and
// when, and shows confirmed to the traveller and in admin; a refused scan
// says why; codes that match no coupon are rate-limited.

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/spotto/server/internal/auth"
	"github.com/spotto/server/internal/config"
	"github.com/spotto/server/internal/domain"
	httpapi "github.com/spotto/server/internal/http"
)

func TestDealCouponScan(t *testing.T) {
	t.Setenv("DEAL_SCAN_MAX_UNKNOWN", "3")
	store := mustConnect(t)
	t.Cleanup(store.Close)
	ctx := context.Background()

	tokens := auth.NewTokens("test-secret-" + t.Name())
	cfg := config.Config{CORSOrigins: []string{"http://localhost:3000"}, TOTPEncryptionKey: make([]byte, 32),
		VendorAppURL: "http://localhost:3000", SuperAdminEmails: []string{"deal3admin@edgecase.test"}}
	srv := httptest.NewServer(httpapi.New(store, tokens, cfg).Router(cfg))
	t.Cleanup(srv.Close)

	const (
		vendorID = "ven_deal3_test"
		otherID  = "ven_deal3_other"
		placeID  = "plc_deal3_test"
		otherPl  = "plc_deal3_other"
		offerID  = "off_deal3_test"
		lateID   = "off_deal3_late"
		otherOff = "off_deal3_other"
	)
	cleanup := func() {
		store.Pool.Exec(ctx, `DELETE FROM deal_scans WHERE vendor_id IN ($1,$2)`, vendorID, otherID)
		store.Pool.Exec(ctx, `DELETE FROM engine_events WHERE vendor_id IN ($1,$2)`, vendorID, otherID)
		store.Pool.Exec(ctx, `DELETE FROM claims WHERE vendor_id IN ($1,$2)`, vendorID, otherID)
		store.Pool.Exec(ctx, `DELETE FROM offers WHERE vendor_id IN ($1,$2)`, vendorID, otherID)
		store.Pool.Exec(ctx, `DELETE FROM places WHERE id IN ($1,$2)`, placeID, otherPl)
		store.Pool.Exec(ctx, `DELETE FROM users WHERE id LIKE 'usr_deal3_%'`)
		store.Pool.Exec(ctx, `DELETE FROM vendors WHERE id IN ($1,$2)`, vendorID, otherID)
	}
	cleanup()
	t.Cleanup(cleanup)

	now := time.Now()
	vid, oid := vendorID, otherID
	for _, v := range []struct{ id, place, name string }{{vendorID, placeID, "Deal Three Cafe"}, {otherID, otherPl, "Other Bistro"}} {
		id := v.id
		must(t, store.UpsertVendor(ctx, domain.Vendor{ID: v.id, Name: v.name, Category: "gyms",
			Status: domain.VendorApproved, Tier: "pro", Flags: []string{}, SubmittedAt: now}))
		must(t, store.UpsertPlace(ctx, domain.Place{ID: v.place, Name: v.name, VendorID: &id, Data: []byte(`{}`)}))
	}
	startT, endT := now.Add(-time.Hour), now.Add(24*time.Hour)
	offer := func(id, vendor, start, end string) {
		must(t, store.UpsertOffer(ctx, domain.Offer{ID: id, VendorID: vendor, Title: "Free dessert", Type: "Freebie",
			Value: "Free dessert", Status: domain.OfferLive, StartsAt: &startT, EndsAt: &endT, Limit: 50,
			DailyStart: start, DailyEnd: end}))
	}
	offer(offerID, vendorID, clockIn(now, -time.Hour), clockIn(now, 2*time.Hour))
	offer(otherOff, otherID, "", "")

	issue := func(u domain.User) string {
		t.Helper()
		u.CreatedAt = now
		must(t, store.CreateUser(ctx, u))
		tk, err := tokens.Issue(u)
		must(t, err)
		return tk
	}
	staffTk := issue(domain.User{ID: "usr_deal3_staff", Name: "Nimal", Email: "deal3staff@edgecase.test",
		Role: domain.RoleVendor, VendorID: &vid, VendorRole: domain.VendorRoleStaff})
	otherTk := issue(domain.User{ID: "usr_deal3_otherowner", Email: "deal3other@edgecase.test",
		Role: domain.RoleVendor, VendorID: &oid, VendorRole: "owner"})
	adminTk := issue(domain.User{ID: "usr_deal3_admin", Email: "deal3admin@edgecase.test", Role: domain.RoleAdmin})

	travellers := 0
	newTraveller := func() string {
		travellers++
		return issue(domain.User{ID: fmt.Sprintf("usr_deal3_t%d", travellers),
			Email: fmt.Sprintf("deal3t%d@edgecase.test", travellers), Role: domain.RoleTraveller})
	}
	type coupon struct {
		ID, Code, Token, Status string
	}
	claim := func(tk, place, off string) coupon {
		t.Helper()
		var c struct {
			ID     string `json:"id"`
			Code   string `json:"code"`
			Token  string `json:"token"`
			Status string `json:"status"`
		}
		st := doReqJSON(t, srv, http.MethodPost, "/claims", tk,
			map[string]any{"placeId": place, "offerId": off, "offerLabel": "Free dessert"}, &c)
		if st != http.StatusCreated && st != http.StatusOK {
			t.Fatalf("claim: %d", st)
		}
		return coupon{c.ID, c.Code, c.Token, c.Status}
	}
	scans := func(claimID string) map[string]int {
		t.Helper()
		rows, err := store.Pool.Query(ctx, `SELECT result, count(*) FROM deal_scans WHERE claim_id=$1 GROUP BY result`, claimID)
		must(t, err)
		defer rows.Close()
		out := map[string]int{}
		for rows.Next() {
			var r string
			var n int
			must(t, rows.Scan(&r, &n))
			out[r] = n
		}
		return out
	}

	t.Run("scanning the QR confirms the visit and records who and when", func(t *testing.T) {
		trav := newTraveller()
		c := claim(trav, placeID, offerID)
		got := validate(t, srv, staffTk, c.Token)
		if got["result"] != "valid" {
			t.Fatalf("scan: %v", got)
		}
		cl, _ := got["claim"].(map[string]any)
		if cl["code"] != c.Code || cl["redeemedByName"] != "Nimal" || cl["redeemedAt"] == nil {
			t.Fatalf("confirmed claim: %v", cl)
		}
		var by string
		var at *time.Time
		must(t, store.Pool.QueryRow(ctx, `SELECT COALESCE(redeemed_by,''), redeemed_at FROM claims WHERE id=$1`, c.ID).Scan(&by, &at))
		if by != "usr_deal3_staff" || at == nil {
			t.Fatalf("stored redeemed_by=%q redeemed_at=%v", by, at)
		}

		// The traveller's coupon screen sees it confirmed.
		var mine struct {
			Status string `json:"status"`
		}
		if st := doReqJSON(t, srv, http.MethodGet, "/me/claims/"+c.ID, trav, nil, &mine); st != http.StatusOK || mine.Status != "redeemed" {
			t.Fatalf("traveller view: %d %q", st, mine.Status)
		}
		// Admin sees the confirmed scan and who made it.
		var list []map[string]any
		if st := doReqJSON(t, srv, http.MethodGet, "/admin/vendors/"+vendorID+"/redemptions", adminTk, nil, &list); st != http.StatusOK {
			t.Fatalf("admin redemptions: %d", st)
		}
		found := false
		for _, r := range list {
			if r["id"] == c.ID && r["redeemedByName"] == "Nimal" {
				found = true
			}
		}
		if !found {
			t.Fatalf("admin redemptions miss the scan: %v", list)
		}

		// The same code can't count twice, by QR or typed.
		for _, code := range []string{c.Token, c.Code} {
			again := validate(t, srv, staffTk, code)
			if again["result"] != "already_redeemed" || !strings.Contains(fmt.Sprint(again["reason"]), "Already used") {
				t.Fatalf("second scan of %s: %v", code, again)
			}
		}
		if s := scans(c.ID); s["valid"] != 1 || s["already_redeemed"] != 2 {
			t.Fatalf("scan log: %v", s)
		}
	})

	t.Run("two phones scanning one code at once count it once", func(t *testing.T) {
		c := claim(newTraveller(), placeID, offerID)
		const n = 8
		results := make([]string, n)
		var wg sync.WaitGroup
		for i := 0; i < n; i++ {
			wg.Add(1)
			go func(i int) {
				defer wg.Done()
				code := c.Token
				if i%2 == 1 {
					code = c.Code
				}
				results[i] = fmt.Sprint(validate(t, srv, staffTk, code)["result"])
			}(i)
		}
		wg.Wait()
		valid := 0
		for _, r := range results {
			switch r {
			case "valid":
				valid++
			case "already_redeemed":
			default:
				t.Fatalf("unexpected result %q in %v", r, results)
			}
		}
		if valid != 1 {
			t.Fatalf("want exactly one valid scan, got %d: %v", valid, results)
		}
		var redeemed int
		must(t, store.Pool.QueryRow(ctx, `SELECT count(*) FROM engine_events WHERE kind=$1 AND data->>'claimId'=$2`,
			string(domain.EngineQRRedeem), c.ID).Scan(&redeemed))
		if redeemed != 1 {
			t.Fatalf("visit counted %d times", redeemed)
		}
	})

	t.Run("another venue's coupon is refused with the reason", func(t *testing.T) {
		c := claim(newTraveller(), otherPl, otherOff)
		got := validate(t, srv, staffTk, c.Token)
		if got["result"] != "wrong_vendor" || got["reason"] != "This coupon is for another venue." {
			t.Fatalf("wrong venue: %v", got)
		}
		if _, leaked := got["claim"]; leaked {
			t.Fatal("a refused scan must not show another venue's traveller")
		}
		// Still usable at its own venue.
		if r := validate(t, srv, otherTk, c.Code); r["result"] != "valid" {
			t.Fatalf("at its own venue: %v", r)
		}
		if s := scans(c.ID); s["wrong_vendor"] != 1 || s["valid"] != 1 {
			t.Fatalf("scan log: %v", s)
		}
	})

	t.Run("outside the time window and expired coupons say why", func(t *testing.T) {
		c := claim(newTraveller(), placeID, offerID)
		// Hours move so the deal isn't running now (the coupon stays open).
		offer(offerID, vendorID, clockIn(now, 3*time.Hour), clockIn(now, 5*time.Hour))
		got := validate(t, srv, staffTk, c.Code)
		if got["result"] != "outside_window" || !strings.Contains(fmt.Sprint(got["reason"]), "Outside the time window") {
			t.Fatalf("outside hours: %v", got)
		}
		offer(offerID, vendorID, clockIn(now, -time.Hour), clockIn(now, 2*time.Hour))

		store.Pool.Exec(ctx, `UPDATE claims SET expires_at=now()-interval '1 minute' WHERE id=$1`, c.ID)
		got = validate(t, srv, staffTk, c.Code)
		if got["result"] != "expired" || !strings.Contains(fmt.Sprint(got["reason"]), "expired") {
			t.Fatalf("expired: %v", got)
		}
		var status string
		must(t, store.Pool.QueryRow(ctx, `SELECT status FROM claims WHERE id=$1`, c.ID).Scan(&status))
		if status != "claimed" {
			t.Fatalf("a refused scan must not confirm the coupon: %s", status)
		}
	})

	t.Run("codes that match no coupon are rate-limited per staff account", func(t *testing.T) {
		// A fresh account each run: the limiter counts in Postgres.
		id := fmt.Sprintf("usr_deal3_guess%d", time.Now().UnixNano())
		guessTk := issue(domain.User{ID: id, Email: id + "@edgecase.test", Role: domain.RoleVendor,
			VendorID: &vid, VendorRole: domain.VendorRoleStaff})
		for i := 0; i < 3; i++ {
			if r := validate(t, srv, guessTk, fmt.Sprintf("SPOTTO-ZZ%02d", i)); r["result"] != "unknown" {
				t.Fatalf("guess %d: %v", i, r)
			}
		}
		if st := doReqJSON(t, srv, http.MethodPost, "/vendor/validate", guessTk, map[string]any{"code": "SPOTTO-ZZ99"}, nil); st != http.StatusTooManyRequests {
			t.Fatalf("4th unknown code: want 429, got %d", st)
		}
		// Other staff at the venue can still scan.
		c := claim(newTraveller(), placeID, offerID)
		if r := validate(t, srv, staffTk, c.Code); r["result"] != "valid" {
			t.Fatalf("other staff blocked: %v", r)
		}
		var unknown int
		must(t, store.Pool.QueryRow(ctx, `SELECT count(*) FROM deal_scans WHERE scanned_by=$1 AND result='unknown'`, id).Scan(&unknown))
		if unknown != 3 {
			t.Fatalf("unknown scans logged: %d", unknown)
		}
	})
}
