package httpapi

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/spotto/server/internal/auth"
	"github.com/spotto/server/internal/domain"
	"github.com/spotto/server/internal/mail"
	"github.com/spotto/server/internal/pdfdoc"
	"github.com/spotto/server/internal/store/postgres"
)

func TestDocumentSettingsFromEnv(t *testing.T) {
	d := documentSettingsFromEnv(envOf(nil))
	if d.SellerName != "Spotto" || d.vatOn() || d.LinkTTL != 90*24*time.Hour || d.NumberPrefix != "" {
		t.Fatalf("defaults: %+v", d)
	}
	d = documentSettingsFromEnv(envOf(map[string]string{
		"DOCUMENT_SELLER_NAME": "Threelogiq (Pvt) Ltd", "DOCUMENT_SELLER_ADDRESS": " 1 Main St ; Colombo 05 ;",
		"DOCUMENT_SELLER_REG_NO": "PV 1234", "DOCUMENT_VAT_NUMBER": "123456789-7000", "DOCUMENT_VAT_RATE_BPS": "1800",
		"DOCUMENT_NUMBER_PREFIX": "SPT-", "DOCUMENT_LINK_TTL_DAYS": "30",
	}))
	if d.SellerName != "Threelogiq (Pvt) Ltd" || len(d.SellerAddress) != 2 || d.SellerAddress[1] != "Colombo 05" ||
		!d.vatOn() || d.VATRateBps != 1800 || d.LinkTTL != 30*24*time.Hour || d.NumberPrefix != "SPT-" {
		t.Fatalf("configured: %+v", d)
	}
	// Bad values fall back to the defaults.
	d = documentSettingsFromEnv(envOf(map[string]string{"DOCUMENT_VAT_RATE_BPS": "abc", "DOCUMENT_LINK_TTL_DAYS": "0", "DOCUMENT_NUMBER_PREFIX": "a/b"}))
	if d.VATRateBps != 0 || d.LinkTTL != 90*24*time.Hour || d.NumberPrefix != "" {
		t.Fatalf("bad values: %+v", d)
	}
	// A rate without a VAT number prints no VAT.
	if documentSettingsFromEnv(envOf(map[string]string{"DOCUMENT_VAT_RATE_BPS": "1800"})).vatOn() {
		t.Fatal("VAT needs a VAT number too")
	}
}

func TestDocumentNumbers(t *testing.T) {
	d := documentSettings{NumberPrefix: "SPT-"}
	if got := d.documentNumberer(postgres.DocSubscriptionInvoice)(42); got != "SPT-INV-000042" {
		t.Fatalf("invoice number %q", got)
	}
	if got := (documentSettings{}).documentNumberer(postgres.DocBookingReceipt)(1234567); got != "BR-1234567" {
		t.Fatalf("receipt number %q", got)
	}
	for typ := range documentCodes {
		if (documentSettings{}).documentNumberer(typ)(1) == "-000001" {
			t.Fatalf("type %s has no code", typ)
		}
	}
}

func TestVATSplit(t *testing.T) {
	cases := []struct {
		total    int64
		bps      int
		net, vat int64
		percent  string
	}{
		{500000, 1800, 423729, 76271, "18%"}, // LKR 5,000 incl. 18%
		{118, 1800, 100, 18, "18%"},
		{100000, 0, 100000, 0, "0%"},
		{100000, 1250, 88889, 11111, "12.5%"},
	}
	for _, c := range cases {
		net, vat := vatSplit(c.total, c.bps)
		if net != c.net || vat != c.vat || net+vat != c.total {
			t.Errorf("vatSplit(%d, %d) = %d, %d; want %d, %d", c.total, c.bps, net, vat, c.net, c.vat)
		}
		if got := bpsPercent(c.bps); got != c.percent {
			t.Errorf("bpsPercent(%d) = %q", c.bps, got)
		}
	}
}

func TestDocumentLinkSigning(t *testing.T) {
	s := &Server{Tokens: auth.NewTokens("doc-link-test"), documentSettingsOverride: &documentSettings{LinkTTL: time.Hour}}
	now := time.Unix(1_800_000_000, 0)
	link := s.documentURL("https://api.example.test/", postgres.Document{ID: "doc_abc"}, now)
	if !strings.HasPrefix(link, "https://api.example.test/documents/doc_abc?exp=") {
		t.Fatalf("link %q", link)
	}
	q := link[strings.Index(link, "?")+1:]
	var exp, sig string
	for _, kv := range strings.Split(q, "&") {
		k, v, _ := strings.Cut(kv, "=")
		switch k {
		case "exp":
			exp = v
		case "sig":
			sig = v
		}
	}
	if ok, expired := s.verifyDocumentLink("doc_abc", exp, sig, now.Add(30*time.Minute)); !ok || expired {
		t.Fatal("a fresh link must verify")
	}
	if ok, expired := s.verifyDocumentLink("doc_abc", exp, sig, now.Add(2*time.Hour)); ok || !expired {
		t.Fatal("an old link must report expired")
	}
	if ok, _ := s.verifyDocumentLink("doc_other", exp, sig, now); ok {
		t.Fatal("a signature is for one document only")
	}
	if ok, _ := s.verifyDocumentLink("doc_abc", "9999999999", sig, now); ok {
		t.Fatal("changing the expiry must break the signature")
	}
	if ok, _ := (&Server{Tokens: auth.NewTokens("other-secret")}).verifyDocumentLink("doc_abc", exp, sig, now); ok {
		t.Fatal("another secret must not verify")
	}
	if (&Server{}).documentURL("https://x", postgres.Document{ID: "d"}, now) != "" {
		t.Fatal("no signing key, no link")
	}
}

// renders checks a statement renders and survives the JSON round trip
// it makes through the database.
func renders(t *testing.T, st pdfdoc.Statement) {
	t.Helper()
	raw, err := json.Marshal(st)
	if err != nil {
		t.Fatal(err)
	}
	b, err := renderDocument(postgres.Document{ID: "doc_t", Number: "X-000001", Content: raw, IssuedAt: time.Now()})
	if err != nil || !bytes.HasPrefix(b, []byte("%PDF-")) {
		t.Fatalf("render: %v", err)
	}
}

func TestBookingReceiptStatement(t *testing.T) {
	d := documentSettings{SellerName: "Spotto", SellerAddress: []string{"Colombo"}, SellerRegNo: "PV 1"}
	b := domain.Booking{Code: "BOOK-AB12", AmountMinor: 450000, Currency: "LKR", PartySize: 2,
		StartAt: time.Date(2026, 12, 26, 11, 30, 0, 0, time.UTC)}
	st := bookingReceiptStatement(d, b, "Sunset kayak", "Lagoon Tours", "Ama Perera",
		postgres.Payment{Currency: "LKR", AmountMinor: 450000, UpdatedAt: b.StartAt}, "Card (PayHere)")
	if st.Title != "Receipt" || st.Customer.Name != "Ama Perera" || len(st.Lines) != 1 ||
		st.Lines[0].Amount != "LKR 4,500" || !strings.Contains(st.Lines[0].Detail, "Lagoon Tours") ||
		!strings.Contains(st.Lines[0].Detail, "5:00 PM") || !strings.Contains(st.Lines[0].Detail, "party of 2") {
		t.Fatalf("receipt: %+v", st)
	}
	if len(st.Totals) != 1 || st.Totals[0] != (pdfdoc.Pair{Label: "Total paid", Value: "LKR 4,500"}) {
		t.Fatalf("totals: %+v", st.Totals)
	}
	if !strings.Contains(strings.Join(st.Seller.Lines, "|"), "Company reg. no. PV 1") {
		t.Fatalf("seller: %+v", st.Seller)
	}
	renders(t, st)

	// Charged in another currency: both amounts, the charge last.
	fx := bookingReceiptStatement(d, b, "Sunset kayak", "", "", postgres.Payment{Currency: "USD", AmountMinor: 1530}, "")
	if len(fx.Totals) != 2 || fx.Totals[1].Value != "USD 15.30" || fx.Totals[0].Value != "LKR 4,500" {
		t.Fatalf("fx totals: %+v", fx.Totals)
	}
}

func TestSubscriptionInvoiceStatement(t *testing.T) {
	vendorID := "ven_1"
	ev := postgres.BillingPaymentEvent{Order: domain.PaymentOrder{OrderID: "sub_1", VendorID: &vendorID, Interval: "monthly"},
		ProviderPaymentID: "320025", AmountCents: 500000, Description: "Spotto growth plan (monthly)"}
	v := domain.Vendor{Name: "Lagoon Tours", Town: "Negombo", BRCertNumber: "PV00334782"}
	end := time.Date(2027, 1, 26, 0, 0, 0, 0, time.UTC)

	plain := subscriptionInvoiceStatement(documentSettings{SellerName: "Spotto"}, ev, v, "LKR", &end)
	if plain.Title != "Invoice" || len(plain.Totals) != 1 || plain.Totals[0].Value != "LKR 5,000" ||
		!strings.Contains(plain.Lines[0].Detail, "paid up to 26 Jan 2027") ||
		!strings.Contains(strings.Join(plain.Customer.Lines, "|"), "PV00334782") {
		t.Fatalf("invoice without VAT: %+v", plain)
	}
	renders(t, plain)

	vat := subscriptionInvoiceStatement(documentSettings{SellerName: "Spotto", VATNumber: "123", VATRateBps: 1800}, ev, v, "LKR", nil)
	if vat.Title != "Tax invoice" || len(vat.Totals) != 3 || vat.Totals[0].Value != "LKR 4,237.29" ||
		vat.Totals[1] != (pdfdoc.Pair{Label: "VAT (18%)", Value: "LKR 762.71"}) || vat.Totals[2].Value != "LKR 5,000" ||
		vat.Lines[0].Amount != "LKR 4,237.29" || !strings.Contains(strings.Join(vat.Seller.Lines, "|"), "VAT reg. no. 123") {
		t.Fatalf("tax invoice: %+v", vat)
	}
	renders(t, vat)

	if got := billingDocumentRef(ev); got != "payhere:320025" {
		t.Fatalf("ref %q", got)
	}
	ev.ProviderPaymentID = ""
	if got := billingDocumentRef(ev); got != "order:sub_1" {
		t.Fatalf("ref without payment id %q", got)
	}
}

func TestRefundNoteStatement(t *testing.T) {
	rf := postgres.Refund{ID: "rfd_1", AmountMinor: 200000, Currency: "LKR", Reason: "duplicate payment", BookingCode: "BOOK-AB12",
		GatewayAmountMinor: 680, GatewayCurrency: "USD", UpdatedAt: time.Date(2026, 12, 27, 3, 0, 0, 0, time.UTC)}
	st := refundNoteStatement(documentSettings{SellerName: "Spotto"}, rf, domain.Booking{ServiceName: "Sunset kayak"}, "Ama", "BR-000007", "PayPal")
	if st.Title != "Refund note" || st.Lines[0].Description != "Refund for Sunset kayak" ||
		!strings.Contains(st.Lines[0].Detail, "paid twice") || len(st.Totals) != 2 || st.Totals[1].Value != "USD 6.80" {
		t.Fatalf("refund note: %+v", st)
	}
	found := false
	for _, m := range st.Meta {
		if m.Label == "Original receipt" && m.Value == "BR-000007" {
			found = true
		}
	}
	if !found {
		t.Fatalf("refund note should name the receipt: %+v", st.Meta)
	}
	renders(t, st)
}

func TestPayoutStatement(t *testing.T) {
	paid := time.Date(2026, 12, 28, 6, 0, 0, 0, time.UTC)
	p := postgres.Payout{ID: "pay_1", VendorName: "Lagoon Tours", AmountMinor: 330000, Currency: "LKR", PaidAt: &paid,
		BankReference: "TRX-99", AccountHolder: "Lagoon Tours (Pvt) Ltd", BankName: "BOC", Branch: "Negombo", AccountLast4: "4321",
		PeriodEnd: paid}
	entries := []postgres.LedgerEntry{
		{Kind: postgres.LedgerBookingNet, AmountMinor: 360000, Currency: "LKR", BookingCode: "BOOK-1", ServiceName: "Sunset kayak", PayableAt: paid},
		{Kind: postgres.LedgerRefundReversal, AmountMinor: -50000, Currency: "LKR", BookingCode: "BOOK-2"},
		{Kind: postgres.LedgerAdjustment, AmountMinor: 20000, Currency: "LKR", Memo: "Promo credit"},
	}
	st := payoutStatement(documentSettings{SellerName: "Spotto"}, p, entries, "LKR")
	if st.Title != "Remittance statement" || len(st.Lines) != 3 || st.Totals[0].Value != "LKR 3,300" {
		t.Fatalf("statement: %+v", st)
	}
	if st.Lines[0].Description != "Earnings: Sunset kayak" || !strings.HasPrefix(st.Lines[0].Detail, "Booking BOOK-1") ||
		st.Lines[1].Amount != "-LKR 500" || st.Lines[2].Description != "Adjustment: Promo credit" {
		t.Fatalf("lines: %+v", st.Lines)
	}
	if got := strings.Join(st.Customer.Lines, "|"); !strings.Contains(got, "BOC, Negombo") || !strings.Contains(got, "ending 4321") {
		t.Fatalf("paid to: %q", got)
	}
	renders(t, st)
}

func TestEmailCarriesDocumentLink(t *testing.T) {
	html := bookingConfirmedEmailHTML(domain.Booking{Code: "BOOK-1"}, "Kayak", "LKR 4,500",
		mail.Button{Label: "Download your receipt (PDF)", URL: "https://api.example.test/documents/doc_1?exp=1&sig=x"})
	if !strings.Contains(html, `href="https://api.example.test/documents/doc_1?exp=1&amp;sig=x"`) || !strings.Contains(html, "Download your receipt (PDF)") {
		t.Fatal("booking email should link the receipt")
	}
	if strings.Contains(bookingConfirmedEmailHTML(domain.Booking{Code: "BOOK-1"}, "Kayak", "", mail.Button{}), "/documents/") {
		t.Fatal("no receipt, no link")
	}
}
