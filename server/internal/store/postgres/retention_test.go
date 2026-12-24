package postgres

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"testing"
	"time"
)

func TestMediaRefsIn(t *testing.T) {
	text := `{"cover":"/media/raw/vendor/v1/m_a.jpg","gallery":["/media/raw/vendor/v1/m_b.png?sig=x&exp=1"]}` +
		` ![pic](/media/raw/content/c1/img.webp) and https://spotto-images.threelogiq.com/place/p1/old.jpg, done`
	got := MediaRefsIn(text)
	want := []string{"vendor/v1/m_a.jpg", "vendor/v1/m_b.png", "content/c1/img.webp", "place/p1/old.jpg"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("refs = %q, want %q", got, want)
	}
	if MediaRefsIn("no media here /media/other") != nil {
		t.Fatal("found a ref where there is none")
	}
}

func TestPruneBeforeUnknownTable(t *testing.T) {
	s := &Store{}
	if _, err := s.PruneBefore(context.Background(), "users", time.Now(), 10); err == nil {
		t.Fatal("pruned a table with no rule")
	}
}

// Expired and signed-out sessions past the cutoff go, in batches; live
// ones and recently ended ones stay.
func TestPruneBeforeSessions(t *testing.T) {
	s := testStore(t)
	ctx := context.Background()
	sfx := fmt.Sprint(time.Now().UnixNano())
	uid := "usr_ret_" + sfx
	if _, err := s.Pool.Exec(ctx, `INSERT INTO users (id, email, role, password_hash, name) VALUES ($1, $2, 'traveller', '', 'Ret')`, uid, uid+"@ret.test"); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = s.Pool.Exec(context.Background(), `DELETE FROM users WHERE id = $1`, uid) })
	now := time.Now()
	add := func(label string, expires time.Time, revoked *time.Time) {
		if _, err := s.Pool.Exec(ctx, `INSERT INTO user_sessions (id, user_id, refresh_hash, client, expires_at, revoked_at)
			VALUES ($1, $2, $3, 'app', $4, $5)`, "ses_"+label+sfx, uid, "h_"+label+sfx, expires, revoked); err != nil {
			t.Fatal(err)
		}
	}
	old := now.Add(-40 * 24 * time.Hour)
	recent := now.Add(-2 * 24 * time.Hour)
	add("live", now.Add(24*time.Hour), nil)
	add("expiredOld1", old, nil)
	add("expiredOld2", old, nil)
	add("expiredOld3", old, nil)
	add("expiredRecent", recent, nil)
	add("revokedOld", now.Add(24*time.Hour), &old)
	add("revokedRecent", now.Add(24*time.Hour), &recent)

	n, err := s.PruneBefore(ctx, "user_sessions", now.Add(-30*24*time.Hour), 2) // several batches
	if err != nil {
		t.Fatal(err)
	}
	var left []string
	rows, err := s.Pool.Query(ctx, `SELECT id FROM user_sessions WHERE user_id = $1 ORDER BY id`, uid)
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var id string
		_ = rows.Scan(&id)
		left = append(left, id)
	}
	rows.Close()
	want := []string{"ses_expiredRecent" + sfx, "ses_live" + sfx, "ses_revokedRecent" + sfx}
	if n < 4 || !reflect.DeepEqual(left, want) {
		t.Fatalf("deleted %d, left %q, want %q", n, left, want)
	}
}

// Finished extractions nobody saved go; saved and queued ones stay.
func TestPruneBeforeLinkExtractions(t *testing.T) {
	s := testStore(t)
	ctx := context.Background()
	sfx := fmt.Sprint(time.Now().UnixNano())
	uid := "usr_retl_" + sfx
	if _, err := s.Pool.Exec(ctx, `INSERT INTO users (id, email, role, password_hash, name) VALUES ($1, $2, 'traveller', '', 'Ret')`, uid, uid+"@ret.test"); err != nil {
		t.Fatal(err)
	}
	urls := map[string]string{}
	for _, label := range []string{"doneUnsaved", "doneSaved", "pendingOld", "doneRecent"} {
		urls[label] = "https://www.instagram.com/reel/ret" + label + sfx
	}
	t.Cleanup(func() {
		bg := context.Background()
		_, _ = s.Pool.Exec(bg, `DELETE FROM inspiration_links WHERE user_id = $1`, uid)
		_, _ = s.Pool.Exec(bg, `DELETE FROM link_extractions WHERE canonical_url LIKE '%' || $1`, sfx)
		_, _ = s.Pool.Exec(bg, `DELETE FROM users WHERE id = $1`, uid)
	})
	ins := func(label, status string, age time.Duration) {
		if _, err := s.Pool.Exec(ctx, `INSERT INTO link_extractions (canonical_url, platform, status, updated_at)
			VALUES ($1, 'instagram', $2, now() - $3::interval)`, urls[label], status, fmt.Sprintf("%d hours", int(age.Hours()))); err != nil {
			t.Fatal(err)
		}
	}
	ins("doneUnsaved", "done", 100*24*time.Hour)
	ins("doneSaved", "done", 100*24*time.Hour)
	ins("pendingOld", "pending", 100*24*time.Hour)
	ins("doneRecent", "done", 24*time.Hour)
	if _, err := s.Pool.Exec(ctx, `INSERT INTO inspiration_links (id, user_id, url, canonical_url) VALUES ($1, $2, $3, $3)`,
		"il_ret_"+sfx, uid, urls["doneSaved"]); err != nil {
		t.Fatal(err)
	}
	if _, err := s.PruneBefore(ctx, "link_extractions", time.Now().Add(-90*24*time.Hour), 100); err != nil {
		t.Fatal(err)
	}
	for label, want := range map[string]bool{"doneUnsaved": false, "doneSaved": true, "pendingOld": true, "doneRecent": true} {
		var n int
		_ = s.Pool.QueryRow(ctx, `SELECT count(*) FROM link_extractions WHERE canonical_url = $1`, urls[label]).Scan(&n)
		if (n == 1) != want {
			t.Errorf("%s kept = %v, want %v", label, n == 1, want)
		}
	}
}

// Old days of spot activity become daily counts and the raw rows go;
// days inside the keep period are untouched.
func TestRollupPlaceEvents(t *testing.T) {
	s := testStore(t)
	ctx := context.Background()
	place := "plc_ret_" + fmt.Sprint(time.Now().UnixNano())
	t.Cleanup(func() {
		bg := context.Background()
		_, _ = s.Pool.Exec(bg, `DELETE FROM place_events WHERE place_id = $1`, place)
		_, _ = s.Pool.Exec(bg, `DELETE FROM place_event_daily WHERE place_id = $1`, place)
	})
	colombo, _ := time.LoadLocation("Asia/Colombo")
	day1 := time.Date(2020, 3, 1, 0, 0, 0, 0, colombo)
	ins := func(at time.Time, kind, actor string, counted bool) {
		if _, err := s.Pool.Exec(ctx, `INSERT INTO place_events (place_id, kind, source, created_at, actor_key, counted)
			VALUES ($1, $2, 'map', $3, NULLIF($4, ''), $5)`, place, kind, at, actor, counted); err != nil {
			t.Fatal(err)
		}
	}
	// Day 1 (Sri Lanka): 00:10 local is still 2020-02-29 in UTC.
	ins(day1.Add(10*time.Minute), "profile_view", "a", true)
	ins(day1.Add(11*time.Minute), "profile_view", "a", false) // repeat tap
	ins(day1.Add(5*time.Hour), "profile_view", "b", true)
	ins(day1.Add(6*time.Hour), "call", "", true)
	ins(day1.Add(25*time.Hour), "profile_view", "a", true) // day 2
	recent := time.Now().Add(-time.Hour)
	ins(recent, "profile_view", "c", true)

	cutoff := time.Date(2020, 3, 3, 0, 0, 0, 0, time.UTC)
	res, err := s.RollupPlaceEvents(ctx, cutoff, 1)
	if err != nil {
		t.Fatal(err)
	}
	// Other tests' old rows may share the database, so only check ours.
	type row struct {
		day             string
		kind            string
		events, counted int
		actors          int
	}
	read := func() []row {
		rows, err := s.Pool.Query(ctx, `SELECT to_char(day, 'YYYY-MM-DD'), kind, events, counted, unique_actors
			FROM place_event_daily WHERE place_id = $1 ORDER BY day, kind`, place)
		if err != nil {
			t.Fatal(err)
		}
		defer rows.Close()
		var out []row
		for rows.Next() {
			var r row
			_ = rows.Scan(&r.day, &r.kind, &r.events, &r.counted, &r.actors)
			out = append(out, r)
		}
		return out
	}
	if res.Days != 1 {
		t.Fatalf("days = %d, want 1 (maxDays)", res.Days)
	}
	for res.More {
		if res, err = s.RollupPlaceEvents(ctx, cutoff, 10); err != nil {
			t.Fatal(err)
		}
	}
	want := []row{
		{"2020-03-01", "call", 1, 1, 0},
		{"2020-03-01", "profile_view", 3, 2, 2},
		{"2020-03-02", "profile_view", 1, 1, 1},
	}
	if got := read(); !reflect.DeepEqual(got, want) {
		t.Fatalf("rollup = %+v, want %+v", got, want)
	}
	var left int
	_ = s.Pool.QueryRow(ctx, `SELECT count(*) FROM place_events WHERE place_id = $1`, place).Scan(&left)
	if left != 1 {
		t.Fatalf("raw rows left = %d, want 1 (the recent one)", left)
	}
}

func TestRollupAIUsage(t *testing.T) {
	s := testStore(t)
	ctx := context.Background()
	feature := "ret_test_" + fmt.Sprint(time.Now().UnixNano())
	t.Cleanup(func() {
		bg := context.Background()
		_, _ = s.Pool.Exec(bg, `DELETE FROM ai_usage_events WHERE feature = $1`, feature)
		_, _ = s.Pool.Exec(bg, `DELETE FROM ai_usage_daily WHERE feature = $1`, feature)
	})
	pacific, _ := time.LoadLocation("America/Los_Angeles")
	at := time.Date(2020, 5, 1, 23, 0, 0, 0, pacific) // already May 2 in UTC
	for i, status := range []string{"ok", "ok", "error"} {
		if _, err := s.Pool.Exec(ctx, `INSERT INTO ai_usage_events (feature, kind, model, status, input_tokens, output_tokens, items, created_at)
			VALUES ($1, 'chat', 'm', $2, 10, 5, 1, $3)`, feature, status, at.Add(time.Duration(i)*time.Minute)); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.RollupAIUsage(ctx, time.Date(2020, 6, 1, 0, 0, 0, 0, time.UTC), 100); err != nil {
		t.Fatal(err)
	}
	var day string
	var requests int
	var in int64
	if err := s.Pool.QueryRow(ctx, `SELECT to_char(day, 'YYYY-MM-DD'), requests, input_tokens FROM ai_usage_daily
		WHERE feature = $1 AND status = 'ok'`, feature).Scan(&day, &requests, &in); err != nil {
		t.Fatal(err)
	}
	if day != "2020-05-01" || requests != 2 || in != 20 {
		t.Fatalf("ok row = %s %d %d, want 2020-05-01 2 20", day, requests, in)
	}
	var left int
	_ = s.Pool.QueryRow(ctx, `SELECT count(*) FROM ai_usage_events WHERE feature = $1`, feature).Scan(&left)
	if left != 0 {
		t.Fatalf("raw rows left = %d", left)
	}
}

func TestRecordRetentionRun(t *testing.T) {
	s := testStore(t)
	ctx := context.Background()
	policy := "ret_test_" + fmt.Sprint(time.Now().UnixNano())
	t.Cleanup(func() {
		_, _ = s.Pool.Exec(context.Background(), `DELETE FROM data_retention_runs WHERE policy = $1`, policy)
	})
	now := time.Now().Truncate(time.Second)
	if err := s.RecordRetentionRun(ctx, policy, now, 5, nil); err != nil {
		t.Fatal(err)
	}
	if err := s.RecordRetentionRun(ctx, policy, now.Add(time.Hour), 3, errors.New("boom")); err != nil {
		t.Fatal(err)
	}
	runs, err := s.RetentionRuns(ctx)
	if err != nil {
		t.Fatal(err)
	}
	r := runs[policy]
	if r.LastDeleted != 3 || r.TotalDeleted != 8 || r.LastError != "boom" || !r.LastRunAt.Equal(now.Add(time.Hour)) {
		t.Fatalf("run = %+v", r)
	}
}

// Keys in key columns and paths inside text and JSON both count as
// referenced.
func TestReferencedMediaKeys(t *testing.T) {
	s := testStore(t)
	ctx := context.Background()
	sfx := fmt.Sprint(time.Now().UnixNano())
	uid := "usr_retm_" + sfx
	key := "user/" + uid + "/m_" + sfx + ".jpg"
	thumb := "user/" + uid + "/m_" + sfx + "_thumb.jpg"
	avatar := "user/" + uid + "/avatar_" + sfx + ".png"
	if _, err := s.Pool.Exec(ctx, `INSERT INTO users (id, email, role, avatar_url, password_hash, name) VALUES ($1, $2, 'traveller', $3, '', 'Ret')`,
		uid, uid+"@ret.test", "/media/raw/"+avatar); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Pool.Exec(ctx, `INSERT INTO media (id, owner_type, owner_id, kind, role, object_key, url, content_type, uploaded_by, thumb_key)
		VALUES ($1, 'user', $2, 'image', 'gallery', $3, $4, 'image/jpeg', $2, $5)`,
		"m_ret_"+sfx, uid, key, "/media/raw/"+key, thumb); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		bg := context.Background()
		_, _ = s.Pool.Exec(bg, `DELETE FROM media WHERE owner_id = $1`, uid)
		_, _ = s.Pool.Exec(bg, `DELETE FROM users WHERE id = $1`, uid)
	})
	refs, err := s.ReferencedMediaKeys(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, k := range []string{key, thumb, avatar} {
		if _, ok := refs[k]; !ok {
			t.Errorf("%s not found as referenced", k)
		}
	}
	if _, ok := refs["user/"+uid+"/never.jpg"]; ok {
		t.Error("unknown key reported as referenced")
	}
}

func TestR2OrphanReportRoundTrip(t *testing.T) {
	s := testStore(t)
	ctx := context.Background()
	// A start far in the future makes ours the newest in a shared database.
	started := time.Now().Add(24 * 365 * time.Hour).Truncate(time.Second)
	in := R2OrphanReport{StartedAt: started, Status: "ok", Objects: 10, Bytes: 1000, Referenced: 7, TooNew: 1,
		Orphans: 2, OrphanBytes: 300,
		ByPrefix: []R2PrefixCount{{Prefix: "vendor/", Count: 2, Bytes: 300}},
		Sample:   []R2OrphanObject{{Key: "vendor/x.jpg", Bytes: 200, Modified: started.Add(-time.Hour).UTC()}}}
	id, err := s.SaveR2OrphanReport(ctx, in)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = s.Pool.Exec(context.Background(), `DELETE FROM r2_orphan_reports WHERE id = $1`, id) })
	got, err := s.LatestR2OrphanReport(ctx)
	if err != nil || got == nil {
		t.Fatalf("latest = %v, %v", got, err)
	}
	if got.ID != id || got.Orphans != 2 || len(got.ByPrefix) != 1 || got.Sample[0].Key != "vendor/x.jpg" || !got.Sample[0].Modified.Equal(in.Sample[0].Modified) {
		t.Fatalf("latest = %+v", got)
	}
}

// Every rule's SQL runs against the real schema (a cutoff in 1971 deletes
// nothing).
func TestRetentionRulesRun(t *testing.T) {
	s := testStore(t)
	ctx := context.Background()
	for table := range retentionSelect {
		if _, err := s.PruneBefore(ctx, table, time.Date(1971, 1, 1, 0, 0, 0, 0, time.UTC), 10); err != nil {
			t.Errorf("%s: %v", table, err)
		}
	}
}
