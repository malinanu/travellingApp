package payhere

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/spotto/server/internal/payments"
)

func retrievalServer(t *testing.T, search func(w http.ResponseWriter, r *http.Request)) *Client {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/merchant/v1/oauth/token":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"access_token":"tok_abc","expires_in":3600}`))
		case "/merchant/v1/payment/search":
			if r.Method != http.MethodGet || r.Header.Get("Authorization") != "Bearer tok_abc" {
				t.Errorf("search: %s with %q", r.Method, r.Header.Get("Authorization"))
			}
			search(w, r)
		default:
			t.Errorf("unexpected path %s", r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(srv.Close)
	return New(Config{MerchantID: "1211149", MerchantSecret: "s", AppID: "app", AppSecret: "secret", BaseURL: srv.URL})
}

func TestLookupOrderPaid(t *testing.T) {
	c := retrievalServer(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("order_id") != "ord_1" {
			t.Errorf("order_id = %q", r.URL.Query().Get("order_id"))
		}
		_, _ = w.Write([]byte(`{"status":1,"msg":"Payments with order_id:ord_1","data":[
			{"payment_id":320025078046,"order_id":"ord_1","date":"2026-12-20 16:30:03","status":"RECEIVED","currency":"LKR","amount":2900},
			{"payment_id":320025078047,"order_id":"ord_1","date":"2026-11-20 16:30:03","status":"REFUNDED","currency":"LKR","amount":2900.5}]}`))
	})
	res, err := c.LookupOrder(context.Background(), "ord_1")
	if err != nil {
		t.Fatal(err)
	}
	p, ok := res.Paid()
	if res.Status != payments.LookupPaid || !ok || p.GatewayPaymentID != "320025078046" || p.AmountMinor != 290000 || p.Currency != "LKR" {
		t.Fatalf("result = %+v", res)
	}
	if len(res.Payments) != 2 || res.Payments[1].Status != payments.LookupRefunded || res.Payments[1].AmountMinor != 290050 {
		t.Fatalf("second payment = %+v", res.Payments)
	}
	if res.Payments[0].At.IsZero() {
		t.Fatal("payment date not read")
	}
}

func TestLookupOrderNoPayments(t *testing.T) {
	c := retrievalServer(t, func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"status":-1,"msg":"No payments found for order_id:ord_2","data":null}`))
	})
	res, err := c.LookupOrder(context.Background(), "ord_2")
	if err != nil || res.Status != payments.LookupNotPaid {
		t.Fatalf("got %+v, %v", res, err)
	}
}

func TestLookupOrderRefusedOrUnset(t *testing.T) {
	c := retrievalServer(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusForbidden)
	})
	if _, err := c.LookupOrder(context.Background(), "ord_3"); !errors.Is(err, payments.ErrLookupUnavailable) {
		t.Fatalf("a refused lookup should be ErrLookupUnavailable, got %v", err)
	}
	noApp := New(Config{MerchantID: "1211149", MerchantSecret: "s"})
	if noApp.CanLookup() {
		t.Fatal("no Business App, no lookups")
	}
	if _, err := noApp.LookupOrder(context.Background(), "ord_3"); !errors.Is(err, payments.ErrLookupUnavailable) {
		t.Fatalf("got %v", err)
	}
	var none *Client
	if none.CanLookup() {
		t.Fatal("nil client can't look up")
	}
}

func TestLookupOrderOtherError(t *testing.T) {
	c := retrievalServer(t, func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"status":-2,"msg":"Something went wrong"}`))
	})
	_, err := c.LookupOrder(context.Background(), "ord_4")
	if err == nil || errors.Is(err, payments.ErrLookupUnavailable) {
		t.Fatalf("a gateway error is a plain error, got %v", err)
	}
}

func TestRetrievalStatus(t *testing.T) {
	for in, want := range map[string]payments.LookupStatus{
		"RECEIVED": payments.LookupPaid, "received": payments.LookupPaid, "CHARGEBACK": payments.LookupChargeback,
		"REFUND REQUESTED": payments.LookupRefunded, "REFUNDED": payments.LookupRefunded, "PENDING": payments.LookupPending,
		"FAILED": payments.LookupNotPaid, "SOMETHING": payments.LookupUnknown,
	} {
		if got := retrievalStatus(in); got != want {
			t.Errorf("%s: %s, want %s", in, got, want)
		}
	}
}
