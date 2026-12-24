package httpapi

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/go-chi/chi/v5"

	"github.com/spotto/server/internal/config"
	"github.com/spotto/server/internal/taxonomy"
)

func TestHandleTaxonomy(t *testing.T) {
	s := &Server{}
	r := chi.NewRouter()
	r.With(publicCORS).Get("/api/v1/taxonomy", s.handleTaxonomy)

	req := httptest.NewRequest(http.MethodGet, "/api/v1/taxonomy", nil)
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d", rec.Code)
	}
	if !bytes.Equal(rec.Body.Bytes(), taxonomy.Raw()) {
		t.Fatal("body is not the embedded taxonomy.json")
	}
	etag := rec.Header().Get("ETag")
	if etag != taxonomy.ETag() || len(etag) < 3 || etag[:2] == "W/" || etag[0] != '"' {
		t.Fatalf("ETag = %q, want a strong tag", etag)
	}
	if got := rec.Header().Get("Cache-Control"); got != taxonomyCacheControl {
		t.Errorf("Cache-Control = %q", got)
	}
	if got := rec.Header().Get("Access-Control-Allow-Origin"); got != "*" {
		t.Errorf("CORS = %q", got)
	}
	if got := rec.Header().Get("Content-Type"); got != "application/json; charset=utf-8" {
		t.Errorf("Content-Type = %q", got)
	}
	var doc struct {
		Version   string `json:"version"`
		Occasions []struct {
			ID string `json:"id"`
		} `json:"occasions"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &doc); err != nil || doc.Version == "" || len(doc.Occasions) != 30 { // 19 local + 11 visitor
		t.Fatalf("decode: %v %+v", err, doc)
	}
	if rec.Header().Get("X-Taxonomy-Version") != doc.Version {
		t.Errorf("X-Taxonomy-Version = %q", rec.Header().Get("X-Taxonomy-Version"))
	}

	// A client holding the current copy gets a bodiless 304.
	for _, inm := range []string{etag, "W/" + etag, `"old", ` + etag} {
		req = httptest.NewRequest(http.MethodGet, "/api/v1/taxonomy", nil)
		req.Header.Set("If-None-Match", inm)
		rec = httptest.NewRecorder()
		r.ServeHTTP(rec, req)
		if rec.Code != http.StatusNotModified || rec.Body.Len() != 0 {
			t.Errorf("If-None-Match %s: status %d, %d bytes", inm, rec.Code, rec.Body.Len())
		}
		if rec.Header().Get("ETag") != etag {
			t.Errorf("304 without ETag")
		}
	}

	// A stale copy gets the full body.
	req = httptest.NewRequest(http.MethodGet, "/api/v1/taxonomy", nil)
	req.Header.Set("If-None-Match", `"stale"`)
	rec = httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || rec.Body.Len() != len(taxonomy.Raw()) {
		t.Errorf("stale: status %d, %d bytes", rec.Code, rec.Body.Len())
	}
}

// The route is wired into the real router, outside the signed-in group.
func TestTaxonomyRouteIsPublic(t *testing.T) {
	s := &Server{}
	h := s.Router(config.Config{CORSOrigins: []string{"http://localhost:3000"}})
	req := httptest.NewRequest(http.MethodGet, "/api/v1/taxonomy", nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || !bytes.Equal(rec.Body.Bytes(), taxonomy.Raw()) {
		t.Fatalf("GET /api/v1/taxonomy without a session: status %d", rec.Code)
	}
}
