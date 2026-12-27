package httpapi_test

// PayHere billing end to end against real Postgres: checkout signing, the
// notify callback (signature, amount, idempotency, renewals, failures,
// plan switches), expiry, card tokenisation and admin comps. PayHere itself
// is never called; callbacks are signed with the test merchant secret.

import (
	"context"
	"errors"
	"io"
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
	"github.com/spotto/server/internal/payhere"
	"github.com/spotto/server/internal/store/postgres"
)

const (
	bilPrefix      = "bil_test_"
	testMerchantID = "1299999"
	testSecret     = "test-merchant-secret"
)

type billingFixture struct {
	store    *postgres.Store
	srv      *httptest.Server
	api      *httpapi.Server
	ph       *payhere.Client
	vendorID string
	ownerTok string
	travTok  string
	travID   string
	superTok string
	totpKey  []byte
}

func cleanupBilling(t *testing.T, store *postgres.Store) {
	t.Helper()
	ctx := context.Background()
	for _, q := range []string{
		`DELETE FROM payment_methods WHERE user_id LIKE 'bil_test_%'`,
		`DELETE FROM payment_transactions WHERE vendor_id LIKE 'bil_test_%' OR user_id LIKE 'bil_test_%'`,
		`DELETE FROM payment_orders WHERE vendor_id LIKE 'bil_test_%' OR user_id LIKE 'bil_test_%'`,
		`DELETE FROM vendor_subscriptions WHERE vendor_id LIKE 'bil_test_%'`,
		`DELETE FROM users WHERE id LIKE 'bil_test_%'`,
		`DELETE FROM vendors WHERE id LIKE 'bil_test_%'`,
	} {
		if _, err := store.Pool.Exec(ctx, q); err != nil {
			t.Fatalf("cleanup %q: %v", q, err)
		}
	}
}

func newBillingFixture(t *testing.T, payments bool) *billingFixture {
	t.Helper()
	store := mustConnect(t)
	t.Cleanup(store.Close)
	cleanupBilling(t, store)
	t.Cleanup(func() { cleanupBilling(t, store) })
	ctx := context.Background()
	// Start from the default LKR packages whatever another test saved.
	if _, err := store.Pool.Exec(ctx, `DELETE FROM platform_settings WHERE key = 'vendor_packages'`); err != nil {
		t.Fatal(err)
	}

	totpKey := make([]byte, 32)
	for i := range totpKey {
		totpKey[i] = byte(i + 1)
	}
	cfg := config.Config{
		CORSOrigins: []string{"http://localhost:3000"}, TOTPEncryptionKey: totpKey,
		VendorAppURL: "http://vendor.test", PublicAPIURL: "https://api.test",
		SuperAdminEmails: []string{"super@" + bilPrefix + "dev"},
	}
	if payments {
		cfg.PayHereMerchantID, cfg.PayHereMerchantSecret, cfg.PayHereSandbox = testMerchantID, testSecret, true
	}
	api := httpapi.New(store, auth.NewTokens("test-secret-"+t.Name()), cfg)
	api.Mail = &recordingMailer{}
	srv := httptest.NewServer(api.Router(cfg))
	t.Cleanup(srv.Close)

	now := time.Now()
	pw, _ := auth.HashPassword("testpass123")
	vendorID := bilPrefix + "ven"
	must(t, store.UpsertVendor(ctx, domain.Vendor{ID: vendorID, Name: "Billing Cafe", Category: "coffee", Town: "Galle",
		Status: domain.VendorApproved, Tier: domain.DefaultTierSlug, Flags: []string{}, SubmittedAt: now}))
	for _, u := range []domain.User{
		{ID: bilPrefix + "owner", Email: "owner@" + bilPrefix + "dev", Name: "Nimal Perera", Role: domain.RoleVendor,
			VendorID: &vendorID, VendorRole: domain.VendorRoleOwner},
		{ID: bilPrefix + "trav", Email: "trav@" + bilPrefix + "dev", Name: "Lena", Role: domain.RoleTraveller},
		{ID: bilPrefix + "super", Email: "super@" + bilPrefix + "dev", Role: domain.RoleAdmin},
	} {
		u.PasswordHash, u.CreatedAt = pw, now
		must(t, store.CreateUser(ctx, u))
	}
	f := &billingFixture{
		store: store, srv: srv, api: api, vendorID: vendorID, totpKey: totpKey, travID: bilPrefix + "trav",
		ownerTok: loginAs(t, srv, "owner@"+bilPrefix+"dev", "testpass123"),
		travTok:  loginAs(t, srv, "trav@"+bilPrefix+"dev", "testpass123"),
		superTok: loginAs(t, srv, "super@"+bilPrefix+"dev", "testpass123"),
	}
	if payments {
		f.ph = payhere.New(payhere.Config{MerchantID: testMerchantID, MerchantSecret: testSecret, Sandbox: true})
	}
	return f
}

// notify posts a PayHere callback, signed unless sign is false.
func (f *billingFixture) notify(t *testing.T, fields map[string]string, sign bool) int {
	t.Helper()
	form := url.Values{"merchant_id": {testMerchantID}, "payhere_currency": {"LKR"}}
	for k, v := range fields {
		form.Set(k, v)
	}
	if sign {
		form.Set("md5sig", f.ph.SignForTest(form))
	} else {
		form.Set("md5sig", strings.Repeat("0", 32))
	}
	res, err := http.Post(f.srv.URL+"/billing/payhere/notify", "application/x-www-form-urlencoded", strings.NewReader(form.Encode()))
	if err != nil {
		t.Fatal(err)
	}
	io.Copy(io.Discard, res.Body)
	res.Body.Close()
	return res.StatusCode
}

func (f *billingFixture) checkout(t *testing.T, pkg, interval string) (int, map[string]string) {
	t.Helper()
	var out struct {
		Action string
		Fields map[string]string
	}
	status := postAuthJSON(t, f.srv, "/vendor/billing/checkout", f.ownerTok, map[string]string{"package": pkg, "interval": interval}, &out)
	if status == http.StatusOK && out.Action != "https://sandbox.payhere.lk/pay/checkout" {
		t.Fatalf("checkout action = %q", out.Action)
	}
	return status, out.Fields
}

func (f *billingFixture) sub(t *testing.T) domain.VendorSubscription {
	t.Helper()
	s, err := f.store.VendorSubscription(context.Background(), f.vendorID)
	if err != nil {
		t.Fatalf("vendor subscription: %v", err)
	}
	return s
}

func (f *billingFixture) tier(t *testing.T) string {
	t.Helper()
	var tier string
	must(t, f.store.Pool.QueryRow(context.Background(), `SELECT tier FROM vendors WHERE id = $1`, f.vendorID).Scan(&tier))
	return tier
}

// setTier puts the vendor into a tier, as an admin does.
func (f *billingFixture) setTier(t *testing.T, slug string) {
	t.Helper()
	if _, err := f.store.SetVendorTiers(context.Background(), postgres.TierChange{
		VendorIDs: []string{f.vendorID}, Tier: slug, Source: domain.TierSourceAdmin}); err != nil {
		t.Fatal(err)
	}
}

// subStatus is the vendor's paid plan status, "" when it has none.
func (f *billingFixture) subStatus(t *testing.T) string {
	t.Helper()
	s, err := f.store.VendorSubscription(context.Background(), f.vendorID)
	if errors.Is(err, postgres.ErrNotFound) {
		return ""
	}
	if err != nil {
		t.Fatal(err)
	}
	return s.Status
}

func TestBillingUnconfiguredRefusesCheckout(t *testing.T) {
	f := newBillingFixture(t, false)
	status, _ := f.checkout(t, "", "monthly")
	if status != http.StatusServiceUnavailable {
		t.Fatalf("checkout without PayHere: status %d, want 503", status)
	}
	if f.subStatus(t) != "" {
		t.Fatal("plan started without a payment")
	}
	var n int
	must(t, f.store.Pool.QueryRow(context.Background(),
		`SELECT count(*) FROM payment_transactions WHERE vendor_id = $1`, f.vendorID).Scan(&n))
	if n != 0 {
		t.Fatalf("%d transactions recorded without any payment", n)
	}
	// The old raw-card endpoint is gone.
	if s := postAuthJSON(t, f.srv, "/me/payment-methods", f.travTok, map[string]any{"cardNumber": "4242424242424242"}, nil); s != http.StatusMethodNotAllowed && s != http.StatusNotFound {
		t.Fatalf("raw card endpoint still answers: %d", s)
	}
}

func TestBillingMissingPublicAPIURLRefusesCheckoutAndPreapprove(t *testing.T) {
	f := newBillingFixture(t, true)
	f.api.PublicAPIURL = ""
	if status, _ := f.checkout(t, domain.DefaultTierSlug, "monthly"); status != http.StatusServiceUnavailable {
		t.Fatalf("checkout without PUBLIC_API_URL: status %d, want 503", status)
	}
	if status := postAuthJSON(t, f.srv, "/me/payment-methods/preapprove", f.travTok, map[string]any{}, nil); status != http.StatusServiceUnavailable {
		t.Fatalf("preapprove without PUBLIC_API_URL: status %d, want 503", status)
	}
	var orders int
	must(t, f.store.Pool.QueryRow(context.Background(),
		`SELECT count(*) FROM payment_orders WHERE vendor_id = $1 OR user_id = $2`, f.vendorID, f.travID).Scan(&orders))
	if orders != 0 {
		t.Fatalf("created %d payment orders when PUBLIC_API_URL was empty", orders)
	}
}

func TestBillingSubscriptionLifecycle(t *testing.T) {
	f := newBillingFixture(t, true)
	ctx := context.Background()

	// A vendor can only pay for its own tier.
	if status, _ := f.checkout(t, "growth", "monthly"); status != http.StatusConflict {
		t.Fatalf("checkout of another tier: status %d, want 409", status)
	}
	f.setTier(t, "growth")
	status, fields := f.checkout(t, "growth", "monthly")
	if status != http.StatusOK {
		t.Fatalf("checkout status %d", status)
	}
	orderID := fields["order_id"]
	if fields["amount"] != "6000.00" || fields["currency"] != "LKR" || fields["recurrence"] != "1 Month" ||
		fields["notify_url"] != "https://api.test/billing/payhere/notify" || fields["first_name"] != "Nimal" {
		t.Fatalf("checkout fields wrong: %v", fields)
	}
	if fields["hash"] != f.ph.CheckoutHash(orderID, 600000, "LKR") {
		t.Fatal("checkout hash doesn't match the PayHere formula")
	}
	if f.subStatus(t) != "" {
		t.Fatal("starting checkout must not start the plan")
	}

	paid := map[string]string{"order_id": orderID, "payment_id": "p1", "payhere_amount": "6000.00",
		"status_code": "2", "subscription_id": "s1", "recurring": "1", "method": "VISA"}

	// A forged callback is refused and changes nothing.
	if s := f.notify(t, paid, false); s != http.StatusForbidden {
		t.Fatalf("unsigned notify: status %d, want 403", s)
	}
	if f.subStatus(t) != "" {
		t.Fatal("forged notify changed the plan")
	}
	// Signed, but for a smaller amount than the order: not applied.
	cheap := map[string]string{}
	for k, v := range paid {
		cheap[k] = v
	}
	cheap["payhere_amount"], cheap["payment_id"] = "60.00", "p-cheap"
	if s := f.notify(t, cheap, true); s != http.StatusOK {
		t.Fatalf("mismatched amount notify: status %d", s)
	}
	if f.subStatus(t) != "" {
		t.Fatal("underpaid notify activated the plan")
	}

	// The real payment activates the mid-range plan for a month.
	before := time.Now()
	if s := f.notify(t, paid, true); s != http.StatusOK {
		t.Fatalf("notify status %d", s)
	}
	sub := f.sub(t)
	if f.tier(t) != "growth" || sub.Status != domain.SubActive || sub.Amount != 6000 || sub.Provider != "payhere" {
		t.Fatalf("after payment: tier %s, sub %+v", f.tier(t), sub)
	}
	firstEnd := *sub.CurrentPeriodEnd
	if want := before.AddDate(0, 1, 0); firstEnd.Before(want.Add(-time.Minute)) || firstEnd.After(want.Add(time.Minute)) {
		t.Fatalf("period end %v, want about %v", firstEnd, want)
	}

	// PayHere retries the same callback: nothing changes twice.
	f.notify(t, paid, true)
	if got := *f.sub(t).CurrentPeriodEnd; !got.Equal(firstEnd) {
		t.Fatalf("duplicate notify moved the period end to %v", got)
	}
	var txCount int
	must(t, f.store.Pool.QueryRow(ctx, `SELECT count(*) FROM payment_transactions WHERE order_id = $1 AND status = 'succeeded'`,
		orderID).Scan(&txCount))
	if txCount != 1 {
		t.Fatalf("%d succeeded transactions for one payment", txCount)
	}

	// Next month's renewal extends from the current period end.
	renewal := map[string]string{"order_id": orderID, "payment_id": "p2", "payhere_amount": "6000.00",
		"status_code": "2", "subscription_id": "s1", "recurring": "1"}
	f.notify(t, renewal, true)
	if got, want := *f.sub(t).CurrentPeriodEnd, firstEnd.AddDate(0, 1, 0); !got.Equal(want) {
		t.Fatalf("renewal period end %v, want %v", got, want)
	}

	// Billing page shows the plan and the two real payments.
	var billing struct {
		CurrentPackage string
		Subscription   *domain.VendorSubscription
		Transactions   []domain.PaymentTransaction
	}
	getAuthJSON(t, f.srv, "/vendor/billing", f.ownerTok, &billing)
	succeeded := 0
	for _, tx := range billing.Transactions {
		if tx.Status == "succeeded" {
			succeeded++
		}
	}
	if billing.CurrentPackage != "growth" || billing.Subscription == nil || succeeded != 2 {
		t.Fatalf("billing page: %+v", billing)
	}

	// Admin revenue counts this paying plan.
	var kpis struct {
		MRR        int
		ActiveSubs int
	}
	if st := getAuthJSON(t, f.srv, "/admin/kpis", f.superTok, &kpis); st != http.StatusOK {
		t.Fatalf("admin kpis status %d", st)
	}
	if kpis.MRR < 6000 || kpis.ActiveSubs < 1 {
		t.Fatalf("admin kpis %+v, want the 6000 plan counted", kpis)
	}

	// A renewal fails: past due, plan kept during the grace period.
	f.notify(t, map[string]string{"order_id": orderID, "payment_id": "p3", "payhere_amount": "6000.00",
		"status_code": "-2", "subscription_id": "s1", "recurring": "1"}, true)
	sub = f.sub(t)
	if sub.Status != domain.SubPastDue || f.tier(t) != "growth" {
		t.Fatalf("after failed renewal: status %s tier %s", sub.Status, f.tier(t))
	}
	// Within the grace period nothing expires...
	if ids := f.api.RunBillingExpiry(ctx, sub.CurrentPeriodEnd.Add(3*24*time.Hour)); contains(ids, f.vendorID) {
		t.Fatal("expired inside the grace period")
	}
	// ...after it, the plan ends. The tier is the admin's, so it stays.
	if ids := f.api.RunBillingExpiry(ctx, sub.CurrentPeriodEnd.Add(8*24*time.Hour)); !contains(ids, f.vendorID) {
		t.Fatal("past-due plan didn't expire after the grace period")
	}
	if f.tier(t) != "growth" || f.sub(t).Status != domain.SubExpired {
		t.Fatalf("after expiry: tier %s status %s", f.tier(t), f.sub(t).Status)
	}
}

func TestBillingPlanSwitchIgnoresOldRenewals(t *testing.T) {
	f := newBillingFixture(t, true)
	f.setTier(t, "growth")
	_, growth := f.checkout(t, "growth", "monthly")
	f.notify(t, map[string]string{"order_id": growth["order_id"], "payment_id": "g1", "payhere_amount": "6000.00",
		"status_code": "2", "subscription_id": "sub-growth", "recurring": "1"}, true)

	// An admin moves the vendor to the upper tier, and the vendor pays for
	// it yearly: a new recurring plan replaces the old one.
	f.setTier(t, "pro")
	if s, _ := f.checkout(t, "growth", "monthly"); s != http.StatusConflict {
		t.Fatalf("checkout of the old tier: status %d, want 409", s)
	}
	status, pro := f.checkout(t, "pro", "yearly")
	if status != http.StatusOK || pro["amount"] != "120000.00" || pro["recurrence"] != "1 Year" {
		t.Fatalf("pro checkout: %d %v", status, pro)
	}
	f.notify(t, map[string]string{"order_id": pro["order_id"], "payment_id": "pr1", "payhere_amount": "120000.00",
		"status_code": "2", "subscription_id": "sub-pro", "recurring": "1"}, true)
	if f.tier(t) != "pro" || f.sub(t).Interval != domain.IntervalYearly {
		t.Fatalf("after upgrade: tier %s interval %s", f.tier(t), f.sub(t).Interval)
	}

	// The old Growth plan renews once more before PayHere stops it: the
	// money is recorded, but the vendor stays on Pro.
	f.notify(t, map[string]string{"order_id": growth["order_id"], "payment_id": "g2", "payhere_amount": "6000.00",
		"status_code": "2", "subscription_id": "sub-growth", "recurring": "1"}, true)
	if f.tier(t) != "pro" || f.sub(t).PackageSlug != "pro" {
		t.Fatalf("old plan's renewal switched the vendor back to %s", f.tier(t))
	}

	// Asking for the same plan again is refused.
	if s, _ := f.checkout(t, "pro", "yearly"); s != http.StatusConflict {
		t.Fatalf("re-buying the current plan: status %d, want 409", s)
	}
	// Cancelling a PayHere plan needs the Business App credentials, so it's
	// refused rather than pretending to cancel while PayHere keeps billing.
	if s := postAuthJSON(t, f.srv, "/vendor/billing/cancel", f.ownerTok, map[string]any{}, nil); s != http.StatusServiceUnavailable {
		t.Fatalf("cancel without PayHere app credentials: status %d, want 503", s)
	}
}

func TestBillingCardPreapprovalStoresOnlyAToken(t *testing.T) {
	f := newBillingFixture(t, true)
	ctx := context.Background()
	var params map[string]any
	if s := postAuthJSON(t, f.srv, "/me/payment-methods/preapprove", f.travTok, map[string]any{}, &params); s != http.StatusOK {
		t.Fatalf("preapprove status %d", s)
	}
	orderID, _ := params["order_id"].(string)
	if params["preapprove"] != true || orderID == "" || params["merchant_id"] != testMerchantID {
		t.Fatalf("preapprove params: %v", params)
	}
	f.notify(t, map[string]string{"order_id": orderID, "payment_id": "c1", "payhere_amount": "0.00", "status_code": "2",
		"method": "MASTER", "card_no": "************4564", "card_expiry": "11/29", "card_holder_name": "LENA",
		"customer_token": "faketesttoken"}, true)

	var cards []map[string]any
	getAuthJSON(t, f.srv, "/me/payment-methods", f.travTok, &cards)
	if len(cards) != 1 {
		t.Fatalf("want 1 saved card, got %v", cards)
	}
	c := cards[0]
	if c["brand"] != "Mastercard" || c["last4"] != "4564" || c["expMonth"] != float64(11) || c["expYear"] != float64(2029) || c["isDefault"] != true {
		t.Fatalf("saved card: %v", c)
	}
	for k, v := range c {
		if s, ok := v.(string); ok && strings.Contains(s, "faketesttoken") {
			t.Fatalf("token leaked in API field %q", k)
		}
	}
	var enc string
	must(t, f.store.Pool.QueryRow(ctx, `SELECT token_enc FROM payment_methods WHERE user_id = $1`, f.travID).Scan(&enc))
	if enc == "" || strings.Contains(enc, "faketesttoken") {
		t.Fatal("token not encrypted at rest")
	}
	if plain, err := auth.DecryptSecret(f.totpKey, enc); err != nil || plain != "faketesttoken" {
		t.Fatalf("token doesn't decrypt back: %q %v", plain, err)
	}

	id, _ := c["id"].(string)
	if s := doReq(t, f.srv, http.MethodDelete, "/me/payment-methods/"+id, f.travTok, nil); s != http.StatusOK {
		t.Fatalf("delete card status %d", s)
	}
	getAuthJSON(t, f.srv, "/me/payment-methods", f.travTok, &cards)
	if len(cards) != 0 {
		t.Fatal("card not deleted")
	}
}

func TestBillingAdminGrantIsACompNotRevenue(t *testing.T) {
	f := newBillingFixture(t, true)
	ctx := context.Background()
	// A comp covers the vendor's own tier only.
	if s := postAuthJSON(t, f.srv, "/admin/subscriptions/"+f.vendorID+"/grant", f.superTok,
		map[string]any{"package": "growth", "days": 30}, nil); s != http.StatusBadRequest {
		t.Fatalf("granting another tier: status %d, want 400", s)
	}
	f.setTier(t, "growth")
	if s := postAuthJSON(t, f.srv, "/admin/subscriptions/"+f.vendorID+"/grant", f.superTok,
		map[string]any{"package": "growth", "days": 30}, nil); s != http.StatusOK {
		t.Fatalf("grant status %d", s)
	}
	sub := f.sub(t)
	if f.tier(t) != "growth" || sub.Provider != "manual" || !sub.CancelAtPeriodEnd {
		t.Fatalf("after grant: tier %s sub %+v", f.tier(t), sub)
	}
	var subs []domain.Subscription
	getAuthJSON(t, f.srv, "/admin/subscriptions", f.superTok, &subs)
	for _, s := range subs {
		if s.ID == f.vendorID && (s.State != "comp" || s.MRR != 0) {
			t.Fatalf("comped vendor in admin list: %+v", s)
		}
	}
	// A comp ends on its date, with no grace period.
	if ids := f.api.RunBillingExpiry(ctx, sub.CurrentPeriodEnd.Add(time.Minute)); !contains(ids, f.vendorID) {
		t.Fatal("comp didn't end on its date")
	}
	if f.tier(t) != "growth" || f.sub(t).Status != domain.SubExpired {
		t.Fatalf("after the comp: tier %s status %s, want the tier kept", f.tier(t), f.sub(t).Status)
	}
}

func contains(ids []string, id string) bool {
	for _, x := range ids {
		if x == id {
			return true
		}
	}
	return false
}

// placeSponsored reads the traveller-facing sponsored flag on the vendor's Place.
func (f *billingFixture) placeSponsored(t *testing.T) bool {
	t.Helper()
	var sponsored bool
	must(t, f.store.Pool.QueryRow(context.Background(),
		`SELECT COALESCE((data->>'isSponsored')::boolean, false) FROM places WHERE vendor_id = $1`, f.vendorID).Scan(&sponsored))
	return sponsored
}

// TestBillingPendingThenSuccessAndChargeback is the local PayHere end-to-end
// flow PayHere's sandbox exercises: a card that settles later sends a pending
// (0) notify and then a success (2) for the SAME payment_id, and a later
// chargeback (-3) arrives for that same payment_id again. Every step must be
// applied, and the place's sponsored placement must follow the plan.
func TestBillingPendingThenSuccessAndChargeback(t *testing.T) {
	f := newBillingFixture(t, true)
	ctx := context.Background()

	// The vendor needs a place to carry the sponsored flag.
	status := doReq(t, f.srv, http.MethodPut, "/vendor/business", f.ownerTok, map[string]any{"name": "Billing Cafe"})
	if status != http.StatusOK {
		t.Fatalf("PUT /vendor/business: %d", status)
	}
	if f.placeSponsored(t) {
		t.Fatal("small cafe tier place must not be sponsored")
	}

	f.setTier(t, "growth")
	st, fields := f.checkout(t, "growth", "monthly")
	if st != http.StatusOK {
		t.Fatalf("checkout status %d", st)
	}
	orderID := fields["order_id"]
	base := map[string]string{"order_id": orderID, "payment_id": "pp-1", "payhere_amount": "6000.00",
		"subscription_id": "ss-1", "recurring": "1", "method": "VISA"}
	with := func(code string) map[string]string {
		m := map[string]string{"status_code": code}
		for k, v := range base {
			m[k] = v
		}
		return m
	}

	// A currency other than the order's is not applied.
	usd := with("2")
	usd["payment_id"] = "pp-usd"
	if s := f.notifyCurrency(t, usd, "USD"); s != http.StatusOK {
		t.Fatalf("usd notify status %d", s)
	}
	if f.subStatus(t) != "" {
		t.Fatal("a notify in the wrong currency activated the plan")
	}

	// Pending first: nothing activates yet.
	if s := f.notify(t, with("0"), true); s != http.StatusOK {
		t.Fatalf("pending notify status %d", s)
	}
	if f.subStatus(t) != "" {
		t.Fatal("a pending payment activated the plan")
	}

	// Success for the same payment_id must still apply.
	if s := f.notify(t, with("2"), true); s != http.StatusOK {
		t.Fatalf("success notify status %d", s)
	}
	if f.tier(t) != "growth" || f.sub(t).Status != domain.SubActive {
		t.Fatalf("after pending->success: tier %s status %s", f.tier(t), f.sub(t).Status)
	}
	if !f.placeSponsored(t) {
		t.Fatal("mid-range tier place should be sponsored")
	}
	// A retry of the success is still a duplicate.
	f.notify(t, with("2"), true)
	var n int
	must(t, f.store.Pool.QueryRow(ctx, `SELECT count(*) FROM payment_transactions WHERE provider_payment_id = 'pp-1'`).Scan(&n))
	if n != 2 {
		t.Fatalf("want 2 transactions for pp-1 (pending, succeeded), got %d", n)
	}

	// Chargeback for the same payment_id ends the plan now. The tier is
	// the admin's, so it (and what it includes) stays.
	if s := f.notify(t, with("-3"), true); s != http.StatusOK {
		t.Fatalf("chargeback notify status %d", s)
	}
	if f.tier(t) != "growth" || f.sub(t).Status != domain.SubExpired {
		t.Fatalf("after chargeback: tier %s status %s", f.tier(t), f.sub(t).Status)
	}
}

// notifyCurrency is notify with an explicit payhere_currency.
func (f *billingFixture) notifyCurrency(t *testing.T, fields map[string]string, currency string) int {
	t.Helper()
	form := url.Values{"merchant_id": {testMerchantID}, "payhere_currency": {currency}}
	for k, v := range fields {
		form.Set(k, v)
	}
	form.Set("md5sig", f.ph.SignForTest(form))
	res, err := http.Post(f.srv.URL+"/billing/payhere/notify", "application/x-www-form-urlencoded", strings.NewReader(form.Encode()))
	if err != nil {
		t.Fatal(err)
	}
	io.Copy(io.Discard, res.Body)
	res.Body.Close()
	return res.StatusCode
}
