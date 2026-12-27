package httpapi_test

// Deals 2/8: claiming a deal gives the traveller a personal coupon whose QR
// carries an unguessable token, sent only to them, with the venue and when
// it expires; their coupon screen can poll it to see staff confirm it.

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/spotto/server/internal/auth"
	"github.com/spotto/server/internal/config"
	"github.com/spotto/server/internal/domain"
	httpapi "github.com/spotto/server/internal/http"
)

func TestDealCouponQR(t *testing.T) {
	store := mustConnect(t)
	t.Cleanup(store.Close)
	ctx := context.Background()

	tokens := auth.NewTokens("test-secret-" + t.Name())
	cfg := config.Config{CORSOrigins: []string{"http://localhost:3000"}, TOTPEncryptionKey: make([]byte, 32), VendorAppURL: "http://localhost:3000"}
	srv := httptest.NewServer(httpapi.New(store, tokens, cfg).Router(cfg))
	t.Cleanup(srv.Close)

	const (
		vendorID = "ven_deal2_test"
		placeID  = "plc_deal2_test"
		offerID  = "off_deal2_test"
	)
	cleanup := func() {
		store.Pool.Exec(ctx, `DELETE FROM claims WHERE vendor_id=$1`, vendorID)
		store.Pool.Exec(ctx, `DELETE FROM offers WHERE vendor_id=$1`, vendorID)
		store.Pool.Exec(ctx, `DELETE FROM places WHERE id=$1`, placeID)
		store.Pool.Exec(ctx, `DELETE FROM users WHERE id LIKE 'usr_deal2_%'`)
		store.Pool.Exec(ctx, `DELETE FROM vendors WHERE id=$1`, vendorID)
	}
	cleanup()
	t.Cleanup(cleanup)

	now := time.Now()
	vid := vendorID
	must(t, store.UpsertVendor(ctx, domain.Vendor{ID: vendorID, Name: "Deal Two Cafe", Category: "gyms",
		Status: domain.VendorApproved, Tier: "pro", Flags: []string{}, SubmittedAt: now}))
	must(t, store.UpsertPlace(ctx, domain.Place{ID: placeID, Name: "Deal Two Cafe", VendorID: &vid, Data: []byte(`{}`)}))
	start, end := now.Add(-time.Hour), now.Add(24*time.Hour)
	must(t, store.UpsertOffer(ctx, domain.Offer{ID: offerID, VendorID: vendorID, Title: "Free dessert", Type: "Freebie",
		Value: "Free dessert", Status: domain.OfferLive, StartsAt: &start, EndsAt: &end, Limit: 10,
		DailyStart: clockIn(now, -time.Hour), DailyEnd: clockIn(now, 2*time.Hour)}))

	issue := func(u domain.User) string {
		t.Helper()
		must(t, store.CreateUser(ctx, u))
		tk, err := tokens.Issue(u)
		must(t, err)
		return tk
	}
	ann := issue(domain.User{ID: "usr_deal2_ann", Email: "deal2ann@edgecase.test", Role: domain.RoleTraveller, CreatedAt: now})
	ben := issue(domain.User{ID: "usr_deal2_ben", Email: "deal2ben@edgecase.test", Role: domain.RoleTraveller, CreatedAt: now})
	vendorTk := issue(domain.User{ID: "usr_deal2_vendor", Email: "deal2vendor@edgecase.test", Role: domain.RoleVendor,
		VendorID: &vid, VendorRole: "owner", CreatedAt: now})

	call := func(method, path, token string, body any) (int, []byte) {
		t.Helper()
		var rd io.Reader
		if body != nil {
			b, _ := json.Marshal(body)
			rd = bytes.NewReader(b)
		}
		req, _ := http.NewRequest(method, srv.URL+path, rd)
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", "Bearer "+token)
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		raw, _ := io.ReadAll(res.Body)
		return res.StatusCode, raw
	}
	type coupon struct {
		ID        string     `json:"id"`
		Code      string     `json:"code"`
		Token     string     `json:"token"`
		PlaceName string     `json:"placeName"`
		Status    string     `json:"status"`
		ExpiresAt *time.Time `json:"expiresAt"`
	}
	claim := func(tk string) coupon {
		t.Helper()
		st, raw := call(http.MethodPost, "/claims", tk, map[string]any{"placeId": placeID, "offerId": offerID, "offerLabel": "Free dessert"})
		if st != http.StatusCreated && st != http.StatusOK {
			t.Fatalf("claim: %d %s", st, raw)
		}
		var c coupon
		must(t, json.Unmarshal(raw, &c))
		return c
	}

	a := claim(ann)
	b := claim(ben)
	t.Run("each coupon has its own unguessable QR token", func(t *testing.T) {
		for _, c := range []coupon{a, b} {
			if !strings.HasPrefix(c.Token, "DEAL-") || len(c.Token) < 30 || strings.Contains(c.Token, c.Code) {
				t.Fatalf("token %q for code %q", c.Token, c.Code)
			}
		}
		if a.Token == b.Token || a.Code == b.Code {
			t.Fatal("two travellers got the same coupon")
		}
		if again := claim(ann); again.Token != a.Token || again.ID != a.ID {
			t.Fatal("a second tap should return the same coupon")
		}
	})

	t.Run("the coupon names the venue and when it expires", func(t *testing.T) {
		if a.PlaceName != "Deal Two Cafe" {
			t.Fatalf("placeName %q", a.PlaceName)
		}
		if a.ExpiresAt == nil || a.ExpiresAt.Before(now) {
			t.Fatalf("expiresAt %v", a.ExpiresAt)
		}
		st, raw := call(http.MethodGet, "/me/claims", ann, nil)
		var mine []coupon
		must(t, json.Unmarshal(raw, &mine))
		if st != http.StatusOK || len(mine) != 1 || mine[0].Token != a.Token || mine[0].PlaceName != "Deal Two Cafe" {
			t.Fatalf("my coupons: %d %s", st, raw)
		}
	})

	t.Run("only the traveller who holds a coupon can read it or its token", func(t *testing.T) {
		if st, _ := call(http.MethodGet, "/me/claims/"+a.ID, ben, nil); st != http.StatusNotFound {
			t.Fatalf("another traveller read the coupon: %d", st)
		}
		st, raw := call(http.MethodGet, "/vendor/offers/"+offerID+"/claims", vendorTk, nil)
		if st != http.StatusOK || strings.Contains(string(raw), a.Token) {
			t.Fatalf("the vendor's claim list must not carry QR tokens: %d %s", st, raw)
		}
	})

	t.Run("the coupon screen sees staff confirm it", func(t *testing.T) {
		st, raw := call(http.MethodGet, "/me/claims/"+a.ID, ann, nil)
		var c coupon
		must(t, json.Unmarshal(raw, &c))
		if st != http.StatusOK || c.Status != "claimed" {
			t.Fatalf("before the scan: %d %s", st, raw)
		}
		if got := validate(t, srv, vendorTk, a.Code); got["result"] != "valid" {
			t.Fatalf("scan: %v", got)
		}
		_, raw = call(http.MethodGet, "/me/claims/"+a.ID, ann, nil)
		must(t, json.Unmarshal(raw, &c))
		if c.Status != "redeemed" {
			t.Fatalf("after the scan: %s", raw)
		}
	})
}
