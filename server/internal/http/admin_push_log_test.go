package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"firebase.google.com/go/v4/messaging"
	"github.com/go-chi/chi/v5"
	"github.com/golang-jwt/jwt/v5"

	"github.com/spotto/server/internal/auth"
	"github.com/spotto/server/internal/domain"
	"github.com/spotto/server/internal/store/postgres"
)

func TestCampaignDeliveryLog(t *testing.T) {
	targets := []domain.PushTarget{
		{UserID: "u1", Token: "a", DeviceID: "d1", Platform: "android"},
		{UserID: "u1", Token: "b", DeviceID: "d2", Platform: "ios"},
		{UserID: "u2", Token: "c", DeviceID: "d3", Platform: "android"},
	}
	status := func(rows []domain.PushDeliveryLog) string {
		var parts []string
		for _, r := range rows {
			if r.Kind != "campaign" || r.UserID == "" || r.DeviceID == "" {
				t.Fatalf("row missing who/what: %+v", r)
			}
			parts = append(parts, r.Status+":"+r.ErrorCode)
		}
		return strings.Join(parts, ",")
	}

	// Per-token outcomes from the FCM sender.
	res := PushBatchResult{Outcomes: []PushTokenOutcome{
		{Status: domain.PushLogSent}, {Status: domain.PushLogPruned, ErrorCode: "UNREGISTERED"}, {Status: domain.PushLogFailed, ErrorCode: "INTERNAL"},
	}}
	if got := status(campaignDeliveryLog(targets, res, nil, true, "campaign")); got != "sent:,pruned:UNREGISTERED,failed:INTERNAL" {
		t.Errorf("outcomes = %s", got)
	}
	// A dead token that couldn't be deleted is still there: failed, not pruned.
	if got := status(campaignDeliveryLog(targets, res, nil, false, "campaign")); got != "sent:,failed:UNREGISTERED,failed:INTERNAL" {
		t.Errorf("outcomes, delete failed = %s", got)
	}
	// Whole batch refused.
	if got := status(campaignDeliveryLog(targets, PushBatchResult{}, errors.New("boom"), false, "campaign")); got != "failed:UNKNOWN,failed:UNKNOWN,failed:UNKNOWN" {
		t.Errorf("batch error = %s", got)
	}
	// A sender without outcomes: dead tokens pruned, the rest by count.
	res = PushBatchResult{Sent: 1, Failed: 2, DeadTokens: []string{"b"}}
	if got := status(campaignDeliveryLog(targets, res, nil, true, "campaign")); got != "sent:,pruned:UNREGISTERED,failed:UNKNOWN" {
		t.Errorf("fallback = %s", got)
	}
}

func TestPushLogFilterFrom(t *testing.T) {
	f, msg := pushLogFilterFrom(url.Values{"status": {"failed"}, "vendor": {" ven_1 "}, "platform": {"IOS"},
		"from": {"2026-12-01"}, "until": {"2026-12-02"}, "before": {"42"}, "limit": {"10"}})
	if msg != "" {
		t.Fatal(msg)
	}
	if f.Status != "failed" || f.VendorID != "ven_1" || f.Platform != "ios" || f.Before != 42 || f.Limit != 10 {
		t.Errorf("filter = %+v", f)
	}
	if got := f.Until.Sub(f.Since).Hours(); got != 48 {
		t.Errorf("from 1st to the end of the 2nd = %vh, want 48", got)
	}
	for _, bad := range []url.Values{{"status": {"delivered"}}, {"from": {"yesterday"}}, {"before": {"x"}}, {"limit": {"9999"}}} {
		if _, msg := pushLogFilterFrom(bad); msg == "" {
			t.Errorf("%v accepted", bad)
		}
	}
	if f, _ := pushLogFilterFrom(url.Values{}); f.Limit != pushLogPageDefault {
		t.Errorf("default limit = %d", f.Limit)
	}
}

// adminReq calls a handler as a signed-in admin, with chi URL params.
func adminReq(t *testing.T, h http.HandlerFunc, method, target string, params map[string]string) (int, map[string]any) {
	t.Helper()
	req := httptest.NewRequest(method, target, strings.NewReader("{}"))
	req.Header.Set("Content-Type", "application/json")
	rc := chi.NewRouteContext()
	for k, v := range params {
		rc.URLParams.Add(k, v)
	}
	ctx := context.WithValue(req.Context(), chi.RouteCtxKey, rc)
	ctx = auth.WithClaims(ctx, &auth.Claims{RegisteredClaims: jwt.RegisteredClaims{Subject: "usr_pushlog_admin"}})
	rec := httptest.NewRecorder()
	h(rec, req.WithContext(ctx))
	var body map[string]any
	_ = json.Unmarshal(rec.Body.Bytes(), &body)
	return rec.Code, body
}

func TestAdminPushLogDevicesAndTestPush(t *testing.T) {
	store := connectTestStore(t)
	s, fake := newFakeFCMServer(t, store)
	ctx := context.Background()
	sfx := newID("")
	user := pushTestUser(t, store, "ok-log"+sfx, "dead-log"+sfx, "down-log"+sfx)
	t.Cleanup(func() {
		store.Pool.Exec(ctx, `DELETE FROM admin_audit_log WHERE target_id = $1`, user)
		store.Pool.Exec(ctx, `DELETE FROM users WHERE id = $1`, user)
	})
	vendor := "ven_log" + sfx
	must(t, s.sendUserPush(ctx, user, vendor, PushMessage{Title: "Hi", Body: "x", Data: map[string]string{"type": "claim"}}))

	// The log, found by the person's email, with counts.
	code, body := adminReq(t, s.handleAdminPushLog, http.MethodGet, "/admin/push/log?user="+user+"@pushtest.dev", nil)
	if code != http.StatusOK {
		t.Fatalf("log: %d %v", code, body)
	}
	if items := body["items"].([]any); len(items) != 3 {
		t.Fatalf("items = %d, want 3", len(items))
	}
	sum := body["summary"].(map[string]any)
	if sum["sent"] != 1.0 || sum["failed"] != 1.0 || sum["pruned"] != 1.0 {
		t.Errorf("summary = %v", sum)
	}
	if errs := sum["errors"].([]any); len(errs) != 1 || errs[0].(map[string]any)["value"] != "INTERNAL" {
		t.Errorf("errors = %v", errs)
	}

	// Status filter keeps the counts for every status; vendor filter; paging.
	_, body = adminReq(t, s.handleAdminPushLog, http.MethodGet, "/admin/push/log?status=failed&user="+user, nil)
	items := body["items"].([]any)
	if len(items) != 1 || items[0].(map[string]any)["errorCode"] != "INTERNAL" || body["summary"].(map[string]any)["sent"] != 1.0 {
		t.Errorf("failed only: %v", body)
	}
	_, body = adminReq(t, s.handleAdminPushLog, http.MethodGet, "/admin/push/log?limit=2&vendor="+vendor, nil)
	if len(body["items"].([]any)) != 2 || body["next"] == nil {
		t.Fatalf("page 1: %v", body)
	}
	_, body = adminReq(t, s.handleAdminPushLog, http.MethodGet, "/admin/push/log?limit=2&vendor="+vendor+"&before="+body["next"].(string), nil)
	if len(body["items"].([]any)) != 1 || body["next"] != nil {
		t.Fatalf("page 2: %v", body)
	}
	_, body = adminReq(t, s.handleAdminPushLog, http.MethodGet, "/admin/push/log?user=nobody-"+sfx+"@pushtest.dev", nil)
	if body["userNotFound"] != true || len(body["items"].([]any)) != 0 {
		t.Errorf("unknown email: %v", body)
	}

	// Devices: two still registered, the pruned one only in the log.
	code, body = adminReq(t, s.handleAdminUserPushDevices, http.MethodGet, "/", map[string]string{"id": user})
	if code != http.StatusOK {
		t.Fatalf("devices: %d %v", code, body)
	}
	devs := body["devices"].([]any)
	if len(devs) != 3 {
		t.Fatalf("devices = %v", devs)
	}
	registered := 0
	for _, d := range devs {
		m := d.(map[string]any)
		if _, leaked := m["token"]; leaked {
			t.Fatal("device token returned")
		}
		if m["registered"] == true {
			registered++
		} else if m["lastStatus"] != "pruned" || m["pruned"] != 1.0 {
			t.Errorf("removed device = %v", m)
		}
	}
	if registered != 2 {
		t.Errorf("registered = %d, want 2", registered)
	}

	// Test push: reaches the working device, is logged and audit-logged,
	// and is capped per hour.
	t.Setenv("PUSH_TEST_MAX_PER_HOUR", "1")
	before := len(fake.delivered)
	code, body = adminReq(t, s.handleAdminUserTestPush, http.MethodPost, "/", map[string]string{"id": user})
	if code != http.StatusOK || body["devices"] != 2.0 || body["sent"] != 1.0 || body["failed"] != 1.0 {
		t.Fatalf("test push: %d %v", code, body)
	}
	if len(fake.delivered) != before+1 {
		t.Errorf("delivered %d, want 1 more", len(fake.delivered)-before)
	}
	_, body = adminReq(t, s.handleAdminPushLog, http.MethodGet, "/admin/push/log?kind="+pushTestKind+"&user="+user, nil)
	if len(body["items"].([]any)) != 2 {
		t.Errorf("test push log rows = %v", body["items"])
	}
	n, err := store.RecentAdminActions(ctx, "push.test_user", "user", user, time.Now().Add(-time.Hour))
	if err != nil || n != 1 {
		t.Errorf("audit entries = %d, %v", n, err)
	}
	if code, _ := adminReq(t, s.handleAdminUserTestPush, http.MethodPost, "/", map[string]string{"id": user}); code != http.StatusTooManyRequests {
		t.Errorf("second test in the hour: %d, want 429", code)
	}

	// No devices: refused.
	bare := pushTestUser(t, store)
	t.Cleanup(func() { store.Pool.Exec(ctx, `DELETE FROM users WHERE id = $1`, bare) })
	if code, _ := adminReq(t, s.handleAdminUserTestPush, http.MethodPost, "/", map[string]string{"id": bare}); code != http.StatusConflict {
		t.Errorf("no devices: %d, want 409", code)
	}
}

func TestCampaignSendsAreLogged(t *testing.T) {
	store := connectTestStore(t)
	s, _ := newFakeFCMServer(t, store)
	s.PushSender = fcmPushSender{client: s.pushSenderOverride.(*messaging.Client)}
	ctx := context.Background()
	sfx := newID("")
	user := pushTestUser(t, store, "ok-camp"+sfx, "dead-camp"+sfx)
	must(t, store.SetUserPushSettings(ctx, user, domain.PushSettings{News: true}))
	c := domain.PushCampaign{ID: newID("push"), Title: "News", Body: "x", Status: domain.PushDraft,
		Audience: domain.PushAudience{Roles: []domain.Role{domain.RoleTraveller}}}
	must(t, store.CreatePushCampaign(ctx, c))
	t.Cleanup(func() {
		store.Pool.Exec(ctx, `DELETE FROM push_campaigns WHERE id = $1`, c.ID)
		store.Pool.Exec(ctx, `DELETE FROM users WHERE id = $1`, user)
	})
	s.deliverPushCampaign(ctx, c)

	rows, err := store.ListPushDeliveryLog(ctx, postgres.PushLogFilter{UserID: user})
	must(t, err)
	got := map[string]string{}
	for _, r := range rows {
		if r.Kind != "campaign" || r.Platform != "android" {
			t.Errorf("row = %+v", r)
		}
		got[r.Status] = r.ErrorCode
	}
	if len(rows) != 2 || got["sent"] != "" || got["pruned"] != "UNREGISTERED" {
		t.Errorf("campaign log rows = %+v", rows)
	}
}
