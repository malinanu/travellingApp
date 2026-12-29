package httpapi

import (
	"bytes"
	"fmt"
	"log"
	"net/http"
	"regexp"
	"strings"

	"github.com/go-chi/chi/v5"

	"github.com/spotto/server/internal/auth"
	"github.com/spotto/server/internal/domain"
)

var validTTSLang = regexp.MustCompile(`^[a-z]{2,3}(-[a-z]{2,4})?$`)

func parseAudioDepth(raw string) (string, bool) {
	d := strings.ToLower(strings.TrimSpace(raw))
	if d == "" {
		return domain.AudioDepthStandard, true
	}
	switch d {
	case domain.AudioDepthQuick, domain.AudioDepthStandard, domain.AudioDepthInDepth:
		return d, true
	default:
		return "", false
	}
}

func (s *Server) signAudioVariants(variants []domain.AudioVariant) []domain.AudioVariant {
	if len(variants) == 0 {
		return variants
	}
	out := make([]domain.AudioVariant, len(variants))
	for i, v := range variants {
		v.AudioURL = s.signMediaPath(v.AudioURL)
		out[i] = v
	}
	return out
}

// handleAdminContentVariants lists all audio language variants for a content item.
func (s *Server) handleAdminContentVariants(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	variants, err := s.Store.ListAudioVariants(r.Context(), id, false)
	if err != nil {
		storeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, s.signAudioVariants(variants))
}

// handleAdminContentGenerateTTS generates an AI-voiced TTS audio variant for a
// missing language from the content item's transcript (or body/summary) and
// stores it with is_ai_voice=true and status='pending_review'.
func (s *Server) handleAdminContentGenerateTTS(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	var req struct {
		Language string `json:"language"`
		Depth    string `json:"depth"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	lang := strings.ToLower(strings.TrimSpace(req.Language))
	if !validTTSLang.MatchString(lang) {
		writeErr(w, http.StatusBadRequest, "That language code isn't valid. Use a code like \"en\" or \"si\".")
		return
	}
	depth, ok := parseAudioDepth(req.Depth)
	if !ok {
		writeErr(w, http.StatusBadRequest, "Depth must be quick, standard or in_depth.")
		return
	}

	item, err := s.Store.ContentByID(r.Context(), id)
	if err != nil {
		storeErr(w, err)
		return
	}
	if depth == domain.AudioDepthStandard && strings.EqualFold(item.Language, lang) && item.AudioURL != "" {
		writeErr(w, http.StatusConflict, "This post already has human-recorded audio in this language.")
		return
	}

	existing, err := s.Store.ListAudioVariants(r.Context(), id, false)
	if err != nil {
		storeErr(w, err)
		return
	}
	for _, v := range existing {
		if strings.EqualFold(v.Language, lang) && v.Depth == depth && !v.IsAIVoice && v.AudioURL != "" {
			writeErr(w, http.StatusConflict, "This post already has human-recorded audio in this language and depth.")
			return
		}
	}

	sourceText := strings.TrimSpace(item.Body)
	tr, trErr := s.Store.Transcript(r.Context(), id)
	if trErr != nil {
		log.Printf("content TTS: load transcript content=%s: %v (using body or summary instead)", id, trErr)
	}
	if trErr == nil && tr != nil && len(tr.Segments) > 0 {
		parts := make([]string, 0, len(tr.Segments))
		for _, seg := range tr.Segments {
			if t := strings.TrimSpace(seg.Text); t != "" {
				parts = append(parts, t)
			}
		}
		if len(parts) > 0 {
			sourceText = strings.Join(parts, " ")
		}
	}
	if sourceText == "" {
		sourceText = strings.TrimSpace(item.Summary)
	}
	if sourceText == "" {
		writeErr(w, http.StatusBadRequest, "This post has no transcript, body or summary to turn into audio.")
		return
	}
	if runes := []rune(sourceText); len(runes) > 10000 {
		sourceText = string(runes[:10000])
	}
	if s.Media == nil {
		log.Printf("content TTS: media storage is not configured content=%s", id)
		writeErr(w, http.StatusServiceUnavailable, "File storage isn't set up on this server, so the audio can't be saved.")
		return
	}

	audioBytes, mime, err := s.Gemini.GenerateTTS(r.Context(), sourceText, lang)
	if err != nil {
		writeUpstreamErr(w, http.StatusBadGateway, fmt.Errorf("generate TTS content=%s lang=%s depth=%s: %w", id, lang, depth, err), "content TTS", "The AI voice couldn't be made just now. Please try again in a minute.")
		return
	}

	ext := ".wav"
	if strings.Contains(mime, "mpeg") || strings.Contains(mime, "mp3") {
		ext = ".mp3"
	} else if strings.Contains(mime, "ogg") {
		ext = ".ogg"
	}
	key := "content/" + id + "/tts-" + lang + "-" + depth + ext
	if err := s.Media.Put(r.Context(), key, mime, bytes.NewReader(audioBytes)); err != nil {
		writeInternalErr(w, fmt.Errorf("store TTS audio content=%s key=%s: %w", id, key, err), "content TTS")
		return
	}

	saved, err := s.Store.UpsertAudioVariant(r.Context(), domain.AudioVariant{
		ContentID:     id,
		Language:      lang,
		Depth:         depth,
		AudioURL:      "/media/raw/" + key,
		ReadLaterText: sourceText,
		IsAIVoice:     true,
		Status:        "pending_review",
	})
	if err != nil {
		storeErr(w, err)
		return
	}
	saved.AudioURL = s.signMediaPath(saved.AudioURL)
	writeJSON(w, http.StatusCreated, saved)
}

// handleAdminReviewAudioVariant approves or rejects an AI-voiced audio variant
// before it becomes visible to travellers.
func (s *Server) handleAdminReviewAudioVariant(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	variantID := chi.URLParam(r, "variantId")
	var req struct {
		Status string `json:"status"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	if req.Status != "approved" && req.Status != "rejected" {
		writeErr(w, http.StatusBadRequest, "Status must be approved or rejected.")
		return
	}
	reviewerID := auth.FromContext(r.Context()).Subject
	updated, err := s.Store.ReviewAudioVariant(r.Context(), id, variantID, reviewerID, req.Status)
	if err != nil {
		storeErr(w, err)
		return
	}
	updated.AudioURL = s.signMediaPath(updated.AudioURL)
	writeJSON(w, http.StatusOK, updated)
}

// handleAdminUpsertAudioVariant creates or updates a language + depth audio
// variant (with optional read-later text) and marks it approved.
func (s *Server) handleAdminUpsertAudioVariant(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	var req struct {
		Language      string `json:"language"`
		Depth         string `json:"depth"`
		AudioURL      string `json:"audioUrl"`
		AudioSeconds  int    `json:"audioSeconds"`
		ReadLaterText string `json:"readLaterText"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	lang := strings.ToLower(strings.TrimSpace(req.Language))
	if !validTTSLang.MatchString(lang) {
		writeErr(w, http.StatusBadRequest, "That language code isn't valid. Use a code like \"en\" or \"si\".")
		return
	}
	depth, ok := parseAudioDepth(req.Depth)
	if !ok {
		writeErr(w, http.StatusBadRequest, "Depth must be quick, standard or in_depth.")
		return
	}
	if _, err := s.Store.ContentByID(r.Context(), id); err != nil {
		storeErr(w, err)
		return
	}
	audioPath := strings.TrimSpace(req.AudioURL)
	readLater := strings.TrimSpace(req.ReadLaterText)
	if audioPath == "" && readLater == "" {
		writeErr(w, http.StatusBadRequest, "Add an audio file or read-later text.")
		return
	}
	saved, err := s.Store.UpsertAudioVariant(r.Context(), domain.AudioVariant{
		ContentID:     id,
		Language:      lang,
		Depth:         depth,
		AudioURL:      audioPath,
		AudioSeconds:  max(0, req.AudioSeconds),
		ReadLaterText: readLater,
		IsAIVoice:     false,
		Status:        "approved",
	})
	if err != nil {
		storeErr(w, err)
		return
	}
	saved.AudioURL = s.signMediaPath(saved.AudioURL)
	writeJSON(w, http.StatusOK, saved)
}
