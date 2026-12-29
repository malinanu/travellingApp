package httpapi

// What each PDF document prints (documents.go issues and serves them).
// Everything is formatted when the document is issued and frozen with it.

import (
	"context"
	"errors"
	"fmt"
	"log"
	"strings"
	"time"

	"github.com/spotto/server/internal/brand"
	"github.com/spotto/server/internal/domain"
	"github.com/spotto/server/internal/pdfdoc"
	"github.com/spotto/server/internal/store/postgres"
)

// docMoney is an amount as documents print it, sign first ("-LKR 500").
func docMoney(minor int64, currency string) string {
	if minor < 0 {
		return "-" + formatMoney(-minor, currency)
	}
	return formatMoney(minor, currency)
}

func docDate(t time.Time) string { return inSriLanka(t).Format("2 Jan 2006") }

// sellerParty is the issuing company's block.
func (d documentSettings) sellerParty() pdfdoc.Party {
	p := pdfdoc.Party{Name: d.SellerName}
	p.Lines = append(p.Lines, d.SellerAddress...)
	if d.SellerRegNo != "" {
		p.Lines = append(p.Lines, "Company reg. no. "+d.SellerRegNo)
	}
	if d.VATNumber != "" {
		p.Lines = append(p.Lines, "VAT reg. no. "+d.VATNumber)
	}
	p.Lines = append(p.Lines, brand.SupportEmail)
	return p
}

// statement starts a document with the seller, brand and footer filled in.
func (d documentSettings) statement(title string) pdfdoc.Statement {
	return pdfdoc.Statement{
		Brand:  brand.Name,
		Title:  title,
		Seller: d.sellerParty(),
		Footer: d.SellerName + " · " + brand.Domain + " · Questions? " + brand.SupportEmail,
	}
}

// personName is a user's name for "Billed to", "" if unknown.
func (s *Server) personName(ctx context.Context, userID string) string {
	if userID == "" {
		return ""
	}
	u, err := s.Store.UserByID(ctx, userID)
	if err != nil {
		log.Printf("documents: load billed-to name user=%s: %v (left blank)", userID, err)
		return ""
	}
	return strings.TrimSpace(u.Name)
}

func (s *Server) vendorName(ctx context.Context, vendorID, known string) string {
	if known != "" || vendorID == "" {
		return known
	}
	v, err := s.Store.VendorByID(ctx, vendorID)
	if err != nil {
		log.Printf("documents: load business name vendor=%s: %v (left blank)", vendorID, err)
		return ""
	}
	return v.Name
}

// ---- booking receipt (T4) ----

// issueBookingReceipt issues the receipt for a paid booking. Free and
// unpaid bookings have none (errNoDocument).
func (s *Server) issueBookingReceipt(ctx context.Context, b domain.Booking) (postgres.Document, error) {
	if b.AmountMinor <= 0 {
		return postgres.Document{}, errNoDocument
	}
	if d, err := s.Store.DocumentBySource(ctx, postgres.DocBookingReceipt, b.ID); err == nil {
		return d, nil
	}
	pay, ok := s.paidPayment(ctx, b)
	if !ok {
		return postgres.Document{}, errNoDocument
	}
	service := b.ServiceName
	if service == "" {
		if svc, err := s.Store.BookableServiceByID(ctx, b.ServiceID); err == nil {
			service = svc.Name
		}
	}
	st := bookingReceiptStatement(s.documents(), b, service, s.vendorName(ctx, b.VendorID, b.VendorName),
		s.personName(ctx, b.TravellerID), pay, s.gatewayLabel(pay.Gateway))
	return s.issueDocument(ctx, postgres.DocBookingReceipt, b.ID, b.TravellerID, "", "Booking "+b.Code,
		b.AmountMinor, b.Currency, st)
}

func bookingReceiptStatement(d documentSettings, b domain.Booking, service, vendor, traveller string, pay postgres.Payment, paidWith string) pdfdoc.Statement {
	st := d.statement("Receipt")
	st.Customer = pdfdoc.Party{Label: "Billed to", Name: traveller}
	st.Meta = []pdfdoc.Pair{{Label: "Booking code", Value: b.Code}}
	if !pay.UpdatedAt.IsZero() {
		st.Meta = append(st.Meta, pdfdoc.Pair{Label: "Paid on", Value: docDate(pay.UpdatedAt)})
	}
	if paidWith != "" {
		st.Meta = append(st.Meta, pdfdoc.Pair{Label: "Paid with", Value: paidWith})
	}
	var detail []string
	if vendor != "" {
		detail = append(detail, vendor)
	}
	if !b.StartAt.IsZero() {
		detail = append(detail, inSriLanka(b.StartAt).Format("Mon, 2 Jan 2006 · 3:04 PM"))
	}
	if b.PartySize > 0 {
		detail = append(detail, fmt.Sprintf("party of %d", b.PartySize))
	}
	if service == "" {
		service = "Booking " + b.Code
	}
	total := docMoney(b.AmountMinor, b.Currency)
	st.Lines = []pdfdoc.Line{{Description: service, Detail: strings.Join(detail, " · "), Amount: total}}
	if pay.Currency != "" && pay.Currency != b.Currency {
		st.Totals = []pdfdoc.Pair{{Label: "Booking total", Value: total}, {Label: "Charged", Value: docMoney(pay.AmountMinor, pay.Currency)}}
	} else {
		st.Totals = []pdfdoc.Pair{{Label: "Total paid", Value: total}}
	}
	if vendor != "" {
		st.Notes = append(st.Notes, d.SellerName+" took this payment for "+vendor+", who provides the booking.")
	}
	st.Notes = append(st.Notes, "Cancellations follow this booking's cancellation policy. Any refund gets its own refund note.")
	return st
}

// ---- paid-content receipt (T8) ----

func (s *Server) issuePurchaseReceipt(ctx context.Context, p postgres.Purchase) (postgres.Document, error) {
	if p.Status != "paid" {
		return postgres.Document{}, errNoDocument
	}
	st := purchaseReceiptStatement(s.documents(), p, s.personName(ctx, p.UserID), s.gatewayLabel(p.Gateway))
	return s.issueDocument(ctx, postgres.DocPurchaseReceipt, p.ID, p.UserID, "", purchaseItemName(p), p.AmountMinor, p.Currency, st)
}

func purchaseItemName(p postgres.Purchase) string {
	return strings.TrimPrefix(p.Description, brand.Name+": ")
}

func purchaseReceiptStatement(d documentSettings, p postgres.Purchase, buyer, paidWith string) pdfdoc.Statement {
	st := d.statement("Receipt")
	st.Customer = pdfdoc.Party{Label: "Billed to", Name: buyer}
	paidAt := p.CreatedAt
	if p.PaidAt != nil {
		paidAt = *p.PaidAt
	}
	st.Meta = []pdfdoc.Pair{{Label: "Order", Value: p.ID}, {Label: "Paid on", Value: docDate(paidAt)}}
	if paidWith != "" {
		st.Meta = append(st.Meta, pdfdoc.Pair{Label: "Paid with", Value: paidWith})
	}
	total := docMoney(p.AmountMinor, p.Currency)
	st.Lines = []pdfdoc.Line{{Description: purchaseItemName(p), Amount: total}}
	st.Totals = []pdfdoc.Pair{{Label: "Total paid", Value: total}}
	return st
}

// ---- plan invoice (V12) ----

// billingDocumentRef identifies one plan payment: PayHere's payment id,
// or the order for a payment that has none.
func billingDocumentRef(ev postgres.BillingPaymentEvent) string {
	if ev.ProviderPaymentID != "" {
		return "payhere:" + ev.ProviderPaymentID
	}
	return "order:" + ev.Order.OrderID
}

func (s *Server) issueSubscriptionInvoice(ctx context.Context, ev postgres.BillingPaymentEvent) (postgres.Document, error) {
	if ev.Order.VendorID == nil || ev.AmountCents <= 0 {
		return postgres.Document{}, errNoDocument
	}
	vendorID := *ev.Order.VendorID
	v, err := s.Store.VendorByID(ctx, vendorID)
	if err != nil {
		log.Printf("documents: subscription invoice: load vendor=%s: %v (business details left blank)", vendorID, err)
	}
	var periodEnd *time.Time
	if sub, err := s.Store.VendorSubscription(ctx, vendorID); err == nil && sub.Status == domain.SubActive {
		periodEnd = sub.CurrentPeriodEnd
	} else if err != nil && !errors.Is(err, postgres.ErrNotFound) {
		log.Printf("documents: subscription invoice: load subscription vendor=%s: %v (period end left out)", vendorID, err)
	}
	currency := ev.Currency
	if currency == "" {
		currency = ev.Order.Currency
	}
	st := subscriptionInvoiceStatement(s.documents(), ev, v, currency, periodEnd)
	title := ev.Description
	if title == "" {
		title = planItemName(ev.Order.PackageSlug, ev.Order.Interval)
	}
	return s.issueDocument(ctx, postgres.DocSubscriptionInvoice, billingDocumentRef(ev), "", vendorID, title, ev.AmountCents, currency, st)
}

// vatSplit splits a VAT-inclusive total into the amount before VAT and
// the VAT, rounding the VAT to the nearest minor unit.
func vatSplit(total int64, rateBps int) (net, vat int64) {
	if rateBps <= 0 {
		return total, 0
	}
	vat = (total*int64(rateBps) + int64(10000+rateBps)/2) / int64(10000+rateBps)
	return total - vat, vat
}

func bpsPercent(bps int) string {
	if bps%100 == 0 {
		return fmt.Sprintf("%d%%", bps/100)
	}
	return strings.TrimRight(strings.TrimRight(fmt.Sprintf("%.2f", float64(bps)/100), "0"), ".") + "%"
}

func subscriptionInvoiceStatement(d documentSettings, ev postgres.BillingPaymentEvent, v domain.Vendor, currency string, periodEnd *time.Time) pdfdoc.Statement {
	title := "Invoice"
	if d.vatOn() {
		title = "Tax invoice"
	}
	st := d.statement(title)
	cust := pdfdoc.Party{Label: "Billed to", Name: v.Name}
	if v.Town != "" {
		cust.Lines = append(cust.Lines, v.Town)
	}
	if v.BRCertNumber != "" {
		cust.Lines = append(cust.Lines, "Business reg. no. "+v.BRCertNumber)
	}
	st.Customer = cust
	st.Meta = []pdfdoc.Pair{{Label: "Order", Value: ev.Order.OrderID}}
	if ev.ProviderPaymentID != "" {
		st.Meta = append(st.Meta, pdfdoc.Pair{Label: "Payment ref.", Value: ev.ProviderPaymentID})
	}
	st.Meta = append(st.Meta, pdfdoc.Pair{Label: "Paid with", Value: "PayHere"})
	item := ev.Description
	if item == "" {
		item = planItemName(ev.Order.PackageSlug, ev.Order.Interval)
	}
	detail := "Billed " + domain.IntervalLabel(ev.Order.Interval)
	if periodEnd != nil && !periodEnd.IsZero() {
		detail += " · paid up to " + docDate(*periodEnd)
	}
	total := ev.AmountCents
	if d.vatOn() {
		net, vat := vatSplit(total, d.VATRateBps)
		st.Lines = []pdfdoc.Line{{Description: item, Detail: detail, Amount: docMoney(net, currency)}}
		st.Totals = []pdfdoc.Pair{
			{Label: "Amount before VAT", Value: docMoney(net, currency)},
			{Label: "VAT (" + bpsPercent(d.VATRateBps) + ")", Value: docMoney(vat, currency)},
			{Label: "Total paid", Value: docMoney(total, currency)},
		}
	} else {
		st.Lines = []pdfdoc.Line{{Description: item, Detail: detail, Amount: docMoney(total, currency)}}
		st.Totals = []pdfdoc.Pair{{Label: "Total paid", Value: docMoney(total, currency)}}
	}
	st.Notes = []string{"Paid in full. Thank you for growing your business with " + brand.Name + "."}
	return st
}

// ---- refund note (T7) ----

// issueRefundNote issues the note for a refund that has gone back to the
// traveller; refunds still in flight have none.
func (s *Server) issueRefundNote(ctx context.Context, rf postgres.Refund, b domain.Booking) (postgres.Document, error) {
	if rf.Status != "succeeded" && rf.Status != "manual_done" {
		return postgres.Document{}, errNoDocument
	}
	receipt := ""
	if d, err := s.Store.DocumentBySource(ctx, postgres.DocBookingReceipt, b.ID); err == nil {
		receipt = d.Number
	}
	st := refundNoteStatement(s.documents(), rf, b, s.personName(ctx, b.TravellerID), receipt, s.gatewayLabel(rf.Gateway))
	code := rf.BookingCode
	if code == "" {
		code = b.Code
	}
	return s.issueDocument(ctx, postgres.DocRefundNote, rf.ID, b.TravellerID, "", "Refund for booking "+code,
		rf.AmountMinor, rf.Currency, st)
}

func refundNoteStatement(d documentSettings, rf postgres.Refund, b domain.Booking, traveller, receiptNumber, gateway string) pdfdoc.Statement {
	st := d.statement("Refund note")
	st.Customer = pdfdoc.Party{Label: "Refunded to", Name: traveller}
	code := rf.BookingCode
	if code == "" {
		code = b.Code
	}
	st.Meta = []pdfdoc.Pair{{Label: "Booking code", Value: code}}
	if receiptNumber != "" {
		st.Meta = append(st.Meta, pdfdoc.Pair{Label: "Original receipt", Value: receiptNumber})
	}
	st.Meta = append(st.Meta, pdfdoc.Pair{Label: "Refunded on", Value: docDate(rf.UpdatedAt)})
	if gateway != "" {
		st.Meta = append(st.Meta, pdfdoc.Pair{Label: "Refunded through", Value: gateway})
	}
	desc := "Refund"
	if b.ServiceName != "" {
		desc = "Refund for " + b.ServiceName
	}
	detail := refundReasonLine(rf.Reason)
	if detail == "" && rf.Reason != "" {
		detail = "Reason: " + rf.Reason
	}
	amount := docMoney(rf.AmountMinor, rf.Currency)
	st.Lines = []pdfdoc.Line{{Description: desc, Detail: detail, Amount: amount}}
	if rf.GatewayCurrency != "" && rf.GatewayCurrency != rf.Currency && rf.GatewayAmountMinor > 0 {
		st.Totals = []pdfdoc.Pair{{Label: "Refund", Value: amount}, {Label: "Refunded", Value: docMoney(rf.GatewayAmountMinor, rf.GatewayCurrency)}}
	} else {
		st.Totals = []pdfdoc.Pair{{Label: "Total refunded", Value: amount}}
	}
	st.Notes = []string{"The refund goes back to the card or account you paid with. Banks usually take a few working days to show it."}
	return st
}

// ---- payout remittance statement (V15) ----

func (s *Server) issuePayoutStatement(ctx context.Context, p postgres.Payout) (postgres.Document, error) {
	if p.Status != "paid" {
		return postgres.Document{}, errNoDocument
	}
	if d, err := s.Store.DocumentBySource(ctx, postgres.DocPayoutStatement, p.ID); err == nil {
		return d, nil
	}
	entries, err := s.Store.PayoutEntries(ctx, p.ID)
	if err != nil {
		return postgres.Document{}, err
	}
	currency := p.Currency
	if currency == "" {
		currency = domain.CurrencyLKR
	}
	st := payoutStatement(s.documents(), p, entries, currency)
	return s.issueDocument(ctx, postgres.DocPayoutStatement, p.ID, "", p.VendorID, "Payout "+p.ID, p.AmountMinor, currency, st)
}

// ledgerLine describes one settled ledger entry.
func ledgerLine(e postgres.LedgerEntry) (desc, detail string) {
	booking := ""
	if e.BookingCode != "" {
		booking = "booking " + e.BookingCode
	}
	switch e.Kind {
	case postgres.LedgerBookingNet:
		desc = "Earnings"
		if e.ServiceName != "" {
			desc += ": " + e.ServiceName
		}
	case postgres.LedgerPerGuestFee:
		desc = "Per-guest fee"
	case postgres.LedgerRefundReversal:
		desc = "Refund to traveller"
	default:
		desc = "Adjustment"
		if e.Memo != "" {
			desc += ": " + e.Memo
		}
	}
	parts := []string{}
	if booking != "" {
		parts = append(parts, strings.ToUpper(booking[:1])+booking[1:])
	}
	if !e.PayableAt.IsZero() {
		parts = append(parts, docDate(e.PayableAt))
	}
	return desc, strings.Join(parts, " · ")
}

func payoutStatement(d documentSettings, p postgres.Payout, entries []postgres.LedgerEntry, currency string) pdfdoc.Statement {
	st := d.statement("Remittance statement")
	cust := pdfdoc.Party{Label: "Paid to", Name: p.VendorName}
	if p.AccountHolder != "" {
		cust.Lines = append(cust.Lines, "Account holder: "+p.AccountHolder)
	}
	bank := strings.TrimSpace(strings.Trim(p.BankName+", "+p.Branch, ", "))
	if bank != "" {
		cust.Lines = append(cust.Lines, bank)
	}
	if p.AccountLast4 != "" {
		cust.Lines = append(cust.Lines, "Account ending "+p.AccountLast4)
	}
	st.Customer = cust
	st.Meta = []pdfdoc.Pair{{Label: "Payout", Value: p.ID}}
	if p.PaidAt != nil {
		st.Meta = append(st.Meta, pdfdoc.Pair{Label: "Paid on", Value: docDate(*p.PaidAt)})
	}
	if !p.PeriodEnd.IsZero() {
		st.Meta = append(st.Meta, pdfdoc.Pair{Label: "Earnings up to", Value: docDate(p.PeriodEnd)})
	}
	if p.BankReference != "" {
		st.Meta = append(st.Meta, pdfdoc.Pair{Label: "Bank reference", Value: p.BankReference})
	}
	for _, e := range entries {
		desc, detail := ledgerLine(e)
		cur := e.Currency
		if cur == "" {
			cur = currency
		}
		st.Lines = append(st.Lines, pdfdoc.Line{Description: desc, Detail: detail, Amount: docMoney(e.AmountMinor, cur)})
	}
	st.Totals = []pdfdoc.Pair{{Label: "Total paid", Value: docMoney(p.AmountMinor, currency)}}
	st.Notes = []string{"Earnings are shown after " + brand.Name + "'s commission. Keep this statement for your records."}
	return st
}
