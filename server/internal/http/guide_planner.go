package httpapi

// Local Guide trip planner. A trip request runs in three steps, each a tool
// the model calls instead of writing a long text answer:
//
//  1. ask_trip_questions — the app shows a card with tappable answers
//     (dates/nights, hotel, area, interests…) before anything is planned.
//  2. find_places + propose_trip_plan — real places from Google Places
//     anywhere in the world, arranged into days; the app shows a visual
//     plan (photos, ratings, map, directions).
//  3. add_to_calendar — "please add this to calendar": the app adds the
//     whole plan, or only the places named, to its Trip calendar.
//
// The three "card" tools end the turn: their arguments become the reply's
// payload (stored in guide_messages.payload) and their short message is the
// reply text. Places in a plan are referenced by "g:<geo place id>" or
// "p:<catalog place id>" and must exist, so the model can't invent one.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"math"
	"net/url"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/spotto/server/internal/domain"
	"github.com/spotto/server/internal/gemini"
	"github.com/spotto/server/internal/geo"
	"github.com/spotto/server/internal/googleplaces"
	"github.com/spotto/server/internal/store/postgres"
	"github.com/spotto/server/internal/brand"
)

// guideMaxFindPlaces caps Google Places searches per reply (each is billed).
const guideMaxFindPlaces = 6

// Payload types.
const (
	guidePayloadQuestions = "questions"
	guidePayloadPlan      = "plan"
	guidePayloadCalendar  = "calendar"
)

// guidePayload is the structured card shown with an assistant turn.
type guidePayload struct {
	Type      string          `json:"type"`
	Questions *guideQuestions `json:"questions,omitempty"`
	Plan      *guidePlan      `json:"plan,omitempty"`
	Calendar  *guideCalendar  `json:"calendar,omitempty"`
	// Sources are the web pages a web_search answer came from, kept with
	// the stored message so a resumed chat shows them (guide_web_search.go).
	Sources       []gemini.WebSource `json:"sources,omitempty"`
	SearchQueries []string           `json:"searchQueries,omitempty"`
}

type guideQuestions struct {
	Questions []guideQuestion `json:"questions"`
}

// guideQuestion kinds: single (pick one chip), multi (pick several), text
// (type an answer; options are quick picks), dates (date-range picker).
type guideQuestion struct {
	ID      string   `json:"id"`
	Text    string   `json:"text"`
	Kind    string   `json:"kind"`
	Options []string `json:"options,omitempty"`
}

// guidePlanPlace is everything the app needs to draw a stop without another
// request. Exactly one of PlaceID (Spotto catalog) or GeoPlaceID is set.
type guidePlanPlace struct {
	Ref         string   `json:"ref"`
	PlaceID     string   `json:"placeId,omitempty"`
	GeoPlaceID  string   `json:"geoPlaceId,omitempty"`
	Name        string   `json:"name"`
	Kind        string   `json:"kind,omitempty"`
	Address     string   `json:"address,omitempty"`
	Rating      *float64 `json:"rating,omitempty"`
	RatingCount int      `json:"ratingCount,omitempty"`
	Lat         float64  `json:"lat"`
	Lng         float64  `json:"lng"`
	PhotoURL    string   `json:"photoUrl,omitempty"`
	MapsURL     string   `json:"mapsUrl,omitempty"`
}

type guidePlanStop struct {
	Time        string         `json:"time,omitempty"` // "HH:mm"
	DurationMin int            `json:"durationMin,omitempty"`
	Note        string         `json:"note,omitempty"`
	Place       guidePlanPlace `json:"place"`
}

type guidePlanDay struct {
	Title string          `json:"title,omitempty"`
	Date  string          `json:"date,omitempty"` // YYYY-MM-DD
	Stops []guidePlanStop `json:"stops"`
}

type guidePlan struct {
	ID        string         `json:"id"`
	Title     string         `json:"title"`
	Area      string         `json:"area,omitempty"`
	StartDate string         `json:"startDate,omitempty"` // YYYY-MM-DD
	Nights    int            `json:"nights,omitempty"`
	Stay      string         `json:"stay,omitempty"`
	Days      []guidePlanDay `json:"days"`
	Tips      []string       `json:"tips,omitempty"`
	// TripDay is the 1-based day of the traveller's existing trip this plan
	// starts on, when they named one ("plan my 2nd day"). 0 when unknown.
	TripDay int `json:"tripDay,omitempty"`
}

// guideCalendar asks the app to add stops to its Trip calendar. Mode is
// "new" (a new trip), "current" (the active trip) or "ask" (the app asks).
type guideCalendar struct {
	PlanID    string              `json:"planId,omitempty"`
	Mode      string              `json:"mode"`
	Title     string              `json:"title"`
	StartDate string              `json:"startDate,omitempty"`
	DayCount  int                 `json:"dayCount"`
	Stops     []guideCalendarStop `json:"stops"`
	// Hints for which day of the current trip the stops belong on.
	TripDay int    `json:"tripDay,omitempty"`
	Area    string `json:"area,omitempty"`
}

type guideCalendarStop struct {
	DayIndex int            `json:"dayIndex"`
	Time     string         `json:"time,omitempty"`
	Place    guidePlanPlace `json:"place"`
}

// guideTurn is the state of one reply: plans from earlier turns (for
// add_to_calendar), the Places search budget, and the card, once a card
// tool has been called.
type guideTurn struct {
	plans         map[string]guidePlan
	findCalls     int
	payload       *guidePayload
	message       string
	loc           guideLocation
	bookmarkedIDs []string
	favoriteIDs   []string
	avoidIDs      []string
	interests     []string
	travelStyles  []string
	// travellerID is the signed-in traveller ("" for none), for the day
	// planner's match profile.
	travellerID string
}

func newGuideTurn(history []domain.GuideMessage, loc guideLocation) *guideTurn {
	t := &guideTurn{plans: map[string]guidePlan{}, loc: loc}
	for _, m := range history {
		var p guidePayload
		if len(m.Payload) > 0 && json.Unmarshal(m.Payload, &p) == nil && p.Plan != nil {
			t.plans[p.Plan.ID] = *p.Plan
		}
	}
	return t
}

// catalogPlacesCache caches the 1,082 curated places in memory for 10 minutes so
// multiple find_places rounds during trip planning don't repeatedly query Postgres.
type catalogPlacesCache struct {
	mu        sync.RWMutex
	places    []domain.Place
	fetchedAt time.Time
}

var globalCatalogCache = &catalogPlacesCache{}

func (s *Server) getCachedCatalogPlaces(ctx context.Context) ([]domain.Place, error) {
	globalCatalogCache.mu.RLock()
	if len(globalCatalogCache.places) > 0 && time.Since(globalCatalogCache.fetchedAt) < 10*time.Minute {
		cached := globalCatalogCache.places
		globalCatalogCache.mu.RUnlock()
		return cached, nil
	}
	globalCatalogCache.mu.RUnlock()

	// The planner's catalogue search scores names, regions, categories and
	// ratings only, so leave the embeddings out: they are most of each
	// spot's size and this list is kept in memory for 10 minutes.
	places, err := s.Store.PlacesNear(ctx, postgres.PlacesNearQuery{})
	if err != nil {
		return nil, fmt.Errorf("load catalog places: %w", err)
	}

	globalCatalogCache.mu.Lock()
	globalCatalogCache.places = places
	globalCatalogCache.fetchedAt = time.Now()
	globalCatalogCache.mu.Unlock()

	return places, nil
}

// latestPlanID is the most recent plan, for "add this to calendar" when the
// model doesn't pass an id.
func latestPlanID(history []domain.GuideMessage) string {
	for i := len(history) - 1; i >= 0; i-- {
		var p guidePayload
		if len(history[i].Payload) > 0 && json.Unmarshal(history[i].Payload, &p) == nil && p.Plan != nil {
			return p.Plan.ID
		}
	}
	return ""
}

func plannerTools() []gemini.Tool {
	str := func(desc string) map[string]any { return map[string]any{"type": "string", "description": desc} }
	return []gemini.Tool{
		{
			Type: "function",
			Function: gemini.ToolFunction{
				Name: "ask_trip_questions",
				Description: "Show the traveller a card of short questions with tappable answers before planning a trip. " +
					"Use it first whenever they ask you to plan or create a trip and haven't given these details yet. " +
					"Skip anything they already told you.",
				Parameters: map[string]any{
					"type": "object",
					"properties": map[string]any{
						"message": str("One short friendly sentence shown above the questions."),
						"questions": map[string]any{
							"type": "array",
							"items": map[string]any{
								"type": "object",
								"properties": map[string]any{
									"id":   str("Short id, e.g. dates, hotel, area, interests, pace, budget."),
									"text": str("The question, short."),
									"kind": map[string]any{"type": "string", "enum": []string{"single", "multi", "text", "dates"},
										"description": "single = pick one option, multi = pick several, text = typed answer (options are quick picks), dates = travel dates."},
									"options": map[string]any{"type": "array", "items": map[string]any{"type": "string"},
										"description": "2-6 short answer chips."},
								},
								"required": []string{"id", "text", "kind"},
							},
						},
					},
					"required": []string{"message", "questions"},
				},
			},
		},
		{
			Type: "function",
			Function: gemini.ToolFunction{
				Name: "find_places",
				Description: "Search Google Places for real places anywhere in the world, e.g. \"top sights in Sigiriya, Sri Lanka\", " +
					"\"breakfast cafes near Hotel Sigiriya\", \"sunset viewpoints near Dambulla\". Returns refs to use in propose_trip_plan. " +
					"Use specific queries that include the town and country. At most " + fmt.Sprint(guideMaxFindPlaces) + " searches per reply.",
				Parameters: map[string]any{
					"type": "object",
					"properties": map[string]any{
						"query": str("Free-text search including the place/area name."),
						"limit": map[string]any{"type": "number", "description": "How many results, 3-8 (default 6)."},
					},
					"required": []string{"query"},
				},
			},
		},
		{
			Type: "function",
			Function: gemini.ToolFunction{
				Name: "propose_trip_plan",
				Description: "Show the traveller a visual day-by-day trip plan. Every stop must use a ref returned by find_places " +
					"or search_places. Order each day sensibly by location and opening times.",
				Parameters: map[string]any{
					"type": "object",
					"properties": map[string]any{
						"message":   str("One or two short sentences shown above the plan. No list of places — the card shows them."),
						"title":     str("e.g. \"2 nights in Sigiriya\""),
						"area":      str("Main town/area."),
						"startDate": str("YYYY-MM-DD if the traveller gave dates, else omit."),
						"nights":    map[string]any{"type": "number"},
						"tripDay": map[string]any{"type": "number", "description": "Only when the traveller asks for a specific day of the trip they already have " +
							"(\"plan my 2nd day\", \"places for day 3\"): that 1-based day number. The plan's first day goes on it. Otherwise omit."},
						"stay":      str("Their hotel, if they said."),
						"days": map[string]any{
							"type": "array",
							"items": map[string]any{
								"type": "object",
								"properties": map[string]any{
									"title": str("Theme of the day, e.g. \"Rock fortress & village\""),
									"stops": map[string]any{
										"type": "array",
										"items": map[string]any{
											"type": "object",
											"properties": map[string]any{
												"ref":         str("A ref from find_places/search_places."),
												"time":        str("Suggested start, HH:mm (24h)."),
												"durationMin": map[string]any{"type": "number"},
												"note":        str("One or two sentences: why go and a practical tip."),
											},
											"required": []string{"ref", "time", "note"},
										},
									},
								},
								"required": []string{"stops"},
							},
						},
						"tips": map[string]any{"type": "array", "items": map[string]any{"type": "string"},
							"description": "Up to 3 short practical tips (tickets, dress code, best time)."},
					},
					"required": []string{"message", "title", "days"},
				},
			},
		},
		{
			Type: "function",
			Function: gemini.ToolFunction{
				Name: "add_to_calendar",
				Description: "Add a trip plan, or some of its places, to the traveller's " +brand.Name+" Trip calendar when they ask " +
					"(\"add this to my calendar\", \"put Pidurangala on day 2\"). Use mode \"ask\" unless they said whether it's a new trip " +
					"or their current trip.",
				Parameters: map[string]any{
					"type": "object",
					"properties": map[string]any{
						"message": str("One short sentence, e.g. \"Here you go — where should I put it?\""),
						"planId":  str("The plan's id (shown as planId in the conversation). Omit for the latest plan."),
						"mode":    map[string]any{"type": "string", "enum": []string{"ask", "new", "current"}},
						"stops": map[string]any{
							"type":        "array",
							"description": "Only when adding some places, not the whole plan.",
							"items": map[string]any{
								"type": "object",
								"properties": map[string]any{
									"ref":      str("A place ref from the plan or from find_places."),
									"dayIndex": map[string]any{"type": "number", "description": "0-based day of the trip."},
									"time":     str("HH:mm"),
								},
								"required": []string{"ref"},
							},
						},
					},
					"required": []string{"message", "mode"},
				},
			},
		},
	}
}

// runPlannerTool handles the planner's tools. handled is false for any
// other tool. The card tools set turn.payload, which ends the reply.
func (s *Server) runPlannerTool(ctx context.Context, tc gemini.ToolCall, turn *guideTurn, history []domain.GuideMessage) (result string, handled bool) {
	switch tc.Function.Name {
	case "ask_trip_questions":
		var args struct {
			Message   string          `json:"message"`
			Questions []guideQuestion `json:"questions"`
		}
		_ = json.Unmarshal([]byte(tc.Function.Arguments), &args)
		qs := cleanQuestions(args.Questions)
		if len(qs) == 0 {
			return `{"error":"no usable questions"}`, true
		}
		turn.payload = &guidePayload{Type: guidePayloadQuestions, Questions: &guideQuestions{Questions: qs}}
		turn.message = cardMessage(args.Message, "A few quick questions so I can plan this properly:")
		return `{"status":"shown"}`, true

	case "find_places":
		var args struct {
			Query string  `json:"query"`
			Limit float64 `json:"limit"`
		}
		_ = json.Unmarshal([]byte(tc.Function.Arguments), &args)
		return s.findPlacesTool(ctx, turn, strings.TrimSpace(args.Query), int(args.Limit)), true

	case "propose_trip_plan":
		var args struct {
			Message   string   `json:"message"`
			Title     string   `json:"title"`
			Area      string   `json:"area"`
			StartDate string   `json:"startDate"`
			Nights    float64  `json:"nights"`
			TripDay   float64  `json:"tripDay"`
			Stay      string   `json:"stay"`
			Tips      []string `json:"tips"`
			Days      []struct {
				Title string `json:"title"`
				Stops []struct {
					Ref         string  `json:"ref"`
					Time        string  `json:"time"`
					DurationMin float64 `json:"durationMin"`
					Note        string  `json:"note"`
				} `json:"stops"`
			} `json:"days"`
		}
		if err := json.Unmarshal([]byte(tc.Function.Arguments), &args); err != nil {
			return `{"error":"arguments were not valid JSON"}`, true
		}
		plan := guidePlan{
			ID: newID("gplan"), Title: strings.TrimSpace(args.Title), Area: strings.TrimSpace(args.Area),
			StartDate: validDate(args.StartDate), Nights: int(args.Nights), Stay: strings.TrimSpace(args.Stay),
			Tips: limitStrings(args.Tips, 3),
		}
		if d := int(args.TripDay); d >= 1 && d <= 60 {
			plan.TripDay = d
		}
		var dropped []string
		resolved := map[string]guidePlanPlace{}
		for i, d := range args.Days {
			day := guidePlanDay{Title: strings.TrimSpace(d.Title)}
			if plan.StartDate != "" {
				day.Date = addDays(plan.StartDate, i)
			}
			for _, st := range d.Stops {
				p, ok := resolved[st.Ref]
				if !ok {
					var err error
					if p, err = s.resolvePlanRef(ctx, st.Ref); err != nil {
						dropped = append(dropped, st.Ref)
						continue
					}
					resolved[st.Ref] = p
				}
				day.Stops = append(day.Stops, guidePlanStop{
					Time: validClock(st.Time), DurationMin: int(st.DurationMin), Note: strings.TrimSpace(st.Note), Place: p,
				})
			}
			if len(day.Stops) > 0 {
				plan.Days = append(plan.Days, day)
			}
		}
		if len(plan.Days) == 0 {
			return `{"error":"none of the refs were real places — call find_places and use the refs it returns"}`, true
		}
		s.fillPlanFromDayPlanner(ctx, turn, &plan)
		if plan.Title == "" {
			plan.Title = "Your trip"
		}
		if len(dropped) > 0 {
			log.Printf("guide: plan dropped unknown refs %v", dropped)
		}
		turn.payload = &guidePayload{Type: guidePayloadPlan, Plan: &plan}
		turn.message = cardMessage(args.Message, "Here's a plan — tap any place for details.")
		return `{"status":"shown","planId":"` + plan.ID + `"}`, true

	case "add_to_calendar":
		var args struct {
			Message string `json:"message"`
			PlanID  string `json:"planId"`
			Mode    string `json:"mode"`
			Stops   []struct {
				Ref      string   `json:"ref"`
				DayIndex *float64 `json:"dayIndex"`
				Time     string   `json:"time"`
			} `json:"stops"`
		}
		_ = json.Unmarshal([]byte(tc.Function.Arguments), &args)
		planID := strings.TrimSpace(args.PlanID)
		if _, ok := turn.plans[planID]; !ok {
			planID = latestPlanID(history)
		}
		plan, hasPlan := turn.plans[planID]
		mode := args.Mode
		if mode != "new" && mode != "current" {
			mode = "ask"
		}
		cal := guideCalendar{Mode: mode}
		if hasPlan {
			cal.PlanID, cal.Title, cal.StartDate = plan.ID, plan.Title, plan.StartDate
			cal.TripDay, cal.Area = plan.TripDay, plan.Area
			cal.DayCount = max(len(plan.Days), plan.Nights+1)
		}
		if len(args.Stops) == 0 {
			if !hasPlan {
				return `{"error":"there is no trip plan yet — plan one first, or name the places to add"}`, true
			}
			cal.Stops = planCalendarStops(plan)
		} else {
			for _, st := range args.Stops {
				p, err := s.resolvePlanRef(ctx, st.Ref)
				if err != nil {
					continue
				}
				day, at := 0, validClock(st.Time)
				if st.DayIndex != nil {
					day = max(0, int(*st.DayIndex))
					// The model placed this stop on a trip day itself, so the
					// plan's tripDay must not shift it again in the app.
					cal.TripDay = 0
				} else if i, t, ok := findInPlan(plan, p.Ref); hasPlan && ok {
					day = i
					if at == "" {
						at = t
					}
				}
				cal.Stops = append(cal.Stops, guideCalendarStop{DayIndex: day, Time: at, Place: p})
				cal.DayCount = max(cal.DayCount, day+1)
			}
			if len(cal.Stops) == 0 {
				return `{"error":"none of those refs are real places"}`, true
			}
			if cal.Title == "" {
				cal.Title = "My trip"
			}
		}
		turn.payload = &guidePayload{Type: guidePayloadCalendar, Calendar: &cal}
		turn.message = cardMessage(args.Message, "Ready to add to your Trip calendar:")
		return `{"status":"shown"}`, true
	}
	return "", false
}

type guidePlanSearchResult struct {
	Ref          string   `json:"ref"`
	Name         string   `json:"name"`
	Kind         string   `json:"kind,omitempty"`
	Address      string   `json:"address,omitempty"`
	Rating       *float64 `json:"rating,omitempty"`
	RatingCount  int      `json:"ratingCount,omitempty"`
	Summary      string   `json:"summary,omitempty"`
	Lat          float64  `json:"lat"`
	Lng          float64  `json:"lng"`
	DistanceKm   *float64 `json:"distanceKm,omitempty"`
	DistanceText string   `json:"distanceText,omitempty"`
}

// findPlacesTool searches Spotto's curated catalog FIRST. If our database
// has matching places (>= 2), they are returned directly, saving all external
// API charges. Google Places API is used only as a secondary fallback for
// overseas or uncataloged locations.
func (s *Server) findPlacesTool(ctx context.Context, turn *guideTurn, query string, limit int) string {
	if query == "" {
		return `{"error":"query is required"}`
	}
	if turn.findCalls >= guideMaxFindPlaces {
		return `{"error":"search limit reached for this reply"}`
	}
	turn.findCalls++
	if limit < 3 || limit > 8 {
		limit = 6
	}

	// Cache key includes rough location and avoidIDs so distance calculations remain accurate
	// and requests for more/different places never return previously avoided cached results.
	key := fmt.Sprintf("%s|%d|%.2f|%.2f|avoid:%s", strings.ToLower(query), limit, turn.loc.Lat, turn.loc.Lng, strings.Join(turn.avoidIDs, ","))
	if cached, ok := findPlacesCache.get(key); ok {
		return cached
	}

	// 1. DATABASE FIRST: Search Spotto's 1,082 curated places
	catalogResults := s.searchCatalogPlaces(ctx, query, limit, turn.loc, turn)
	if len(catalogResults) >= 2 {
		b, _ := json.Marshal(map[string]any{"places": catalogResults})
		findPlacesCache.put(key, string(b))
		return string(b)
	}

	// 2. GOOGLE MAPS API FALLBACK: Only if our catalog has fewer than 2 matches
	type result struct {
		Ref          string   `json:"ref"`
		Name         string   `json:"name"`
		Kind         string   `json:"kind,omitempty"`
		Address      string   `json:"address,omitempty"`
		Rating       *float64 `json:"rating,omitempty"`
		RatingCount  int      `json:"ratingCount,omitempty"`
		Summary      string   `json:"summary,omitempty"`
		Lat          float64  `json:"lat"`
		Lng          float64  `json:"lng"`
		DistanceKm   *float64 `json:"distanceKm,omitempty"`
		DistanceText string   `json:"distanceText,omitempty"`
	}

	var found []googleplaces.Place
	var googleErr error
	if s.Places != nil {
		found, googleErr = s.Places.SearchTextMany(ctx, query, limit)
	}

	if len(found) > 0 {
		avoidMap := make(map[string]bool, len(turn.avoidIDs))
		for _, id := range turn.avoidIDs {
			avoidMap[id] = true
		}
		out := make([]result, 0, len(found))
		for _, p := range found {
			var catalogID string
			if catID := s.matchCatalogPlace(ctx, p.Name, p.Lat, p.Lng); catID != "" {
				if avoidMap[catID] {
					continue
				}
				catalogID = catID
			}
			geoID, err := s.Store.UpsertGeoPlace(ctx, domain.GeoPlace{
				ID: newID("gp"), GooglePlaceID: p.ID, Name: p.Name, Lat: p.Lat, Lng: p.Lng,
				Address: p.Address, City: p.City, CountryCode: p.CountryCode, Kind: googleplaces.Kind(p.PrimaryType, p.Types),
				Rating: p.Rating, RatingCount: p.RatingCount, PhotoName: p.PhotoName, MapsURL: p.MapsURL, Types: p.Types,
			})
			if err != nil {
				log.Printf("guide: save Google place to geo_places: %v", err)
				continue
			}
			if avoidMap[geoID] {
				continue
			}
			ref := "g:" + geoID
			if catalogID != "" {
				ref = "p:" + catalogID
			}

			var distKm *float64
			var distText string
			if turn.loc.Known && (turn.loc.Lat != 0 || turn.loc.Lng != 0) && (p.Lat != 0 || p.Lng != 0) {
				d := geo.HaversineKm(turn.loc.Lat, turn.loc.Lng, p.Lat, p.Lng)
				d = math.Round(d*10) / 10
				distKm = &d
				if d < 1.0 {
					distText = fmt.Sprintf("%d m away", int(d*1000))
				} else if d < 10.0 {
					distText = fmt.Sprintf("%.1f km from you", d)
				} else {
					distText = fmt.Sprintf("%d km from you", int(math.Round(d)))
				}
			}

			summary := p.Summary
			if summary == "" {
				summary = p.Name
			}
			if distText != "" {
				summary += " (~" + distText + ")"
			}

			out = append(out, result{
				Ref: ref, Name: p.Name, Kind: googleplaces.Kind(p.PrimaryType, p.Types), Address: p.Address,
				Rating: p.Rating, RatingCount: p.RatingCount, Summary: summary, Lat: p.Lat, Lng: p.Lng,
				DistanceKm: distKm, DistanceText: distText,
			})
		}
		if len(out) > 0 {
			b, _ := json.Marshal(map[string]any{"places": out})
			findPlacesCache.put(key, string(b))
			return string(b)
		}
	}

	if googleErr != nil {
		log.Printf("guide: find_places %q, Google search failed (using catalog matches only): %v", query, googleErr)
	}

	// If Google returned nothing or failed, return whatever catalog matches we found
	b, _ := json.Marshal(map[string]any{"places": catalogResults})
	findPlacesCache.put(key, string(b))
	return string(b)
}

// searchCatalogPlaces searches Spotto's curated catalog and calculates approximate
// distance from the user's location using Haversine math.
func (s *Server) searchCatalogPlaces(ctx context.Context, query string, limit int, userLoc guideLocation, turn ...*guideTurn) []guidePlanSearchResult {
	places, err := s.getCachedCatalogPlaces(ctx)
	if err != nil {
		log.Printf("guide: catalog search %q: %v", query, err)
		return nil
	}
	if len(places) == 0 {
		return nil
	}

	qLower := strings.ToLower(query)
	targetRegion := geo.FindRegion(query)
	if targetRegion == nil && userLoc.Known && (userLoc.Lat != 0 || userLoc.Lng != 0) {
		reg := geo.NearestRegion(userLoc.Lat, userLoc.Lng)
		targetRegion = &reg
	}

	var bookmarkedMap, favoriteMap, avoidMap map[string]bool
	var userInterests []string
	if len(turn) > 0 && turn[0] != nil {
		t := turn[0]
		if len(t.bookmarkedIDs) > 0 {
			bookmarkedMap = make(map[string]bool, len(t.bookmarkedIDs))
			for _, id := range t.bookmarkedIDs {
				bookmarkedMap[id] = true
			}
		}
		if len(t.favoriteIDs) > 0 {
			favoriteMap = make(map[string]bool, len(t.favoriteIDs))
			for _, id := range t.favoriteIDs {
				favoriteMap[id] = true
			}
		}
		if len(t.avoidIDs) > 0 {
			avoidMap = make(map[string]bool, len(t.avoidIDs))
			for _, id := range t.avoidIDs {
				avoidMap[id] = true
			}
		}
		userInterests = t.interests
	}

	stopWords := map[string]bool{
		"in": true, "near": true, "sri": true, "lanka": true, "top": true, "sights": true,
		"places": true, "place": true, "best": true, "visit": true, "a": true, "the": true,
		"for": true, "good": true, "spot": true, "spots": true, "and": true, "or": true, "to": true,
	}
	words := strings.Fields(qLower)
	var tokens []string
	for _, w := range words {
		w = strings.Trim(w, ",.?!:;\"'")
		if len(w) > 2 && !stopWords[w] {
			tokens = append(tokens, w)
		}
	}

	type scoredPlace struct {
		place domain.Place
		score float64
	}
	var scored []scoredPlace

	for _, p := range places {
		if avoidMap != nil && avoidMap[p.ID] {
			continue
		}
		f := parseGuideFacts(p)
		nameLower := strings.ToLower(p.Name)
		regionLower := strings.ToLower(f.Region)
		typeLower := strings.ToLower(f.category())

		var sc float64
		if targetRegion != nil {
			targetName := strings.ToLower(targetRegion.Name)
			targetID := strings.ToLower(targetRegion.ID)
			if strings.Contains(regionLower, targetName) || strings.Contains(regionLower, targetID) {
				sc += 60.0
			}
			if f.Lat != 0 && f.Lng != 0 {
				dist := geo.HaversineKm(targetRegion.Lat, targetRegion.Lng, f.Lat, f.Lng)
				if dist <= 5.0 {
					sc += 50.0 - dist*2.0
				} else if dist <= 15.0 {
					sc += 35.0 - (dist-5.0)
				} else if dist <= 30.0 {
					sc += 15.0
				} else {
					sc -= 40.0
				}
			}
		}

		if strings.Contains(qLower, nameLower) {
			sc += 50.0
		}
		for _, tok := range tokens {
			if strings.Contains(nameLower, tok) {
				sc += 20.0
			}
			if strings.Contains(typeLower, tok) {
				sc += 15.0
			}
			if strings.Contains(regionLower, tok) {
				sc += 25.0
			}
		}

		if f.Rating > 0 {
			sc += f.Rating * 2.0
		}

		// Personalization boosts
		if bookmarkedMap != nil && bookmarkedMap[p.ID] {
			sc += 45.0
		}
		if favoriteMap != nil && favoriteMap[p.ID] {
			sc += 35.0
		}
		for _, interest := range userInterests {
			interest = strings.TrimSpace(strings.ToLower(interest))
			if len(interest) > 2 {
				if strings.Contains(nameLower, interest) || strings.Contains(typeLower, interest) || strings.Contains(regionLower, interest) {
					sc += 15.0
					break
				}
			}
		}

		if sc > 0 {
			scored = append(scored, scoredPlace{place: p, score: sc})
		}
	}

	if len(scored) == 0 && targetRegion != nil {
		targetName := strings.ToLower(targetRegion.Name)
		for _, p := range places {
			if avoidMap != nil && avoidMap[p.ID] {
				continue
			}
			f := parseGuideFacts(p)
			regionLower := strings.ToLower(f.Region)
			dist := 999.0
			if f.Lat != 0 && f.Lng != 0 {
				dist = geo.HaversineKm(targetRegion.Lat, targetRegion.Lng, f.Lat, f.Lng)
			}
			if strings.Contains(regionLower, targetName) || dist <= 20.0 {
				sc := f.Rating*10.0 + math.Max(0, 30.0-dist)
				if bookmarkedMap != nil && bookmarkedMap[p.ID] {
					sc += 45.0
				}
				if favoriteMap != nil && favoriteMap[p.ID] {
					sc += 35.0
				}
				scored = append(scored, scoredPlace{place: p, score: sc})
			}
		}
	}

	sort.SliceStable(scored, func(i, j int) bool {
		return scored[i].score > scored[j].score
	})

	if limit <= 0 {
		limit = 6
	}
	if len(scored) > limit {
		scored = scored[:limit]
	}

	out := make([]guidePlanSearchResult, 0, len(scored))
	for _, sp := range scored {
		p := sp.place
		f := parseGuideFacts(p)
		var rating *float64
		if f.Rating > 0 {
			r := f.Rating
			rating = &r
		}

		var distKm *float64
		var distText string
		if userLoc.Known && (userLoc.Lat != 0 || userLoc.Lng != 0) && (f.Lat != 0 || f.Lng != 0) {
			d := geo.HaversineKm(userLoc.Lat, userLoc.Lng, f.Lat, f.Lng)
			d = math.Round(d*10) / 10
			distKm = &d
			if d < 1.0 {
				distText = fmt.Sprintf("%d m away", int(d*1000))
			} else if d < 10.0 {
				distText = fmt.Sprintf("%.1f km from you", d)
			} else {
				distText = fmt.Sprintf("%d km from you", int(math.Round(d)))
			}
		}

		addr := f.Region
		if addr != "" {
			addr += ", Sri Lanka"
		} else {
			addr = "Sri Lanka"
		}
		if distText != "" {
			addr += " (~" + distText + ")"
		}

		summary := p.Name
		if f.category() != "" {
			summary += " · " + f.category()
		}
		if f.Region != "" {
			summary += " in " + f.Region
		}
		if bookmarkedMap != nil && bookmarkedMap[p.ID] {
			summary += " [Saved in your bookmarks]"
		} else if favoriteMap != nil && favoriteMap[p.ID] {
			summary += " [Rated highly by you]"
		}
		if distText != "" {
			summary += " (" + distText + ")"
		}

		out = append(out, guidePlanSearchResult{
			Ref:          "p:" + p.ID,
			Name:         p.Name,
			Kind:         f.category(),
			Address:      addr,
			Rating:       rating,
			RatingCount:  25,
			Summary:      summary,
			Lat:          f.Lat,
			Lng:          f.Lng,
			DistanceKm:   distKm,
			DistanceText: distText,
		})
	}

	return out
}

var findPlacesCache = newTTLCache(300, 24*time.Hour)

type ttlEntry struct {
	value   string
	expires time.Time
}

// ttlCache is a small in-memory cache that drops the oldest entry when full.
type ttlCache struct {
	mu    sync.Mutex
	max   int
	ttl   time.Duration
	order []string
	items map[string]ttlEntry
	now   func() time.Time // tests replace it
}

func newTTLCache(max int, ttl time.Duration) *ttlCache {
	return &ttlCache{max: max, ttl: ttl, items: map[string]ttlEntry{}, now: time.Now}
}

func (c *ttlCache) get(key string) (string, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	e, ok := c.items[key]
	if !ok || c.now().After(e.expires) {
		return "", false
	}
	return e.value, true
}

func (c *ttlCache) put(key, value string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if _, ok := c.items[key]; !ok {
		if len(c.order) >= c.max {
			delete(c.items, c.order[0])
			c.order = c.order[1:]
		}
		c.order = append(c.order, key)
	}
	c.items[key] = ttlEntry{value: value, expires: c.now().Add(c.ttl)}
}

// plannerCardTools are the planner tools that show a card — the only tools
// offered in the last round, when no more searching is allowed.
func plannerCardTools() []gemini.Tool {
	var out []gemini.Tool
	for _, t := range plannerTools() {
		switch t.Function.Name {
		case "ask_trip_questions", "propose_trip_plan", "add_to_calendar":
			out = append(out, t)
		}
	}
	return out
}

// resignPayload refreshes the Spotto photo links in a stored card: they
// carry short-lived view tokens, so a plan reopened later would otherwise
// show broken photos. Google photos (/geo-places/…) need no token.
func (s *Server) resignPayload(raw json.RawMessage) json.RawMessage {
	return mapPayloadPhotos(raw, s.signMediaPath)
}

func mapPayloadPhotos(raw json.RawMessage, sign func(string) string) json.RawMessage {
	var p guidePayload
	if len(raw) == 0 || json.Unmarshal(raw, &p) != nil {
		return raw
	}
	fix := func(pl *guidePlanPlace) {
		if pl.PhotoURL != "" {
			pl.PhotoURL = sign(pl.PhotoURL)
		}
	}
	if p.Plan != nil {
		for d := range p.Plan.Days {
			for i := range p.Plan.Days[d].Stops {
				fix(&p.Plan.Days[d].Stops[i].Place)
			}
		}
	}
	if p.Calendar != nil {
		for i := range p.Calendar.Stops {
			fix(&p.Calendar.Stops[i].Place)
		}
	}
	out, err := json.Marshal(p)
	if err != nil {
		return raw
	}
	return out
}

var errUnknownRef = errors.New("guide: unknown place ref")

// resolvePlanRef turns a "g:"/"p:" ref (a bare catalog id is accepted too,
// since search_places returns plain ids) into a stop's place data.
func (s *Server) resolvePlanRef(ctx context.Context, ref string) (guidePlanPlace, error) {
	ref = strings.TrimSpace(ref)
	switch {
	case strings.HasPrefix(ref, "g:"):
		gp, err := s.Store.GeoPlaceByID(ctx, strings.TrimPrefix(ref, "g:"))
		if err != nil {
			if !errors.Is(err, postgres.ErrNotFound) {
				log.Printf("guide: resolve plan ref %s: %v", ref, err)
			}
			return guidePlanPlace{}, errUnknownRef
		}
		return planPlaceFromGeo(gp), nil
	case ref == "":
		return guidePlanPlace{}, errUnknownRef
	default:
		cleanID := strings.TrimPrefix(ref, "p:")
		p, err := s.Store.PlaceByID(ctx, cleanID)
		if err != nil {
			p, err = s.Store.PlaceByName(ctx, cleanID)
		}
		if err != nil {
			if !errors.Is(err, postgres.ErrNotFound) {
				log.Printf("guide: resolve plan ref %s: %v", ref, err)
			}
			return guidePlanPlace{}, errUnknownRef
		}
		card := guidePlaceCardFor(p, s.placeJSON(ctx, p), guideLocation{})
		var rating *float64
		if card.Rating > 0 {
			rating = &card.Rating
		}
		return guidePlanPlace{
			Ref: "p:" + p.ID, PlaceID: p.ID, Name: p.Name, Kind: card.Category, Address: card.Region,
			Rating: rating, Lat: card.Lat, Lng: card.Lng, PhotoURL: card.CoverThumb,
			MapsURL: mapsSearchURL(p.Name, card.Lat, card.Lng),
		}, nil
	}
}

func planPlaceFromGeo(gp domain.GeoPlace) guidePlanPlace {
	p := guidePlanPlace{
		Ref: "g:" + gp.ID, GeoPlaceID: gp.ID, Name: gp.Name, Kind: gp.Kind, Address: gp.Address,
		Rating: gp.Rating, RatingCount: gp.RatingCount, Lat: gp.Lat, Lng: gp.Lng, MapsURL: gp.MapsURL,
	}
	// No Google photo in plan lists: Google's terms allow them only live,
	// when a place is opened (google_photos.go).
	if p.MapsURL == "" {
		p.MapsURL = mapsSearchURL(gp.Name, gp.Lat, gp.Lng)
	}
	return p
}

func mapsSearchURL(name string, lat, lng float64) string {
	q := name
	if lat != 0 || lng != 0 {
		q = fmt.Sprintf("%s @%.6f,%.6f", name, lat, lng)
	}
	return "https://www.google.com/maps/search/?api=1&query=" + url.QueryEscape(q)
}

func planCalendarStops(plan guidePlan) []guideCalendarStop {
	var out []guideCalendarStop
	for i, d := range plan.Days {
		for _, st := range d.Stops {
			out = append(out, guideCalendarStop{DayIndex: i, Time: st.Time, Place: st.Place})
		}
	}
	return out
}

// findInPlan reports which day (and at what time) a place is in a plan.
func findInPlan(plan guidePlan, ref string) (int, string, bool) {
	for i, d := range plan.Days {
		for _, st := range d.Stops {
			if st.Place.Ref == ref {
				return i, st.Time, true
			}
		}
	}
	return 0, "", false
}

// guidePayloadSummary describes a card in one line of text, so the model
// knows what the traveller was shown (including plan ids and refs) when the
// conversation is replayed.
func guidePayloadSummary(raw json.RawMessage) string {
	var p guidePayload
	if len(raw) == 0 || json.Unmarshal(raw, &p) != nil {
		return ""
	}
	switch {
	case p.Questions != nil:
		var qs []string
		for _, q := range p.Questions.Questions {
			qs = append(qs, q.Text)
		}
		return "[Shown a question card: " + strings.Join(qs, " | ") + "]"
	case p.Plan != nil:
		var b strings.Builder
		fmt.Fprintf(&b, "[Shown trip plan planId=%s %q", p.Plan.ID, p.Plan.Title)
		if p.Plan.StartDate != "" {
			fmt.Fprintf(&b, " from %s", p.Plan.StartDate)
		}
		for i, d := range p.Plan.Days {
			fmt.Fprintf(&b, "; Day %d:", i+1)
			for _, st := range d.Stops {
				fmt.Fprintf(&b, " %s %s (%s),", st.Time, st.Place.Name, st.Place.Ref)
			}
		}
		b.WriteString("]")
		return b.String()
	case p.Calendar != nil:
		return fmt.Sprintf("[Offered to add %d place(s) to the Trip calendar (mode %s)]", len(p.Calendar.Stops), p.Calendar.Mode)
	}
	return ""
}

func cleanQuestions(in []guideQuestion) []guideQuestion {
	var out []guideQuestion
	for i, q := range in {
		q.Text = strings.TrimSpace(q.Text)
		if q.Text == "" {
			continue
		}
		switch q.Kind {
		case "single", "multi", "text", "dates":
		default:
			q.Kind = "single"
			if len(q.Options) == 0 {
				q.Kind = "text"
			}
		}
		if q.Kind == "single" || q.Kind == "multi" {
			if len(q.Options) == 0 {
				q.Kind = "text"
			}
		}
		q.Options = limitStrings(q.Options, 6)
		if strings.TrimSpace(q.ID) == "" {
			q.ID = fmt.Sprintf("q%d", i+1)
		}
		out = append(out, q)
		if len(out) == 6 {
			break
		}
	}
	return out
}

func cardMessage(msg, fallback string) string {
	if msg = strings.TrimSpace(msg); msg != "" {
		return msg
	}
	return fallback
}

func limitStrings(in []string, n int) []string {
	var out []string
	for _, s := range in {
		if s = strings.TrimSpace(s); s != "" {
			out = append(out, s)
			if len(out) == n {
				break
			}
		}
	}
	return out
}

var (
	dateRe  = regexp.MustCompile(`^\d{4}-\d{2}-\d{2}$`)
	clockRe = regexp.MustCompile(`^([01]?\d|2[0-3]):([0-5]\d)$`)
)

func validDate(s string) string {
	s = strings.TrimSpace(s)
	if !dateRe.MatchString(s) {
		return ""
	}
	return s
}

// validClock normalises "7:30" to "07:30"; anything else becomes "".
func validClock(s string) string {
	m := clockRe.FindStringSubmatch(strings.TrimSpace(s))
	if m == nil {
		return ""
	}
	if len(m[1]) == 1 {
		m[1] = "0" + m[1]
	}
	return m[1] + ":" + m[2]
}

// addDays returns the YYYY-MM-DD date n days after start.
func addDays(start string, n int) string {
	t, err := time.Parse("2006-01-02", start)
	if err != nil {
		return ""
	}
	return t.AddDate(0, 0, n).Format("2006-01-02")
}
