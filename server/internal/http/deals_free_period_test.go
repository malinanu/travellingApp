package httpapi_test

// Deals 6/8: the free period for deals ends at the admin-set staff-scanned
// visits in a calendar month or months after the first deal, whichever
// comes first; only staff scans count; after it a vendor without a plan
// keeps its listing but can't put out new deals.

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

func TestDealsFreePeriod(t *testing.T) {
	store := mustConnect(t)
	t.Cleanup(store.Close)
	ctx := context.Background()

	tokens := auth.NewTokens("test-secret-" + t.Name())
	cfg := config.Config{CORSOrigins: []string{"http://localhost:3000"}, TOTPEncryptionKey: make([]byte, 32),
		VendorAppURL: "http://localhost:3000", AdminAppURL: "http://localhost:3001",
		SuperAdminEmails: []string{"deal6admin@edgecase.test"}}
	api := httpapi.New(store, tokens, cfg)
	srv := httptest.NewServer(api.Router(cfg))
	t.Cleanup(srv.Close)

	const (
		vendorID = "ven_deal6_visits"
		monthsID = "ven_deal6_months"
		placeID  = "plc_deal6_visits"
		monthsPl = "plc_deal6_months"
	)
	ids := []string{vendorID, monthsID}
	cleanup := func() {
		store.Pool.Exec(ctx, `DELETE FROM river_job WHERE kind = 'email.message' AND args->>'message_id' IN
			(SELECT id FROM email_messages WHERE idempotency_key LIKE '%ven_deal6_%')`)
		store.Pool.Exec(ctx, `DELETE FROM email_messages WHERE idempotency_key LIKE '%ven_deal6_%'`)
		store.Pool.Exec(ctx, `DELETE FROM platform_settings WHERE key = $1`, domain.DealsSettingsKey)
		store.Pool.Exec(ctx, `DELETE FROM vendor_subscriptions WHERE vendor_id = ANY($1)`, ids)
		store.Pool.Exec(ctx, `DELETE FROM vendor_notifications WHERE vendor_id = ANY($1)`, ids)
		store.Pool.Exec(ctx, `DELETE FROM vendor_free_periods WHERE vendor_id = ANY($1)`, ids)
		store.Pool.Exec(ctx, `DELETE FROM deal_scans WHERE vendor_id = ANY($1)`, ids)
		store.Pool.Exec(ctx, `DELETE FROM engine_events WHERE vendor_id = ANY($1)`, ids)
		store.Pool.Exec(ctx, `DELETE FROM claims WHERE vendor_id = ANY($1)`, ids)
		store.Pool.Exec(ctx, `DELETE FROM offers WHERE vendor_id = ANY($1)`, ids)
		store.Pool.Exec(ctx, `DELETE FROM places WHERE id IN ($1,$2)`, placeID, monthsPl)
		store.Pool.Exec(ctx, `DELETE FROM users WHERE id LIKE 'usr_deal6_%'`)
		store.Pool.Exec(ctx, `DELETE FROM vendors WHERE id = ANY($1)`, ids)
	}
	cleanup()
	t.Cleanup(cleanup)

	now := time.Now()
	for _, v := range []struct{ id, place, name string }{{vendorID, placeID, "Deal Six Cafe"}, {monthsID, monthsPl, "Deal Six Months"}} {
		id := v.id
		must(t, store.UpsertVendor(ctx, domain.Vendor{ID: v.id, Name: v.name, Category: "gyms",
			Status: domain.VendorApproved, Tier: "pro", Flags: []string{}, SubmittedAt: now}))
		must(t, store.UpsertPlace(ctx, domain.Place{ID: v.place, Name: v.name, VendorID: &id, Data: []byte(`{}`)}))
	}
	issue := func(u domain.User) string {
		t.Helper()
		u.CreatedAt = now
		must(t, store.CreateUser(ctx, u))
		tk, err := tokens.Issue(u)
		must(t, err)
		return tk
	}
	vid, mid := vendorID, monthsID
	ownerTk := issue(domain.User{ID: "usr_deal6_owner", Name: "Kamal", Email: "deal6owner@edgecase.test",
		Role: domain.RoleVendor, VendorID: &vid, VendorRole: "owner"})
	staffTk := issue(domain.User{ID: "usr_deal6_staff", Name: "Nimal", Email: "deal6staff@edgecase.test",
		Role: domain.RoleVendor, VendorID: &vid, VendorRole: domain.VendorRoleStaff})
	issue(domain.User{ID: "usr_deal6_mowner", Email: "deal6mowner@edgecase.test",
		Role: domain.RoleVendor, VendorID: &mid, VendorRole: "owner"})
	adminTk := issue(domain.User{ID: "usr_deal6_admin", Email: "deal6admin@edgecase.test", Role: domain.RoleAdmin})
	travellers := 0
	newTraveller := func() string {
		travellers++
		return issue(domain.User{ID: fmt.Sprintf("usr_deal6_t%d", travellers),
			Email: fmt.Sprintf("deal6t%d@edgecase.test", travellers), Role: domain.RoleTraveller})
	}

	// Three visits a month for this test; no heads-up.
	if st := doReqJSON(t, srv, http.MethodPut, "/admin/settings/deals", adminTk,
		map[string]any{"freeVisitsPerMonth": 3, "freeMonths": 6, "warnVisitsLeft": 0, "warnDaysLeft": 0, "openEndedDealDays": 30}, nil); st != http.StatusOK {
		t.Fatalf("save settings: %d", st)
	}

	access := func(tk string) domain.VendorDealsAccess {
		t.Helper()
		var a domain.VendorDealsAccess
		if st := doReqJSON(t, srv, http.MethodGet, "/vendor/deals-access", tk, nil, &a); st != http.StatusOK {
			t.Fatalf("deals access: %d", st)
		}
		return a
	}
	createOffer := func(status string, ends *time.Time) (string, int) {
		t.Helper()
		var o struct {
			ID string `json:"id"`
		}
		body := map[string]any{"title": "Free dessert", "type": "Freebie", "value": "Free dessert", "status": status, "limit": 50}
		if ends != nil {
			body["endsAt"] = ends.Format(time.RFC3339)
		}
		st := doReqJSON(t, srv, http.MethodPost, "/vendor/offers", ownerTk, body, &o)
		return o.ID, st
	}
	claim := func(tk, off string) (id, token string) {
		t.Helper()
		var c struct {
			ID    string `json:"id"`
			Token string `json:"token"`
		}
		st := doReqJSON(t, srv, http.MethodPost, "/claims", tk, map[string]any{"placeId": placeID, "offerId": off, "offerLabel": "Free dessert"}, &c)
		if st != http.StatusCreated && st != http.StatusOK {
			t.Fatalf("claim: %d", st)
		}
		return c.ID, c.Token
	}
	exec := func(q string, args ...any) {
		t.Helper()
		_, err := store.Pool.Exec(ctx, q, args...)
		must(t, err)
	}
	emails := func(key string) int {
		var n int
		must(t, store.Pool.QueryRow(ctx, `SELECT count(*) FROM email_messages WHERE email_key = $1 AND idempotency_key LIKE '%' || $2 || '%'`, key, vendorID).Scan(&n))
		return n
	}

	if a := access(ownerTk); a.Status != domain.DealsNotStarted || !a.CanOfferDeals || a.VisitLimit != 3 {
		t.Fatalf("before any deal: %+v", a)
	}

	// The first live deal starts the months. One with no end date, one that
	// ends in 10 days.
	openID, st := createOffer("live", nil)
	if st != http.StatusCreated {
		t.Fatalf("create open-ended deal: %d", st)
	}
	tenDays := now.Add(10 * 24 * time.Hour).Truncate(time.Second)
	datedID, st := createOffer("live", &tenDays)
	if st != http.StatusCreated {
		t.Fatalf("create dated deal: %d", st)
	}
	a := access(ownerTk)
	if a.Status != domain.DealsFree || a.FirstDealAt == nil || a.FreeEndsAt == nil {
		t.Fatalf("after first deal: %+v", a)
	}
	if want := domain.FreePeriodMonthsEnd(*a.FirstDealAt, 6); !a.FreeEndsAt.Equal(want) {
		t.Fatalf("free ends %v, want %v", a.FreeEndsAt, want)
	}

	t.Run("only staff scans count, not claims or refused scans", func(t *testing.T) {
		trav := newTraveller()
		id, token := claim(trav, openID)
		for i := 0; i < 3; i++ {
			claim(newTraveller(), openID) // claimed, never scanned
		}
		// A coupon marked used without a staff scan doesn't count either.
		exec(`UPDATE claims SET status = 'redeemed', redeemed_at = now() WHERE id IN
			(SELECT id FROM claims WHERE vendor_id = $1 AND id <> $2 LIMIT 1)`, vendorID, id)
		if a := access(ownerTk); a.ScannedThisMonth != 0 {
			t.Fatalf("claims counted: %+v", a)
		}
		if got := validate(t, srv, staffTk, token); got["result"] != "valid" {
			t.Fatalf("scan: %v", got)
		}
		if got := validate(t, srv, staffTk, token); got["result"] != "already_redeemed" {
			t.Fatalf("second scan: %v", got)
		}
		if a := access(ownerTk); a.ScannedThisMonth != 1 || !a.InFreePeriod {
			t.Fatalf("one scan: %+v", a)
		}
	})

	t.Run("the scan that reaches the monthly visits ends it and tells vendor and admin", func(t *testing.T) {
		for i := 0; i < 2; i++ {
			_, token := claim(newTraveller(), openID)
			if got := validate(t, srv, staffTk, token); got["result"] != "valid" {
				t.Fatalf("scan %d: %v", i, got)
			}
		}
		var reason string
		var ended *time.Time
		must(t, store.Pool.QueryRow(ctx, `SELECT ended_at, end_reason FROM vendor_free_periods WHERE vendor_id = $1`, vendorID).Scan(&ended, &reason))
		if ended == nil || reason != domain.FreePeriodEndVisits {
			t.Fatalf("stored end %v %q", ended, reason)
		}
		a := access(ownerTk)
		if a.InFreePeriod || a.CanOfferDeals || a.Status != domain.DealsNeedsSubscription || a.ScannedThisMonth != 3 {
			t.Fatalf("after the limit: %+v", a)
		}
		if emails("vendor.deals_free_ended") != 1 || emails("ops.deals_free_ended") < 1 {
			t.Fatalf("emails: vendor %d ops %d", emails("vendor.deals_free_ended"), emails("ops.deals_free_ended"))
		}
		var notes int
		must(t, store.Pool.QueryRow(ctx, `SELECT count(*) FROM vendor_notifications WHERE vendor_id = $1 AND title = 'Free period for deals ended'`, vendorID).Scan(&notes))
		if notes != 1 {
			t.Fatalf("portal notifications: %d", notes)
		}
		// A sweep doesn't tell anyone twice.
		must(t, api.RunDealsFreePeriod(ctx, time.Now()))
		if emails("vendor.deals_free_ended") != 1 {
			t.Fatalf("ended email sent twice")
		}
	})

	t.Run("no new deals after, existing deals run to their end, listing stays", func(t *testing.T) {
		if _, st := createOffer("live", nil); st != http.StatusPaymentRequired {
			t.Fatalf("new live deal: %d", st)
		}
		if _, st := createOffer("scheduled", &tenDays); st != http.StatusPaymentRequired {
			t.Fatalf("new scheduled deal: %d", st)
		}
		draftID, st := createOffer("draft", nil)
		if st != http.StatusCreated {
			t.Fatalf("a draft can still be saved: %d", st)
		}
		if st := doReq(t, srv, http.MethodPatch, "/vendor/offers/"+draftID+"/status", ownerTk, map[string]any{"status": "live"}); st != http.StatusPaymentRequired {
			t.Fatalf("publishing the draft: %d", st)
		}
		// The running dated deal keeps going and can be edited, not extended.
		later := tenDays.Add(48 * time.Hour)
		upd := map[string]any{"title": "Free dessert", "type": "Freebie", "value": "Free dessert", "status": "live", "limit": 50}
		upd["endsAt"] = later.Format(time.RFC3339)
		if st := doReq(t, srv, http.MethodPut, "/vendor/offers/"+datedID, ownerTk, upd); st != http.StatusPaymentRequired {
			t.Fatalf("extending a running deal: %d", st)
		}
		upd["endsAt"] = tenDays.Format(time.RFC3339)
		upd["title"] = "Free dessert, any day"
		if st := doReq(t, srv, http.MethodPut, "/vendor/offers/"+datedID, ownerTk, upd); st != http.StatusOK {
			t.Fatalf("editing a running deal: %d", st)
		}
		o, err := store.OfferByID(ctx, datedID)
		must(t, err)
		if o.Status != domain.OfferLive || o.EndsAt == nil || !o.EndsAt.Equal(tenDays) {
			t.Fatalf("dated deal: %s %v", o.Status, o.EndsAt)
		}
		// The open-ended deal got an end date 30 days out.
		o, err = store.OfferByID(ctx, openID)
		must(t, err)
		if o.Status != domain.OfferLive || o.EndsAt == nil || o.EndsAt.Sub(now) < 29*24*time.Hour || o.EndsAt.Sub(now) > 31*24*time.Hour {
			t.Fatalf("open-ended deal: %s %v", o.Status, o.EndsAt)
		}
		// Coupons of running deals still work.
		_, token := claim(newTraveller(), datedID)
		if got := validate(t, srv, staffTk, token); got["result"] != "valid" {
			t.Fatalf("scan of a running deal after the free period: %v", got)
		}
		// The listing stays: the vendor is approved and its place opens.
		v, err := store.VendorByID(ctx, vendorID)
		must(t, err)
		if v.Status != domain.VendorApproved {
			t.Fatalf("vendor status %s", v.Status)
		}
		if st := doReq(t, srv, http.MethodGet, "/places/"+placeID, newTraveller(), nil); st != http.StatusOK {
			t.Fatalf("place: %d", st)
		}
	})

	t.Run("admin sees it in the vendor list filter and detail", func(t *testing.T) {
		var list []domain.Vendor
		if st := doReqJSON(t, srv, http.MethodGet, "/admin/vendors?deals=needs_subscription", adminTk, nil, &list); st != http.StatusOK {
			t.Fatalf("admin vendors: %d", st)
		}
		found := false
		for _, v := range list {
			if v.ID == vendorID && v.DealsAccess != nil && v.DealsAccess.ScannedThisMonth == 4 {
				found = true
			}
			if v.DealsAccess == nil || v.DealsAccess.Status != domain.DealsNeedsSubscription {
				t.Fatalf("filter let through %s %+v", v.ID, v.DealsAccess)
			}
		}
		if !found {
			t.Fatalf("vendor missing from the filtered list")
		}
		var a domain.VendorDealsAccess
		if st := doReqJSON(t, srv, http.MethodGet, "/admin/vendors/"+vendorID+"/deals-access", adminTk, nil, &a); st != http.StatusOK || a.EndReason != domain.FreePeriodEndVisits {
			t.Fatalf("admin detail: %d %+v", st, a)
		}
	})

	t.Run("a subscription brings new deals back", func(t *testing.T) {
		end := time.Now().Add(20 * 24 * time.Hour)
		exec(`INSERT INTO vendor_subscriptions (vendor_id, package_slug, billing_interval, status, amount, currency, provider, current_period_end)
			VALUES ($1, 'pro', 'monthly', 'active', 12000, 'LKR', 'manual', $2)`, vendorID, end)
		if a := access(ownerTk); a.Status != domain.DealsSubscribed || !a.CanOfferDeals {
			t.Fatalf("subscribed: %+v", a)
		}
		if _, st := createOffer("live", nil); st != http.StatusCreated {
			t.Fatalf("new deal with a plan: %d", st)
		}
		// A plan that has run out no longer counts.
		exec(`UPDATE vendor_subscriptions SET status = 'cancelled', current_period_end = now() - interval '1 hour' WHERE vendor_id = $1`, vendorID)
		if a := access(ownerTk); a.CanOfferDeals {
			t.Fatalf("lapsed plan: %+v", a)
		}
	})

	t.Run("the months end it when they come first", func(t *testing.T) {
		first := time.Now().AddDate(0, -6, -1).Truncate(time.Second)
		exec(`INSERT INTO vendor_free_periods (vendor_id, first_deal_at) VALUES ($1, $2)`, monthsID, first)
		must(t, store.UpsertOffer(ctx, domain.Offer{ID: "off_deal6_months", VendorID: monthsID, Title: "Tea", Type: "Freebie",
			Value: "Tea", Status: domain.OfferLive, Limit: 10}))
		must(t, api.RunDealsFreePeriod(ctx, time.Now()))
		var reason string
		var ended *time.Time
		must(t, store.Pool.QueryRow(ctx, `SELECT ended_at, end_reason FROM vendor_free_periods WHERE vendor_id = $1`, monthsID).Scan(&ended, &reason))
		if ended == nil || reason != domain.FreePeriodEndMonths || !ended.Equal(domain.FreePeriodMonthsEnd(first, 6)) {
			t.Fatalf("months end: %v %q", ended, reason)
		}
		a, err := api.VendorDealsAccess(ctx, monthsID)
		must(t, err)
		if a.CanOfferDeals || a.ScannedThisMonth != 0 {
			t.Fatalf("months access: %+v", a)
		}
		var n int
		must(t, store.Pool.QueryRow(ctx, `SELECT count(*) FROM email_messages WHERE email_key = 'ops.deals_free_ended' AND idempotency_key LIKE '%' || $1 || '%'`, monthsID).Scan(&n))
		if n < 1 {
			t.Fatalf("no ops email for the months end")
		}
	})

	t.Run("settings are admin-only and validated", func(t *testing.T) {
		if st := doReq(t, srv, http.MethodPut, "/admin/settings/deals", ownerTk, map[string]any{"freeVisitsPerMonth": 10}); st != http.StatusForbidden && st != http.StatusUnauthorized {
			t.Fatalf("vendor saving settings: %d", st)
		}
		if st := doReq(t, srv, http.MethodPut, "/admin/settings/deals", adminTk, map[string]any{"freeVisitsPerMonth": 0}); st != http.StatusBadRequest {
			t.Fatalf("bad settings: %d", st)
		}
		var pub struct {
			FreePeriod struct {
				VisitsPerMonth int `json:"visitsPerMonth"`
				Months         int `json:"months"`
			} `json:"freePeriod"`
			Packages []any `json:"packages"`
		}
		if st := doReqJSON(t, srv, http.MethodGet, "/packages", "", nil, &pub); st != http.StatusOK || pub.FreePeriod.VisitsPerMonth != 3 || pub.FreePeriod.Months != 6 || len(pub.Packages) == 0 {
			t.Fatalf("public packages: %d %+v", st, pub.FreePeriod)
		}
	})
}

