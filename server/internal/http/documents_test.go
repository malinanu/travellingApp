package httpapi_test

import (
	"bytes"
	"io"
	"net/http"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/spotto/server/internal/domain"
)

var documentLinkRe = regexp.MustCompile(`https://api\.example\.test(/documents/doc_[0-9a-f]+\?exp=\d+&sig=[A-Za-z0-9_-]+)`)

// fetchPDF downloads a document link from the test server.
func fetchPDF(t *testing.T, f *bookingFixture, path string) (int, http.Header, []byte) {
	t.Helper()
	res, err := http.Get(f.url(path))
	must(t, err)
	defer res.Body.Close()
	b, _ := io.ReadAll(res.Body)
	return res.StatusCode, res.Header, b
}

// TestDocumentsReceiptAndPayoutStatement covers E11 end to end: a paid
// booking's email links its PDF receipt, the link downloads it, the app
// gets the same receipt with a fresh link, other people get nothing, and
// a payout marked paid gets a remittance statement the vendor portal
// lists.
func TestDocumentsReceiptAndPayoutStatement(t *testing.T) {
	f, superTk, _ := financeFixture(t)
	f.api.PublicAPIURL = "https://api.example.test"
	gw := fakeGateway(t, f)
	travEmail, vendorEmail := "ta_"+f.suffix+"@fixture.test", "v_"+f.suffix+"@fixture.test"
	box := newMailbox(t, f.store, travEmail, vendorEmail)
	t.Cleanup(func() {
		f.store.Pool.Exec(f.ctx, `DELETE FROM documents WHERE user_id = ANY($1) OR vendor_id = $2`,
			[]string{f.travAID, f.travBID}, f.vendor.ID)
	})
	svc := f.service(domain.BookableService{Name: "Sunset kayak", Type: domain.BookingTypeSession, DurationMins: 60, Capacity: 5,
		PartySizeMin: 1, PartySizeMax: 4, PricingMode: domain.PricingPerPerson, PriceMinor: 200000, Currency: "LKR"})

	b, status := f.bookPaid(t, f.travATk, svc.ID, slot(3), 2)
	if status != http.StatusCreated {
		t.Fatalf("book: %d", status)
	}
	if code := f.notify(t, gw, b.paymentID, "succeeded", "doc_"+b.id, b.amount, true); code != http.StatusOK {
		t.Fatalf("notify: %d", code)
	}

	// The confirmation email links the receipt.
	bodies := box.bodies("booking.confirmed", "")
	if len(bodies) != 1 {
		t.Fatalf("want one confirmation email, got %d", len(bodies))
	}
	m := documentLinkRe.FindStringSubmatch(bodies[0])
	if m == nil || !strings.Contains(bodies[0], "Download your receipt (PDF)") {
		t.Fatalf("confirmation email has no receipt link")
	}
	code, hdr, pdf := fetchPDF(t, f, m[1])
	if code != http.StatusOK || hdr.Get("Content-Type") != "application/pdf" || !bytes.HasPrefix(pdf, []byte("%PDF-1.4")) {
		t.Fatalf("download: %d %s", code, hdr.Get("Content-Type"))
	}
	if cd := hdr.Get("Content-Disposition"); !regexp.MustCompile(`filename="BR-\d{6,}\.pdf"`).MatchString(cd) {
		t.Fatalf("content disposition %q", cd)
	}

	// A tampered link is refused.
	if code, _, _ := fetchPDF(t, f, m[1][:len(m[1])-2]+"xx"); code != http.StatusForbidden {
		t.Fatalf("tampered link: want 403, got %d", code)
	}

	// The app gets the same receipt, with a fresh link; nobody else does.
	code, out := doJSON(t, http.MethodGet, f.url("/me/bookings/"+b.id+"/receipt"), f.travATk, nil)
	if code != http.StatusOK || out["type"] != "booking_receipt" || !strings.Contains(m[1], "/documents/"+out["id"].(string)+"?") ||
		out["amountMinor"].(float64) != float64(b.amount) || !strings.HasPrefix(out["url"].(string), "https://api.example.test/documents/") {
		t.Fatalf("my receipt: %d %v", code, out)
	}
	if code, _ := doJSON(t, http.MethodGet, f.url("/me/bookings/"+b.id+"/receipt"), f.travBTk, nil); code != http.StatusNotFound {
		t.Fatalf("someone else's receipt: want 404, got %d", code)
	}
	code, list := doJSON(t, http.MethodGet, f.url("/me/documents"), f.travATk, nil)
	if docs, _ := list["documents"].([]any); code != http.StatusOK || len(docs) != 1 {
		t.Fatalf("my documents: %d %v", code, list)
	}
	if _, list := doJSON(t, http.MethodGet, f.url("/me/documents"), f.travBTk, nil); len(list["documents"].([]any)) != 0 {
		t.Fatal("another traveller must not see the receipt")
	}

	// An unpaid booking has no receipt.
	unpaid, _ := f.bookPaid(t, f.travBTk, svc.ID, slot(4), 1)
	if code, _ := doJSON(t, http.MethodGet, f.url("/me/bookings/"+unpaid.id+"/receipt"), f.travBTk, nil); code != http.StatusNotFound {
		t.Fatalf("unpaid booking receipt: want 404, got %d", code)
	}

	// A payout marked paid: the email links the remittance statement and
	// the portal lists it.
	payoutID := "pay_doc_" + f.suffix
	_, err := f.store.Pool.Exec(f.ctx, `INSERT INTO payouts (id, vendor_id, amount_minor, currency, period_end, status)
		VALUES ($1, $2, 870000, 'LKR', $3, 'approved')`, payoutID, f.vendor.ID, time.Now())
	must(t, err)
	if code, out := doJSON(t, http.MethodPost, f.url("/admin/payouts/"+payoutID+"/mark-paid"), superTk, map[string]any{"bankReference": "TRX-DOC"}); code != http.StatusOK {
		t.Fatalf("mark paid: %d %v", code, out)
	}
	payoutMail := box.bodies("vendor.payout_paid", "")
	if len(payoutMail) != 1 || !strings.Contains(payoutMail[0], "Download your remittance statement (PDF)") || documentLinkRe.FindString(payoutMail[0]) == "" {
		t.Fatalf("payout email should link the statement: %d", len(payoutMail))
	}
	code, vlist := doJSON(t, http.MethodGet, f.url("/vendor/documents?type=payout_statement"), f.vendorTk, nil)
	vdocs, _ := vlist["documents"].([]any)
	if code != http.StatusOK || len(vdocs) != 1 {
		t.Fatalf("vendor documents: %d %v", code, vlist)
	}
	stmt := vdocs[0].(map[string]any)
	if !strings.HasPrefix(stmt["number"].(string), "PS-") || stmt["sourceId"] != payoutID {
		t.Fatalf("statement: %v", stmt)
	}
	link := documentLinkRe.FindStringSubmatch(stmt["url"].(string))
	if link == nil {
		t.Fatalf("statement url %q", stmt["url"])
	}
	if code, hdr, _ := fetchPDF(t, f, link[1]); code != http.StatusOK || hdr.Get("Content-Type") != "application/pdf" {
		t.Fatalf("statement download: %d", code)
	}
	// Travellers can't use the vendor list.
	if code, _ := doJSON(t, http.MethodGet, f.url("/vendor/documents"), f.travATk, nil); code != http.StatusForbidden {
		t.Fatalf("traveller on vendor documents: want 403, got %d", code)
	}
}
