package httpapi_test

// Vendor tiers: picking a tier on approval, changing it one vendor at a
// time and in bulk, the history of who changed what and when, the vendor
// portal showing the tier's price, the package builder's guards, and that
// a tier never changes ranking.

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"
	"time"

	"github.com/spotto/server/internal/auth"
	"github.com/spotto/server/internal/config"
	"github.com/spotto/server/internal/domain"
	httpapi "github.com/spotto/server/internal/http"
	"github.com/spotto/server/internal/store/postgres"
)

type tierFixture struct {
	store     *postgres.Store
	srv       *httptest.Server
	superTok  string
	viewerTok string
	ownerTok  string
	ids       []string // ven_tiertst_0..3; 0 is pending, 0's owner is the portal user
}

func newTierFixture(t *testing.T) *tierFixture {
	t.Helper()
	store := mustConnect(t)
	t.Cleanup(store.Close)
	ctx := context.Background()
	purge := func() {
		for _, q := range []string{
			`DELETE FROM platform_settings WHERE key = 'vendor_packages'`,
			`DELETE FROM admin_audit_log WHERE target_id LIKE 'ven_tiertst_%'`,
			`DELETE FROM users WHERE id LIKE 'usr_tiertst_%'`,
			`DELETE FROM vendors WHERE id LIKE 'ven_tiertst_%'`,
		} {
			if _, err := store.Pool.Exec(ctx, q); err != nil {
				t.Fatalf("purge %q: %v", q, err)
			}
		}
	}
	purge()
	t.Cleanup(purge)

	cfg := config.Config{
		CORSOrigins: []string{"http://localhost:3000"}, TOTPEncryptionKey: make([]byte, 32),
		VendorAppURL: "http://vendor.test", SuperAdminEmails: []string{"super@tiertst.dev"},
	}
	srv := httptest.NewServer(httpapi.New(store, auth.NewTokens("test-secret-"+t.Name()), cfg).Router(cfg))
	t.Cleanup(srv.Close)

	now := time.Now()
	f := &tierFixture{store: store, srv: srv}
	for i := 0; i < 4; i++ {
		id := fmt.Sprintf("ven_tiertst_%d", i)
		status := domain.VendorApproved
		if i == 0 {
			status = domain.VendorPending
		}
		must(t, store.UpsertVendor(ctx, domain.Vendor{ID: id, Name: "Tier Cafe " + id, Category: "coffee", Town: "Galle",
			Status: status, Tier: domain.DefaultTierSlug, Flags: []string{}, SubmittedAt: now}))
		f.ids = append(f.ids, id)
	}
	pw, _ := auth.HashPassword("testpass123")
	ven0 := f.ids[0]
	for _, u := range []domain.User{
		{ID: "usr_tiertst_super", Email: "super@tiertst.dev", Name: "Tier Super", Role: domain.RoleAdmin},
		{ID: "usr_tiertst_viewer", Email: "viewer@tiertst.dev", Name: "Tier Viewer", Role: domain.RoleAdmin},
		{ID: "usr_tiertst_owner", Email: "owner@tiertst.dev", Name: "Tier Owner", Role: domain.RoleVendor,
			VendorID: &ven0, VendorRole: domain.VendorRoleOwner},
	} {
		u.PasswordHash, u.CreatedAt = pw, now
		must(t, store.CreateUser(ctx, u))
	}
	if _, err := store.Pool.Exec(ctx, `UPDATE users SET admin_permissions='{vendors.view,queue.view}' WHERE id='usr_tiertst_viewer'`); err != nil {
		t.Fatal(err)
	}
	f.superTok = loginAs(t, srv, "super@tiertst.dev", "testpass123")
	f.viewerTok = loginAs(t, srv, "viewer@tiertst.dev", "testpass123")
	f.ownerTok = loginAs(t, srv, "owner@tiertst.dev", "testpass123")
	return f
}

func (f *tierFixture) tierOf(t *testing.T, id string) string {
	t.Helper()
	tier, err := f.store.VendorTier(context.Background(), id)
	must(t, err)
	return tier
}

func (f *tierFixture) history(t *testing.T, id string) []domain.VendorTierChange {
	t.Helper()
	var out []domain.VendorTierChange
	if s := getAuthJSON(t, f.srv, "/admin/vendors/"+id+"/tier-history", f.viewerTok, &out); s != http.StatusOK {
		t.Fatalf("tier history: %d", s)
	}
	return out
}

func TestVendorTierOnApprovalAndChange(t *testing.T) {
	f := newTierFixture(t)
	ven := f.ids[0]

	// The tiers an admin picks from, with the default test prices.
	var tiers struct {
		Tiers       []map[string]any `json:"tiers"`
		DefaultTier string           `json:"defaultTier"`
	}
	if s := getAuthJSON(t, f.srv, "/admin/vendor-tiers", f.viewerTok, &tiers); s != http.StatusOK {
		t.Fatalf("vendor tiers: %d", s)
	}
	prices := map[string]any{}
	for _, tr := range tiers.Tiers {
		prices[tr["name"].(string)] = tr["monthlyPrice"]
	}
	if tiers.DefaultTier != "starter" || prices["Small cafe"] != float64(3000) || prices["Mid-range"] != float64(6000) || prices["Upper range"] != float64(12000) {
		t.Fatalf("tiers %+v", tiers)
	}

	// An unknown tier is refused and the vendor stays pending.
	if s, _ := doJSON(t, http.MethodPost, f.srv.URL+"/admin/vendors/"+ven+"/approve", f.superTok, map[string]any{"tier": "gold"}); s != http.StatusBadRequest {
		t.Fatalf("approve with unknown tier: %d", s)
	}
	v, err := f.store.VendorByID(context.Background(), ven)
	must(t, err)
	if v.Status != domain.VendorPending {
		t.Fatalf("status after refused approval: %s", v.Status)
	}

	// Approving with a tier puts the vendor in it, recorded as approval.
	if s, _ := doJSON(t, http.MethodPost, f.srv.URL+"/admin/vendors/"+ven+"/approve", f.superTok, map[string]any{"tier": "pro"}); s != http.StatusOK {
		t.Fatalf("approve with tier: %d", s)
	}
	if got := f.tierOf(t, ven); got != "pro" {
		t.Fatalf("tier after approval = %s", got)
	}
	h := f.history(t, ven)
	if len(h) != 1 || h[0].FromTier != "starter" || h[0].ToTier != "pro" || h[0].Source != domain.TierSourceApproval ||
		h[0].ChangedBy == nil || *h[0].ChangedBy != "usr_tiertst_super" || h[0].ChangedByEmail != "super@tiertst.dev" || h[0].CreatedAt.IsZero() {
		t.Fatalf("history after approval: %+v", h)
	}

	// The vendor portal shows the tier and its price.
	var billing struct {
		CurrentPackage string               `json:"currentPackage"`
		Tier           domain.VendorPackage `json:"tier"`
	}
	if s := getAuthJSON(t, f.srv, "/vendor/billing", f.ownerTok, &billing); s != http.StatusOK {
		t.Fatalf("vendor billing: %d", s)
	}
	if billing.CurrentPackage != "pro" || billing.Tier.Name != "Upper range" || billing.Tier.MonthlyPrice != 12000 {
		t.Fatalf("vendor billing tier: %+v", billing)
	}
	// ...and its limits come from the tier.
	var ent struct {
		Entitlements httpapi.VendorEntitlements `json:"entitlements"`
	}
	getAuthJSON(t, f.srv, "/vendor/entitlements", f.ownerTok, &ent)
	if ent.Entitlements.Tier != "pro" || ent.Entitlements.ActiveOffersLimit != -1 {
		t.Fatalf("entitlements on the upper tier: %+v", ent.Entitlements)
	}

	// Changing it later needs vendors.edit.
	if s, _ := doJSON(t, http.MethodPut, f.srv.URL+"/admin/vendors/"+ven+"/tier", f.viewerTok, map[string]any{"tier": "growth"}); s != http.StatusForbidden {
		t.Fatalf("change without vendors.edit: %d", s)
	}
	s, out := doJSON(t, http.MethodPut, f.srv.URL+"/admin/vendors/"+ven+"/tier", f.superTok, map[string]any{"tier": "growth", "reason": "Smaller than it looked"})
	if s != http.StatusOK || out["changed"] != true {
		t.Fatalf("change tier: %d %v", s, out)
	}
	getAuthJSON(t, f.srv, "/vendor/entitlements", f.ownerTok, &ent)
	if ent.Entitlements.Tier != "growth" || ent.Entitlements.ActiveOffersLimit != 5 {
		t.Fatalf("entitlements on mid-range: %+v", ent.Entitlements)
	}
	// The same tier again changes and records nothing.
	if s, out := doJSON(t, http.MethodPut, f.srv.URL+"/admin/vendors/"+ven+"/tier", f.superTok, map[string]any{"tier": "growth"}); s != http.StatusOK || out["changed"] != false {
		t.Fatalf("same tier: %d %v", s, out)
	}
	h = f.history(t, ven)
	if len(h) != 2 || h[0].ToTier != "growth" || h[0].FromTier != "pro" || h[0].Source != domain.TierSourceAdmin || h[0].Reason != "Smaller than it looked" {
		t.Fatalf("history after change (newest first): %+v", h)
	}
	// It's in the admin audit log too.
	var n int
	must(t, f.store.Pool.QueryRow(context.Background(),
		`SELECT count(*) FROM admin_audit_log WHERE action = 'vendor.tier_change' AND target_id = $1`, ven).Scan(&n))
	if n != 2 {
		t.Fatalf("%d tier_change audit entries, want 2", n)
	}
	if s, _ := doJSON(t, http.MethodPut, f.srv.URL+"/admin/vendors/ven_tiertst_nope/tier", f.superTok, map[string]any{"tier": "growth"}); s != http.StatusNotFound {
		t.Fatalf("unknown vendor: %d", s)
	}
	if s, _ := doJSON(t, http.MethodPut, f.srv.URL+"/admin/vendors/"+ven+"/tier", f.superTok, map[string]any{"tier": ""}); s != http.StatusBadRequest {
		t.Fatalf("empty tier: %d", s)
	}
}

func TestVendorTierBulkMoveAndFilter(t *testing.T) {
	f := newTierFixture(t)
	must(t, func() error {
		_, err := f.store.SetVendorTiers(context.Background(), postgres.TierChange{VendorIDs: []string{f.ids[3]}, Tier: "growth", Source: domain.TierSourceAdmin})
		return err
	}())

	if s, _ := doJSON(t, http.MethodPost, f.srv.URL+"/admin/vendors/tier", f.viewerTok,
		map[string]any{"vendorIds": f.ids[1:], "tier": "growth"}); s != http.StatusForbidden {
		t.Fatalf("bulk without vendors.edit: %d", s)
	}
	if s, _ := doJSON(t, http.MethodPost, f.srv.URL+"/admin/vendors/tier", f.superTok,
		map[string]any{"vendorIds": []string{}, "tier": "growth"}); s != http.StatusBadRequest {
		t.Fatalf("bulk with no vendors: %d", s)
	}
	tooMany := make([]string, domain.MaxBulkTierMove+1)
	for i := range tooMany {
		tooMany[i] = fmt.Sprintf("ven_x_%d", i)
	}
	if s, _ := doJSON(t, http.MethodPost, f.srv.URL+"/admin/vendors/tier", f.superTok,
		map[string]any{"vendorIds": tooMany, "tier": "growth"}); s != http.StatusBadRequest {
		t.Fatalf("bulk over the cap: %d", s)
	}

	// Two move, one is already there, one id is no vendor.
	s, out := doJSON(t, http.MethodPost, f.srv.URL+"/admin/vendors/tier", f.superTok, map[string]any{
		"vendorIds": []string{f.ids[1], f.ids[2], f.ids[3], "ven_tiertst_gone", f.ids[1]}, "tier": "growth", "reason": "Season review",
	})
	if s != http.StatusOK || out["moved"] != float64(2) || out["unchanged"] != float64(1) {
		t.Fatalf("bulk move: %d %v", s, out)
	}
	if m, _ := out["missing"].([]any); len(m) != 1 || m[0] != "ven_tiertst_gone" {
		t.Fatalf("bulk missing: %v", out["missing"])
	}
	for _, id := range f.ids[1:] {
		if got := f.tierOf(t, id); got != "growth" {
			t.Fatalf("%s tier = %s", id, got)
		}
	}
	if h := f.history(t, f.ids[1]); len(h) != 1 || h[0].Source != domain.TierSourceBulk || h[0].Reason != "Season review" {
		t.Fatalf("bulk history: %+v", h)
	}
	if h := f.history(t, f.ids[3]); len(h) != 1 || h[0].Source != domain.TierSourceAdmin {
		t.Fatalf("an unchanged vendor got a bulk row: %+v", h)
	}

	// Filter the list by tier.
	var list []domain.Vendor
	getAuthJSON(t, f.srv, "/admin/vendors?tier=growth", f.viewerTok, &list)
	var got []string
	for _, v := range list {
		if v.Tier != "growth" {
			t.Fatalf("filtered list has %s on %s", v.ID, v.Tier)
		}
		if slices.Contains(f.ids, v.ID) {
			got = append(got, v.ID)
		}
	}
	slices.Sort(got)
	if !slices.Equal(got, f.ids[1:]) {
		t.Fatalf("growth filter = %v, want %v", got, f.ids[1:])
	}
}

func TestVendorTierPackageBuilderGuards(t *testing.T) {
	f := newTierFixture(t)
	put := func(cfg domain.PackagesConfig) (int, map[string]any) {
		var body map[string]any
		b, _ := json.Marshal(cfg)
		_ = json.Unmarshal(b, &body)
		return doJSON(t, http.MethodPut, f.srv.URL+"/admin/packages", f.superTok, body)
	}
	_, err := f.store.SetVendorTiers(context.Background(), postgres.TierChange{VendorIDs: []string{f.ids[1]}, Tier: "pro", Source: domain.TierSourceAdmin})
	must(t, err)

	// A tier with vendors on it can't be removed.
	cfg := domain.DefaultPackagesConfig()
	cfg.Packages = cfg.Packages[:2]
	if s, out := put(cfg); s != http.StatusConflict {
		t.Fatalf("removing a tier in use: %d %v", s, out)
	}
	// The default tier can't be removed.
	cfg = domain.DefaultPackagesConfig()
	cfg.Packages = cfg.Packages[1:]
	if s, _ := put(cfg); s != http.StatusBadRequest {
		t.Fatalf("removing the default tier: %d", s)
	}
	// No tier may sell better ranking.
	cfg = domain.DefaultPackagesConfig()
	cfg.Packages[2].Features = append(cfg.Packages[2].Features, domain.PackageFeature{ID: domain.LegacyFeatPriorityRanking, Name: "Priority Category Ranking"})
	if s, _ := put(cfg); s != http.StatusBadRequest {
		t.Fatalf("a ranking feature: %d", s)
	}
	cfg = domain.DefaultPackagesConfig()
	cfg.Packages[1].Features = append(cfg.Packages[1].Features, domain.PackageFeature{ID: "feat_custom_top", Name: "Top ranking in town"})
	if s, _ := put(cfg); s != http.StatusBadRequest {
		t.Fatalf("a custom ranking feature: %d", s)
	}
	// Admins change names, prices and limits; the vendor portal follows.
	cfg = domain.DefaultPackagesConfig()
	cfg.Packages[2].Name, cfg.Packages[2].MonthlyPrice = "Hotels", 15000
	cfg.FeaturePool = append(cfg.FeaturePool, domain.PackageFeature{ID: domain.LegacyFeatPriorityRanking, Name: "Priority Category Ranking"})
	if s, out := put(cfg); s != http.StatusOK {
		t.Fatalf("editing a tier: %d %v", s, out)
	}
	saved, err := f.store.GetVendorPackages(context.Background())
	must(t, err)
	for _, ft := range saved.FeaturePool {
		if domain.SellsRanking(ft) {
			t.Fatalf("ranking feature kept in the pool: %+v", ft)
		}
	}
	if saved.TierPrice("pro", domain.IntervalMonthly) != 15000 {
		t.Fatalf("pro tier price = %d", saved.TierPrice("pro", domain.IntervalMonthly))
	}
}

// Paying never buys a better position: the only thing a tier gives a
// place is the sponsored label (and its separate slot), which leaves the
// ranked order and match % alone. Two otherwise identical places rank the
// same whichever of them is sponsored.
func TestVendorTierDoesNotChangeRanking(t *testing.T) {
	store := mustConnect(t)
	defer store.Close()
	ctx := context.Background()
	cfg := config.Config{CORSOrigins: []string{"http://localhost:3000"}, TOTPEncryptionKey: make([]byte, 32)}
	srv := httptest.NewServer(httpapi.New(store, auth.NewTokens("test-secret-"+t.Name()), cfg).Router(cfg))
	t.Cleanup(srv.Close)
	purge := func() {
		store.Pool.Exec(ctx, `DELETE FROM places WHERE id LIKE 'plc_tierrk_%'`)
		store.Pool.Exec(ctx, `DELETE FROM users WHERE id = 'usr_tierrk_user'`)
	}
	purge()
	t.Cleanup(purge)
	pw, _ := auth.HashPassword("testpass123")
	must(t, store.CreateUser(ctx, domain.User{ID: "usr_tierrk_user", Email: "user@tierrk.dev", Role: domain.RoleTraveller, PasswordHash: pw, CreatedAt: time.Now()}))
	user := loginAs(t, srv, "user@tierrk.dev", "testpass123")

	const lat, lng = 8.9100, 80.9000 // far from other tests' places
	put := func(sponsored string) {
		for _, id := range []string{"plc_tierrk_a", "plc_tierrk_b"} {
			sp := id == sponsored
			must(t, store.UpsertPlace(ctx, domain.Place{ID: id, Name: id, Data: json.RawMessage(fmt.Sprintf(
				`{"lat":%.6f,"lng":%.6f,"categoryId":"restaurants","type":"Restaurant","isSponsored":%v,"sponsored":%v}`,
				lat+0.005, lng, sp, sp))}))
		}
	}
	ranked := func(query string) ([]string, []float64) {
		var ids []string
		var pct []float64
		for _, m := range placesList(t, srv, user, query) {
			if id, _ := m["id"].(string); len(id) > 11 && id[:11] == "plc_tierrk_" {
				ids = append(ids, id)
				p, _ := m["matchPercent"].(float64)
				pct = append(pct, p)
			}
		}
		return ids, pct
	}
	for _, q := range []string{fmt.Sprintf("sort=vibe&lat=%v&lng=%v", lat, lng), fmt.Sprintf("lat=%v&lng=%v", lat, lng)} {
		put("plc_tierrk_a")
		idsA, pctA := ranked(q)
		put("plc_tierrk_b")
		idsB, pctB := ranked(q)
		if len(idsA) != 2 || !slices.Equal(idsA, idsB) || !slices.Equal(pctA, pctB) {
			t.Fatalf("%s: order with a sponsored %v %v, with b sponsored %v %v", q, idsA, pctA, idsB, pctB)
		}
	}
}
