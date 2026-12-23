package gemini

import (
	"encoding/json"
	"testing"
)

const groundedBody = `{
  "candidates": [{
    "content": {"parts": [
      {"text": "thinking...", "thought": true},
      {"text": "The Esala Perahera in Kandy runs from 1 to 11 August. "},
      {"text": "Expect road closures near the temple."}
    ]},
    "groundingMetadata": {
      "webSearchQueries": ["Kandy Esala Perahera 2026 dates"],
      "groundingChunks": [
        {"web": {"uri": "https://vertexaisearch.cloud.google.com/grounding-api-redirect/abc", "title": "sltda.gov.lk"}},
        {"web": {"uri": "https://vertexaisearch.cloud.google.com/grounding-api-redirect/abc", "title": "duplicate"}},
        {"web": {"uri": "javascript:alert(1)", "title": "bad"}},
        {"web": {"uri": "https://example.lk/perahera", "title": ""}},
        {"retrievedContext": {}}
      ]
    }
  }],
  "usageMetadata": {"promptTokenCount": 40, "candidatesTokenCount": 30, "totalTokenCount": 90}
}`

func TestGroundedResponseResult(t *testing.T) {
	var raw groundedResponse
	if err := json.Unmarshal([]byte(groundedBody), &raw); err != nil {
		t.Fatal(err)
	}
	res, usage := raw.result()
	if res.Summary != "The Esala Perahera in Kandy runs from 1 to 11 August. Expect road closures near the temple." {
		t.Fatalf("summary = %q", res.Summary)
	}
	if len(res.Sources) != 2 {
		t.Fatalf("sources = %+v, want 2 (deduped, http(s) only)", res.Sources)
	}
	if res.Sources[0].Title != "sltda.gov.lk" || res.Sources[1].Title != "example.lk" {
		t.Fatalf("source titles = %+v (empty title falls back to host)", res.Sources)
	}
	if len(res.Queries) != 1 || res.Queries[0] != "Kandy Esala Perahera 2026 dates" {
		t.Fatalf("queries = %v", res.Queries)
	}
	if usage.TotalTokens != 90 || usage.PromptTokens != 40 {
		t.Fatalf("usage = %+v", usage)
	}
}

func TestGroundedResponseEmpty(t *testing.T) {
	res, _ := groundedResponse{}.result()
	if res.Summary != "" || res.Sources == nil || len(res.Sources) != 0 {
		t.Fatalf("empty result = %+v", res)
	}
}
