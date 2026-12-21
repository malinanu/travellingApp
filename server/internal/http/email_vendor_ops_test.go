package httpapi_test

import (
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/spotto/server/internal/domain"
)

// The vendor lifecycle and ops emails: status changes with the admin's
// note, bookings, an offer takedown, a payout and the contact form.
func TestVendorAndOpsEmails(t *testing.T) {
	f, superTk, _ := financeFixture(t)
	owner := "v_" + f.suffix + "@fixture.test"
	marker := "emlops" + f.suffix
	offerID := "off_" + marker
	payoutID := "po_" + marker
	cleanup := func() {
		const mine = `(to_address = $1 OR idempotency_key LIKE '%' || $2 || '%' OR html LIKE '%' || $3 || '%')`
		f.store.Pool.Exec(f.ctx, `DELETE FROM river_job WHERE kind = 'email.message' AND args->>'message_id' IN
			(SELECT id FROM email_messages WHERE `+mine+`)`, owner, f.vendor.ID, marker)
		f.store.Pool.Exec(f.ctx, `DELETE FROM email_messages WHERE `+mine, owner, f.vendor.ID, marker)
		f.store.Pool.Exec(f.ctx, `DELETE FROM offers WHERE id = $1`, offerID)
		f.store.Pool.Exec(f.ctx, `DELETE FROM payouts WHERE id = $1`, payoutID)
		f.store.Pool.Exec(f.ctx, `DELETE FROM public_leads WHERE message LIKE '%' || $1 || '%'`, marker)
	}
	cleanup()
	t.Cleanup(cleanup)

	// sent returns the bodies of the emails with this key to the owner.
	sent := func(key string) []string {
		t.Helper()
		rows, err := f.store.Pool.Query(f.ctx, `SELECT html FROM email_messages WHERE to_address = $1 AND email_key = $2 ORDER BY created_at`, owner, key)
		must(t, err)
		defer rows.Close()
		var out []string
		for rows.Next() {
			var h string
			must(t, rows.Scan(&h))
			out = append(out, h)
		}
		return out
	}
	post := func(path string, body any) {
		t.Helper()
		if code, out := doJSON(t, http.MethodPost, f.url(path), superTk, body); code != http.StatusOK {
			t.Fatalf("POST %s: %d %v", path, code, out)
		}
	}

	// Status changes, each with its own email, and the note escaped.
	must(t, f.store.SetVendorStatus(f.ctx, f.vendor.ID, domain.VendorPending))
	post("/admin/vendors/"+f.vendor.ID+"/request-edits", map[string]any{"reason": "Add a photo of the <b>front</b> & hours"})
	if got := sent("vendor.changes_requested"); len(got) != 1 || !strings.Contains(got[0], "Add a photo of the &lt;b&gt;front&lt;/b&gt; &amp; hours") {
		t.Fatalf("changes-requested email should carry the escaped note: %v", got)
	}
	post("/admin/vendors/"+f.vendor.ID+"/approve", nil)
	post("/admin/vendors/"+f.vendor.ID+"/approve", nil) // a double click
	if got := sent("vendor.approved"); len(got) != 1 {
		t.Fatalf("approving twice should send one approval email, got %d", len(got))
	}
	post("/admin/vendors/"+f.vendor.ID+"/suspend", map[string]any{"reason": "Reported closed"})
	if got := sent("vendor.suspended"); len(got) != 1 || !strings.Contains(got[0], "Reported closed") {
		t.Fatalf("suspension email: %v", got)
	}
	post("/admin/vendors/"+f.vendor.ID+"/reinstate", nil)
	if len(sent("vendor.reinstated")) != 1 || len(sent("vendor.approved")) != 1 {
		t.Fatal("reinstating should send the reinstated email, not another approval")
	}
	must(t, f.store.SetVendorStatus(f.ctx, f.vendor.ID, domain.VendorPending))
	post("/admin/vendors/"+f.vendor.ID+"/reject", map[string]any{"reason": "Not a real business"})
	if got := sent("vendor.rejected"); len(got) != 1 || !strings.Contains(got[0], "Not a real business") {
		t.Fatalf("rejection email: %v", got)
	}
	// The emergency takedown suspends, and says why.
	must(t, f.store.SetVendorStatus(f.ctx, f.vendor.ID, domain.VendorApproved))
	post("/admin/vendors/"+f.vendor.ID+"/takedown", map[string]any{"reason": "Unsafe listing"})
	if got := sent("vendor.suspended"); len(got) != 2 || !strings.Contains(got[1], "Unsafe listing") {
		t.Fatalf("takedown should send a suspension email with the reason: %d", len(got))
	}
	must(t, f.store.SetVendorStatus(f.ctx, f.vendor.ID, domain.VendorApproved))

	// Offer takedown: one email, and none for an offer that had already ended.
	must(t, f.store.UpsertOffer(f.ctx, domain.Offer{ID: offerID, VendorID: f.vendor.ID, Title: "Free flat white", Status: domain.OfferLive}))
	post("/admin/offers/"+offerID+"/takedown", map[string]any{"reason": "Misleading price"})
	post("/admin/offers/"+offerID+"/takedown", map[string]any{"reason": "again"})
	if got := sent("vendor.offer_taken_down"); len(got) != 1 || !strings.Contains(got[0], "Misleading price") || !strings.Contains(got[0], "Free flat white") {
		t.Fatalf("offer takedown email: %d", len(got))
	}

	// A free booking: the vendor hears about it, and about the traveller cancelling.
	svc := f.service(domain.BookableService{Type: domain.BookingTypeSession, DurationMins: 60, Capacity: 10,
		PartySizeMin: 1, PartySizeMax: 4, PricingMode: domain.PricingFree})
	code, booking := doJSON(t, http.MethodPost, f.url("/bookings"), f.travATk, map[string]any{
		"placeId": f.placeID, "serviceId": svc.ID, "startAt": slot(2), "partySize": 2})
	if code != http.StatusCreated {
		t.Fatalf("book: %d %v", code, booking)
	}
	if got := sent("vendor.new_booking"); len(got) != 1 || !strings.Contains(got[0], booking["code"].(string)) {
		t.Fatalf("vendor new-booking email should carry the booking code: %d", len(got))
	}
	if code, out := doJSON(t, http.MethodPost, f.url("/bookings/"+booking["id"].(string)+"/cancel"), f.travATk, nil); code != http.StatusOK {
		t.Fatalf("cancel: %d %v", code, out)
	}
	if len(sent("vendor.booking_cancelled")) != 1 {
		t.Fatal("the vendor should hear that the traveller cancelled")
	}

	// A payout marked paid.
	_, err := f.store.Pool.Exec(f.ctx, `INSERT INTO payouts (id, vendor_id, amount_minor, currency, period_end, status)
		VALUES ($1, $2, 870000, 'LKR', $3, 'approved')`, payoutID, f.vendor.ID, time.Now())
	must(t, err)
	post("/admin/payouts/"+payoutID+"/mark-paid", map[string]any{"bankReference": "TRX-" + marker})
	if got := sent("vendor.payout_paid"); len(got) != 1 || !strings.Contains(got[0], "TRX-"+marker) {
		t.Fatalf("payout email should carry the bank reference: %d", len(got))
	}

	// The contact form goes to the ops inbox (here the super-admin, as
	// EMAIL_OPS_INBOX isn't set), escaped.
	if code, out := doJSON(t, http.MethodPost, f.url("/public/contact"), "", map[string]any{
		"name": "Ann <script>", "email": "ann@" + marker + ".test", "who": "traveller",
		"message": "Hello " + marker + "\n<img src=x onerror=alert(1)>"}); code != http.StatusCreated {
		t.Fatalf("contact: %d %v", code, out)
	}
	var to, html string
	must(t, f.store.Pool.QueryRow(f.ctx, `SELECT to_address, html FROM email_messages
		WHERE email_key = 'ops.contact_message' AND html LIKE '%' || $1 || '%'`, marker).Scan(&to, &html))
	if !strings.HasPrefix(to, "super_") || strings.Contains(html, "<img src=x") || strings.Contains(html, "<script>") {
		t.Fatalf("contact email to %s should be escaped: %s", to, html)
	}
}
