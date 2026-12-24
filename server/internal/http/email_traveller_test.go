package httpapi_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"html"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/spotto/server/internal/auth"
	"github.com/spotto/server/internal/config"
	"github.com/spotto/server/internal/domain"
	"github.com/spotto/server/internal/store/postgres"
)

// mailbox reads what the email log holds for some addresses, and clears it
// (and the River jobs) when the test ends.
type mailbox struct {
	t     *testing.T
	store *postgres.Store
	addrs []string
}

func newMailbox(t *testing.T, store *postgres.Store, addrs ...string) *mailbox {
	m := &mailbox{t: t, store: store, addrs: addrs}
	m.clear()
	t.Cleanup(m.clear)
	return m
}

func (m *mailbox) clear() {
	ctx := context.Background()
	m.store.Pool.Exec(ctx, `DELETE FROM river_job WHERE kind = 'email.message' AND args->>'message_id' IN
		(SELECT id FROM email_messages WHERE to_address = ANY($1))`, m.addrs)
	m.store.Pool.Exec(ctx, `DELETE FROM email_messages WHERE to_address = ANY($1)`, m.addrs)
}

// bodies returns the bodies of the emails with this key, oldest first, as
// text with HTML entities decoded; idem filters on the idempotency key
// when not empty.
func (m *mailbox) bodies(key, idem string) []string {
	m.t.Helper()
	rows, err := m.store.Pool.Query(context.Background(), `SELECT html FROM email_messages
		WHERE to_address = ANY($1) AND email_key = $2 AND ($3 = '' OR idempotency_key = $3) ORDER BY created_at`, m.addrs, key, idem)
	must(m.t, err)
	defer rows.Close()
	var out []string
	for rows.Next() {
		var h string
		must(m.t, rows.Scan(&h))
		out = append(out, html.UnescapeString(h))
	}
	return out
}

func sha256HexForTest(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}

var verifyLinkRe = regexp.MustCompile(`/verify-email\?token=([0-9a-f]+)`)

// TestEmailVerification covers T1: the link after sign-up and after an
// email change, the browser page, resends, and links that no longer fit.
func TestEmailVerification(t *testing.T) {
	f := newBookingFixture(t, "gyms", func(c *config.Config) { c.PublicAPIURL = "https://api.example.test" })
	email := "ev_" + f.suffix + "@fixture.test"
	moved := "ev2_" + f.suffix + "@fixture.test"
	box := newMailbox(t, f.store, email, moved)
	t.Cleanup(func() {
		f.store.Pool.Exec(context.Background(), `DELETE FROM users WHERE email = ANY($1)`, []string{email, moved})
	})

	code, reg := doJSON(t, http.MethodPost, f.url("/auth/register"), "", map[string]any{
		"name": "Verify Tester", "email": email, "password": "Original-Pass-123"})
	if code != http.StatusCreated && code != http.StatusOK {
		t.Fatalf("register: %d %v", code, reg)
	}
	if u, _ := reg["user"].(map[string]any); u == nil || u["emailVerified"] != false {
		t.Fatalf("a new password account starts unconfirmed: %v", reg["user"])
	}
	token := loginAs(t, f.srv, email, "Original-Pass-123")
	link := func(i int) string {
		t.Helper()
		got := box.bodies("auth.verify_email", "")
		if len(got) <= i {
			t.Fatalf("want verify email #%d, have %d", i+1, len(got))
		}
		m := verifyLinkRe.FindStringSubmatch(got[i])
		if m == nil || !strings.Contains(got[i], "https://api.example.test/verify-email?token=") {
			t.Fatalf("verify email should carry the API link: %s", got[i])
		}
		return m[1]
	}
	verified := func() bool {
		t.Helper()
		_, me := doJSON(t, http.MethodGet, f.url("/me"), token, nil)
		return me["emailVerified"] == true
	}
	first := link(0)

	// Asking again straight away is refused.
	if code, _ := doJSON(t, http.MethodPost, f.url("/me/email/verification"), token, nil); code != http.StatusTooManyRequests {
		t.Fatalf("resend within a minute: want 429, got %d", code)
	}

	// Opening the link only shows a button; it doesn't confirm anything.
	res, err := http.Get(f.url("/verify-email?token=" + first))
	must(t, err)
	page, _ := io.ReadAll(res.Body)
	res.Body.Close()
	if res.StatusCode != http.StatusOK || !strings.Contains(string(page), `action="/verify-email"`) || verified() {
		t.Fatalf("GET should show the confirm button and change nothing: %d", res.StatusCode)
	}

	// The app's JSON call confirms it, once.
	if code, out := doJSON(t, http.MethodPost, f.url("/auth/verify-email"), "", map[string]string{"token": first}); code != http.StatusOK || out["verified"] != true {
		t.Fatalf("verify: %d %v", code, out)
	}
	if !verified() {
		t.Fatal("the account should be confirmed")
	}
	if code, _ := doJSON(t, http.MethodPost, f.url("/auth/verify-email"), "", map[string]string{"token": first}); code != http.StatusBadRequest {
		t.Fatalf("a used link: want 400, got %d", code)
	}
	if code, out := doJSON(t, http.MethodPost, f.url("/me/email/verification"), token, nil); code != http.StatusOK || out["verified"] != true {
		t.Fatalf("resend when confirmed: %d %v", code, out)
	}

	// A new email starts unconfirmed and gets its own link.
	code, out := doJSON(t, http.MethodPut, f.url("/me/email"), token, map[string]string{"email": moved, "currentPassword": "Original-Pass-123"})
	if code != http.StatusOK {
		t.Fatalf("change email: %d %v", code, out)
	}
	token = out["token"].(string)
	if verified() {
		t.Fatal("a changed email must start unconfirmed")
	}
	second := link(1)
	var sentTo string
	must(t, f.store.Pool.QueryRow(f.ctx, `SELECT to_address FROM email_messages WHERE email_key='auth.verify_email' ORDER BY created_at DESC LIMIT 1`).Scan(&sentTo))
	if sentTo != moved {
		t.Fatalf("the new link goes to the new address, went to %s", sentTo)
	}

	// A link for an address the account has since left doesn't confirm it.
	var userID string
	must(t, f.store.Pool.QueryRow(f.ctx, `SELECT id FROM users WHERE email=$1`, moved).Scan(&userID))
	must(t, f.store.CreateEmailVerificationToken(f.ctx, "evt_old_"+f.suffix, userID, email, sha256HexForTest("stale"+f.suffix), time.Now().Add(time.Hour)))
	if code, out := doJSON(t, http.MethodPost, f.url("/auth/verify-email"), "", map[string]string{"token": "stale" + f.suffix}); code != http.StatusBadRequest || !strings.Contains(out["error"].(string), "no longer uses") {
		t.Fatalf("stale link: %d %v", code, out)
	}
	if verified() {
		t.Fatal("a stale link must not confirm the new address")
	}

	// That stale link replaced the second one; ask for a fresh link and
	// confirm it through the browser page.
	f.store.Pool.Exec(f.ctx, `UPDATE email_verification_tokens SET created_at = now() - interval '2 minutes' WHERE user_id=$1`, userID)
	if code, _ := doJSON(t, http.MethodPost, f.url("/me/email/verification"), token, nil); code != http.StatusOK {
		t.Fatalf("resend: %d", code)
	}
	third := link(2)
	if third == second {
		t.Fatal("a resend should mint a new link")
	}
	res, err = http.PostForm(f.url("/verify-email"), url.Values{"token": {third}})
	must(t, err)
	page, _ = io.ReadAll(res.Body)
	res.Body.Close()
	if res.StatusCode != http.StatusOK || !strings.Contains(string(page), "Email confirmed") || !verified() {
		t.Fatalf("browser confirm: %d %s", res.StatusCode, page)
	}
}

// TestProviderSignInConfirmsEmail: an account whose address Google or Apple
// vouches for counts as confirmed (store side; the token checks are the
// providers' own tests).
func TestProviderSignInConfirmsEmail(t *testing.T) {
	f := newBookingFixture(t, "gyms", nil)
	id := "usr_evp_" + f.suffix
	email := "evp_" + f.suffix + "@fixture.test"
	must(t, f.store.CreateUser(f.ctx, domain.User{ID: id, Email: email, Role: domain.RoleTraveller, CreatedAt: time.Now(), EmailVerified: true}))
	t.Cleanup(func() { f.store.Pool.Exec(context.Background(), `DELETE FROM users WHERE id=$1`, id) })
	u, err := f.store.UserByID(f.ctx, id)
	must(t, err)
	if !u.EmailVerified {
		t.Fatal("CreateUser with EmailVerified should store it")
	}
	must(t, f.store.UpdateUserEmail(f.ctx, id, strings.ToUpper(email)))
	if u, _ = f.store.UserByID(f.ctx, id); !u.EmailVerified {
		t.Fatal("a change of case only keeps the confirmation")
	}
	must(t, f.store.UpdateUserEmail(f.ctx, id, "x"+email))
	if u, _ = f.store.UserByID(f.ctx, id); u.EmailVerified {
		t.Fatal("a new address clears the confirmation")
	}
	must(t, f.store.MarkEmailVerified(f.ctx, id, email)) // not its address any more
	if u, _ = f.store.UserByID(f.ctx, id); u.EmailVerified {
		t.Fatal("vouching for an old address changes nothing")
	}
	must(t, f.store.MarkEmailVerified(f.ctx, id, "x"+email))
	if u, _ = f.store.UserByID(f.ctx, id); !u.EmailVerified {
		t.Fatal("vouching for the current address confirms it")
	}
}

// TestTravellerCancelAndRefundEmails covers T5 and T7: every cancellation
// tells the traveller who cancelled and what happens to the money, and a
// refund that couldn't be paid at once gets its own email when it is.
func TestTravellerCancelAndRefundEmails(t *testing.T) {
	f, superTk, _ := financeFixture(t)
	gw := fakeGateway(t, f)
	ta := "ta_" + f.suffix + "@fixture.test"
	box := newMailbox(t, f.store, ta)
	paidSvc := f.service(domain.BookableService{Type: domain.BookingTypeSession, DurationMins: 60, Capacity: 10,
		PartySizeMin: 1, PartySizeMax: 4, PricingMode: domain.PricingPerPerson, PriceMinor: 200000, Currency: "LKR",
		FreeCancelHours: 24, LateCancelRefundPct: 50})
	pay := func(start string) paidBooking {
		t.Helper()
		b, code := f.bookPaid(t, f.travATk, paidSvc.ID, start, 1)
		if code != http.StatusCreated {
			t.Fatalf("book: %d", code)
		}
		f.notify(t, gw, b.paymentID, "succeeded", "ev_"+b.id, b.amount, true)
		return b
	}
	cancelEmail := func(id string) string {
		t.Helper()
		got := box.bodies("booking.cancelled", "booking.cancelled:"+id)
		if len(got) != 1 {
			t.Fatalf("want one cancellation email for %s, got %d", id, len(got))
		}
		return got[0]
	}
	hasAll := func(body string, parts ...string) bool {
		for _, p := range parts {
			if !strings.Contains(body, p) {
				return false
			}
		}
		return true
	}

	// The traveller cancels early: told it was them, and that the full
	// refund has gone back. No separate refund email for the same money.
	early := pay(slot(5))
	doJSON(t, http.MethodPost, f.url("/bookings/"+early.id+"/cancel"), f.travATk, nil)
	if body := cancelEmail(early.id); !hasAll(body, "You cancelled", "We've refunded") || strings.Contains(body, "part of what you paid") {
		t.Fatalf("self-cancel email: %s", body)
	}
	if n := len(box.bodies("refund.processed", "")); n != 0 {
		t.Fatalf("a refund already in the cancellation email gets no second email, got %d", n)
	}

	// Late: half back, and the email says so.
	late := pay(time.Now().Add(5 * time.Hour).Truncate(time.Hour).Format(time.RFC3339))
	doJSON(t, http.MethodPost, f.url("/bookings/"+late.id+"/cancel"), f.travATk, nil)
	if body := cancelEmail(late.id); !hasAll(body, "You cancelled", "part of what you paid") {
		t.Fatalf("late self-cancel email: %s", body)
	}

	// The vendor cancels and the gateway can't refund: the traveller hears
	// it's coming, then gets the refund email once finance pays it by hand.
	gw.RefundsUnsupported = true
	manual := pay(slot(6))
	doJSON(t, http.MethodPost, f.url("/vendor/bookings/"+manual.id+"/cancel"), f.vendorTk, nil)
	gw.RefundsUnsupported = false
	if body := cancelEmail(manual.id); !hasAll(body, "had to cancel your booking", "We're refunding", "email you again") {
		t.Fatalf("vendor cancel email: %s", body)
	}
	var refundID string
	must(t, f.store.Pool.QueryRow(f.ctx, `SELECT id FROM refunds WHERE booking_id=$1`, manual.id).Scan(&refundID))
	if code, out := doJSON(t, http.MethodPost, f.url("/admin/refunds/"+refundID+"/mark-done"), superTk, map[string]string{"reference": "BANK-1"}); code != http.StatusOK {
		t.Fatalf("mark done: %d %v", code, out)
	}
	if got := box.bodies("refund.processed", "refund.processed:"+refundID); len(got) != 1 || !hasAll(got[0], manual.code, "on its way") {
		t.Fatalf("refund email after mark-done: %v", got)
	}

	// Spotto cancels a free booking: says so, with no money line.
	freeSvc := f.service(domain.BookableService{Type: domain.BookingTypeSession, DurationMins: 60, Capacity: 10,
		PartySizeMin: 1, PartySizeMax: 4, PricingMode: domain.PricingFree})
	code, free := doJSON(t, http.MethodPost, f.url("/bookings"), f.travATk, map[string]any{
		"placeId": f.placeID, "serviceId": freeSvc.ID, "startAt": slot(3), "partySize": 1})
	if code != http.StatusCreated {
		t.Fatalf("free booking: %d %v", code, free)
	}
	freeID := free["id"].(string)
	if code, out := doJSON(t, http.MethodPost, f.url("/admin/bookings/"+freeID+"/cancel"), superTk, map[string]string{"reason": "venue closed"}); code != http.StatusOK {
		t.Fatalf("admin cancel: %d %v", code, out)
	}
	if body := cancelEmail(freeID); !hasAll(body, "Spotto had to cancel") || strings.Contains(body, "refund") {
		t.Fatalf("admin cancel of a free booking: %s", body)
	}
}

// TestPurchaseReceiptEmail covers T8: one receipt per paid-content purchase.
func TestPurchaseReceiptEmail(t *testing.T) {
	f := newAdsFixture(t)
	id := "cnt_rcpt_" + f.suffix
	f.publishContent(id, domain.ContentAudio, "Galle Fort walk", "Text.", 600, 150000)
	buyerID, tok := f.traveller("rcpt")
	box := newMailbox(t, f.store, buyerID+"@example.com")
	_, info := call(t, f.srv, http.MethodPost, "/content/"+id+"/purchase", tok, nil)
	purchaseID := info["purchaseId"].(string)
	f.payFake(purchaseID, 150000)
	f.payFake(purchaseID, 150000) // the gateway repeats itself
	got := box.bodies("purchase.receipt", "")
	if len(got) != 1 || !strings.Contains(got[0], "Galle Fort walk") || !strings.Contains(got[0], purchaseID) {
		t.Fatalf("want one receipt naming the item and receipt number, got %d", len(got))
	}
}

// TestAccountDeletedEmail covers T9.
func TestAccountDeletedEmail(t *testing.T) {
	f := newBookingFixture(t, "gyms", nil)
	id := "usr_del_" + f.suffix
	email := "del_" + f.suffix + "@fixture.test"
	box := newMailbox(t, f.store, email)
	pw, _ := auth.HashPassword("testpass123")
	must(t, f.store.CreateUser(f.ctx, domain.User{ID: id, Email: email, PasswordHash: pw, Role: domain.RoleTraveller, CreatedAt: time.Now()}))
	t.Cleanup(func() { f.store.Pool.Exec(context.Background(), `DELETE FROM users WHERE id=$1`, id) })
	token := loginAs(t, f.srv, email, "testpass123")
	req, _ := http.NewRequest(http.MethodDelete, f.url("/me"), bytes.NewReader(nil))
	req.Header.Set("Authorization", "Bearer "+token)
	res, err := http.DefaultClient.Do(req)
	must(t, err)
	var out map[string]any
	json.NewDecoder(res.Body).Decode(&out)
	res.Body.Close()
	if res.StatusCode != http.StatusOK || out["deleted"] != true {
		t.Fatalf("delete: %d %v", res.StatusCode, out)
	}
	if got := box.bodies("auth.account_deleted", ""); len(got) != 1 {
		t.Fatalf("want one account-deleted email, got %d", len(got))
	}
}
