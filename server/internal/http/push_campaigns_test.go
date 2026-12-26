package httpapi_test

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/spotto/server/internal/auth"
	"github.com/spotto/server/internal/config"
	"github.com/spotto/server/internal/domain"
	httpapi "github.com/spotto/server/internal/http"
)

type fakePushSender struct {
	mu    sync.Mutex
	calls []httpapi.PushMessage
	sent  []string
	dead  map[string]bool
}

func (f *fakePushSender) SendPush(_ context.Context, tokens []string, msg httpapi.PushMessage) (httpapi.PushBatchResult, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, msg)
	var res httpapi.PushBatchResult
	for _, t := range tokens {
		if f.dead[t] {
			res.Failed++
			res.DeadTokens = append(res.DeadTokens, t)
			continue
		}
		res.Sent++
		f.sent = append(f.sent, t)
	}
	return res, nil
}

func (f *fakePushSender) reset() {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.sent = nil
}

func (f *fakePushSender) sentTo(tok string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, t := range f.sent {
		if t == tok {
			return true
		}
	}
	return false
}

// TestAdminPushComposer covers ClickUp "Push notification composer":
// validation, audience counts, test send, send now (once), scheduling via
// RunDuePushCampaigns, cancel, dead-token cleanup and permissions.
func TestAdminPushComposer(t *testing.T) {
	store := mustConnect(t)
	defer store.Close()
	ctx := context.Background()
	run := time.Now().UnixNano()
	superEmail := fmt.Sprintf("push-super%d@edgecase.test", run)
	cfg := config.Config{CORSOrigins: []string{"*"}, TOTPEncryptionKey: make([]byte, 32), SuperAdminEmails: []string{superEmail}}
	s := httpapi.New(store, auth.NewTokens("test-secret-"+t.Name()), cfg)
	fake := &fakePushSender{dead: map[string]bool{}}
	s.PushSender = fake
	srv := httptest.NewServer(s.Router(cfg))
	defer srv.Close()

	// Campaigns from other runs in the shared test DB would be claimed by
	// RunDuePushCampaigns below; keep only ours scheduled.
	store.Pool.Exec(ctx, `UPDATE push_campaigns SET status='cancelled' WHERE status IN ('scheduled','sending')`)

	pw, _ := auth.HashPassword("testpass123")
	mk := func(name string, role domain.Role) domain.User {
		u := domain.User{ID: fmt.Sprintf("usr_push%s_%d", name, run), Email: fmt.Sprintf("push-%s%d@edgecase.test", name, run), PasswordHash: pw, Role: role, CreatedAt: time.Now()}
		must(t, store.CreateUser(ctx, u))
		return u
	}
	super := mk("super", domain.RoleAdmin)
	plain := mk("plain", domain.RoleAdmin)
	trav := mk("trav", domain.RoleTraveller)
	trav2 := mk("trav2", domain.RoleTraveller)
	vend := mk("vend", domain.RoleVendor)
	noNews := mk("nonews", domain.RoleTraveller) // switched "Offers & promotions" off
	ids := []string{super.ID, plain.ID, trav.ID, trav2.ID, vend.ID, noNews.ID}
	t.Cleanup(func() {
		store.Pool.Exec(ctx, `DELETE FROM push_campaigns WHERE created_by = ANY($1)`, ids)
		store.Pool.Exec(ctx, `DELETE FROM admin_audit_log WHERE actor_id = ANY($1)`, ids)
		store.Pool.Exec(ctx, `DELETE FROM users WHERE id = ANY($1)`, ids)
	})
	addTok := func(u domain.User, tok, platform string) {
		must(t, store.UpsertUserPushToken(ctx, domain.UserPushToken{ID: "ptok_" + tok, UserID: u.ID, DeviceToken: tok, Platform: platform, CreatedAt: time.Now()}))
	}
	tA := fmt.Sprintf("tokA%d", run)
	tB := fmt.Sprintf("tokB%d", run)
	tC := fmt.Sprintf("tokC%d", run)
	tV := fmt.Sprintf("tokV%d", run)
	addTok(trav, tA, "android")
	addTok(trav, tB, "ios")
	addTok(trav2, tC, "android")
	addTok(vend, tV, "android")
	tN := fmt.Sprintf("tokN%d", run)
	addTok(noNews, tN, "android")
	fake.dead[tC] = true
	// Campaigns are "Offers & promotions" (stored as news): they reach every
	// traveller except those who switched it off. trav has no settings row
	// (defaults, on); trav2 turned it on explicitly; noNews turned it off.
	must(t, store.SetUserPushSettings(ctx, trav2.ID, domain.PushSettings{News: true}))
	off := domain.DefaultPushSettings()
	off.News = false
	must(t, store.SetUserPushSettings(ctx, noNews.ID, off))

	tok := loginAs(t, srv, super.Email, "testpass123")
	plainTok := loginAs(t, srv, plain.Email, "testpass123")

	// Permissions.
	if c := doReqJSON(t, srv, http.MethodGet, "/admin/push/campaigns", plainTok, nil, nil); c != http.StatusForbidden {
		t.Fatalf("list without push.view: %d, want 403", c)
	}

	// Validation.
	bad := []map[string]any{
		{"title": "", "body": "b", "audience": map[string]any{"roles": []string{"traveller"}}},
		{"title": string(make([]byte, 70)), "body": "b", "audience": map[string]any{"roles": []string{"traveller"}}},
		{"title": "t", "body": "b", "audience": map[string]any{"roles": []string{}}},
		{"title": "t", "body": "b", "audience": map[string]any{"roles": []string{"admin"}}},
		{"title": "t", "body": "b", "route": "https://evil.example", "audience": map[string]any{"roles": []string{"traveller"}}},
		{"title": "t", "body": "b", "audience": map[string]any{"roles": []string{"traveller"}, "platforms": []string{"web"}}},
	}
	for i, b := range bad {
		if c := doReqJSON(t, srv, http.MethodPost, "/admin/push/campaigns", tok, b, nil); c != http.StatusBadRequest {
			t.Errorf("bad draft %d: %d, want 400", i, c)
		}
	}

	// Audience size counts only the people we picked (the shared DB may
	// hold other travellers, so compare with a fresh store query).
	var size struct{ Users, Devices int }
	doReqJSON(t, srv, http.MethodPost, "/admin/push/audience", tok, map[string]any{"roles": []string{"vendor"}, "platforms": []string{"android"}}, &size)
	wantU, wantD, err := store.PushAudienceSize(ctx, domain.PushAudience{Roles: []domain.Role{domain.RoleVendor}, Platforms: []string{"android"}})
	must(t, err)
	if size.Users != wantU || size.Devices != wantD || wantD < 1 {
		t.Errorf("audience = %+v, want users %d devices %d", size, wantU, wantD)
	}

	// Draft, test send, send now.
	var c1 domain.PushCampaign
	if c := doReqJSON(t, srv, http.MethodPost, "/admin/push/campaigns", tok, map[string]any{
		"title": "Vendor tip", "body": "Add your weekend hours", "route": "/v/offers",
		"audience": map[string]any{"roles": []string{"vendor", "vendor"}},
	}, &c1); c != http.StatusCreated || c1.Status != domain.PushDraft {
		t.Fatalf("create: %d %+v", c, c1)
	}
	var test map[string]int
	if c := doReqJSON(t, srv, http.MethodPost, "/admin/push/campaigns/"+c1.ID+"/test", tok, map[string]string{"email": trav.Email}, &test); c != http.StatusOK || test["devices"] != 2 {
		t.Fatalf("test send: %d %v", c, test)
	}
	if !fake.sentTo(tA) || !fake.sentTo(tB) {
		t.Errorf("test send reached %v", fake.sent)
	}
	fake.reset()
	if c := doReqJSON(t, srv, http.MethodPost, "/admin/push/campaigns/"+c1.ID+"/test", tok, map[string]string{"email": super.Email}, nil); c != http.StatusConflict {
		t.Errorf("test to account without devices: %d, want 409", c)
	}
	if c := doReqJSON(t, srv, http.MethodPost, "/admin/push/campaigns/"+c1.ID+"/send", tok, map[string]bool{"confirm": false}, nil); c != http.StatusBadRequest {
		t.Errorf("send without confirm: %d, want 400", c)
	}
	if c := doReqJSON(t, srv, http.MethodPost, "/admin/push/campaigns/"+c1.ID+"/send", tok, map[string]bool{"confirm": true}, nil); c != http.StatusAccepted {
		t.Fatalf("send: %d", c)
	}
	if c := doReqJSON(t, srv, http.MethodPost, "/admin/push/campaigns/"+c1.ID+"/send", tok, map[string]bool{"confirm": true}, nil); c != http.StatusConflict {
		t.Errorf("second send: %d, want 409", c)
	}
	// The send itself runs in the worker (push.campaign job); do its part.
	must(t, s.DeliverPushCampaign(ctx, c1.ID))
	if c := doReqJSON(t, srv, http.MethodPut, "/admin/push/campaigns/"+c1.ID, tok, map[string]any{
		"title": "x", "body": "y", "audience": map[string]any{"roles": []string{"vendor"}},
	}, nil); c != http.StatusConflict {
		t.Errorf("edit after send: %d, want 409", c)
	}
	deadline := time.Now().Add(5 * time.Second)
	var got domain.PushCampaign
	for time.Now().Before(deadline) {
		got, err = store.PushCampaign(ctx, c1.ID)
		must(t, err)
		if got.Status != domain.PushSending {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if got.Status != domain.PushSent || got.SentCount < 1 || got.FinishedAt == nil {
		t.Fatalf("after send: %+v", got)
	}
	if !fake.sentTo(tV) || fake.sentTo(tA) {
		t.Errorf("vendor campaign reached the wrong devices: %v", fake.sent)
	}
	fake.mu.Lock()
	last := fake.calls[len(fake.calls)-1]
	fake.mu.Unlock()
	if last.Data["type"] != "campaign" || last.Data["route"] != "/v/offers" || last.Data["campaignId"] != c1.ID {
		t.Errorf("push data = %v", last.Data)
	}

	fake.reset()
	// Scheduled campaign to Android travellers: sent by the scheduler,
	// and the dead token is removed.
	var c2 domain.PushCampaign
	doReqJSON(t, srv, http.MethodPost, "/admin/push/campaigns", tok, map[string]any{
		"title": "Weekend events", "body": "See what's on", "route": "/t/events",
		"audience": map[string]any{"roles": []string{"traveller"}, "platforms": []string{"android"}},
	}, &c2)
	if c := doReqJSON(t, srv, http.MethodPost, "/admin/push/campaigns/"+c2.ID+"/schedule", tok, map[string]any{"sendAt": time.Now().Add(10 * time.Second)}, nil); c != http.StatusBadRequest {
		t.Errorf("schedule under a minute: %d, want 400", c)
	}
	if c := doReqJSON(t, srv, http.MethodPost, "/admin/push/campaigns/"+c2.ID+"/schedule", tok, map[string]any{"sendAt": time.Now().Add(2 * time.Minute)}, nil); c != http.StatusOK {
		t.Fatalf("schedule: %d", c)
	}
	if n, err := s.RunDuePushCampaigns(ctx); err != nil || n != 0 {
		t.Fatalf("not due yet: n=%d err=%v", n, err)
	}
	store.Pool.Exec(ctx, `UPDATE push_campaigns SET scheduled_at = now() - interval '1 second' WHERE id=$1`, c2.ID)
	if n, err := s.RunDuePushCampaigns(ctx); err != nil || n != 1 {
		t.Fatalf("due: n=%d err=%v", n, err)
	}
	got, err = store.PushCampaign(ctx, c2.ID)
	must(t, err)
	if got.Status != domain.PushSent || got.RemovedTokens != 1 || got.FailedCount < 1 {
		t.Errorf("scheduled result: %+v", got)
	}
	if !fake.sentTo(tA) || fake.sentTo(tB) {
		t.Errorf("android-only campaign reached: %v", fake.sent)
	}
	if fake.sentTo(tN) {
		t.Errorf("campaign reached a traveller with Offers & promotions switched off")
	}
	if left, _ := store.UserPushTokens(ctx, trav2.ID); len(left) != 0 {
		t.Errorf("dead token still stored: %v", left)
	}

	// Cancel: scheduled goes back to draft, a draft is cancelled.
	var c3 domain.PushCampaign
	doReqJSON(t, srv, http.MethodPost, "/admin/push/campaigns", tok, map[string]any{
		"title": "Later", "body": "Hold", "audience": map[string]any{"roles": []string{"traveller"}},
	}, &c3)
	doReqJSON(t, srv, http.MethodPost, "/admin/push/campaigns/"+c3.ID+"/schedule", tok, map[string]any{"sendAt": time.Now().Add(time.Hour)}, nil)
	var after domain.PushCampaign
	doReqJSON(t, srv, http.MethodPost, "/admin/push/campaigns/"+c3.ID+"/cancel", tok, map[string]any{}, &after)
	if after.Status != domain.PushDraft || after.ScheduledAt != nil {
		t.Errorf("cancel scheduled: %+v", after)
	}
	doReqJSON(t, srv, http.MethodPost, "/admin/push/campaigns/"+c3.ID+"/cancel", tok, map[string]any{}, &after)
	if after.Status != domain.PushCancelled {
		t.Errorf("cancel draft: %+v", after)
	}

	// Stuck mid-send campaigns are failed, not resent.
	store.Pool.Exec(ctx, `UPDATE push_campaigns SET status='sending', started_at=now() - interval '2 hours' WHERE id=$1`, c3.ID)
	s.RunDuePushCampaigns(ctx)
	got, _ = store.PushCampaign(ctx, c3.ID)
	if got.Status != domain.PushFailed || got.Error == "" {
		t.Errorf("stale campaign: %+v", got)
	}

	// List and audit.
	var list struct {
		Campaigns  []domain.PushCampaign `json:"campaigns"`
		Configured bool                  `json:"configured"`
	}
	doReqJSON(t, srv, http.MethodGet, "/admin/push/campaigns", tok, nil, &list)
	if !list.Configured || len(list.Campaigns) < 3 {
		t.Errorf("list: configured=%v n=%d", list.Configured, len(list.Campaigns))
	}
	entries, err := store.AdminAuditLogs(ctx, 0, "push_campaign", super.ID, 100)
	must(t, err)
	actions := map[string]int{}
	for _, e := range entries {
		actions[e.Action]++
	}
	for _, a := range []string{"push.create", "push.test", "push.send", "push.schedule", "push.cancel"} {
		if actions[a] == 0 {
			t.Errorf("no %s audit entry (got %v)", a, actions)
		}
	}
}
