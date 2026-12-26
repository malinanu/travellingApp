package httpapi

// Discovery merchandising (internal/discovery): the app's "What's the plan
// today?" options, search-screen quick searches and Local Guide prompt
// chips, which admins edit, schedule and area-target in Growth & content ->
// Discovery.
//
// GET /api/v1/discovery (also /discovery) is public and the same for every
// caller, so it caches well (ETag): each item carries its dates and target
// areas (with their centres), and the app shows it only on those days and
// inside those areas. The list leaves out hidden and ended items and those
// starting more than DISCOVERY_LOOKAHEAD_DAYS (default 3) ahead.
//
// Each API instance re-reads the table at most once per DISCOVERY_REFRESH
// (default 60s), from a request it is already serving; an admin edit
// refreshes the instance that made it at once.

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/go-chi/chi/v5"

	"github.com/spotto/server/internal/discovery"
	"github.com/spotto/server/internal/store/postgres"
	"github.com/spotto/server/internal/taxonomy"
)

const (
	defaultDiscoveryRefresh   = 60 * time.Second
	defaultDiscoveryLookahead = 3
	discoveryReadTimeout      = 2 * time.Second
	discoveryRetry            = 15 * time.Second
	discoveryCacheControl     = "public, max-age=300"
)

func discoveryEnvDuration(name string, def time.Duration) time.Duration {
	if v := strings.TrimSpace(os.Getenv(name)); v != "" {
		if d, err := time.ParseDuration(v); err == nil && d > 0 {
			return d
		}
		log.Printf("discovery: ignoring invalid %s=%q", name, v)
	}
	return def
}

var discoveryRefresh = sync.OnceValue(func() time.Duration { return discoveryEnvDuration("DISCOVERY_REFRESH", defaultDiscoveryRefresh) })

// discoveryLookahead is DISCOVERY_LOOKAHEAD_DAYS (0-60).
var discoveryLookahead = sync.OnceValue(func() int {
	if v := strings.TrimSpace(os.Getenv("DISCOVERY_LOOKAHEAD_DAYS")); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n >= 0 && n <= 60 {
			return n
		}
		log.Printf("discovery: ignoring invalid DISCOVERY_LOOKAHEAD_DAYS=%q", v)
	}
	return defaultDiscoveryLookahead
})

// discoveryLocation is DISCOVERY_TIMEZONE (default Asia/Colombo): the zone
// whose calendar days an item's dates are.
var discoveryLocation = sync.OnceValue(func() *time.Location {
	name := strings.TrimSpace(os.Getenv("DISCOVERY_TIMEZONE"))
	if name == "" {
		name = "Asia/Colombo"
	}
	if loc, err := time.LoadLocation(name); err == nil {
		return loc
	}
	log.Printf("discovery: unknown DISCOVERY_TIMEZONE=%q, using Sri Lanka time", name)
	return time.FixedZone("Asia/Colombo", 5*3600+1800)
})

// discoveryNow is the clock (tests move it).
var discoveryNow = time.Now

var discoveryState struct {
	mu     sync.Mutex
	rows   []discovery.Item
	next   time.Time // when to read the table again
	served struct {
		key  string // day + generation
		body []byte
		etag string
	}
	gen  int
	busy atomic.Bool
}

// setDiscoveryRows swaps in the table's rows and restarts the interval.
func setDiscoveryRows(rows []discovery.Item) {
	discoveryState.mu.Lock()
	defer discoveryState.mu.Unlock()
	discoveryState.rows = rows
	discoveryState.gen++
	discoveryState.next = time.Now().Add(discoveryRefresh())
}

// refreshDiscovery re-reads the table when due. One request does the read;
// others keep serving the last good rows (the built-in lists at worst).
func (s *Server) refreshDiscovery(ctx context.Context) {
	if s == nil || s.Store == nil || s.Store.Pool == nil {
		return
	}
	discoveryState.mu.Lock()
	due := !time.Now().Before(discoveryState.next)
	discoveryState.mu.Unlock()
	if !due || !discoveryState.busy.CompareAndSwap(false, true) {
		return
	}
	defer discoveryState.busy.Store(false)
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), discoveryReadTimeout)
	defer cancel()
	rows, err := s.Store.ListDiscoveryItems(ctx)
	if err != nil {
		log.Printf("discovery: read failed, keeping the current lists: %v", err)
		discoveryState.mu.Lock()
		discoveryState.next = time.Now().Add(min(discoveryRefresh(), discoveryRetry))
		discoveryState.mu.Unlock()
		return
	}
	setDiscoveryRows(rows)
}

func (s *Server) registerDiscoveryRoutes(r chi.Router) {
	r.With(publicCORS).Get("/api/v1/discovery", s.handleDiscovery)
	r.With(publicCORS).Get("/discovery", s.handleDiscovery)
}

// publicDiscoveryArea is a target area with its centre, so the app can tell
// whether the traveller is inside it without another request.
type publicDiscoveryArea struct {
	ID       string  `json:"id"`
	Name     string  `json:"name"`
	Lat      float64 `json:"lat"`
	Lng      float64 `json:"lng"`
	RadiusKm float64 `json:"radiusKm"`
}

type publicDiscoveryItem struct {
	Key          string                           `json:"key"`
	Label        string                           `json:"label"`
	Subtitle     string                           `json:"subtitle,omitempty"`
	Icon         string                           `json:"icon,omitempty"`
	Query        string                           `json:"query,omitempty"`
	Moment       string                           `json:"moment,omitempty"`
	Tags         []string                         `json:"tags,omitempty"`
	StartsOn     string                           `json:"startsOn,omitempty"`
	EndsOn       string                           `json:"endsOn,omitempty"`
	Areas        []publicDiscoveryArea            `json:"areas,omitempty"`
	Translations map[string]discovery.Translation `json:"translations,omitempty"`
	// BuiltIn and not Edited: the app may use its own (translated) wording.
	BuiltIn bool `json:"builtIn"`
	Edited  bool `json:"edited"`
}

type publicDiscovery struct {
	// Today is the current day in the discovery time zone, and
	// TZOffsetMinutes that zone's offset now, so devices in other zones
	// check the dates on the same calendar.
	Today           string                           `json:"today"`
	TZOffsetMinutes int                              `json:"tzOffsetMinutes"`
	Slots           map[string][]publicDiscoveryItem `json:"slots"`
}

// buildPublicDiscovery is the public list for now.
func buildPublicDiscovery(rows []discovery.Item, now time.Time) publicDiscovery {
	loc := discoveryLocation()
	local := now.In(loc)
	_, offset := local.Zone()
	out := publicDiscovery{Today: discovery.Day(now, loc), TZOffsetMinutes: offset / 60, Slots: map[string][]publicDiscoveryItem{}}
	for slot, list := range discovery.Merge(rows) {
		items := []publicDiscoveryItem{}
		for _, m := range list {
			if !m.Served(local, discoveryLookahead()) {
				continue
			}
			it := publicDiscoveryItem{
				Key: m.Key, Label: m.Label, Subtitle: m.Subtitle, Icon: m.Icon, Query: m.Query, Moment: m.Moment,
				Tags: m.Tags, StartsOn: m.StartsOn, EndsOn: m.EndsOn, Translations: m.Translations,
				BuiltIn: m.BuiltIn, Edited: m.Edited,
			}
			if len(m.Areas) > 0 {
				for _, id := range m.Areas {
					if a, ok := taxonomy.Area(id); ok {
						it.Areas = append(it.Areas, publicDiscoveryArea{ID: a.ID, Name: a.Name, Lat: a.Lat, Lng: a.Lng, RadiusKm: a.RadiusKm})
					}
				}
				if len(it.Areas) == 0 {
					// Every target area is gone from the taxonomy: show it
					// nowhere rather than everywhere.
					continue
				}
			}
			items = append(items, it)
		}
		out.Slots[slot] = items
	}
	return out
}

// discoveryBody is the public body and its ETag, rebuilt when the rows or
// the day change.
func discoveryBody() ([]byte, string, error) {
	now := discoveryNow()
	discoveryState.mu.Lock()
	defer discoveryState.mu.Unlock()
	key := discovery.Day(now, discoveryLocation()) + "/" + strconv.Itoa(discoveryState.gen)
	if discoveryState.served.key == key && discoveryState.served.body != nil {
		return discoveryState.served.body, discoveryState.served.etag, nil
	}
	body, err := json.Marshal(buildPublicDiscovery(discoveryState.rows, now))
	if err != nil {
		return nil, "", err
	}
	sum := sha256.Sum256(body)
	discoveryState.served.key, discoveryState.served.body = key, body
	discoveryState.served.etag = fmt.Sprintf(`"%x"`, sum[:16])
	return body, discoveryState.served.etag, nil
}

func (s *Server) handleDiscovery(w http.ResponseWriter, r *http.Request) {
	s.refreshDiscovery(r.Context())
	body, etag, err := discoveryBody()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "An unexpected error occurred. Please try again later.")
		return
	}
	w.Header().Set("ETag", etag)
	w.Header().Set("Cache-Control", discoveryCacheControl)
	if etagMatches(r.Header.Get("If-None-Match"), etag) {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Content-Length", strconv.Itoa(len(body)))
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(body)
}

// ---- Admin ----

func (s *Server) registerAdminDiscoveryRoutes(r chi.Router) {
	view := s.RequireAdminPermission("content.view", "content.publish")
	manage := s.RequireAdminPermission("content.publish")
	r.With(view).Get("/admin/discovery", s.handleAdminDiscovery)
	r.With(manage).Post("/admin/discovery/{slot}", s.handleAdminCreateDiscoveryItem)
	r.With(manage).Put("/admin/discovery/{slot}/order", s.handleAdminReorderDiscovery)
	r.With(manage).Put("/admin/discovery/{slot}/{key}", s.handleAdminUpdateDiscoveryItem)
	r.With(manage).Post("/admin/discovery/{slot}/{key}/hide", s.handleAdminHideDiscoveryItem)
	r.With(manage).Post("/admin/discovery/{slot}/{key}/show", s.handleAdminShowDiscoveryItem)
	r.With(manage).Delete("/admin/discovery/{slot}/{key}", s.handleAdminDeleteDiscoveryItem)
}

type adminDiscoveryItem struct {
	discovery.Merged
	// Status on today: "live", "scheduled" (starts later), "ended".
	Status string `json:"status"`
}

type labelled struct {
	ID    string `json:"id"`
	Label string `json:"label"`
}

type adminDiscoveryResponse struct {
	Today       string                          `json:"today"`
	Slots       map[string][]adminDiscoveryItem `json:"slots"`
	PlanMoments []labelled                      `json:"planMoments"`
	Areas       []labelled                      `json:"areas"`
	Icons       []string                        `json:"icons"`
	Languages   []string                        `json:"languages"`
	Limits      map[string]int                  `json:"limits"`
}

func discoveryAdminResponse(rows []discovery.Item) adminDiscoveryResponse {
	today := discovery.Day(discoveryNow(), discoveryLocation())
	out := adminDiscoveryResponse{
		Today: today, Slots: map[string][]adminDiscoveryItem{},
		Icons: discovery.Icons, Languages: discovery.Languages,
		Limits: map[string]int{
			"label": discovery.MaxLabelLen, "prompt": discovery.MaxPromptLen, "subtitle": discovery.MaxSubtitleLen,
			"query": discovery.MaxQueryLen, "tags": discovery.MaxTags, "areas": discovery.MaxAreas, "key": discovery.MaxKeyLen,
		},
	}
	for slot, list := range discovery.Merge(rows) {
		items := make([]adminDiscoveryItem, 0, len(list))
		for _, m := range list {
			status := "live"
			switch m.Window(today) {
			case -1:
				status = "scheduled"
			case 1:
				status = "ended"
			}
			items = append(items, adminDiscoveryItem{Merged: m, Status: status})
		}
		out.Slots[slot] = items
	}
	for _, m := range discovery.PlanMoments() {
		out.PlanMoments = append(out.PlanMoments, labelled{ID: m.Key, Label: m.Label})
	}
	for _, a := range taxonomy.Get().Areas {
		out.Areas = append(out.Areas, labelled{ID: a.ID, Label: a.Name})
	}
	return out
}

func (s *Server) handleAdminDiscovery(w http.ResponseWriter, r *http.Request) {
	rows, err := s.Store.ListDiscoveryItems(r.Context())
	if err != nil {
		storeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, discoveryAdminResponse(rows))
}

type discoveryEditError struct {
	status int
	msg    string
}

func (e *discoveryEditError) Error() string { return e.msg }

func discoveryFail(status int, format string, a ...any) error {
	return &discoveryEditError{status, fmt.Sprintf(format, a...)}
}

func asSentence(msg string) string {
	r, n := utf8.DecodeRuneInString(msg)
	msg = string(unicode.ToUpper(r)) + msg[n:]
	if !strings.HasSuffix(msg, ".") {
		msg += "."
	}
	return msg
}

// editDiscovery runs change on the merged list of the slot in the URL and
// saves what it returns. On success this instance serves the result at
// once and the audit log gets action.
func (s *Server) editDiscovery(w http.ResponseWriter, r *http.Request, action string,
	change func(slot string, list []discovery.Merged) (postgres.DiscoveryEdit, any, error)) {
	slot := chi.URLParam(r, "slot")
	if !discovery.ValidSlot(slot) {
		writeErr(w, http.StatusNotFound, "The requested item could not be found.")
		return
	}
	var audit any
	var target string
	after, err := s.Store.EditDiscoveryItems(r.Context(), func(current []discovery.Item) (postgres.DiscoveryEdit, error) {
		edit, meta, err := change(slot, discovery.Merge(current)[slot])
		if err != nil {
			return edit, err
		}
		for i, it := range edit.Upserts {
			it.Slot = slot
			it = discovery.Normalize(it)
			if err := discovery.Validate(it, knownTaxonomyArea); err != nil {
				return edit, discoveryFail(http.StatusBadRequest, "%s", asSentence(err.Error()))
			}
			edit.Upserts[i] = it
		}
		if n := len(edit.Upserts) + len(edit.Deletes); n == 1 {
			if len(edit.Upserts) == 1 {
				target = slot + ":" + edit.Upserts[0].Key
			} else {
				target = slot + ":" + edit.Deletes[0].Key
			}
		} else {
			target = slot
		}
		audit = meta
		return edit, nil
	})
	if err != nil {
		var fail *discoveryEditError
		if errors.As(err, &fail) {
			writeErr(w, fail.status, fail.msg)
			return
		}
		storeErr(w, err)
		return
	}
	setDiscoveryRows(after)
	s.logAdminAction(r.Context(), action, "discovery_item", target, audit)
	writeJSON(w, http.StatusOK, discoveryAdminResponse(after))
}

type discoveryItemInput struct {
	Key          string                           `json:"key"`
	Label        string                           `json:"label"`
	Subtitle     string                           `json:"subtitle"`
	Icon         string                           `json:"icon"`
	Query        string                           `json:"query"`
	Moment       string                           `json:"moment"`
	Tags         []string                         `json:"tags"`
	StartsOn     string                           `json:"startsOn"`
	EndsOn       string                           `json:"endsOn"`
	Areas        []string                         `json:"areas"`
	Translations map[string]discovery.Translation `json:"translations"`
}

// fill copies the editable fields onto it (key, order and hidden stay).
func (in discoveryItemInput) fill(it discovery.Item) discovery.Item {
	it.Label, it.Subtitle, it.Icon, it.Query, it.Moment = in.Label, in.Subtitle, in.Icon, in.Query, in.Moment
	it.Tags, it.StartsOn, it.EndsOn, it.Areas, it.Translations = in.Tags, in.StartsOn, in.EndsOn, in.Areas, in.Translations
	return it
}

func findDiscoveryItem(list []discovery.Merged, key string) (discovery.Merged, bool) {
	i := slices.IndexFunc(list, func(m discovery.Merged) bool { return m.Key == key })
	if i < 0 {
		return discovery.Merged{}, false
	}
	return list[i], true
}

func (s *Server) handleAdminCreateDiscoveryItem(w http.ResponseWriter, r *http.Request) {
	var in discoveryItemInput
	if !readJSON(w, r, &in) {
		return
	}
	s.editDiscovery(w, r, "discovery.create", func(slot string, list []discovery.Merged) (postgres.DiscoveryEdit, any, error) {
		key := strings.TrimSpace(in.Key)
		if key == "" {
			key = discovery.KeyFromLabel(in.Label)
		}
		if key == "" {
			return postgres.DiscoveryEdit{}, nil, discoveryFail(http.StatusBadRequest, "Enter a key: lowercase letters, numbers and underscores.")
		}
		if existing, ok := findDiscoveryItem(list, key); ok {
			hint := ""
			if existing.Hidden {
				hint = " (it is hidden: show it instead)"
			}
			return postgres.DiscoveryEdit{}, nil, discoveryFail(http.StatusConflict, "%q is already in this list%s. Pick another key.", key, hint)
		}
		// New items go first: they are usually the ones to feature.
		first := 0
		if len(list) > 0 {
			first = list[0].SortOrder // the list is sorted
		}
		it := in.fill(discovery.Item{Key: key, SortOrder: first - 10})
		return postgres.DiscoveryEdit{Upserts: []discovery.Item{it}}, it, nil
	})
}

func (s *Server) handleAdminUpdateDiscoveryItem(w http.ResponseWriter, r *http.Request) {
	var in discoveryItemInput
	if !readJSON(w, r, &in) {
		return
	}
	key := chi.URLParam(r, "key")
	s.editDiscovery(w, r, "discovery.update", func(slot string, list []discovery.Merged) (postgres.DiscoveryEdit, any, error) {
		before, ok := findDiscoveryItem(list, key)
		if !ok {
			return postgres.DiscoveryEdit{}, nil, discoveryFail(http.StatusNotFound, "The requested item could not be found.")
		}
		after := in.fill(before.Item)
		if before.BuiltIn && slot == discovery.SlotTodaysPlan {
			after.Moment = before.Moment // a built-in plan keeps its own matching
		}
		return postgres.DiscoveryEdit{Upserts: []discovery.Item{after}}, map[string]any{"before": before.Item, "after": after}, nil
	})
}

func (s *Server) setDiscoveryItemHidden(w http.ResponseWriter, r *http.Request, hidden bool) {
	key := chi.URLParam(r, "key")
	action := "discovery.show"
	if hidden {
		action = "discovery.hide"
	}
	s.editDiscovery(w, r, action, func(slot string, list []discovery.Merged) (postgres.DiscoveryEdit, any, error) {
		it, ok := findDiscoveryItem(list, key)
		if !ok {
			return postgres.DiscoveryEdit{}, nil, discoveryFail(http.StatusNotFound, "The requested item could not be found.")
		}
		it.Hidden = hidden
		return postgres.DiscoveryEdit{Upserts: []discovery.Item{it.Item}}, nil, nil
	})
}

func (s *Server) handleAdminHideDiscoveryItem(w http.ResponseWriter, r *http.Request) {
	s.setDiscoveryItemHidden(w, r, true)
}

func (s *Server) handleAdminShowDiscoveryItem(w http.ResponseWriter, r *http.Request) {
	s.setDiscoveryItemHidden(w, r, false)
}

// handleAdminDeleteDiscoveryItem removes an added item. A built-in one is
// hidden instead, so the app's bundled list and the admin's agree.
func (s *Server) handleAdminDeleteDiscoveryItem(w http.ResponseWriter, r *http.Request) {
	key := chi.URLParam(r, "key")
	s.editDiscovery(w, r, "discovery.delete", func(slot string, list []discovery.Merged) (postgres.DiscoveryEdit, any, error) {
		it, ok := findDiscoveryItem(list, key)
		if !ok {
			return postgres.DiscoveryEdit{}, nil, discoveryFail(http.StatusNotFound, "The requested item could not be found.")
		}
		if it.BuiltIn {
			return postgres.DiscoveryEdit{}, nil, discoveryFail(http.StatusBadRequest, "Built-in items can't be deleted. Hide it instead.")
		}
		return postgres.DiscoveryEdit{Deletes: []discovery.Item{{Slot: slot, Key: key}}}, it.Item, nil
	})
}

func (s *Server) handleAdminReorderDiscovery(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Keys []string `json:"keys"`
	}
	if !readJSON(w, r, &in) {
		return
	}
	s.editDiscovery(w, r, "discovery.reorder", func(slot string, list []discovery.Merged) (postgres.DiscoveryEdit, any, error) {
		stale := discoveryFail(http.StatusConflict, "The list changed since you opened it. Reload and try again.")
		if len(in.Keys) != len(list) {
			return postgres.DiscoveryEdit{}, nil, stale
		}
		seen := map[string]bool{}
		var edit postgres.DiscoveryEdit
		for i, key := range in.Keys {
			it, ok := findDiscoveryItem(list, key)
			if !ok || seen[key] {
				return postgres.DiscoveryEdit{}, nil, stale
			}
			seen[key] = true
			// An untouched built-in already in its default place needs no
			// row, so it keeps following the built-in list.
			if sort := (i + 1) * 10; it.Edited || it.SortOrder != sort {
				it.SortOrder = sort
				edit.Upserts = append(edit.Upserts, it.Item)
			}
		}
		return edit, map[string]any{"keys": in.Keys}, nil
	})
}
