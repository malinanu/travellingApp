package httpapi_test

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/spotto/server/internal/domain"
)

var newsletterLinkRe = regexp.MustCompile(`/newsletter/confirm\?token=([0-9a-f]+)`)

// E12: welcome, new sign-in, review emails, review request, claims and
// ops digests, content report, access change, payout account, and the
// website's auto-reply and newsletter double opt-in.
func TestLifecycleEmails(t *testing.T) {
	f, superTk, _ := financeFixture(t)
	sfx := f.suffix
	newUser := "new_" + sfx + "@fixture.test"
	travA, travB := "ta_"+sfx+"@fixture.test", "tb_"+sfx+"@fixture.test"
	owner := "v_" + sfx + "@fixture.test"
	admin := "admin_" + sfx + "@fixture.test"
	contact := "ask_" + sfx + "@fixture.test"
	reader := "read_" + sfx + "@fixture.test"
	var superEmail string
	must(t, f.store.Pool.QueryRow(f.ctx, `SELECT email FROM users WHERE id = $1`, "usr_super_"+sfx).Scan(&superEmail))
	box := newMailbox(t, f.store, newUser, travA, travB, owner, admin, contact, reader, superEmail)
	claimID := "clm_" + sfx
	cleanup := func() {
		f.store.Pool.Exec(f.ctx, `DELETE FROM users WHERE email = $1`, newUser)
		f.store.Pool.Exec(f.ctx, `DELETE FROM reviews WHERE place_id = $1`, f.placeID)
		f.store.Pool.Exec(f.ctx, `DELETE FROM claims WHERE id = $1`, claimID)
		f.store.Pool.Exec(f.ctx, `DELETE FROM public_leads WHERE email = ANY($1)`, []string{contact, reader})
		f.store.Pool.Exec(f.ctx, `DELETE FROM content_reports WHERE target_id = $1`, f.placeID)
		f.store.Pool.Exec(f.ctx, `DELETE FROM email_digest_runs`)
	}
	cleanup()
	t.Cleanup(cleanup)
	count := func(key string) int { t.Helper(); return len(box.bodies(key, "")) }

	// T11: a new traveller is welcomed once.
	if code, out := doJSON(t, http.MethodPost, f.url("/auth/register"), "", map[string]any{
		"name": "Nimal Perera", "email": newUser, "password": "Welcome-Pass-123"}); code != http.StatusCreated {
		t.Fatalf("register: %d %v", code, out)
	}
	if got := box.bodies("auth.welcome", ""); len(got) != 1 || !strings.Contains(got[0], "Nimal") {
		t.Fatalf("welcome email: %v", got)
	}
	if count("auth.new_sign_in") != 0 {
		t.Fatal("the first sign-in of an account is no alert")
	}

	// T13: a sign-in from another device alerts; the same device again doesn't.
	login := func(email, ua string) {
		t.Helper()
		b, _ := json.Marshal(map[string]string{"email": email, "password": "testpass123"})
		req, _ := http.NewRequest(http.MethodPost, f.url("/auth/login"), bytes.NewReader(b))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("User-Agent", ua)
		res, err := http.DefaultClient.Do(req)
		must(t, err)
		res.Body.Close()
		if res.StatusCode != http.StatusOK {
			t.Fatalf("login %s: %d", email, res.StatusCode)
		}
	}
	firefox := "Mozilla/5.0 (Macintosh; Intel Mac OS X 10.15; rv:121.0) Gecko/20100101 Firefox/121.0"
	login(travA, firefox)
	login(travA, strings.Replace(firefox, "121.0", "122.0", -1)) // a browser update
	if got := box.bodies("auth.new_sign_in", ""); len(got) != 1 || !strings.Contains(got[0], "Firefox on macOS") {
		t.Fatalf("new sign-in alert: %d", len(got))
	}
	// A7: an admin's new device is the admin security alert.
	login(admin, firefox)
	if count("admin.security_alert") != 1 || count("auth.new_sign_in") != 1 {
		t.Fatal("an admin's new device should send the admin security alert")
	}

	// V18: the owner hears about a review once, not about its edit.
	review := func(text string) {
		t.Helper()
		if code, out := doJSON(t, http.MethodPost, f.url("/places/"+f.placeID+"/reviews"), f.travATk, map[string]any{
			"rating": 4, "text": text}); code != http.StatusCreated {
			t.Fatalf("review: %d %v", code, out)
		}
	}
	review("Lovely <b>coffee</b>")
	review("Lovely coffee, edited")
	if got := box.bodies("vendor.new_review", ""); len(got) != 1 || !strings.Contains(got[0], "Lovely <b>coffee</b>") {
		t.Fatalf("new review email: %v", got)
	}

	// T12: a finished booking gets one review request after the delay.
	svc := f.service(domain.BookableService{Type: domain.BookingTypeSession, DurationMins: 60, Capacity: 10,
		PartySizeMin: 1, PartySizeMax: 4, PricingMode: domain.PricingFree})
	code, bk := doJSON(t, http.MethodPost, f.url("/bookings"), f.travBTk, map[string]any{
		"placeId": f.placeID, "serviceId": svc.ID, "startAt": slot(2), "partySize": 1})
	if code != http.StatusCreated {
		t.Fatalf("book: %d %v", code, bk)
	}
	_, err := f.store.Pool.Exec(f.ctx, `UPDATE bookings SET status = 'completed',
		start_at = now() - interval '6 hours', end_at = now() - interval '5 hours' WHERE id = $1`, bk["id"])
	must(t, err)

	// V19: one claim yesterday (Colombo) for the digest.
	lk := time.FixedZone("Asia/Colombo", 5*3600+1800)
	n := time.Now().In(lk)
	today := time.Date(n.Year(), n.Month(), n.Day(), 0, 0, 0, 0, lk)
	_, err = f.store.Pool.Exec(f.ctx, `INSERT INTO claims (id, code, place_id, offer_label, vendor_id, traveller_id, claimed_at)
		VALUES ($1, $1, $2, 'Free flat white', $3, $4, $5)`, claimID, f.placeID, f.vendor.ID, f.travAID, today.Add(-12*time.Hour))
	must(t, err)

	runAt := time.Now()
	if runAt.Before(today.Add(10 * time.Hour)) {
		runAt = today.Add(10 * time.Hour) // after both digests' send hour
	}
	must(t, f.api.RunLifecycleEmails(f.ctx, runAt))
	must(t, f.api.RunLifecycleEmails(f.ctx, runAt)) // a second pass sends nothing new
	if got := box.bodies("booking.review_request", ""); len(got) != 1 {
		t.Fatalf("review requests: %d", len(got))
	}
	if got := box.bodies("vendor.claims_digest", ""); len(got) != 1 || !strings.Contains(got[0], "Free flat white") {
		t.Fatalf("claims digest: %v", got)
	}
	if count("ops.daily_digest") != 1 {
		t.Fatalf("ops digest: %d", count("ops.daily_digest"))
	}

	// A8: a report reaches the ops inbox (here the super-admin).
	if code, out := doJSON(t, http.MethodPost, f.url("/reports"), f.travATk, map[string]any{
		"targetType": "place", "targetId": f.placeID, "reason": "closed", "details": "Shut for good"}); code != http.StatusCreated {
		t.Fatalf("report: %d %v", code, out)
	}
	if got := box.bodies("ops.content_report", ""); len(got) != 1 || !strings.Contains(got[0], "Permanently closed") {
		t.Fatalf("report email: %v", got)
	}

	// A7: an admin whose permissions someone else changed is told.
	if code, out := doJSON(t, http.MethodPut, f.url("/admin/access-control/users/usr_admin_"+sfx), superTk, map[string]any{
		"permissions": []string{"vendors.view"}, "reason": "New role"}); code != http.StatusOK {
		t.Fatalf("permissions: %d %v", code, out)
	}
	if count("admin.security_alert") != 2 {
		t.Fatalf("access change alert: %d", count("admin.security_alert"))
	}

	// V21: verified bank details, once however often the button is pressed.
	if code, out := doJSON(t, http.MethodPut, f.url("/vendor/payout-account"), f.vendorTk, map[string]any{
		"accountHolder": "Fixture Pvt Ltd", "bankName": "Commercial Bank", "branch": "Kollupitiya", "accountNumber": "8001-2345-6789"}); code != http.StatusOK {
		t.Fatalf("save account: %d %v", code, out)
	}
	doJSON(t, http.MethodPost, f.url("/admin/vendors/"+f.vendor.ID+"/payout-account/verify"), superTk, nil)
	doJSON(t, http.MethodPost, f.url("/admin/vendors/"+f.vendor.ID+"/payout-account/verify"), superTk, nil)
	if got := box.bodies("vendor.payout_account", ""); len(got) != 1 || !strings.Contains(got[0], "6789") {
		t.Fatalf("payout account email: %v", got)
	}

	// W1: the contact form's auto-reply, at most one a day.
	for i := 0; i < 2; i++ {
		if code, out := doJSON(t, http.MethodPost, f.url("/public/contact"), "", map[string]any{
			"name": "Kasun", "email": contact, "message": "Do you list surf schools?"}); code != http.StatusCreated {
			t.Fatalf("contact: %d %v", code, out)
		}
	}
	if got := box.bodies("web.contact_autoreply", ""); len(got) != 1 || strings.Contains(got[0], "surf schools") {
		t.Fatalf("auto-reply should be one, without the message: %d", len(got))
	}

	// W2: newsletter double opt-in.
	if code, out := doJSON(t, http.MethodPost, f.url("/public/newsletter"), "", map[string]any{"email": reader, "source": "blog"}); code != http.StatusCreated {
		t.Fatalf("newsletter: %d %v", code, out)
	}
	got := box.bodies("web.newsletter_confirm", "")
	if len(got) != 1 {
		t.Fatalf("newsletter confirm emails: %d", len(got))
	}
	m := newsletterLinkRe.FindStringSubmatch(got[0])
	if m == nil {
		t.Fatalf("confirm email has no link: %s", got[0])
	}
	res, err := http.Get(f.url("/newsletter/confirm?token=" + m[1]))
	must(t, err)
	body, _ := io.ReadAll(res.Body)
	res.Body.Close()
	var confirmed *time.Time
	must(t, f.store.Pool.QueryRow(f.ctx, `SELECT confirmed_at FROM public_leads WHERE email = $1`, reader).Scan(&confirmed))
	if res.StatusCode != http.StatusOK || !strings.Contains(string(body), "Confirm sign-up") || confirmed != nil {
		t.Fatalf("GET should only show the button: %d %v", res.StatusCode, confirmed)
	}
	res, err = http.PostForm(f.url("/newsletter/confirm"), url.Values{"token": {m[1]}})
	must(t, err)
	body, _ = io.ReadAll(res.Body)
	res.Body.Close()
	must(t, f.store.Pool.QueryRow(f.ctx, `SELECT confirmed_at FROM public_leads WHERE email = $1`, reader).Scan(&confirmed))
	if res.StatusCode != http.StatusOK || !strings.Contains(string(body), "on the list") || confirmed == nil {
		t.Fatalf("POST should confirm: %d %s", res.StatusCode, body)
	}
	res, err = http.PostForm(f.url("/newsletter/confirm"), url.Values{"token": {"deadbeef"}})
	must(t, err)
	res.Body.Close()
	if res.StatusCode != http.StatusNotFound {
		t.Fatalf("unknown token: %d", res.StatusCode)
	}
	// Signing up again once confirmed sends nothing and stores nothing.
	doJSON(t, http.MethodPost, f.url("/public/newsletter"), "", map[string]any{"email": strings.ToUpper(reader)})
	var leads int
	must(t, f.store.Pool.QueryRow(f.ctx, `SELECT count(*) FROM public_leads WHERE lower(email) = $1`, reader).Scan(&leads))
	if leads != 1 || count("web.newsletter_confirm") != 1 {
		t.Fatalf("a confirmed reader signing up again: %d leads", leads)
	}
}
