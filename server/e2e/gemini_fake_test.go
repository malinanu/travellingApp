//go:build e2e

package e2e

import (
	"encoding/json"
	"math"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
)

// fakeGeminiKey is the made-up API key the binaries send to the stand-in.
const fakeGeminiKey = "e2e-made-up-gemini-key"

// geminiTopics are what the stand-in's embeddings "understand": a text gets
// one unit for each topic whose words it holds, so texts about the same
// topic point the same way and texts about different topics are at right
// angles. Real embeddings are richer, but the search code can't tell.
var geminiTopics = [][]string{
	{"espresso", "coffee", "latte", "barista", "roastery"},
	{"yoga", "pilates", "stretch", "meditation"},
	{"surf", "surfing", "waves", "surfboard"},
	{"curry", "kottu", "hoppers", "rice"},
}

// fakeGemini stands in for Google's Gemini API: batchEmbedContents answers
// with topic vectors (768 numbers, like the real model), and the two chat
// endpoints (generateContent and the OpenAI-style chat/completions the
// Local Guide uses) answer with one fixed line naming the topic of the
// newest user message, with no tool calls and no web search. Anything else is a 404, so
// other features fail as if Gemini were down.
type fakeGemini struct {
	*httptest.Server
	mu     sync.Mutex
	embeds []string // every text embedded, in order
	chats  []string // the newest user message of every generateContent call
	badKey int      // calls without the made-up key
}

func newFakeGemini() *fakeGemini {
	f := &fakeGemini{}
	f.Server = httptest.NewServer(http.HandlerFunc(f.serve))
	return f
}

func (f *fakeGemini) serve(w http.ResponseWriter, r *http.Request) {
	if r.Header.Get("x-goog-api-key") != fakeGeminiKey && r.Header.Get("Authorization") != "Bearer "+fakeGeminiKey {
		f.mu.Lock()
		f.badKey++
		f.mu.Unlock()
		http.Error(w, `{"error":{"message":"API key not valid"}}`, http.StatusBadRequest)
		return
	}
	if r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, ":generateContent") {
		f.serveGenerate(w, r)
		return
	}
	if r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/openai/chat/completions") {
		f.serveChatCompletion(w, r)
		return
	}
	if r.Method != http.MethodPost || !strings.HasSuffix(r.URL.Path, ":batchEmbedContents") {
		http.Error(w, `{"error":{"message":"not in the e2e stand-in"}}`, http.StatusNotFound)
		return
	}
	var req struct {
		Requests []struct {
			Content struct {
				Parts []struct {
					Text string `json:"text"`
				} `json:"parts"`
			} `json:"content"`
			OutputDimensionality int `json:"outputDimensionality"`
		} `json:"requests"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, `{"error":{"message":"bad json"}}`, http.StatusBadRequest)
		return
	}
	type emb struct {
		Values []float64 `json:"values"`
	}
	out := struct {
		Embeddings []emb `json:"embeddings"`
	}{}
	for _, q := range req.Requests {
		var text string
		for _, p := range q.Content.Parts {
			text += p.Text + " "
		}
		dims := q.OutputDimensionality
		if dims <= 0 {
			dims = 768
		}
		out.Embeddings = append(out.Embeddings, emb{topicVector(text, dims)})
		f.mu.Lock()
		f.embeds = append(f.embeds, strings.TrimSpace(text))
		f.mu.Unlock()
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(out)
}

func topicVector(text string, dims int) []float64 {
	v := make([]float64, dims)
	words := strings.FieldsFunc(strings.ToLower(text), func(r rune) bool {
		return !(r >= 'a' && r <= 'z')
	})
	seen := map[string]bool{}
	for _, w := range words {
		seen[w] = true
	}
	any := false
	for i, topic := range geminiTopics {
		for _, w := range topic {
			if seen[w] {
				v[i] = 1
				any = true
				break
			}
		}
	}
	if !any {
		v[dims-1] = 1 // about nothing we know: points away from every topic
	}
	var n float64
	for _, x := range v {
		n += x * x
	}
	n = math.Sqrt(n)
	for i := range v {
		v[i] /= n
	}
	return v
}

// embedded reports whether the stand-in has embedded a text holding want.
func (f *fakeGemini) embedded(want string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, e := range f.embeds {
		if strings.Contains(e, want) {
			return true
		}
	}
	return false
}

// fakeGuideReply is how every stand-in chat answer starts.
const fakeGuideReply = "Stand-in guide reply about"

func (f *fakeGemini) serveGenerate(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Contents []struct {
			Role  string `json:"role"`
			Parts []struct {
				Text string `json:"text"`
			} `json:"parts"`
		} `json:"contents"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, `{"error":{"message":"bad json"}}`, http.StatusBadRequest)
		return
	}
	var last string
	for _, c := range req.Contents {
		for _, p := range c.Parts {
			if c.Role == "user" && strings.TrimSpace(p.Text) != "" {
				last = p.Text
			}
		}
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]any{
		"candidates": []any{map[string]any{
			"content":      map[string]any{"role": "model", "parts": []any{map[string]any{"text": f.answer(last)}}},
			"finishReason": "STOP",
		}},
		"usageMetadata": map[string]any{"promptTokenCount": 10, "candidatesTokenCount": 8, "totalTokenCount": 18},
	})
}

func (f *fakeGemini) serveChatCompletion(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Messages []struct {
			Role    string `json:"role"`
			Content string `json:"content"`
		} `json:"messages"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, `{"error":{"message":"bad json"}}`, http.StatusBadRequest)
		return
	}
	var last string
	for _, m := range req.Messages {
		if m.Role == "user" && strings.TrimSpace(m.Content) != "" {
			last = m.Content
		}
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]any{
		"choices": []any{map[string]any{
			"index":         0,
			"message":       map[string]any{"role": "assistant", "content": f.answer(last)},
			"finish_reason": "stop",
		}},
		"usage": map[string]any{"prompt_tokens": 10, "completion_tokens": 8, "total_tokens": 18},
	})
}

// answer records the newest user message and returns the stand-in's reply.
func (f *fakeGemini) answer(last string) string {
	f.mu.Lock()
	f.chats = append(f.chats, last)
	f.mu.Unlock()
	names := []string{"coffee", "yoga", "surfing", "curry"}
	v := topicVector(last, len(geminiTopics)+1)
	for i := range geminiTopics {
		if v[i] > 0 {
			return fakeGuideReply + " " + names[i] + "."
		}
	}
	return fakeGuideReply + " nothing in particular."
}

// chatted reports whether a chat call's newest user message held want.
func (f *fakeGemini) chatted(want string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, c := range f.chats {
		if strings.Contains(c, want) {
			return true
		}
	}
	return false
}
