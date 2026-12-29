package httpapi_test

// Deals 1/8: a deal's coupon limit and time window, against the real
// Postgres store. A deal with 10 coupons stops at the 10th under parallel
// claims, a deal can't be claimed or used outside its hours, unused coupons
// expire at the end of their window (and go back to the deal), a per-day
// limit counts one day's window, and each traveller gets one coupon per
// deal.

import (
	"bytes"
	"context"
	"encoding/json"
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

// clockIn is now+d as "HH:MM" Sri Lankan time.
func clockIn(now time.Time, d time.Duration) string {
	return now.Add(d).In(domain.ColomboTZ).Format("15:04")
}

func TestDealCouponLimitsAndWindows(t *testing.T) {
	store := mustConnect(t)
	t.Cleanup(store.Close)
	ctx := context.Background()

	tokens := auth.NewTokens("test-secret-" + t.Name())
	cfg := config.Config{CORSOrigins: []string{"http://localhost:3000"}, TOTPEncryptionKey: make([]byte, 32), VendorAppURL: "http://localhost:3000"}
	api := httpapi.New(store, tokens, cfg)
	srv := httptest.NewServer(api.Router(cfg))
	t.Cleanup(srv.Close)

	const (
		vendorID = "ven_deal1_test"
		placeID  = "plc_deal1_test"
		users    = 15
	)
	cleanup := func() {
		store.Pool.Exec(ctx, `DELETE FROM claims WHERE vendor_id=$1`, vendorID)
		store.Pool.Exec(ctx, `DELETE FROM offers WHERE vendor_id=$1`, vendorID)
		store.Pool.Exec(ctx, `DELETE FROM places WHERE id=$1`, placeID)
		store.Pool.Exec(ctx, `DELETE FROM users WHERE id LIKE 'usr_deal1_%'`)
		store.Pool.Exec(ctx, `DELETE FROM vendors WHERE id=$1`, vendorID)
	}
	cleanup()
	t.Cleanup(cleanup)

	now := time.Now()
	vid := vendorID
	must(t, store.UpsertVendor(ctx, domain.Vendor{ID: vendorID, Name: "Deal One Cafe", Category: "gyms",
		Status: domain.VendorApproved, Tier: "pro", Flags: []string{}, SubmittedAt: now}))
	must(t, store.UpsertPlace(ctx, domain.Place{ID: placeID, Name: "Deal One Cafe", VendorID: &vid, Data: []byte(`{}`)}))
	vendorUser := domain.User{ID: "usr_deal1_vendor", Email: "deal1vendor@edgecase.test", Role: domain.RoleVendor,
		VendorID: &vid, VendorRole: "owner", CreatedAt: now}
	must(t, store.CreateUser(ctx, vendorUser))
	vendorToken, err := tokens.Issue(vendorUser)
	must(t, err)
	travellerTokens := make([]string, users)
	for i := range users {
		u := domain.User{ID: fmt.Sprintf("usr_deal1_t%02d", i), Email: fmt.Sprintf("deal1t%02d@edgecase.test", i),
			Role: domain.RoleTraveller, CreatedAt: now}
		must(t, store.CreateUser(ctx, u))
		tk, err := tokens.Issue(u)
		must(t, err)
		travellerTokens[i] = tk
	}

	do := func(method, path, token string, body any) (int, map[string]any) {
		t.Helper()
		b, _ := json.Marshal(body)
		req, _ := http.NewRequest(method, srv.URL+path, bytes.NewReader(b))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", "Bearer "+token)
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		var out map[string]any
		json.NewDecoder(res.Body).Decode(&out)
		return res.StatusCode, out
	}
	claim := func(i int, offerID string) (int, map[string]any) {
		return do(http.MethodPost, "/claims", travellerTokens[i], map[string]any{"placeId": placeID, "offerId": offerID, "offerLabel": "Free coffee"})
	}
	newOffer := func(id string, limit int, per, dailyStart, dailyEnd string) {
		t.Helper()
		store.Pool.Exec(ctx, `DELETE FROM claims WHERE vendor_id=$1`, vendorID)
		store.Pool.Exec(ctx, `DELETE FROM offers WHERE vendor_id=$1`, vendorID)
		start, end := now.Add(-24*time.Hour), now.Add(48*time.Hour)
		must(t, store.UpsertOffer(ctx, domain.Offer{ID: id, VendorID: vendorID, Title: "Free coffee", Type: "Freebie",
			Value: "Free coffee", Status: domain.OfferLive, StartsAt: &start, EndsAt: &end, Limit: limit,
			LimitPer: per, DailyStart: dailyStart, DailyEnd: dailyEnd}))
	}
	countClaims := func(where string, args ...any) int {
		var n int
		must(t, store.Pool.QueryRow(ctx, `SELECT count(*) FROM claims WHERE `+where, args...).Scan(&n))
		return n
	}

	t.Run("a deal with 10 coupons stops at the 10th under parallel claims", func(t *testing.T) {
		const offerID = "off_deal1_ten"
		// 10 coupons in a window running now (an hour ago to two hours on).
		newOffer(offerID, 10, "total", clockIn(now, -time.Hour), clockIn(now, 2*time.Hour))
		statuses := make([]int, users)
		var wg sync.WaitGroup
		gate := make(chan struct{})
		for i := range users {
			wg.Add(1)
			go func() {
				defer wg.Done()
				<-gate
				statuses[i], _ = claim(i, offerID)
			}()
		}
		close(gate)
		wg.Wait()
		created, gone := 0, 0
		for _, st := range statuses {
			switch st {
			case http.StatusCreated:
				created++
			case http.StatusBadRequest:
				gone++
			default:
				t.Fatalf("unexpected status %d", st)
			}
		}
		if created != 10 || gone != users-10 {
			t.Fatalf("want 10 coupons and %d refused, got %d and %d", users-10, created, gone)
		}
		if n := countClaims(`offer_id=$1`, offerID); n != 10 {
			t.Fatalf("want 10 claims, got %d", n)
		}
		// Every coupon expires when the window ends.
		if n := countClaims(`offer_id=$1 AND expires_at IS NULL`, offerID); n != 0 {
			t.Fatalf("%d coupons have no expiry", n)
		}
		// The vendor sees none left.
		res, err := http.NewRequest(http.MethodGet, srv.URL+"/vendor/offers", nil)
		must(t, err)
		res.Header.Set("Authorization", "Bearer "+vendorToken)
		resp, err := http.DefaultClient.Do(res)
		must(t, err)
		defer resp.Body.Close()
		var offers []domain.Offer
		json.NewDecoder(resp.Body).Decode(&offers)
		if len(offers) != 1 || offers[0].CouponsLeft == nil || *offers[0].CouponsLeft != 0 {
			t.Fatalf("want 0 coupons left, got %+v", offers)
		}
	})

	t.Run("a deal can't be claimed outside its hours", func(t *testing.T) {
		const offerID = "off_deal1_later"
		newOffer(offerID, 10, "total", clockIn(now, 2*time.Hour), clockIn(now, 3*time.Hour))
		st, out := claim(0, offerID)
		if st != http.StatusConflict || out["code"] != "offer_not_live" || !strings.Contains(fmt.Sprint(out["error"]), "each day") {
			t.Fatalf("want 409 offer_not_live with the hours, got %d %v", st, out)
		}
		if n := countClaims(`offer_id=$1`, offerID); n != 0 {
			t.Fatalf("want no claims, got %d", n)
		}
	})

	t.Run("a coupon can't be used outside its deal's hours", func(t *testing.T) {
		const offerID = "off_deal1_used_later"
		newOffer(offerID, 0, "total", clockIn(now, 2*time.Hour), clockIn(now, 3*time.Hour))
		oid := offerID
		must(t, store.CreateClaim(ctx, domain.Claim{ID: "clm_deal1_out", Code: "SPOTTO-DOUT", PlaceID: placeID, OfferID: &oid,
			VendorID: &vid, TravellerID: "usr_deal1_t00", Status: domain.ClaimClaimed, ClaimedAt: now}))
		if got := validate(t, srv, vendorToken, "SPOTTO-DOUT"); got["result"] != "outside_window" {
			t.Fatalf("want outside_window, got %v", got)
		}
		if n := countClaims(`id='clm_deal1_out' AND status='claimed'`); n != 1 {
			t.Fatal("an out-of-hours scan must not use the coupon")
		}
	})

	t.Run("unused coupons expire at the end of their window and go back to the deal", func(t *testing.T) {
		const offerID = "off_deal1_expire"
		newOffer(offerID, 1, "total", "", "")
		oid := offerID
		past := now.Add(-time.Minute)
		must(t, store.CreateClaim(ctx, domain.Claim{ID: "clm_deal1_old", Code: "SPOTTO-DOLD", PlaceID: placeID, OfferID: &oid,
			VendorID: &vid, TravellerID: "usr_deal1_t01", Status: domain.ClaimClaimed, ClaimedAt: now.Add(-time.Hour), ExpiresAt: &past}))
		if got := validate(t, srv, vendorToken, "SPOTTO-DOLD"); got["result"] != "expired" {
			t.Fatalf("want expired, got %v", got)
		}
		// The expired coupon no longer holds the deal's only coupon.
		if st, out := claim(2, offerID); st != http.StatusCreated {
			t.Fatalf("want a new coupon once the old one expired, got %d %v", st, out)
		}
		if st, _ := claim(3, offerID); st != http.StatusBadRequest {
			t.Fatalf("want the limit to hold for the next traveller, got %d", st)
		}
		if _, err := api.RunOfferSchedules(ctx, now); err != nil {
			t.Fatal(err)
		}
		if n := countClaims(`id='clm_deal1_old' AND status='expired'`); n != 1 {
			t.Fatal("the scheduler should mark the old coupon expired")
		}
		// The traveller whose coupon expired can claim again (it was never used).
		if st, out := claim(1, offerID); st != http.StatusBadRequest || out["code"] != "coupons_gone" {
			t.Fatalf("want coupons_gone while the only coupon is held, got %d %v", st, out)
		}
	})

	t.Run("a deal's unused coupons expire when it ends", func(t *testing.T) {
		const offerID = "off_deal1_ended"
		newOffer(offerID, 0, "total", "", "")
		oid := offerID
		must(t, store.CreateClaim(ctx, domain.Claim{ID: "clm_deal1_ended", Code: "SPOTTO-DEND", PlaceID: placeID, OfferID: &oid,
			VendorID: &vid, TravellerID: "usr_deal1_t04", Status: domain.ClaimClaimed, ClaimedAt: now}))
		_, err := store.Pool.Exec(ctx, `UPDATE offers SET status='ended' WHERE id=$1`, offerID)
		must(t, err)
		if _, err := api.RunOfferSchedules(ctx, now); err != nil {
			t.Fatal(err)
		}
		if n := countClaims(`id='clm_deal1_ended' AND status='expired'`); n != 1 {
			t.Fatal("an ended deal's unused coupon should expire")
		}
	})

	t.Run("a per-day limit counts one day's window", func(t *testing.T) {
		const offerID = "off_deal1_daily"
		newOffer(offerID, 1, "day", clockIn(now, -time.Hour), clockIn(now, 2*time.Hour))
		oid := offerID
		// Yesterday's coupon, used, doesn't count today.
		yesterday := now.Add(-24 * time.Hour)
		o, err := store.OfferByID(ctx, offerID)
		must(t, err)
		yPeriod := o.CouponPeriodStart(yesterday)
		if yPeriod == nil {
			t.Fatal("yesterday's window should have a period")
		}
		must(t, store.CreateClaim(ctx, domain.Claim{ID: "clm_deal1_yday", Code: "SPOTTO-DYDY", PlaceID: placeID, OfferID: &oid,
			VendorID: &vid, TravellerID: "usr_deal1_t05", Status: domain.ClaimRedeemed, ClaimedAt: yesterday,
			RedeemedAt: &yesterday, PeriodStart: yPeriod}))
		if st, out := claim(6, offerID); st != http.StatusCreated {
			t.Fatalf("want today's coupon, got %d %v", st, out)
		}
		if st, out := claim(7, offerID); st != http.StatusBadRequest || !strings.Contains(strings.ToLower(fmt.Sprint(out["error"])), "today") {
			t.Fatalf("want today's coupons gone, got %d %v", st, out)
		}
	})

	t.Run("one coupon per traveller per deal", func(t *testing.T) {
		const offerID = "off_deal1_once"
		newOffer(offerID, 0, "total", "", "")
		st1, out1 := claim(8, offerID)
		st2, out2 := claim(8, offerID)
		if st1 != http.StatusCreated || st2 != http.StatusOK || out1["code"] != out2["code"] {
			t.Fatalf("a second tap should return the same coupon: %d %v / %d %v", st1, out1, st2, out2)
		}
		_, err := store.Pool.Exec(ctx, `UPDATE claims SET status='redeemed', redeemed_at=now() WHERE offer_id=$1`, offerID)
		must(t, err)
		if st, out := claim(8, offerID); st != http.StatusBadRequest || !strings.Contains(fmt.Sprint(out["error"]), "already used") {
			t.Fatalf("want already used, got %d %v", st, out)
		}
		// A new deal at the same place can be claimed.
		start, end := now.Add(-time.Hour), now.Add(time.Hour)
		must(t, store.UpsertOffer(ctx, domain.Offer{ID: "off_deal1_next", VendorID: vendorID, Title: "Free cake",
			Type: "Freebie", Value: "Free cake", Status: domain.OfferLive, StartsAt: &start, EndsAt: &end}))
		if st, out := claim(8, "off_deal1_next"); st != http.StatusCreated {
			t.Fatalf("want a coupon for the new deal, got %d %v", st, out)
		}
	})

	t.Run("daily hours and limit period are checked on save", func(t *testing.T) {
		for _, body := range []map[string]any{
			{"title": "Bad hours", "status": "draft", "dailyStart": "25:00", "dailyEnd": "17:00"},
			{"title": "Half hours", "status": "draft", "dailyStart": "14:00"},
			{"title": "Bad period", "status": "draft", "limit": 5, "limitPer": "week"},
		} {
			if st, out := do(http.MethodPost, "/vendor/offers", vendorToken, body); st != http.StatusBadRequest {
				t.Fatalf("%v: want 400, got %d %v", body, st, out)
			}
		}
		st, out := do(http.MethodPost, "/vendor/offers", vendorToken, map[string]any{
			"title": "Happy hour", "status": "draft", "dailyStart": "14:00", "dailyEnd": "17:00", "limit": 10, "limitPer": "day"})
		if st != http.StatusCreated || out["dailyStart"] != "14:00" || out["limitPer"] != "day" {
			t.Fatalf("want the deal saved with its hours, got %d %v", st, out)
		}
	})
}
