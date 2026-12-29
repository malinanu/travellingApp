package httpapi

// Help centre FAQ and versioned legal documents (launch list task
// z8v9xnp425). Admins edit FAQ entries and publish new versions of the
// Terms, Privacy policy and Vendor terms from the admin panel's Help centre
// & legal page; the app, vendor portal and website read them from here.
// Store: internal/store/postgres/help_legal.go, migration 181.
//
// Public:
//   GET  /help?audience=traveller|vendor&lang=si   active FAQ entries (ETag)
//   GET  /legal/{type}[?version=N]                  newest (or an older) published version (ETag)
// Signed in:
//   GET  /me/legal          whether the user must accept a newer Terms version
//   POST /me/legal/accept   records that they accepted it
// Admin (content.view to read, content.publish to change; audit-logged):
//   /admin/help...  /admin/legal...

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/spotto/server/internal/auth"
	"github.com/spotto/server/internal/cache"
	"github.com/spotto/server/internal/domain"
	"github.com/spotto/server/internal/rkeys"
	"github.com/spotto/server/internal/store/postgres"
)

const (
	PermHelpLegalView    = "content.view"
	PermHelpLegalPublish = "content.publish"

	helpLegalCacheTTL = 60 * time.Second
	// Clients may reuse a response this long; they send If-None-Match after
	// that, so the re-check is a cheap 304. Short enough that an FAQ edit
	// shows within minutes.
	helpLegalMaxAge = "public, max-age=120"

	// Field caps, so a stray paste can't make a multi-megabyte FAQ.
	helpQuestionMax = 300
	helpAnswerMax   = 10000
	helpCategoryMax = 60
	legalTitleMax   = 200
	legalBodyMax    = 200000
	legalNoteMax    = 500
)

func helpCacheKey(audience string) string { return rkeys.K("help", "articles", audience) }
func legalCacheKey(docType string) string { return rkeys.K("legal", "current", docType) }

func (s *Server) registerHelpLegalRoutes(r chi.Router) {
	r.With(publicCORS).Get("/help", s.handlePublicHelp)
	r.With(publicCORS).Get("/legal/{type}", s.handlePublicLegal)
}

// registerMyLegalRoutes goes inside the Authenticated group.
func (s *Server) registerMyLegalRoutes(r chi.Router) {
	r.Get("/me/legal", s.handleMyLegal)
	r.Post("/me/legal/accept", s.handleAcceptLegal)
}

// registerAdminHelpLegalRoutes goes inside the admin group.
func (s *Server) registerAdminHelpLegalRoutes(r chi.Router) {
	view := s.RequireAdminPermission(PermHelpLegalView, PermHelpLegalPublish)
	publish := s.RequireAdminPermission(PermHelpLegalPublish)
	r.With(view).Get("/admin/help", s.handleAdminHelpList)
	r.With(publish).Post("/admin/help", s.handleAdminHelpCreate)
	r.With(publish).Put("/admin/help/{id}", s.handleAdminHelpUpdate)
	r.With(publish).Delete("/admin/help/{id}", s.handleAdminHelpDelete)
	r.With(view).Get("/admin/legal", s.handleAdminLegalSummary)
	r.With(view).Get("/admin/legal/{type}", s.handleAdminLegalVersions)
	r.With(publish).Put("/admin/legal/{type}/draft", s.handleAdminLegalSaveDraft)
	r.With(publish).Delete("/admin/legal/{type}/draft", s.handleAdminLegalDeleteDraft)
	r.With(publish).Post("/admin/legal/{type}/publish", s.handleAdminLegalPublish)
}

// ---- Public ----

// publicHelpArticle is an FAQ entry as the app shows it: already in the
// asked-for language.
type publicHelpArticle struct {
	ID       string `json:"id"`
	Category string `json:"category"`
	Question string `json:"question"`
	Answer   string `json:"answer"`
}

func (s *Server) activeHelpArticles(ctx context.Context, audience string) ([]domain.HelpArticle, error) {
	key := helpCacheKey(audience)
	if s.Cache != nil {
		if raw, ok, err := s.Cache.Get(ctx, key); err == nil && ok {
			var cached []domain.HelpArticle
			if json.Unmarshal(raw, &cached) == nil {
				return cached, nil
			}
		}
	}
	list, err := s.Store.HelpArticles(ctx, audience, true)
	if err != nil {
		return nil, fmt.Errorf("load %s help articles: %w", audience, err)
	}
	if s.Cache != nil {
		if raw, err := json.Marshal(list); err == nil {
			_ = s.Cache.Set(ctx, key, raw, cache.TTLWithJitter(helpLegalCacheTTL, 0.15))
		}
	}
	return list, nil
}

// localizeHelp puts each entry in lang (falling back to English) in display
// order.
func localizeHelp(list []domain.HelpArticle, lang string) []publicHelpArticle {
	out := make([]publicHelpArticle, 0, len(list))
	for _, a := range list {
		q, ans := a.Localized(lang)
		out = append(out, publicHelpArticle{ID: a.ID, Category: a.Category, Question: q, Answer: ans})
	}
	return out
}

func (s *Server) handlePublicHelp(w http.ResponseWriter, r *http.Request) {
	audience := r.URL.Query().Get("audience")
	if audience == "" {
		audience = domain.HelpAudienceTraveller
	}
	if !slices.Contains(domain.HelpAudiences, audience) {
		writeErr(w, http.StatusBadRequest, "Audience must be traveller or vendor.")
		return
	}
	list, err := s.activeHelpArticles(r.Context(), audience)
	if err != nil {
		storeErr(w, err)
		return
	}
	lang := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("lang")))
	w.Header().Set("Cache-Control", helpLegalMaxAge)
	writeJSONWithETag(w, r, http.StatusOK, map[string]any{"articles": localizeHelp(list, lang)})
}

// publicLegalDoc leaves out who published it.
type publicLegalDoc struct {
	Type        string     `json:"type"`
	Version     int        `json:"version"`
	Title       string     `json:"title"`
	Body        string     `json:"body"`
	ChangeNote  string     `json:"changeNote"`
	PublishedAt *time.Time `json:"publishedAt"`
}

func toPublicLegal(d domain.LegalDocument) publicLegalDoc {
	return publicLegalDoc{Type: d.Type, Version: d.Version, Title: d.Title, Body: d.Body, ChangeNote: d.ChangeNote, PublishedAt: d.PublishedAt}
}

// currentLegal returns the newest published version of docType, cached.
// ErrNotFound when none is published yet.
func (s *Server) currentLegal(ctx context.Context, docType string) (domain.LegalDocument, error) {
	key := legalCacheKey(docType)
	if s.Cache != nil {
		if raw, ok, err := s.Cache.Get(ctx, key); err == nil && ok {
			var cached domain.LegalDocument
			if json.Unmarshal(raw, &cached) == nil && cached.Version > 0 {
				return cached, nil
			}
		}
	}
	d, err := s.Store.PublishedLegal(ctx, docType)
	if err != nil {
		return d, err
	}
	if s.Cache != nil {
		if raw, err := json.Marshal(d); err == nil {
			_ = s.Cache.Set(ctx, key, raw, cache.TTLWithJitter(helpLegalCacheTTL, 0.15))
		}
	}
	return d, nil
}

func (s *Server) handlePublicLegal(w http.ResponseWriter, r *http.Request) {
	docType := chi.URLParam(r, "type")
	if !domain.IsLegalDocType(docType) {
		writeErr(w, http.StatusNotFound, "The requested item could not be found.")
		return
	}
	var (
		d   domain.LegalDocument
		err error
	)
	if v := r.URL.Query().Get("version"); v != "" {
		// An older published version, e.g. the one a user accepted. Drafts
		// are never public.
		n, convErr := strconv.Atoi(v)
		if convErr != nil || n < 1 {
			writeErr(w, http.StatusBadRequest, "Version must be a positive number.")
			return
		}
		d, err = s.publishedLegalVersion(r.Context(), docType, n)
	} else {
		d, err = s.currentLegal(r.Context(), docType)
	}
	if err != nil {
		storeErr(w, err)
		return
	}
	w.Header().Set("Cache-Control", helpLegalMaxAge)
	writeJSONWithETag(w, r, http.StatusOK, toPublicLegal(d))
}

func (s *Server) publishedLegalVersion(ctx context.Context, docType string, version int) (domain.LegalDocument, error) {
	all, err := s.Store.LegalVersions(ctx, docType)
	if err != nil {
		return domain.LegalDocument{}, err
	}
	for _, d := range all {
		if d.Version == version && d.PublishedAt != nil {
			return d, nil
		}
	}
	return domain.LegalDocument{}, postgres.ErrNotFound
}

// ---- Signed-in user ----

// myLegalStatus tells the app or vendor portal whether to ask the user to
// accept a newer version. Required is false when the role accepts nothing
// (admins) or nothing has been published yet.
type myLegalStatus struct {
	Type            string `json:"type"`
	Required        bool   `json:"required"`
	CurrentVersion  int    `json:"currentVersion"`
	AcceptedVersion int    `json:"acceptedVersion"`
	Title           string `json:"title"`
	ChangeNote      string `json:"changeNote"`
}

// legalNeedsAcceptance is the rule: ask once for every published version
// newer than the one the user accepted.
func legalNeedsAcceptance(current, accepted int) bool {
	return current > 0 && accepted < current
}

func (s *Server) handleMyLegal(w http.ResponseWriter, r *http.Request) {
	c := auth.FromContext(r.Context())
	docType := domain.LegalDocForRole(c.Role)
	if docType == "" {
		writeJSON(w, http.StatusOK, myLegalStatus{})
		return
	}
	st := myLegalStatus{Type: docType}
	cur, err := s.currentLegal(r.Context(), docType)
	if errors.Is(err, postgres.ErrNotFound) {
		writeJSON(w, http.StatusOK, st)
		return
	}
	if err != nil {
		storeErr(w, err)
		return
	}
	accepted, _, err := s.Store.AcceptedLegalVersion(r.Context(), c.Subject, docType)
	if err != nil {
		storeErr(w, err)
		return
	}
	st.CurrentVersion, st.AcceptedVersion = cur.Version, accepted
	st.Title, st.ChangeNote = cur.Title, cur.ChangeNote
	st.Required = legalNeedsAcceptance(cur.Version, accepted)
	writeJSON(w, http.StatusOK, st)
}

func (s *Server) handleAcceptLegal(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Type    string `json:"type"`
		Version int    `json:"version"`
	}
	if !readJSON(w, r, &in) {
		return
	}
	c := auth.FromContext(r.Context())
	docType := domain.LegalDocForRole(c.Role)
	if docType == "" || in.Type != docType {
		writeErr(w, http.StatusBadRequest, "This account doesn't accept that document.")
		return
	}
	// Read the database, not the cache: the version accepted must be one
	// that is really published.
	cur, err := s.Store.PublishedLegal(r.Context(), docType)
	if err != nil {
		storeErr(w, err)
		return
	}
	if in.Version != cur.Version {
		// They read an older copy; the app reloads and asks again.
		writeErr(w, http.StatusConflict, "A newer version was just published. Please read it and accept again.")
		return
	}
	if err := s.Store.AcceptLegal(r.Context(), c.Subject, docType, cur.Version, "prompt"); err != nil {
		storeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, myLegalStatus{
		Type: docType, CurrentVersion: cur.Version, AcceptedVersion: cur.Version, Title: cur.Title, ChangeNote: cur.ChangeNote,
	})
}

// recordSignupAcceptance saves the agree box at registration: the client
// sends the Terms version it showed and the Privacy Policy version the
// user read to the end. A version other than the one published now is
// ignored, so the user is simply asked again later (Terms) or the read is
// not recorded (privacy).
func (s *Server) recordSignupAcceptance(ctx context.Context, u domain.User, termsVersion, privacyVersion int) {
	if docType := domain.LegalDocForRole(u.Role); docType != "" {
		s.recordSignupLegal(ctx, u, docType, termsVersion)
	}
	if u.Role == domain.RoleTraveller || u.Role == domain.RoleVendor {
		s.recordSignupLegal(ctx, u, domain.LegalPrivacy, privacyVersion)
	}
}

func (s *Server) recordSignupLegal(ctx context.Context, u domain.User, docType string, version int) {
	if version <= 0 {
		return
	}
	cur, err := s.Store.PublishedLegal(ctx, docType)
	if err != nil {
		if !errors.Is(err, postgres.ErrNotFound) {
			log.Printf("register: load published %s to record it at sign-up user=%s (not recorded): %v", docType, u.ID, err)
		}
		return
	}
	if cur.Version != version {
		return
	}
	if err := s.Store.AcceptLegal(ctx, u.ID, docType, version, "signup"); err != nil {
		log.Printf("register: record %s v%d at sign-up user=%s: %v", docType, version, u.ID, err)
	}
}

// ---- Admin: FAQ ----

type helpArticleInput struct {
	Audience     string                            `json:"audience"`
	Category     string                            `json:"category"`
	Question     string                            `json:"question"`
	Answer       string                            `json:"answer"`
	SortOrder    int                               `json:"sortOrder"`
	Active       bool                              `json:"active"`
	Translations map[string]domain.HelpTranslation `json:"translations"`
}

// normalize trims the input and returns a message for the admin when it
// can't be saved.
func (in *helpArticleInput) normalize() string {
	in.Audience = strings.TrimSpace(in.Audience)
	in.Category = strings.TrimSpace(in.Category)
	in.Question = strings.TrimSpace(in.Question)
	in.Answer = strings.TrimSpace(in.Answer)
	if !slices.Contains(domain.HelpAudiences, in.Audience) {
		return "Choose who this is for: travellers or vendors."
	}
	if in.Question == "" || in.Answer == "" {
		return "Write a question and an answer."
	}
	if len([]rune(in.Question)) > helpQuestionMax {
		return "Keep the question under " + strconv.Itoa(helpQuestionMax) + " characters."
	}
	if len([]rune(in.Answer)) > helpAnswerMax {
		return "Keep the answer under " + strconv.Itoa(helpAnswerMax) + " characters."
	}
	if len([]rune(in.Category)) > helpCategoryMax {
		return "Keep the category under " + strconv.Itoa(helpCategoryMax) + " characters."
	}
	clean := map[string]domain.HelpTranslation{}
	for lang, t := range in.Translations {
		if !slices.Contains(domain.SignupOptionLocales, lang) {
			return "Unknown language \"" + lang + "\"."
		}
		t.Question, t.Answer = strings.TrimSpace(t.Question), strings.TrimSpace(t.Answer)
		if t.Question == "" && t.Answer == "" {
			continue // an empty language falls back to English
		}
		if len([]rune(t.Question)) > helpQuestionMax || len([]rune(t.Answer)) > helpAnswerMax {
			return "A translation is too long."
		}
		clean[lang] = t
	}
	in.Translations = clean
	return ""
}

func (in helpArticleInput) article(id, by string) domain.HelpArticle {
	return domain.HelpArticle{
		ID: id, Audience: in.Audience, Category: in.Category, Question: in.Question, Answer: in.Answer,
		SortOrder: in.SortOrder, Active: in.Active, Translations: in.Translations, UpdatedBy: by,
	}
}

func (s *Server) invalidateHelpCache(ctx context.Context) {
	if s.Cache == nil {
		return
	}
	keys := make([]string, 0, len(domain.HelpAudiences))
	for _, a := range domain.HelpAudiences {
		keys = append(keys, helpCacheKey(a))
	}
	if err := s.Cache.Del(ctx, keys...); err != nil {
		log.Printf("help: clear FAQ cache (old answers may show until it expires): %v", err)
	}
}

func (s *Server) handleAdminHelpList(w http.ResponseWriter, r *http.Request) {
	audience := r.URL.Query().Get("audience")
	if audience != "" && !slices.Contains(domain.HelpAudiences, audience) {
		writeErr(w, http.StatusBadRequest, "Audience must be traveller or vendor.")
		return
	}
	list, err := s.Store.HelpArticles(r.Context(), audience, false)
	if err != nil {
		storeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"articles":  list,
		"audiences": domain.HelpAudiences,
		"locales":   domain.SignupOptionLocales,
	})
}

func (s *Server) handleAdminHelpCreate(w http.ResponseWriter, r *http.Request) {
	var in helpArticleInput
	if !readJSON(w, r, &in) {
		return
	}
	if msg := in.normalize(); msg != "" {
		writeErr(w, http.StatusBadRequest, msg)
		return
	}
	created, err := s.Store.CreateHelpArticle(r.Context(), in.article(newID("faq"), auth.FromContext(r.Context()).Subject))
	if err != nil {
		storeErr(w, err)
		return
	}
	s.invalidateHelpCache(r.Context())
	s.logAdminAction(r.Context(), "help_article.create", "help_article", created.ID,
		map[string]any{"audience": created.Audience, "question": created.Question, "active": created.Active})
	writeJSON(w, http.StatusCreated, created)
}

func (s *Server) handleAdminHelpUpdate(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	var in helpArticleInput
	if !readJSON(w, r, &in) {
		return
	}
	if msg := in.normalize(); msg != "" {
		writeErr(w, http.StatusBadRequest, msg)
		return
	}
	before, err := s.Store.HelpArticle(r.Context(), id)
	if err != nil {
		storeErr(w, err)
		return
	}
	updated, err := s.Store.UpdateHelpArticle(r.Context(), in.article(id, auth.FromContext(r.Context()).Subject))
	if err != nil {
		storeErr(w, err)
		return
	}
	s.invalidateHelpCache(r.Context())
	s.logAdminAction(r.Context(), "help_article.update", "help_article", id, map[string]any{"before": before, "after": updated})
	writeJSON(w, http.StatusOK, updated)
}

func (s *Server) handleAdminHelpDelete(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	before, err := s.Store.HelpArticle(r.Context(), id)
	if err != nil {
		storeErr(w, err)
		return
	}
	if err := s.Store.DeleteHelpArticle(r.Context(), id); err != nil {
		storeErr(w, err)
		return
	}
	s.invalidateHelpCache(r.Context())
	s.logAdminAction(r.Context(), "help_article.delete", "help_article", id, before)
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// ---- Admin: legal ----

type adminLegalSummary struct {
	Type    string                `json:"type"`
	Label   string                `json:"label"`
	Current *domain.LegalDocument `json:"current"`
	Draft   *domain.LegalDocument `json:"draft"`
	// Accounts that must accept this document (travellers for terms,
	// vendor accounts for vendor_terms) and how many accepted the current
	// version. Both 0 for the privacy policy, which is shown, not accepted.
	MustAccept int `json:"mustAccept"`
	Accepted   int `json:"accepted"`
	Versions   int `json:"versions"`
}

func splitLegalVersions(all []domain.LegalDocument) (current, draft *domain.LegalDocument) {
	for i := range all {
		d := all[i]
		if d.PublishedAt == nil {
			if draft == nil {
				draft = &d
			}
			continue
		}
		if current == nil || d.Version > current.Version {
			current = &d
		}
	}
	return current, draft
}

func (s *Server) handleAdminLegalSummary(w http.ResponseWriter, r *http.Request) {
	out := make([]adminLegalSummary, 0, len(domain.LegalDocTypes))
	for _, t := range domain.LegalDocTypes {
		all, err := s.Store.LegalVersions(r.Context(), t)
		if err != nil {
			storeErr(w, err)
			return
		}
		sum := adminLegalSummary{Type: t, Label: domain.LegalDocLabel(t), Versions: len(all)}
		sum.Current, sum.Draft = splitLegalVersions(all)
		if sum.Current != nil {
			sum.Accepted, sum.MustAccept, err = s.Store.LegalAcceptanceCounts(r.Context(), t, sum.Current.Version)
			if err != nil {
				storeErr(w, err)
				return
			}
		}
		out = append(out, sum)
	}
	writeJSON(w, http.StatusOK, map[string]any{"documents": out})
}

func legalTypeFromURL(w http.ResponseWriter, r *http.Request) (string, bool) {
	t := chi.URLParam(r, "type")
	if !domain.IsLegalDocType(t) {
		writeErr(w, http.StatusNotFound, "The requested item could not be found.")
		return "", false
	}
	return t, true
}

func (s *Server) handleAdminLegalVersions(w http.ResponseWriter, r *http.Request) {
	t, ok := legalTypeFromURL(w, r)
	if !ok {
		return
	}
	all, err := s.Store.LegalVersions(r.Context(), t)
	if err != nil {
		storeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"type": t, "label": domain.LegalDocLabel(t), "versions": all})
}

func (s *Server) handleAdminLegalSaveDraft(w http.ResponseWriter, r *http.Request) {
	t, ok := legalTypeFromURL(w, r)
	if !ok {
		return
	}
	var in struct {
		Title      string `json:"title"`
		Body       string `json:"body"`
		ChangeNote string `json:"changeNote"`
	}
	if !readJSON(w, r, &in) {
		return
	}
	in.Title, in.Body, in.ChangeNote = strings.TrimSpace(in.Title), strings.TrimSpace(in.Body), strings.TrimSpace(in.ChangeNote)
	if in.Title == "" {
		in.Title = domain.LegalDocLabel(t)
	}
	switch {
	case in.Body == "":
		writeErr(w, http.StatusBadRequest, "Write the document before saving it.")
		return
	case len([]rune(in.Title)) > legalTitleMax:
		writeErr(w, http.StatusBadRequest, "Keep the title under "+strconv.Itoa(legalTitleMax)+" characters.")
		return
	case len([]rune(in.Body)) > legalBodyMax:
		writeErr(w, http.StatusBadRequest, "The document is too long.")
		return
	case len([]rune(in.ChangeNote)) > legalNoteMax:
		writeErr(w, http.StatusBadRequest, "Keep the \"what changed\" note under "+strconv.Itoa(legalNoteMax)+" characters.")
		return
	}
	by := auth.FromContext(r.Context()).Subject
	d, err := s.Store.SaveLegalDraft(r.Context(), newID("legal"), t, in.Title, in.Body, in.ChangeNote, by)
	if err != nil {
		if postgres.IsUniqueViolation(err) {
			writeErr(w, http.StatusConflict, "Someone else just started a draft. Reload the page.")
			return
		}
		storeErr(w, err)
		return
	}
	s.logAdminAction(r.Context(), "legal.save_draft", "legal_document", d.ID,
		map[string]any{"type": t, "version": d.Version, "title": d.Title, "bodyChars": len([]rune(d.Body))})
	writeJSON(w, http.StatusOK, d)
}

func (s *Server) handleAdminLegalDeleteDraft(w http.ResponseWriter, r *http.Request) {
	t, ok := legalTypeFromURL(w, r)
	if !ok {
		return
	}
	if err := s.Store.DeleteLegalDraft(r.Context(), t); err != nil {
		if errors.Is(err, postgres.ErrNoLegalDraft) {
			writeErr(w, http.StatusNotFound, "There is no draft to discard.")
			return
		}
		storeErr(w, err)
		return
	}
	s.logAdminAction(r.Context(), "legal.discard_draft", "legal_document", t, map[string]any{"type": t})
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) handleAdminLegalPublish(w http.ResponseWriter, r *http.Request) {
	t, ok := legalTypeFromURL(w, r)
	if !ok {
		return
	}
	d, err := s.Store.PublishLegalDraft(r.Context(), t, auth.FromContext(r.Context()).Subject)
	if err != nil {
		if errors.Is(err, postgres.ErrNoLegalDraft) {
			writeErr(w, http.StatusConflict, "Save a draft before publishing.")
			return
		}
		storeErr(w, err)
		return
	}
	if s.Cache != nil {
		if err := s.Cache.Del(r.Context(), legalCacheKey(t)); err != nil {
			log.Printf("legal: clear %s cache after publishing v%d (the old version may show until it expires): %v", t, d.Version, err)
		}
	}
	s.logAdminAction(r.Context(), "legal.publish", "legal_document", d.ID,
		map[string]any{"type": t, "version": d.Version, "title": d.Title, "changeNote": d.ChangeNote})
	writeJSON(w, http.StatusOK, d)
}
