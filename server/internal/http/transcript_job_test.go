package httpapi

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"sync"
	"testing"

	"github.com/riverqueue/river"
	"github.com/riverqueue/river/rivertype"

	"github.com/spotto/server/internal/bgjobs"
	"github.com/spotto/server/internal/domain"
	"github.com/spotto/server/internal/gemini"
	"github.com/spotto/server/internal/media"
)

// fakeAudioStore serves stored recordings by key.
type fakeAudioStore struct {
	media.Uploader // unused methods panic
	files          map[string][]byte
}

func (f *fakeAudioStore) Get(_ context.Context, key string) (io.ReadCloser, string, error) {
	b, ok := f.files[key]
	if !ok {
		return nil, "", errors.New("NoSuchKey")
	}
	return io.NopCloser(bytes.NewReader(b)), "audio/mpeg", nil
}

// fakeGemini answers each call with one line per request, or an error.
type fakeGemini struct {
	mu       sync.Mutex
	reqs     []gemini.TranscribeRequest
	err      error
	uploaded int
	deleted  int
}

func (f *fakeGemini) Transcribe(_ context.Context, req gemini.TranscribeRequest) (gemini.Transcript, *gemini.Usage, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.reqs = append(f.reqs, req)
	if f.err != nil {
		return gemini.Transcript{}, nil, f.err
	}
	n := len(f.reqs)
	from := 0.0
	if req.To > 0 {
		from = req.From
	}
	return gemini.Transcript{Language: "si", Lines: []gemini.TranscriptLine{
		{Start: from + 0.1, End: from + 0.6, Text: fmt.Sprintf("පේළිය %d", n)},
		{Start: from + 0.6, End: from + 0.6, Text: "  "},
	}}, &gemini.Usage{PromptTokens: 32, CompletionTokens: 5, TotalTokens: 37}, nil
}

func (f *fakeGemini) UploadAudio(context.Context, []byte, string) (string, string, error) {
	f.uploaded++
	return "files/abc", "https://example.invalid/files/abc", nil
}

func (f *fakeGemini) DeleteFile(context.Context, string) { f.deleted++ }

// mp3Frames is n MPEG-1 layer III frames (128 kbit/s, 44.1 kHz, 417 bytes,
// 26.1 ms each) behind an ID3 tag.
func mp3Frames(n int) []byte {
	var b bytes.Buffer
	b.Write([]byte{'I', 'D', '3', 3, 0, 0, 0, 0, 0, 4, 1, 2, 3, 4})
	frame := make([]byte, 417)
	copy(frame, []byte{0xff, 0xfb, 0x90, 0x00})
	for i := 0; i < n; i++ {
		b.Write(frame)
	}
	return b.Bytes()
}

// m4aFile is the smallest MP4 the job reads: ftyp, then moov>mvhd giving
// the duration, then some media data.
func m4aFile(seconds int) []byte {
	box := func(typ string, body []byte) []byte {
		out := make([]byte, 8, 8+len(body))
		size := uint32(8 + len(body))
		out[0], out[1], out[2], out[3] = byte(size>>24), byte(size>>16), byte(size>>8), byte(size)
		copy(out[4:], typ)
		return append(out, body...)
	}
	mvhd := make([]byte, 100)
	be32 := func(at int, v uint32) {
		mvhd[at], mvhd[at+1], mvhd[at+2], mvhd[at+3] = byte(v>>24), byte(v>>16), byte(v>>8), byte(v)
	}
	be32(12, 1000)                 // timescale
	be32(16, uint32(seconds*1000)) // duration
	var b []byte
	b = append(b, box("ftyp", []byte("M4A \x00\x00\x00\x00M4A mp42isom"))...)
	b = append(b, box("moov", box("mvhd", mvhd))...)
	b = append(b, box("mdat", make([]byte, 4096))...)
	return b
}

type transcriptJobFixture struct {
	s     *Server
	gem   *fakeGemini
	files map[string][]byte
	id    string
}

func newTranscriptJobFixture(t *testing.T) *transcriptJobFixture {
	t.Helper()
	store := connectTestStore(t)
	t.Cleanup(store.Close)
	newInsertOnlyClient(store)
	id := newID("cnt_trnjob")
	ctx := context.Background()
	cleanup := func() {
		_, _ = store.Pool.Exec(ctx, `DELETE FROM river_job WHERE kind='transcript.audio' AND args->>'content_id'=$1`, id)
		_, _ = store.Pool.Exec(ctx, `DELETE FROM content_items WHERE id=$1`, id)
		_, _ = store.Pool.Exec(ctx, `DELETE FROM ai_usage_events WHERE feature=$1 AND created_at > now() - interval '1 hour'`, aiFeatureTranscript)
	}
	cleanup()
	t.Cleanup(cleanup)
	if _, err := store.Pool.Exec(ctx, `INSERT INTO content_items (id, type, slug, title) VALUES ($1, 'audio', $1, 'Transcript job test')`, id); err != nil {
		t.Fatal(err)
	}
	f := &transcriptJobFixture{gem: &fakeGemini{}, files: map[string][]byte{}, id: id}
	f.s = &Server{Store: store, GeminiAPIKey: "test-key", Gemini: gemini.NewClient("test-key", "", ""),
		Media: &fakeAudioStore{files: f.files}, audioTranscriber: f.gem}
	return f
}

// queue stores a recording and queues its transcript, returning the job.
func (f *transcriptJobFixture) queue(t *testing.T, name string, data []byte) *river.Job[bgjobs.Transcript] {
	t.Helper()
	key := "content/" + f.id + "/" + name
	f.files[key] = data
	path := "/media/raw/" + key
	if err := f.s.Store.QueueTranscript(context.Background(), f.id, path); err != nil {
		t.Fatal(err)
	}
	return &river.Job[bgjobs.Transcript]{
		JobRow: &rivertype.JobRow{Attempt: 1, MaxAttempts: bgjobs.TranscriptMaxAttempts},
		Args:   bgjobs.Transcript{ContentID: f.id, AudioPath: path},
	}
}

func (f *transcriptJobFixture) transcript(t *testing.T) *domain.ContentTranscript {
	t.Helper()
	tr, err := f.s.Store.Transcript(context.Background(), f.id)
	if err != nil {
		t.Fatal(err)
	}
	return tr
}

func TestTranscriptJob(t *testing.T) {
	old := transcriptPieceSeconds
	transcriptPieceSeconds = 1
	t.Cleanup(func() { transcriptPieceSeconds = old })
	ctx := context.Background()

	t.Run("MP3 in pieces", func(t *testing.T) {
		f := newTranscriptJobFixture(t)
		job := f.queue(t, "tour.mp3", mp3Frames(100)) // 2.6 s: pieces of 38, 38 and 24 frames
		w := &transcriptWorker{s: f.s}
		if err := w.Work(ctx, job); err != nil {
			t.Fatal(err)
		}
		tr := f.transcript(t)
		if tr.Status != domain.TranscriptDone || tr.Language != "si" || len(tr.Segments) != 3 {
			t.Fatalf("transcript: %+v", tr)
		}
		if tr.DurationSec < 2.6 || tr.DurationSec > 2.62 {
			t.Errorf("duration = %v, want 2.61", tr.DurationSec)
		}
		// Each piece's line moved by where the piece starts (38 frames).
		if got := tr.Segments[1].Start; got < 1.09 || got > 1.1 || tr.Segments[1].Text != "පේළිය 2" {
			t.Errorf("second line: %+v", tr.Segments[1])
		}
		if len(f.gem.reqs) != 3 || f.gem.reqs[0].Language != "" || f.gem.reqs[1].Language != "si" ||
			f.gem.reqs[0].MimeType != "audio/mp3" || f.gem.reqs[0].Model != gemini.DefaultTranscribeModel {
			t.Errorf("requests: %+v", f.gem.reqs)
		}
		var calls int
		_ = f.s.Store.Pool.QueryRow(ctx, `SELECT count(*) FROM ai_usage_events WHERE feature=$1 AND created_at > now() - interval '1 minute'`, aiFeatureTranscript).Scan(&calls)
		if calls < 3 {
			t.Errorf("usage records = %d, want 3", calls)
		}
		// A duplicate job for the finished transcript does nothing.
		if err := w.Work(ctx, job); err != nil || len(f.gem.reqs) != 3 {
			t.Errorf("duplicate job: %v, %d calls", err, len(f.gem.reqs))
		}
	})

	t.Run("long M4A in windows of one upload", func(t *testing.T) {
		f := newTranscriptJobFixture(t)
		job := f.queue(t, "book.m4a", m4aFile(transcriptWholeMax+2))
		if err := (&transcriptWorker{s: f.s}).Work(ctx, job); err != nil {
			t.Fatal(err)
		}
		tr := f.transcript(t)
		if tr.Status != domain.TranscriptDone || tr.DurationSec != transcriptWholeMax+2 {
			t.Fatalf("transcript: %+v", tr.Status)
		}
		if f.gem.uploaded != 1 || f.gem.deleted != 1 || len(f.gem.reqs) != transcriptWholeMax+2 {
			t.Fatalf("uploads %d, deletes %d, calls %d", f.gem.uploaded, f.gem.deleted, len(f.gem.reqs))
		}
		last := f.gem.reqs[len(f.gem.reqs)-1]
		if last.FileURI == "" || last.Data != nil || last.From != transcriptWholeMax+1 || last.To != transcriptWholeMax+2 {
			t.Errorf("last window: %+v", last)
		}
	})

	t.Run("short M4A inline", func(t *testing.T) {
		f := newTranscriptJobFixture(t)
		job := f.queue(t, "short.m4a", m4aFile(90))
		if err := (&transcriptWorker{s: f.s}).Work(ctx, job); err != nil {
			t.Fatal(err)
		}
		if f.gem.uploaded != 0 || len(f.gem.reqs) != 1 || f.gem.reqs[0].Data == nil || f.gem.reqs[0].MimeType != "audio/mp4" {
			t.Fatalf("uploads %d, requests %+v", f.gem.uploaded, f.gem.reqs)
		}
	})

	t.Run("a failed try is retried, the last one fails it", func(t *testing.T) {
		f := newTranscriptJobFixture(t)
		job := f.queue(t, "tour.mp3", mp3Frames(20))
		f.gem.err = fmt.Errorf("%w: busy", gemini.ErrRateLimited)
		err := (&transcriptWorker{s: f.s}).Work(ctx, job)
		var cancel *river.JobCancelError
		if err == nil || errors.As(err, &cancel) {
			t.Fatalf("want a plain error to retry, got %v", err)
		}
		if tr := f.transcript(t); tr.Status != domain.TranscriptQueued || !strings.Contains(tr.Error, "busy") {
			t.Fatalf("after a failed try: %+v", tr)
		}
		job.Attempt = job.MaxAttempts
		f.gem.err = errors.New("connection reset")
		if err := (&transcriptWorker{s: f.s}).Work(ctx, job); err == nil {
			t.Fatal("last try: want an error")
		}
		if tr := f.transcript(t); tr.Status != domain.TranscriptFailed || !strings.Contains(tr.Error, "Try again") {
			t.Fatalf("after the last try: %+v", tr)
		}
	})

	t.Run("refused recordings stop at once", func(t *testing.T) {
		for name, tc := range map[string]struct {
			data    []byte
			gemErr  error
			wantMsg string
		}{
			"Gemini refuses": {mp3Frames(20), fmt.Errorf("%w: blocked", gemini.ErrRejected), "Gemini couldn't"},
			"not audio":      {[]byte("<html>not audio</html>"), nil, "isn't an MP3"},
			"too long M4A":   {m4aFile(transcriptMaxSeconds + 1), nil, "longer than 8 hours"},
		} {
			t.Run(name, func(t *testing.T) {
				f := newTranscriptJobFixture(t)
				job := f.queue(t, "x", tc.data)
				f.gem.err = tc.gemErr
				err := (&transcriptWorker{s: f.s}).Work(ctx, job)
				var cancel *river.JobCancelError
				if !errors.As(err, &cancel) {
					t.Fatalf("want the job cancelled, got %v", err)
				}
				if tr := f.transcript(t); tr.Status != domain.TranscriptFailed || !strings.Contains(tr.Error, tc.wantMsg) {
					t.Fatalf("transcript: %+v", tr)
				}
			})
		}
	})

	t.Run("replaced audio", func(t *testing.T) {
		f := newTranscriptJobFixture(t)
		old := f.queue(t, "old.mp3", mp3Frames(20))
		f.queue(t, "new.mp3", mp3Frames(20))
		if err := (&transcriptWorker{s: f.s}).Work(ctx, old); err != nil || len(f.gem.reqs) != 0 {
			t.Fatalf("old job: %v, %d calls", err, len(f.gem.reqs))
		}
		if tr := f.transcript(t); tr.Status != domain.TranscriptQueued {
			t.Errorf("new audio's transcript: %+v", tr)
		}
	})

	t.Run("no Gemini key", func(t *testing.T) {
		f := newTranscriptJobFixture(t)
		job := f.queue(t, "tour.mp3", mp3Frames(20))
		f.s.GeminiAPIKey = ""
		err := (&transcriptWorker{s: f.s}).Work(ctx, job)
		var cancel *river.JobCancelError
		if !errors.As(err, &cancel) || len(f.gem.reqs) != 0 {
			t.Fatalf("want the job cancelled without calls, got %v", err)
		}
		if tr := f.transcript(t); tr.Status != domain.TranscriptFailed || !strings.Contains(tr.Error, "set up") {
			t.Fatalf("transcript: %+v", tr)
		}
		if err := f.s.runTranscriptBackfill(ctx); err != nil {
			t.Fatal(err)
		}
	})

	t.Run("backfill queues a job for a waiting transcript", func(t *testing.T) {
		f := newTranscriptJobFixture(t)
		f.s.River = newInsertOnlyClient(f.s.Store)
		job := f.queue(t, "tour.mp3", mp3Frames(20))
		// The job was lost; the row has waited for an hour.
		_, _ = f.s.Store.Pool.Exec(ctx, `DELETE FROM river_job WHERE kind='transcript.audio' AND args->>'content_id'=$1`, f.id)
		_, _ = f.s.Store.Pool.Exec(ctx, `UPDATE content_transcripts SET updated_at = now() - interval '1 hour' WHERE content_id=$1`, f.id)
		count := func() (n int) {
			_ = f.s.Store.Pool.QueryRow(ctx, `SELECT count(*) FROM river_job WHERE kind='transcript.audio' AND args->>'content_id'=$1
				AND args->>'audio_path'=$2`, f.id, job.Args.AudioPath).Scan(&n)
			return
		}
		for i := 0; i < 2; i++ { // the second pass finds the job already waiting
			if err := f.s.runTranscriptBackfill(ctx); err != nil {
				t.Fatal(err)
			}
		}
		if n := count(); n != 1 {
			t.Errorf("jobs = %d, want 1", n)
		}
	})
}

// Lines from neighbouring windows: kept in order, a line repeated across
// the boundary kept once, lines outside a window dropped.
func TestTranscriberWindows(t *testing.T) {
	gem := &scriptedGemini{answers: [][]gemini.TranscriptLine{
		{{Start: 0, End: 5, Text: "one"}, {Start: 8, End: 11, Text: "two"}, {Start: 12, End: 13, Text: "outside"}},
		{{Start: 9.5, End: 11, Text: "two"}, {Start: 11, End: 14, Text: "three"}},
	}}
	f := newTranscriptJobFixture(t)
	f.s.audioTranscriber = gem
	tr := &transcriber{s: f.s, model: "m"}
	for i, w := range [][2]float64{{0, 10}, {10, 20}} {
		if err := tr.call(context.Background(), gemini.TranscribeRequest{FileURI: "f", Duration: 20, From: w[0], To: w[1]}, w[0], w[1]); err != nil {
			t.Fatalf("window %d: %v", i, err)
		}
	}
	res, err := tr.result(20)
	if err != nil {
		t.Fatal(err)
	}
	var texts []string
	for _, sg := range res.segments {
		texts = append(texts, sg.Text)
	}
	if got := strings.Join(texts, ","); got != "one,two,three" {
		t.Errorf("lines = %s", got)
	}
}

type scriptedGemini struct {
	fakeGemini
	answers [][]gemini.TranscriptLine
	n       int
}

func (g *scriptedGemini) Transcribe(context.Context, gemini.TranscribeRequest) (gemini.Transcript, *gemini.Usage, error) {
	g.n++
	return gemini.Transcript{Lines: g.answers[g.n-1]}, nil, nil
}
