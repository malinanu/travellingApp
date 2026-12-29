package httpapi

// Voice search: the talking search behind the mic in "Something else".
//
// The traveller says what they want; the app turns speech into text on the
// phone (speech_to_text) and reads questions aloud on the phone
// (flutter_tts), so the only paid part is one short Gemini text call per
// turn. POST /voice-search/turn takes the conversation so far and either
// asks one more short question or searches: the model fills in the
// matching engine's moment (occasion, company, budget, must-haves, boost
// tags) and the server runs the same matching as POST /api/v1/match.
//
// The server keeps no conversation state: the app sends the turns each
// time. The number of questions is capped here, not in the prompt: once
// the admin's limit (App config > Voice search, default 3, at most 5) is
// reached the model is only offered the search tool, and anything else it
// says is ignored in favour of searching.

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/spotto/server/internal/auth"
	"github.com/spotto/server/internal/brand"
	"github.com/spotto/server/internal/gemini"
	"github.com/spotto/server/internal/matching"
	"github.com/spotto/server/internal/taxonomy"
)

const (
	voiceAskTool    = "ask_question"
	voiceSearchTool = "search_places"

	// voiceMaxTurnChars bounds one spoken turn; speech is short.
	voiceMaxTurnChars = 500
	// voiceBudget bounds the model call, well under the server's write
	// timeout so the matching after it still fits.
	voiceBudget = 20 * time.Second
	// voiceRateLimit is turns per minute per traveller. A full search is at
	// most 6 turns, so this allows a few searches a minute and no more.
	voiceRateLimit = 20
)

type voiceTurn struct {
	Role string `json:"role"` // "user" or "assistant"
	Text string `json:"text"`
}

type voiceSearchRequest struct {
	Turns    []voiceTurn `json:"turns"`
	Lat      *float64    `json:"lat"`
	Lng      *float64    `json:"lng"`
	Language string      `json:"language"`
}

// voiceIntent is what the model fills in when it searches.
type voiceIntent struct {
	Summary    string   `json:"summary"`
	Occasion   string   `json:"occasion"`
	Company    string   `json:"company"`
	BudgetTier int      `json:"budgetTier"`
	Energy     string   `json:"energy"`
	MustHave   []string `json:"mustHave"`
	BoostTags  []string `json:"boostTags"`
	At         string   `json:"at"`
}

// voiceStep is the model's decision for one turn: a question, or a search.
type voiceStep struct {
	Question string
	Intent   *voiceIntent
}

// validateVoiceTurns checks the conversation the app sent and counts the
// questions already asked. It returns a message for the app, or "".
func validateVoiceTurns(turns []voiceTurn, maxQuestions int) (int, string) {
	if len(turns) == 0 {
		return 0, "Say what you're looking for."
	}
	// Each question is followed by an answer, so a full conversation is the
	// first request plus a question and answer per allowed question.
	if len(turns) > 2*maxQuestions+1 {
		return 0, "This conversation is too long. Start a new search."
	}
	asked := 0
	for i := range turns {
		t := &turns[i]
		t.Text = strings.TrimSpace(t.Text)
		want := "user"
		if i%2 == 1 {
			want = "assistant"
		}
		if t.Role != want {
			return 0, "Turns must alternate, starting with what the traveller said."
		}
		if t.Text == "" {
			return 0, "A turn is empty."
		}
		if len([]rune(t.Text)) > voiceMaxTurnChars {
			return 0, fmt.Sprintf("Keep each turn under %d characters.", voiceMaxTurnChars)
		}
		if t.Role == "assistant" {
			asked++
		}
	}
	if turns[len(turns)-1].Role != "user" {
		return 0, "The last turn must be the traveller's."
	}
	return asked, ""
}

var (
	voiceVocabOnce sync.Once
	voiceVocab     string
)

// voiceVocabulary lists the taxonomy IDs the model may use, with labels.
func voiceVocabulary() string {
	voiceVocabOnce.Do(func() {
		tx := taxonomy.Get()
		var b strings.Builder
		list := func(title string, ids, labels []string) {
			b.WriteString(title)
			b.WriteString(": ")
			for i := range ids {
				if i > 0 {
					b.WriteString("; ")
				}
				b.WriteString(ids[i] + "=" + labels[i])
			}
			b.WriteString("\n")
		}
		items := func(xs []taxonomy.Item) ([]string, []string) {
			ids, labels := make([]string, len(xs)), make([]string, len(xs))
			for i, x := range xs {
				ids[i], labels[i] = x.ID, x.Label
			}
			return ids, labels
		}
		var ids, labels []string
		for _, o := range tx.Occasions {
			ids, labels = append(ids, o.ID), append(labels, o.Label)
		}
		list("occasion (one)", ids, labels)
		ids, labels = items(tx.Company)
		list("company (one)", ids, labels)
		ids, labels = nil, nil
		for _, f := range tx.Facts {
			if !f.Auto {
				ids, labels = append(ids, f.ID), append(labels, f.Label)
			}
		}
		list("mustHave (hard requirements only)", ids, labels)
		ids, labels = items(tx.VibeTags)
		list("boostTags vibes", ids, labels)
		ids, labels = items(tx.Cuisines)
		list("boostTags cuisines", ids, labels)
		ids, labels = items(tx.Dietary)
		list("boostTags dietary", ids, labels)
		ids, labels = items(tx.Values)
		list("boostTags values", ids, labels)
		ids, labels = nil, nil
		for _, t := range tx.BudgetTiers {
			ids, labels = append(ids, fmt.Sprint(t.Tier)), append(labels, t.Label+" ("+t.RangeLabel+")")
		}
		list("budgetTier", ids, labels)
		voiceVocab = b.String()
	})
	return voiceVocab
}

const voicePromptFmt = `You are ` + brand.Name + `'s voice search for places to go, eat and drink in Sri Lanka. You talk with a traveller to find out what they want right now, then search.
It is %s in Sri Lanka.
You have asked %d of at most %d questions.

Rules:
- If you already know enough to search (at least what kind of outing it is), call %s now. Don't ask for what you can sensibly assume.
- Otherwise call %s with ONE short, friendly question (under 15 words) about the thing that matters most and is still unknown: what kind of outing, who they're with, budget, food or must-haves. One question at a time, never two in one.
- Your words are read aloud: plain words, no lists, no emoji.
- Reply in the language the traveller speaks (English or Sinhala).
- Use only the IDs below. Leave out anything they didn't say or clearly imply.
- energy is "quiet" or "lively" only when they ask for a calm or a buzzing place.
- Put a fact in mustHave only when they said it's a must; prefer boostTags.
- "at" is only for a time other than now, as RFC 3339 with +05:30, within the next 7 days.
- summary is one short sentence you'll say before showing places, like "Here are some quiet cafes with AC near you."

IDs:
%s`

const voiceSinhalaRule = "\nThe app is set to Sinhala: ask your questions in Sinhala unless they speak English."

const voiceForcedRule = "\nYou have no questions left: call " + voiceSearchTool + " now with what you know."

var voiceAskToolDef = gemini.Tool{Type: "function", Function: gemini.ToolFunction{
	Name:        voiceAskTool,
	Description: "Ask the traveller one short follow-up question.",
	Parameters: map[string]any{
		"type":       "object",
		"properties": map[string]any{"question": map[string]any{"type": "string"}},
		"required":   []string{"question"},
	},
}}

var voiceSearchToolDef = gemini.Tool{Type: "function", Function: gemini.ToolFunction{
	Name:        voiceSearchTool,
	Description: "Search " + brand.Name + " for matching places with what the traveller wants.",
	Parameters: map[string]any{
		"type": "object",
		"properties": map[string]any{
			"summary":    map[string]any{"type": "string"},
			"occasion":   map[string]any{"type": "string"},
			"company":    map[string]any{"type": "string"},
			"budgetTier": map[string]any{"type": "integer"},
			"energy":     map[string]any{"type": "string", "enum": []string{matching.EnergyQuiet, matching.EnergyLively}},
			"mustHave":   map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
			"boostTags":  map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
			"at":         map[string]any{"type": "string"},
		},
		"required": []string{"summary"},
	},
}}

// runVoiceStep asks the model what to do next. With questions left it may
// ask or search; at the limit only searching is possible.
func (s *Server) runVoiceStep(ctx context.Context, turns []voiceTurn, asked, maxQuestions int, now time.Time, sinhala bool) (voiceStep, error) {
	canAsk := asked < maxQuestions
	prompt := fmt.Sprintf(voicePromptFmt,
		now.In(taxonomy.Colombo()).Format("Monday 2 January 2006, 15:04"),
		asked, maxQuestions, voiceSearchTool, voiceAskTool, voiceVocabulary())
	if sinhala {
		prompt += voiceSinhalaRule
	}
	tools := []gemini.Tool{voiceSearchToolDef}
	if canAsk {
		tools = append(tools, voiceAskToolDef)
	} else {
		prompt += voiceForcedRule
	}
	msgs := []gemini.Message{{Role: "system", Content: prompt}}
	for _, t := range turns {
		msgs = append(msgs, gemini.Message{Role: t.Role, Content: t.Text})
	}
	reply, _, err := s.aiComplete(ctx, aiFeatureVoiceSearch, msgs, tools)
	if err != nil {
		return voiceStep{}, fmt.Errorf("voice search AI step: %w", err)
	}
	return decideVoiceStep(reply, canAsk), nil
}

// decideVoiceStep turns the model's reply into a step. Anything that isn't
// a usable question becomes a search, so the cap always holds and a
// confused model still shows places.
func decideVoiceStep(reply *gemini.Message, canAsk bool) voiceStep {
	if reply != nil {
		for _, call := range reply.ToolCalls {
			switch call.Function.Name {
			case voiceSearchTool:
				var in voiceIntent
				if err := json.Unmarshal([]byte(call.Function.Arguments), &in); err != nil {
					// Searching with what could be read beats failing the turn.
					log.Printf("voice search: AI search arguments can't be read, searching with defaults (%d bytes): %v", len(call.Function.Arguments), err)
				}
				return voiceStep{Intent: &in}
			case voiceAskTool:
				var a struct {
					Question string `json:"question"`
				}
				if err := json.Unmarshal([]byte(call.Function.Arguments), &a); err != nil {
					log.Printf("voice search: AI question arguments can't be read (%d bytes): %v", len(call.Function.Arguments), err)
				}
				if q := strings.TrimSpace(a.Question); canAsk && q != "" {
					return voiceStep{Question: clipRunes(q, 200)}
				}
			}
		}
		// A plain-text reply is a question when one is allowed.
		if q := strings.TrimSpace(reply.Content); canAsk && len(reply.ToolCalls) == 0 && q != "" && strings.HasSuffix(q, "?") {
			return voiceStep{Question: clipRunes(q, 200)}
		}
	}
	return voiceStep{Intent: &voiceIntent{}}
}

// matchRequestFromIntent keeps only IDs of the right kind and a time the
// matching endpoint would accept.
func matchRequestFromIntent(in voiceIntent, lat, lng *float64, now time.Time) (matchRequest, time.Time) {
	req := matchRequest{
		Lat: lat, Lng: lng,
		Occasion:  knownOfKind(in.Occasion, taxonomy.KindOccasion),
		Company:   knownOfKind(in.Company, taxonomy.KindCompany),
		MustHave:  filterOfKind(in.MustHave, taxonomy.KindFact),
		BoostTags: []string{},
	}
	for _, id := range taxonomy.FilterKnown(in.BoostTags) {
		switch taxonomy.Kind(id) {
		case taxonomy.KindVibe, taxonomy.KindCuisine, taxonomy.KindDietary, taxonomy.KindValue:
			req.BoostTags = append(req.BoostTags, id)
		}
	}
	if in.BudgetTier >= 1 && in.BudgetTier <= 4 {
		req.BudgetTier = in.BudgetTier
	}
	if e := strings.TrimSpace(in.Energy); e != "" && validMatchEnergy(e) {
		req.Energy = e
	}
	target := now
	if t, err := time.Parse(time.RFC3339, strings.TrimSpace(in.At)); err == nil &&
		!t.Before(now.Add(-matchMaxBehind)) && !t.After(now.Add(matchMaxAhead)) {
		target = t
		req.At = t.Format(time.RFC3339)
	}
	return req, target
}

type voiceSearchResponse struct {
	// Action is "ask" (Question is set) or "search" (Summary and Match).
	Action         string         `json:"action"`
	Question       string         `json:"question,omitempty"`
	QuestionNumber int            `json:"questionNumber,omitempty"`
	MaxQuestions   int            `json:"maxQuestions"`
	Summary        string         `json:"summary,omitempty"`
	Intent         *matchRequest  `json:"intent,omitempty"`
	Match          *matchResponse `json:"match,omitempty"`
}

// handleVoiceSearchTurn: POST /voice-search/turn.
func (s *Server) handleVoiceSearchTurn(w http.ResponseWriter, r *http.Request) {
	if s.GeminiAPIKey == "" && s.chatCompleter == nil {
		writeErr(w, http.StatusNotImplemented, "Voice search isn't available right now. You can type your search instead.")
		return
	}
	c := auth.FromContext(r.Context())
	key := clientIP(r)
	if c != nil && c.Subject != "" {
		key = c.Subject
	}
	if s.voiceLimit != nil && !s.voiceLimit.allowInc(key) {
		writeErr(w, http.StatusTooManyRequests, "That's a lot of voice searches. Please wait a minute and try again.")
		return
	}
	var req voiceSearchRequest
	if !readJSON(w, r, &req) {
		return
	}
	if (req.Lat == nil) != (req.Lng == nil) {
		writeErr(w, http.StatusBadRequest, "Send both lat and lng, or neither.")
		return
	}
	if req.Lat != nil && !validLatLng(*req.Lat, *req.Lng) {
		writeErr(w, http.StatusBadRequest, "The location is out of range (lat -90 to 90, lng -180 to 180).")
		return
	}
	maxQ := s.appConfig(r.Context()).VoiceMaxQuestions()
	asked, msg := validateVoiceTurns(req.Turns, maxQ)
	if msg != "" {
		writeErr(w, http.StatusBadRequest, msg)
		return
	}

	now := time.Now()
	ctx, cancel := context.WithTimeout(r.Context(), voiceBudget)
	step, err := s.runVoiceStep(ctx, req.Turns, asked, maxQ, now, req.Language == "si")
	cancel()
	if err != nil {
		writeUpstreamErr(w, http.StatusBadGateway, err, "voice search turn", "Voice search couldn't think just now. Please try again.")
		return
	}
	if step.Question != "" {
		writeJSON(w, http.StatusOK, voiceSearchResponse{
			Action: "ask", Question: step.Question, QuestionNumber: asked + 1, MaxQuestions: maxQ,
		})
		return
	}

	mreq, target := matchRequestFromIntent(*step.Intent, req.Lat, req.Lng, now)
	resp, err := s.runMatch(r.Context(), mreq, target)
	if err != nil {
		storeErr(w, err)
		return
	}
	summary := clipRunes(strings.TrimSpace(step.Intent.Summary), 200)
	if summary == "" {
		summary = "Here's what I found for you."
	}
	writeJSON(w, http.StatusOK, voiceSearchResponse{
		Action: "search", MaxQuestions: maxQ, Summary: summary, Intent: &mreq, Match: &resp,
	})
}
