package httpapi

// Core Engine tags (internal/coretags, table core_tags): the activity,
// vibe, food, stay and transport tags the app's Core Engine normalises
// places, moments and free-text or voice queries to.
//
//   GET /api/v1/taxonomy/tags            public, the active tags with their
//                                        synonyms (ETag); the app fetches it
//                                        at start, compiled list as fallback
//   GET  /admin/tags                     every tag with its usage count
//   POST /admin/tags                     add a tag
//   PUT  /admin/tags/{slug}              edit (label, synonyms, active, ...)
//   POST /admin/tags/{slug}/merge        fold into another tag, rewriting
//                                        places' tags and users' interests
//
// Each API instance keeps the public document in memory and re-reads the
// table at most once per CORE_TAGS_REFRESH (default 60s), from a request it
// is already serving, so edits reach every instance without a background
// goroutine. The instance that saves an edit switches at once.

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/spotto/server/internal/coretags"
	"github.com/spotto/server/internal/store/postgres"
)

const (
	PermTagsView   = "tags.view"
	PermTagsManage = "tags.manage"

	defaultCoreTagsRefresh = 60 * time.Second
	coreTagsReadTimeout    = 2 * time.Second
	// Clients re-check with If-None-Match; a short max-age lets an edit
	// reach them soon.
	coreTagsCacheControl = "public, max-age=300"
)

// coreTagsRefresh is CORE_TAGS_REFRESH (a Go duration, e.g. "30s"), or the
// default when unset or invalid.
var coreTagsRefresh = sync.OnceValue(func() time.Duration {
	if v := strings.TrimSpace(os.Getenv("CORE_TAGS_REFRESH")); v != "" {
		if d, err := time.ParseDuration(v); err == nil && d > 0 {
			return d
		}
		log.Printf("core tags: ignoring invalid CORE_TAGS_REFRESH=%q", v)
	}
	return defaultCoreTagsRefresh
})

// coreTagsDoc is this instance's copy of the public document.
var coreTagsDoc struct {
	mu      sync.Mutex // held while reading the table
	state   sync.RWMutex
	body    []byte
	etag    string
	nextAt  time.Time
	hasBody bool
}

func setCoreTagsDoc(tags []coretags.Tag) error {
	body, etag, err := coretags.Document(tags)
	if err != nil {
		return err
	}
	coreTagsDoc.state.Lock()
	coreTagsDoc.body, coreTagsDoc.etag, coreTagsDoc.hasBody = body, etag, true
	coreTagsDoc.nextAt = time.Now().Add(coreTagsRefresh())
	coreTagsDoc.state.Unlock()
	return nil
}

func currentCoreTagsDoc() (body []byte, etag string, ok, stale bool) {
	coreTagsDoc.state.RLock()
	defer coreTagsDoc.state.RUnlock()
	return coreTagsDoc.body, coreTagsDoc.etag, coreTagsDoc.hasBody, time.Now().After(coreTagsDoc.nextAt)
}

// coreTagsDocument returns the public document, re-reading the table when
// it is due. While one request reads, others keep the last good copy; only
// the first requests after start, with no copy yet, wait for it. ok is
// false when there is no copy and the read failed.
func (s *Server) coreTagsDocument(ctx context.Context) (body []byte, etag string, ok bool) {
	body, etag, ok, stale := currentCoreTagsDoc()
	if ok && !stale {
		return body, etag, true
	}
	if ok {
		if !coreTagsDoc.mu.TryLock() {
			return body, etag, true
		}
	} else {
		coreTagsDoc.mu.Lock()
	}
	defer coreTagsDoc.mu.Unlock()
	// Another request may have just read it.
	if b, e, has, st := currentCoreTagsDoc(); has && !st {
		return b, e, true
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), coreTagsReadTimeout)
	defer cancel()
	tags, err := s.Store.ListCoreTags(ctx)
	if err == nil {
		err = setCoreTagsDoc(tags)
	}
	if err != nil {
		log.Printf("core tags: read failed, keeping the current list: %v", err)
		// Try again soon rather than on every request.
		coreTagsDoc.state.Lock()
		coreTagsDoc.nextAt = time.Now().Add(min(coreTagsRefresh(), 15*time.Second))
		coreTagsDoc.state.Unlock()
	}
	body, etag, ok, _ = currentCoreTagsDoc()
	return body, etag, ok
}

func (s *Server) handleCoreTagsDocument(w http.ResponseWriter, r *http.Request) {
	body, etag, ok := s.coreTagsDocument(r.Context())
	if !ok {
		// The app keeps its compiled list.
		writeErr(w, http.StatusServiceUnavailable, "Tags aren't available right now. Try again shortly.")
		return
	}
	w.Header().Set("ETag", etag)
	w.Header().Set("Cache-Control", coreTagsCacheControl)
	if etagMatches(r.Header.Get("If-None-Match"), etag) {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Content-Length", strconv.Itoa(len(body)))
	w.WriteHeader(http.StatusOK)
	if r.Method != http.MethodHead {
		_, _ = w.Write(body)
	}
}

// registerCoreTagPublicRoutes adds GET /api/v1/taxonomy/tags (public: the
// app's matching reads it before sign-in).
func (s *Server) registerCoreTagPublicRoutes(r chi.Router) {
	r.With(publicCORS).Get("/api/v1/taxonomy/tags", s.handleCoreTagsDocument)
}

func (s *Server) registerAdminCoreTagRoutes(r chi.Router) {
	view := s.RequireAdminPermission(PermTagsView, PermTagsManage)
	manage := s.RequireAdminPermission(PermTagsManage)
	r.With(view).Get("/admin/tags", s.handleAdminCoreTags)
	r.With(manage).Post("/admin/tags", s.handleAdminCreateCoreTag)
	r.With(manage).Put("/admin/tags/{slug}", s.handleAdminUpdateCoreTag)
	r.With(manage).Post("/admin/tags/{slug}/merge", s.handleAdminMergeCoreTag)
}

type adminCoreTag struct {
	coretags.Tag
	// Places (not merged away) whose tags resolve to this one; nil when the
	// count couldn't be read.
	Usage *int `json:"usage"`
}

type adminCoreTagsResponse struct {
	Tags       []adminCoreTag                 `json:"tags"`
	Categories []coretags.Category            `json:"categories"`
	Limits     map[string]int                 `json:"limits"`
	Merged     *postgres.CoreTagRewriteCounts `json:"merged,omitempty"`
}

// coreTagKeyOwners maps every word to the tag it resolves to: active tags
// first, then inactive ones for words no active tag uses (so an admin sees
// how many places still carry a tag before turning it back on).
func coreTagKeyOwners(tags []coretags.Tag) map[string]string {
	out := map[string]string{}
	for _, active := range []bool{true, false} {
		for _, t := range tags {
			if t.Active != active || t.MergedInto != "" {
				continue
			}
			for _, k := range t.Keys() {
				if _, taken := out[k]; !taken {
					out[k] = t.Slug
				}
			}
		}
	}
	return out
}

func (s *Server) coreTagsResponse(ctx context.Context, tags []coretags.Tag) adminCoreTagsResponse {
	usage, err := s.Store.CoreTagUsage(ctx, coreTagKeyOwners(tags))
	if err != nil {
		log.Printf("core tags: usage count failed: %v", err)
	}
	sorted := slices.Clone(tags)
	coretags.Sort(sorted)
	out := make([]adminCoreTag, len(sorted))
	for i, t := range sorted {
		out[i] = adminCoreTag{Tag: t}
		if err == nil && t.MergedInto == "" {
			n := usage[t.Slug]
			out[i].Usage = &n
		}
	}
	return adminCoreTagsResponse{
		Tags: out, Categories: coretags.Categories,
		Limits: map[string]int{
			"slug": coretags.MaxSlugLen, "label": coretags.MaxLabelLen, "synonym": coretags.MaxSynonymLen,
			"synonyms": coretags.MaxSynonyms, "related": coretags.MaxRelated, "description": coretags.MaxDescriptionLen,
		},
	}
}

func (s *Server) handleAdminCoreTags(w http.ResponseWriter, r *http.Request) {
	tags, err := s.Store.ListCoreTags(r.Context())
	if err != nil {
		storeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, s.coreTagsResponse(r.Context(), tags))
}

type coreTagInput struct {
	Slug         string            `json:"slug"`
	Category     string            `json:"category"`
	Label        string            `json:"label"`
	Synonyms     []string          `json:"synonyms"`
	Related      []string          `json:"related"`
	Parent       string            `json:"parent"`
	Description  string            `json:"description"`
	Translations map[string]string `json:"translations"`
	Active       *bool             `json:"active"`
}

// fill copies the editable fields onto t.
func (in coreTagInput) fill(t coretags.Tag) coretags.Tag {
	t.Category = in.Category
	t.Label = in.Label
	t.Synonyms = in.Synonyms
	t.Related = in.Related
	t.Parent = in.Parent
	t.Description = in.Description
	t.Translations = in.Translations
	if in.Active != nil {
		t.Active = *in.Active
	}
	return t.Clean()
}

// coreTagFail carries the status and message an edit fails with.
type coreTagFail struct {
	status int
	msg    string
}

func (e *coreTagFail) Error() string { return e.msg }

func tagFail(status int, format string, a ...any) error {
	return &coreTagFail{status, fmt.Sprintf(format, a...)}
}

// editCoreTags runs change (which returns the changed tags, an optional
// rewrite and audit metadata), validates the whole result and saves it.
// On success this instance serves the new list at once and the audit log
// gets action.
func (s *Server) editCoreTags(w http.ResponseWriter, r *http.Request, action, target string,
	change func(current []coretags.Tag) ([]coretags.Tag, *postgres.CoreTagRewrite, any, error)) {
	var audit any
	after, counts, err := s.Store.EditCoreTags(r.Context(), func(current []coretags.Tag) ([]coretags.Tag, *postgres.CoreTagRewrite, error) {
		changed, rewrite, meta, err := change(current)
		if err != nil {
			return nil, nil, err
		}
		audit = meta
		if err := coretags.Validate(coretags.Apply(current, changed)); err != nil {
			return nil, nil, tagFail(http.StatusBadRequest, "%s", sentence(err.Error()))
		}
		return changed, rewrite, nil
	})
	if err != nil {
		var fail *coreTagFail
		if errors.As(err, &fail) {
			writeErr(w, fail.status, fail.msg)
			return
		}
		storeErr(w, err)
		return
	}
	if err := setCoreTagsDoc(after); err != nil {
		log.Printf("core tags: build document: %v", err)
	}
	resp := s.coreTagsResponse(r.Context(), after)
	if counts.Places > 0 {
		s.invalidatePlaces(r.Context())
	}
	if action == "core_tag.merge" {
		resp.Merged = &counts
		if m, ok := audit.(map[string]any); ok {
			m["places"], m["users"] = counts.Places, counts.Users
		}
	}
	s.logAdminAction(r.Context(), action, "core_tag", target, audit)
	writeJSON(w, http.StatusOK, resp)
}

func findCoreTag(tags []coretags.Tag, slug string) (coretags.Tag, bool) {
	i := slices.IndexFunc(tags, func(t coretags.Tag) bool { return t.Slug == slug })
	if i < 0 {
		return coretags.Tag{}, false
	}
	return tags[i], true
}

func (s *Server) handleAdminCreateCoreTag(w http.ResponseWriter, r *http.Request) {
	var in coreTagInput
	if !readJSON(w, r, &in) {
		return
	}
	slug := strings.TrimSpace(in.Slug)
	if slug == "" {
		slug = coretags.SlugFromLabel(in.Label)
	}
	if !coretags.ValidSlug(slug) {
		writeErr(w, http.StatusBadRequest, fmt.Sprintf("The slug must use lowercase letters, numbers and single hyphens (up to %d).", coretags.MaxSlugLen))
		return
	}
	s.editCoreTags(w, r, "core_tag.create", slug, func(current []coretags.Tag) ([]coretags.Tag, *postgres.CoreTagRewrite, any, error) {
		if existing, ok := findCoreTag(current, slug); ok {
			hint := ""
			if existing.MergedInto != "" {
				hint = fmt.Sprintf(" (merged into %s)", existing.MergedInto)
			} else if !existing.Active {
				hint = " (it is turned off: turn it on instead)"
			}
			return nil, nil, nil, tagFail(http.StatusConflict, "%q is already a tag%s. Pick another slug.", slug, hint)
		}
		maxSort := 0
		for _, t := range current {
			maxSort = max(maxSort, t.SortOrder)
		}
		in.Active = nil
		t := in.fill(coretags.Tag{Slug: slug, SortOrder: maxSort + 10, Active: true})
		return []coretags.Tag{t}, nil, t, nil
	})
}

func (s *Server) handleAdminUpdateCoreTag(w http.ResponseWriter, r *http.Request) {
	var in coreTagInput
	if !readJSON(w, r, &in) {
		return
	}
	slug := chi.URLParam(r, "slug")
	s.editCoreTags(w, r, "core_tag.update", slug, func(current []coretags.Tag) ([]coretags.Tag, *postgres.CoreTagRewrite, any, error) {
		before, ok := findCoreTag(current, slug)
		if !ok {
			return nil, nil, nil, tagFail(http.StatusNotFound, "The requested item could not be found.")
		}
		if before.MergedInto != "" {
			return nil, nil, nil, tagFail(http.StatusConflict, "This tag was merged into %s. Edit that tag instead.", before.MergedInto)
		}
		after := in.fill(before)
		if before.Active && !after.Active {
			var into []string
			for _, t := range current {
				if t.MergedInto == slug {
					into = append(into, t.Slug)
				}
			}
			if len(into) > 0 {
				return nil, nil, nil, tagFail(http.StatusConflict,
					"%s can't be turned off: %s were merged into it. Merge it into another tag instead.", slug, strings.Join(into, ", "))
			}
		}
		return []coretags.Tag{after}, nil, map[string]any{"before": before, "after": after}, nil
	})
}

func (s *Server) handleAdminMergeCoreTag(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Into string `json:"into"`
	}
	if !readJSON(w, r, &in) {
		return
	}
	source := chi.URLParam(r, "slug")
	target := strings.TrimSpace(in.Into)
	s.editCoreTags(w, r, "core_tag.merge", source, func(current []coretags.Tag) ([]coretags.Tag, *postgres.CoreTagRewrite, any, error) {
		if _, ok := findCoreTag(current, source); !ok {
			return nil, nil, nil, tagFail(http.StatusNotFound, "The requested item could not be found.")
		}
		if _, ok := findCoreTag(current, target); !ok {
			return nil, nil, nil, tagFail(http.StatusBadRequest, "Pick the tag to merge into.")
		}
		changed, keys, err := coretags.Merge(current, source, target)
		if err != nil {
			return nil, nil, nil, tagFail(http.StatusBadRequest, "%s", sentence(err.Error()))
		}
		return changed, &postgres.CoreTagRewrite{Keys: keys, Target: target},
			map[string]any{"into": target, "words": keys}, nil
	})
}
