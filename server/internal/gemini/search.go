package gemini

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// WebSource is one web page a grounded answer was built from.
type WebSource struct {
	Title string `json:"title"`
	URL   string `json:"url"`
}

// WebSearchResult is a short answer from Google Search grounding, the pages
// it came from, and the searches Google ran for it.
type WebSearchResult struct {
	Summary string      `json:"summary"`
	Sources []WebSource `json:"sources"`
	Queries []string    `json:"queries"`
}

// webSearchMaxSources caps how many pages come back with one answer.
const webSearchMaxSources = 5

const webSearchInstruction = `You research facts for a local guide app in Sri Lanka. Today is %s.
Answer the question in at most 120 words: the key facts, dates, times, names and prices.
Plain text, no links, no lists of URLs. If the web doesn't say, reply that you couldn't find it.`

// WebSearch answers query with Google Search grounding: a separate
// generateContent call on the chat model with the google_search tool. The
// Local Guide runs on the OpenAI-compatible endpoint, which can't carry
// Google's built-in search tool next to function tools, so the guide offers
// web_search as a function and calls this for it.
func (c *Client) WebSearch(ctx context.Context, query string) (WebSearchResult, *Usage, error) {
	ctx, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()

	reqBody := map[string]any{
		"systemInstruction": map[string]any{"parts": []any{map[string]any{
			"text": fmt.Sprintf(webSearchInstruction, time.Now().Format("Monday 2 January 2006")),
		}}},
		"contents": []any{map[string]any{
			"role":  "user",
			"parts": []any{map[string]any{"text": query}},
		}},
		"tools": []any{map[string]any{"google_search": map[string]any{}}},
	}
	body, err := json.Marshal(reqBody)
	if err != nil {
		return WebSearchResult{}, nil, err
	}
	res, err := post(ctx, fmt.Sprintf(generateEndpointFmt, c.ChatModel), body, c.apiKey)
	if err != nil {
		return WebSearchResult{}, nil, fmt.Errorf("gemini web search request: %w", err)
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return WebSearchResult{}, nil, upstreamError("web search", res)
	}
	var raw groundedResponse
	if err := json.NewDecoder(res.Body).Decode(&raw); err != nil {
		return WebSearchResult{}, nil, fmt.Errorf("gemini decode web search response: %w", err)
	}
	out, usage := raw.result()
	return out, usage, nil
}

type groundedResponse struct {
	Candidates []struct {
		Content struct {
			Parts []struct {
				Text    string `json:"text"`
				Thought bool   `json:"thought"`
			} `json:"parts"`
		} `json:"content"`
		GroundingMetadata struct {
			WebSearchQueries []string `json:"webSearchQueries"`
			GroundingChunks  []struct {
				Web *struct {
					URI   string `json:"uri"`
					Title string `json:"title"`
				} `json:"web"`
			} `json:"groundingChunks"`
		} `json:"groundingMetadata"`
	} `json:"candidates"`
	UsageMetadata struct {
		PromptTokenCount     int `json:"promptTokenCount"`
		CandidatesTokenCount int `json:"candidatesTokenCount"`
		TotalTokenCount      int `json:"totalTokenCount"`
	} `json:"usageMetadata"`
}

// result keeps the answer text and the http(s) pages it cites, deduped and
// capped, in the order Google listed them.
func (r groundedResponse) result() (WebSearchResult, *Usage) {
	usage := &Usage{
		PromptTokens:     r.UsageMetadata.PromptTokenCount,
		CompletionTokens: r.UsageMetadata.CandidatesTokenCount,
		TotalTokens:      r.UsageMetadata.TotalTokenCount,
	}
	out := WebSearchResult{Sources: []WebSource{}, Queries: []string{}}
	if len(r.Candidates) == 0 {
		return out, usage
	}
	cand := r.Candidates[0]
	var sb strings.Builder
	for _, p := range cand.Content.Parts {
		if !p.Thought {
			sb.WriteString(p.Text)
		}
	}
	out.Summary = strings.TrimSpace(sb.String())
	seen := map[string]bool{}
	for _, ch := range cand.GroundingMetadata.GroundingChunks {
		if ch.Web == nil || len(out.Sources) >= webSearchMaxSources {
			continue
		}
		u, err := url.Parse(strings.TrimSpace(ch.Web.URI))
		if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" || seen[u.String()] {
			continue
		}
		seen[u.String()] = true
		title := strings.TrimSpace(ch.Web.Title)
		if title == "" {
			title = u.Host
		}
		out.Sources = append(out.Sources, WebSource{Title: title, URL: u.String()})
	}
	for _, q := range cand.GroundingMetadata.WebSearchQueries {
		if q = strings.TrimSpace(q); q != "" && len(out.Queries) < 3 {
			out.Queries = append(out.Queries, q)
		}
	}
	return out, usage
}
