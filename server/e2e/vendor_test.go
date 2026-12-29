//go:build e2e

package e2e

import (
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"
)

var (
	adminOnce   sync.Once
	adminShared *client
)

// admin signs in once per run and reuses the session, the way an admin
// keeps the Command Center open.
func admin(t *testing.T) *client {
	t.Helper()
	adminOnce.Do(func() { adminShared = signInAdmin(t) })
	if adminShared == nil {
		t.Fatal("admin sign-in failed earlier in this run")
	}
	return adminShared.in(t)
}

// placeOf finds the spot travellers see for a vendor's business, by
// searching the spot list for its name.
func placeOf(t *testing.T, c *client, v *account) string {
	t.Helper()
	var id string
	eventually(t, 20*time.Second, "the business's spot in the spot list", func() bool {
		r := c.get("/places?q=" + url.QueryEscape(v.Business))
		if r.Status != http.StatusOK {
			return false
		}
		var list []map[string]any
		if json.Unmarshal(r.Body, &list) != nil {
			var paged map[string]any
			if json.Unmarshal(r.Body, &paged) != nil {
				return false
			}
			items, _ := paged["items"].([]any)
			for _, it := range items {
				if m, ok := it.(map[string]any); ok {
					list = append(list, m)
				}
			}
		}
		for _, m := range list {
			if str(m, "vendorId") == v.VendorID {
				id = str(m, "id")
				return id != ""
			}
		}
		return false
	})
	return id
}

// liveVendor is a vendor that signed up and was approved by the admin.
func liveVendor(t *testing.T) *account {
	t.Helper()
	v := signUpVendor(t, "coffee")
	approveVendor(t, admin(t), v.VendorID)
	return v
}

// TestVendorSignUpAndApproval: a business signs up, waits for review,
// signs in again, is approved by the admin and can then run deals.
func TestVendorSignUpAndApproval(t *testing.T) {
	v := signUpVendor(t, "coffee")

	t.Run("sign-up makes a pending business owned by the new login", func(t *testing.T) {
		v := v.in(t)
		me := v.mustGet("/me").M(t)
		if str(me, "role") != "vendor" || str(me, "vendorRole") != "owner" {
			t.Fatalf("role=%q vendorRole=%q", str(me, "role"), str(me, "vendorRole"))
		}
		if str(me, "vendorStatus") != "pending" {
			t.Fatalf("vendorStatus=%q, want pending", str(me, "vendorStatus"))
		}
		biz := v.mustGet("/vendor/business").M(t)
		if str(biz, "id") != v.VendorID || str(biz, "status") != "pending" {
			t.Fatalf("business %s status %q", str(biz, "id"), str(biz, "status"))
		}
	})

	t.Run("vendor signs in again with email and password", func(t *testing.T) {
		v := v.in(t)
		c := login(t, v.Email, v.Password)
		me := c.mustGet("/me").M(t)
		if str(me, "vendorId") != v.VendorID {
			t.Fatalf("signed in to vendor %q, want %q", str(me, "vendorId"), v.VendorID)
		}
	})

	t.Run("a pending business cannot put out deals or scan codes", func(t *testing.T) {
		v := v.in(t)
		r := v.post("/vendor/offers", map[string]any{"title": "10% off", "type": "Percentage", "value": "10", "status": "live"})
		if r.Status != http.StatusForbidden || str(r.M(t), "error") != "vendor_not_approved" {
			t.Fatalf("pending vendor created an offer: %d %s", r.Status, truncate(r.Body))
		}
		must(t, v.post("/vendor/validate", map[string]string{"code": "SPOTTO-AAAA"}), http.StatusForbidden)
	})

	t.Run("a traveller cannot use vendor or admin endpoints", func(t *testing.T) {
		v := v.in(t)
		tr := signUpTraveller(t)
		must(t, tr.get("/vendor/business"), http.StatusForbidden, http.StatusUnauthorized)
		must(t, tr.get("/admin/vendors"), http.StatusForbidden, http.StatusUnauthorized)
		must(t, v.get("/admin/vendors"), http.StatusForbidden, http.StatusUnauthorized)
	})

	t.Run("the admin sees the business in the review queue and approves it", func(t *testing.T) {
		v := v.in(t)
		a := admin(t)
		list := a.mustGet("/admin/vendors")
		if !strings.Contains(string(list.Body), v.VendorID) {
			t.Fatalf("new business missing from /admin/vendors")
		}
		approveVendor(t, a, v.VendorID)
		if got := str(v.mustGet("/me").M(t), "vendorStatus"); got != "approved" {
			t.Fatalf("vendorStatus after approval=%q", got)
		}
	})

	t.Run("an approved business shows up as a spot travellers can open", func(t *testing.T) {
		v := v.in(t)
		tr := signUpTraveller(t)
		id := placeOf(t, tr.client, v)
		p := tr.mustGet("/places/" + id).M(t)
		if str(p, "name") != v.Business {
			t.Fatalf("spot name %q, want %q", str(p, "name"), v.Business)
		}
	})

	t.Run("suspending takes the business offline and reinstating brings it back", func(t *testing.T) {
		v := v.in(t)
		a := admin(t)
		must(t, a.post("/admin/vendors/"+v.VendorID+"/suspend", map[string]string{"reason": "e2e check"}), http.StatusOK)
		if got := str(v.mustGet("/me").M(t), "vendorStatus"); got != "suspended" {
			t.Fatalf("vendorStatus after suspend=%q", got)
		}
		must(t, v.post("/vendor/validate", map[string]string{"code": "SPOTTO-AAAA"}), http.StatusForbidden)
		must(t, a.post("/admin/vendors/"+v.VendorID+"/reinstate", map[string]any{}), http.StatusOK)
		if got := str(v.mustGet("/me").M(t), "vendorStatus"); got != "approved" {
			t.Fatalf("vendorStatus after reinstate=%q", got)
		}
	})

	t.Run("a rejected application stays out", func(t *testing.T) {
		other := signUpVendor(t, "coffee")
		must(t, admin(t).post("/admin/vendors/"+other.VendorID+"/reject", map[string]string{"reason": "e2e check"}), http.StatusOK)
		if got := str(other.mustGet("/me").M(t), "vendorStatus"); got != "rejected" {
			t.Fatalf("vendorStatus after reject=%q", got)
		}
		must(t, other.post("/vendor/offers", map[string]any{"title": "x"}), http.StatusForbidden)
	})
}

// TestDealClaimAndScan: a vendor puts out a deal, a traveller claims a
// coupon, staff scan it once, and a second scan is refused.
func TestDealClaimAndScan(t *testing.T) {
	v := liveVendor(t)
	offer := v.mustPost("/vendor/offers", map[string]any{
		"title": "Free king coconut", "type": "Freebie", "value": "King coconut",
		"status": "live", "terms": "One per visit",
	}, http.StatusCreated).M(t)
	offerID := str(offer, "id")
	if str(offer, "status") != "live" {
		t.Fatalf("new offer status %q, want live", str(offer, "status"))
	}

	tr := signUpTraveller(t)
	placeID := placeOf(t, tr.client, v)
	var code string
	t.Run("traveller claims a coupon", func(t *testing.T) {
		tr := tr.in(t)
		r := tr.mustPost("/claims", map[string]any{
			"placeId": placeID, "offerId": offerID, "offerLabel": "Free king coconut", "offerValue": "King coconut",
		}, http.StatusOK, http.StatusCreated)
		code = str(r.M(t), "code")
		if !strings.HasPrefix(code, "SPOTTO-") {
			t.Fatalf("coupon code %q", code)
		}
		st := tr.mustGet("/claims/" + code + "/status").M(t)
		if s := str(st, "status"); s != "active" && s != "claimed" {
			t.Fatalf("new coupon status %q", s)
		}
	})

	t.Run("claiming again returns the same coupon", func(t *testing.T) {
		tr := tr.in(t)
		r := tr.mustPost("/claims", map[string]any{"placeId": placeID, "offerId": offerID,
			"offerLabel": "Free king coconut", "offerValue": "King coconut"}, http.StatusOK, http.StatusCreated)
		if got := str(r.M(t), "code"); got != code {
			t.Fatalf("second claim gave %q, want the same %q", got, code)
		}
	})

	t.Run("another vendor's scanner says it is not theirs", func(t *testing.T) {
		other := liveVendor(t)
		r := other.mustPost("/vendor/validate", map[string]string{"code": code})
		if got := str(r.M(t), "result"); got != "wrong_vendor" {
			t.Fatalf("other vendor scan result %q", got)
		}
	})

	t.Run("staff scan the coupon once", func(t *testing.T) {
		v := v.in(t)
		tr := tr.in(t)
		r := v.mustPost("/vendor/validate", map[string]string{"code": code})
		if got := str(r.M(t), "result"); got != "valid" {
			t.Fatalf("scan result %q: %s", got, truncate(r.Body))
		}
		st := tr.mustGet("/claims/" + code + "/status").M(t)
		if s := str(st, "status"); s != "redeemed" {
			t.Fatalf("coupon status after scan %q", s)
		}
	})

	t.Run("a second scan of the same coupon is refused", func(t *testing.T) {
		v := v.in(t)
		r := v.mustPost("/vendor/validate", map[string]string{"code": code})
		if got := str(r.M(t), "result"); got != "already_redeemed" {
			t.Fatalf("second scan result %q", got)
		}
	})

	t.Run("a made-up code is unknown", func(t *testing.T) {
		v := v.in(t)
		r := v.mustPost("/vendor/validate", map[string]string{"code": "SPOTTO-ZZZZZZ"})
		if got := str(r.M(t), "result"); got != "unknown" {
			t.Fatalf("made-up code result %q", got)
		}
	})

	t.Run("the vendor sees the redemption", func(t *testing.T) {
		v := v.in(t)
		r := v.mustGet("/vendor/redemptions")
		if !strings.Contains(string(r.Body), code) {
			t.Fatalf("redemption list lacks %s: %s", code, truncate(r.Body))
		}
	})

	t.Run("a deal without a title is refused", func(t *testing.T) {
		v := v.in(t)
		must(t, v.post("/vendor/offers", map[string]any{"type": "Freebie"}), http.StatusBadRequest)
	})
}

// TestLoyaltyCard: a vendor turns on a stamp card, a traveller shows their
// personal QR, staff scan it and a stamp is added, and the same QR cannot
// be scanned twice.
func TestLoyaltyCard(t *testing.T) {
	v := liveVendor(t)
	v.mustPut("/vendor/loyalty", map[string]any{"stampsNeeded": 5, "reward": "Free coffee", "active": true})

	tr := signUpTraveller(t)
	placeID := placeOf(t, tr.client, v)
	qr := tr.mustPost("/me/loyalty/"+placeID+"/qr", map[string]any{}).M(t)
	token := str(qr, "token")
	if token == "" {
		t.Fatalf("no loyalty QR token: %v", qr)
	}

	r := v.mustPost("/vendor/validate", map[string]string{"code": token}).M(t)
	if str(r, "result") != "loyalty" || str(r, "loyalty.step") != "stamped" || num(r, "loyalty.stamps") != 1 {
		t.Fatalf("first loyalty scan: %v", r)
	}

	again := v.mustPost("/vendor/validate", map[string]string{"code": token}).M(t)
	if str(again, "loyalty.step") != "qr_used" {
		t.Fatalf("reused QR step %q, want qr_used", str(again, "loyalty.step"))
	}

	// A fresh QR straight away is the same visit, so no second stamp.
	qr2 := str(tr.mustPost("/me/loyalty/"+placeID+"/qr", map[string]any{}).M(t), "token")
	soon := v.mustPost("/vendor/validate", map[string]string{"code": qr2}).M(t)
	if str(soon, "loyalty.step") != "too_soon" || num(soon, "loyalty.stamps") != 1 {
		t.Fatalf("second visit in minutes: %v", soon)
	}

	t.Run("a place without a card gives no QR", func(t *testing.T) {
		tr := tr.in(t)
		other := liveVendor(t)
		must(t, tr.post("/me/loyalty/"+placeOf(t, tr.client, other)+"/qr", map[string]any{}), http.StatusConflict)
	})
}
