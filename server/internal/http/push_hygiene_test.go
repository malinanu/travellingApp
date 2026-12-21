package httpapi

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	firebase "firebase.google.com/go/v4"
	"google.golang.org/api/option"

	"github.com/spotto/server/internal/bgjobs"
	"github.com/spotto/server/internal/domain"
	"github.com/spotto/server/internal/store/postgres"
)

// fakeFCM answers the FCM v1 send API the way Google does, deciding by the
// token's prefix: dead- is UNREGISTERED, bad- is INVALID_ARGUMENT, down- is
// INTERNAL, anything else is delivered.
type fakeFCM struct {
	mu        sync.Mutex
	delivered []string
}

func (f *fakeFCM) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if !strings.HasSuffix(r.URL.Path, "/messages:send") {
		http.Error(w, "unexpected path "+r.URL.Path, http.StatusNotFound)
		return
	}
	var req struct {
		Message struct {
			Token string `json:"token"`
		} `json:"message"`
	}
	_ = json.NewDecoder(r.Body).Decode(&req)
	tok := req.Message.Token
	fail := func(status int, grpc, code string) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		fmt.Fprintf(w, `{"error":{"code":%d,"message":"x","status":%q,"details":[{"@type":"type.googleapis.com/google.firebase.fcm.v1.FcmError","errorCode":%q}]}}`, status, grpc, code)
	}
	switch {
	case strings.HasPrefix(tok, "dead-"):
		fail(404, "NOT_FOUND", "UNREGISTERED")
	case strings.HasPrefix(tok, "bad-"):
		fail(400, "INVALID_ARGUMENT", "INVALID_ARGUMENT")
	case strings.HasPrefix(tok, "down-"):
		fail(500, "INTERNAL", "INTERNAL")
	default:
		f.mu.Lock()
		f.delivered = append(f.delivered, tok)
		f.mu.Unlock()
		fmt.Fprint(w, `{"name":"projects/p/messages/1"}`)
	}
}

func newFakeFCMServer(t *testing.T, store *postgres.Store) (*Server, *fakeFCM) {
	t.Helper()
	fake := &fakeFCM{}
	ts := httptest.NewServer(fake)
	t.Cleanup(ts.Close)
	ctx := context.Background()
	app, err := firebase.NewApp(ctx, &firebase.Config{ProjectID: "p"},
		option.WithEndpoint(ts.URL), option.WithoutAuthentication())
	if err != nil {
		t.Fatal(err)
	}
	client, err := app.Messaging(ctx)
	if err != nil {
		t.Fatal(err)
	}
	return &Server{Store: store, pushSenderOverride: client}, fake
}

func pushTestUser(t *testing.T, store *postgres.Store, tokens ...string) string {
	t.Helper()
	ctx := context.Background()
	id := newID("usr_push")
	if err := store.CreateUser(ctx, domain.User{ID: id, Email: id + "@pushtest.dev", Role: domain.RoleTraveller, CreatedAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
	for _, tok := range tokens {
		if err := store.UpsertUserPushToken(ctx, domain.UserPushToken{ID: newID("ptok"), UserID: id, DeviceToken: tok, Platform: "android"}); err != nil {
			t.Fatal(err)
		}
	}
	return id
}

func TestPushRemovesDeadTokens(t *testing.T) {
	store := connectTestStore(t)
	s, fake := newFakeFCMServer(t, store)
	ctx := context.Background()
	sfx := newID("")
	user := pushTestUser(t, store, "ok-"+sfx, "dead-"+sfx, "bad-"+sfx)

	if err := s.SendUserPushNotification(ctx, user, "Hi", "there", nil); err != nil {
		t.Fatalf("send: %v", err)
	}
	if len(fake.delivered) != 1 || fake.delivered[0] != "ok-"+sfx {
		t.Fatalf("delivered = %v", fake.delivered)
	}
	left, err := store.UserPushTokens(ctx, user)
	if err != nil {
		t.Fatal(err)
	}
	if len(left) != 1 || left[0] != "ok-"+sfx {
		t.Fatalf("tokens after send = %v, want only the working one", left)
	}

	// With no successful delivery an invalid-argument token is kept (the
	// message may be at fault), but an unregistered one still goes.
	user3 := pushTestUser(t, store, "bad-3"+sfx, "dead-3"+sfx)
	if err := s.SendUserPushNotification(ctx, user3, "Hi", "there", nil); err != nil {
		t.Fatalf("send with only permanent failures should not ask for a retry: %v", err)
	}
	left, _ = store.UserPushTokens(ctx, user3)
	if len(left) != 1 || left[0] != "bad-3"+sfx {
		t.Fatalf("tokens after all-failed send = %v, want the invalid-argument one kept", left)
	}
}

func TestPushAsksForRetryOnlyWhenNothingWasDelivered(t *testing.T) {
	store := connectTestStore(t)
	s, _ := newFakeFCMServer(t, store)
	ctx := context.Background()
	sfx := newID("")

	allDown := pushTestUser(t, store, "down-a"+sfx, "down-b"+sfx)
	if err := s.SendUserPushNotification(ctx, allDown, "Hi", "there", nil); err == nil {
		t.Fatal("expected an error so River retries when FCM failed for every device")
	}
	if left, _ := store.UserPushTokens(ctx, allDown); len(left) != 2 {
		t.Fatalf("transient failures removed tokens: %v", left)
	}

	mixed := pushTestUser(t, store, "ok-m"+sfx, "down-m"+sfx)
	if err := s.SendUserPushNotification(ctx, mixed, "Hi", "there", nil); err != nil {
		t.Fatalf("partial delivery must not be retried (it would re-send): %v", err)
	}
}

func TestPushTokenMovesToNewAccount(t *testing.T) {
	store := connectTestStore(t)
	ctx := context.Background()
	tok := "shared-" + newID("")
	a := pushTestUser(t, store, tok)
	b := pushTestUser(t, store, tok)
	if left, _ := store.UserPushTokens(ctx, a); len(left) != 0 {
		t.Fatalf("previous account still holds the device token: %v", left)
	}
	if left, _ := store.UserPushTokens(ctx, b); len(left) != 1 {
		t.Fatalf("new account doesn't hold the device token: %v", left)
	}
}

func TestVendorPushWanted(t *testing.T) {
	u := domain.User{NotifyRedemptions: true, NotifyReviews: false}
	if !vendorPushWanted(u, bgjobs.PushPrefRedemptions) {
		t.Error("redemptions on, push skipped")
	}
	if vendorPushWanted(u, bgjobs.PushPrefReviews) {
		t.Error("reviews off, push sent")
	}
	if !vendorPushWanted(domain.User{}, "") {
		t.Error("an unfiltered push (bookings) must reach everyone")
	}
}

func TestVendorNotificationTimeIsSriLankan(t *testing.T) {
	at := time.Date(2026, 12, 21, 3, 0, 0, 0, time.UTC)
	if got := vendorNotificationTime(at); got != "Dec 21, 8:30 AM" {
		t.Fatalf("vendorNotificationTime(03:00 UTC) = %q, want Dec 21, 8:30 AM", got)
	}
}

func TestVendorNotificationsNewestFirst(t *testing.T) {
	store := connectTestStore(t)
	ctx := context.Background()
	var vendorID string
	if err := store.Pool.QueryRow(ctx, `SELECT id FROM vendors LIMIT 1`).Scan(&vendorID); err != nil {
		t.Skipf("no vendor in the test database: %v", err)
	}
	base := time.Now().Add(-time.Hour)
	var ids []string
	for i := 0; i < 3; i++ {
		at := base.Add(time.Duration(i) * time.Minute)
		n := domain.VendorNotification{ID: newID("vnotif_test"), Title: fmt.Sprint(i), Unread: true, CreatedAt: &at}
		if err := store.UpsertVendorNotification(ctx, vendorID, n); err != nil {
			t.Fatal(err)
		}
		ids = append(ids, n.ID)
	}
	t.Cleanup(func() {
		_, _ = store.Pool.Exec(ctx, `DELETE FROM vendor_notifications WHERE id = ANY($1)`, ids)
	})
	list, err := store.VendorNotifications(ctx, vendorID)
	if err != nil {
		t.Fatal(err)
	}
	var mine []string
	for _, n := range list {
		for _, id := range ids {
			if n.ID == id {
				mine = append(mine, n.Title)
			}
		}
	}
	if strings.Join(mine, ",") != "2,1,0" {
		t.Fatalf("order = %v, want newest first", mine)
	}
	if !sort.SliceIsSorted(list, func(i, j int) bool {
		if list[i].CreatedAt == nil || list[j].CreatedAt == nil {
			return list[i].CreatedAt != nil && list[j].CreatedAt == nil
		}
		return list[i].CreatedAt.After(*list[j].CreatedAt)
	}) {
		t.Fatal("list isn't ordered newest first")
	}
}
