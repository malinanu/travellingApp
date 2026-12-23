package httpapi

// GET /api/v1/taxonomy: the shared tag list (internal/taxonomy) that the
// app, vendor portal and admin read so every screen uses the same IDs.
// Public, because onboarding shows it before sign-in. The body is the
// embedded taxonomy.json byte for byte; it only changes with a deploy, so
// clients cache it and re-check with If-None-Match.

import (
	"net/http"
	"strconv"

	"github.com/spotto/server/internal/taxonomy"
)

const taxonomyCacheControl = "public, max-age=3600"

func (s *Server) handleTaxonomy(w http.ResponseWriter, r *http.Request) {
	etag := taxonomy.ETag()
	w.Header().Set("ETag", etag)
	w.Header().Set("Cache-Control", taxonomyCacheControl)
	w.Header().Set("X-Taxonomy-Version", taxonomy.Get().Version)
	if etagMatches(r.Header.Get("If-None-Match"), etag) {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	body := taxonomy.Raw()
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Content-Length", strconv.Itoa(len(body)))
	w.WriteHeader(http.StatusOK)
	if r.Method != http.MethodHead {
		_, _ = w.Write(body)
	}
}
