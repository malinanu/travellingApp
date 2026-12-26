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

func TestEmailPreferenceStore(t *testing.T) {
	store := testStore(t)
	ctx := context.Background()
	id := fmt.Sprintf("usr_prefs_%d", time.Now().UnixNano())
	if err := store.CreateUser(ctx, domain.User{ID: id, Email: id + "@prefs.test", PasswordHash: "x", Role: domain.RoleVendor, CreatedAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = store.Pool.Exec(context.Background(), `DELETE FROM users WHERE id = $1`, id) })

	if err := store.AddEmailUnsubscribe(ctx, id, EmailMarketing, "app"); err != nil {
		t.Fatal(err)
	}
	if off, err := store.EmailUnsubscribedCategories(ctx, id); err != nil || !off[EmailMarketing] || off[EmailNotification] {
		t.Fatalf("categories = %v, %v", off, err)
	}
	for i := 0; i < 2; i++ { // the second is a no-op
		if err := store.RemoveEmailUnsubscribe(ctx, id, EmailMarketing); err != nil {
			t.Fatal(err)
		}
	}
	if off, err := store.EmailUnsubscribedCategories(ctx, id); err != nil || len(off) != 0 {
		t.Fatalf("after remove = %v, %v", off, err)
	}
	if err := store.RemoveEmailUnsubscribe(ctx, id, EmailSecurity); err == nil {
		t.Error("removed a security opt-out")
	}

	if err := store.SetNotificationPref(ctx, id, "weekly_report", false); err != nil {
		t.Fatal(err)
	}
	u, err := store.UserByID(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	if u.NotifyWeeklyReport || !u.NotifyPayouts || !u.NotifyRedemptions {
		t.Errorf("after weekly off: weekly %v payouts %v redemptions %v", u.NotifyWeeklyReport, u.NotifyPayouts, u.NotifyRedemptions)
	}
	if err := store.SetNotificationPref(ctx, id, "password_hash", true); err == nil || IsNotifyPref("password_hash") {
		t.Error("an unknown column was accepted")
	}
}
