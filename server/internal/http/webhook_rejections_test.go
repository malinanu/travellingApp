package httpapi_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/spotto/server/internal/auth"
	"github.com/spotto/server/internal/config"
	httpapi "github.com/spotto/server/internal/http"
)

// A payment notification with a bad signature, or for a gateway that
// doesn't exist, is refused and recorded for finance; nothing is applied.
func TestRejectedPaymentWebhooksAreRecorded(t *testing.T) {
	store := mustConnect(t)
	cfg := config.Config{CORSOrigins: []string{"http://localhost:3000"}, TOTPEncryptionKey: make([]byte, 32),
		FakeGatewaySecret: "test-fake-gateway-secret"}
	srv := httptest.NewServer(httpapi.New(store, auth.NewTokens("test-secret-"+t.Name()), cfg).Router(cfg))
	t.Cleanup(srv.Close)
	ctx := context.Background()
	order := "ord_rejtest_" + time.Now().Format("150405.000000000")
	t.Cleanup(func() {
		_, _ = store.Pool.Exec(context.Background(), `DELETE FROM payment_webhook_rejections WHERE order_ref = $1 OR gateway = 'nosuchgw'`, order)
	})
	since := time.Now().Add(-time.Minute)

	form := url.Values{"order_id": {order}, "event_id": {"e1"}, "status": {"succeeded"}, "amount": {"100.00"}, "signature": {"forged"}}
	for _, path := range []string{"/payments/fake/notify", "/purchases/fake/notify"} {
		resp, err := http.Post(srv.URL+path, "application/x-www-form-urlencoded", strings.NewReader(form.Encode()))
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != http.StatusBadRequest {
			t.Fatalf("%s forged notification: status %d, want 400", path, resp.StatusCode)
		}
	}
	resp, err := http.Post(srv.URL+"/payments/nosuchgw/notify", "application/x-www-form-urlencoded", strings.NewReader("x=1"))
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("unknown gateway: status %d, want 404", resp.StatusCode)
	}

	list, counts, err := store.WebhookRejections(ctx, since, 500)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]bool{}
	for _, r := range list {
		if r.OrderRef == order || r.Gateway == "nosuchgw" {
			got[r.Endpoint+"/"+r.Gateway+"/"+r.Reason] = true
			if r.RemoteIP == "" {
				t.Errorf("rejection %+v has no remote IP", r)
			}
		}
	}
	for _, want := range []string{"bookings/fake/bad_signature", "purchases/fake/bad_signature", "bookings/nosuchgw/unknown_gateway"} {
		if !got[want] {
			t.Errorf("no %s rejection recorded; got %v", want, got)
		}
	}
	if len(counts) == 0 {
		t.Error("no rejection counts")
	}

	// Housekeeping prunes old rejections, not recent ones.
	if n, err := store.PruneWebhookRejections(ctx, since); err != nil || n < 0 {
		t.Fatalf("prune: %d, %v", n, err)
	}
	if list, _, _ := store.WebhookRejections(ctx, since, 500); len(list) == 0 {
		t.Fatal("recent rejections were pruned")
	}
}
