package httpapi_test

// In-feed ads: a vendor builds a campaign, an admin reviews it, the vendor
// pays (fake gateway, signed notify), the scheduler starts it, and the app
// is served it with the nearest venue first. Impressions only count for
// ads actually served, and frequency caps, hiding, age gating and search
// targeting all hold.

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/spotto/server/internal/auth"
	"github.com/spotto/server/internal/config"
	"github.com/spotto/server/internal/domain"
	httpapi "github.com/spotto/server/internal/http"
	"github.com/spotto/server/internal/payments/fake"
	"github.com/spotto/server/internal/store/postgres"
)

const adsFakeSecret = "test-fake-gateway-secret-ads"

type adsFixture struct {
	t      *testing.T
	ctx    context.Context
	store  *postgres.Store
	api    *httpapi.Server
	srv    *httptest.Server
	suffix string
	admin  string
}

func newAdsFixture(t *testing.T) *adsFixture {
	t.Helper()
	store := mustConnect(t)
	t.Cleanup(store.Close)
	suffix := fmt.Sprintf("%d", time.Now().UnixNano())
	adminEmail := "ads-admin-" + suffix + "@example.com"
	cfg := config.Config{CORSOrigins: []string{"http://localhost:3000"}, TOTPEncryptionKey: make([]byte, 32),
		VendorAppURL: "http://localhost:3000", FakeGatewaySecret: adsFakeSecret, SuperAdminEmails: []string{adminEmail}}
	api := httpapi.New(store, auth.NewTokens("test-secret-"+t.Name()), cfg)
	srv := httptest.NewServer(api.Router(cfg))
	t.Cleanup(srv.Close)
	f := &adsFixture{t: t, ctx: context.Background(), store: store, api: api, srv: srv, suffix: suffix}
	// Live campaigns left behind would be served to the next run's travellers.
	t.Cleanup(func() {
		_, _ = store.Pool.Exec(context.Background(), `DELETE FROM ad_campaigns WHERE advertiser_vendor_id LIKE '%' || $1`, suffix)
	})
	pw, _ := auth.HashPassword("testpass123")
	must(t, store.CreateUser(f.ctx, domain.User{ID: "usr_adadm_" + suffix, Email: adminEmail, PasswordHash: pw, Role: domain.RoleAdmin, CreatedAt: time.Now()}))
	f.admin = loginAs(t, srv, adminEmail, "testpass123")
	return f
}

// vendor creates an approved vendor with a listing at lat/lng and returns
// its id and an owner token.
func (f *adsFixture) vendor(name, category string, lat, lng float64) (string, string) {
	f.t.Helper()
	id := fmt.Sprintf("ven_ad_%s_%s", strings.ReplaceAll(strings.ToLower(name), " ", ""), f.suffix)
	must(f.t, f.store.UpsertVendor(f.ctx, domain.Vendor{ID: id, Name: name, Category: category, Town: "Weligama",
		Status: domain.VendorApproved, Tier: "starter", Flags: []string{}, SubmittedAt: time.Now(), Lat: lat, Lng: lng}))
	pw, _ := auth.HashPassword("testpass123")
	email := "o_" + id + "@example.com"
	must(f.t, f.store.CreateUser(f.ctx, domain.User{ID: "usr_" + id, Email: email, PasswordHash: pw, Role: domain.RoleVendor,
		VendorID: &id, VendorRole: domain.VendorRoleOwner, CreatedAt: time.Now()}))
	tok := loginAs(f.t, f.srv, email, "testpass123")
	if st := doReq(f.t, f.srv, http.MethodPut, "/vendor/business", tok, map[string]any{"blurb": "Hello"}); st != http.StatusOK {
		f.t.Fatalf("PUT /vendor/business: %d", st)
	}
	return id, tok
}

func (f *adsFixture) traveller(name string) (string, string) {
	f.t.Helper()
	id := "usr_adtrav_" + name + "_" + f.suffix
	email := id + "@example.com"
	pw, _ := auth.HashPassword("testpass123")
	must(f.t, f.store.CreateUser(f.ctx, domain.User{ID: id, Email: email, PasswordHash: pw, Role: domain.RoleTraveller, CreatedAt: time.Now()}))
	return id, loginAs(f.t, f.srv, email, "testpass123")
}

// creative stores an uploaded image for the campaign and attaches it.
func (f *adsFixture) creative(campaignID, token, basePath string) {
	f.t.Helper()
	mid := "med_ad_" + campaignID
	must(f.t, f.store.InsertMedia(f.ctx, domain.Media{ID: mid, OwnerType: "ad", OwnerID: campaignID, Kind: "image", Role: "ad_image",
		ObjectKey: "ad/" + campaignID + "/x.jpg", URL: "/media/raw/ad/" + campaignID + "/x.jpg", ContentType: "image/jpeg",
		Size: 1000, Status: "ready", CreatedAt: time.Now()}))
	st, body := call(f.t, f.srv, http.MethodPost, basePath+"/"+campaignID+"/creatives", token, map[string]any{
		"mediaId": mid, "headline": "Cold Lion tonight", "body": "Ask for it at the bar", "cta": "Get offer"})
	if st != http.StatusCreated {
		f.t.Fatalf("add creative: %d %v", st, body)
	}
}

func campaignBody(objective string, placements []string, keywords []string) map[string]any {
	return map[string]any{
		"name": "Campaign " + objective, "objective": objective,
		"startsAt": time.Now().Add(-time.Hour).UTC().Format(time.RFC3339), "endsAt": time.Now().Add(7 * 24 * time.Hour).UTC().Format(time.RFC3339),
		"placements": placements, "keywords": keywords, "totalImpressions": 1000,
	}
}

// payFake plays the gateway: a signed success for the purchase.
func (f *adsFixture) payFake(purchaseID string, amountMinor int64) int {
	f.t.Helper()
	g := fake.New(adsFakeSecret, "")
	fields := map[string]string{"order_id": purchaseID, "payment_id": "fakepay_" + purchaseID, "status": "succeeded",
		"amount": fmt.Sprintf("%d.%02d", amountMinor/100, amountMinor%100), "currency": "LKR", "event_id": "ev_" + purchaseID}
	fields["signature"] = g.Sign(fields)
	form := url.Values{}
	for k, v := range fields {
		form.Set(k, v)
	}
	res, err := http.PostForm(f.srv.URL+"/purchases/fake/notify", form)
	if err != nil {
		f.t.Fatal(err)
	}
	res.Body.Close()
	return res.StatusCode
}

func adsList(body map[string]any) []map[string]any {
	raw, _ := body["ads"].([]any)
	out := make([]map[string]any, 0, len(raw))
	for _, a := range raw {
		out = append(out, a.(map[string]any))
	}
	return out
}

func TestAdsVendorCampaignLifecycle(t *testing.T) {
	f := newAdsFixture(t)
	vid, vtok := f.vendor("Sunset Bar", "coffee", 5.97, 80.43)
	_, ttok := f.traveller("a")

	st, body := call(t, f.srv, http.MethodPost, "/vendor/ads", vtok, campaignBody("vendor", []string{"spots_feed"}, nil))
	if st != http.StatusCreated {
		t.Fatalf("create: %d %v", st, body)
	}
	cid := body["id"].(string)

	// Not ready: no creative yet.
	if st, _ := call(t, f.srv, http.MethodPost, "/vendor/ads/"+cid+"/submit", vtok, nil); st != http.StatusBadRequest {
		t.Fatalf("submit without creative: want 400, got %d", st)
	}
	f.creative(cid, vtok, "/vendor/ads")
	if st, b := call(t, f.srv, http.MethodPost, "/vendor/ads/"+cid+"/submit", vtok, nil); st != http.StatusOK {
		t.Fatalf("submit: %d %v", st, b)
	}
	// Can't pay before review, and can't serve before it's live.
	if st, _ := call(t, f.srv, http.MethodPost, "/vendor/ads/"+cid+"/checkout", vtok, nil); st != http.StatusConflict {
		t.Fatalf("checkout before approval: want 409, got %d", st)
	}
	if st, b := call(t, f.srv, http.MethodPost, "/admin/ads/"+cid+"/approve", f.admin, map[string]any{}); st != http.StatusOK {
		t.Fatalf("approve: %d %v", st, b)
	}
	c, err := f.store.AdCampaignByID(f.ctx, cid)
	must(t, err)
	if c.Status != domain.AdPendingPayment || c.PriceMinor <= 0 {
		t.Fatalf("after approval: status %s price %d", c.Status, c.PriceMinor)
	}

	st, body = call(t, f.srv, http.MethodPost, "/vendor/ads/"+cid+"/checkout", vtok, nil)
	if st != http.StatusOK {
		t.Fatalf("checkout: %d %v", st, body)
	}
	pid := body["purchaseId"].(string)
	// A notify for the wrong amount doesn't pay it.
	if st := f.payFake(pid, c.PriceMinor-100); st != http.StatusOK {
		t.Fatalf("mismatched notify: %d", st)
	}
	if c, _ = f.store.AdCampaignByID(f.ctx, cid); c.PaidAt != nil {
		t.Fatal("a notify with the wrong amount must not pay the campaign")
	}
	if st := f.payFake(pid, c.PriceMinor); st != http.StatusOK {
		t.Fatalf("notify: %d", st)
	}
	// A repeat of the same notify changes nothing.
	f.payFake(pid, c.PriceMinor)
	c, _ = f.store.AdCampaignByID(f.ctx, cid)
	if c.PaidAt == nil || c.Status != domain.AdScheduled {
		t.Fatalf("after payment: status %s paid %v", c.Status, c.PaidAt)
	}
	if _, err := f.api.RunAdSchedules(f.ctx, time.Now()); err != nil {
		t.Fatal(err)
	}
	if c, _ = f.store.AdCampaignByID(f.ctx, cid); c.Status != domain.AdLive {
		t.Fatalf("scheduler: want live, got %s", c.Status)
	}

	// Served in the Spots feed, with the venue as the tap target.
	st, body = call(t, f.srv, http.MethodGet, "/ads?placement=spots_feed&limit=3&lat=5.98&lng=80.44", ttok, nil)
	if st != http.StatusOK {
		t.Fatalf("serve: %d %v", st, body)
	}
	var mine map[string]any
	for _, a := range adsList(body) {
		if a["campaignId"] == cid {
			mine = a
		}
	}
	if mine == nil {
		t.Fatalf("campaign not served: %v", body)
	}
	nv := mine["nearestVenue"].(map[string]any)
	if nv["vendorId"] != vid || nv["placeId"] == "" {
		t.Fatalf("nearest venue: %v", nv)
	}
	if cr := mine["creative"].(map[string]any); !strings.Contains(cr["mediaUrl"].(string), "token=") {
		t.Fatalf("creative URL must be signed: %v", cr["mediaUrl"])
	}

	// Not in a placement it didn't buy.
	_, body = call(t, f.srv, http.MethodGet, "/ads?placement=discover", ttok, nil)
	for _, a := range adsList(body) {
		if a["campaignId"] == cid {
			t.Fatal("served in a placement the campaign didn't buy")
		}
	}

	// One impression per serve; a click needs an impression.
	_, ev := call(t, f.srv, http.MethodPost, "/ads/events", ttok, map[string]any{"events": []map[string]any{
		{"campaignId": cid, "kind": "click", "vendorId": vid}}})
	if ev["accepted"].(float64) != 0 {
		t.Fatal("a click before any impression must not count")
	}
	_, ev = call(t, f.srv, http.MethodPost, "/ads/events", ttok, map[string]any{"events": []map[string]any{
		{"campaignId": cid, "kind": "impression"}, {"campaignId": cid, "kind": "impression"}, {"campaignId": cid, "kind": "click", "vendorId": vid}}})
	if ev["accepted"].(float64) != 2 {
		t.Fatalf("want 1 impression + 1 click accepted (served once), got %v", ev["accepted"])
	}
	if c, _ = f.store.AdCampaignByID(f.ctx, cid); c.ImpressionsServed != 1 || c.Clicks != 1 {
		t.Fatalf("counters: impressions %d clicks %d", c.ImpressionsServed, c.Clicks)
	}

	// Frequency cap: at most 3 serves a day per user.
	for i := 0; i < 5; i++ {
		call(t, f.srv, http.MethodGet, "/ads?placement=spots_feed&limit=3", ttok, nil)
	}
	_, body = call(t, f.srv, http.MethodGet, "/ads?placement=spots_feed&limit=3", ttok, nil)
	for _, a := range adsList(body) {
		if a["campaignId"] == cid {
			t.Fatal("frequency cap not applied")
		}
	}

	// Hiding stops it for that user only.
	_, t2 := f.traveller("b")
	if st, _ := call(t, f.srv, http.MethodPost, "/ads/"+cid+"/hide", t2, nil); st != http.StatusNoContent {
		t.Fatalf("hide: %d", st)
	}
	_, body = call(t, f.srv, http.MethodGet, "/ads?placement=spots_feed&limit=3", t2, nil)
	for _, a := range adsList(body) {
		if a["campaignId"] == cid {
			t.Fatal("hidden ad served again")
		}
	}

	// Another vendor can't see or change it.
	_, otherTok := f.vendor("Other Cafe", "coffee", 6.0, 80.5)
	if st, _ := call(t, f.srv, http.MethodGet, "/vendor/ads/"+cid, otherTok, nil); st != http.StatusNotFound {
		t.Fatalf("other vendor read: want 404, got %d", st)
	}

	// Budget spent: the scheduler ends it.
	_, err = f.store.Pool.Exec(f.ctx, `UPDATE ad_campaigns SET impressions_served = total_impressions WHERE id=$1`, cid)
	must(t, err)
	f.api.RunAdSchedules(f.ctx, time.Now())
	if c, _ = f.store.AdCampaignByID(f.ctx, cid); c.Status != domain.AdEnded {
		t.Fatalf("spent campaign: want ended, got %s", c.Status)
	}
}

func TestAdsBrandCampaignNearestVenueAndAgeGate(t *testing.T) {
	f := newAdsFixture(t)
	brandID, _ := f.vendor("Lion Brewery", "alcohol-brand", 6.9, 79.86)
	far, _ := f.vendor("Galle Bar", "coffee", 6.03, 80.21)       // ~25 km from Weligama
	near, _ := f.vendor("Weligama Bar", "coffee", 5.973, 80.429) // in Weligama
	mid, _ := f.vendor("Mirissa Bar", "coffee", 5.946, 80.459)   // ~5 km

	// Admin-sold deal: created by an admin, approved with an invoice.
	body := campaignBody("brand", []string{"spots_feed", "search"}, []string{"beer", "lager"})
	body["advertiserVendorId"] = brandID
	st, created := call(t, f.srv, http.MethodPost, "/admin/ads", f.admin, body)
	if st != http.StatusCreated {
		t.Fatalf("admin create: %d %v", st, created)
	}
	cid := created["id"].(string)
	if created["adultsOnly"] != true {
		t.Fatal("an alcohol brand's campaign must be 18+")
	}
	f.creative(cid, f.admin, "/admin/ads")
	st, vres := call(t, f.srv, http.MethodPut, "/admin/ads/"+cid+"/venues", f.admin, map[string]any{"venues": []map[string]any{
		{"vendorId": far}, {"vendorId": near, "offerNote": "2 for 1 till 8pm"}, {"vendorId": mid}}})
	if st != http.StatusOK {
		t.Fatalf("venues: %d %v", st, vres)
	}
	if st, b := call(t, f.srv, http.MethodPost, "/admin/ads/"+cid+"/approve", f.admin, map[string]any{}); st != http.StatusBadRequest {
		t.Fatalf("admin campaign without invoice ref: want 400, got %d %v", st, b)
	}
	if st, b := call(t, f.srv, http.MethodPost, "/admin/ads/"+cid+"/approve", f.admin, map[string]any{"invoiceRef": "INV-1001"}); st != http.StatusOK {
		t.Fatalf("approve: %d %v", st, b)
	}
	f.api.RunAdSchedules(f.ctx, time.Now())

	uid, ttok := f.traveller("c")
	// Not confirmed 18+: never served.
	_, res := call(t, f.srv, http.MethodGet, "/ads?placement=spots_feed&limit=3&lat=5.972&lng=80.43", ttok, nil)
	for _, a := range adsList(res) {
		if a["campaignId"] == cid {
			t.Fatal("age-restricted ad served to a user who hasn't confirmed 18+")
		}
	}
	if st, _ := call(t, f.srv, http.MethodPut, "/me/adult-confirmation", ttok, map[string]any{"confirmed": true}); st != http.StatusOK {
		t.Fatalf("confirm 18+: %d", st)
	}
	_ = uid

	// Search: only when the search mentions a keyword.
	_, res = call(t, f.srv, http.MethodGet, "/ads?placement=search&q=sunset+yoga&lat=5.972&lng=80.43", ttok, nil)
	for _, a := range adsList(res) {
		if a["campaignId"] == cid {
			t.Fatal("search ad served for an unrelated search")
		}
	}
	_, res = call(t, f.srv, http.MethodGet, "/ads?placement=search&q=cold+beer+weligama&lat=5.972&lng=80.43", ttok, nil)
	var ad map[string]any
	for _, a := range adsList(res) {
		if a["campaignId"] == cid {
			ad = a
		}
	}
	if ad == nil {
		t.Fatalf("brand ad not served for a matching search: %v", res)
	}
	venues := ad["venues"].([]any)
	if len(venues) != 3 {
		t.Fatalf("want 3 venues, got %d", len(venues))
	}
	order := []string{}
	for _, v := range venues {
		order = append(order, v.(map[string]any)["vendorId"].(string))
	}
	if order[0] != near || order[1] != mid || order[2] != far {
		t.Fatalf("venues must be nearest first: %v", order)
	}
	if nv := ad["nearestVenue"].(map[string]any); nv["offerNote"] != "2 for 1 till 8pm" {
		t.Fatalf("nearest venue offer note: %v", nv)
	}

	// Tapping the ad is the click; picking a venue from its list counts for
	// that venue without counting a second click.
	_, ev := call(t, f.srv, http.MethodPost, "/ads/events", ttok, map[string]any{"events": []map[string]any{
		{"campaignId": cid, "kind": "venue_click", "vendorId": mid},
		{"campaignId": cid, "kind": "impression"}, {"campaignId": cid, "kind": "click"},
		{"campaignId": cid, "kind": "venue_click", "vendorId": mid}}})
	if ev["accepted"].(float64) != 3 {
		t.Fatalf("want impression, click and one venue click accepted, got %v", ev["accepted"])
	}
	if c, _ := f.store.AdCampaignByID(f.ctx, cid); c.Clicks != 1 {
		t.Fatalf("a venue pick must not add a click: %d", c.Clicks)
	}
	if totals, _ := f.store.AdVenueClickTotals(f.ctx, cid); len(totals) != 1 || totals[0].VendorID != mid || totals[0].Clicks != 1 {
		t.Fatalf("venue clicks: %+v", totals)
	}

	// A venue that opts out is no longer listed.
	_, nearTok := loginVendorOwner(t, f, near)
	if st, _ := call(t, f.srv, http.MethodPost, "/vendor/ads/"+cid+"/opt-out", nearTok, map[string]any{"optOut": true}); st != http.StatusOK {
		t.Fatalf("opt out: %d", st)
	}
	_, res = call(t, f.srv, http.MethodGet, "/ads?placement=search&q=beer&lat=5.972&lng=80.43", ttok, nil)
	for _, a := range adsList(res) {
		if a["campaignId"] == cid {
			for _, v := range a["venues"].([]any) {
				if v.(map[string]any)["vendorId"] == near {
					t.Fatal("opted-out venue still listed")
				}
			}
		}
	}
}

// loginVendorOwner logs in as the owner fixture.vendor created.
func loginVendorOwner(t *testing.T, f *adsFixture, vendorID string) (string, string) {
	return vendorID, loginAs(t, f.srv, "o_"+vendorID+"@example.com", "testpass123")
}

func TestAdsBrandObjectiveOnlyForBrands(t *testing.T) {
	f := newAdsFixture(t)
	_, vtok := f.vendor("Plain Cafe", "coffee", 6, 80)
	if st, _ := call(t, f.srv, http.MethodPost, "/vendor/ads", vtok, campaignBody("brand", []string{"spots_feed"}, nil)); st != http.StatusBadRequest {
		t.Fatalf("non-brand vendor creating a brand campaign: want 400, got %d", st)
	}
	if st, _ := call(t, f.srv, http.MethodPost, "/vendor/ads", vtok, campaignBody("vendor", []string{"search"}, nil)); st != http.StatusBadRequest {
		t.Fatalf("search ad without keywords: want 400, got %d", st)
	}
}

func TestAdPricingQuote(t *testing.T) {
	p := domain.DefaultAdPricing()
	if got := p.Quote(10000, []string{"spots_feed"}, false); got != 400000 {
		t.Fatalf("10k feed impressions: want LKR 4,000, got %d", got)
	}
	if got := p.Quote(10000, []string{"spots_feed", "discover"}, true); got != 1000000 {
		t.Fatalf("dearest placement plus video: want LKR 10,000, got %d", got)
	}
	if got := p.Quote(1000, []string{"spots_feed"}, false); got != p.MinSpendMinor {
		t.Fatalf("minimum spend: got %d", got)
	}
}
