package httpapi_test

// Deals 5/8: per deal and month, coupons claimed, visits the customer
// confirmed and visits staff scanned, always apart (a claim is not a
// visit, and a customer's word never adds to the scans); vendors see only
// their own; admin sees every vendor with the scan rate and a flag for
// many claims with few scans.

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/spotto/server/internal/auth"
	"github.com/spotto/server/internal/config"
	"github.com/spotto/server/internal/domain"
	httpapi "github.com/spotto/server/internal/http"
)

type dealMonth struct {
	Month             string `json:"month"`
	OfferID           string `json:"offerId"`
	Claimed           int    `json:"claimed"`
	CustomerConfirmed int    `json:"customerConfirmed"`
	StaffScanned      int    `json:"staffScanned"`
}

func TestDealNumbers(t *testing.T) {
	t.Setenv("DEAL_SCAN_RATE_ALERT_PERCENT", "")
	t.Setenv("DEAL_SCAN_ALERT_MIN_CLAIMS", "")
	store := mustConnect(t)
	t.Cleanup(store.Close)
	ctx := context.Background()
	tokens := auth.NewTokens("test-secret-" + t.Name())
	cfg := config.Config{CORSOrigins: []string{"http://localhost:3000"}, TOTPEncryptionKey: make([]byte, 32),
		VendorAppURL: "http://localhost:3000", SuperAdminEmails: []string{"super@dealnum.test"}}
	srv := httptest.NewServer(httpapi.New(store, tokens, cfg).Router(cfg))
	t.Cleanup(srv.Close)

	cleanup := func() {
		for _, q := range []string{
			`DELETE FROM claims WHERE vendor_id LIKE 'ven_dn5_%'`,
			`DELETE FROM offers WHERE vendor_id LIKE 'ven_dn5_%'`,
			`DELETE FROM places WHERE id LIKE 'plc_dn5_%'`,
			`DELETE FROM users WHERE id LIKE 'usr_dn5_%'`,
			`DELETE FROM vendors WHERE id LIKE 'ven_dn5_%'`,
		} {
			if _, err := store.Pool.Exec(ctx, q); err != nil {
				t.Logf("cleanup %q: %v", q, err)
			}
		}
	}
	cleanup()
	t.Cleanup(cleanup)

	now := time.Now()
	col := now.In(domain.ColomboTZ)
	monthStart := time.Date(col.Year(), col.Month(), 1, 0, 0, 0, 0, domain.ColomboTZ)
	thisMonth, lastMonth := monthStart.Format("2006-01"), monthStart.AddDate(0, -1, 0).Format("2006-01")
	inThis := monthStart.Add(time.Minute)
	inLast := monthStart.AddDate(0, -1, 0).Add(48 * time.Hour)

	issue := func(u domain.User) string {
		t.Helper()
		u.CreatedAt = now
		must(t, store.CreateUser(ctx, u))
		tk, err := tokens.Issue(u)
		must(t, err)
		return tk
	}
	vendor := func(id, name string) (place string) {
		t.Helper()
		v := id
		must(t, store.UpsertVendor(ctx, domain.Vendor{ID: id, Name: name, Category: "gyms", Status: domain.VendorApproved,
			Tier: "pro", Flags: []string{}, SubmittedAt: now}))
		place = "plc_" + id[4:]
		must(t, store.UpsertPlace(ctx, domain.Place{ID: place, Name: name, VendorID: &v, Data: []byte(`{}`)}))
		return place
	}
	offer := func(id, vendorID, title string) {
		t.Helper()
		st, en := now.AddDate(0, -3, 0), now.AddDate(0, 1, 0)
		must(t, store.UpsertOffer(ctx, domain.Offer{ID: id, VendorID: vendorID, Title: title, Type: "Freebie", Value: title,
			Status: domain.OfferLive, StartsAt: &st, EndsAt: &en, Limit: 500}))
	}
	n := 0
	// claim adds one coupon: scanned by staff or not, and the customer's
	// answer (nil: not answered).
	claim := func(vendorID, place, offerID string, at time.Time, status domain.ClaimStatus, said *bool) {
		t.Helper()
		n++
		v, o := vendorID, offerID
		c := domain.Claim{ID: fmt.Sprintf("clm_dn5_%04d", n), Code: fmt.Sprintf("SPOTTO-N%03d", n), PlaceID: place, VendorID: &v,
			OfferID: &o, OfferLabel: "label", TravellerID: "usr_dn5_t", Status: status, ClaimedAt: at}
		if status == domain.ClaimRedeemed {
			r := at.Add(30 * time.Minute)
			c.RedeemedAt = &r
		}
		must(t, store.CreateClaim(ctx, c))
		if said != nil {
			_, err := store.Pool.Exec(ctx, `UPDATE claims SET confirmed_by_customer = $2, customer_asked_at = $3 WHERE id = $1`,
				c.ID, *said, at.Add(2*time.Hour))
			must(t, err)
		}
	}
	yes, no := true, false

	placeA := vendor("ven_dn5_a", "Numbers Cafe")
	placeB := vendor("ven_dn5_b", "Other Gym")
	offer("off_dn5_tea", "ven_dn5_a", "Free tea")
	offer("off_dn5_cake", "ven_dn5_a", "Cake deal")
	offer("off_dn5_b", "ven_dn5_b", "Free class")
	issue(domain.User{ID: "usr_dn5_t", Email: "dn5t@edgecase.test", Role: domain.RoleTraveller})
	va, vb := "ven_dn5_a", "ven_dn5_b"
	ownerA := issue(domain.User{ID: "usr_dn5_oa", Email: "dn5oa@edgecase.test", Role: domain.RoleVendor, VendorID: &va, VendorRole: domain.VendorRoleOwner})
	ownerB := issue(domain.User{ID: "usr_dn5_ob", Email: "dn5ob@edgecase.test", Role: domain.RoleVendor, VendorID: &vb, VendorRole: domain.VendorRoleOwner})
	super := issue(domain.User{ID: "usr_dn5_super", Email: "super@dealnum.test", Role: domain.RoleAdmin})
	plainAdmin := issue(domain.User{ID: "usr_dn5_admin", Email: "admin@dealnum.test", Role: domain.RoleAdmin})

	// Vendor A, this month: tea 5 claims (2 scanned, one of those the
	// customer said no; 1 not scanned but the customer said yes; 1 void),
	// cake 1 claim, scanned and confirmed.
	claim(va, placeA, "off_dn5_tea", inThis, domain.ClaimRedeemed, &yes)
	claim(va, placeA, "off_dn5_tea", inThis, domain.ClaimRedeemed, &no)
	claim(va, placeA, "off_dn5_tea", inThis, domain.ClaimClaimed, &yes)
	claim(va, placeA, "off_dn5_tea", inThis, domain.ClaimClaimed, nil)
	claim(va, placeA, "off_dn5_tea", inThis, domain.ClaimStatus("expired"), nil)
	claim(va, placeA, "off_dn5_tea", inThis, domain.ClaimStatus("void"), &yes)
	claim(va, placeA, "off_dn5_cake", inThis, domain.ClaimRedeemed, &yes)
	// Last month: tea 2 claims, none scanned.
	claim(va, placeA, "off_dn5_tea", inLast, domain.ClaimClaimed, &yes)
	claim(va, placeA, "off_dn5_tea", inLast, domain.ClaimClaimed, nil)
	// Vendor B, this month: 4 claims, 1 scanned.
	for i := range 4 {
		st := domain.ClaimClaimed
		if i == 0 {
			st = domain.ClaimRedeemed
		}
		claim(vb, placeB, "off_dn5_b", inThis, st, &yes)
	}

	t.Run("vendor sees their own numbers per deal and month, apart", func(t *testing.T) {
		var res struct {
			Months []string `json:"months"`
			Deals  []struct {
				OfferID string      `json:"offerId"`
				Title   string      `json:"title"`
				Months  []dealMonth `json:"months"`
			} `json:"deals"`
			Totals []dealMonth `json:"totals"`
		}
		if code := doReqJSON(t, srv, http.MethodGet, "/vendor/deal-numbers?months=2", ownerA, nil, &res); code != http.StatusOK {
			t.Fatalf("status %d", code)
		}
		if len(res.Months) != 2 || res.Months[0] != lastMonth || res.Months[1] != thisMonth {
			t.Fatalf("months = %v", res.Months)
		}
		if len(res.Deals) != 2 || res.Deals[0].Title != "Cake deal" || res.Deals[1].Title != "Free tea" {
			t.Fatalf("deals = %+v", res.Deals)
		}
		want := map[string][2]dealMonth{
			"off_dn5_cake": {{Month: lastMonth}, {Month: thisMonth, Claimed: 1, CustomerConfirmed: 1, StaffScanned: 1}},
			"off_dn5_tea":  {{Month: lastMonth, Claimed: 2, CustomerConfirmed: 1}, {Month: thisMonth, Claimed: 5, CustomerConfirmed: 2, StaffScanned: 2}},
		}
		for _, d := range res.Deals {
			for i, m := range d.Months {
				w := want[d.OfferID][i]
				if m.Month != w.Month || m.Claimed != w.Claimed || m.CustomerConfirmed != w.CustomerConfirmed || m.StaffScanned != w.StaffScanned {
					t.Errorf("%s %s = %+v, want %+v", d.OfferID, m.Month, m, w)
				}
			}
		}
		if tot := res.Totals[1]; tot.Claimed != 6 || tot.CustomerConfirmed != 3 || tot.StaffScanned != 3 {
			t.Errorf("this month's totals = %+v", tot)
		}
		// Nothing of vendor B's.
		for _, d := range res.Deals {
			if d.OfferID == "off_dn5_b" {
				t.Errorf("vendor A sees vendor B's deal")
			}
		}
		if code := doReqJSON(t, srv, http.MethodGet, "/vendor/deal-numbers?months=99", ownerA, nil, nil); code != http.StatusBadRequest {
			t.Errorf("months=99: %d, want 400", code)
		}
		var b struct {
			Deals []struct {
				OfferID string `json:"offerId"`
			} `json:"deals"`
		}
		doReqJSON(t, srv, http.MethodGet, "/vendor/deal-numbers", ownerB, nil, &b)
		if len(b.Deals) != 1 || b.Deals[0].OfferID != "off_dn5_b" {
			t.Errorf("vendor B deals = %+v", b.Deals)
		}
	})

	t.Run("a customer's answer never adds a scanned visit", func(t *testing.T) {
		from, to := monthStart, monthStart.AddDate(0, 1, 0)
		scanned, err := store.ScannedVisits(ctx, va, from, to)
		must(t, err)
		if scanned != 3 {
			t.Errorf("ScannedVisits = %d, want 3 (staff scans only)", scanned)
		}
	})

	type adminRow struct {
		VendorID          string `json:"vendorId"`
		VendorName        string `json:"vendorName"`
		Claimed           int    `json:"claimed"`
		CustomerConfirmed int    `json:"customerConfirmed"`
		StaffScanned      int    `json:"staffScanned"`
		ScanRate          *int   `json:"scanRate"`
		LowScanRate       bool   `json:"lowScanRate"`
	}
	type adminRes struct {
		Month     string     `json:"month"`
		Threshold int        `json:"threshold"`
		MinClaims int        `json:"minClaims"`
		Vendors   []adminRow `json:"vendors"`
	}
	ours := func(r adminRes) map[string]adminRow {
		out := map[string]adminRow{}
		for _, v := range r.Vendors {
			if v.VendorID == va || v.VendorID == vb {
				out[v.VendorID] = v
			}
		}
		return out
	}

	t.Run("admin sees every vendor with the scan rate", func(t *testing.T) {
		var res adminRes
		if code := doReqJSON(t, srv, http.MethodGet, "/admin/deal-numbers?month="+thisMonth+"&threshold=40&minClaims=4", super, nil, &res); code != http.StatusOK {
			t.Fatalf("status %d", code)
		}
		if res.Month != thisMonth || res.Threshold != 40 || res.MinClaims != 4 {
			t.Errorf("header = %+v", res)
		}
		got := ours(res)
		a, b := got[va], got[vb]
		if a.VendorName != "Numbers Cafe" || a.Claimed != 6 || a.CustomerConfirmed != 3 || a.StaffScanned != 3 || a.ScanRate == nil || *a.ScanRate != 50 || a.LowScanRate {
			t.Errorf("vendor A = %+v", a)
		}
		if b.Claimed != 4 || b.StaffScanned != 1 || b.CustomerConfirmed != 4 || b.ScanRate == nil || *b.ScanRate != 25 || !b.LowScanRate {
			t.Errorf("vendor B = %+v (4 claims, 1 scan: flagged at 40%%)", b)
		}
		// Too few claims to flag.
		doReqJSON(t, srv, http.MethodGet, "/admin/deal-numbers?month="+thisMonth+"&threshold=40&minClaims=5", super, nil, &res)
		if ours(res)[vb].LowScanRate {
			t.Errorf("flagged under the minimum claims")
		}
		// Defaults from env (30%, 10 claims).
		doReqJSON(t, srv, http.MethodGet, "/admin/deal-numbers?month="+thisMonth, super, nil, &res)
		if res.Threshold != 30 || res.MinClaims != 10 {
			t.Errorf("defaults = %d / %d", res.Threshold, res.MinClaims)
		}
		t.Setenv("DEAL_SCAN_RATE_ALERT_PERCENT", "60")
		t.Setenv("DEAL_SCAN_ALERT_MIN_CLAIMS", "2")
		doReqJSON(t, srv, http.MethodGet, "/admin/deal-numbers?month="+thisMonth, super, nil, &res)
		if g := ours(res); !g[va].LowScanRate || !g[vb].LowScanRate {
			t.Errorf("env thresholds not used: %+v", g)
		}
		// Last month: A's 2 claims and no scans.
		doReqJSON(t, srv, http.MethodGet, "/admin/deal-numbers?month="+lastMonth, super, nil, &res)
		if g := ours(res); g[va].Claimed != 2 || g[va].StaffScanned != 0 || *g[va].ScanRate != 0 || len(g) != 1 {
			t.Errorf("last month = %+v", g)
		}
	})

	t.Run("bad input and permissions", func(t *testing.T) {
		for _, q := range []string{"month=December", "threshold=101", "minClaims=0"} {
			if code := doReqJSON(t, srv, http.MethodGet, "/admin/deal-numbers?"+q, super, nil, nil); code != http.StatusBadRequest {
				t.Errorf("%s: %d, want 400", q, code)
			}
		}
		if code := doReqJSON(t, srv, http.MethodGet, "/admin/deal-numbers", ownerA, nil, nil); code != http.StatusForbidden {
			t.Errorf("vendor on the admin view: %d", code)
		}
		if code := doReqJSON(t, srv, http.MethodGet, "/admin/deal-numbers", plainAdmin, nil, nil); code != http.StatusForbidden {
			t.Errorf("admin without vendors.view: %d", code)
		}
	})
}
