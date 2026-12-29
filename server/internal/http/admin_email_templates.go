package httpapi

// Email template manager (Command Center > Email templates, email plan E8).
//
// Admins with email.view or email.templates can list the emails, see each
// one's copy blocks and placeholders, and preview it with sample data.
// email.templates adds editing the copy, sending a test to their own
// address, resetting to the default copy and restoring an older version.
// Every save, reset, restore and test send goes in the admin audit log.

import (
	"errors"
	"fmt"
	"log"
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/spotto/server/internal/auth"
	"github.com/spotto/server/internal/brand"
	"github.com/spotto/server/internal/cache"
	"github.com/spotto/server/internal/config"
	"github.com/spotto/server/internal/mail"
	"github.com/spotto/server/internal/store/postgres"
)

// PermEmailTemplates lets an admin edit email copy and send test emails.
const PermEmailTemplates = "email.templates"

// emailTemplateTest is the catalogue key test sends are logged under, so
// they never count as the real email.
const emailTemplateTest = "admin.template_test"

// emailTemplateNoteMax caps the note an admin leaves on a version.
const emailTemplateNoteMax = 300

// emailTemplateVersionsShown is how many versions the editor lists.
const emailTemplateVersionsShown = 50

// setupEmailTemplates wires the live copy to the store and the test-send
// limit. Called once from New.
func (s *Server) setupEmailTemplates(cfg config.Config, st *postgres.Store, c cache.Store) {
	liveEmailCopy.use(st, cfg.EmailCopyCacheTTL)
	perHour := cfg.EmailTemplateTestSendsPerHour
	if perHour <= 0 {
		perHour = 10
	}
	s.emailTestLimit = newRateLimiterWithCache(perHour, time.Hour, "email_tpl_test", c)
}

// mountEmailTemplateRoutes registers the routes inside the admin group.
func (s *Server) mountEmailTemplateRoutes(r chi.Router) {
	r.Group(func(r chi.Router) {
		r.Use(s.RequireAdminPermission(PermEmailView, PermEmailTemplates))
		r.Get("/admin/email-templates", s.handleAdminEmailTemplates)
		r.Get("/admin/email-templates/{key}", s.handleAdminEmailTemplate)
		r.Post("/admin/email-templates/{key}/preview", s.handleAdminEmailTemplatePreview)
	})
	r.Group(func(r chi.Router) {
		r.Use(s.RequireAdminPermission(PermEmailTemplates))
		r.Put("/admin/email-templates/{key}", s.handleAdminSaveEmailTemplate)
		r.Post("/admin/email-templates/{key}/reset", s.handleAdminResetEmailTemplate)
		r.Post("/admin/email-templates/{key}/restore", s.handleAdminRestoreEmailTemplate)
		r.Post("/admin/email-templates/{key}/test", s.handleAdminTestEmailTemplate)
	})
}

type adminEmailTemplateRow struct {
	Key            string     `json:"key"`
	About          string     `json:"about"`
	Category       string     `json:"category"`
	Audience       string     `json:"audience"`
	Version        int        `json:"version"`
	Edited         bool       `json:"edited"`
	EditedSlots    int        `json:"editedSlots"`
	UpdatedAt      *time.Time `json:"updatedAt,omitempty"`
	UpdatedByEmail string     `json:"updatedByEmail,omitempty"`
}

func templateRow(def *emailTemplateDef, head postgres.EmailTemplateVersion, ok bool) adminEmailTemplateRow {
	k := emailCatalogByKey[def.Key]
	row := adminEmailTemplateRow{Key: def.Key, About: k.About, Category: k.Category, Audience: k.Audience}
	if ok {
		at := head.CreatedAt
		row.Version, row.UpdatedAt, row.UpdatedByEmail = head.Version, &at, head.CreatedByEmail
		row.Edited, row.EditedSlots = len(head.Blocks) > 0, len(head.Blocks)
	}
	return row
}

func (s *Server) handleAdminEmailTemplates(w http.ResponseWriter, r *http.Request) {
	heads, err := s.Store.EmailTemplateHeads(r.Context())
	if err != nil {
		storeErr(w, err)
		return
	}
	rows := make([]adminEmailTemplateRow, 0, len(emailTemplates))
	for _, def := range emailTemplates {
		h, ok := heads[def.Key]
		rows = append(rows, templateRow(def, h, ok))
	}
	sort.SliceStable(rows, func(i, j int) bool {
		if rows[i].Audience != rows[j].Audience {
			return rows[i].Audience < rows[j].Audience
		}
		return rows[i].About < rows[j].About
	})
	writeJSON(w, http.StatusOK, rows)
}

type adminTemplateSlot struct {
	copySlot
	// Text is the text in use: the edit, or the default.
	Text   string `json:"text"`
	Edited bool   `json:"edited"`
}

type adminEmailTemplate struct {
	adminEmailTemplateRow
	Placeholders []copyVar                       `json:"placeholders"`
	Slots        []adminTemplateSlot             `json:"slots"`
	Variants     []string                        `json:"variants,omitempty"`
	Versions     []postgres.EmailTemplateVersion `json:"versions"`
}

// templateDef finds the email named in the URL, or answers 404.
func templateDef(w http.ResponseWriter, r *http.Request) *emailTemplateDef {
	def := emailTemplateByKey[chi.URLParam(r, "key")]
	if def == nil {
		writeErr(w, http.StatusNotFound, "There's no editable email with that name.")
	}
	return def
}

func (s *Server) handleAdminEmailTemplate(w http.ResponseWriter, r *http.Request) {
	def := templateDef(w, r)
	if def == nil {
		return
	}
	versions, err := s.Store.EmailTemplateVersions(r.Context(), def.Key, emailTemplateVersionsShown)
	if err != nil {
		storeErr(w, err)
		return
	}
	var head postgres.EmailTemplateVersion
	if len(versions) > 0 {
		head = versions[0]
	}
	out := adminEmailTemplate{
		adminEmailTemplateRow: templateRow(def, head, len(versions) > 0),
		Placeholders:          append([]copyVar{{"brand", "The app's name", brand.Name}}, def.Vars...),
		Versions:              versions,
	}
	for _, sl := range def.Slots {
		text, edited := head.Blocks[sl.Name]
		if !edited {
			text = sl.Default
		}
		out.Slots = append(out.Slots, adminTemplateSlot{copySlot: sl, Text: text, Edited: edited})
	}
	if previews := def.Preview(defaultCopy{}); len(previews) > 1 {
		for _, p := range previews {
			out.Variants = append(out.Variants, p.Label)
		}
	}
	writeJSON(w, http.StatusOK, out)
}

// writeCopyErr answers a bad copy block with the slot it is about.
func writeCopyErr(w http.ResponseWriter, err error) bool {
	var ce *copyError
	if errors.As(err, &ce) {
		// error names the block, for clients that show only the message.
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": ce.Error(), "code": "invalid_copy", "requestId": w.Header().Get(requestIDHeader), "slot": ce.Slot, "message": ce.Message})
		return true
	}
	return false
}

// draftSource is the copy a preview or test send shows: the blocks sent
// (unsaved edits), or the copy in use when none are sent.
func (s *Server) draftSource(w http.ResponseWriter, r *http.Request, def *emailTemplateDef, blocks map[string]string) (copySource, bool) {
	if blocks == nil {
		heads, err := s.Store.EmailTemplateHeads(r.Context())
		if err != nil {
			storeErr(w, err)
			return nil, false
		}
		return draftCopy{key: def.Key, blocks: heads[def.Key].Blocks}, true
	}
	clean, err := cleanCopyBlocks(def, blocks)
	if err != nil {
		if !writeCopyErr(w, err) {
			writeInternalErr(w, fmt.Errorf("clean copy blocks for %s: %w", def.Key, err), "email template copy")
		}
		return nil, false
	}
	return draftCopy{key: def.Key, blocks: clean}, true
}

func (s *Server) handleAdminEmailTemplatePreview(w http.ResponseWriter, r *http.Request) {
	def := templateDef(w, r)
	if def == nil {
		return
	}
	var in struct {
		Blocks map[string]string `json:"blocks"`
	}
	if !readJSON(w, r, &in) {
		return
	}
	src, ok := s.draftSource(w, r, def, in.Blocks)
	if !ok {
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"previews": previewTemplate(def, src)})
}

// templateActor is who is saving, for the version row.
func (s *Server) templateActor(r *http.Request) (id, email string) {
	c := auth.FromContext(r.Context())
	if c == nil {
		return "", ""
	}
	u, err := s.Store.UserByID(r.Context(), c.Subject)
	if err != nil {
		log.Printf("email template: load editor user=%s for the version row: %v", c.Subject, err)
		return c.Subject, ""
	}
	return c.Subject, u.Email
}

func cleanTemplateNote(note string) string {
	note = strings.TrimSpace(note)
	if r := []rune(note); len(r) > emailTemplateNoteMax {
		note = string(r[:emailTemplateNoteMax])
	}
	return note
}

// saveTemplateVersion stores a new version and answers with the template.
func (s *Server) saveTemplateVersion(w http.ResponseWriter, r *http.Request, def *emailTemplateDef, v postgres.EmailTemplateVersion, base int, audit string, extra map[string]any) {
	prevBlocks := map[string]string{}
	if base > 0 {
		if prev, err := s.Store.EmailTemplateVersionByNumber(r.Context(), def.Key, base); err == nil {
			prevBlocks = prev.Blocks
		}
	}
	v.Key = def.Key
	v.CreatedBy, v.CreatedByEmail = s.templateActor(r)
	saved, err := s.Store.AddEmailTemplateVersion(r.Context(), v, base)
	if errors.Is(err, postgres.ErrEmailTemplateConflict) {
		writeErr(w, http.StatusConflict, "Someone else changed this email since you opened it. Reload to see their version.")
		return
	}
	if err != nil {
		storeErr(w, err)
		return
	}
	liveEmailCopy.invalidate()
	meta := map[string]any{"version": saved.Version, "note": saved.Note, "changed": changedSlots(def, prevBlocks, saved.Blocks)}
	for k, val := range extra {
		meta[k] = val
	}
	s.logAdminAction(r.Context(), audit, "email_template", def.Key, meta)
	s.handleAdminEmailTemplate(w, r)
}

// changedSlots lists each slot whose text in use changed, with the text
// before and after, for the audit log.
func changedSlots(def *emailTemplateDef, before, after map[string]string) []map[string]string {
	var out []map[string]string
	for _, sl := range def.Slots {
		b, ok := before[sl.Name]
		if !ok {
			b = sl.Default
		}
		a, ok := after[sl.Name]
		if !ok {
			a = sl.Default
		}
		if a != b {
			out = append(out, map[string]string{"slot": sl.Name, "before": b, "after": a})
		}
	}
	return out
}

func (s *Server) handleAdminSaveEmailTemplate(w http.ResponseWriter, r *http.Request) {
	def := templateDef(w, r)
	if def == nil {
		return
	}
	var in struct {
		BaseVersion int               `json:"baseVersion"`
		Blocks      map[string]string `json:"blocks"`
		Note        string            `json:"note"`
	}
	if !readJSON(w, r, &in) {
		return
	}
	clean, err := cleanCopyBlocks(def, in.Blocks)
	if err != nil {
		if !writeCopyErr(w, err) {
			writeInternalErr(w, fmt.Errorf("clean copy blocks for %s: %w", def.Key, err), "email template copy")
		}
		return
	}
	// Slots not sent keep the text in use.
	if in.BaseVersion > 0 {
		prev, err := s.Store.EmailTemplateVersionByNumber(r.Context(), def.Key, in.BaseVersion)
		if err != nil && !errors.Is(err, postgres.ErrNotFound) {
			storeErr(w, err)
			return
		}
		for name, text := range prev.Blocks {
			if _, sent := in.Blocks[name]; !sent && def.slot(name) != nil {
				clean[name] = text
			}
		}
	}
	s.saveTemplateVersion(w, r, def, postgres.EmailTemplateVersion{
		Blocks: clean, Action: postgres.EmailTemplateEdit, Note: cleanTemplateNote(in.Note),
	}, in.BaseVersion, "email_template.edit", nil)
}

func (s *Server) handleAdminResetEmailTemplate(w http.ResponseWriter, r *http.Request) {
	def := templateDef(w, r)
	if def == nil {
		return
	}
	var in struct {
		BaseVersion int    `json:"baseVersion"`
		Note        string `json:"note"`
	}
	if !readJSON(w, r, &in) {
		return
	}
	s.saveTemplateVersion(w, r, def, postgres.EmailTemplateVersion{
		Blocks: map[string]string{}, Action: postgres.EmailTemplateReset, Note: cleanTemplateNote(in.Note),
	}, in.BaseVersion, "email_template.reset", nil)
}

func (s *Server) handleAdminRestoreEmailTemplate(w http.ResponseWriter, r *http.Request) {
	def := templateDef(w, r)
	if def == nil {
		return
	}
	var in struct {
		BaseVersion int    `json:"baseVersion"`
		Version     int    `json:"version"`
		Note        string `json:"note"`
	}
	if !readJSON(w, r, &in) {
		return
	}
	old, err := s.Store.EmailTemplateVersionByNumber(r.Context(), def.Key, in.Version)
	if errors.Is(err, postgres.ErrNotFound) {
		writeErr(w, http.StatusNotFound, "That version doesn't exist.")
		return
	}
	if err != nil {
		storeErr(w, err)
		return
	}
	// The code's slots may have changed since: keep only slots it still
	// has, checked as if typed today.
	blocks := map[string]string{}
	for name, text := range old.Blocks {
		if def.slot(name) != nil {
			blocks[name] = text
		}
	}
	clean, err := cleanCopyBlocks(def, blocks)
	if err != nil {
		if !writeCopyErr(w, err) {
			writeInternalErr(w, fmt.Errorf("clean copy blocks for %s: %w", def.Key, err), "email template copy")
		}
		return
	}
	from := old.Version
	s.saveTemplateVersion(w, r, def, postgres.EmailTemplateVersion{
		Blocks: clean, Action: postgres.EmailTemplateRestore, RestoredFrom: &from, Note: cleanTemplateNote(in.Note),
	}, in.BaseVersion, "email_template.restore", map[string]any{"restoredFrom": from})
}

func (s *Server) handleAdminTestEmailTemplate(w http.ResponseWriter, r *http.Request) {
	def := templateDef(w, r)
	if def == nil {
		return
	}
	var in struct {
		Blocks  map[string]string `json:"blocks"`
		Variant int               `json:"variant"`
	}
	if !readJSON(w, r, &in) {
		return
	}
	c := auth.FromContext(r.Context())
	if c == nil {
		writeErr(w, http.StatusForbidden, "You don't have permission to do this.")
		return
	}
	me, err := s.Store.UserByID(r.Context(), c.Subject)
	if err != nil {
		storeErr(w, err)
		return
	}
	if strings.TrimSpace(me.Email) == "" {
		writeErr(w, http.StatusConflict, "Your account has no email address to send the test to.")
		return
	}
	src, ok := s.draftSource(w, r, def, in.Blocks)
	if !ok {
		return
	}
	previews := previewTemplate(def, src)
	if in.Variant < 0 || in.Variant >= len(previews) {
		writeErr(w, http.StatusBadRequest, "Please pick one of this email's versions to send.")
		return
	}
	if s.emailTestLimit != nil && !s.emailTestLimit.allowInc(c.Subject) {
		writeErr(w, http.StatusTooManyRequests, "You've sent a lot of test emails this hour. Please try again later.")
		return
	}
	p := previews[in.Variant]
	err = s.sendEmailNow(r.Context(), outEmail{Key: emailTemplateTest, To: me.Email, ToUserID: me.ID,
		Subject: "[Test] " + p.Subject, HTML: p.HTML})
	switch {
	case errors.Is(err, mail.ErrNotConfigured):
		writeErr(w, http.StatusServiceUnavailable, "No email provider is set up, so nothing was sent. The preview shows what it would look like.")
		return
	case errors.Is(err, errEmailSuppressed):
		writeErr(w, http.StatusConflict, "Your address is on the suppression list, so the test wasn't sent.")
		return
	case err != nil:
		writeUpstreamErr(w, http.StatusBadGateway, fmt.Errorf("send test of %s to user=%s: %w", def.Key, me.ID, err), "email template test", "The test email couldn't be sent. Please try again in a minute.")
		return
	}
	s.logAdminAction(r.Context(), "email_template.test_send", "email_template", def.Key, map[string]any{
		"to": me.Email, "variant": p.Label, "draft": in.Blocks != nil,
	})
	writeJSON(w, http.StatusOK, map[string]string{"sentTo": me.Email})
}
