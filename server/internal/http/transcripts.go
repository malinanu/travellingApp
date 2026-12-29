package httpapi

// Audio guide transcripts. Uploading a post's audio queues one, with a
// River job that the worker runs (transcript_job.go): it reads the audio
// from storage, has Gemini transcribe it and stores the timed lines.
// Publishers and admins review and correct it in the Command Center;
// travellers see a finished one with the post. Transcripts are off when
// GEMINI_API_KEY isn't set.

import (
	"context"
	"errors"
	"fmt"
	"log"
	"math"
	"net/http"
	"strings"

	"github.com/spotto/server/internal/auth"
	"github.com/spotto/server/internal/domain"
	"github.com/spotto/server/internal/store/postgres"
)

const (
	maxTranscriptSegments = 20_000
	maxSegmentChars       = 2_000
)

// queueTranscript asks for a transcript of a post's new audio upload, when
// transcripts are on (best effort: the upload itself already succeeded).
func (s *Server) queueTranscript(ctx context.Context, contentID, audioPath string) {
	if s.GeminiAPIKey == "" || audioPath == "" {
		return
	}
	if err := s.Store.QueueTranscript(ctx, contentID, audioPath); err != nil {
		log.Printf("transcripts: queue transcript failed (content_id=%s): %v", contentID, err)
	}
}

// cleanSegments trims lines, drops empty ones and checks the timings, or
// returns why the result can't be stored.
func cleanSegments(in []domain.TranscriptSegment) ([]domain.TranscriptSegment, string) {
	if len(in) > maxTranscriptSegments {
		return nil, "too many segments"
	}
	out := make([]domain.TranscriptSegment, 0, len(in))
	last := 0.0
	for _, sg := range in {
		sg.Text = strings.TrimSpace(sg.Text)
		if sg.Text == "" {
			continue
		}
		if len([]rune(sg.Text)) > maxSegmentChars {
			return nil, "a segment is too long"
		}
		if math.IsNaN(sg.Start) || math.IsNaN(sg.End) || sg.Start < 0 || sg.End < sg.Start || sg.Start+0.5 < last {
			return nil, "segment times must be in order"
		}
		last = sg.Start
		out = append(out, sg)
	}
	return out, ""
}

// studioResponse is a post as the Command Center editor gets it: signed
// media links plus its transcript.
func (s *Server) studioResponse(ctx context.Context, item domain.ContentItem) domain.ContentItem {
	item = s.signContent(item)
	if item.Type == domain.ContentAudio {
		t, err := s.Store.Transcript(ctx, item.ID)
		if err != nil {
			log.Printf("transcripts: load transcript failed, sending post without it (content_id=%s): %v", item.ID, err)
		}
		item.Transcript = t
	}
	return item
}

// withPublicTranscript adds a finished transcript to a live post, without
// the review details.
func (s *Server) withPublicTranscript(ctx context.Context, item domain.ContentItem) domain.ContentItem {
	if item.Type != domain.ContentAudio {
		return item
	}
	t, err := s.Store.Transcript(ctx, item.ID)
	if err != nil {
		log.Printf("transcripts: load transcript failed, sending post without it (content_id=%s): %v", item.ID, err)
	}
	if t != nil && t.Status == domain.TranscriptDone && len(t.Segments) > 0 {
		t.Status, t.Edited, t.Error = "", false, ""
		item.Transcript = t
	}
	return item
}

// studioEditableItem loads a post the caller may change (see studioItem
// and authorCanEdit), writing the error otherwise.
func (s *Server) studioEditableItem(w http.ResponseWriter, r *http.Request) (domain.ContentItem, bool) {
	item, c, ok := s.studioItem(w, r)
	if !ok {
		return item, false
	}
	if c.Role != domain.RoleAdmin && !authorCanEdit(item.Status) {
		writeErr(w, http.StatusConflict, "This post is waiting for review or live, so it can't be changed now.")
		return item, false
	}
	return item, true
}

// handleStudioTranscriptSave saves corrected transcript lines.
func (s *Server) handleStudioTranscriptSave(w http.ResponseWriter, r *http.Request) {
	item, ok := s.studioEditableItem(w, r)
	if !ok {
		return
	}
	var req struct {
		Texts []string `json:"texts"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	for i, t := range req.Texts {
		req.Texts[i] = strings.TrimSpace(t)
		if len([]rune(req.Texts[i])) > maxSegmentChars {
			writeErr(w, http.StatusBadRequest, fmt.Sprintf("Line %d is too long. Keep each line to %d characters or fewer.", i+1, maxSegmentChars))
			return
		}
	}
	if _, err := s.Store.EditTranscript(r.Context(), item.ID, req.Texts); err != nil {
		if errors.Is(err, postgres.ErrTranscriptNotReady) {
			writeErr(w, http.StatusConflict, "The transcript changed since you opened it. Reload and try again.")
			return
		}
		storeErr(w, err)
		return
	}
	if c := auth.FromContext(r.Context()); c.Role == domain.RoleAdmin {
		s.logAdminAction(r.Context(), "content.transcript_edit", "content", item.ID, map[string]any{"title": item.Title})
	}
	writeJSON(w, http.StatusOK, s.studioResponse(r.Context(), item))
}

// handleStudioTranscriptRetry makes a new transcript from the post's
// current audio (replacing any corrections).
func (s *Server) handleStudioTranscriptRetry(w http.ResponseWriter, r *http.Request) {
	item, ok := s.studioEditableItem(w, r)
	if !ok {
		return
	}
	if s.GeminiAPIKey == "" {
		writeErr(w, http.StatusServiceUnavailable, "Transcripts aren't set up on this server yet.")
		return
	}
	if item.Type != domain.ContentAudio || item.AudioURL == "" {
		writeErr(w, http.StatusBadRequest, "Upload the audio first.")
		return
	}
	if err := s.Store.QueueTranscript(r.Context(), item.ID, item.AudioURL); err != nil {
		storeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, s.studioResponse(r.Context(), item))
}
