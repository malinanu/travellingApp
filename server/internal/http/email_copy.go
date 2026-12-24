package httpapi

// Editable copy blocks for the emails (email plan E8).
//
// Each email's layout and logic stay in code; the words around them are
// named slots (subject, heading, paragraphs, button label, small print,
// footer, and variants such as "intro_vendor") with a default in
// email_templates.go. Admins can change a slot's text from the Command
// Center; the text may use the email's placeholders ({business},
// {service}, ...), which are filled with plain text and escaped by the
// layout like everything else. Links, codes and tables are never copy:
// they come from code.
//
// The copy in use is the newest saved version of each email, read from
// Postgres and cached in each process for EMAIL_COPY_CACHE_SECONDS, so the
// API and the worker pick an edit up within that time.

import (
	"context"
	"errors"
	"fmt"
	"log"
	"regexp"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/spotto/server/internal/brand"
	"github.com/spotto/server/internal/store/postgres"
)

// copyVars are the values of a template's placeholders, by name.
type copyVars map[string]string

// copySource gives an email's edited slots (slot -> raw text). Slots it
// doesn't return use the default.
type copySource interface {
	copyBlocks(key string) map[string]string
}

// defaultCopy is the code's own copy, with no edits.
type defaultCopy struct{}

func (defaultCopy) copyBlocks(string) map[string]string { return nil }

// draftCopy shows one email with unsaved blocks (previews, test sends).
type draftCopy struct {
	key    string
	blocks map[string]string
}

func (d draftCopy) copyBlocks(key string) map[string]string {
	if key == d.key {
		return d.blocks
	}
	return nil
}

// emailCopy is one email's copy, ready to fill.
type emailCopy struct {
	def    *emailTemplateDef
	blocks map[string]string
	vars   copyVars
}

// copyOf resolves key's copy from src with vars.
func copyOf(src copySource, key string, vars copyVars) emailCopy {
	def := emailTemplateByKey[key]
	if def == nil {
		log.Printf("email copy: %q has no template definition", key)
	}
	var blocks map[string]string
	if src != nil {
		blocks = src.copyBlocks(key)
	}
	return emailCopy{def: def, blocks: blocks, vars: vars}
}

// raw is the slot's text before placeholders are filled.
func (c emailCopy) raw(slot string) string {
	if t, ok := c.blocks[slot]; ok {
		return t
	}
	if c.def != nil {
		if s := c.def.slot(slot); s != nil {
			return s.Default
		}
	}
	missingCopySlot(c.key(), slot)
	return ""
}

// missingCopySlot reports a builder asking for a slot its definition
// doesn't have (a code mistake); tests make it fail.
var missingCopySlot = func(key, slot string) {
	log.Printf("email copy: %v has no slot %q", key, slot)
}

func (c emailCopy) key() string {
	if c.def == nil {
		return "?"
	}
	return c.def.Key
}

// T is a one-line slot with its placeholders filled.
func (c emailCopy) T(slot string) string { return fillCopy(c.raw(slot), c.vars) }

// P is a paragraph slot: one paragraph per blank-line-separated block.
func (c emailCopy) P(slot string) []string { return copyParagraphs(c.T(slot)) }

func copyParagraphs(text string) []string {
	var out []string
	for _, p := range strings.Split(text, "\n\n") {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}

// placeholderRe matches one {placeholder}.
var placeholderRe = regexp.MustCompile(`\{([a-z][a-z0-9_]*)\}`)

// fillCopy replaces {name} with vars[name] and {brand} with the brand, in
// one pass, so a value that itself looks like a placeholder stays as typed.
func fillCopy(text string, vars copyVars) string {
	if !strings.Contains(text, "{") {
		return text
	}
	return placeholderRe.ReplaceAllStringFunc(text, func(m string) string {
		name := m[1 : len(m)-1]
		if name == "brand" {
			return brand.Name
		}
		if v, ok := vars[name]; ok {
			return v
		}
		return m
	})
}

// ---- validation ----

// Copy limits. They guard the layout, not a product choice.
const (
	copyLineMax      = 200
	copyParagraphMax = 2000
)

// copyError is a problem with one slot, shown next to it in the editor.
type copyError struct {
	Slot    string `json:"slot"`
	Label   string `json:"label"`
	Message string `json:"message"`
}

func (e *copyError) Error() string {
	if e.Label != "" {
		return e.Label + ": " + e.Message
	}
	return e.Slot + ": " + e.Message
}

var linkRe = regexp.MustCompile(`(?i)(https?://|www\.|mailto:)`)

// cleanCopyBlocks validates edited blocks for def and returns only the
// slots that differ from the default (an empty map is the default copy).
func cleanCopyBlocks(def *emailTemplateDef, in map[string]string) (map[string]string, error) {
	out := map[string]string{}
	for name, text := range in {
		s := def.slot(name)
		if s == nil {
			return nil, &copyError{Slot: name, Message: "this email has no such text block"}
		}
		text = strings.TrimSpace(strings.ReplaceAll(text, "\r\n", "\n"))
		if err := checkCopyText(def, s, text); err != nil {
			return nil, err
		}
		if text != s.Default {
			out[name] = text
		}
	}
	return out, nil
}

func checkCopyText(def *emailTemplateDef, s *copySlot, text string) error {
	bad := func(format string, a ...any) error {
		return &copyError{Slot: s.Name, Label: s.Label, Message: fmt.Sprintf(format, a...)}
	}
	if text == "" && s.required() {
		return bad("this can't be empty")
	}
	if !utf8.ValidString(text) {
		return bad("this has characters that can't be sent")
	}
	max := copyLineMax
	if s.Multiline {
		max = copyParagraphMax
	} else if strings.Contains(text, "\n") {
		return bad("keep this on one line")
	}
	if n := utf8.RuneCountInString(text); n > max {
		return bad("keep this under %d characters (it has %d)", max, n)
	}
	if linkRe.MatchString(text) {
		return bad("links come from the system, so they can't be typed here")
	}
	// A subject is built where the email is sent and edited copy is fitted
	// to it afterwards (applySubjectCopy), so it can only use the
	// placeholders its default subject has.
	allowed, list := def.hasVar, def.placeholderList()
	if s.isSubject() {
		allowed, list = subjectVars(s.Default)
	}
	rest := placeholderRe.ReplaceAllStringFunc(text, func(m string) string {
		if allowed(m[1 : len(m)-1]) {
			return ""
		}
		return "\x00" + m
	})
	if i := strings.IndexByte(rest, 0); i >= 0 {
		m := placeholderRe.FindString(rest[i+1:])
		if s.isSubject() {
			return bad("%s can't go in the subject line; the subject can use %s", m, list)
		}
		return bad("%s isn't a placeholder this email has; use one of %s", m, list)
	}
	if strings.ContainsAny(rest, "{}") {
		return bad("curly brackets are only for placeholders like {brand}")
	}
	return nil
}

// ---- subjects ----

// subjectVars is which placeholders a subject slot may use: {brand} and the
// ones in its default text.
func subjectVars(def string) (func(string) bool, string) {
	names := map[string]bool{"brand": true}
	list := []string{"{brand}"}
	for _, m := range placeholderRe.FindAllStringSubmatch(def, -1) {
		if !names[m[1]] {
			names[m[1]] = true
			list = append(list, m[0])
		}
	}
	return func(n string) bool { return names[n] }, strings.Join(list, ", ")
}

// Subjects are built where each email is sent. applySubjectCopy swaps in
// an edited subject: it reads the placeholder values back out of the
// default subject the code built, then fills the edited text with them.
// A subject that doesn't match its default (the code changed) is kept.
func applySubjectCopy(src copySource, key, subject string) string {
	def := emailTemplateByKey[key]
	if def == nil || src == nil {
		return subject
	}
	blocks := src.copyBlocks(key)
	if len(blocks) == 0 {
		return subject
	}
	for i := range def.Slots {
		s := &def.Slots[i]
		edited, ok := blocks[s.Name]
		if !ok || !s.isSubject() {
			continue
		}
		if vars, ok := matchCopy(s.Default, subject); ok {
			return fillCopy(edited, vars)
		}
	}
	return subject
}

var copyPatterns sync.Map // default text -> *regexp.Regexp

// matchCopy reads placeholder values out of text built from pattern.
func matchCopy(pattern, text string) (copyVars, bool) {
	pattern = strings.ReplaceAll(pattern, "{brand}", brand.Name)
	var re *regexp.Regexp
	if v, ok := copyPatterns.Load(pattern); ok {
		re = v.(*regexp.Regexp)
	} else {
		var b strings.Builder
		b.WriteString(`(?s)^`)
		last := 0
		for _, loc := range placeholderRe.FindAllStringIndex(pattern, -1) {
			b.WriteString(regexp.QuoteMeta(pattern[last:loc[0]]))
			b.WriteString(`(.*?)`)
			last = loc[1]
		}
		b.WriteString(regexp.QuoteMeta(pattern[last:]))
		b.WriteString(`$`)
		re = regexp.MustCompile(b.String())
		copyPatterns.Store(pattern, re)
	}
	m := re.FindStringSubmatch(text)
	if m == nil {
		return nil, false
	}
	vars := copyVars{}
	for i, name := range placeholderRe.FindAllStringSubmatch(pattern, -1) {
		if _, seen := vars[name[1]]; !seen {
			vars[name[1]] = m[i+1]
		}
	}
	// A placeholder used twice must have read the same value both times.
	if fillCopy(pattern, vars) != text {
		return nil, false
	}
	return vars, true
}

// ---- the copy in use ----

// emailCopyCache is the saved copy, loaded from Postgres and kept for ttl.
// On a load error it keeps serving what it had (or the defaults), so a
// database blip never stops an email.
type emailCopyCache struct {
	mu       sync.Mutex
	load     func(ctx context.Context) (map[string]map[string]string, error)
	ttl      time.Duration
	data     map[string]map[string]string
	loadedAt time.Time
}

// liveEmailCopy is the copy every email is sent with. New wires it to the
// store; tests and tools without a store get the defaults.
var liveEmailCopy = &emailCopyCache{}

// emailCopyLoadTimeout bounds one reload so a slow database can't hold up
// emails for long.
const emailCopyLoadTimeout = 2 * time.Second

func (c *emailCopyCache) use(st *postgres.Store, ttl time.Duration) {
	if ttl <= 0 {
		ttl = time.Minute
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.ttl, c.data, c.loadedAt = ttl, nil, time.Time{}
	if st == nil || st.Pool == nil {
		c.load = nil
		return
	}
	c.load = func(ctx context.Context) (map[string]map[string]string, error) {
		heads, err := st.EmailTemplateHeads(ctx)
		if err != nil {
			return nil, err
		}
		out := make(map[string]map[string]string, len(heads))
		for k, v := range heads {
			if len(v.Blocks) > 0 {
				out[k] = v.Blocks
			}
		}
		return out, nil
	}
}

func (c *emailCopyCache) copyBlocks(key string) map[string]string {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.load != nil && time.Since(c.loadedAt) >= c.ttl {
		ctx, cancel := context.WithTimeout(context.Background(), emailCopyLoadTimeout)
		data, err := c.load(ctx)
		cancel()
		if err != nil && !errors.Is(err, context.Canceled) {
			log.Printf("email copy: load: %v (keeping the copy loaded before)", err)
		} else if err == nil {
			c.data = data
		}
		c.loadedAt = time.Now()
	}
	return c.data[key]
}

// invalidate makes the next email reload the copy (after a save here;
// other processes catch up within their ttl).
func (c *emailCopyCache) invalidate() {
	c.mu.Lock()
	c.loadedAt = time.Time{}
	c.mu.Unlock()
}
