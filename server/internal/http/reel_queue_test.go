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
	"github.com/spotto/server/internal/store/postgres"
)

// Admins see the reel queue by status with errors, timing and video size;
// they can retry a failed link, give up on a queued one, and set the daily
// link limit. A dead cookie check is a job-health problem.
func TestAdminReelQueue(t *testing.T) {
	store := mustConnect(t)
	t.Cleanup(store.Close)
	ctx := context.Background()
	suffix := fmt.Sprint(time.Now().UnixNano())

	pw, _ := auth.HashPassword("testpass123")
	superEmail := "super-" + suffix + "@rqtest.dev"
	adminEmail := "admin-" + suffix + "@rqtest.dev"
	must(t, store.CreateUser(ctx, domain.User{ID: "usr_rq_super_" + suffix, Email: superEmail, PasswordHash: pw, Role: domain.RoleAdmin, CreatedAt: time.Now()}))
	must(t, store.CreateUser(ctx, domain.User{ID: "usr_rq_admin_" + suffix, Email: adminEmail, PasswordHash: pw, Role: domain.RoleAdmin, CreatedAt: time.Now()}))

	failed := "https://www.instagram.com/reel/rqfail" + suffix + "/"
	queued := "https://www.instagram.com/reel/rqqueue" + suffix + "/"
	working := "https://www.instagram.com/reel/rqwork" + suffix + "/"
	_, err := store.Pool.Exec(ctx, `
		INSERT INTO link_extractions (canonical_url, platform, status, error, error_detail, attempts, video_bytes, video_secs, processing_ms)
		VALUES ($1, 'instagram', 'failed', 'We couldn''t open this link.', 'yt-dlp metadata: login required', 3, 1048576, 42, 9000),
		       ($2, 'instagram', 'pending', '', '', 0, 0, 0, 0),
		       ($3, 'instagram', 'processing', '', '', 1, 0, 0, 0)`, failed, queued, working)
	must(t, err)
	_, err = store.Pool.Exec(ctx, `DELETE FROM platform_settings WHERE key = 'inspiration_daily_limit'`)
	must(t, err)
	t.Cleanup(func() {
		bg := context.Background()
		_, _ = store.Pool.Exec(bg, `DELETE FROM link_extractions WHERE canonical_url = ANY($1)`, []string{failed, queued, working})
		_, _ = store.Pool.Exec(bg, `DELETE FROM platform_settings WHERE key = 'inspiration_daily_limit'`)
		_, _ = store.Pool.Exec(bg, `DELETE FROM reel_cookie_health WHERE platform = 'instagram'`)
		_, _ = store.Pool.Exec(bg, `DELETE FROM admin_audit_log WHERE target_type IN ('link_extraction', 'setting') AND target_id LIKE '%rq%' OR target_id = 'inspiration_daily_limit'`)
		_, _ = store.Pool.Exec(bg, `DELETE FROM users WHERE id LIKE 'usr_rq_%'`)
	})

	cfg := config.Config{CORSOrigins: []string{"http://localhost:3000"}, TOTPEncryptionKey: make([]byte, 32),
		SuperAdminEmails: []string{superEmail}, InspirationDailyLimit: 20}
	hs := httptest.NewServer(httpapi.New(store, auth.NewTokens("test-secret-"+t.Name()), cfg).Router(cfg))
	t.Cleanup(hs.Close)
	superTok := loginAs(t, hs, superEmail, "testpass123")
	adminTok := loginAs(t, hs, adminEmail, "testpass123")

	if code := doReqJSON(t, hs, http.MethodGet, "/admin/system/reels", adminTok, nil, nil); code != http.StatusForbidden {
		t.Fatalf("admin without jobs.view: want 403, got %d", code)
	}
	if code := doReqJSON(t, hs, http.MethodPost, "/admin/system/reels/retry", adminTok, map[string]string{"url": failed}, nil); code != http.StatusForbidden {
		t.Fatalf("admin without jobs.manage: want 403, got %d", code)
	}

	type queueResp struct {
		Status string                   `json:"status"`
		Counts []map[string]any         `json:"counts"`
		Items  []postgres.ReelQueueItem `json:"items"`
		Daily  struct {
			Limit, Default, Max int
			Overridden          bool
		} `json:"dailyLimit"`
	}
	var q queueResp
	if code := doReqJSON(t, hs, http.MethodGet, "/admin/system/reels", superTok, nil, &q); code != http.StatusOK {
		t.Fatalf("queue: %d", code)
	}
	if q.Status != "failed" {
		t.Errorf("default status = %q, want failed", q.Status)
	}
	var got *postgres.ReelQueueItem
	for i := range q.Items {
		if q.Items[i].URL == failed {
			got = &q.Items[i]
		}
	}
	if got == nil {
		t.Fatal("failed link missing from the failed list")
	}
	if got.ErrorDetail != "yt-dlp metadata: login required" || got.VideoBytes != 1048576 || got.ProcessingMs != 9000 || got.Attempts != 3 {
		t.Errorf("failed item = %+v", *got)
	}
	if q.Daily.Limit != 20 || q.Daily.Default != 20 || q.Daily.Overridden {
		t.Errorf("daily limit = %+v, want 20 default", q.Daily)
	}
	if code := doReqJSON(t, hs, http.MethodGet, "/admin/system/reels?status=bogus", superTok, nil, nil); code != http.StatusBadRequest {
		t.Errorf("bad status: want 400, got %d", code)
	}
	q = queueResp{}
	doReqJSON(t, hs, http.MethodGet, "/admin/system/reels?status=processing&limit=500", superTok, nil, &q)
	found := false
	for _, it := range q.Items {
		found = found || it.URL == working
	}
	if !found {
		t.Error("working link missing from the processing list")
	}

	// Retry: a failed link starts over; a running one can't be retried.
	if code := doReqJSON(t, hs, http.MethodPost, "/admin/system/reels/retry", superTok, map[string]string{"url": working}, nil); code != http.StatusConflict {
		t.Errorf("retry running link: want 409, got %d", code)
	}
	if code := doReqJSON(t, hs, http.MethodPost, "/admin/system/reels/retry", superTok, map[string]string{"url": "https://nope/" + suffix}, nil); code != http.StatusNotFound {
		t.Errorf("retry unknown link: want 404, got %d", code)
	}
	if code := doReqJSON(t, hs, http.MethodPost, "/admin/system/reels/retry", superTok, map[string]string{"url": failed}, nil); code != http.StatusOK {
		t.Fatalf("retry failed link: want 200, got %d", code)
	}
	var status, errMsg, detail string
	var attempts int
	must(t, store.Pool.QueryRow(ctx, `SELECT status, error, error_detail, attempts FROM link_extractions WHERE canonical_url=$1`, failed).Scan(&status, &errMsg, &detail, &attempts))
	if status != "pending" || errMsg != "" || detail != "" || attempts != 0 {
		t.Errorf("after retry: status=%s error=%q detail=%q attempts=%d", status, errMsg, detail, attempts)
	}

	// Fail: a queued link is given up on, with a message travellers see.
	if code := doReqJSON(t, hs, http.MethodPost, "/admin/system/reels/fail", superTok, map[string]string{"url": queued}, nil); code != http.StatusOK {
		t.Fatalf("fail queued link: want 200, got %d", code)
	}
	must(t, store.Pool.QueryRow(ctx, `SELECT status, error, error_detail FROM link_extractions WHERE canonical_url=$1`, queued).Scan(&status, &errMsg, &detail))
	if status != "failed" || errMsg == "" || detail == "" {
		t.Errorf("after fail: status=%s error=%q detail=%q", status, errMsg, detail)
	}
	if code := doReqJSON(t, hs, http.MethodPost, "/admin/system/reels/fail", superTok, map[string]string{"url": queued}, nil); code != http.StatusConflict {
		t.Errorf("fail an already failed link: want 409, got %d", code)
	}
	var audits int
	must(t, store.Pool.QueryRow(ctx, `SELECT count(*) FROM admin_audit_log WHERE action IN ('reels.retry','reels.fail') AND target_id = ANY($1)`, []string{failed, queued}).Scan(&audits))
	if audits != 2 {
		t.Errorf("audit rows = %d, want 2", audits)
	}

	// Daily limit: set, bounded, cleared.
	var daily map[string]any
	if code := doReqJSON(t, hs, http.MethodPut, "/admin/system/reels/daily-limit", superTok, map[string]int{"limit": 5}, &daily); code != http.StatusOK {
		t.Fatalf("set daily limit: %d", code)
	}
	if daily["limit"] != float64(5) || daily["overridden"] != true {
		t.Errorf("after set: %+v", daily)
	}
	if code := doReqJSON(t, hs, http.MethodPut, "/admin/system/reels/daily-limit", superTok, map[string]int{"limit": 100000}, nil); code != http.StatusBadRequest {
		t.Errorf("over max: want 400, got %d", code)
	}
	if code := doReqJSON(t, hs, http.MethodPut, "/admin/system/reels/daily-limit", superTok, map[string]any{"limit": nil}, &daily); code != http.StatusOK {
		t.Fatalf("clear daily limit: %d", code)
	}
	if daily["limit"] != float64(20) || daily["overridden"] != false {
		t.Errorf("after clear: %+v", daily)
	}

	// A dead cookie check shows as a job-health problem.
	_, err = store.SaveReelCookieHealth(ctx, postgres.ReelCookieHealth{Platform: "instagram", State: "dead", Detail: "The cookies file has no Instagram sessionid cookie."})
	must(t, err)
	var rep struct {
		Problems []struct{ Code, Detail string } `json:"problems"`
	}
	if code := doReqJSON(t, hs, http.MethodGet, "/admin/system/jobs", superTok, nil, &rep); code != http.StatusOK {
		t.Fatalf("job health: %d", code)
	}
	found = false
	for _, p := range rep.Problems {
		found = found || p.Code == "reel_cookies_dead"
	}
	if !found {
		t.Errorf("dead cookies not reported: %+v", rep.Problems)
	}
	// state_since stays put while the state doesn't change.
	first, _ := store.ReelCookieHealth(ctx, "instagram")
	time.Sleep(10 * time.Millisecond)
	second, err := store.SaveReelCookieHealth(ctx, postgres.ReelCookieHealth{Platform: "instagram", State: "dead", Detail: "still"})
	must(t, err)
	if !second.StateSince.Equal(first.StateSince) {
		t.Errorf("state_since moved without a state change: %v -> %v", first.StateSince, second.StateSince)
	}
}
