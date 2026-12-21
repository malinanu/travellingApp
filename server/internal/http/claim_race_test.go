package httpapi_test

// Claiming a deal under concurrency, against the real Postgres store: a
// fast double tap gives one traveller one code per place, and parallel
// claims by many travellers can't push an offer past its claim limit.

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/spotto/server/internal/auth"
	"github.com/spotto/server/internal/config"
	"github.com/spotto/server/internal/domain"
	httpapi "github.com/spotto/server/internal/http"
	"github.com/spotto/server/internal/store/postgres"
)

func TestClaimRace(t *testing.T) {
	store := mustConnect(t)
	t.Cleanup(store.Close)
	ctx := context.Background()

	tokens := auth.NewTokens("test-secret-" + t.Name())
	cfg := config.Config{CORSOrigins: []string{"http://localhost:3000"}, TOTPEncryptionKey: make([]byte, 32), VendorAppURL: "http://localhost:3000"}
	srv := httptest.NewServer(httpapi.New(store, tokens, cfg).Router(cfg))
	t.Cleanup(srv.Close)

	const (
		vendorID = "ven_race_test"
		placeID  = "plc_race_test"
		offerID  = "off_race_test"
		limit    = 3
		parallel = 12
	)
	cleanup := func() {
		store.Pool.Exec(ctx, `DELETE FROM claims WHERE vendor_id=$1`, vendorID)
		store.Pool.Exec(ctx, `DELETE FROM offers WHERE vendor_id=$1`, vendorID)
		store.Pool.Exec(ctx, `DELETE FROM places WHERE id=$1`, placeID)
		store.Pool.Exec(ctx, `DELETE FROM users WHERE id='usr_race_traveller'`)
		store.Pool.Exec(ctx, `DELETE FROM vendors WHERE id=$1`, vendorID)
	}
	cleanup()
	t.Cleanup(cleanup)

	now := time.Now()
	pw, _ := auth.HashPassword("testpass123")
	vid := vendorID
	must(t, store.UpsertVendor(ctx, domain.Vendor{ID: vendorID, Name: "Race Test Cafe", Category: "gyms",
		Status: domain.VendorApproved, Tier: "pro", Flags: []string{}, SubmittedAt: now}))
	must(t, store.CreateUser(ctx, domain.User{ID: "usr_race_traveller", Email: "racetraveller@edgecase.test", PasswordHash: pw, Role: domain.RoleTraveller, CreatedAt: now}))
	must(t, store.UpsertPlace(ctx, domain.Place{ID: placeID, Name: "Race Test Cafe", VendorID: &vid, Data: []byte(`{}`)}))
	start, end := now.Add(-time.Hour), now.Add(24*time.Hour)
	must(t, store.UpsertOffer(ctx, domain.Offer{ID: offerID, VendorID: vendorID, Title: "Free coffee",
		Type: "Amount", Value: "Rs 300", Status: domain.OfferLive, StartsAt: &start, EndsAt: &end, Limit: limit}))

	countClaims := func(where string, args ...any) int {
		var n int
		must(t, store.Pool.QueryRow(ctx, `SELECT count(*) FROM claims WHERE `+where, args...).Scan(&n))
		return n
	}

	t.Run("a double tap gives one traveller one code", func(t *testing.T) {
		tk := loginAs(t, srv, "racetraveller@edgecase.test", "testpass123")
		body, _ := json.Marshal(map[string]any{"placeId": placeID, "offerLabel": "Free coffee", "offerValue": "Rs 300"})

		type result struct {
			status int
			code   string
			err    error
		}
		results := make([]result, parallel)
		var wg sync.WaitGroup
		gate := make(chan struct{})
		for i := range parallel {
			wg.Add(1)
			go func() {
				defer wg.Done()
				<-gate
				req, _ := http.NewRequest(http.MethodPost, srv.URL+"/claims", bytes.NewReader(body))
				req.Header.Set("Content-Type", "application/json")
				req.Header.Set("Authorization", "Bearer "+tk)
				res, err := http.DefaultClient.Do(req)
				if err != nil {
					results[i] = result{err: err}
					return
				}
				defer res.Body.Close()
				var out map[string]any
				json.NewDecoder(res.Body).Decode(&out)
				code, _ := out["code"].(string)
				results[i] = result{status: res.StatusCode, code: code}
			}()
		}
		close(gate)
		wg.Wait()

		created, codes := 0, map[string]bool{}
		for _, r := range results {
			if r.err != nil {
				t.Fatalf("request failed: %v", r.err)
			}
			switch r.status {
			case http.StatusCreated:
				created++
			case http.StatusOK:
			default:
				t.Fatalf("want 201 or 200, got %d", r.status)
			}
			codes[r.code] = true
		}
		if created != 1 || len(codes) != 1 {
			t.Fatalf("want one new claim and one code for all taps, got %d created and %d codes", created, len(codes))
		}
		if n := countClaims(`traveller_id='usr_race_traveller' AND place_id=$1`, placeID); n != 1 {
			t.Fatalf("want 1 claim row, got %d", n)
		}
	})

	t.Run("parallel claims stop at the offer's limit", func(t *testing.T) {
		oid := offerID
		var wg sync.WaitGroup
		var mu sync.Mutex
		created, limited := 0, 0
		var other []error
		gate := make(chan struct{})
		for i := range parallel {
			wg.Add(1)
			go func() {
				defer wg.Done()
				<-gate
				c := domain.Claim{
					ID: fmt.Sprintf("clm_race_%d", i), Code: fmt.Sprintf("RACE%04d", i), PlaceID: placeID,
					OfferID: &oid, VendorID: &vid, TravellerID: fmt.Sprintf("usr_race_t%d", i),
					Status: domain.ClaimClaimed, ClaimedAt: time.Now(),
				}
				_, ok, err := store.ClaimOnce(ctx, c, limit)
				mu.Lock()
				defer mu.Unlock()
				switch {
				case err == nil && ok:
					created++
				case errors.Is(err, postgres.ErrOfferLimitReached):
					limited++
				default:
					other = append(other, fmt.Errorf("ok=%v err=%v", ok, err))
				}
			}()
		}
		close(gate)
		wg.Wait()

		if len(other) > 0 {
			t.Fatalf("unexpected results: %v", other)
		}
		if created != limit || limited != parallel-limit {
			t.Fatalf("want %d created and %d refused, got %d and %d", limit, parallel-limit, created, limited)
		}
		if n := countClaims(`offer_id=$1`, offerID); n != limit {
			t.Fatalf("want %d claims on the offer, got %d", limit, n)
		}
	})

	t.Run("a redeemed claim blocks a new one", func(t *testing.T) {
		var tid string
		must(t, store.Pool.QueryRow(ctx, `
			UPDATE claims SET status='redeemed', redeemed_at=now()
			WHERE id = (SELECT id FROM claims WHERE offer_id=$1 LIMIT 1)
			RETURNING traveller_id`, offerID).Scan(&tid))
		_, _, err := store.ClaimOnce(ctx, domain.Claim{ID: "clm_race_again", Code: "RACEAGN1", PlaceID: placeID,
			VendorID: &vid, TravellerID: tid, Status: domain.ClaimClaimed, ClaimedAt: time.Now()}, 0)
		if !errors.Is(err, postgres.ErrClaimRedeemed) {
			t.Fatalf("want ErrClaimRedeemed, got %v", err)
		}
	})
}
