package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/spotto/server/internal/brand"
)

// failOnMissingSlot makes a builder asking for a slot its definition lacks
// fail the test.
func failOnMissingSlot(t *testing.T) {
	t.Helper()
	prev := missingCopySlot
	missingCopySlot = func(key, slot string) { t.Errorf("%s: builder asks for slot %q, which isn't defined", key, slot) }
	t.Cleanup(func() { missingCopySlot = prev })
}

// Every definition is sound: a known catalogue key, unique slots, defaults
// that pass the same checks an admin's edit does, and previews that render.
func TestEmailTemplateDefinitions(t *testing.T) {
	failOnMissingSlot(t)
	seen := map[string]bool{}
	for _, def := range emailTemplates {
		if seen[def.Key] {
			t.Errorf("%s defined twice", def.Key)
		}
		seen[def.Key] = true
		if _, ok := emailCatalogByKey[def.Key]; !ok {
			t.Errorf("%s isn't in the email catalogue", def.Key)
		}
		slots := map[string]bool{}
		for i := range def.Slots {
			s := &def.Slots[i]
			if slots[s.Name] {
				t.Errorf("%s: slot %s defined twice", def.Key, s.Name)
			}
			slots[s.Name] = true
			if s.Label == "" {
				t.Errorf("%s: slot %s has no label", def.Key, s.Name)
			}
			if err := checkCopyText(def, s, s.Default); err != nil {
				t.Errorf("%s: default of %s fails its own checks: %v", def.Key, s.Name, err)
			}
		}
		previews := previewTemplate(def, defaultCopy{})
		if len(previews) == 0 {
			t.Errorf("%s: no preview", def.Key)
		}
		for _, p := range previews {
			if p.Subject == "" || !strings.Contains(p.HTML, "<html") || p.Text == "" {
				t.Errorf("%s %q: empty preview part", def.Key, p.Label)
			}
			if strings.Contains(p.Subject, "{") || strings.Contains(p.Text, "{") {
				t.Errorf("%s %q: an unfilled placeholder shows: %q", def.Key, p.Label, p.Subject)
			}
		}
	}
}

// An edit to any slot shows up in at least one look of its email: no slot
// is defined but never used.
func TestEveryEmailSlotIsUsed(t *testing.T) {
	failOnMissingSlot(t)
	for _, def := range emailTemplates {
		blocks := map[string]string{}
		for i, s := range def.Slots {
			blocks[s.Name] = fmt.Sprintf("Edited%sMarker%d", strings.ReplaceAll(s.Name, "_", ""), i)
		}
		previews := previewTemplate(def, draftCopy{key: def.Key, blocks: blocks})
		for _, s := range def.Slots {
			found := false
			for _, p := range previews {
				if strings.Contains(p.HTML, blocks[s.Name]) || strings.Contains(p.Subject, blocks[s.Name]) {
					found = true
				}
			}
			if !found {
				t.Errorf("%s: an edit to slot %s shows nowhere", def.Key, s.Name)
			}
		}
		// The draft belongs to this email only.
		for _, other := range emailTemplates {
			if other.Key == def.Key {
				continue
			}
			for _, p := range previewTemplate(other, draftCopy{key: def.Key, blocks: blocks}) {
				if strings.Contains(p.HTML, "Marker") {
					t.Errorf("%s's draft leaked into %s", def.Key, other.Key)
				}
			}
			break
		}
	}
}

// The subject the code builds at send time picks up an edited subject,
// with the placeholder values read back out of the default.
func TestApplySubjectCopyEveryEmail(t *testing.T) {
	for _, def := range emailTemplates {
		vars := def.sampleVars()
		for _, s := range def.Slots {
			if !s.isSubject() {
				continue
			}
			built := fillCopy(s.Default, vars)
			_, list := subjectVars(s.Default)
			edited := "Edited: " + strings.ReplaceAll(list, ", ", " / ")
			got := applySubjectCopy(draftCopy{key: def.Key, blocks: map[string]string{s.Name: edited}}, def.Key, built)
			if want := fillCopy(edited, vars); got != want {
				t.Errorf("%s %s: got %q, want %q", def.Key, s.Name, got, want)
			}
			if got := applySubjectCopy(defaultCopy{}, def.Key, built); got != built {
				t.Errorf("%s: no edit changed the subject to %q", def.Key, got)
			}
		}
	}
	// A subject that no longer matches its default (code changed) is kept.
	src := draftCopy{key: emailPasswordReset, blocks: map[string]string{"subject": "New words"}}
	if got := applySubjectCopy(src, emailPasswordReset, "Something else entirely"); got != "Something else entirely" {
		t.Errorf("unmatched subject replaced: %q", got)
	}
	// Keys with no definition pass through.
	if got := applySubjectCopy(src, emailTemplateTest, "[Test] x"); got != "[Test] x" {
		t.Errorf("test-send subject changed: %q", got)
	}
}

func TestMatchCopy(t *testing.T) {
	vars, ok := matchCopy("[{brand}] {a} and {b}", "["+brand.Name+"] one: two and three")
	if !ok || vars["a"] != "one: two" || vars["b"] != "three" {
		t.Fatalf("got %v %v", vars, ok)
	}
	if _, ok := matchCopy("{a} then {a}", "x then y"); ok {
		t.Error("a placeholder used twice with two values matched")
	}
	if _, ok := matchCopy("Hello {a}.", "Goodbye x."); ok {
		t.Error("different text matched")
	}
}

func TestFillCopy(t *testing.T) {
	got := fillCopy("{brand}: {business} by {who} {unknown}", copyVars{"business": "{who}", "who": "Ama"})
	want := brand.Name + ": {who} by Ama {unknown}"
	if got != want {
		t.Errorf("got %q, want %q", got, want)
	}
	if p := copyParagraphs("one\n\n\n two \n\n"); len(p) != 2 || p[1] != "two" {
		t.Errorf("paragraphs: %q", p)
	}
}

func TestCleanCopyBlocks(t *testing.T) {
	def := emailTemplateByKey[emailVendorApproved]
	reminder := emailTemplateByKey[emailBookingReminder]
	cases := []struct {
		name   string
		def    *emailTemplateDef
		in     map[string]string
		slot   string // slot of the expected error; "" for none
		want   map[string]string
		errHas string
	}{
		{name: "an edit is kept, trimmed, with Windows line ends fixed", def: def,
			in:   map[string]string{"intro": "  Hello {business}.\r\n\r\nWelcome to {brand}. "},
			want: map[string]string{"intro": "Hello {business}.\n\nWelcome to {brand}."}},
		{name: "text equal to the default is dropped", def: def,
			in: map[string]string{"title": "You're approved!"}, want: map[string]string{}},
		{name: "unknown slot", def: def, in: map[string]string{"nope": "x"}, slot: "nope"},
		{name: "required slot empty", def: def, in: map[string]string{"subject": "  "}, slot: "subject", errHas: "empty"},
		{name: "optional slot may be emptied", def: def, in: map[string]string{"note": ""}, want: map[string]string{"note": ""}},
		{name: "links can't be typed", def: def, in: map[string]string{"intro": "See https://evil.example"}, slot: "intro", errHas: "links"},
		{name: "www links neither", def: def, in: map[string]string{"note": "Go to www.example.com"}, slot: "note", errHas: "links"},
		{name: "unknown placeholder", def: def, in: map[string]string{"intro": "Hi {name}"}, slot: "intro", errHas: "{business}"},
		{name: "stray bracket", def: def, in: map[string]string{"intro": "Hi {Business}"}, slot: "intro", errHas: "curly"},
		{name: "one-line slot gets a new line", def: def, in: map[string]string{"title": "a\nb"}, slot: "title", errHas: "one line"},
		{name: "too long", def: def, in: map[string]string{"title": strings.Repeat("a", copyLineMax+1)}, slot: "title", errHas: "under"},
		{name: "subject can't use a placeholder its default lacks", def: reminder,
			in: map[string]string{"subject": "{service} on {when}"}, slot: "subject", errHas: "subject line"},
		{name: "body may use any of the email's placeholders", def: reminder,
			in: map[string]string{"preheader": "{service} at {when}"}, want: map[string]string{"preheader": "{service} at {when}"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, err := cleanCopyBlocks(c.def, c.in)
			if c.slot != "" {
				var ce *copyError
				if !errors.As(err, &ce) || ce.Slot != c.slot || !strings.Contains(ce.Message, c.errHas) {
					t.Fatalf("got error %v, want one on %s containing %q", err, c.slot, c.errHas)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if fmt.Sprint(got) != fmt.Sprint(c.want) {
				t.Errorf("got %v, want %v", got, c.want)
			}
		})
	}
}

func TestEditedCopyReachesTheRealEmail(t *testing.T) {
	prev := liveEmailCopy
	t.Cleanup(func() { liveEmailCopy = prev })
	liveEmailCopy = &emailCopyCache{ttl: time.Hour, load: func(context.Context) (map[string]map[string]string, error) {
		return map[string]map[string]string{emailPasswordReset: {
			"title": "Choose a new {brand} password", "button": "Pick a password",
			"subject": "{brand}: password reset",
		}}, nil
	}}
	html := resetEmailHTML("https://example.com/r")
	for _, want := range []string{"Choose a new " + brand.Name + " password", "Pick a password", "https://example.com/r", "This link expires in 1 hour"} {
		if !strings.Contains(html, want) {
			t.Errorf("reset email lacks %q", want)
		}
	}
	rec := outEmail{Key: emailPasswordReset, To: "a@example.com", Subject: "Reset your " + brand.Name + " password", HTML: html}.record()
	if rec.Subject != brand.Name+": password reset" {
		t.Errorf("subject = %q", rec.Subject)
	}
}

func TestEmailCopyCache(t *testing.T) {
	calls := 0
	var fail bool
	c := &emailCopyCache{ttl: time.Hour, load: func(context.Context) (map[string]map[string]string, error) {
		calls++
		if fail {
			return nil, errors.New("db down")
		}
		return map[string]map[string]string{"k": {"title": fmt.Sprint("v", calls)}}, nil
	}}
	if got := c.copyBlocks("k")["title"]; got != "v1" {
		t.Fatalf("first load: %q", got)
	}
	c.copyBlocks("k")
	if calls != 1 {
		t.Errorf("reloaded within ttl (%d loads)", calls)
	}
	c.invalidate()
	if got := c.copyBlocks("k")["title"]; got != "v2" {
		t.Errorf("after invalidate: %q", got)
	}
	fail = true
	c.invalidate()
	if got := c.copyBlocks("k")["title"]; got != "v2" {
		t.Errorf("a failed load dropped the copy: %q", got)
	}
	if c.copyBlocks("other") != nil {
		t.Error("unknown key has blocks")
	}
	// No store: defaults.
	var none emailCopyCache
	none.use(nil, 0)
	if none.copyBlocks("k") != nil || none.ttl != time.Minute {
		t.Error("cache without a store isn't the default copy")
	}
}

func TestChangedSlots(t *testing.T) {
	def := emailTemplateByKey[emailPasswordReset]
	got := changedSlots(def, map[string]string{"title": "Old", "note": "Same"}, map[string]string{"note": "Same", "button": "Go"})
	if len(got) != 2 || got[0]["slot"] != "title" || got[0]["after"] != "Reset your password" || got[1]["slot"] != "button" || got[1]["before"] != "Set a new password" {
		t.Errorf("got %v", got)
	}
}

func previewRequest(key, body string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(http.MethodPost, "/admin/email-templates/"+key+"/preview", strings.NewReader(body))
	r.Header.Set("Content-Type", "application/json")
	rctx := chi.NewRouteContext()
	rctx.URLParams.Add("key", key)
	r = r.WithContext(context.WithValue(r.Context(), chi.RouteCtxKey, rctx))
	w := httptest.NewRecorder()
	(&Server{}).handleAdminEmailTemplatePreview(w, r)
	return w
}

func TestAdminEmailTemplatePreview(t *testing.T) {
	w := previewRequest(emailBookingCancelled, `{"blocks":{"intro_vendor":"So sorry, {service} closed today."}}`)
	if w.Code != http.StatusOK {
		t.Fatalf("status %d: %s", w.Code, w.Body)
	}
	var out struct {
		Previews []renderedPreview `json:"previews"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil || len(out.Previews) != 3 {
		t.Fatalf("previews: %v %d", err, len(out.Previews))
	}
	if !strings.Contains(out.Previews[1].HTML, "So sorry, "+sampleService+" closed today.") || strings.Contains(out.Previews[0].HTML, "So sorry") {
		t.Error("the edit didn't show in the business-cancelled look only")
	}

	w = previewRequest(emailBookingCancelled, `{"blocks":{"title":"Visit https://x.example"}}`)
	var bad map[string]string
	_ = json.Unmarshal(w.Body.Bytes(), &bad)
	if w.Code != http.StatusBadRequest || bad["slot"] != "title" || !strings.HasPrefix(bad["error"], "Heading: ") {
		t.Errorf("bad copy: %d %v", w.Code, bad)
	}

	if w := previewRequest("no.such.email", `{"blocks":{}}`); w.Code != http.StatusNotFound {
		t.Errorf("unknown email: %d", w.Code)
	}
}
