package paypal

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/spotto/server/internal/payments"
)

// LookupOrder reads a PayPal order (GET /v2/checkout/orders/{id}) for the
// payment reconciliation. It only reads: it never captures an approved
// order, so it can't take anyone's money.
//
// An order PayPal no longer knows (unapproved orders expire after a few
// hours) is reported as not paid.
func (g *Gateway) LookupOrder(ctx context.Context, orderRef string) (payments.LookupResult, error) {
	if orderRef == "" || strings.ContainsAny(orderRef, "/?#") {
		return payments.LookupResult{}, errors.New("paypal: bad order id")
	}
	var o order
	err := g.call(ctx, http.MethodGet, "/v2/checkout/orders/"+orderRef, "", nil, &o)
	var apiErr *apiError
	if errors.As(err, &apiErr) {
		switch {
		case apiErr.Status == http.StatusNotFound:
			return payments.LookupResult{Status: payments.LookupNotPaid, RawStatus: "NOT_FOUND"}, nil
		case apiErr.Status == http.StatusUnauthorized || apiErr.Status == http.StatusForbidden:
			return payments.LookupResult{}, fmt.Errorf("%w: paypal lookup order %s: %w", payments.ErrLookupUnavailable, orderRef, err)
		}
	}
	if err != nil {
		return payments.LookupResult{}, fmt.Errorf("paypal lookup order %s: %w", orderRef, err)
	}
	return lookupFromOrder(o), nil
}

// lookupStatusFromCapture maps a capture's status.
func lookupStatusFromCapture(s string) payments.LookupStatus {
	switch s {
	case "COMPLETED":
		return payments.LookupPaid
	case "PENDING":
		return payments.LookupPending
	case "DECLINED", "DENIED", "FAILED":
		return payments.LookupNotPaid
	case "REFUNDED", "PARTIALLY_REFUNDED":
		return payments.LookupRefunded
	case "REVERSED":
		return payments.LookupChargeback
	}
	return payments.LookupUnknown
}

func lookupFromOrder(o order) payments.LookupResult {
	res := payments.LookupResult{RawStatus: o.Status}
	for _, pu := range o.PurchaseUnits {
		for _, c := range pu.Payments.Captures {
			amount, _ := payments.ParseAmount(c.Amount.Value)
			res.Payments = append(res.Payments, payments.LookupPayment{
				GatewayPaymentID: c.ID, Status: lookupStatusFromCapture(c.Status), RawStatus: c.Status,
				AmountMinor: amount, Currency: c.Amount.CurrencyCode,
			})
		}
	}
	if _, ok := res.Paid(); ok {
		res.Status = payments.LookupPaid
		return res
	}
	// No capture kept: the most telling capture, else the order itself.
	for _, want := range []payments.LookupStatus{payments.LookupChargeback, payments.LookupRefunded, payments.LookupPending, payments.LookupUnknown} {
		for _, p := range res.Payments {
			if p.Status == want {
				res.Status = want
				return res
			}
		}
	}
	switch o.Status {
	case "APPROVED":
		res.Status = payments.LookupApproved
	case "CREATED", "SAVED", "PAYER_ACTION_REQUIRED", "VOIDED":
		res.Status = payments.LookupNotPaid
	case "COMPLETED":
		// Completed with only failed captures.
		if len(res.Payments) > 0 {
			res.Status = payments.LookupNotPaid
		} else {
			res.Status = payments.LookupUnknown
		}
	default:
		res.Status = payments.LookupUnknown
	}
	return res
}
