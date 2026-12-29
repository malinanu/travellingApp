package httpapi

// Processing queues (background jobs plan BG12): one admin page to unstick
// uploads and checks. It shows the image thumbnails the thumbnail worker
// gave up on, vendors waiting on or stuck at the business-registration
// certificate read (OCR) and eROC check, and every audio guide transcript
// with its status, each with a Retry where one makes sense. The workers are
// unchanged; a retry puts the row back where their next pass picks it up.

import (
	"errors"
	"net/http"
	"os"
	"strconv"

	"github.com/go-chi/chi/v5"

	"github.com/spotto/server/internal/store/postgres"
)

// Rows per list on the page. PROCESSING_QUEUE_LIMIT changes the default; a
// ?limit= on the request asks for another number up to the maximum.
const (
	processingQueueDefaultLimit = 100
	processingQueueMaxLimit     = 500
)

// processingQueueLimit is how many rows each list returns.
func processingQueueLimit(r *http.Request) int {
	limit := processingQueueDefaultLimit
	if n, err := strconv.Atoi(os.Getenv("PROCESSING_QUEUE_LIMIT")); err == nil && n > 0 {
		limit = n
	}
	if n, err := strconv.Atoi(r.URL.Query().Get("limit")); err == nil && n > 0 {
		limit = n
	}
	if limit > processingQueueMaxLimit {
		limit = processingQueueMaxLimit
	}
	return limit
}

// validTranscriptFilter is a transcript status the list may filter by.
func validTranscriptFilter(status string) bool {
	switch status {
	case "", "queued", "working", "done", "failed", postgres.TranscriptNone:
		return true
	}
	return false
}

type transcriptQueueView struct {
	Enabled bool                             `json:"enabled"` // GEMINI_API_KEY set
	Counts  []postgres.TranscriptStatusCount `json:"counts"`
	Items   []postgres.TranscriptQueueItem   `json:"items"`
}

type brCertQueueView struct {
	OCREnabled bool `json:"ocrEnabled"` // GEMINI_API_KEY set; eROC needs no key
	postgres.BRCertQueue
}

type processingQueuesView struct {
	Thumbnails  postgres.ThumbnailQueue `json:"thumbnails"`
	BRCert      brCertQueueView         `json:"brCert"`
	Transcripts transcriptQueueView     `json:"transcripts"`
}

// registerProcessingQueueRoutes adds the page's routes to the admin group
// (server.go).
func (s *Server) registerProcessingQueueRoutes(r chi.Router) {
	r.With(s.RequireAdminPermission(PermJobsView)).Get("/admin/system/processing", s.handleAdminProcessingQueues)
	manage := r.With(s.RequireAdminPermission(PermJobsManage))
	manage.Post("/admin/system/processing/thumbnails/{id}/retry", s.handleAdminRetryThumbnail)
	manage.Post("/admin/system/processing/br-cert/{vendorId}/retry", s.handleAdminRetryBRCert)
	manage.Post("/admin/system/processing/transcripts/{contentId}/retry", s.handleAdminRetryTranscript)
}

// handleAdminProcessingQueues: GET /admin/system/processing[?limit=&transcriptStatus=].
func (s *Server) handleAdminProcessingQueues(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	limit := processingQueueLimit(r)
	filter := r.URL.Query().Get("transcriptStatus")
	if !validTranscriptFilter(filter) {
		writeErr(w, http.StatusBadRequest, "That transcript status filter isn't one of the options. Reload the page and pick one from the list.")
		return
	}
	thumbs, err := s.Store.ThumbnailQueue(ctx, limit)
	if err != nil {
		writeInternalErr(w, err, "admin processing: load thumbnail queue")
		return
	}
	cert, err := s.Store.BRCertQueue(ctx, limit)
	if err != nil {
		writeInternalErr(w, err, "admin processing: load BR certificate queue")
		return
	}
	counts, items, err := s.Store.TranscriptQueue(ctx, filter, limit)
	if err != nil {
		writeInternalErr(w, err, "admin processing: load transcript queue")
		return
	}
	writeJSON(w, http.StatusOK, processingQueuesView{
		Thumbnails:  thumbs,
		BRCert:      brCertQueueView{OCREnabled: s.GeminiAPIKey != "", BRCertQueue: cert},
		Transcripts: transcriptQueueView{Enabled: s.GeminiAPIKey != "", Counts: counts, Items: items},
	})
}

// handleAdminRetryThumbnail: POST /admin/system/processing/thumbnails/{id}/retry.
// The thumbnail worker picks it up within its next pass (seconds).
func (s *Server) handleAdminRetryThumbnail(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	ok, err := s.Store.RetryThumbnail(r.Context(), id)
	if err != nil {
		storeErr(w, err)
		return
	}
	if !ok {
		writeErr(w, http.StatusConflict, "Only a failed thumbnail can be retried; this one may already be queued, done or deleted.")
		return
	}
	s.logAdminAction(r.Context(), "processing.thumbnail_retry", "media", id, nil)
	writeJSON(w, http.StatusOK, map[string]any{"retried": id})
}

// handleAdminRetryBRCert: POST /admin/system/processing/br-cert/{vendorId}/retry.
// Sends a failed certificate read and/or a check that ended in manual review
// or invalid round again, then asks for a pass now rather than in up to two
// minutes.
func (s *Server) handleAdminRetryBRCert(w http.ResponseWriter, r *http.Request) {
	vendorID := chi.URLParam(r, "vendorId")
	res, err := s.Store.RetryBRCert(r.Context(), vendorID)
	switch {
	case errors.Is(err, postgres.ErrNotFound):
		writeErr(w, http.StatusNotFound, "That vendor couldn't be found.")
		return
	case errors.Is(err, postgres.ErrNothingToRetry):
		writeErr(w, http.StatusConflict, "Nothing to retry: the certificate read hasn't failed (or its file is gone) and the eROC check hasn't ended in manual review or invalid.")
		return
	case err != nil:
		storeErr(w, err)
		return
	}
	s.logAdminAction(r.Context(), "processing.br_cert_retry", "vendor", vendorID, map[string]any{"ocr": res.OCR, "verify": res.Verify})
	if s.River != nil {
		s.runScheduledNow(r.Context(), "br_cert")
	}
	writeJSON(w, http.StatusOK, map[string]any{"vendorId": vendorID, "retried": res, "ocrEnabled": s.GeminiAPIKey != ""})
}

// handleAdminRetryTranscript: POST /admin/system/processing/transcripts/{contentId}/retry.
// Queues a fresh transcript of the post's current audio, for one that failed
// or was never made. A finished one is redone from the post's editor, where
// the admin sees that corrections are lost.
func (s *Server) handleAdminRetryTranscript(w http.ResponseWriter, r *http.Request) {
	contentID := chi.URLParam(r, "contentId")
	if s.GeminiAPIKey == "" {
		writeErr(w, http.StatusServiceUnavailable, "Transcripts aren't set up on this server yet.")
		return
	}
	audioPath, status, err := s.Store.TranscriptRetryTarget(r.Context(), contentID)
	if errors.Is(err, postgres.ErrNotFound) {
		writeErr(w, http.StatusNotFound, "No audio post with an upload under that id.")
		return
	}
	if err != nil {
		storeErr(w, err)
		return
	}
	if status != "failed" && status != postgres.TranscriptNone {
		writeErr(w, http.StatusConflict, "Only a failed or missing transcript can be retried here; this one is "+status+".")
		return
	}
	if err := s.Store.QueueTranscript(r.Context(), contentID, audioPath); err != nil {
		storeErr(w, err)
		return
	}
	s.logAdminAction(r.Context(), "processing.transcript_retry", "content", contentID, map[string]any{"from": status})
	writeJSON(w, http.StatusOK, map[string]any{"retried": contentID})
}
