package httpapi_test

// Audio guide transcripts: uploading audio queues one with its River job,
// the job's store steps move it through working to done (or failed; the
// job itself is tested in transcript_job_test.go), and publishers/admins
// review and correct it; travellers get the finished transcript, and
// search matches its words. Real Postgres like content_test.go, with the
// stub R2 from media_test.go.

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/spotto/server/internal/auth"
	"github.com/spotto/server/internal/config"
	"github.com/spotto/server/internal/domain"
	httpapi "github.com/spotto/server/internal/http"
	"github.com/spotto/server/internal/store/postgres"
)

func purgeTranscriptTestData(store *postgres.Store) {
	ctx := context.Background()
	store.Pool.Exec(ctx, `DELETE FROM river_job WHERE kind='transcript.audio' AND args->>'content_id' IN
		(SELECT id FROM content_items WHERE author_id LIKE 'usr_trn_%')`)
	store.Pool.Exec(ctx, `DELETE FROM content_items WHERE author_id LIKE 'usr_trn_%'`)
	store.Pool.Exec(ctx, `DELETE FROM media WHERE owner_type='content' AND uploaded_by LIKE 'usr_trn_%'`)
	store.Pool.Exec(ctx, `DELETE FROM admin_audit_log WHERE actor_id LIKE 'usr_trn_%'`)
	store.Pool.Exec(ctx, `DELETE FROM users WHERE id LIKE 'usr_trn_%'`)
}

func transcriptTestServer(t *testing.T, store *postgres.Store, geminiKey string) *httptest.Server {
	t.Helper()
	cfg := config.Config{CORSOrigins: []string{"http://localhost:3000"}, TOTPEncryptionKey: make([]byte, 32), GeminiAPIKey: geminiKey}
	s := httpapi.New(store, auth.NewTokens("test-secret-"+t.Name()), cfg)
	s.Media = &stubUploader{}
	srv := httptest.NewServer(s.Router(cfg))
	t.Cleanup(srv.Close)
	return srv
}

func TestContentTranscripts(t *testing.T) {
	store := mustConnect(t)
	t.Cleanup(store.Close)
	ctx := context.Background()
	purgeTranscriptTestData(store)
	t.Cleanup(func() { purgeTranscriptTestData(store) })

	pw, _ := auth.HashPassword("testpass123")
	for _, u := range []domain.User{
		{ID: "usr_trn_admin", Email: "admin@trntest.dev", Role: domain.RoleAdmin},
		{ID: "usr_trn_pub", Email: "pub@trntest.dev", Role: domain.RoleTraveller},
	} {
		u.PasswordHash, u.CreatedAt = pw, time.Now()
		must(t, store.CreateUser(ctx, u))
	}
	execSQL(t, store, `UPDATE users SET publisher=true WHERE id='usr_trn_pub'`)
	srv := transcriptTestServer(t, store, "test-gemini-key")
	grantAllAdmin(t, store, "usr_trn_admin")
	admin := loginAs(t, srv, "admin@trntest.dev", "testpass123")
	pub := loginAs(t, srv, "pub@trntest.dev", "testpass123")

	call := func(tok, method, path string, body any) (int, map[string]any) {
		t.Helper()
		var out map[string]any
		return doReqJSON(t, srv, method, path, tok, body, &out), out
	}
	want := func(code, wantCode int, what string, out map[string]any) {
		t.Helper()
		if code != wantCode {
			t.Fatalf("%s: got %d, want %d (%v)", what, code, wantCode, out)
		}
	}
	transcript := func(id string) map[string]any {
		t.Helper()
		code, out := call(pub, http.MethodGet, "/studio/content/"+id, nil)
		want(code, http.StatusOK, "studio get", out)
		tr, _ := out["transcript"].(map[string]any)
		return tr
	}
	uploadAudio := func(id string) string {
		t.Helper()
		code, out := call(pub, http.MethodPost, "/media/presign", map[string]any{
			"ownerType": "content", "ownerId": id, "role": "audio", "contentType": "audio/mpeg", "size": 1000,
		})
		want(code, http.StatusOK, "presign", out)
		code, conf := call(pub, http.MethodPost, "/media/confirm", map[string]any{
			"key": out["key"], "ownerType": "content", "ownerId": id, "role": "audio",
		})
		want(code, http.StatusOK, "confirm", conf)
		return conf["id"].(string)
	}

	code, post := call(pub, http.MethodPost, "/studio/content", map[string]any{
		"type": "audio", "title": "Galle Fort walking tour", "summary": "Ramparts at dusk.",
	})
	want(code, http.StatusCreated, "create", post)
	id := post["id"].(string)
	if tr := transcript(id); tr != nil {
		t.Fatalf("transcript before any audio: %v", tr)
	}
	uploadAudio(id)
	if tr := transcript(id); tr == nil || tr["status"] != "queued" {
		t.Fatalf("after upload: %v", tr)
	}
	jobs := func() []string {
		t.Helper()
		var paths []string
		rows, err := store.Pool.Query(ctx, `SELECT args->>'audio_path' FROM river_job
			WHERE kind='transcript.audio' AND args->>'content_id'=$1 ORDER BY id`, id)
		must(t, err)
		defer rows.Close()
		for rows.Next() {
			var p string
			must(t, rows.Scan(&p))
			paths = append(paths, p)
		}
		return paths
	}
	queued := jobs()
	if len(queued) != 1 || !strings.HasPrefix(queued[0], "/media/raw/content/"+id+"/") {
		t.Fatalf("queued jobs: %v", queued)
	}
	audioPath := queued[0]

	// What the job does with the row (transcript_job.go).
	start := func(path string) bool {
		t.Helper()
		ok, err := store.StartTranscript(ctx, id, path)
		must(t, err)
		return ok
	}
	if !start(audioPath) {
		t.Fatal("start: nothing to do")
	}
	if tr := transcript(id); tr["status"] != "working" {
		t.Fatalf("while working: %v", tr["status"])
	}
	if start("/media/raw/content/" + id + "/other.mp3") {
		t.Error("started a job for audio the post doesn't have")
	}

	// A failed try that will be retried goes back to queued with its
	// message; the next try starts it again.
	recorded, err := store.FailTranscript(ctx, id, audioPath, "Gemini is busy.", false)
	must(t, err)
	if tr := transcript(id); !recorded || tr["status"] != "queued" || tr["error"] != "Gemini is busy." {
		t.Fatalf("after a failed try: %v %v", recorded, tr)
	}
	if !start(audioPath) {
		t.Fatal("second try: nothing to do")
	}
	var attempts int
	must(t, store.Pool.QueryRow(ctx, `SELECT attempts FROM content_transcripts WHERE content_id=$1`, id).Scan(&attempts))
	if attempts != 2 {
		t.Errorf("attempts = %d, want 2", attempts)
	}

	segments := []domain.TranscriptSegment{
		{Start: 0, End: 4.2, Text: "Welcome to Galle Fort."},
		{Start: 4.2, End: 9.8, Text: "Walk towards the old lighthouse."},
	}
	stored, err := store.CompleteTranscript(ctx, id, audioPath, "en", 200.5, segments)
	must(t, err)
	if !stored {
		t.Fatal("result not stored")
	}
	tr := transcript(id)
	segs := tr["segments"].([]any)
	if tr["status"] != "done" || tr["language"] != "en" || tr["error"] != nil || len(segs) != 2 ||
		segs[0].(map[string]any)["text"] != "Welcome to Galle Fort." {
		t.Fatalf("done transcript: %v", tr)
	}
	if stored, _ = store.CompleteTranscript(ctx, id, audioPath, "en", 200.5, segments); stored {
		t.Error("stored a repeated result")
	}
	if start(audioPath) {
		t.Error("a duplicate job restarted a finished transcript")
	}

	// Live: travellers get the transcript (without review details) and
	// search finds the spoken words.
	code, out := call(pub, http.MethodPost, "/studio/content/"+id+"/submit", nil)
	want(code, http.StatusOK, "submit", out)
	code, out = call(admin, http.MethodPost, "/admin/content/"+id+"/publish", nil)
	want(code, http.StatusOK, "publish", out)
	code, out = call("", http.MethodGet, "/content/"+id, nil)
	want(code, http.StatusOK, "public detail", out)
	ptr, _ := out["transcript"].(map[string]any)
	if ptr == nil || ptr["status"] != nil || len(ptr["segments"].([]any)) != 2 {
		t.Fatalf("public transcript: %v", out["transcript"])
	}
	var found struct {
		Items []struct {
			ID string `json:"id"`
		} `json:"items"`
	}
	doReqJSON(t, srv, http.MethodGet, "/content?q=old+lighthouse", "", nil, &found)
	if len(found.Items) != 1 || found.Items[0].ID != id {
		t.Errorf("search by spoken words: %v", found.Items)
	}

	// Corrections: locked for the publisher while live, open to admins.
	code, out = call(pub, http.MethodPut, "/studio/content/"+id+"/transcript", map[string]any{"texts": []string{"x", "y"}})
	want(code, http.StatusConflict, "publisher edits a live transcript", out)
	code, out = call(admin, http.MethodPut, "/studio/content/"+id+"/transcript", map[string]any{"texts": []string{"Welcome to Galle Fort!"}})
	want(code, http.StatusConflict, "wrong number of lines", out)
	code, out = call(admin, http.MethodPut, "/studio/content/"+id+"/transcript",
		map[string]any{"texts": []string{"Welcome to Galle Fort!", "Walk towards the lighthouse."}})
	want(code, http.StatusOK, "admin edits", out)
	if etr := out["transcript"].(map[string]any); etr["edited"] != true {
		t.Errorf("edited flag: %v", etr)
	}
	doReqJSON(t, srv, http.MethodGet, "/content?q=old+lighthouse", "", nil, &found)
	if len(found.Items) != 0 {
		t.Errorf("search still matches the old words: %v", found.Items)
	}

	// Run again: back in the queue with a new job, corrections gone.
	execSQL(t, store, `DELETE FROM river_job WHERE kind='transcript.audio' AND args->>'content_id'=$1`, id)
	code, out = call(admin, http.MethodPost, "/studio/content/"+id+"/transcript/retry", nil)
	want(code, http.StatusOK, "retry", out)
	if rtr := out["transcript"].(map[string]any); rtr["status"] != "queued" || len(rtr["segments"].([]any)) != 0 {
		t.Fatalf("after retry: %v", rtr)
	}
	if j := jobs(); len(j) != 1 || j[0] != audioPath {
		t.Errorf("jobs after retry: %v", j)
	}

	// New audio while a job runs: the old job's result is ignored and the
	// new audio gets a job of its own.
	if !start(audioPath) {
		t.Fatal("start for the retry")
	}
	code, out = call(admin, http.MethodPost, "/admin/content/"+id+"/unpublish", nil)
	want(code, http.StatusOK, "unpublish", out)
	newMedia := uploadAudio(id)
	if stored, _ = store.CompleteTranscript(ctx, id, audioPath, "en", 1, []domain.TranscriptSegment{{Start: 0, End: 1, Text: "stale"}}); stored {
		t.Error("stored a result for replaced audio")
	}
	if tr := transcript(id); tr["status"] != "queued" {
		t.Errorf("after new audio: %v", tr)
	}
	j := jobs()
	if len(j) != 2 || j[1] == audioPath {
		t.Fatalf("jobs after new audio: %v", j)
	}
	newPath := j[1]

	// A final failure marks it failed; a stale job can't record one.
	if recorded, _ = store.FailTranscript(ctx, id, newPath, "x", true); recorded {
		t.Error("recorded a failure for a transcript nobody is working on")
	}
	start(newPath)
	if recorded, _ = store.FailTranscript(ctx, id, newPath, "This recording isn't an MP3, AAC or M4A file.", true); !recorded {
		t.Error("final failure not recorded")
	}
	if tr := transcript(id); tr["status"] != "failed" || tr["error"] == "" {
		t.Errorf("after a final failure: %v", tr)
	}

	// The backfill finds rows left waiting (a lost job, or one the old
	// transcriber service left behind) and gives up on rows tried too often.
	execSQL(t, store, `UPDATE content_transcripts SET status='working', attempts=1, updated_at=now()-interval '2 hours' WHERE content_id=$1`, id)
	waiting, err := store.WaitingTranscripts(ctx, time.Now().Add(-time.Hour), 8, 100)
	must(t, err)
	if len(waiting) != 1 || waiting[0].ContentID != id || waiting[0].AudioPath != newPath {
		t.Errorf("waiting: %v", waiting)
	}
	execSQL(t, store, `UPDATE content_transcripts SET attempts=8, updated_at=now()-interval '2 hours' WHERE content_id=$1`, id)
	if waiting, _ = store.WaitingTranscripts(ctx, time.Now().Add(-time.Hour), 8, 100); len(waiting) != 0 {
		t.Errorf("waiting after too many tries: %v", waiting)
	}
	if tr := transcript(id); tr["status"] != "failed" {
		t.Errorf("after too many tries: %v", tr)
	}

	// Removing the audio removes its transcript.
	code, out = call(pub, http.MethodDelete, "/media/"+newMedia, nil)
	want(code, http.StatusOK, "delete audio", out)
	if tr := transcript(id); tr != nil {
		t.Errorf("transcript after the audio was deleted: %v", tr)
	}

	// Without a Gemini key, transcripts are off: nothing is queued.
	off := transcriptTestServer(t, store, "")
	pubOff := loginAs(t, off, "pub@trntest.dev", "testpass123")
	var offPost map[string]any
	doReqJSON(t, off, http.MethodPost, "/studio/content", pubOff, map[string]any{"type": "audio", "title": "Off"}, &offPost)
	var pres, conf map[string]any
	doReqJSON(t, off, http.MethodPost, "/media/presign", pubOff, map[string]any{
		"ownerType": "content", "ownerId": offPost["id"], "role": "audio", "contentType": "audio/mpeg", "size": 1000,
	}, &pres)
	doReqJSON(t, off, http.MethodPost, "/media/confirm", pubOff, map[string]any{
		"key": pres["key"], "ownerType": "content", "ownerId": offPost["id"], "role": "audio",
	}, &conf)
	var n int
	store.Pool.QueryRow(ctx, `SELECT count(*) FROM content_transcripts WHERE content_id=$1`, offPost["id"]).Scan(&n)
	if n != 0 {
		t.Errorf("queued with transcripts off: %d", n)
	}
	if code := doReqJSON(t, off, http.MethodPost, "/internal/transcripts/claim", "", nil, nil); code != http.StatusNotFound && code != http.StatusMethodNotAllowed {
		t.Errorf("the old transcriber endpoint still answers: %d", code)
	}
	if code := doReqJSON(t, off, http.MethodPost, "/studio/content/"+offPost["id"].(string)+"/transcript/retry", pubOff, nil, nil); code != http.StatusServiceUnavailable {
		t.Errorf("retry with transcripts off: %d", code)
	}
}
