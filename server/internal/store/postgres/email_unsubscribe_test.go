package postgres

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/spotto/server/internal/domain"
)

func TestUnsubscribable(t *testing.T) {
	for cat, want := range map[string]bool{
		EmailNotification: true, EmailMarketing: true,
		EmailSecurity: false, EmailTransactional: false, "": false,
	} {
		if got := Unsubscribable(cat); got != want {
			t.Errorf("Unsubscribable(%q) = %v, want %v", cat, got, want)
		}
	}
}

func TestEmailUnsubscribes(t *testing.T) {
	store := testStore(t)
	ctx := context.Background()
	id := fmt.Sprintf("usr_unsub_%d", time.Now().UnixNano())
	if err := store.CreateUser(ctx, domain.User{ID: id, Email: id + "@unsub.test", PasswordHash: "x", Role: domain.RoleVendor, CreatedAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = store.Pool.Exec(context.Background(), `DELETE FROM users WHERE id = $1`, id) })

	if out, err := store.EmailUnsubscribed(ctx, id, EmailNotification); err != nil || out {
		t.Fatalf("before = %v, %v; want false", out, err)
	}
	for i := 0; i < 2; i++ { // twice: the second is a no-op
		if err := store.AddEmailUnsubscribe(ctx, id, EmailNotification, "one_click"); err != nil {
			t.Fatal(err)
		}
	}
	if out, err := store.EmailUnsubscribed(ctx, id, EmailNotification); err != nil || !out {
		t.Fatalf("after = %v, %v; want true", out, err)
	}
	if out, _ := store.EmailUnsubscribed(ctx, id, EmailMarketing); out {
		t.Fatal("marketing should be unaffected")
	}
	if err := store.AddEmailUnsubscribe(ctx, id, EmailSecurity, "one_click"); err == nil {
		t.Fatal("security email must not be unsubscribable")
	}
	if out, _ := store.EmailUnsubscribed(ctx, id, EmailSecurity); out {
		t.Fatal("security is never unsubscribed")
	}
	// A user that is gone is ignored, not an error.
	if err := store.AddEmailUnsubscribe(ctx, "usr_does_not_exist_unsub", EmailNotification, "page"); err != nil {
		t.Fatalf("missing user: %v", err)
	}
}
