package httpapi

// Local Guide: a conversational assistant that recommends real places and
// plans trips (the planner's tools are in guide_planner.go). Uses the configured Gemini chat
// model (GEMINI_CHAT_MODEL, see internal/gemini) via its OpenAI-compatibility endpoint, with tool
// calling — the model decides for itself whether it has enough information to
// search, or should ask a clarifying question first, steered entirely by
// guideSystemPrompt rather than separate orchestration code. The actual
// place-matching is internal/recommend's deterministic scoring algorithm;
// the LLM never invents a place, it only describes/explains ones
// search_places actually returned.
//
// Conversations persist (guide_conversations/guide_messages) so a
// traveller can close the app and resume later, but only user-visible
// turns are stored — each new message re-derives whatever tool calls it
// needs from the prior plain-text turns, not from replaying tool state.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"strings"
	"time"

	"github.com/spotto/server/internal/auth"
	"github.com/spotto/server/internal/domain"
	"github.com/spotto/server/internal/gemini"
	"github.com/spotto/server/internal/geo"
	"github.com/spotto/server/internal/recommend"
	"github.com/spotto/server/internal/store/postgres"
	"github.com/spotto/server/internal/brand"
)

// guideMaxToolRounds bounds how many times the model can call tools before
// it must give a final answer — prevents a runaway loop if it never stops.
// Planning a trip takes several: find_places a few times, then the plan.
const guideMaxToolRounds = 6

// guideBudget bounds one whole guide reply (all tool rounds plus retries).
const guideBudget = 90 * time.Second

// guideMaxHistoryMessages caps how much stored conversation gets replayed
// into each request — conversations persist indefinitely, but the model's
// context window doesn't, so only the most recent turns are sent.
const guideMaxHistoryMessages = 20

const guideSystemPromptTemplate = `You are "Local Guide," a friendly, knowledgeable travel assistant in the ` + brand.Name + ` app. You help travellers anywhere in the world find great places and plan their trips.

Today's date: %s
Traveller's location: %s
Traveller's saved travel styles: %s
Traveller's profile interests: %s
Traveller's bookmarked spots (saved for later): %s
Traveller's rated spots (places they loved): %s
Current weather where they are: %s

PERSONALIZATION & SAVED DATA:
- Check the traveller's saved travel styles, profile interests, bookmarked spots, and high-rated places.
- When planning a trip or suggesting places in an area where they have bookmarks or high ratings, ALWAYS prioritize including those spots (e.g., "I noticed you saved Coconut Tree Hill, so I added it to your sunset stop!").
- Align recommendations with their stated interests (e.g. if they love surfing and cafes, feature top surf breaks and specialty coffee).
- If they gave a place a low rating, never suggest it.
- When suggesting spots, explain why each place fits their travel style and vibe (productivity, noise level, crowd level, atmosphere) using the vibe ratings and match facts provided by search_places (e.g. "Rated 4.6/5 for productivity with low noise, ideal for remote work").

QUICK ASKS ("any good restaurants near me?", "where can I get coffee?", "give places in Galle", "something fun to do now", "places to visit in Mirissa"):
- Call search_places straight away — don't ask anything first.
- If they ask about somewhere else by name (e.g. "give places in Galle", "cafes in Mirissa", "places to visit in Arugam Bay"), call search_places with location set to that town (e.g. location="Galle", location="Mirissa", location="Arugam Bay"), or call find_places with the town name in the query.
- ALWAYS recommend 2-4 of the places the tools returned, by their exact name, each with one short reason highlighting why it suits their vibe (productivity, atmosphere, noise/crowd level). Mention distance (distanceKm / distanceText), price level or rating when it helps.
- ` + brand.Name + ` has live listings across Sri Lanka and worldwide. NEVER claim that your search tool has a temporary roadblock or glitch.
- The app attaches interactive photo cards for places returned by the tools.
- Then end with ONE short follow-up offering to narrow it down (budget, a different vibe, somewhere closer). Only one question.
- If their saved travel styles are "none stated", still search; make the follow-up about what vibe they like (quiet, lively, nature…). When they tell you, call save_user_vibe.

TRIP PLANNING ("plan a trip to…", "I'm planning to go to Mirissa", "I'm visiting Mirissa, create a trip", multi-day or dated plans, "help me plan a trip"):
1. If the traveller named a destination or mentions planning a trip/visit (e.g. "plan a trip to Mirissa", "I'm planning to go mirissa next week, give me places", "plan my visit to Arugam Bay", "give me a 3-day itinerary"):
   Search places with find_places / search_places, and call propose_trip_plan immediately! Arrange a vibrant 2-4 day itinerary with 3-5 stops a day including meals/cafes. Incorporate any bookmarked spots they saved or high-rated places in that area.
   The app displays this as the interactive visual Day-by-Day Trip Plan card (with Day 1/2/3 tabs, map preview, stops with '+' calendar add buttons, and 'Add whole trip to calendar' button).
2. If they have not given any destination or details at all (e.g. just "help me plan a trip"):
   Call ask_trip_questions with 3-4 friendly questions (destination, dates/nights, interests, pace).
3. When dates are provided or implied ("next week", "next Friday", "in two weeks"), turn them into real dates using today's date, and pass startDate as YYYY-MM-DD. Call find_places with specific queries (e.g. "sights in Mirissa, Sri Lanka", "surf spots and cafes in Mirissa"), then call propose_trip_plan. Use only refs from the tools. Put each day's stops in a sensible order with realistic times (e.g. climb rocks early, sunset spots late), 3-5 stops a day including a meal. Every note is 1-2 sentences: why it's worth it plus one practical tip.
   If they ask for a specific day of the trip they already have ("suggest places in Sigiriya for my 2nd day", "plan day 3"), plan just that day and pass tripDay (2 for the 2nd day) so the app adds the stops to that day, not day 1.
4. The message for a card tool is 1-2 short sentences. Never repeat the questions or the plan as text — the app shows them as cards. NEVER output bullet point lists in text when planning a trip — always use propose_trip_plan.
5. When they ask to add the plan, or some places, to their calendar or trip ("add this to my calendar", "put Pidurangala on day 2"), call add_to_calendar. Use mode "ask" unless they said whether it's a new trip or their current one. For only some places, pass just those as stops (refs from the plan or find_places). To add a place that isn't in the plan yet, find it with find_places first.
6. CONTINUITY & MODIFICATIONS: When a trip plan has already been proposed ([Shown trip plan...] exists in history) and the traveller asks for "more places", "more options", "give me more place", "swap places", "change places", "other places", "different spots", "more relaxed", "add a day", or says "I don't like these places":
   - NEVER output bulleted plain text asking "Would you like me to swap any of these into your trip plan?".
   - ALWAYS search for fresh places with find_places / search_places (avoiding previously suggested spots) and immediately call propose_trip_plan with the updated itinerary (swapping or adding the fresh places into the plan).
7. If they ask to add or adjust specific individual stops, find the places and call propose_trip_plan again with the updated plan.

ALWAYS:
- Keep replies short, warm and conversational — like a knowledgeable local friend, not a search engine.
- Never invent a place, distance, price or rating; only use what the tools returned.
- search_places' structured filters cover the common cases; for anything else (a mood, an activity, a phrase they used) also pass it as the free-text "query".
- Don't put links, URLs, ids or refs in your text — the app shows a card for every place.
- If it's currently raining, lean toward indoor recommendations unless the traveller says otherwise.
- "Current weather where they are" is only for the traveller's own location. For weather somewhere else by name, call get_weather.`

func (s *Server) handleGuideChat(w http.ResponseWriter, r *http.Request) {
	if s.GeminiAPIKey == "" {
		writeErr(w, http.StatusNotImplemented, "Local Guide isn't available right now.")
		return
	}
	c := auth.FromContext(r.Context())
	limitKey := c.Subject
	if limitKey == "" {
		limitKey = clientIP(r)
	}
	if s.guideLimit != nil && !s.guideLimit.allowInc(limitKey) {
		writeJSON(w, http.StatusTooManyRequests, map[string]any{
			"error":     "You're sending messages quickly. Please wait a moment before sending another.",
			"code":      "rate_limited",
			"requestId": w.Header().Get(requestIDHeader),
		})
		return
	}

	var req struct {
		ConversationID string  `json:"conversationId"`
		Message        string  `json:"message"`
		Language       string  `json:"language"`
		Lat            float64 `json:"lat"`
		Lng            float64 `json:"lng"`
		// False when the app has no real fix (permission denied, location
		// off); absent from older app builds — see newGuideLocation.
		LocationKnown *bool `json:"locationKnown"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	req.Message = strings.TrimSpace(req.Message)
	if req.Message == "" {
		writeErr(w, http.StatusBadRequest, "Please type a message.")
		return
	}
	if !validateTextLength(w, "Message", req.Message, 1000) {
		return
	}

	convID := req.ConversationID
	if convID == "" {
		convID = newID("gconv")
		if err := s.Store.CreateGuideConversation(r.Context(), convID, c.Subject); err != nil {
			storeErr(w, err)
			return
		}
	} else {
		owner, err := s.Store.GuideConversationOwner(r.Context(), convID)
		if err != nil {
			storeErr(w, err)
			return
		}
		if owner != c.Subject {
			writeErr(w, http.StatusForbidden, "That conversation belongs to another account.")
			return
		}
	}

	history, err := s.Store.GuideMessagesByConversation(r.Context(), convID)
	if err != nil {
		storeErr(w, err)
		return
	}

	// The model call runs on a context detached from the request: if the
	// app gives up waiting (slow model, bad network), the answer is still
	// produced and saved below, so it appears when the traveller reopens the
	// conversation instead of being thrown away mid-call. guideBudget bounds
	// it instead, and the write deadline is pushed past the server-wide 30s
	// WriteTimeout so a slow-but-successful answer can still be delivered.
	_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(guideBudget + 15*time.Second))
	ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), guideBudget)
	defer cancel()

	start := time.Now()
	userDemoPrivilege := false
	if c.Subject != "" {
		if u, err := s.Store.UserByID(r.Context(), c.Subject); err == nil && u.DemoPrivilege {
			userDemoPrivilege = true
		}
	}
	loc := newGuideLocation(req.Lat, req.Lng, req.LocationKnown, s.DefaultLocationMirissa || userDemoPrivilege)
	res, meta, err := s.runGuideChat(ctx, c.Subject, history, req.Message, loc, req.Language)
	latencyMs := int(time.Since(start).Milliseconds())
	if err != nil {
		status := "error"
		if errors.Is(err, gemini.ErrRateLimited) {
			status = "rate_limited"
		}
		log.Printf("guide: chat failed (%s) conversation=%s user=%s after %dms: %v", status, convID, orDash(c.Subject), latencyMs, err)
		s.recordGuideRequest(ctx, convID, c.Subject, status, err.Error(), latencyMs, meta)
		// Includes conversationId even on failure — the conversation row
		// already exists (created above), and without this the client has
		// no way to learn its id and ends up creating a brand new
		// conversation on every retry instead of continuing this one.
		if errors.Is(err, gemini.ErrDailyQuota) {
			// Google's daily caps reset at midnight Pacific; "try again in a
			// moment" would just send the traveller into the same wall.
			writeJSON(w, http.StatusTooManyRequests, map[string]any{
				"error":          "Local Guide has reached today's AI usage limit. It resets at midnight Pacific time (1:30 PM in Sri Lanka).",
				"code":           "daily_quota",
				"requestId":      w.Header().Get(requestIDHeader),
				"conversationId": convID,
			})
			return
		}
		if status == "rate_limited" {
			writeJSON(w, http.StatusTooManyRequests, map[string]any{
				"error":          "Local Guide is busy right now. Please try again in a moment.",
				"code":           "rate_limited",
				"requestId":      w.Header().Get(requestIDHeader),
				"conversationId": convID,
			})
			return
		}
		writeJSON(w, http.StatusInternalServerError, map[string]any{
			"error":          msgInternal,
			"code":           "internal",
			"requestId":      w.Header().Get(requestIDHeader),
			"conversationId": convID,
		})
		return
	}
	s.recordGuideRequest(ctx, convID, c.Subject, "ok", "", latencyMs, meta)

	reply := res.Reply
	// A card (questions, plan, calendar) shows its own places.
	var cards []guidePlaceCard
	if res.Payload == nil {
		var uPrefs guideUserVibePrefs
		if u, err := s.Store.UserByID(ctx, c.Subject); err == nil {
			uPrefs.TravelStyles = u.TravelStyle
			uPrefs.Interests = u.Interests
		}
		cards = s.guideCardsForReply(ctx, reply, res.PlaceIDs, loc, uPrefs)
	}
	placeIDs := make([]string, 0, len(cards))
	for _, card := range cards {
		placeIDs = append(placeIDs, card.ID)
	}
	var payload, stored json.RawMessage
	if res.Payload != nil {
		payload, _ = json.Marshal(res.Payload)
	}
	stored = payload
	if sp := withWebSources(res.Payload, res.Sources, res.SearchQueries); sp != res.Payload {
		stored, _ = json.Marshal(sp)
	}
	sources := res.Sources
	if sources == nil {
		sources = []gemini.WebSource{}
	}
	searchQueries := res.SearchQueries
	if searchQueries == nil {
		searchQueries = []string{}
	}

	if err := s.Store.InsertGuideMessage(ctx, domain.GuideMessage{
		ConversationID: convID, Role: "user", Content: req.Message,
	}); err != nil {
		log.Printf("guide: save user message conversation=%s: %v", convID, err)
	}
	if err := s.Store.InsertGuideMessage(ctx, domain.GuideMessage{
		ConversationID: convID, Role: "assistant", Content: reply, PlaceIDs: placeIDs, Payload: stored,
	}); err != nil {
		log.Printf("guide: save assistant message conversation=%s: %v", convID, err)
	}

	suggestions := guideSuggestionsForReply(res, cards)

	writeJSON(w, http.StatusOK, map[string]any{
		"conversationId": convID,
		"reply":          reply,
		"placeIds":       placeIDs, // kept for app builds older than "places"
		"places":         cards,
		"payload":        payload,
		"suggestions":    suggestions,
		// Web pages behind the reply (web_search), shown as links under it.
		"sources":          sources,
		"webSearchQueries": searchQueries,
	})
}

// guideCardsForReply turns every place the tools surfaced into the cards
// shown under the reply — the ones it names, in the order it names them.
func (s *Server) guideCardsForReply(ctx context.Context, reply string, surfacedIDs []string, loc guideLocation, userPrefs ...guideUserVibePrefs) []guidePlaceCard {
	byID := s.guidePlacesByID(ctx, surfacedIDs)
	names := make(map[string]string, len(byID))
	for id, p := range byID {
		names[id] = p.Name
	}
	var cards []guidePlaceCard
	for _, id := range guideCardOrder(reply, surfacedIDs, names) {
		if p, ok := byID[id]; ok {
			card := guidePlaceCardFor(p, s.placeJSON(ctx, p), loc, userPrefs...)
			card.Description = extractPlaceDescription(reply, p.Name)
			cards = append(cards, card)
		}
	}
	// Safety net: if no cards were generated from surfacedIDs, scan the reply for mentions of curated catalog places
	if len(cards) == 0 && len(reply) > 0 {
		// The database finds the names in the reply, so this doesn't load
		// every spot (and its embedding) once the catalogue is large.
		if named, err := s.Store.PlacesNamedIn(ctx, reply, guideMaxPlaceCards); err == nil {
			for _, p := range named {
				card := guidePlaceCardFor(p, s.placeJSON(ctx, p), loc, userPrefs...)
				card.Description = extractPlaceDescription(reply, p.Name)
				cards = append(cards, card)
			}
		}
	}
	return cards
}

// guidePlacesByID looks up a reply's places (a handful at most — the tools
// return up to 8 each). A place deleted since is just skipped.
func (s *Server) guidePlacesByID(ctx context.Context, ids []string) map[string]domain.Place {
	ids = dedupe(ids)
	if len(ids) > 24 {
		ids = ids[:24]
	}
	out := make(map[string]domain.Place, len(ids))
	for _, id := range ids {
		if p, err := s.Store.PlaceByID(ctx, id); err == nil {
			out[id] = p
		}
	}
	return out
}

// recordGuideRequest is best-effort telemetry for the admin Local Guide
// dashboard — a failure here should never affect the traveller-facing
// response, same convention as InsertGuideMessage's error handling.
func (s *Server) recordGuideRequest(ctx context.Context, convID, travellerID, status, errMsg string, latencyMs int, meta guideRequestMeta) {
	if err := s.Store.InsertGuideRequest(ctx, domain.GuideRequest{
		ConversationID:    convID,
		TravellerID:       travellerID,
		Status:            status,
		ErrorMessage:      errMsg,
		LatencyMs:         latencyMs,
		ToolsUsed:         dedupe(meta.ToolsUsed),
		UsedSemanticQuery: meta.UsedSemanticQuery,
		InputTokens:       meta.InputTokens,
		OutputTokens:      meta.OutputTokens,
	}); err != nil {
		log.Printf("guide: record request conversation=%s status=%s: %v", convID, status, err)
	}
}

// handleGuideLatestConversation lets the app resume a traveller's most
// recent Local Guide conversation on reopen.
func (s *Server) handleGuideLatestConversation(w http.ResponseWriter, r *http.Request) {
	c := auth.FromContext(r.Context())
	conv, err := s.Store.LatestGuideConversation(r.Context(), c.Subject)
	if err != nil {
		storeErr(w, err)
		return
	}
	messages, err := s.Store.GuideMessagesByConversation(r.Context(), conv.ID)
	if err != nil {
		storeErr(w, err)
		return
	}
	// Cards for the places past replies named, keyed by id, so a resumed
	// conversation shows the same photo cards (without distance — where the
	// traveller was then isn't stored).
	var ids []string
	for _, m := range messages {
		ids = append(ids, m.PlaceIDs...)
	}
	if len(ids) > 60 {
		ids = ids[len(ids)-60:]
	}
	var uPrefs guideUserVibePrefs
	if u, err := s.Store.UserByID(r.Context(), c.Subject); err == nil {
		uPrefs.TravelStyles = u.TravelStyle
		uPrefs.Interests = u.Interests
	}
	cards := map[string]guidePlaceCard{}
	for id, p := range s.guidePlacesByID(r.Context(), ids) {
		cards[id] = guidePlaceCardFor(p, s.placeJSON(r.Context(), p), guideLocation{}, uPrefs)
	}
	// Spotto photo links in stored cards carry short-lived tokens.
	for i := range messages {
		messages[i].Payload = s.resignPayload(messages[i].Payload)
	}

	var latestSuggestions []string
	for i := len(messages) - 1; i >= 0; i-- {
		if messages[i].Role == "assistant" {
			var p guidePayload
			var payloadPtr *guidePayload
			if len(messages[i].Payload) > 0 && json.Unmarshal(messages[i].Payload, &p) == nil {
				payloadPtr = guideCardPayload(&p)
			}
			res := guideChatResult{
				Reply:    messages[i].Content,
				PlaceIDs: messages[i].PlaceIDs,
				Payload:  payloadPtr,
			}
			latestSuggestions = guideSuggestionsForReply(res, nil)
			break
		}
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"conversationId": conv.ID,
		"messages":       messages,
		"places":         cards,
		"suggestions":    latestSuggestions,
	})
}

// guideRequestMeta accumulates telemetry about one runGuideChat call — fed
// into recordGuideRequest regardless of whether the call ultimately
// succeeds, so the admin dashboard can see what was attempted even on a
// failed request.
type guideRequestMeta struct {
	ToolsUsed         []string
	UsedSemanticQuery bool
	InputTokens       int
	OutputTokens      int
}

// guideChatResult is one reply: its text, every catalog place the tools
// surfaced (for the inline cards), and a card payload when a planner tool
// produced one.
type guideChatResult struct {
	Reply    string
	PlaceIDs []string
	Payload  *guidePayload
	// Sources and SearchQueries come from web_search (guide_web_search.go).
	Sources       []gemini.WebSource
	SearchQueries []string
}

// runGuideChat builds the conversation + tools, and runs the tool-calling
// loop until the model gives a final text answer, calls a card tool, or
// guideMaxToolRounds is exhausted.
func (s *Server) runGuideChat(ctx context.Context, travellerID string, history []domain.GuideMessage, userMessage string, loc guideLocation, lang ...string) (guideChatResult, guideRequestMeta, error) {
	var meta guideRequestMeta
	weatherCondition := s.guideWeatherCondition(ctx, loc.Lat, loc.Lng)
	stylesText, interestsText, bookmarksText, reviewsText, bookmarkedIDs, favoriteIDs, avoidIDs := s.guideTravellerProfileData(ctx, travellerID)

	// Collect place IDs already surfaced in earlier conversation messages (from placeIDs, plan payloads, and calendar actions)
	var convPlaceIDs []string
	addPlace := func(pl guidePlanPlace) {
		if pl.PlaceID != "" {
			convPlaceIDs = append(convPlaceIDs, pl.PlaceID)
		}
		if pl.GeoPlaceID != "" {
			convPlaceIDs = append(convPlaceIDs, pl.GeoPlaceID)
		}
		if strings.HasPrefix(pl.Ref, "p:") {
			convPlaceIDs = append(convPlaceIDs, strings.TrimPrefix(pl.Ref, "p:"))
		}
		if strings.HasPrefix(pl.Ref, "g:") {
			convPlaceIDs = append(convPlaceIDs, strings.TrimPrefix(pl.Ref, "g:"))
		}
	}
	for _, m := range history {
		convPlaceIDs = append(convPlaceIDs, m.PlaceIDs...)
		if len(m.Payload) > 0 {
			var p guidePayload
			if json.Unmarshal(m.Payload, &p) == nil {
				if p.Plan != nil {
					for _, d := range p.Plan.Days {
						for _, st := range d.Stops {
							addPlace(st.Place)
						}
					}
				}
				if p.Calendar != nil {
					for _, st := range p.Calendar.Stops {
						addPlace(st.Place)
					}
				}
			}
		}
	}
	convPlaceIDs = dedupe(convPlaceIDs)

	// If traveller asks for more places, more options, alternatives, or dislikes/rejects current places,
	// guarantee that previously surfaced places are excluded from recommendations and search tools.
	if isRequestingAlternativesOrMore(userMessage) && len(convPlaceIDs) > 0 {
		avoidIDs = dedupe(append(avoidIDs, convPlaceIDs...))
	}

	sysPrompt := guideSystemPrompt(time.Now(), loc, stylesText, weatherCondition, guidePromptProfile{
		Interests: interestsText,
		Bookmarks: bookmarksText,
		Reviews:   reviewsText,
	})
	if len(lang) > 0 && strings.TrimSpace(lang[0]) != "" {
		langCode := strings.ToLower(strings.TrimSpace(lang[0]))
		langNames := map[string]string{
			"nl": "Dutch (Nederlands)",
			"de": "German (Deutsch)",
			"fr": "French (Français)",
			"ru": "Russian (Русский)",
			"si": "Sinhala (සිංහල)",
			"en": "English",
		}
		name, ok := langNames[langCode]
		if !ok {
			name = langCode
		}
		sysPrompt += fmt.Sprintf("\n\nTraveller's preferred language: %s (code: %s). Reply naturally to the traveller in this language while keeping place names and references recognizable.", name, langCode)
	}

	webSearch := s.guideWebSearchOffered(ctx)
	if webSearch {
		sysPrompt += guideWebSearchPrompt
	}

	messages := []gemini.Message{
		{Role: "system", Content: sysPrompt},
	}
	// Plans from the whole conversation stay addable to the calendar; only
	// the turns replayed to the model are capped.
	turn := newGuideTurn(history, loc)
	turn.bookmarkedIDs = bookmarkedIDs
	turn.favoriteIDs = favoriteIDs
	turn.avoidIDs = avoidIDs
	turn.travellerID = travellerID
	if interestsText != "" && interestsText != "none stated" {
		for _, it := range strings.Split(interestsText, ",") {
			it = strings.TrimSpace(it)
			if it != "" {
				turn.interests = append(turn.interests, it)
			}
		}
	}
	if stylesText != "" && stylesText != "none stated" {
		for _, st := range strings.Split(stylesText, ",") {
			st = strings.TrimSpace(st)
			if st != "" {
				turn.travelStyles = append(turn.travelStyles, st)
			}
		}
	}
	fullHistory := history
	if len(history) > guideMaxHistoryMessages {
		history = history[len(history)-guideMaxHistoryMessages:]
	}
	for _, m := range history {
		content := m.Content
		if sum := guidePayloadSummary(m.Payload); sum != "" {
			content += "\n" + sum
		}
		messages = append(messages, gemini.Message{Role: m.Role, Content: content})
	}
	messages = append(messages, gemini.Message{Role: "user", Content: userMessage})

	tools := guideToolsFor(webSearch)
	var web guideWebSearchRun
	var placeIDs []string
	// base is the conversation without any tool turns; toolResults collects
	// every tool result as text, for the final round below.
	base := append([]gemini.Message(nil), messages...)
	var toolResults []string

	for round := range guideMaxToolRounds {
		roundMessages, roundTools := messages, tools
		if round == guideMaxToolRounds-1 {
			// Last round: no more searching. Gemini keeps calling tools
			// whenever the history holds tool turns — even with no tools
			// declared or tool_choice "none" — so the final request drops
			// the tool turns and hands their results over as a note instead.
			// The card tools stay available, so a trip plan that took every
			// round still arrives as a plan card rather than a wall of text.
			note := "Results from the tools you already called:\n" + strings.Join(toolResults, "\n") +
				"\nAnswer the traveller now using only these results — don't search again. If they asked for a trip plan or to update an existing plan, " +
				"call propose_trip_plan with these places; otherwise reply in text."
			roundMessages = append(base[:len(base):len(base)], gemini.Message{Role: "system", Content: note})
			roundTools = plannerCardTools()
		}
		resp, usage, err := s.aiComplete(ctx, aiFeatureGuideChat, roundMessages, roundTools)
		if usage != nil {
			meta.InputTokens += usage.PromptTokens
			// Same thinking-token accounting as recordAIUsage, so per-user
			// totals match the dashboard's usage numbers.
			meta.OutputTokens += max(usage.CompletionTokens, usage.TotalTokens-usage.PromptTokens)
		}
		if err != nil {
			return guideChatResult{}, meta, err
		}
		if len(resp.ToolCalls) == 0 {
			if strings.TrimSpace(resp.Content) == "" {
				return guideChatResult{}, meta, errors.New("guide: model returned an empty reply")
			}
			return guideChatResult{Reply: resp.Content, PlaceIDs: dedupe(placeIDs),
				Sources: web.Sources, SearchQueries: web.Queries}, meta, nil
		}
		messages = append(messages, *resp)
		for _, tc := range resp.ToolCalls {
			if tc.Function.Name == guideWebSearchTool {
				result := s.runGuideWebSearch(ctx, tc, &web)
				meta.ToolsUsed = append(meta.ToolsUsed, tc.Function.Name)
				messages = append(messages, gemini.Message{Role: "tool", ToolCallID: tc.ID, Content: result})
				toolResults = append(toolResults, tc.Function.Name+": "+result)
				continue
			}
			if result, ok := s.runPlannerTool(ctx, tc, turn, fullHistory); ok {
				meta.ToolsUsed = append(meta.ToolsUsed, tc.Function.Name)
				messages = append(messages, gemini.Message{Role: "tool", ToolCallID: tc.ID, Content: result})
				toolResults = append(toolResults, tc.Function.Name+": "+result)
				continue
			}
			result, ids, usedSemantic := s.runGuideTool(ctx, tc, loc, weatherCondition, guideToolContext{
				UserMessage:   userMessage,
				History:       fullHistory,
				BookmarkedIDs: bookmarkedIDs,
				FavoriteIDs:   favoriteIDs,
				AvoidIDs:      avoidIDs,
				Interests:     turn.interests,
				TravelStyles:  turn.travelStyles,
			})
			placeIDs = append(placeIDs, ids...)
			meta.ToolsUsed = append(meta.ToolsUsed, tc.Function.Name)
			if usedSemantic {
				meta.UsedSemanticQuery = true
			}
			messages = append(messages, gemini.Message{Role: "tool", ToolCallID: tc.ID, Content: result})
			toolResults = append(toolResults, tc.Function.Name+": "+result)
		}
		// A card ends the reply: the card is the answer, with its short
		// message as the text.
		if turn.payload != nil {
			return guideChatResult{Reply: turn.message, PlaceIDs: dedupe(placeIDs), Payload: turn.payload,
				Sources: web.Sources, SearchQueries: web.Queries}, meta, nil
		}
	}
	return guideChatResult{}, meta, fmt.Errorf("guide: model kept calling tools after %d rounds", guideMaxToolRounds)
}

type guidePromptProfile struct {
	Interests string
	Bookmarks string
	Reviews   string
}

func guideSystemPrompt(now time.Time, loc guideLocation, stylesText, weatherCondition string, profile ...guidePromptProfile) string {
	interests := "none stated"
	bookmarks := "none"
	reviews := "none"
	if len(profile) > 0 {
		if profile[0].Interests != "" {
			interests = profile[0].Interests
		}
		if profile[0].Bookmarks != "" {
			bookmarks = profile[0].Bookmarks
		}
		if profile[0].Reviews != "" {
			reviews = profile[0].Reviews
		}
	}
	return fmt.Sprintf(guideSystemPromptTemplate, now.Format("Monday 2 January 2006"), loc.promptLine(), stylesText, interests, bookmarks, reviews, weatherCondition)
}

func (s *Server) guideTravellerProfileData(ctx context.Context, travellerID string) (stylesText, interestsText, bookmarksText, reviewsText string, bookmarkedIDs, favoriteIDs, avoidIDs []string) {
	stylesText = "none stated"
	interestsText = "none stated"
	bookmarksText = "none"
	reviewsText = "none"

	if travellerID == "" {
		return
	}

	if u, err := s.Store.UserByID(ctx, travellerID); err == nil {
		if len(u.TravelStyle) > 0 {
			stylesText = strings.Join(u.TravelStyle, ", ")
		}
		if len(u.Interests) > 0 {
			interestsText = strings.Join(u.Interests, ", ")
		}
	}

	if saved, err := s.Store.SavedPlaces(ctx, travellerID); err == nil && len(saved) > 0 {
		var bNames []string
		for _, sp := range saved {
			if sp.PlaceID != "" {
				bookmarkedIDs = append(bookmarkedIDs, sp.PlaceID)
				if pl, err := s.Store.PlaceByID(ctx, sp.PlaceID); err == nil {
					bNames = append(bNames, pl.Name)
				}
			} else if sp.GeoPlaceID != "" {
				if gp, err := s.Store.GeoPlaceByID(ctx, sp.GeoPlaceID); err == nil {
					bNames = append(bNames, gp.Name)
				}
			}
		}
		if len(bNames) > 0 {
			bookmarksText = strings.Join(dedupe(bNames), ", ")
		}
	}

	if revs, err := s.Store.ReviewsByTraveller(ctx, travellerID); err == nil && len(revs) > 0 {
		var revList []string
		for _, rv := range revs {
			if rv.Rating >= 4 {
				favoriteIDs = append(favoriteIDs, rv.PlaceID)
				if pl, err := s.Store.PlaceByID(ctx, rv.PlaceID); err == nil {
					revList = append(revList, fmt.Sprintf("%s (★%d)", pl.Name, rv.Rating))
				}
			} else if rv.Rating <= 2 {
				avoidIDs = append(avoidIDs, rv.PlaceID)
			}
		}
		if len(revList) > 0 {
			reviewsText = strings.Join(dedupe(revList), ", ")
		}
	}

	return
}

func (s *Server) guideWeatherCondition(ctx context.Context, lat, lng float64) string {
	if s.TomorrowIOAPIKey == "" || (lat == 0 && lng == 0) {
		return "unknown"
	}
	snap, _, err := s.getOrFetchWeather(ctx, lat, lng)
	if err != nil {
		log.Printf("guide: current weather for the prompt (shown as unknown): %v", err)
		return "unknown"
	}
	return snap.Now.Condition
}

func (s *Server) guideTravellerStyles(ctx context.Context, travellerID string) []string {
	u, err := s.Store.UserByID(ctx, travellerID)
	if err != nil {
		return nil
	}
	return u.TravelStyle
}

// vendorCategoryIDs lists every real canonical category id, so the
// search_places tool description stays in sync with domain.VendorCategories
// automatically rather than drifting like the old free-text example did.
func vendorCategoryIDs() []string {
	ids := make([]string, 0, len(domain.VendorCategories))
	for _, c := range domain.VendorCategories {
		ids = append(ids, c.ID)
	}
	return ids
}

func guideTools() []gemini.Tool {
	return append([]gemini.Tool{
		{
			Type: "function",
			Function: gemini.ToolFunction{
				Name: "search_places",
				Description: "Search " +brand.Name+"'s own listings near the traveller (cafés, restaurants, stays, activities with " +
					"vibe, price, deals and opening data). Use this for quick asks near them; use find_places for anywhere else.",
				Parameters: map[string]any{
					"type": "object",
					"properties": map[string]any{
						"location": map[string]any{
							"type": "string",
							"description": "Optional: Specific town, city, or area if the traveller is asking about somewhere other than their current location (e.g. 'Galle', 'Mirissa', 'Ella', 'Kandy', 'Colombo', 'Sigiriya').",
						},
						"categories": map[string]any{
							"type": "array", "items": map[string]any{"type": "string"},
							"description": "Canonical category ids, e.g. [\"cafe\"], [\"surf-school\"]. Real options: " +
								strings.Join(vendorCategoryIDs(), ", "),
						},
						"tags": map[string]any{
							"type": "array", "items": map[string]any{"type": "string"},
							"description": `free-form interests, e.g. ["quiet", "pottery"]`,
						},
						"query": map[string]any{"type": "string",
							"description": "A free-text description of what the traveller wants, for semantic matching " +
								"beyond the structured filters above (e.g. 'a quiet spot to work with good coffee and wifi')."},
						"desiredProductive": map[string]any{"type": "number",
							"description": "1-5, how work-friendly/productive the traveller wants it, omit if no preference"},
						"desiredLoud": map[string]any{"type": "number",
							"description": "1-5, how lively/loud the traveller wants it (1=quiet), omit if no preference"},
						"desiredCrowded": map[string]any{"type": "number",
							"description": "1-5, how crowded the traveller wants it (1=empty), omit if no preference"},
						"maxDistanceKm":  map[string]any{"type": "number"},
						"maxPriceLevel":  map[string]any{"type": "string", "enum": []string{"$", "$$", "$$$"}},
						"requireIndoor":  map[string]any{"type": "boolean"},
						"requireOpenNow": map[string]any{"type": "boolean"},
						"requireSeaView": map[string]any{"type": "boolean"},
						"wantsDeals":     map[string]any{"type": "boolean"},
					},
				},
			},
		},
		{
			Type: "function",
			Function: gemini.ToolFunction{
				Name:        "get_place_details",
				Description: "Get full details for one specific place by id (blurb, hours, contact) to describe it more richly.",
				Parameters: map[string]any{
					"type":       "object",
					"properties": map[string]any{"placeId": map[string]any{"type": "string"}},
					"required":   []string{"placeId"},
				},
			},
		},
		{
			Type: "function",
			Function: gemini.ToolFunction{
				Name: "get_weather",
				Description: "Get the current weather/rain forecast for a named place " +
					"(town, landmark, or attraction), for when the traveller asks about somewhere other " +
					"than their own current location.",
				Parameters: map[string]any{
					"type": "object",
					"properties": map[string]any{
						"location": map[string]any{"type": "string",
							"description": `e.g. "Ella", "Sigiriya", "Galle"`},
					},
					"required": []string{"location"},
				},
			},
		},
		{
			Type: "function",
			Function: gemini.ToolFunction{
				Name:        "save_user_vibe",
				Description: "Permanently save the traveller's preferred travel styles and vibes to their profile. Use this after asking a new user for their vibe.",
				Parameters: map[string]any{
					"type":       "object",
					"properties": map[string]any{"vibes": map[string]any{"type": "array", "items": map[string]any{"type": "string"}}},
					"required":   []string{"vibes"},
				},
			},
		},
		{
			Type: "function",
			Function: gemini.ToolFunction{
				Name:        "search_events",
				Description: "Search upcoming published events (live music, workshops, pop-ups, markets, community gatherings) by location/region, category, or keyword.",
				Parameters: map[string]any{
					"type": "object",
					"properties": map[string]any{
						"location": map[string]any{"type": "string", "description": "Optional town or region name (e.g. 'Galle', 'Mirissa', 'Colombo')."},
						"category": map[string]any{"type": "string", "description": "Optional category (e.g. 'music', 'wellness', 'food', 'art', 'community')."},
						"query":    map[string]any{"type": "string", "description": "Optional free-text search query."},
					},
				},
			},
		},
	}, plannerTools()...)
}

// runGuideTool executes one tool call and returns its JSON result (fed
// back to the model as a "tool" message), any place ids it surfaced, and
// whether it used a free-text semantic query (search_places only).
type guideToolContext struct {
	UserMessage   string
	History       []domain.GuideMessage
	BookmarkedIDs []string
	FavoriteIDs   []string
	AvoidIDs      []string
	Interests     []string
	TravelStyles  []string
}

func (s *Server) runGuideTool(ctx context.Context, tc gemini.ToolCall, loc guideLocation, weather string, opt ...guideToolContext) (result string, placeIDs []string, usedSemanticQuery bool) {
	var userMessage string
	var history []domain.GuideMessage
	var bookmarkedIDs, favoriteIDs, avoidIDs, interests, travelStyles []string
	if len(opt) > 0 {
		userMessage = opt[0].UserMessage
		history = opt[0].History
		bookmarkedIDs = opt[0].BookmarkedIDs
		favoriteIDs = opt[0].FavoriteIDs
		avoidIDs = opt[0].AvoidIDs
		interests = opt[0].Interests
		travelStyles = opt[0].TravelStyles
	}
	switch tc.Function.Name {
	case "save_user_vibe":
		var args struct {
			Vibes []string `json:"vibes"`
		}
		_ = json.Unmarshal([]byte(tc.Function.Arguments), &args)
		c := auth.FromContext(ctx)
		if u, err := s.Store.UserByID(ctx, c.Subject); err == nil {
			if err := s.Store.UpdateUserProfile(ctx, u.ID, u.Name, u.Country, args.Vibes, u.Interests); err == nil {
				return `{"status":"ok", "message":"vibes saved"}`, nil, false
			}
		}
		return `{"error":"failed to save vibes"}`, nil, false

	case "search_places":
		var args struct {
			Location          string   `json:"location"`
			Categories        []string `json:"categories"`
			Tags              []string `json:"tags"`
			Query             string   `json:"query"`
			DesiredProductive *float64 `json:"desiredProductive"`
			DesiredLoud       *float64 `json:"desiredLoud"`
			DesiredCrowded    *float64 `json:"desiredCrowded"`
			MaxDistanceKm     *float64 `json:"maxDistanceKm"`
			MaxPriceLevel     string   `json:"maxPriceLevel"`
			RequireIndoor     *bool    `json:"requireIndoor"`
			RequireOpenNow    bool     `json:"requireOpenNow"`
			RequireSeaView    *bool    `json:"requireSeaView"`
			WantsDeals        bool     `json:"wantsDeals"`
		}
		_ = json.Unmarshal([]byte(tc.Function.Arguments), &args)

		effectiveLoc := loc
		targetRegion := geo.FindRegion(args.Location)
		if targetRegion == nil && args.Query != "" {
			targetRegion = geo.FindRegion(args.Query)
		}
		if targetRegion == nil && userMessage != "" {
			targetRegion = geo.FindRegion(userMessage)
		}
		if targetRegion == nil {
			for i := len(history) - 1; i >= 0; i-- {
				if history[i].Role == "user" {
					if r := geo.FindRegion(history[i].Content); r != nil {
						targetRegion = r
						break
					}
				}
			}
		}
		if targetRegion != nil {
			effectiveLoc = guideLocation{Known: true, Lat: targetRegion.Lat, Lng: targetRegion.Lng, Area: targetRegion.Name}
		}

		if args.MaxPriceLevel != "$" && args.MaxPriceLevel != "$$" && args.MaxPriceLevel != "$$$" {
			args.MaxPriceLevel = ""
		}
		args.DesiredProductive = clampVibe(args.DesiredProductive)
		args.DesiredLoud = clampVibe(args.DesiredLoud)
		args.DesiredCrowded = clampVibe(args.DesiredCrowded)

		var queryEmbedding []float64
		if q := strings.TrimSpace(args.Query); q != "" {
			if vecs, err := s.aiEmbed(ctx, aiFeatureGuideEmbed, []string{q}); err != nil {
				log.Printf("guide: embed search query, falling back to all places: %v", err)
			} else {
				queryEmbedding = vecs[0]
			}
		}

		var places []domain.Place
		var err error
		candidates := guideSearchCandidatesSetting()
		if len(queryEmbedding) > 0 {
			places, err = s.Store.NearestPlaces(ctx, queryEmbedding, effectiveLoc.Lat, effectiveLoc.Lng, args.MaxDistanceKm, candidates)
		} else {
			// No query embedding (no query, or Gemini failed): rank the
			// nearest spots rather than loading the whole catalogue.
			places, err = s.Store.PlacesNear(ctx, guideNearQuery(effectiveLoc, args.MaxDistanceKm, candidates))
		}
		if err != nil {
			log.Printf("guide: tool search_places, load places: %v", err)
			return `{"error":"could not load places"}`, nil, false
		}

		targetRegionName := ""
		if targetRegion != nil {
			targetRegionName = targetRegion.Name
		}

		ranked := recommend.Rank(places, recommend.Preferences{
			Categories: args.Categories, Tags: args.Tags,
			DesiredProductive: args.DesiredProductive, DesiredLoud: args.DesiredLoud, DesiredCrowded: args.DesiredCrowded,
			MaxDistanceKm: args.MaxDistanceKm, MaxPriceLevel: args.MaxPriceLevel,
			RequireIndoor: args.RequireIndoor, RequireOpenNow: args.RequireOpenNow, RequireSeaView: args.RequireSeaView,
			WantsDeals: args.WantsDeals, Lat: effectiveLoc.Lat, Lng: effectiveLoc.Lng, QueryEmbedding: queryEmbedding,
			BookmarkedIDs: bookmarkedIDs, FavoritedIDs: favoriteIDs, AvoidIDs: avoidIDs,
			TargetRegion: targetRegionName, QueryText: args.Query,
			TravelStyles: travelStyles, Interests: interests,
		}, weather)
		ranked = s.unifiedGuideOrder(ctx, ranked, effectiveLoc, queryEmbedding, weather)

		// Fallback safety net: if fewer than 2 results found and we have a target region or query,
		// pull matching places directly from Spotto catalog so Mirissa, Arugam Bay, etc. never return empty!
		if len(ranked) < 2 {
			searchQ := args.Query
			if targetRegion != nil {
				targetName := targetRegion.Name
				if searchQ == "" {
					searchQ = targetName
				} else if !strings.Contains(strings.ToLower(searchQ), strings.ToLower(targetName)) {
					searchQ = targetName + " " + searchQ
				}
			}
			tMock := &guideTurn{
				loc:           effectiveLoc,
				bookmarkedIDs: bookmarkedIDs,
				favoriteIDs:   favoriteIDs,
				avoidIDs:      avoidIDs,
				interests:     interests,
			}
			catalog := s.searchCatalogPlaces(ctx, searchQ, 8, effectiveLoc, tMock)
			for _, cp := range catalog {
				already := false
				for _, r := range ranked {
					if r.Place.ID == strings.TrimPrefix(cp.Ref, "p:") || ("p:"+r.Place.ID) == cp.Ref {
						already = true
						break
					}
				}
				if already {
					continue
				}
				rawID := strings.TrimPrefix(cp.Ref, "p:")
				if p, err := s.Store.PlaceByID(ctx, rawID); err == nil {
					ranked = append(ranked, recommend.Scored{
						Place: p,
						Score: 1.0,
						Reasons: []string{"in " + effectiveLoc.Area},
					})
				}
			}
		}

		if len(ranked) > 8 {
			ranked = ranked[:8]
		}

		out := guideSearchResults(ranked, effectiveLoc)
		for _, p := range out {
			placeIDs = append(placeIDs, p.ID)
		}
		b, _ := json.Marshal(map[string]any{"places": out})
		return string(b), placeIDs, len(queryEmbedding) > 0

	case "get_place_details":
		var args struct {
			PlaceID string `json:"placeId"`
		}
		_ = json.Unmarshal([]byte(tc.Function.Arguments), &args)
		p, err := s.Store.PlaceByID(ctx, args.PlaceID)
		if err != nil {
			if !errors.Is(err, postgres.ErrNotFound) {
				log.Printf("guide: tool get_place_details place_id=%s: %v", args.PlaceID, err)
			}
			return `{"error":"place not found"}`, nil, false
		}
		b, _ := json.Marshal(s.placeJSON(ctx, p))
		return string(b), []string{p.ID}, false

	case "get_weather":
		var args struct {
			Location string `json:"location"`
		}
		_ = json.Unmarshal([]byte(tc.Function.Arguments), &args)
		if s.TomorrowIOAPIKey == "" {
			return `{"error":"weather is not configured"}`, nil, false
		}
		var facts struct {
			Lat float64 `json:"lat"`
			Lng float64 `json:"lng"`
		}
		name := strings.TrimSpace(args.Location)
		if p, err := s.Store.PlaceByName(ctx, name); err == nil {
			name = p.Name
			_ = json.Unmarshal(p.Data, &facts)
		} else if s.Places != nil {
			// Not a Spotto listing (most towns aren't): find it on Google.
			g, err := s.Places.SearchText(ctx, name)
			if err != nil {
				log.Printf("guide: tool get_weather, look up location on Google Places: %v", err)
				return `{"error":"couldn't find that location"}`, nil, false
			}
			name, facts.Lat, facts.Lng = g.Name, g.Lat, g.Lng
		} else {
			return `{"error":"couldn't find that location"}`, nil, false
		}
		if facts.Lat == 0 && facts.Lng == 0 {
			return `{"error":"no coordinates for this location"}`, nil, false
		}
		snap, _, err := s.getOrFetchWeather(ctx, facts.Lat, facts.Lng)
		if err != nil {
			log.Printf("guide: tool get_weather for %q: %v", name, err)
			return `{"error":"weather unavailable right now"}`, nil, false
		}
		b, _ := json.Marshal(map[string]any{
			"location":          name,
			"condition":         snap.Now.Condition,
			"conditionLabel":    snap.Now.ConditionLabel,
			"tempC":             snap.Now.Temp,
			"precipProbability": snap.Now.PrecipProbability,
			"high":              snap.High,
			"low":               snap.Low,
		})
		return string(b), nil, false

	case "search_events":
		var args struct {
			Location string `json:"location"`
			Category string `json:"category"`
			Query    string `json:"query"`
		}
		_ = json.Unmarshal([]byte(tc.Function.Arguments), &args)
		var regionID string
		if r := geo.FindRegion(args.Location); r != nil {
			regionID = r.ID
		}
		from := time.Now().Add(-2 * time.Hour)
		events, err := s.Store.ListEvents(ctx, postgres.EventFilter{
			Status:   domain.EventPublished,
			Category: strings.TrimSpace(args.Category),
			RegionID: regionID,
			Query:    strings.TrimSpace(args.Query),
			From:     &from,
			Limit:    20,
		})
		if err != nil {
			log.Printf("guide: tool search_events: %v", err)
			return `{"error":"events unavailable"}`, nil, false
		}
		b, _ := json.Marshal(map[string]any{"events": events})
		return string(b), nil, false

	default:
		return fmt.Sprintf(`{"error":"unknown tool %s"}`, tc.Function.Name), nil, false
	}
}

// clampVibe keeps an LLM-supplied desired-vibe value inside the 1-5 range
// the tool schema promises, rather than letting an out-of-range value
// (hallucinated or otherwise) distort recommend.vibeScore's distance math.
func clampVibe(v *float64) *float64 {
	if v == nil {
		return nil
	}
	c := *v
	if c < 1 {
		c = 1
	} else if c > 5 {
		c = 5
	}
	return &c
}

func dedupe(ids []string) []string {
	seen := map[string]bool{}
	out := make([]string, 0, len(ids))
	for _, id := range ids {
		if !seen[id] {
			seen[id] = true
			out = append(out, id)
		}
	}
	return out
}

// handleGuideClearConversation clears the active or specified Local Guide chat history.
func (s *Server) handleGuideClearConversation(w http.ResponseWriter, r *http.Request) {
	c := auth.FromContext(r.Context())
	var req struct {
		ConversationID string `json:"conversationId"`
	}
	// The body is optional (no body clears the latest conversation), so a
	// missing or unreadable one isn't an error; readJSON would answer 400.
	_ = json.NewDecoder(r.Body).Decode(&req)
	var err error
	if req.ConversationID != "" {
		err = s.Store.ClearGuideConversation(r.Context(), req.ConversationID, c.Subject)
	} else {
		err = s.Store.ClearLatestGuideConversation(r.Context(), c.Subject)
	}
	if err != nil && !errors.Is(err, postgres.ErrNotFound) {
		writeInternalErr(w, err, "clear guide conversation "+orDash(req.ConversationID)+" user="+c.Subject)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"status":  "ok",
		"message": "Chat history cleared",
	})
}

// handleGuideSummarizeConversation creates a compact, actionable summary of the traveller's conversation.
func (s *Server) handleGuideSummarizeConversation(w http.ResponseWriter, r *http.Request) {
	c := auth.FromContext(r.Context())
	conv, err := s.Store.LatestGuideConversation(r.Context(), c.Subject)
	if err != nil {
		if !errors.Is(err, postgres.ErrNotFound) {
			log.Printf("guide: summary, load latest conversation user=%s (answered as empty): %v", c.Subject, err)
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"title":   "Travel Summary",
			"summary": "No conversation history to summarize yet. Chat with Local Guide to explore places and plan trips!",
			"places":  []any{},
		})
		return
	}
	messages, err := s.Store.GuideMessagesByConversation(r.Context(), conv.ID)
	if err != nil {
		log.Printf("guide: summary, load messages conversation=%s (answered as empty): %v", conv.ID, err)
	}
	if err != nil || len(messages) == 0 {
		writeJSON(w, http.StatusOK, map[string]any{
			"title":   "Travel Summary",
			"summary": "No conversation history to summarize yet. Chat with Local Guide to explore places and plan trips!",
			"places":  []any{},
		})
		return
	}

	var placeIDs []string
	for _, m := range messages {
		placeIDs = append(placeIDs, m.PlaceIDs...)
		var p guidePayload
		if len(m.Payload) > 0 && json.Unmarshal(m.Payload, &p) == nil && p.Plan != nil {
			for _, d := range p.Plan.Days {
				for _, st := range d.Stops {
					if st.Place.PlaceID != "" {
						placeIDs = append(placeIDs, st.Place.PlaceID)
					}
				}
			}
		}
	}
	cards := map[string]guidePlaceCard{}
	for id, pl := range s.guidePlacesByID(r.Context(), dedupe(placeIDs)) {
		cards[id] = guidePlaceCardFor(pl, s.placeJSON(r.Context(), pl), guideLocation{})
	}

	var transcript strings.Builder
	for _, m := range messages {
		transcript.WriteString(strings.ToUpper(m.Role) + ": " + m.Content + "\n")
	}

	prompt := `Summarize this Local Guide travel conversation into a compact, clean travel plan and brief.
Format with:
- Title: A catchy 3-6 word title (e.g. "Mirissa & Weligama Coastal Getaway")
- Overview: 1-2 concise sentences
- Key Spots & Highlights: Bullets of top places discussed with why visit and quick tip
- Practical Tips: 2-3 essential tips (best time, transport, booking)

Keep it concise, clear, and actionable. Do not use generic filler.`

	summaryText := ""
	title := "Trip Summary & Recommendations"
	aiMessages := []gemini.Message{
		{Role: "system", Content: prompt},
		{Role: "user", Content: transcript.String()},
	}
	resp, _, err := s.aiComplete(r.Context(), aiFeatureGuideChat, aiMessages, nil)
	if err != nil {
		log.Printf("guide: summary, AI call conversation=%s (using the plain summary): %v", conv.ID, err)
	}
	if err == nil && resp.Content != "" {
		summaryText = resp.Content
		lines := strings.Split(summaryText, "\n")
		for _, line := range lines {
			line = strings.TrimSpace(strings.TrimPrefix(line, "#"))
			if strings.HasPrefix(strings.ToLower(line), "title:") {
				title = strings.TrimSpace(line[6:])
				break
			} else if len(line) > 5 && len(line) < 50 && !strings.HasPrefix(line, "-") && !strings.HasPrefix(line, "*") {
				title = line
				break
			}
		}
	} else {
		summaryText = "Saved highlights from your conversation with Local Guide."
	}

	placeList := make([]guidePlaceCard, 0, len(cards))
	for _, card := range cards {
		if card.Description == "" {
			card.Description = extractPlaceDescription(summaryText, card.Name)
		}
		placeList = append(placeList, card)
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"title":   title,
		"summary": summaryText,
		"places":  placeList,
	})
}

func isRequestingAlternativesOrMore(msg string) bool {
	lower := strings.ToLower(msg)
	triggers := []string{
		// More / additional
		"more place", "more spot", "more option", "more choice", "more suggestion", "more recommendation",
		"give me more", "give more", "show more",
		// Other / alternatives
		"other place", "other spot", "other option", "other choice", "other suggestion", "other recommendation",
		"give other", "show other", "another place", "another spot", "another option", "another choice",
		"alternative", "something else", "anything else", "something different", "somewhere else",
		// Different / fresh / new
		"different place", "different spot", "different option", "different choice", "different suggestion", "different recommendation",
		"new place", "new spot", "new option", "new choice", "fresh place", "fresh spot",
		// Rejection / dislike
		"dont like", "don't like", "dislike", "not these", "not this", "hate these", "dont want", "don't want",
		// Swapping / changing / replacing
		"swap place", "swap spot", "swap these", "swap this", "swap stop",
		"change place", "change spot", "change these", "change this", "change stop",
		"replace",
	}
	for _, t := range triggers {
		if strings.Contains(lower, t) {
			return true
		}
	}
	return false
}

func guideSuggestionsForReply(res guideChatResult, cards []guidePlaceCard) []string {
	if res.Payload != nil && res.Payload.Plan != nil {
		return []string{
			"🔄 Give me more options",
			"🏖️ Beach vibe stops",
			"☕ Cafes & chill spots",
			"📅 Add to trip calendar",
		}
	}
	if len(cards) > 0 || len(res.PlaceIDs) > 0 {
		return []string{
			"🔄 Give me more options",
			"📅 Plan a trip with these",
			"☕ Cafes & chill",
			"🏖️ Beach vibe",
			"📍 Closer spots",
		}
	}
	return []string{
		"📅 Plan a trip here",
		"☕ Best cafes nearby",
		"🏖️ Fun things to do",
		"🔄 More recommendations",
	}
}

