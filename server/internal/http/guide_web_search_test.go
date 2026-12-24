package httpapi

import (
	"context"
	"encoding/json"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/spotto/server/internal/domain"
	"github.com/spotto/server/internal/gemini"
)

// fakeWebSearch answers every web search with the same grounded result.
type fakeWebSearch struct {
	mu      sync.Mutex
	queries []string
}

func (f *fakeWebSearch) WebSearch(_ context.Context, q string) (gemini.WebSearchResult, *gemini.Usage, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.queries = append(f.queries, q)
	return gemini.WebSearchResult{
		Summary: "The Kandy Esala Perahera runs 1-11 August; roads near the temple close in the evenings.",
		Sources: []gemini.WebSource{
			{Title: "sltda.gov.lk", URL: "https://example.invalid/a"},
			{Title: "dailymirror.lk", URL: "https://example.invalid/b"},
		},
		Queries: []string{q},
	}, &gemini.Usage{PromptTokens: 10, CompletionTokens: 20, TotalTokens: 30}, nil
}

func (f *fakeWebSearch) calls() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.queries)
}

// fakeGuideChat plays a scripted model: each Complete returns the next
// reply and records the tools it was offered.
type fakeGuideChat struct {
	mu      sync.Mutex
	replies []gemini.Message
	tools   [][]string
	prompts []string
}

func (f *fakeGuideChat) Complete(_ context.Context, msgs []gemini.Message, tools []gemini.Tool) (*gemini.Message, *gemini.Usage, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var names []string
	for _, t := range tools {
		names = append(names, t.Function.Name)
	}
	f.tools = append(f.tools, names)
	f.prompts = append(f.prompts, msgs[0].Content)
	r := f.replies[0]
	if len(f.replies) > 1 {
		f.replies = f.replies[1:]
	}
	return &r, &gemini.Usage{PromptTokens: 5, CompletionTokens: 5, TotalTokens: 10}, nil
}

func webSearchCall(query string) gemini.Message {
	args, _ := json.Marshal(map[string]string{"query": query})
	return gemini.Message{Role: "assistant", ToolCalls: []gemini.ToolCall{{
		ID: "call_1", Type: "function",
		Function: gemini.FunctionCall{Name: guideWebSearchTool, Arguments: string(args)},
	}}}
}

func newWebSearchServer(cfg domain.GuideWebSearchSettings) (*Server, *fakeWebSearch) {
	ws := &fakeWebSearch{}
	s := &Server{webSearcher: ws}
	s.guideWebSearch.cfg, s.guideWebSearch.at = &cfg, time.Now()
	return s, ws
}

func hasTool(names []string, want string) bool {
	for _, n := range names {
		if n == want {
			return true
		}
	}
	return false
}

func TestGuideToolsForWebSearch(t *testing.T) {
	if hasTool(toolNames(guideToolsFor(false)), guideWebSearchTool) {
		t.Fatal("web_search offered while switched off")
	}
	on := toolNames(guideToolsFor(true))
	if !hasTool(on, guideWebSearchTool) || !hasTool(on, "search_places") || !hasTool(on, "search_events") {
		t.Fatalf("tools with web search = %v", on)
	}
}

func toolNames(tools []gemini.Tool) []string {
	var out []string
	for _, t := range tools {
		out = append(out, t.Function.Name)
	}
	return out
}

// The tool is offered only when the admin switch is on and today's cap
// isn't used up; the Spotto-first rules go into the prompt with it.
func TestGuideChatOffersWebSearchOnlyWhenEnabled(t *testing.T) {
	for _, tc := range []struct {
		name string
		cfg  domain.GuideWebSearchSettings
		want bool
	}{
		{"on", domain.GuideWebSearchSettings{Enabled: true, DailyCap: 500}, true},
		{"off", domain.GuideWebSearchSettings{Enabled: false, DailyCap: 500}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, _ := newWebSearchServer(tc.cfg)
			chat := &fakeGuideChat{replies: []gemini.Message{{Role: "assistant", Content: "Hi!"}}}
			s.chatCompleter = chat
			if _, _, err := s.runGuideChat(context.Background(), "", nil, "hello", guideLocation{}); err != nil {
				t.Fatal(err)
			}
			if got := hasTool(chat.tools[0], guideWebSearchTool); got != tc.want {
				t.Fatalf("web_search offered = %v, want %v (tools %v)", got, tc.want, chat.tools[0])
			}
			if got := strings.Contains(chat.prompts[0], "ALWAYS use the app's own tools first"); got != tc.want {
				t.Fatalf("Spotto-first web search rules in prompt = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestGuideChatStopsOfferingWebSearchAtCap(t *testing.T) {
	s, _ := newWebSearchServer(domain.GuideWebSearchSettings{Enabled: true, DailyCap: 1})
	if !s.guideWebSearchOffered(context.Background()) {
		t.Fatal("web search not offered with searches left")
	}
	if !s.takeGuideWebSearch(context.Background(), 1) {
		t.Fatal("first search refused")
	}
	if s.guideWebSearchOffered(context.Background()) {
		t.Fatal("web search still offered after the daily cap was used")
	}
}

// A reply that searches the web returns the sources with the answer.
func TestGuideChatReturnsWebSources(t *testing.T) {
	s, ws := newWebSearchServer(domain.GuideWebSearchSettings{Enabled: true, DailyCap: 500})
	s.chatCompleter = &fakeGuideChat{replies: []gemini.Message{
		webSearchCall("Kandy Esala Perahera 2026 dates"),
		{Role: "assistant", Content: "From what I can see online, the Perahera runs 1-11 August."},
	}}
	res, meta, err := s.runGuideChat(context.Background(), "", nil, "When is the Kandy Perahera?", guideLocation{})
	if err != nil {
		t.Fatal(err)
	}
	if ws.calls() != 1 {
		t.Fatalf("web searches = %d, want 1", ws.calls())
	}
	if len(res.Sources) != 2 || res.Sources[0].URL != "https://example.invalid/a" {
		t.Fatalf("sources = %+v", res.Sources)
	}
	if len(res.SearchQueries) != 1 {
		t.Fatalf("search queries = %v", res.SearchQueries)
	}
	if !hasTool(meta.ToolsUsed, guideWebSearchTool) {
		t.Fatalf("tools used = %v", meta.ToolsUsed)
	}
	if got := s.guideWebSearchesToday(context.Background()); got != 1 {
		t.Fatalf("searches today = %d, want 1", got)
	}
}

func TestRunGuideWebSearchEnforcesDailyCap(t *testing.T) {
	s, ws := newWebSearchServer(domain.GuideWebSearchSettings{Enabled: true, DailyCap: 2})
	ctx := context.Background()
	call := webSearchCall("Galle Literary Festival dates").ToolCalls[0]
	for i := 0; i < 2; i++ {
		var run guideWebSearchRun
		if out := s.runGuideWebSearch(ctx, call, &run); !strings.Contains(out, "summary") {
			t.Fatalf("search %d refused: %s", i+1, out)
		}
	}
	var run guideWebSearchRun
	out := s.runGuideWebSearch(ctx, call, &run)
	if !strings.Contains(out, "unavailable") || len(run.Sources) != 0 {
		t.Fatalf("search past the cap = %s, sources %v", out, run.Sources)
	}
	if ws.calls() != 2 {
		t.Fatalf("Gemini called %d times, want 2 (the third is over the cap)", ws.calls())
	}
}

func TestRunGuideWebSearchCapUsesRedis(t *testing.T) {
	s, ws := newWebSearchServer(domain.GuideWebSearchSettings{Enabled: true, DailyCap: 1})
	r := &fakeRedis{n: map[string]int64{}}
	s.Cache = r
	call := webSearchCall("Ella train times").ToolCalls[0]
	var run guideWebSearchRun
	s.runGuideWebSearch(context.Background(), call, &run)
	run = guideWebSearchRun{}
	if out := s.runGuideWebSearch(context.Background(), call, &run); !strings.Contains(out, "unavailable") {
		t.Fatalf("second search over a cap of 1 = %s", out)
	}
	key := guideWebSearchKey(guideWebSearchDay(time.Now()))
	if !strings.HasPrefix(key, "spotto:guide:websearch:") || r.n[key] != 2 {
		t.Fatalf("redis counters = %v", r.n)
	}
	if ws.calls() != 1 || s.guideWebSearchesToday(context.Background()) != 2 {
		t.Fatalf("calls %d, today %d", ws.calls(), s.guideWebSearchesToday(context.Background()))
	}

	// Redis down: the per-instance counter takes over instead of failing.
	r.fail = true
	run = guideWebSearchRun{}
	if out := s.runGuideWebSearch(context.Background(), call, &run); !strings.Contains(out, "summary") {
		t.Fatalf("search with Redis down = %s", out)
	}
}

func TestRunGuideWebSearchOffAndPerReplyLimit(t *testing.T) {
	s, ws := newWebSearchServer(domain.GuideWebSearchSettings{Enabled: false, DailyCap: 500})
	call := webSearchCall("Mirissa whale season").ToolCalls[0]
	var run guideWebSearchRun
	if out := s.runGuideWebSearch(context.Background(), call, &run); !strings.Contains(out, "unavailable") || ws.calls() != 0 {
		t.Fatalf("search while off = %s (calls %d)", out, ws.calls())
	}

	s, ws = newWebSearchServer(domain.GuideWebSearchSettings{Enabled: true, DailyCap: 500})
	run = guideWebSearchRun{}
	for i := 0; i < guideMaxWebSearchesPerReply+1; i++ {
		s.runGuideWebSearch(context.Background(), call, &run)
	}
	if ws.calls() != guideMaxWebSearchesPerReply {
		t.Fatalf("one reply searched %d times, want at most %d", ws.calls(), guideMaxWebSearchesPerReply)
	}
	if len(run.Sources) != 2 {
		t.Fatalf("duplicate sources kept: %v", run.Sources)
	}
}

func TestWithWebSourcesStoredPayload(t *testing.T) {
	srcs := []gemini.WebSource{{Title: "a", URL: "https://example.invalid/a"}}
	if withWebSources(nil, nil, nil) != nil {
		t.Fatal("no sources should leave no payload")
	}
	only := withWebSources(nil, srcs, []string{"q"})
	if only == nil || len(only.Sources) != 1 || guideCardPayload(only) != nil {
		t.Fatalf("sources-only payload = %+v (must not count as a card)", only)
	}
	b, _ := json.Marshal(only)
	if guidePayloadSummary(b) != "" {
		t.Fatal("sources-only payload replayed to the model as a card")
	}
	plan := &guidePayload{Type: guidePayloadPlan, Plan: &guidePlan{ID: "p1"}}
	merged := withWebSources(plan, srcs, nil)
	if merged.Plan == nil || len(merged.Sources) != 1 || plan.Sources != nil {
		t.Fatalf("merged = %+v, original changed = %v", merged, plan.Sources != nil)
	}
}
