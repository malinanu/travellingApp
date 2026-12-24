package httpapi

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/spotto/server/internal/domain"
	"github.com/spotto/server/internal/gemini"
	"github.com/spotto/server/internal/store/postgres"
	"github.com/spotto/server/internal/taxonomy"
)

func voiceCall(name string, args any) gemini.Message {
	b, _ := json.Marshal(args)
	return gemini.Message{Role: "assistant", ToolCalls: []gemini.ToolCall{{
		ID: "call_1", Type: "function", Function: gemini.FunctionCall{Name: name, Arguments: string(b)},
	}}}
}

func TestValidateVoiceTurns(t *testing.T) {
	u := func(s string) voiceTurn { return voiceTurn{Role: "user", Text: s} }
	a := func(s string) voiceTurn { return voiceTurn{Role: "assistant", Text: s} }
	for _, tc := range []struct {
		name    string
		turns   []voiceTurn
		max     int
		asked   int
		wantErr bool
	}{
		{"first turn", []voiceTurn{u("dinner")}, 3, 0, false},
		{"two questions in", []voiceTurn{u("dinner"), a("Who with?"), u("my wife"), a("Budget?"), u("cheap")}, 3, 2, false},
		{"empty", nil, 3, 0, true},
		{"starts with assistant", []voiceTurn{a("Hi?"), u("x")}, 3, 0, true},
		{"ends with assistant", []voiceTurn{u("dinner"), a("Who with?")}, 3, 0, true},
		{"blank text", []voiceTurn{u("  ")}, 3, 0, true},
		{"too long text", []voiceTurn{u(strings.Repeat("a", voiceMaxTurnChars+1))}, 3, 0, true},
		{"more turns than the limit allows", []voiceTurn{u("a"), a("b?"), u("c"), a("d?"), u("e")}, 1, 0, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			asked, msg := validateVoiceTurns(tc.turns, tc.max)
			if (msg != "") != tc.wantErr {
				t.Fatalf("msg = %q, wantErr %v", msg, tc.wantErr)
			}
			if !tc.wantErr && asked != tc.asked {
				t.Fatalf("asked = %d, want %d", asked, tc.asked)
			}
		})
	}
}

// With questions left the model is offered both tools and may ask.
func TestVoiceStepAsksWhileQuestionsLeft(t *testing.T) {
	s := &Server{}
	chat := &fakeGuideChat{replies: []gemini.Message{voiceCall(voiceAskTool, map[string]string{"question": "Who are you going with?"})}}
	s.chatCompleter = chat
	step, err := s.runVoiceStep(context.Background(), []voiceTurn{{Role: "user", Text: "somewhere for dinner"}}, 0, 3, time.Now(), false)
	if err != nil {
		t.Fatal(err)
	}
	if step.Question != "Who are you going with?" || step.Intent != nil {
		t.Fatalf("step = %+v", step)
	}
	if !hasTool(chat.tools[0], voiceAskTool) || !hasTool(chat.tools[0], voiceSearchTool) {
		t.Fatalf("tools = %v", chat.tools[0])
	}
	if !strings.Contains(chat.prompts[0], "occ_") || !strings.Contains(chat.prompts[0], "asked 0 of at most 3") {
		t.Fatalf("prompt lacks the vocabulary or the count:\n%s", chat.prompts[0])
	}
}

// At the limit only the search tool is offered, and a question the model
// sends anyway becomes a search: the cap holds in code.
func TestVoiceStepSearchesAtTheLimit(t *testing.T) {
	s := &Server{}
	chat := &fakeGuideChat{replies: []gemini.Message{voiceCall(voiceAskTool, map[string]string{"question": "One more thing?"})}}
	s.chatCompleter = chat
	turns := []voiceTurn{
		{Role: "user", Text: "dinner"}, {Role: "assistant", Text: "Who with?"}, {Role: "user", Text: "friends"},
	}
	step, err := s.runVoiceStep(context.Background(), turns, 1, 1, time.Now(), false)
	if err != nil {
		t.Fatal(err)
	}
	if step.Intent == nil || step.Question != "" {
		t.Fatalf("step = %+v, want a search", step)
	}
	if hasTool(chat.tools[0], voiceAskTool) || !hasTool(chat.tools[0], voiceSearchTool) {
		t.Fatalf("tools at the limit = %v", chat.tools[0])
	}
	if !strings.Contains(chat.prompts[0], "no questions left") {
		t.Fatal("forced-search rule missing from the prompt")
	}
}

func TestDecideVoiceStep(t *testing.T) {
	search := voiceCall(voiceSearchTool, map[string]any{"summary": "Here you go.", "occasion": "occ_drinks"})
	if st := decideVoiceStep(&search, true); st.Intent == nil || st.Intent.Occasion != "occ_drinks" || st.Intent.Summary != "Here you go." {
		t.Fatalf("search step = %+v", st)
	}
	text := gemini.Message{Role: "assistant", Content: "Any budget in mind?"}
	if st := decideVoiceStep(&text, true); st.Question != "Any budget in mind?" {
		t.Fatalf("plain-text question = %+v", st)
	}
	if st := decideVoiceStep(&text, false); st.Intent == nil {
		t.Fatalf("plain-text question at the limit = %+v, want a search", st)
	}
	chatter := gemini.Message{Role: "assistant", Content: "Sure thing."}
	if st := decideVoiceStep(&chatter, true); st.Intent == nil {
		t.Fatalf("non-question text = %+v, want a search", st)
	}
	if st := decideVoiceStep(nil, true); st.Intent == nil {
		t.Fatalf("nil reply = %+v, want a search", st)
	}
	empty := voiceCall(voiceAskTool, map[string]string{"question": " "})
	if st := decideVoiceStep(&empty, true); st.Intent == nil {
		t.Fatalf("empty question = %+v, want a search", st)
	}
}

// Only IDs of the right kind reach matching, and only a time it accepts.
func TestMatchRequestFromIntent(t *testing.T) {
	tx := taxonomy.Get()
	occ, fact := tx.Occasions[0].ID, tx.Facts[0].ID
	vibe, diet := tx.VibeTags[0].ID, tx.Dietary[0].ID
	now := time.Date(2026, 12, 23, 18, 0, 0, 0, taxonomy.Colombo())
	in := voiceIntent{
		Occasion: occ, Company: occ, BudgetTier: 9,
		MustHave:  []string{fact, vibe, "feat_made_up"},
		BoostTags: []string{vibe, diet, occ, "vibe_made_up"},
		At:        now.Add(2 * time.Hour).Format(time.RFC3339),
	}
	req, target := matchRequestFromIntent(in, nil, nil, now)
	if req.Occasion != occ {
		t.Fatalf("occasion = %q", req.Occasion)
	}
	if req.Company != "" {
		t.Fatalf("an occasion ID was accepted as company: %q", req.Company)
	}
	if req.BudgetTier != 0 {
		t.Fatalf("budget tier 9 kept: %d", req.BudgetTier)
	}
	if req.Energy != "" {
		t.Fatalf("energy set without being asked: %q", req.Energy)
	}
	if r, _ := matchRequestFromIntent(voiceIntent{Energy: "quiet"}, nil, nil, now); r.Energy != "quiet" {
		t.Fatalf("quiet energy dropped: %q", r.Energy)
	}
	if r, _ := matchRequestFromIntent(voiceIntent{Energy: "sleepy"}, nil, nil, now); r.Energy != "" {
		t.Fatalf("unknown energy kept: %q", r.Energy)
	}
	if !slices.Equal(req.MustHave, []string{fact}) {
		t.Fatalf("mustHave = %v", req.MustHave)
	}
	if !slices.Equal(req.BoostTags, []string{vibe, diet}) {
		t.Fatalf("boostTags = %v", req.BoostTags)
	}
	if !target.Equal(now.Add(2 * time.Hour)) {
		t.Fatalf("target = %v", target)
	}

	in.At = now.Add(30 * 24 * time.Hour).Format(time.RFC3339)
	if _, target := matchRequestFromIntent(in, nil, nil, now); !target.Equal(now) {
		t.Fatalf("a month ahead was accepted: %v", target)
	}
}

func TestVoiceMaxQuestions(t *testing.T) {
	for _, tc := range []struct{ saved, want int }{
		{0, domain.VoiceMaxQuestionsDefault}, {1, 1}, {5, 5}, {6, domain.VoiceMaxQuestionsDefault}, {-2, domain.VoiceMaxQuestionsDefault},
	} {
		cfg := domain.AppConfig{VoiceSearch: domain.AppVoiceSearch{MaxQuestions: tc.saved}}
		if got := cfg.VoiceMaxQuestions(); got != tc.want {
			t.Fatalf("saved %d: got %d, want %d", tc.saved, got, tc.want)
		}
	}
}

// The admin page saves 1 to 5; a save without the setting gets the default.
func TestNormalizeAppConfigVoiceQuestions(t *testing.T) {
	for _, tc := range []struct {
		saved, want int
		wantErr     bool
	}{{0, domain.VoiceMaxQuestionsDefault, false}, {1, 1, false}, {5, 5, false}, {6, 0, true}, {-1, 0, true}} {
		cfg := postgres.DefaultAppConfig()
		cfg.VoiceSearch.MaxQuestions = tc.saved
		msg := normalizeAppConfig(&cfg)
		if (msg != "") != tc.wantErr {
			t.Fatalf("saved %d: msg %q, wantErr %v", tc.saved, msg, tc.wantErr)
		}
		if !tc.wantErr && cfg.VoiceSearch.MaxQuestions != tc.want {
			t.Fatalf("saved %d: kept %d, want %d", tc.saved, cfg.VoiceSearch.MaxQuestions, tc.want)
		}
	}
}
