package httpapi

// Admin editor for two taxonomy lists: the vibe tags vendors pick per mode
// (step V5) and the U7 interest chips travellers pick at sign-up. The
// built-in items come from taxonomy.json; an admin can relabel, reorder,
// hide and add items (internal/taxonomy/overlay.go, table
// taxonomy_list_items). GET /api/v1/taxonomy then serves the edited lists,
// which the app caches with a bundled fallback.
//
// Every API instance re-reads the edits at most once per
// TAXONOMY_LIST_REFRESH (default 60s) from a request it is already
// serving, so edits reach all instances without a background goroutine.

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/go-chi/chi/v5"

	"github.com/spotto/server/internal/taxonomy"
)

const (
	defaultTaxonomyListRefresh = 60 * time.Second
	// After a failed read, try again this soon (or sooner if the refresh
	// interval is shorter).
	taxonomyListRetry   = 15 * time.Second
	taxonomyListTimeout = 2 * time.Second
)

// taxonomyListRefresh is TAXONOMY_LIST_REFRESH (a Go duration, e.g. "30s"),
// or the default when unset or invalid.
var taxonomyListRefresh = sync.OnceValue(func() time.Duration {
	if v := strings.TrimSpace(os.Getenv("TAXONOMY_LIST_REFRESH")); v != "" {
		if d, err := time.ParseDuration(v); err == nil && d > 0 {
			return d
		}
		log.Printf("taxonomy lists: ignoring invalid TAXONOMY_LIST_REFRESH=%q", v)
	}
	return defaultTaxonomyListRefresh
})

var taxonomyListState struct {
	next atomic.Int64 // unix nanos of the next read
	busy atomic.Bool
}

// taxonomyOverlayMiddleware keeps this instance's taxonomy up to date with
// the admin's edits. One request per interval does the (small) read;
// others never wait for it.
func (s *Server) taxonomyOverlayMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.refreshTaxonomyLists(r.Context())
		next.ServeHTTP(w, r)
	})
}

func (s *Server) refreshTaxonomyLists(ctx context.Context) {
	if s == nil || s.Store == nil || s.Store.Pool == nil {
		return
	}
	now := time.Now()
	if now.UnixNano() < taxonomyListState.next.Load() || !taxonomyListState.busy.CompareAndSwap(false, true) {
		return
	}
	defer taxonomyListState.busy.Store(false)
	every := taxonomyListRefresh()
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), taxonomyListTimeout)
	defer cancel()
	items, err := s.Store.ListTaxonomyListItems(ctx)
	if err != nil {
		// Keep serving the last good lists (the built-in ones at worst).
		log.Printf("taxonomy lists: read failed, keeping the current lists: %v", err)
		taxonomyListState.next.Store(now.Add(min(every, taxonomyListRetry)).UnixNano())
		return
	}
	applyTaxonomyLists(items)
}

// KeepTaxonomyListsFresh loads the admin's list edits now, then again each
// time they are due (TAXONOMY_LIST_REFRESH), until ctx ends. For the worker
// binary, which serves no requests but builds match profiles from the
// taxonomy; the API refreshes from the requests it serves instead.
func (s *Server) KeepTaxonomyListsFresh(ctx context.Context) {
	for {
		s.refreshTaxonomyLists(ctx)
		wait := max(time.Until(time.Unix(0, taxonomyListState.next.Load())), time.Second)
		select {
		case <-ctx.Done():
			return
		case <-time.After(wait):
		}
	}
}

// applyTaxonomyLists swaps in the edits and restarts the refresh interval.
func applyTaxonomyLists(items []taxonomy.OverlayItem) {
	if err := taxonomy.ApplyOverlay(items); err != nil {
		log.Printf("taxonomy lists: stored edits rejected, keeping the current lists: %v", err)
	}
	taxonomyListState.next.Store(time.Now().Add(taxonomyListRefresh()).UnixNano())
}

func (s *Server) registerAdminTaxonomyListRoutes(r chi.Router) {
	view := s.RequireAdminPermission(PermSignupOptionsView, PermSignupOptionsManage)
	manage := s.RequireAdminPermission(PermSignupOptionsManage)
	r.With(view).Get("/admin/taxonomy-lists", s.handleAdminTaxonomyLists)
	r.With(manage).Post("/admin/taxonomy-lists/{list}", s.handleAdminCreateTaxonomyListItem)
	r.With(manage).Put("/admin/taxonomy-lists/{list}/order", s.handleAdminReorderTaxonomyList)
	r.With(manage).Put("/admin/taxonomy-lists/{list}/{id}", s.handleAdminUpdateTaxonomyListItem)
	r.With(manage).Post("/admin/taxonomy-lists/{list}/{id}/hide", s.handleAdminHideTaxonomyListItem)
	r.With(manage).Post("/admin/taxonomy-lists/{list}/{id}/show", s.handleAdminShowTaxonomyListItem)
}

// URL names of the lists.
var taxonomyListURLs = map[string]string{
	"vibe-tags":      taxonomy.ListVibeTags,
	"interest-chips": taxonomy.ListInterestChips,
}

type adminTaxonomyListsResponse struct {
	VibeTags      []taxonomy.ListItem  `json:"vibeTags"`
	InterestChips []taxonomy.ListItem  `json:"interestChips"`
	TagOptions    []taxonomy.TagOption `json:"tagOptions"`
	Limits        map[string]int       `json:"limits"`
}

func (s *Server) handleAdminTaxonomyLists(w http.ResponseWriter, r *http.Request) {
	items, err := s.Store.ListTaxonomyListItems(r.Context())
	if err != nil {
		storeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, taxonomyListsResponse(items))
}

func taxonomyListsResponse(items []taxonomy.OverlayItem) adminTaxonomyListsResponse {
	vibe, chips := taxonomy.Lists(items)
	tx, _, err := taxonomy.Build(items)
	if err != nil {
		log.Printf("taxonomy lists: stored edits don't build, showing the current tag options: %v", err)
		tx = taxonomy.Get()
	}
	return adminTaxonomyListsResponse{
		VibeTags: vibe, InterestChips: chips, TagOptions: tx.ChipTagOptions(),
		Limits: map[string]int{"label": taxonomy.MaxLabelLen, "vendorLabel": taxonomy.MaxVendorLabelLen},
	}
}

// taxonomyEditError carries the status and message an edit fails with.
type taxonomyEditError struct {
	status int
	msg    string
}

func (e *taxonomyEditError) Error() string { return e.msg }

func editFail(status int, format string, a ...any) error {
	return &taxonomyEditError{status, fmt.Sprintf(format, a...)}
}

// sentence makes an overlay validation message read as one.
func sentence(msg string) string {
	r, n := utf8.DecodeRuneInString(msg)
	msg = string(unicode.ToUpper(r)) + msg[n:]
	if !strings.HasSuffix(msg, ".") {
		msg += "."
	}
	return msg
}

// editTaxonomyList runs change on the merged list named in the URL, checks
// the result against every rule (taxonomy.Build) and saves it. change
// returns the whole items to store. On success the edits take effect on
// this instance at once and the audit log gets action.
func (s *Server) editTaxonomyList(w http.ResponseWriter, r *http.Request, action string, change func(list string, items []taxonomy.ListItem) ([]taxonomy.OverlayItem, any, error)) {
	list, ok := taxonomyListURLs[chi.URLParam(r, "list")]
	if !ok {
		writeErr(w, http.StatusNotFound, "The requested item could not be found.")
		return
	}
	var audit any
	var targets []string
	after, err := s.Store.EditTaxonomyListItems(r.Context(), func(current []taxonomy.OverlayItem) ([]taxonomy.OverlayItem, error) {
		vibe, chips := taxonomy.Lists(current)
		items := vibe
		if list == taxonomy.ListInterestChips {
			items = chips
		}
		upserts, meta, err := change(list, items)
		if err != nil {
			return nil, err
		}
		audit = meta
		// Check the whole result before writing anything.
		next := slices.Clone(current)
		for _, u := range upserts {
			u.List = list
			targets = append(targets, u.ID)
			if i := slices.IndexFunc(next, func(c taxonomy.OverlayItem) bool { return c.List == u.List && c.ID == u.ID }); i >= 0 {
				next[i] = u
			} else {
				next = append(next, u)
			}
		}
		if _, _, err := taxonomy.Build(next); err != nil {
			return nil, editFail(http.StatusBadRequest, "%s", sentence(err.Error()))
		}
		for i := range upserts {
			upserts[i].List = list
		}
		return upserts, nil
	})
	if err != nil {
		var fail *taxonomyEditError
		if errors.As(err, &fail) {
			writeErr(w, fail.status, fail.msg)
			return
		}
		storeErr(w, err)
		return
	}
	applyTaxonomyLists(after)
	target := list
	if len(targets) == 1 {
		target += ":" + targets[0]
	}
	s.logAdminAction(r.Context(), action, "taxonomy_list_item", target, audit)
	writeJSON(w, http.StatusOK, taxonomyListsResponse(after))
}

type taxonomyListItemInput struct {
	ID          string   `json:"id"`
	Label       string   `json:"label"`
	VendorLabel string   `json:"vendorLabel"`
	Tags        []string `json:"tags"`
}

// fill copies the fields that apply to list from the input.
func (in taxonomyListItemInput) fill(list string, it taxonomy.OverlayItem) taxonomy.OverlayItem {
	it.Label = strings.TrimSpace(in.Label)
	if list == taxonomy.ListVibeTags {
		it.VendorLabel = strings.TrimSpace(in.VendorLabel)
		it.Tags = []string{}
	} else {
		it.VendorLabel = ""
		it.Tags = []string{}
		for _, t := range in.Tags {
			if t = strings.TrimSpace(t); t != "" && !slices.Contains(it.Tags, t) {
				it.Tags = append(it.Tags, t)
			}
		}
	}
	return it
}

func findListItem(items []taxonomy.ListItem, id string) (taxonomy.ListItem, bool) {
	i := slices.IndexFunc(items, func(it taxonomy.ListItem) bool { return it.ID == id })
	if i < 0 {
		return taxonomy.ListItem{}, false
	}
	return items[i], true
}

func (s *Server) handleAdminCreateTaxonomyListItem(w http.ResponseWriter, r *http.Request) {
	var in taxonomyListItemInput
	if !readJSON(w, r, &in) {
		return
	}
	s.editTaxonomyList(w, r, "taxonomy_list.create", func(list string, items []taxonomy.ListItem) ([]taxonomy.OverlayItem, any, error) {
		id := strings.TrimSpace(in.ID)
		if id == "" {
			id = taxonomy.IDFromLabel(list, in.Label)
		}
		if !taxonomy.ValidID(list, id) {
			return nil, nil, editFail(http.StatusBadRequest,
				"The ID must start with %s and use lowercase letters, numbers and underscores.", taxonomy.IDPrefix(list))
		}
		if existing, ok := findListItem(items, id); ok {
			hint := ""
			if existing.Hidden {
				hint = " (it is hidden: show it instead)"
			}
			return nil, nil, editFail(http.StatusConflict, "%q is already in this list%s. Pick another ID.", id, hint)
		}
		maxSort := 0
		for _, it := range items {
			maxSort = max(maxSort, it.SortOrder)
		}
		it := in.fill(list, taxonomy.OverlayItem{ID: id, SortOrder: maxSort + 10})
		return []taxonomy.OverlayItem{it}, it, nil
	})
}

func (s *Server) handleAdminUpdateTaxonomyListItem(w http.ResponseWriter, r *http.Request) {
	var in taxonomyListItemInput
	if !readJSON(w, r, &in) {
		return
	}
	id := chi.URLParam(r, "id")
	s.editTaxonomyList(w, r, "taxonomy_list.update", func(list string, items []taxonomy.ListItem) ([]taxonomy.OverlayItem, any, error) {
		before, ok := findListItem(items, id)
		if !ok {
			return nil, nil, editFail(http.StatusNotFound, "The requested item could not be found.")
		}
		after := in.fill(list, before.OverlayItem)
		return []taxonomy.OverlayItem{after}, map[string]any{"before": before.OverlayItem, "after": after}, nil
	})
}

func (s *Server) setTaxonomyListItemHidden(w http.ResponseWriter, r *http.Request, hidden bool) {
	id := chi.URLParam(r, "id")
	action := "taxonomy_list.show"
	if hidden {
		action = "taxonomy_list.hide"
	}
	s.editTaxonomyList(w, r, action, func(list string, items []taxonomy.ListItem) ([]taxonomy.OverlayItem, any, error) {
		it, ok := findListItem(items, id)
		if !ok {
			return nil, nil, editFail(http.StatusNotFound, "The requested item could not be found.")
		}
		it.Hidden = hidden
		return []taxonomy.OverlayItem{it.OverlayItem}, nil, nil
	})
}

func (s *Server) handleAdminHideTaxonomyListItem(w http.ResponseWriter, r *http.Request) {
	s.setTaxonomyListItemHidden(w, r, true)
}

func (s *Server) handleAdminShowTaxonomyListItem(w http.ResponseWriter, r *http.Request) {
	s.setTaxonomyListItemHidden(w, r, false)
}

func (s *Server) handleAdminReorderTaxonomyList(w http.ResponseWriter, r *http.Request) {
	var in struct {
		IDs []string `json:"ids"`
	}
	if !readJSON(w, r, &in) {
		return
	}
	s.editTaxonomyList(w, r, "taxonomy_list.reorder", func(list string, items []taxonomy.ListItem) ([]taxonomy.OverlayItem, any, error) {
		stale := editFail(http.StatusConflict, "The list changed since you opened it. Reload and try again.")
		if len(in.IDs) != len(items) {
			return nil, nil, stale
		}
		seen := map[string]bool{}
		var upserts []taxonomy.OverlayItem
		for i, id := range in.IDs {
			it, ok := findListItem(items, id)
			if !ok || seen[id] {
				return nil, nil, stale
			}
			seen[id] = true
			// Untouched built-in items already in their default place need
			// no row, so they keep following taxonomy.json.
			if sort := (i + 1) * 10; it.Edited || it.SortOrder != sort {
				it.SortOrder = sort
				upserts = append(upserts, it.OverlayItem)
			}
		}
		return upserts, map[string]any{"ids": in.IDs}, nil
	})
}
