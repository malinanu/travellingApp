package httpapi

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"strconv"
	"strings"

	"github.com/go-chi/chi/v5"

	"github.com/spotto/server/internal/auth"
	"github.com/spotto/server/internal/brand"
	"github.com/spotto/server/internal/domain"
	"github.com/spotto/server/internal/media"
	"github.com/spotto/server/internal/store/postgres"
)

// Paid audio guides and stories. A paid post's full audio, translated
// tracks, chapters, transcript and most of its body are only sent to
// someone who has unlocked it (or its author, or an admin). Everyone else
// gets the summary, the start of the body, and a short audio preview that
// the server cuts itself, so the full file is never reachable from the app.

// optionalClaims returns the signed-in caller on a public route, or nil.
func (s *Server) optionalClaims(r *http.Request) *auth.Claims {
	h := r.Header.Get("Authorization")
	if h == "" {
		return nil
	}
	c, err := s.Tokens.ParseBearer(h)
	if err != nil {
		return nil
	}
	version, live, err := s.Store.TokenState(r.Context(), c.Subject, c.SessionID)
	if err != nil && !errors.Is(err, postgres.ErrNotFound) {
		log.Printf("content: check session user=%s (treating the caller as signed out): %v", c.Subject, err)
	}
	if err != nil || version != c.TokenVersion || !live {
		return nil
	}
	return c
}

// ownsContent: free posts belong to everyone; a paid one to its buyers, its
// author and admins.
func (s *Server) ownsContent(ctx context.Context, c *auth.Claims, item domain.ContentItem) bool {
	if item.PriceMinor <= 0 {
		return true
	}
	if c == nil {
		return false
	}
	if c.Role == domain.RoleAdmin || (item.AuthorID != nil && *item.AuthorID == c.Subject) {
		return true
	}
	ok, err := s.Store.ContentUnlocked(ctx, c.Subject, item.ID)
	if err != nil {
		log.Printf("content: check purchase of content=%s user=%s (treated as locked): %v", item.ID, c.Subject, err)
		return false
	}
	return ok
}

// lockContent withholds what a paid post's buyers get.
func lockContent(item domain.ContentItem) domain.ContentItem {
	item.Locked = true
	if item.AudioURL != "" && previewableAudio(item.AudioURL) && item.PreviewSeconds > 0 {
		item.PreviewURL = "/content/" + item.ID + "/preview"
	}
	item.AudioURL = ""
	item.AudioVariants = nil
	item.Transcript = nil
	for i := range item.Chapters {
		item.Chapters[i].ImageURL = ""
	}
	item.Body = previewBody(item.Body)
	return item
}

// previewBody keeps about the first quarter of a post's paragraphs (at
// least one, at most four).
func previewBody(body string) string {
	if body == "" {
		return ""
	}
	paras := strings.Split(strings.TrimSpace(body), "\n\n")
	keep := len(paras) / 4
	if keep < 1 {
		keep = 1
	}
	if keep > 4 {
		keep = 4
	}
	if keep >= len(paras) && len(paras) > 1 {
		keep = len(paras) - 1
	}
	return strings.Join(paras[:keep], "\n\n")
}

// previewableAudio: a byte prefix of an MP3 or ADTS AAC file is itself a
// playable file; an M4A keeps its index at the end, so it gets no preview.
func previewableAudio(path string) bool {
	base, _, _ := strings.Cut(path, "?")
	base = strings.ToLower(base)
	return strings.HasSuffix(base, ".mp3") || strings.HasSuffix(base, ".aac")
}

// handleContentPreview streams the first PreviewSeconds of a paid post's
// audio (estimated from the file size and duration), with byte ranges so
// players can seek inside the preview.
func (s *Server) handleContentPreview(w http.ResponseWriter, r *http.Request) {
	if s.Media == nil {
		writeErr(w, http.StatusNotImplemented, "Audio previews aren't available right now.")
		return
	}
	item, err := s.Store.PublishedContent(r.Context(), chi.URLParam(r, "id"))
	if err != nil {
		storeErr(w, err)
		return
	}
	if item.PriceMinor <= 0 || item.AudioURL == "" || !previewableAudio(item.AudioURL) || item.PreviewSeconds <= 0 || item.AudioSeconds <= 0 {
		writeErr(w, http.StatusNotFound, "This post has no audio preview.")
		return
	}
	base, _, _ := strings.Cut(item.AudioURL, "?")
	key := strings.TrimPrefix(base, "/media/raw/")
	size, contentType, err := s.Media.Head(r.Context(), key)
	if err != nil || size <= 0 {
		log.Printf("content preview: audio %s of content=%s missing or empty in storage (size=%d): %v", key, item.ID, size, err)
		writeErr(w, http.StatusNotFound, "This post's audio couldn't be found.")
		return
	}
	limit := previewBytes(size, item.AudioSeconds, item.PreviewSeconds)
	start, end, partial, ok := clampRange(r.Header.Get("Range"), limit)
	if !ok {
		w.Header().Set("Content-Range", fmt.Sprintf("bytes */%d", limit))
		writeErr(w, http.StatusRequestedRangeNotSatisfiable, "The requested part of the preview is out of range.")
		return
	}
	obj, err := s.Media.GetRange(r.Context(), key, fmt.Sprintf("bytes=%d-%d", start, end))
	if errors.Is(err, media.ErrInvalidRange) {
		writeErr(w, http.StatusRequestedRangeNotSatisfiable, "The requested part of the preview is out of range.")
		return
	}
	if err != nil {
		log.Printf("content preview: read audio %s of content=%s: %v", key, item.ID, err)
		writeErr(w, http.StatusNotFound, "This post's audio couldn't be found.")
		return
	}
	defer obj.Body.Close()
	if contentType == "" {
		contentType = obj.ContentType
	}
	if contentType != "" {
		w.Header().Set("Content-Type", contentType)
	}
	w.Header().Set("Cache-Control", "public, max-age=3600")
	w.Header().Set("Accept-Ranges", "bytes")
	w.Header().Set("Content-Length", strconv.FormatInt(end-start+1, 10))
	if partial {
		w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", start, end, limit))
		w.WriteHeader(http.StatusPartialContent)
	}
	_, _ = io.CopyN(w, obj.Body, end-start+1)
}

// previewBytes estimates how many bytes hold the first previewSeconds of a
// constant-ish bitrate file.
func previewBytes(size int64, totalSeconds, previewSeconds int) int64 {
	if previewSeconds >= totalSeconds {
		// A preview as long as the post would give it away: cap at a third.
		return max(size/3, 1)
	}
	return max(size*int64(previewSeconds)/int64(totalSeconds), 1)
}

// clampRange parses a single "bytes=a-b" / "bytes=a-" / "bytes=-n" range
// against a resource of `limit` bytes. No header means all of it.
func clampRange(h string, limit int64) (start, end int64, partial, ok bool) {
	if h == "" {
		return 0, limit - 1, false, true
	}
	spec, found := strings.CutPrefix(h, "bytes=")
	if !found || strings.Contains(spec, ",") {
		return 0, limit - 1, false, true
	}
	a, b, _ := strings.Cut(spec, "-")
	switch {
	case a == "":
		n, err := strconv.ParseInt(b, 10, 64)
		if err != nil || n <= 0 {
			return 0, 0, false, false
		}
		start, end = max(limit-n, 0), limit-1
	default:
		var err error
		start, err = strconv.ParseInt(a, 10, 64)
		if err != nil || start < 0 || start >= limit {
			return 0, 0, false, false
		}
		end = limit - 1
		if b != "" {
			e, err := strconv.ParseInt(b, 10, 64)
			if err != nil || e < start {
				return 0, 0, false, false
			}
			end = min(e, limit-1)
		}
	}
	return start, end, true, true
}

// handleContentPurchase starts buying a paid post.
func (s *Server) handleContentPurchase(w http.ResponseWriter, r *http.Request) {
	c := auth.FromContext(r.Context())
	item, err := s.Store.PublishedContent(r.Context(), chi.URLParam(r, "id"))
	if err != nil {
		storeErr(w, err)
		return
	}
	if item.PriceMinor <= 0 {
		writeErr(w, http.StatusConflict, "This one is free.")
		return
	}
	if s.ownsContent(r.Context(), c, item) {
		writeErr(w, http.StatusConflict, "You already have this.")
		return
	}
	info, err := s.startPurchase(r, c.Subject, postgres.PurchaseContent, item.ID, brand.Name+": "+item.Title, item.PriceMinor, item.Currency)
	if err != nil {
		writePurchaseErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, info)
}

// handleMyLibrary lists the posts the traveller has bought.
func (s *Server) handleMyLibrary(w http.ResponseWriter, r *http.Request) {
	c := auth.FromContext(r.Context())
	items, err := s.Store.UnlockedContent(r.Context(), c.Subject)
	if err != nil {
		storeErr(w, err)
		return
	}
	for i := range items {
		items[i] = publicContent(s.signContent(items[i]))
		items[i].Owned = true
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}

// handleAdminContentPricing sets a post's price and preview length.
func (s *Server) handleAdminContentPricing(w http.ResponseWriter, r *http.Request) {
	var req struct {
		PriceMinor     int64 `json:"priceMinor"`
		PreviewSeconds int   `json:"previewSeconds"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	if req.PriceMinor < 0 || req.PriceMinor > 10_000_000 || req.PreviewSeconds < 0 || req.PreviewSeconds > 600 {
		writeErr(w, http.StatusBadRequest, "Price must be 0 to LKR 100,000 and the preview 0 to 600 seconds.")
		return
	}
	if req.PriceMinor > 0 && req.PriceMinor < 10_000 {
		writeErr(w, http.StatusBadRequest, "Paid posts cost at least LKR 100.")
		return
	}
	id := chi.URLParam(r, "id")
	if err := s.Store.SetContentPricing(r.Context(), id, req.PriceMinor, req.PreviewSeconds); err != nil {
		storeErr(w, err)
		return
	}
	s.logAdminAction(r.Context(), "content.pricing", "content", id, req)
	item, err := s.Store.ContentByID(r.Context(), id)
	if err != nil {
		storeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, s.studioResponse(r.Context(), item))
}

// usdHint fills ApproxUSDMinor on paid LKR posts from the current rate.
func (s *Server) usdHint(ctx context.Context, items []domain.ContentItem) {
	var rate int64 = -1
	for i := range items {
		if items[i].PriceMinor <= 0 || items[i].Currency != "LKR" {
			continue
		}
		if rate < 0 {
			rate = 0
			if fx, err := s.Store.FxRate(ctx, "USD"); err == nil && fx.LKRPerUnitMicros > 0 {
				rate = fx.LKRPerUnitMicros
			}
		}
		if rate > 0 {
			items[i].ApproxUSDMinor = (items[i].PriceMinor*1_000_000 + rate/2) / rate
		}
	}
}

// listContentForViewer prepares list items: list rows carry no body, so
// for paid posts only the audio path needs withholding.
func (s *Server) listContentForViewer(ctx context.Context, c *auth.Claims, items []domain.ContentItem) []domain.ContentItem {
	var paid []string
	for _, it := range items {
		if it.PriceMinor > 0 {
			paid = append(paid, it.ID)
		}
	}
	owned := map[string]bool{}
	if c != nil && len(paid) > 0 {
		var err error
		if owned, err = s.Store.UnlockedContentIDs(ctx, c.Subject, paid); err != nil {
			log.Printf("content: load unlocked posts user=%s (shown as locked): %v", c.Subject, err)
			owned = map[string]bool{}
		}
	}
	out := make([]domain.ContentItem, len(items))
	for i, it := range items {
		it = publicContent(s.signContent(it))
		if it.PriceMinor > 0 {
			isAuthorOrAdmin := c != nil && (c.Role == domain.RoleAdmin || (items[i].AuthorID != nil && *items[i].AuthorID == c.Subject))
			if owned[it.ID] || isAuthorOrAdmin {
				it.Owned = true
			} else {
				it = lockContent(it)
			}
		}
		out[i] = it
	}
	s.usdHint(ctx, out)
	return out
}
