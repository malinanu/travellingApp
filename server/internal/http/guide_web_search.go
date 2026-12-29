package httpapi

// Local Guide web search (product scope 6.2: "combine public internet-based
// information with the app's internal data"). The guide offers a web_search
// function tool; running it makes a separate Gemini call with Google Search
// grounding (gemini.Client.WebSearch) and hands the model a short summary.
// The pages the answer came from go back to the app as sources, shown as
// links under the reply.
//
// Admins switch it on/off and set a daily cap on the Local Guide page
// (platform_settings "guide_web_search"). The cap is a per-day counter in
// Redis, shared by every API instance; when Redis fails it falls back to a
// per-instance counter, as the rate limiters do.

import (
	"context"
	"encoding/json"
	"log"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/spotto/server/internal/domain"
	"github.com/spotto/server/internal/gemini"
	"github.com/spotto/server/internal/rkeys"
)

const guideWebSearchTool = "web_search"

// guideMaxWebSearchesPerReply stops one reply from spending the day's
// searches in a loop.
const guideMaxWebSearchesPerReply = 2

// guideMaxSourcesPerReply caps the links shown under one reply.
const guideMaxSourcesPerReply = 5

// guideWebSearchMaxCap bounds what an admin can enter (Google bills
// grounded requests; this is a typo guard, not a business limit).
const guideWebSearchMaxCap = 100_000

// guideWebSearchSettingsTTL bounds how long a saved switch takes to reach
// other API instances (the saving instance clears its copy at once).
const guideWebSearchSettingsTTL = 15 * time.Second

// sriLankaZone fixes the cap's day to Sri Lanka time (UTC+5:30, no DST),
// without depending on tzdata in the container.
var sriLankaZone = time.FixedZone("Asia/Colombo", 5*3600+1800)

// guideWebSearcher is the part of the Gemini client web search uses;
// tests replace it.
type guideWebSearcher interface {
	WebSearch(ctx context.Context, query string) (gemini.WebSearchResult, *gemini.Usage, error)
}

func (s *Server) webSearchAPI() guideWebSearcher {
	if s.webSearcher != nil {
		return s.webSearcher
	}
	return s.Gemini
}

// guideWebSearchState caches the admin setting and holds the fallback
// counter. Its zero value is ready to use.
type guideWebSearchState struct {
	mu    sync.Mutex
	cfg   *domain.GuideWebSearchSettings
	at    time.Time
	day   string
	count int64
}

func (s *Server) guideWebSearchSettings(ctx context.Context) domain.GuideWebSearchSettings {
	st := &s.guideWebSearch
	st.mu.Lock()
	defer st.mu.Unlock()
	if st.cfg != nil && time.Since(st.at) < guideWebSearchSettingsTTL {
		return *st.cfg
	}
	cfg, err := s.Store.GetGuideWebSearch(ctx)
	if err != nil {
		log.Printf("guide web search: load settings (keeping the last good copy, if any): %v", err)
	}
	if err != nil && st.cfg != nil {
		return *st.cfg // keep the last good copy through a DB blip
	}
	st.cfg, st.at = &cfg, time.Now()
	return cfg
}

func (s *Server) invalidateGuideWebSearchSettings() {
	s.guideWebSearch.mu.Lock()
	s.guideWebSearch.cfg = nil
	s.guideWebSearch.mu.Unlock()
}

func guideWebSearchDay(now time.Time) string { return now.In(sriLankaZone).Format("2006-01-02") }

func guideWebSearchKey(day string) string { return rkeys.K("guide", "websearch", day) }

// takeGuideWebSearch counts one search against today's cap and reports
// whether it is allowed. The Redis key outlives its day by a couple of
// hours and is never reused, so no reset is needed.
func (s *Server) takeGuideWebSearch(ctx context.Context, dailyCap int) bool {
	day := guideWebSearchDay(time.Now())
	if s.Cache != nil && s.Cache.IsRedis() {
		cctx, cancel := context.WithTimeout(ctx, sharedStoreTimeout)
		n, err := s.Cache.IncrWithWindow(cctx, guideWebSearchKey(day), 26*time.Hour)
		cancel()
		if err == nil {
			return n <= int64(dailyCap)
		}
	}
	st := &s.guideWebSearch
	st.mu.Lock()
	defer st.mu.Unlock()
	if st.day != day {
		st.day, st.count = day, 0
	}
	st.count++
	return st.count <= int64(dailyCap)
}

// guideWebSearchesToday is today's count for the admin page (and to stop
// offering the tool once the cap is reached).
func (s *Server) guideWebSearchesToday(ctx context.Context) int64 {
	day := guideWebSearchDay(time.Now())
	if s.Cache != nil && s.Cache.IsRedis() {
		cctx, cancel := context.WithTimeout(ctx, sharedStoreTimeout)
		b, ok, err := s.Cache.Get(cctx, guideWebSearchKey(day))
		cancel()
		if err == nil {
			if !ok {
				return 0
			}
			var n int64
			if json.Unmarshal(b, &n) == nil {
				return n
			}
		}
	}
	st := &s.guideWebSearch
	st.mu.Lock()
	defer st.mu.Unlock()
	if st.day != day {
		return 0
	}
	return st.count
}

// guideWebSearchOffered reports whether this reply may use web search: on
// in the admin panel, Gemini configured, and today's cap not yet reached.
func (s *Server) guideWebSearchOffered(ctx context.Context) bool {
	if s.GeminiAPIKey == "" && s.webSearcher == nil {
		return false
	}
	cfg := s.guideWebSearchSettings(ctx)
	return cfg.Enabled && cfg.DailyCap > 0 && s.guideWebSearchesToday(ctx) < int64(cfg.DailyCap)
}

// guideToolsFor is the guide's tool list, with web_search only when offered.
func guideToolsFor(webSearch bool) []gemini.Tool {
	tools := guideTools()
	if webSearch {
		tools = append(tools, gemini.Tool{
			Type: "function",
			Function: gemini.ToolFunction{
				Name: guideWebSearchTool,
				Description: "Search the public web (Google) for things outside this app's own listings: news, " +
					"festivals and holidays, closures, transport (trains, buses, ferries), opening news, safety, " +
					"local customs and general local knowledge. Not for finding places to go — use search_places, " +
					"find_places and search_events for that. Returns a short summary and the sources' titles.",
				Parameters: map[string]any{
					"type": "object",
					"properties": map[string]any{
						"query": map[string]any{"type": "string",
							"description": "A specific web search, with the town and month/year when they matter " +
								"(e.g. 'Kandy Esala Perahera 2026 dates', 'Colombo to Ella train timetable')."},
					},
					"required": []string{"query"},
				},
			},
		})
	}
	return tools
}

// guideWebSearchPrompt is added to the system prompt when web_search is
// offered: Spotto's own data first for where to go, the web for the rest.
const guideWebSearchPrompt = `

WEB SEARCH (web_search tool):
- For where to go, eat, stay, work or what to do, ALWAYS use the app's own tools first (search_places, find_places, search_events — they include live deals and vendor events) and recommend those places by name. Never recommend a place you only found on the web when the app's tools returned a fitting one.
- Use web_search for what the app's data can't answer: news, festivals and public holidays, closures, roadworks and weather warnings, transport (trains, buses, ferries, tuk-tuk prices), opening news, entry rules, local customs and general local knowledge — or when the app's tools found nothing fitting.
- Keep web facts short and say they're from the web (e.g. "From what I can see online, …"). Don't paste links; the app shows the sources under your reply.
- If web_search says it's unavailable, answer from the app's data and what you know, without mentioning limits.`

// guideWebSearchRun is what one reply's web searches gathered.
type guideWebSearchRun struct {
	calls   int
	Sources []gemini.WebSource
	Queries []string
}

// runGuideWebSearch executes one web_search tool call and returns the
// model-facing JSON. Sources are collected on run, not shown to the model
// (it is told not to write links).
func (s *Server) runGuideWebSearch(ctx context.Context, tc gemini.ToolCall, run *guideWebSearchRun) string {
	var args struct {
		Query string `json:"query"`
	}
	_ = json.Unmarshal([]byte(tc.Function.Arguments), &args)
	query := strings.TrimSpace(args.Query)
	if query == "" {
		return `{"error":"query is required"}`
	}
	if len([]rune(query)) > 300 {
		query = string([]rune(query)[:300])
	}
	cfg := s.guideWebSearchSettings(ctx)
	if !cfg.Enabled {
		return `{"error":"web search is unavailable"}`
	}
	if run.calls >= guideMaxWebSearchesPerReply {
		return `{"error":"web search is unavailable for the rest of this reply; answer with what you have"}`
	}
	run.calls++
	if !s.takeGuideWebSearch(ctx, cfg.DailyCap) {
		return `{"error":"web search is unavailable"}`
	}
	start := time.Now()
	res, usage, err := s.webSearchAPI().WebSearch(ctx, query)
	model := ""
	if s.Gemini != nil {
		model = s.Gemini.ChatModel
	}
	s.recordAIUsage(ctx, aiFeatureGuideWebSearch, "chat", model, 1, usage, start, err)
	if err != nil {
		log.Printf("guide web search: search failed: %v", err)
		return `{"error":"web search failed"}`
	}
	if res.Summary == "" {
		return `{"summary":"Nothing found on the web for that.","sources":[]}`
	}
	titles := make([]string, 0, len(res.Sources))
	for _, src := range res.Sources {
		if !hasSource(run.Sources, src.URL) && len(run.Sources) < guideMaxSourcesPerReply {
			run.Sources = append(run.Sources, src)
		}
		titles = append(titles, src.Title)
	}
	for _, q := range res.Queries {
		if len(run.Queries) < 3 {
			run.Queries = append(run.Queries, q)
		}
	}
	b, _ := json.Marshal(map[string]any{"summary": res.Summary, "sources": titles})
	return string(b)
}

func hasSource(list []gemini.WebSource, url string) bool {
	for _, s := range list {
		if s.URL == url {
			return true
		}
	}
	return false
}

// withWebSources adds a reply's sources to the payload that is stored with
// the message, so a resumed conversation shows them again. A reply with no
// card gets a payload holding only sources (empty type), which older app
// builds ignore.
func withWebSources(p *guidePayload, sources []gemini.WebSource, queries []string) *guidePayload {
	if len(sources) == 0 {
		return p
	}
	out := guidePayload{}
	if p != nil {
		out = *p
	}
	out.Sources = sources
	out.SearchQueries = queries
	return &out
}

// guideCardPayload drops a sources-only payload, which is not a card.
func guideCardPayload(p *guidePayload) *guidePayload {
	if p == nil || (p.Questions == nil && p.Plan == nil && p.Calendar == nil) {
		return nil
	}
	return p
}

// ── Admin ────────────────────────────────────────────────────────────────

func (s *Server) guideWebSearchAdminView(ctx context.Context) map[string]any {
	cfg := s.guideWebSearchSettings(ctx)
	return map[string]any{
		"enabled":   cfg.Enabled,
		"dailyCap":  cfg.DailyCap,
		"usedToday": s.guideWebSearchesToday(ctx),
	}
}

func (s *Server) handleAdminPutGuideWebSearch(w http.ResponseWriter, r *http.Request) {
	var body domain.GuideWebSearchSettings
	if !readJSON(w, r, &body) {
		return
	}
	if body.DailyCap < 1 || body.DailyCap > guideWebSearchMaxCap {
		writeErr(w, http.StatusBadRequest, "The daily web search cap must be between 1 and 100,000.")
		return
	}
	before, _ := s.Store.GetGuideWebSearch(r.Context())
	if err := s.Store.SetGuideWebSearch(r.Context(), body); err != nil {
		storeErr(w, err)
		return
	}
	s.invalidateGuideWebSearchSettings()
	s.logAdminAction(r.Context(), "local_guide.web_search", "settings", "guide_web_search",
		map[string]any{"from": before, "to": body})
	writeJSON(w, http.StatusOK, s.guideWebSearchAdminView(r.Context()))
}
