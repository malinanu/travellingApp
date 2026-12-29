package payhere

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/spotto/server/internal/payments"
	"github.com/spotto/server/internal/upstream"
)

// CanLookup reports whether the Business App credentials the Retrieval
// API needs are set. The app also needs the "Payment Retrieval API"
// permission in the PayHere dashboard; without it PayHere refuses the
// call and LookupOrder returns payments.ErrLookupUnavailable.
func (c *Client) CanLookup() bool { return c.CanManageSubscriptions() }

// LookupOrder asks PayHere's Retrieval API which payments it holds for one
// of Spotto's order ids (GET /merchant/v1/payment/search?order_id=...).
// It only reads. A recurring plan's order lists one payment per renewal.
//
// PayHere lists payments it received; an order with none is reported as
// not paid.
//
// UNVERIFIED: written from PayHere's Retrieval API documentation; confirm
// the response in the sandbox before relying on it.
func (c *Client) LookupOrder(ctx context.Context, orderID string) (payments.LookupResult, error) {
	if !c.CanLookup() {
		return payments.LookupResult{}, fmt.Errorf("%w: payhere: Business App credentials not configured (PAYHERE_APP_ID/PAYHERE_APP_SECRET)", payments.ErrLookupUnavailable)
	}
	if orderID == "" {
		return payments.LookupResult{}, errors.New("payhere: empty order id")
	}
	token, err := c.accessToken(ctx)
	if err != nil {
		return payments.LookupResult{}, fmt.Errorf("%w: payhere lookup order %s: %w", payments.ErrLookupUnavailable, orderID, err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet,
		c.baseURL()+"/merchant/v1/payment/search?"+url.Values{"order_id": {orderID}}.Encode(), nil)
	if err != nil {
		return payments.LookupResult{}, fmt.Errorf("payhere retrieval %s: build request: %w", orderID, err)
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	res, err := c.httpClient.Do(req)
	if err != nil {
		return payments.LookupResult{}, fmt.Errorf("payhere retrieval %s: request: %w", orderID, err)
	}
	defer res.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(res.Body, 1<<20))
	switch {
	case res.StatusCode == http.StatusUnauthorized || res.StatusCode == http.StatusForbidden:
		c.mu.Lock()
		c.token = ""
		c.mu.Unlock()
		// Usually the Business App lacks the "Payment Retrieval API" permission.
		return payments.LookupResult{}, fmt.Errorf("%w: payhere retrieval %s: HTTP %d: %s", payments.ErrLookupUnavailable, orderID, res.StatusCode, upstream.Message(body))
	case res.StatusCode == http.StatusNotFound:
		return payments.LookupResult{Status: payments.LookupNotPaid, RawStatus: "NOT_FOUND"}, nil
	case res.StatusCode != http.StatusOK:
		return payments.LookupResult{}, fmt.Errorf("payhere retrieval %s: HTTP %d: %s", orderID, res.StatusCode, upstream.Message(body))
	}
	out, err := parseRetrieval(body)
	if err != nil {
		return out, fmt.Errorf("order %s: %w", orderID, err)
	}
	return out, nil
}

type retrievedPayment struct {
	PaymentID   json.Number `json:"payment_id"`
	OrderID     string      `json:"order_id"`
	Date        string      `json:"date"`
	Status      string      `json:"status"`
	Currency    string      `json:"currency"`
	Amount      json.Number `json:"amount"`
	Description string      `json:"description"`
}

// colombo is PayHere's clock for the dates it reports.
var colombo = time.FixedZone("Asia/Colombo", 5*3600+1800)

func parseRetrieval(body []byte) (payments.LookupResult, error) {
	var out struct {
		Status int                `json:"status"`
		Msg    string             `json:"msg"`
		Data   []retrievedPayment `json:"data"`
	}
	dec := json.NewDecoder(strings.NewReader(string(body)))
	dec.UseNumber()
	if err := dec.Decode(&out); err != nil {
		return payments.LookupResult{}, fmt.Errorf("payhere retrieval: unreadable response: %w", err)
	}
	if out.Status != 1 {
		// PayHere answers status -1 with "No payments found" for an order
		// it holds nothing for.
		if strings.Contains(strings.ToLower(out.Msg), "no payment") {
			return payments.LookupResult{Status: payments.LookupNotPaid, RawStatus: "NO_PAYMENTS"}, nil
		}
		return payments.LookupResult{}, fmt.Errorf("payhere retrieval: status %d: %s", out.Status, upstream.Message([]byte(out.Msg)))
	}
	res := payments.LookupResult{}
	for _, p := range out.Data {
		amount, err := ParseAmount(p.Amount.String())
		if err != nil {
			return payments.LookupResult{}, fmt.Errorf("payhere retrieval: payment %s: %w", p.PaymentID, err)
		}
		at, _ := time.ParseInLocation("2006-01-02 15:04:05", p.Date, colombo)
		res.Payments = append(res.Payments, payments.LookupPayment{
			GatewayPaymentID: p.PaymentID.String(), Status: retrievalStatus(p.Status), RawStatus: p.Status,
			AmountMinor: amount, Currency: p.Currency, At: at,
		})
	}
	res.Status, res.RawStatus = summarise(res.Payments)
	return res, nil
}

// retrievalStatus maps the status PayHere's Retrieval API reports for a
// payment. Anything unrecognised is left for a person to read.
func retrievalStatus(s string) payments.LookupStatus {
	u := strings.ToUpper(strings.TrimSpace(s))
	switch {
	case u == "RECEIVED":
		return payments.LookupPaid
	case strings.Contains(u, "CHARGEBACK") || strings.Contains(u, "CHARGED BACK"):
		return payments.LookupChargeback
	case strings.Contains(u, "REFUND"):
		return payments.LookupRefunded
	case u == "PENDING":
		return payments.LookupPending
	case u == "FAILED" || u == "CANCELED" || u == "CANCELLED":
		return payments.LookupNotPaid
	}
	return payments.LookupUnknown
}

func summarise(ps []payments.LookupPayment) (payments.LookupStatus, string) {
	if len(ps) == 0 {
		return payments.LookupNotPaid, "NO_PAYMENTS"
	}
	for _, want := range []payments.LookupStatus{payments.LookupPaid, payments.LookupChargeback, payments.LookupRefunded,
		payments.LookupPending, payments.LookupUnknown, payments.LookupNotPaid} {
		for _, p := range ps {
			if p.Status == want {
				return want, p.RawStatus
			}
		}
	}
	return payments.LookupUnknown, ""
}
