package httpapi_test

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/spotto/server/internal/auth"
	"github.com/spotto/server/internal/config"
	"github.com/spotto/server/internal/domain"
	httpapi "github.com/spotto/server/internal/http"
)

// seedOutbox inserts one event per status with the given ages and returns
// their ids keyed by label.
func seedOutbox(t *testing.T, ctx context.Context, srv *httpapi.Server, suffix string) map[string]string {
	t.Helper()
	store := srv.Store
	ids := map[string]string{}
	for _, label := range []string{"oldPending", "newPending", "oldFailed", "newFailed"} {
		id, err := store.EnqueueOutboxEvent(ctx, "test", label+"-"+suffix, "test."+label, map[string]any{})
		must(t, err)
		ids[label] = id
	}
	_, err := store.Pool.Exec(ctx, `UPDATE outbox_events SET created_at = now() - interval '8 days' WHERE id = $1`, ids["oldPending"])
	must(t, err)
	_, err = store.Pool.Exec(ctx, `UPDATE outbox_events SET status = 'failed', attempts = 10, last_error = 'broker down', created_at = now() - interval '31 days' WHERE id = $1`, ids["oldFailed"])
	must(t, err)
	_, err = store.Pool.Exec(ctx, `UPDATE outbox_events SET status = 'failed', attempts = 10, last_error = 'broker down' WHERE id = $1`, ids["newFailed"])
	must(t, err)
	t.Cleanup(func() {
		all := []string{ids["oldPending"], ids["newPending"], ids["oldFailed"], ids["newFailed"]}
		_, _ = store.Pool.Exec(context.Background(), `DELETE FROM outbox_events WHERE id = ANY($1)`, all)
	})
	return ids
}

func outboxExists(t *testing.T, srv *httpapi.Server, id string) bool {
	t.Helper()
	var n int
	must(t, srv.Store.Pool.QueryRow(context.Background(), `SELECT count(*) FROM outbox_events WHERE id = $1`, id).Scan(&n))
	return n == 1
}

// With no relay (KAFKA_BROKERS unset) nothing publishes pending events, so
// old ones are pruned along with failed events past their 30 days.
func TestOutboxRetentionWithoutRelay(t *testing.T) {
	store := mustConnect(t)
	t.Cleanup(store.Close)
	ctx := context.Background()
	srv := httpapi.New(store, auth.NewTokens("test-secret-"+t.Name()), config.Config{})
	ids := seedOutbox(t, ctx, srv, fmt.Sprint(time.Now().UnixNano()))

	must(t, srv.RunOutboxRetention(ctx, time.Now()))

	for label, want := range map[string]bool{"oldPending": false, "newPending": true, "oldFailed": false, "newFailed": true} {
		if got := outboxExists(t, srv, ids[label]); got != want {
			t.Errorf("%s: exists=%v, want %v", label, got, want)
		}
	}
}

// With a relay, pending events are the relay's work and are never pruned,
// however old.
func TestOutboxRetentionWithRelayKeepsPending(t *testing.T) {
	store := mustConnect(t)
	t.Cleanup(store.Close)
	ctx := context.Background()
	srv := httpapi.New(store, auth.NewTokens("test-secret-"+t.Name()), config.Config{KafkaBrokers: []string{"localhost:1"}})
	ids := seedOutbox(t, ctx, srv, fmt.Sprint(time.Now().UnixNano()))

	must(t, srv.RunOutboxRetention(ctx, time.Now()))

	for label, want := range map[string]bool{"oldPending": true, "newPending": true, "oldFailed": false, "newFailed": true} {
		if got := outboxExists(t, srv, ids[label]); got != want {
			t.Errorf("%s: exists=%v, want %v", label, got, want)
		}
	}
}

// Admins see outbox counts and failed events, and can requeue failed ones
// only when a relay would publish them.
func TestAdminOutboxView(t *testing.T) {
	store := mustConnect(t)
	t.Cleanup(store.Close)
	ctx := context.Background()
	suffix := fmt.Sprint(time.Now().UnixNano())

	pw, _ := auth.HashPassword("testpass123")
	superEmail := "super-" + suffix + "@obxtest.dev"
	adminEmail := "admin-" + suffix + "@obxtest.dev"
	must(t, store.CreateUser(ctx, domain.User{ID: "usr_obx_super_" + suffix, Email: superEmail, PasswordHash: pw, Role: domain.RoleAdmin, CreatedAt: time.Now()}))
	must(t, store.CreateUser(ctx, domain.User{ID: "usr_obx_admin_" + suffix, Email: adminEmail, PasswordHash: pw, Role: domain.RoleAdmin, CreatedAt: time.Now()}))
	t.Cleanup(func() {
		_, _ = store.Pool.Exec(context.Background(), `DELETE FROM admin_audit_log WHERE target_type = 'outbox'`)
		_, _ = store.Pool.Exec(context.Background(), `DELETE FROM users WHERE id LIKE 'usr_obx_%'`)
	})

	newServer := func(brokers []string) (*httpapi.Server, *httptest.Server) {
		cfg := config.Config{CORSOrigins: []string{"http://localhost:3000"}, TOTPEncryptionKey: make([]byte, 32),
			SuperAdminEmails: []string{superEmail}, KafkaBrokers: brokers}
		api := httpapi.New(store, auth.NewTokens("test-secret-"+t.Name()), cfg)
		hs := httptest.NewServer(api.Router(cfg))
		t.Cleanup(hs.Close)
		return api, hs
	}

	// No relay: the view works, requeue is refused.
	api, hs := newServer(nil)
	ids := seedOutbox(t, ctx, api, suffix)
	superTok := loginAs(t, hs, superEmail, "testpass123")
	adminTok := loginAs(t, hs, adminEmail, "testpass123")

	if code := doReqJSON(t, hs, http.MethodGet, "/admin/system/outbox", adminTok, nil, nil); code != http.StatusForbidden {
		t.Fatalf("admin without jobs.view: want 403, got %d", code)
	}
	var view struct {
		RelayEnabled bool `json:"relayEnabled"`
		Counts       []struct {
			Status string `json:"status"`
			Count  int    `json:"count"`
		} `json:"counts"`
		Failed []struct {
			ID        string `json:"id"`
			LastError string `json:"lastError"`
		} `json:"failed"`
	}
	if code := doReqJSON(t, hs, http.MethodGet, "/admin/system/outbox", superTok, nil, &view); code != http.StatusOK {
		t.Fatalf("outbox view: status %d", code)
	}
	if view.RelayEnabled {
		t.Error("relayEnabled true without KAFKA_BROKERS")
	}
	counts := map[string]int{}
	for _, c := range view.Counts {
		counts[c.Status] = c.Count
	}
	if counts["pending"] < 2 || counts["failed"] < 2 {
		t.Errorf("counts %v, want at least 2 pending and 2 failed", counts)
	}
	found := false
	for _, f := range view.Failed {
		if f.ID == ids["newFailed"] {
			found = f.LastError == "broker down"
		}
	}
	if !found {
		t.Error("newest failed event missing from the view, or without its error")
	}
	if code := doReqJSON(t, hs, http.MethodPost, "/admin/system/outbox/requeue", superTok, nil, nil); code != http.StatusConflict {
		t.Fatalf("requeue without relay: want 409, got %d", code)
	}

	// With a relay: requeue one failed event by id.
	_, hs = newServer([]string{"localhost:1"})
	superTok = loginAs(t, hs, superEmail, "testpass123")
	var out struct {
		Requeued int `json:"requeued"`
	}
	if code := doReqJSON(t, hs, http.MethodPost, "/admin/system/outbox/requeue", superTok, map[string]any{"ids": []string{ids["newFailed"], ids["newPending"]}}, &out); code != http.StatusOK {
		t.Fatalf("requeue: status %d", code)
	}
	if out.Requeued != 1 {
		t.Errorf("requeued %d, want 1 (only the failed event)", out.Requeued)
	}
	var status string
	var attempts int
	must(t, store.Pool.QueryRow(ctx, `SELECT status, attempts FROM outbox_events WHERE id = $1`, ids["newFailed"]).Scan(&status, &attempts))
	if status != "pending" || attempts != 0 {
		t.Errorf("requeued event is %s with %d attempts, want pending with 0", status, attempts)
	}
}
