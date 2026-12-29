package httpapi

// The transcript job: the worker downloads an audio guide from storage,
// has Gemini transcribe it piece by piece, and stores the timed lines in
// content_transcripts (see transcripts.go for the rest of the flow).
//
// Long recordings: MP3 and AAC files are cut at frame boundaries into
// pieces of at most transcriptPieceSeconds that are sent inline (pure Go,
// internal/audiosplit, so the worker image needs no ffmpeg). An M4A file
// can't be cut that way, so one longer than transcriptWholeMax is uploaded
// once through Gemini's Files API and transcribed one time window per call;
// each call reads the whole file, so M4A costs more per hour than MP3.

import (
	"context"
	"errors"
	"fmt"
	"github.com/spotto/server/internal/brand"
	"io"
	"log"
	"math"
	"os"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/riverqueue/river"

	"github.com/spotto/server/internal/audiosplit"
	"github.com/spotto/server/internal/bgjobs"
	"github.com/spotto/server/internal/domain"
	"github.com/spotto/server/internal/gemini"
)

// transcriptPieceSeconds is how much audio one Gemini call covers: short
// enough that one answer holds every line, and that a failed call costs
// little to repeat. A variable so tests can use short pieces.
var transcriptPieceSeconds = 600.0

const (
	// transcriptWholeMax is the longest M4A sent in one call.
	transcriptWholeMax = 15 * 60
	// transcriptMaxSeconds is the longest recording transcribed (Gemini
	// takes up to 9.5 hours of audio per prompt).
	transcriptMaxSeconds = 8 * 3600
	// transcriptMaxBytes caps the download (uploads are 200 MB at most).
	transcriptMaxBytes = 256 << 20
	// transcriptJobTimeout bounds one try; an 8-hour audiobook is 48
	// calls. It must stay under the worker's RescueStuckJobsAfter.
	transcriptJobTimeout = 90 * time.Minute
	// transcriptBackfillAfter is how long a queued or working transcript
	// sits untouched before the backfill queues a job for it again.
	transcriptBackfillAfter = 30 * time.Minute
)

// audioTranscriber is the part of the Gemini client the job uses.
type audioTranscriber interface {
	Transcribe(ctx context.Context, req gemini.TranscribeRequest) (gemini.Transcript, *gemini.Usage, error)
	UploadAudio(ctx context.Context, data []byte, mimeType string) (name, uri string, err error)
	DeleteFile(ctx context.Context, name string)
}

// transcribeAPI is s.Gemini, or a fake in tests.
func (s *Server) transcribeAPI() audioTranscriber {
	if s.audioTranscriber != nil {
		return s.audioTranscriber
	}
	return s.Gemini
}

// errTranscriptPermanent marks a failure that another try won't fix.
var errTranscriptPermanent = errors.New("permanent")

type permanentTranscriptError struct {
	msg string // shown to reviewers in the Command Center
	err error
}

func (e *permanentTranscriptError) Error() string {
	if e.err != nil {
		return e.msg + ": " + e.err.Error()
	}
	return e.msg
}
func (e *permanentTranscriptError) Is(target error) bool { return target == errTranscriptPermanent }
func (e *permanentTranscriptError) Unwrap() error        { return e.err }

func permanent(msg string, err error) error { return &permanentTranscriptError{msg: msg, err: err} }

type transcriptWorker struct {
	river.WorkerDefaults[bgjobs.Transcript]
	s *Server
}

func (w *transcriptWorker) Timeout(*river.Job[bgjobs.Transcript]) time.Duration {
	return transcriptJobTimeout
}

// NextRetry waits 10, 20, then 30 minutes: long enough for a Gemini outage
// or per-minute quota to clear.
func (w *transcriptWorker) NextRetry(job *river.Job[bgjobs.Transcript]) time.Time {
	return time.Now().Add(time.Duration(job.Attempt) * 10 * time.Minute)
}

func (w *transcriptWorker) Work(ctx context.Context, job *river.Job[bgjobs.Transcript]) error {
	s, a := w.s, job.Args
	ok, err := s.Store.StartTranscript(ctx, a.ContentID, a.AudioPath)
	if err != nil {
		return fmt.Errorf("transcript content=%s: start: %w", a.ContentID, err)
	}
	if !ok {
		log.Printf("transcript content=%s: nothing to do (audio replaced, or already done or failed)", a.ContentID)
		return nil
	}
	if s.GeminiAPIKey == "" {
		err = permanent("Transcripts aren't set up on this server (no Gemini key).", nil)
	} else {
		var res transcriptResult
		res, err = s.transcribeAudio(ctx, a.AudioPath)
		if err == nil {
			stored, err := s.Store.CompleteTranscript(context.WithoutCancel(ctx), a.ContentID, a.AudioPath,
				res.language, res.duration, res.segments)
			if err != nil {
				return fmt.Errorf("transcript content=%s: save result: %w", a.ContentID, err)
			}
			log.Printf("transcript content=%s: %d lines, %.0fs, language=%q, stored=%v",
				a.ContentID, len(res.segments), res.duration, res.language, stored)
			return nil
		}
	}

	stop := errors.Is(err, errTranscriptPermanent) || errors.Is(err, gemini.ErrRejected)
	final := stop || job.Attempt >= job.MaxAttempts
	msg := transcriptFailMessage(err, final)
	if _, ferr := s.Store.FailTranscript(context.WithoutCancel(ctx), a.ContentID, a.AudioPath, msg, final); ferr != nil {
		log.Printf("transcript content=%s: record failure: %v", a.ContentID, ferr)
	}
	log.Printf("transcript content=%s: attempt %d/%d failed (final=%v): %v", a.ContentID, job.Attempt, job.MaxAttempts, final, err)
	if stop {
		return river.JobCancel(err)
	}
	return err
}

// transcriptFailMessage is what reviewers read on the post.
func transcriptFailMessage(err error, final bool) string {
	var p *permanentTranscriptError
	switch {
	case errors.As(err, &p):
		return p.msg
	case errors.Is(err, gemini.ErrRejected):
		return "Gemini couldn't transcribe this recording. Uploading it again as an MP3 may help."
	case !final && errors.Is(err, gemini.ErrRateLimited):
		return "Gemini is busy or over its quota right now. It will try again shortly."
	case !final:
		return "Transcribing didn't work this time. It will try again shortly."
	default:
		return "Transcribing failed after several tries. Use Try again to start over."
	}
}

type transcriptResult struct {
	language string
	duration float64
	segments []domain.TranscriptSegment
}

// transcribeAudio downloads one stored recording and transcribes it.
func (s *Server) transcribeAudio(ctx context.Context, audioPath string) (transcriptResult, error) {
	if s.Media == nil {
		return transcriptResult{}, permanent("Uploads aren't set up on this server, so the recording can't be read.", nil)
	}
	base, _, _ := strings.Cut(audioPath, "?")
	key, ok := strings.CutPrefix(base, "/media/raw/")
	if !ok || key == "" {
		return transcriptResult{}, permanent("This post's audio isn't a "+brand.Name+" upload.", nil)
	}
	body, _, err := s.Media.Get(ctx, key)
	if err != nil {
		return transcriptResult{}, fmt.Errorf("download audio: %w", err)
	}
	f, err := os.CreateTemp("", "spotto-transcript-*")
	if err != nil {
		body.Close()
		return transcriptResult{}, fmt.Errorf("create temp file for audio: %w", err)
	}
	defer os.Remove(f.Name())
	defer f.Close()
	size, err := io.Copy(f, io.LimitReader(body, transcriptMaxBytes+1))
	body.Close()
	if err != nil {
		return transcriptResult{}, fmt.Errorf("download audio: %w", err)
	}
	if size > transcriptMaxBytes {
		return transcriptResult{}, permanent("This recording is too big to transcribe.", nil)
	}

	head := make([]byte, 8192)
	n, _ := f.ReadAt(head, 0)
	format, err := audiosplit.Sniff(head[:n])
	if err != nil {
		return transcriptResult{}, permanent("This recording isn't an MP3, AAC or M4A file that can be transcribed.", err)
	}
	t := &transcriber{s: s, model: s.TranscribeModel}
	if t.model == "" {
		t.model = gemini.DefaultTranscribeModel
	}
	if format == audiosplit.FormatMP4 {
		return t.mp4(ctx, f, size)
	}
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return transcriptResult{}, fmt.Errorf("rewind temp audio file: %w", err)
	}
	total, err := audiosplit.Split(f, format, transcriptPieceSeconds, gemini.InlineAudioLimit, func(p audiosplit.Piece) error {
		if p.Start >= transcriptMaxSeconds {
			return errTooLong
		}
		return t.call(ctx, gemini.TranscribeRequest{Data: p.Data, MimeType: format.MimeType(), Duration: p.Duration}, p.Start, p.Start+p.Duration)
	})
	switch {
	case errors.Is(err, errTooLong):
		return transcriptResult{}, permanent("This recording is longer than 8 hours, too long to transcribe.", nil)
	case errors.Is(err, audiosplit.ErrNoAudio):
		return transcriptResult{}, permanent("No audio could be read from this recording.", err)
	case err != nil:
		return transcriptResult{}, fmt.Errorf("split and transcribe %s audio: %w", format.MimeType(), err)
	}
	return t.result(total)
}

var errTooLong = errors.New("recording too long")

// transcriber collects the lines of one recording across calls.
type transcriber struct {
	s        *Server
	model    string
	language string
	lines    []domain.TranscriptSegment
}

// call transcribes one piece (times relative to offset) or one window of
// an uploaded file (times already absolute), keeping lines in [from, to).
func (t *transcriber) call(ctx context.Context, req gemini.TranscribeRequest, from, to float64) error {
	req.Model, req.Language = t.model, t.language
	start := time.Now()
	tr, usage, err := t.s.transcribeAPI().Transcribe(ctx, req)
	// Recorded as a "chat" (generateContent) call so its tokens count in
	// the AI usage totals; the feature tells transcripts apart.
	t.s.recordAIUsage(ctx, aiFeatureTranscript, "chat", t.model, 1, usage, start, err)
	if err != nil {
		return err
	}
	if t.language == "" && tr.Language != "" && len(tr.Language) <= 8 {
		t.language = tr.Language
	}
	offset := from
	if req.To > 0 {
		offset = 0
	}
	for _, l := range tr.Lines {
		if math.IsNaN(l.Start) || math.IsNaN(l.End) || math.IsInf(l.Start, 0) || math.IsInf(l.End, 0) {
			continue
		}
		sg := domain.TranscriptSegment{Start: l.Start + offset, End: l.End + offset, Text: clipRunes(l.Text, maxSegmentChars)}
		// A window's lines must start inside it (a second of slack at the
		// front); pieces only need clamping.
		if req.To > 0 && (sg.Start < from-1 || sg.Start >= to) {
			continue
		}
		sg.Start = math.Max(sg.Start, math.Max(from-1, 0))
		sg.Start = math.Min(sg.Start, to)
		sg.End = math.Min(math.Max(sg.End, sg.Start), to+1)
		t.lines = append(t.lines, sg)
	}
	return nil
}

// mp4 transcribes an M4A recording: whole when it's short, otherwise in
// windows of one uploaded file.
func (t *transcriber) mp4(ctx context.Context, f *os.File, size int64) (transcriptResult, error) {
	dur, err := audiosplit.MP4Duration(f, size)
	if err != nil {
		return transcriptResult{}, permanent("This M4A recording can't be read. Uploading it as an MP3 may help.", err)
	}
	if dur > transcriptMaxSeconds {
		return transcriptResult{}, permanent("This recording is longer than 8 hours, too long to transcribe.", nil)
	}
	data, err := io.ReadAll(io.NewSectionReader(f, 0, size))
	if err != nil {
		return transcriptResult{}, fmt.Errorf("read temp audio file: %w", err)
	}
	mime := audiosplit.FormatMP4.MimeType()
	req := gemini.TranscribeRequest{MimeType: mime, Duration: dur}
	if size <= gemini.InlineAudioLimit && dur <= transcriptWholeMax {
		req.Data = data
	} else {
		name, uri, err := t.s.transcribeAPI().UploadAudio(ctx, data, mime)
		if err != nil {
			return transcriptResult{}, fmt.Errorf("upload audio to Gemini: %w", err)
		}
		defer t.s.transcribeAPI().DeleteFile(context.WithoutCancel(ctx), name)
		req.FileURI = uri
	}
	data = nil
	if dur <= transcriptWholeMax {
		if err := t.call(ctx, req, 0, dur); err != nil {
			return transcriptResult{}, err
		}
		return t.result(dur)
	}
	for from := 0.0; from < dur; from += transcriptPieceSeconds {
		w := req
		w.From, w.To = from, math.Min(from+transcriptPieceSeconds, dur)
		if err := t.call(ctx, w, w.From, w.To); err != nil {
			return transcriptResult{}, err
		}
	}
	return t.result(dur)
}

// result orders the lines, drops lines repeated across a boundary and
// checks them as a stored transcript.
func (t *transcriber) result(duration float64) (transcriptResult, error) {
	sort.SliceStable(t.lines, func(i, j int) bool { return t.lines[i].Start < t.lines[j].Start })
	out := t.lines[:0]
	for _, sg := range t.lines {
		if n := len(out); n > 0 && out[n-1].Text == sg.Text && sg.Start < out[n-1].End+1 {
			continue
		}
		out = append(out, sg)
	}
	segments, msg := cleanSegments(out)
	if msg != "" {
		return transcriptResult{}, permanent("The transcript Gemini returned couldn't be stored ("+msg+").", nil)
	}
	return transcriptResult{language: t.language, duration: duration, segments: segments}, nil
}

func clipRunes(s string, max int) string {
	if utf8.RuneCountInString(s) <= max {
		return s
	}
	r := []rune(s)
	return string(r[:max])
}

// runTranscriptBackfill queues a job again for transcripts left waiting:
// one whose job was lost, or one the old transcriber service left queued.
// River refuses a duplicate of a job that's still waiting or running.
func (s *Server) runTranscriptBackfill(ctx context.Context) error {
	if s.GeminiAPIKey == "" {
		return nil
	}
	waiting, err := s.Store.WaitingTranscripts(ctx, time.Now().Add(-transcriptBackfillAfter), 2*bgjobs.TranscriptMaxAttempts, 100)
	if err != nil {
		return fmt.Errorf("transcript backfill: %w", err)
	}
	params := make([]river.InsertManyParams, 0, len(waiting))
	for _, t := range waiting {
		params = append(params, river.InsertManyParams{Args: t})
	}
	s.enqueueMany(ctx, params)
	return nil
}
