package httpapi_test

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/spotto/server/internal/auth"
	"github.com/spotto/server/internal/config"
	"github.com/spotto/server/internal/domain"
	httpapi "github.com/spotto/server/internal/http"
)

// Admins see failed jobs (without their arguments), scheduled task runs
// and reel extraction failures; they can retry a job that gave up. The
// public check reports problem codes only.
func TestAdminJobHealth(t *testing.T) {
	store := mustConnect(t)
	t.Cleanup(store.Close)
	ctx := context.Background()
	suffix := fmt.Sprint(time.Now().UnixNano())

	pw, _ := auth.HashPassword("testpass123")
	superEmail := "super-" + suffix + "@jhtest.dev"
	adminEmail := "admin-" + suffix + "@jhtest.dev"
	must(t, store.CreateUser(ctx, domain.User{ID: "usr_jh_super_" + suffix, Email: superEmail, PasswordHash: pw, Role: domain.RoleAdmin, CreatedAt: time.Now()}))
	must(t, store.CreateUser(ctx, domain.User{ID: "usr_jh_admin_" + suffix, Email: adminEmail, PasswordHash: pw, Role: domain.RoleAdmin, CreatedAt: time.Now()}))

	var discardedID, completedID int64
	must(t, store.Pool.QueryRow(ctx, `
		INSERT INTO river_job (state, attempt, max_attempts, attempted_at, finalized_at, args, kind, queue, errors)
		VALUES ('discarded', 8, 8, now(), now(), $1, 'email.send', 'default',
		        ARRAY[jsonb_build_object('at', now(), 'attempt', 8, 'error', 'smtp: connection refused', 'trace', '')])
		RETURNING id`, `{"to":"x@jhtest.dev","html":"secret-reset-link-`+suffix+`"}`).Scan(&discardedID))
	must(t, store.Pool.QueryRow(ctx, `
		INSERT INTO river_job (state, attempt, max_attempts, attempted_at, finalized_at, args, kind, queue)
		VALUES ('completed', 1, 8, now(), now(), '{}', 'push.user', 'default') RETURNING id`).Scan(&completedID))
	reel := "https://www.instagram.com/reel/jhtest" + suffix
	_, err := store.Pool.Exec(ctx, `
		INSERT INTO link_extractions (canonical_url, platform, status, error, attempts)
		VALUES ($1, 'instagram', 'failed', 'video download: 403', 3)`, reel)
	must(t, err)
	must(t, store.RecordScheduledTaskRun(ctx, "housekeeping", time.Now(), time.Second, fmt.Errorf("prune: boom")))
	must(t, store.RecordScheduledTaskRun(ctx, "housekeeping", time.Now(), time.Second, fmt.Errorf("prune: boom")))
	t.Cleanup(func() {
		bg := context.Background()
		_, _ = store.Pool.Exec(bg, `DELETE FROM river_job WHERE id = ANY($1)`, []int64{discardedID, completedID})
		_, _ = store.Pool.Exec(bg, `DELETE FROM link_extractions WHERE canonical_url = $1`, reel)
		_, _ = store.Pool.Exec(bg, `DELETE FROM scheduled_task_runs WHERE task = 'housekeeping'`)
		_, _ = store.Pool.Exec(bg, `DELETE FROM admin_audit_log WHERE target_type IN ('job', 'scheduled_task')`)
		_, _ = store.Pool.Exec(bg, `DELETE FROM users WHERE id LIKE 'usr_jh_%'`)
	})

	cfg := config.Config{CORSOrigins: []string{"http://localhost:3000"}, TOTPEncryptionKey: make([]byte, 32),
		SuperAdminEmails: []string{superEmail}}
	hs := httptest.NewServer(httpapi.New(store, auth.NewTokens("test-secret-"+t.Name()), cfg).Router(cfg))
	t.Cleanup(hs.Close)
	superTok := loginAs(t, hs, superEmail, "testpass123")
	adminTok := loginAs(t, hs, adminEmail, "testpass123")

	if code := doReqJSON(t, hs, http.MethodGet, "/admin/system/jobs", adminTok, nil, nil); code != http.StatusForbidden {
		t.Fatalf("admin without jobs.view: want 403, got %d", code)
	}

	resp, err := http.NewRequest(http.MethodGet, hs.URL+"/admin/system/jobs", nil)
	must(t, err)
	resp.Header.Set("Authorization", "Bearer "+superTok)
	res, err := http.DefaultClient.Do(resp)
	must(t, err)
	raw, _ := io.ReadAll(res.Body)
	res.Body.Close()
	if res.StatusCode != http.StatusOK {
		t.Fatalf("job health: status %d: %s", res.StatusCode, raw)
	}
	if strings.Contains(string(raw), "secret-reset-link") {
		t.Fatal("job health leaks job arguments")
	}
	var rep struct {
		Queue struct {
			Problems []struct {
				ID        int64  `json:"id"`
				LastError string `json:"lastError"`
			} `json:"problems"`
		} `json:"queue"`
		Scheduled []struct {
			Task          string `json:"task"`
			FailuresInRow int    `json:"failuresInRow"`
			LastError     string `json:"lastError"`
		} `json:"scheduled"`
		Extraction struct {
			RecentFailed []struct {
				URL   string `json:"url"`
				Error string `json:"error"`
			} `json:"recentFailed"`
		} `json:"extraction"`
	}
	must(t, json.Unmarshal(raw, &rep))
	found := false
	for _, p := range rep.Queue.Problems {
		if p.ID == discardedID {
			found = p.LastError == "smtp: connection refused"
		}
	}
	if !found {
		t.Error("discarded email job missing from problems, or without its error")
	}
	found = false
	for _, sc := range rep.Scheduled {
		if sc.Task == "housekeeping" {
			found = sc.FailuresInRow == 2 && sc.LastError == "prune: boom"
		}
	}
	if !found {
		t.Errorf("housekeeping run not reported with 2 failures in a row: %+v", rep.Scheduled)
	}
	found = false
	for _, f := range rep.Extraction.RecentFailed {
		if f.URL == reel {
			found = f.Error == "video download: 403"
		}
	}
	if !found {
		t.Error("failed reel extraction missing")
	}

	// Retry: a discarded job goes back to the queue; a completed one can't.
	if code := doReqJSON(t, hs, http.MethodPost, fmt.Sprintf("/admin/system/jobs/%d/retry", completedID), superTok, nil, nil); code != http.StatusConflict {
		t.Errorf("retry completed job: want 409, got %d", code)
	}
	if code := doReqJSON(t, hs, http.MethodPost, fmt.Sprintf("/admin/system/jobs/%d/retry", discardedID), superTok, nil, nil); code != http.StatusOK {
		t.Fatalf("retry discarded job: want 200, got %d", code)
	}
	var state string
	must(t, store.Pool.QueryRow(ctx, `SELECT state::text FROM river_job WHERE id = $1`, discardedID).Scan(&state))
	if state != "available" {
		t.Errorf("retried job is %s, want available", state)
	}
	if code := doReqJSON(t, hs, http.MethodPost, "/admin/system/scheduled/nosuchtask/run", superTok, nil, nil); code != http.StatusNotFound {
		t.Errorf("run unknown task: want 404, got %d", code)
	}

	// Public check: unhealthy here (no worker runs in tests), codes only.
	res, err = http.Get(hs.URL + "/readyz/jobs")
	must(t, err)
	raw, _ = io.ReadAll(res.Body)
	res.Body.Close()
	if res.StatusCode != http.StatusServiceUnavailable || !strings.Contains(string(raw), "worker_down") {
		t.Errorf("readyz/jobs: %d %s, want 503 with worker_down", res.StatusCode, raw)
	}
	if strings.Contains(string(raw), "smtp") || strings.Contains(string(raw), "instagram") {
		t.Errorf("readyz/jobs shows details: %s", raw)
	}
}
