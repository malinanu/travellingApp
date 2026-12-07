package httpapi

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestWriteJSONWithETag(t *testing.T) {
	payload := map[string]any{"items": []string{"a", "b"}, "hasMore": false}

	req1 := httptest.NewRequest(http.MethodGet, "/content", nil)
	rec1 := httptest.NewRecorder()
	writeJSONWithETag(rec1, req1, http.StatusOK, payload)

	if rec1.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", rec1.Code)
	}
	etag := rec1.Header().Get("ETag")
	if etag == "" {
		t.Fatal("expected non-empty ETag header")
	}
	if rec1.Body.Len() == 0 {
		t.Fatal("expected non-empty JSON body on 200")
	}

	// Matching If-None-Match should return 304 with empty body.
	req2 := httptest.NewRequest(http.MethodGet, "/content", nil)
	req2.Header.Set("If-None-Match", etag)
	rec2 := httptest.NewRecorder()
	writeJSONWithETag(rec2, req2, http.StatusOK, payload)

	if rec2.Code != http.StatusNotModified {
		t.Fatalf("expected 304, got %d", rec2.Code)
	}
	if rec2.Body.Len() != 0 {
		t.Fatalf("expected empty body on 304, got %d bytes", rec2.Body.Len())
	}

	// Weak ETag or multi-tag header should also match.
	req3 := httptest.NewRequest(http.MethodGet, "/content", nil)
	req3.Header.Set("If-None-Match", `"other", W/`+etag)
	rec3 := httptest.NewRecorder()
	writeJSONWithETag(rec3, req3, http.StatusOK, payload)
	if rec3.Code != http.StatusNotModified {
		t.Fatalf("expected 304 for multi-tag/weak If-None-Match, got %d", rec3.Code)
	}

	// Mismatched If-None-Match returns 200.
	req4 := httptest.NewRequest(http.MethodGet, "/content", nil)
	req4.Header.Set("If-None-Match", `"stale-tag"`)
	rec4 := httptest.NewRecorder()
	writeJSONWithETag(rec4, req4, http.StatusOK, payload)
	if rec4.Code != http.StatusOK {
		t.Fatalf("expected 200 for mismatched If-None-Match, got %d", rec4.Code)
	}
}
