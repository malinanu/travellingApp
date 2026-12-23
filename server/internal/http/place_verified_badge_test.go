package httpapi_test

// The "Verified by Spotto" fields on the traveller place payload: verified
// only when the field check is complete and the vendor is live, plus the
// facts and amenity tags staff verified. Real Postgres; skips without one.

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"
	"time"

	"github.com/spotto/server/internal/auth"
	"github.com/spotto/server/internal/config"
	"github.com/spotto/server/internal/domain"
	httpapi "github.com/spotto/server/internal/http"
	"github.com/spotto/server/internal/store/postgres"
)

func purgeBadgeTestData(t *testing.T, store *postgres.Store, ctx context.Context) {
	t.Helper()
	for _, q := range []string{
		`DELETE FROM admin_audit_log WHERE target_id = 'ven_vb_test'`,
		`DELETE FROM media WHERE owner_id = 'ven_vb_test'`,
		`DELETE FROM places WHERE vendor_id = 'ven_vb_test'`,
		`DELETE FROM users WHERE id LIKE 'usr_vb_%'`,
		`DELETE FROM vendors WHERE id = 'ven_vb_test'`,
	} {
		if _, err := store.Pool.Exec(ctx, q); err != nil {
			t.Fatalf("purge (%s): %v", q, err)
		}
	}
}

func TestPlacePayloadVerifiedBadge(t *testing.T) {
	store := mustConnect(t)
	t.Cleanup(store.Close)
	ctx := context.Background()

	tokens := auth.NewTokens("test-secret-" + t.Name())
	cfg := config.Config{CORSOrigins: []string{"http://localhost:3000"}, TOTPEncryptionKey: make([]byte, 32), VendorAppURL: "http://localhost:3000"}
	srv := httptest.NewServer(httpapi.New(store, tokens, cfg).Router(cfg))
	defer srv.Close()

	purgeBadgeTestData(t, store, ctx)
	t.Cleanup(func() { purgeBadgeTestData(t, store, ctx) })

	now := time.Now()
	pw, _ := auth.HashPassword("testpass123")
	vendor := domain.Vendor{
		ID: "ven_vb_test", Name: "Badge Test Cafe", Category: "coffee", Town: "Galle",
		Status: domain.VendorApproved, Tier: "Free", Flags: []string{}, SubmittedAt: now, Lat: 6.03, Lng: 80.21,
		Profile: json.RawMessage(`{"amenities":["Parking","Live music"],"seaView":true}`),
	}
	must(t, store.UpsertVendor(ctx, vendor))
	vid := vendor.ID
	must(t, store.UpsertPlace(ctx, domain.Place{ID: "plc_vb_test", Name: vendor.Name, VendorID: &vid, Data: json.RawMessage(`{}`)}))
	must(t, store.InsertMedia(ctx, domain.Media{ID: "med_vb_cover", OwnerType: "vendor", OwnerID: vid, Kind: "image", Role: "cover",
		ObjectKey: "k/vb", URL: "/media/raw/k/vb", ContentType: "image/jpeg", UploadedBy: "test", Status: "ready", CreatedAt: now}))
	for _, u := range []domain.User{
		{ID: "usr_vb_admin", Email: "admin@vbtest.dev", Role: domain.RoleAdmin},
		{ID: "usr_vb_traveller", Email: "traveller@vbtest.dev", Role: domain.RoleTraveller},
	} {
		u.PasswordHash, u.CreatedAt = pw, now
		must(t, store.CreateUser(ctx, u))
	}
	grantAllAdmin(t, store, "usr_vb_admin")
	adminTok := loginAs(t, srv, "admin@vbtest.dev", "testpass123")
	travellerTok := loginAs(t, srv, "traveller@vbtest.dev", "testpass123")

	type badge struct {
		Verified      bool     `json:"verified"`
		VerifiedFacts []string `json:"verifiedFacts"`
		VerifiedTags  []string `json:"verifiedTags"`
	}
	getPlace := func(t *testing.T) (badge, int) {
		t.Helper()
		var b badge
		code := doReqJSON(t, srv, http.MethodGet, "/places/plc_vb_test", travellerTok, nil, &b)
		return b, code
	}
	check := "/admin/vendors/" + vid + "/field-verification"

	// Staff verify two facts and mark one not true, but the check isn't done.
	if got := doReqJSON(t, srv, http.MethodPatch, check, adminTok, map[string]any{
		"method": "visit", "confirmedSpendLkr": 1800,
		"facts":  map[string]bool{"amenity:parking": true, "feat_sea_view": true, "amenity:live music": false},
		"photos": map[string]bool{"med_vb_cover": true},
	}, nil); got != http.StatusOK {
		t.Fatalf("PATCH field check: %d", got)
	}
	b, code := getPlace(t)
	if code != http.StatusOK {
		t.Fatalf("GET place: %d", code)
	}
	if b.Verified {
		t.Error("verified before the field check is complete")
	}
	if !reflect.DeepEqual(b.VerifiedTags, []string{"Parking"}) || !reflect.DeepEqual(b.VerifiedFacts, []string{"feat_sea_view", "amenity:parking"}) {
		t.Errorf("before complete: %+v", b)
	}

	if got := doReqJSON(t, srv, http.MethodPost, check+"/complete", adminTok, nil, nil); got != http.StatusOK {
		t.Fatalf("complete: %d", got)
	}
	if b, _ = getPlace(t); !b.Verified {
		t.Errorf("complete + live: verified=false (%+v)", b)
	}

	// The /places list carries the same flag.
	var list []map[string]any
	doReqJSON(t, srv, http.MethodGet, "/places", travellerTok, nil, &list)
	found := false
	for _, p := range list {
		if p["id"] == "plc_vb_test" {
			found = true
			if p["verified"] != true {
				t.Errorf("/places entry verified = %v", p["verified"])
			}
		}
	}
	if !found {
		t.Error("place missing from /places")
	}

	// Not live any more: no badge, even with a complete check.
	if got := doReqJSON(t, srv, http.MethodPost, "/admin/vendors/"+vid+"/suspend", adminTok, nil, nil); got != http.StatusOK {
		t.Fatalf("suspend: %d", got)
	}
	var data struct {
		Verified bool `json:"verified"`
	}
	p, err := store.PlaceByVendorID(ctx, vid)
	must(t, err)
	must(t, json.Unmarshal(p.Data, &data))
	if data.Verified {
		t.Error("suspended vendor's place still verified")
	}
	if got := doReqJSON(t, srv, http.MethodPost, "/admin/vendors/"+vid+"/reinstate", adminTok, nil, nil); got != http.StatusOK {
		t.Fatalf("reinstate: %d", got)
	}
	if b, _ = getPlace(t); !b.Verified {
		t.Error("reinstated vendor lost the badge")
	}

	// Reopening the check takes the badge away.
	if got := doReqJSON(t, srv, http.MethodPost, check+"/reopen", adminTok, nil, nil); got != http.StatusOK {
		t.Fatalf("reopen: %d", got)
	}
	if b, _ = getPlace(t); b.Verified {
		t.Error("still verified after reopen")
	}
}
