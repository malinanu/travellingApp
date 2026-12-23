package httpapi_test

// Integration tests for the field team check (spec section 6, V10):
// permissions, audit log, completion rules, the staff-only verifiedBy /
// verifiedAt stamp, and the verified-facts helper. Real Postgres; skips
// without a local database.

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

type fieldCheckResp struct {
	Check struct {
		Method            string `json:"method"`
		Notes             string `json:"notes"`
		ConfirmedSpendLKR *int   `json:"confirmedSpendLkr"`
		CompletedBy       string `json:"completedBy"`
	} `json:"check"`
	Facts []struct {
		ID         string `json:"id"`
		Status     string `json:"status"`
		VerifiedBy string `json:"verifiedBy"`
	} `json:"facts"`
	Photos []struct {
		ID     string `json:"id"`
		Status string `json:"status"`
	} `json:"photos"`
	Complete        bool     `json:"complete"`
	Missing         []string `json:"missing"`
	VerifiedFactIDs []string `json:"verifiedFactIds"`
}

func purgeFieldCheckTestData(t *testing.T, store *postgres.Store, ctx context.Context) {
	t.Helper()
	for _, q := range []string{
		`DELETE FROM admin_audit_log WHERE target_id = 'ven_fv_test'`,
		`DELETE FROM media WHERE owner_id = 'ven_fv_test' OR owner_id = 'ven_fv_other'`,
		`DELETE FROM places WHERE vendor_id IN ('ven_fv_test', 'ven_fv_other')`,
		`DELETE FROM users WHERE id LIKE 'usr_fv_%'`,
		`DELETE FROM vendors WHERE id IN ('ven_fv_test', 'ven_fv_other')`,
	} {
		if _, err := store.Pool.Exec(ctx, q); err != nil {
			t.Fatalf("purge (%s): %v", q, err)
		}
	}
}

func TestAdminFieldVerification(t *testing.T) {
	store := mustConnect(t)
	t.Cleanup(store.Close)
	ctx := context.Background()

	tokens := auth.NewTokens("test-secret-" + t.Name())
	cfg := config.Config{CORSOrigins: []string{"http://localhost:3000"}, TOTPEncryptionKey: make([]byte, 32), VendorAppURL: "http://localhost:3000"}
	api := httpapi.New(store, tokens, cfg)
	srv := httptest.NewServer(api.Router(cfg))
	defer srv.Close()

	purgeFieldCheckTestData(t, store, ctx)
	t.Cleanup(func() { purgeFieldCheckTestData(t, store, ctx) })

	now := time.Now()
	pw, _ := auth.HashPassword("testpass123")
	vendor := domain.Vendor{
		ID: "ven_fv_test", Name: "Field Check Cafe", Category: "coffee", Town: "Colombo 7",
		Status: domain.VendorPending, Tier: "Free", Flags: []string{}, SubmittedAt: now, Lat: 6.9, Lng: 79.86,
		Profile: json.RawMessage(`{"amenities":["Parking"],"wifi":{"enabled":true,"score":4},
			"factVerification":{"businessNameConfirmed":true,"hoursConfirmed":false}}`),
	}
	must(t, store.UpsertVendor(ctx, vendor))
	must(t, store.UpsertVendor(ctx, domain.Vendor{ID: "ven_fv_other", Name: "Other", Status: domain.VendorApproved, Tier: "Free", Flags: []string{}, SubmittedAt: now}))
	for _, m := range []domain.Media{
		{ID: "med_fv_cover", OwnerType: "vendor", OwnerID: vendor.ID, Kind: "image", Role: "cover"},
		{ID: "med_fv_gal", OwnerType: "vendor", OwnerID: vendor.ID, Kind: "image", Role: "gallery", Sort: 1},
		{ID: "med_fv_doc", OwnerType: "vendor", OwnerID: vendor.ID, Kind: "doc", Role: "br_cert"},
		{ID: "med_fv_foreign", OwnerType: "vendor", OwnerID: "ven_fv_other", Kind: "image", Role: "cover"},
	} {
		m.ObjectKey, m.URL, m.ContentType, m.UploadedBy, m.Status, m.CreatedAt = "k/"+m.ID, "/media/raw/k/"+m.ID, "image/jpeg", "test", "ready", now
		must(t, store.InsertMedia(ctx, m))
	}
	for _, u := range []domain.User{
		{ID: "usr_fv_admin", Email: "admin@fvtest.dev", Role: domain.RoleAdmin},
		{ID: "usr_fv_viewer", Email: "viewer@fvtest.dev", Role: domain.RoleAdmin},
		{ID: "usr_fv_noperm", Email: "noperm@fvtest.dev", Role: domain.RoleAdmin},
		{ID: "usr_fv_traveller", Email: "traveller@fvtest.dev", Role: domain.RoleTraveller},
	} {
		u.PasswordHash, u.CreatedAt = pw, now
		must(t, store.CreateUser(ctx, u))
	}
	grantAllAdmin(t, store, "usr_fv_admin")
	if _, err := store.Pool.Exec(ctx, `UPDATE users SET admin_permissions='{queue.view}' WHERE id='usr_fv_viewer'`); err != nil {
		t.Fatal(err)
	}
	adminTok := loginAs(t, srv, "admin@fvtest.dev", "testpass123")
	viewerTok := loginAs(t, srv, "viewer@fvtest.dev", "testpass123")
	nopermTok := loginAs(t, srv, "noperm@fvtest.dev", "testpass123")
	travellerTok := loginAs(t, srv, "traveller@fvtest.dev", "testpass123")

	path := "/admin/vendors/" + vendor.ID + "/field-verification"

	t.Run("permissions", func(t *testing.T) {
		if got := doReqJSON(t, srv, http.MethodGet, path, travellerTok, nil, nil); got != http.StatusForbidden {
			t.Errorf("traveller GET: %d, want 403", got)
		}
		if got := doReqJSON(t, srv, http.MethodGet, path, nopermTok, nil, nil); got != http.StatusForbidden {
			t.Errorf("admin without permission GET: %d, want 403", got)
		}
		var view fieldCheckResp
		if got := doReqJSON(t, srv, http.MethodGet, path, viewerTok, nil, &view); got != http.StatusOK {
			t.Fatalf("queue.view GET: %d, want 200", got)
		}
		if len(view.Facts) != 3 || len(view.Photos) != 2 || view.Complete {
			t.Errorf("initial view: %d facts, %d photos, complete=%v", len(view.Facts), len(view.Photos), view.Complete)
		}
		for _, method := range []string{http.MethodPatch} {
			if got := doReqJSON(t, srv, method, path, viewerTok, map[string]any{"method": "visit"}, nil); got != http.StatusForbidden {
				t.Errorf("queue.view %s: %d, want 403", method, got)
			}
		}
		for _, p := range []string{path + "/complete", path + "/reopen"} {
			if got := doReqJSON(t, srv, http.MethodPost, p, viewerTok, nil, nil); got != http.StatusForbidden {
				t.Errorf("queue.view POST %s: %d, want 403", p, got)
			}
		}
	})

	t.Run("rejects bad input", func(t *testing.T) {
		cases := []struct {
			body any
			want int
		}{
			{map[string]any{"method": "phone"}, http.StatusBadRequest},
			{map[string]any{"facts": map[string]bool{"feat_rooftop": true}}, http.StatusBadRequest},
			{map[string]any{"confirmedSpendLkr": -5}, http.StatusBadRequest},
			{map[string]any{}, http.StatusBadRequest},
			{map[string]any{"photos": map[string]bool{"med_fv_foreign": true}}, http.StatusNotFound},
		}
		for _, c := range cases {
			if got := doReqJSON(t, srv, http.MethodPatch, path, adminTok, c.body, nil); got != c.want {
				t.Errorf("PATCH %v: %d, want %d", c.body, got, c.want)
			}
		}
		if got := doReqJSON(t, srv, http.MethodPatch, "/admin/vendors/ven_fv_missing/field-verification", adminTok, map[string]any{"method": "visit"}, nil); got != http.StatusNotFound {
			t.Errorf("unknown vendor: %d, want 404", got)
		}
	})

	t.Run("complete refuses an unfinished check", func(t *testing.T) {
		var out struct {
			Missing []string `json:"missing"`
		}
		if got := doReqJSON(t, srv, http.MethodPost, path+"/complete", adminTok, nil, &out); got != http.StatusConflict {
			t.Fatalf("complete: %d, want 409", got)
		}
		if len(out.Missing) == 0 {
			t.Error("409 should list what is missing")
		}
	})

	t.Run("records the check and audits it", func(t *testing.T) {
		var view fieldCheckResp
		got := doReqJSON(t, srv, http.MethodPatch, path, adminTok, map[string]any{
			"method": "video_call", "notes": "Checked on a call with the owner.", "confirmedSpendLkr": 2500,
			"facts":  map[string]bool{"feat_wifi": true, "amenity:parking": false, "businessNameConfirmed": true},
			"photos": map[string]bool{"med_fv_cover": true, "med_fv_gal": false},
		}, &view)
		if got != http.StatusOK {
			t.Fatalf("PATCH: %d", got)
		}
		if view.Check.Method != "video_call" || view.Check.ConfirmedSpendLKR == nil || *view.Check.ConfirmedSpendLKR != 2500 {
			t.Errorf("check = %+v", view.Check)
		}
		if len(view.Missing) != 0 {
			t.Errorf("missing after full check: %v", view.Missing)
		}
		for _, f := range view.Facts {
			if f.Status == "unchecked" || f.VerifiedBy != "admin@fvtest.dev" {
				t.Errorf("fact %+v", f)
			}
		}
		if !reflect.DeepEqual(view.VerifiedFactIDs, []string{"feat_wifi", "businessNameConfirmed"}) {
			t.Errorf("verifiedFactIds = %v", view.VerifiedFactIDs)
		}
		var n int
		must(t, store.Pool.QueryRow(ctx, `SELECT count(*) FROM admin_audit_log
			WHERE target_id=$1 AND action='vendor.field_check.update' AND actor_id='usr_fv_admin'`, vendor.ID).Scan(&n))
		if n != 1 {
			t.Errorf("audit entries for update: %d, want 1", n)
		}
	})

	t.Run("verified facts helper", func(t *testing.T) {
		v, err := store.VendorByID(ctx, vendor.ID)
		must(t, err)
		got, err := api.VerifiedFactIDs(ctx, v)
		must(t, err)
		if !reflect.DeepEqual(got, []string{"feat_wifi", "businessNameConfirmed"}) {
			t.Errorf("VerifiedFactIDs = %v", got)
		}
		// The vendor turns Wi-Fi off: the staff tick no longer counts.
		must(t, store.UpdateVendorProfile(ctx, vendor.ID, json.RawMessage(`{"amenities":["Parking"],"wifi":{"enabled":false},
			"factVerification":{"businessNameConfirmed":true}}`)))
		v, _ = store.VendorByID(ctx, vendor.ID)
		got, _ = api.VerifiedFactIDs(ctx, v)
		if !reflect.DeepEqual(got, []string{"businessNameConfirmed"}) {
			t.Errorf("after removing wifi: %v", got)
		}
		other, _ := store.VendorByID(ctx, "ven_fv_other")
		byVendor, err := api.VerifiedFactIDsByVendor(ctx, []domain.Vendor{v, other})
		must(t, err)
		if _, ok := byVendor["ven_fv_other"]; ok || len(byVendor[vendor.ID]) != 1 {
			t.Errorf("VerifiedFactIDsByVendor = %v", byVendor)
		}
		// Put Wi-Fi back for the rest of the test.
		must(t, store.UpdateVendorProfile(ctx, vendor.ID, vendor.Profile))
	})

	t.Run("complete stamps verifiedBy and leaves status to approve", func(t *testing.T) {
		var view fieldCheckResp
		if got := doReqJSON(t, srv, http.MethodPost, path+"/complete", adminTok, nil, &view); got != http.StatusOK {
			t.Fatalf("complete: %d", got)
		}
		if !view.Complete || view.Check.CompletedBy != "admin@fvtest.dev" {
			t.Errorf("after complete: %+v", view.Check)
		}
		v, err := store.VendorByID(ctx, vendor.ID)
		must(t, err)
		if v.Status != domain.VendorPending {
			t.Errorf("status changed to %s; going live is the approve action's job", v.Status)
		}
		var p struct {
			FV map[string]any `json:"factVerification"`
		}
		must(t, json.Unmarshal(v.Profile, &p))
		if p.FV["verifiedBy"] != "admin@fvtest.dev" || p.FV["verifiedAt"] == nil || p.FV["businessNameConfirmed"] != true {
			t.Errorf("factVerification = %v", p.FV)
		}
		ok, err := store.FieldVerifiedVendorIDs(ctx, []string{vendor.ID, "ven_fv_other"})
		must(t, err)
		if !ok[vendor.ID] || ok["ven_fv_other"] {
			t.Errorf("FieldVerifiedVendorIDs = %v", ok)
		}
		var n int
		must(t, store.Pool.QueryRow(ctx, `SELECT count(*) FROM admin_audit_log
			WHERE target_id=$1 AND action='vendor.field_check.complete'`, vendor.ID).Scan(&n))
		if n != 1 {
			t.Errorf("audit entries for complete: %d, want 1", n)
		}
		if got := doReqJSON(t, srv, http.MethodPost, "/admin/vendors/"+vendor.ID+"/approve", adminTok, nil, nil); got != http.StatusOK {
			t.Fatalf("approve: %d", got)
		}
	})

	t.Run("reopen clears the stamp", func(t *testing.T) {
		var view fieldCheckResp
		if got := doReqJSON(t, srv, http.MethodPost, path+"/reopen", adminTok, nil, &view); got != http.StatusOK {
			t.Fatalf("reopen: %d", got)
		}
		if view.Complete {
			t.Error("still complete after reopen")
		}
		v, _ := store.VendorByID(ctx, vendor.ID)
		var p struct {
			FV map[string]any `json:"factVerification"`
		}
		must(t, json.Unmarshal(v.Profile, &p))
		if _, ok := p.FV["verifiedBy"]; ok {
			t.Errorf("verifiedBy kept after reopen: %v", p.FV)
		}
		var n int
		must(t, store.Pool.QueryRow(ctx, `SELECT count(*) FROM admin_audit_log
			WHERE target_id=$1 AND action='vendor.field_check.reopen'`, vendor.ID).Scan(&n))
		if n != 1 {
			t.Errorf("audit entries for reopen: %d, want 1", n)
		}
	})
}
