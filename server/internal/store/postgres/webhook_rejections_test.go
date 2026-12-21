package postgres

import (
	"context"
	"strings"
	"testing"
	"time"
)

// Whatever a sender puts in a notification is stored safely: clipped,
// valid UTF-8, no NUL bytes.
func TestRecordWebhookRejectionClipsInput(t *testing.T) {
	store := testStore(t)
	ctx := context.Background()
	ref := "ref-" + time.Now().Format("150405.000000000")
	t.Cleanup(func() {
		_, _ = store.Pool.Exec(context.Background(), `DELETE FROM payment_webhook_rejections WHERE order_ref LIKE $1`, ref+"%")
	})
	long := ref + strings.Repeat("é", 200) + "\x00\xff"
	if err := store.RecordWebhookRejection(ctx, WebhookRejection{
		Endpoint: "bookings", Gateway: "paypal", Reason: "bad_signature", Detail: "bad\x00sig\xff", OrderRef: long, RemoteIP: "1.2.3.4",
	}); err != nil {
		t.Fatalf("record: %v", err)
	}
	list, _, err := store.WebhookRejections(ctx, time.Now().Add(-time.Minute), 50)
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range list {
		if strings.HasPrefix(r.OrderRef, ref) {
			if len(r.OrderRef) > 100 || strings.ContainsRune(r.Detail, 0) {
				t.Fatalf("stored unclipped: %+v", r)
			}
			return
		}
	}
	t.Fatal("rejection not stored")
}
