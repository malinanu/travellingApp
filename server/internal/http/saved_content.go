package httpapi

// "Save to read later" for audio guides and stories: the traveller saves a
// post from its screen, and it shows on the Inspiration Board's Saved tab.
// The language and depth they had picked are kept, so the guide reopens on
// the same track.

import (
	"context"
	"errors"
	"log"
	"net/http"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/spotto/server/internal/auth"
	"github.com/spotto/server/internal/domain"
	"github.com/spotto/server/internal/store/postgres"
)

const defaultSavedGuidesMax = 200

// savedGuidesMax is how many posts one traveller may save to read later
// (SAVED_GUIDES_MAX, default 200).
func savedGuidesMax() int {
	if n, err := strconv.Atoi(strings.TrimSpace(os.Getenv("SAVED_GUIDES_MAX"))); err == nil && n >= 1 {
		return n
	}
	return defaultSavedGuidesMax
}

var guideLangRe = regexp.MustCompile(`^[a-z]{2,3}(-[a-z0-9]{2,8})?$`)

// normalizeGuidePick checks a saved language and depth; both may be empty
// (the guide then opens on the traveller's defaults).
func normalizeGuidePick(language, depth string) (string, string, bool) {
	language = strings.ToLower(strings.TrimSpace(language))
	depth = strings.ToLower(strings.TrimSpace(depth))
	if language != "" && !guideLangRe.MatchString(language) {
		return "", "", false
	}
	switch depth {
	case "", "quick", "standard", "in_depth":
	default:
		return "", "", false
	}
	return language, depth, true
}

type savedGuideView struct {
	Guide    domain.ContentItem `json:"guide"`
	Language string             `json:"language"`
	Depth    string             `json:"depth"`
	SavedAt  time.Time          `json:"savedAt"`
}

// savedGuideViews prepares saved posts for this traveller: paid posts they
// haven't bought stay locked, as in any list.
func (s *Server) savedGuideViews(ctx context.Context, c *auth.Claims, rows []postgres.SavedContent) []savedGuideView {
	items := make([]domain.ContentItem, len(rows))
	for i, r := range rows {
		items[i] = r.Item
	}
	items = s.listContentForViewer(ctx, c, items)
	out := make([]savedGuideView, len(rows))
	for i, r := range rows {
		out[i] = savedGuideView{Guide: items[i], Language: r.Language, Depth: r.Depth, SavedAt: r.SavedAt}
	}
	return out
}

// handleListSavedGuides is GET /me/saved-guides.
func (s *Server) handleListSavedGuides(w http.ResponseWriter, r *http.Request) {
	c := auth.FromContext(r.Context())
	max := savedGuidesMax()
	rows, err := s.Store.SavedContentList(r.Context(), c.Subject, max)
	if err != nil {
		writeInternalErr(w, err, "list saved guides user="+c.Subject)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": s.savedGuideViews(r.Context(), c, rows), "max": max})
}

// handleSaveGuide is PUT /me/saved-guides/{id}: saves a live post, or
// updates the remembered language and depth.
func (s *Server) handleSaveGuide(w http.ResponseWriter, r *http.Request) {
	c := auth.FromContext(r.Context())
	var req struct {
		Language string `json:"language"`
		Depth    string `json:"depth"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	lang, depth, ok := normalizeGuidePick(req.Language, req.Depth)
	if !ok {
		writeErr(w, http.StatusBadRequest, "Choose a language and depth from the list.")
		return
	}
	id := chi.URLParam(r, "id")
	max := savedGuidesMax()
	if err := s.Store.SaveContent(r.Context(), c.Subject, id, lang, depth, max); err != nil {
		if errors.Is(err, postgres.ErrSavedContentLimit) {
			writeErr(w, http.StatusConflict, "You've saved "+strconv.Itoa(max)+" guides. Remove one to save another.")
			return
		}
		storeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"saved": true, "language": lang, "depth": depth})
}

// handleUnsaveGuide is DELETE /me/saved-guides/{id}.
func (s *Server) handleUnsaveGuide(w http.ResponseWriter, r *http.Request) {
	c := auth.FromContext(r.Context())
	if err := s.Store.UnsaveContent(r.Context(), c.Subject, chi.URLParam(r, "id")); err != nil {
		storeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"saved": false})
}

// savedGuidesExport is the traveller's saved guides for GET /me/export.
func (s *Server) savedGuidesExport(ctx context.Context, userID string) []map[string]any {
	out := []map[string]any{}
	rows, err := s.Store.SavedContentList(ctx, userID, savedGuidesMax())
	if err != nil {
		// The export goes on without saved guides rather than failing whole.
		log.Printf("data export: saved guides left out (user_id=%s): %v", userID, err)
		return out
	}
	for _, r := range rows {
		out = append(out, map[string]any{
			"contentId": r.Item.ID, "title": r.Item.Title,
			"language": r.Language, "depth": r.Depth, "savedAt": r.SavedAt,
		})
	}
	return out
}
