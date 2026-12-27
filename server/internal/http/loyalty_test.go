package httpapi_test

// Deals 8/8: the loyalty card. One stamp per staff scan of the personal
// QR, no second stamp in the same visit, the reward once, a loyalty scan
// is a visit for the free period only with a coupon of the same visit (and
// then once), and the card is offered only while the vendor may offer
// deals.

import (
	"context"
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
	"github.com/spotto/server/internal/store/postgres"
)

func TestLoyaltyCard(t *testing.T) {
	store := mustConnect(t)
	t.Cleanup(store.Close)
	ctx := context.Background()

	tokens := auth.NewTokens("test-secret-" + t.Name())
	cfg := config.Config{CORSOrigins: []string{"http://localhost:3000"}, TOTPEncryptionKey: make([]byte, 32),
		VendorAppURL: "http://localhost:3000", AdminAppURL: "http://localhost:3001"}
	api := httpapi.New(store, tokens, cfg)
	srv := httptest.NewServer(api.Router(cfg))
	t.Cleanup(srv.Close)

	const (
		vendorID = "ven_loyal8_cafe"
		otherID  = "ven_loyal8_other"
		placeID  = "plc_loyal8_cafe"
		otherPl  = "plc_loyal8_other"
	)
	ids := []string{vendorID, otherID}
	cleanup := func() {
		store.Pool.Exec(ctx, `DELETE FROM platform_settings WHERE key = $1`, domain.DealsSettingsKey)
		store.Pool.Exec(ctx, `DELETE FROM loyalty_qr_tokens WHERE vendor_id = ANY($1)`, ids)
		store.Pool.Exec(ctx, `DELETE FROM loyalty_stamps WHERE vendor_id = ANY($1)`, ids)
		store.Pool.Exec(ctx, `DELETE FROM loyalty_cards WHERE vendor_id = ANY($1)`, ids)
		store.Pool.Exec(ctx, `DELETE FROM loyalty_programs WHERE vendor_id = ANY($1)`, ids)
		store.Pool.Exec(ctx, `DELETE FROM river_job WHERE kind = 'email.message' AND args->>'message_id' IN
			(SELECT id FROM email_messages WHERE idempotency_key LIKE '%ven_loyal8_%')`)
		store.Pool.Exec(ctx, `DELETE FROM email_messages WHERE idempotency_key LIKE '%ven_loyal8_%'`)
		store.Pool.Exec(ctx, `DELETE FROM vendor_notifications WHERE vendor_id = ANY($1)`, ids)
		store.Pool.Exec(ctx, `DELETE FROM vendor_free_periods WHERE vendor_id = ANY($1)`, ids)
		store.Pool.Exec(ctx, `DELETE FROM deal_scans WHERE vendor_id = ANY($1)`, ids)
		store.Pool.Exec(ctx, `DELETE FROM engine_events WHERE vendor_id = ANY($1)`, ids)
		store.Pool.Exec(ctx, `DELETE FROM claims WHERE vendor_id = ANY($1)`, ids)
		store.Pool.Exec(ctx, `DELETE FROM offers WHERE vendor_id = ANY($1)`, ids)
		store.Pool.Exec(ctx, `DELETE FROM places WHERE id IN ($1,$2)`, placeID, otherPl)
		store.Pool.Exec(ctx, `DELETE FROM users WHERE id LIKE 'usr_loyal8_%'`)
		store.Pool.Exec(ctx, `DELETE FROM vendors WHERE id = ANY($1)`, ids)
	}
	cleanup()
	t.Cleanup(cleanup)

	now := time.Now()
	for _, v := range []struct{ id, place, name string }{{vendorID, placeID, "Loyal Cafe"}, {otherID, otherPl, "Other Cafe"}} {
		id := v.id
		must(t, store.UpsertVendor(ctx, domain.Vendor{ID: v.id, Name: v.name, Category: "gyms",
			Status: domain.VendorApproved, Tier: "growth", Flags: []string{}, SubmittedAt: now}))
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
	vid, oid := vendorID, otherID
	ownerTk := issue(domain.User{ID: "usr_loyal8_owner", Email: "loyal8owner@edgecase.test",
		Role: domain.RoleVendor, VendorID: &vid, VendorRole: "owner"})
	staffTk := issue(domain.User{ID: "usr_loyal8_staff", Email: "loyal8staff@edgecase.test",
		Role: domain.RoleVendor, VendorID: &vid, VendorRole: domain.VendorRoleStaff})
	otherStaffTk := issue(domain.User{ID: "usr_loyal8_ostaff", Email: "loyal8ostaff@edgecase.test",
		Role: domain.RoleVendor, VendorID: &oid, VendorRole: domain.VendorRoleStaff})
	annaTk := issue(domain.User{ID: "usr_loyal8_anna", Name: "Anna", Email: "loyal8anna@edgecase.test", Role: domain.RoleTraveller})
	benTk := issue(domain.User{ID: "usr_loyal8_ben", Name: "Ben", Email: "loyal8ben@edgecase.test", Role: domain.RoleTraveller})

	exec := func(q string, args ...any) {
		t.Helper()
		_, err := store.Pool.Exec(ctx, q, args...)
		must(t, err)
	}
	type placeLoyalty struct {
		Program *struct {
			StampsNeeded int    `json:"stampsNeeded"`
			Reward       string `json:"reward"`
		} `json:"program"`
		Card      *domain.LoyaltyCard `json:"card"`
		QRSeconds int                 `json:"qrSeconds"`
	}
	place := func(tk string) placeLoyalty {
		t.Helper()
		var p placeLoyalty
		if st := doReqJSON(t, srv, http.MethodGet, "/places/"+placeID+"/loyalty", tk, nil, &p); st != http.StatusOK {
			t.Fatalf("place loyalty: %d", st)
		}
		return p
	}
	qr := func(tk string) (string, int) {
		t.Helper()
		var out struct {
			Token string `json:"token"`
		}
		st := doReqJSON(t, srv, http.MethodPost, "/me/loyalty/"+placeID+"/qr", tk, nil, &out)
		return out.Token, st
	}
	mustQR := func(tk string) string {
		t.Helper()
		tok, st := qr(tk)
		if st != http.StatusOK || !strings.HasPrefix(tok, "LOYAL-") {
			t.Fatalf("qr: %d %q", st, tok)
		}
		return tok
	}
	scan := func(staff, tok string) (string, map[string]any) {
		t.Helper()
		got := validate(t, srv, staff, tok)
		if got["result"] != "loyalty" {
			return got["result"].(string), got
		}
		l := got["loyalty"].(map[string]any)
		return l["step"].(string), l
	}
	visits := func() int {
		t.Helper()
		var a domain.VendorDealsAccess
		if st := doReqJSON(t, srv, http.MethodGet, "/vendor/deals-access", ownerTk, nil, &a); st != http.StatusOK {
			t.Fatalf("deals access: %d", st)
		}
		return a.ScannedThisMonth
	}
	// The next visit: as if the last stamp was longer ago than the gap.
	laterVisit := func(traveller string) {
		exec(`UPDATE loyalty_stamps SET created_at = created_at - interval '61 minutes' WHERE vendor_id = $1 AND traveller_id = $2`,
			vendorID, traveller)
		exec(`UPDATE deal_scans SET created_at = created_at - interval '61 minutes' WHERE vendor_id = $1`, vendorID)
	}

	t.Run("no card until the vendor sets one up", func(t *testing.T) {
		if p := place(annaTk); p.Program != nil || p.Card != nil {
			t.Fatalf("before setup: %+v", p)
		}
		if _, st := qr(annaTk); st != http.StatusConflict {
			t.Fatalf("qr before setup: %d", st)
		}
	})

	t.Run("vendor sets stamps and reward", func(t *testing.T) {
		if st := doReqJSON(t, srv, http.MethodPut, "/vendor/loyalty", staffTk,
			map[string]any{"stampsNeeded": 3, "reward": "Free coffee", "active": true}, nil); st != http.StatusForbidden {
			t.Fatalf("staff set up the card: %d", st)
		}
		if st := doReqJSON(t, srv, http.MethodPut, "/vendor/loyalty", ownerTk,
			map[string]any{"stampsNeeded": 1, "reward": "Free coffee", "active": true}, nil); st != http.StatusBadRequest {
			t.Fatalf("1 stamp accepted: %d", st)
		}
		var out struct {
			Program *domain.LoyaltyProgram `json:"program"`
			Offered bool                   `json:"offered"`
		}
		if st := doReqJSON(t, srv, http.MethodPut, "/vendor/loyalty", ownerTk,
			map[string]any{"stampsNeeded": 3, "reward": " Free coffee ", "active": true}, &out); st != http.StatusOK {
			t.Fatalf("set up: %d", st)
		}
		if out.Program == nil || out.Program.StampsNeeded != 3 || out.Program.Reward != "Free coffee" || !out.Offered {
			t.Fatalf("saved: %+v", out)
		}
		if p := place(annaTk); p.Program == nil || p.Program.StampsNeeded != 3 || p.Card != nil || p.QRSeconds != 120 {
			t.Fatalf("app view: %+v", p)
		}
	})

	t.Run("a scan adds a stamp, once per QR and once per visit", func(t *testing.T) {
		tok := mustQR(annaTk)
		step, l := scan(staffTk, tok)
		if step != domain.LoyaltyScanStamped || l["stamps"].(float64) != 1 || l["travellerName"] != "Anna" || l["withCoupon"] != false {
			t.Fatalf("first scan: %s %v", step, l)
		}
		// The same QR again (a screenshot): used.
		if step, _ := scan(staffTk, tok); step != "qr_used" {
			t.Fatalf("reused qr: %s", step)
		}
		// A fresh QR in the same visit: no second stamp.
		if step, l := scan(staffTk, mustQR(annaTk)); step != domain.LoyaltyScanTooSoon || l["stamps"].(float64) != 1 {
			t.Fatalf("double stamp: %s %v", step, l)
		}
		// A new QR retires the one before; an expired one doesn't work.
		old := mustQR(annaTk)
		mustQR(annaTk)
		if step, _ := scan(staffTk, old); step != "qr_used" {
			t.Fatalf("replaced qr: %s", step)
		}
		expired := mustQR(annaTk)
		exec(`UPDATE loyalty_qr_tokens SET expires_at = now() - interval '1 second' WHERE traveller_id = 'usr_loyal8_anna' AND used_at IS NULL`)
		if step, _ := scan(staffTk, expired); step != "qr_expired" {
			t.Fatalf("expired qr: %s", step)
		}
		// Another venue's staff can't stamp it.
		if res, _ := scan(otherStaffTk, mustQR(annaTk)); res != "wrong_vendor" {
			t.Fatalf("other venue: %s", res)
		}
		if res, _ := scan(staffTk, "LOYAL-NOTAREALTOKEN"); res != "unknown" {
			t.Fatalf("made-up token: %s", res)
		}
		if p := place(annaTk); p.Card == nil || p.Card.Stamps != 1 || p.Card.Status != domain.LoyaltyCollecting {
			t.Fatalf("card: %+v", p.Card)
		}
	})

	t.Run("a loyalty scan is a free-period visit only with a coupon, and once", func(t *testing.T) {
		if n := visits(); n != 0 {
			t.Fatalf("loyalty scan alone counted: %d", n)
		}
		laterVisit("usr_loyal8_anna")
		var o struct {
			ID string `json:"id"`
		}
		if st := doReqJSON(t, srv, http.MethodPost, "/vendor/offers", ownerTk,
			map[string]any{"title": "Free cake", "type": "Freebie", "value": "Free cake", "status": "live", "limit": 50}, &o); st != http.StatusCreated {
			t.Fatalf("create deal: %d", st)
		}
		var c struct {
			Token string `json:"token"`
		}
		if st := doReqJSON(t, srv, http.MethodPost, "/claims", annaTk,
			map[string]any{"placeId": placeID, "offerId": o.ID, "offerLabel": "Free cake"}, &c); st != http.StatusCreated {
			t.Fatalf("claim: %d", st)
		}
		if got := validate(t, srv, staffTk, c.Token); got["result"] != "valid" {
			t.Fatalf("coupon scan: %v", got)
		}
		step, l := scan(staffTk, mustQR(annaTk))
		if step != domain.LoyaltyScanStamped || l["stamps"].(float64) != 2 || l["withCoupon"] != true {
			t.Fatalf("stamp with coupon: %s %v", step, l)
		}
		if n := visits(); n != 1 {
			t.Fatalf("coupon + stamp in one visit counted %d visits, want 1", n)
		}
		var linked int
		must(t, store.Pool.QueryRow(ctx, `SELECT count(*) FROM loyalty_stamps WHERE vendor_id = $1 AND visit_claim_id IS NOT NULL`, vendorID).Scan(&linked))
		if linked != 1 {
			t.Fatalf("stamps linked to a coupon: %d", linked)
		}
	})

	t.Run("a full card shows the reward, given once", func(t *testing.T) {
		laterVisit("usr_loyal8_anna")
		step, l := scan(staffTk, mustQR(annaTk))
		if step != domain.LoyaltyScanRewardEarned || l["status"] != domain.LoyaltyRewardReady || l["reward"] != "Free coffee" {
			t.Fatalf("filling scan: %s %v", step, l)
		}
		if p := place(annaTk); p.Card == nil || p.Card.Status != domain.LoyaltyRewardReady {
			t.Fatalf("app after full: %+v", p.Card)
		}
		if step, _ := scan(staffTk, mustQR(annaTk)); step != domain.LoyaltyScanRewardGiven {
			t.Fatalf("giving: %s", step)
		}
		// Scanning again in the same visit gives no second reward, nor a
		// stamp on a new card.
		if step, _ := scan(staffTk, mustQR(annaTk)); step != domain.LoyaltyScanTooSoon {
			t.Fatalf("after giving: %s", step)
		}
		var given int
		must(t, store.Pool.QueryRow(ctx, `SELECT count(*) FROM loyalty_cards WHERE vendor_id = $1 AND status = 'redeemed'`, vendorID).Scan(&given))
		if given != 1 {
			t.Fatalf("rewards given: %d", given)
		}
		if p := place(annaTk); p.Card != nil {
			t.Fatalf("card after reward: %+v", p.Card)
		}
		// Next visit starts a new card.
		laterVisit("usr_loyal8_anna")
		if step, l := scan(staffTk, mustQR(annaTk)); step != domain.LoyaltyScanStamped || l["stamps"].(float64) != 1 {
			t.Fatalf("new card: %s %v", step, l)
		}
	})

	t.Run("two scans at once give the reward once", func(t *testing.T) {
		exec(`INSERT INTO loyalty_cards (id, vendor_id, traveller_id, stamps, stamps_needed, reward, status, completed_at)
			VALUES ('lyc_loyal8_race', $1, 'usr_loyal8_ben', 3, 3, 'Free coffee', 'reward_ready', now())`, vendorID)
		prog, err := store.LoyaltyProgram(ctx, vendorID)
		must(t, err)
		var wg sync.WaitGroup
		results := make([]string, 4)
		for i := range results {
			wg.Add(1)
			go func(i int) {
				defer wg.Done()
				step, _, _, err := store.ScanLoyalty(ctx, postgres.LoyaltyScan{VendorID: vendorID, TravellerID: "usr_loyal8_ben",
					ScannedBy: "usr_loyal8_staff", Program: prog, Offered: true, Gap: 30 * time.Minute, SameVisit: time.Hour,
					Now: time.Now(), NewCardID: "lyc_loyal8_race" + string(rune('a'+i))})
				if err != nil {
					t.Error(err)
				}
				results[i] = step
			}(i)
		}
		wg.Wait()
		given := 0
		for _, r := range results {
			if r == domain.LoyaltyScanRewardGiven {
				given++
			}
		}
		if given != 1 {
			t.Fatalf("parallel scans gave %d rewards: %v", given, results)
		}
	})

	t.Run("the vendor sees holders and rewards", func(t *testing.T) {
		var out struct {
			Stats postgres.LoyaltyStats `json:"stats"`
		}
		if st := doReqJSON(t, srv, http.MethodGet, "/vendor/loyalty", staffTk, nil, &out); st != http.StatusOK {
			t.Fatalf("vendor loyalty: %d", st)
		}
		if out.Stats.RewardsGivenThisMonth != 2 || out.Stats.Holders < 1 || out.Stats.StampsWithCouponMonth != 1 {
			t.Fatalf("stats: %+v", out.Stats)
		}
		var growth struct {
			StampCard *struct {
				StampsNeeded int `json:"stampsNeeded"`
				TotalHolders int `json:"totalHolders"`
			} `json:"stampCard"`
		}
		if st := doReqJSON(t, srv, http.MethodGet, "/vendor/growth", ownerTk, nil, &growth); st != http.StatusOK {
			t.Fatalf("growth: %d", st)
		}
		if growth.StampCard == nil || growth.StampCard.StampsNeeded != 3 || growth.StampCard.TotalHolders < 1 {
			t.Fatalf("growth stamp card: %+v", growth.StampCard)
		}
	})

	t.Run("only while the vendor may offer deals; earned rewards still given", func(t *testing.T) {
		// Ben has a full card waiting; then the free period ends with no plan.
		exec(`DELETE FROM loyalty_cards WHERE traveller_id = 'usr_loyal8_ben' AND status <> 'redeemed'`)
		exec(`INSERT INTO loyalty_cards (id, vendor_id, traveller_id, stamps, stamps_needed, reward, status, completed_at)
			VALUES ('lyc_loyal8_ben2', $1, 'usr_loyal8_ben', 3, 3, 'Free coffee', 'reward_ready', now())`, vendorID)
		exec(`INSERT INTO vendor_free_periods (vendor_id, first_deal_at, ended_at, end_reason)
			VALUES ($1, now() - interval '7 months', now() - interval '1 day', 'months')
			ON CONFLICT (vendor_id) DO UPDATE SET ended_at = EXCLUDED.ended_at, end_reason = EXCLUDED.end_reason`, vendorID)
		if p := place(annaTk); p.Program != nil || p.Card != nil {
			t.Fatalf("card still offered: %+v", p)
		}
		if _, st := qr(annaTk); st != http.StatusConflict {
			t.Fatalf("qr with the card off: %d", st)
		}
		if p := place(benTk); p.Card == nil || p.Card.Status != domain.LoyaltyRewardReady {
			t.Fatalf("waiting reward hidden: %+v", p)
		}
		if step, _ := scan(staffTk, mustQR(benTk)); step != domain.LoyaltyScanRewardGiven {
			t.Fatalf("earned reward: %s", step)
		}
		if st := doReqJSON(t, srv, http.MethodPut, "/vendor/loyalty", ownerTk,
			map[string]any{"stampsNeeded": 4, "reward": "Free coffee", "active": true}, nil); st != http.StatusPaymentRequired {
			t.Fatalf("switched on without deals access: %d", st)
		}
		if st := doReqJSON(t, srv, http.MethodPut, "/vendor/loyalty", ownerTk,
			map[string]any{"stampsNeeded": 4, "reward": "Free coffee", "active": false}, nil); st != http.StatusOK {
			t.Fatalf("switching off: %d", st)
		}
		// Back in a free period (or with a plan), it can be switched on again.
		exec(`DELETE FROM vendor_free_periods WHERE vendor_id = $1`, vendorID)
		if st := doReqJSON(t, srv, http.MethodPut, "/vendor/loyalty", ownerTk,
			map[string]any{"stampsNeeded": 4, "reward": "Free coffee", "active": true}, nil); st != http.StatusOK {
			t.Fatalf("switching on in the free period: %d", st)
		}
		if p := place(annaTk); p.Program == nil || p.Program.StampsNeeded != 4 {
			t.Fatalf("card back: %+v", p)
		}
	})
}
