package httpapi

// Email automation switches and timings (email plan E9).
//
// Every catalogue email can be turned off from the admin panel's Email
// automations page, except security email (reset links, sign-in changes,
// setup links), which people need to get into their accounts. Scheduled
// emails also have timings there (how long before a booking the reminder
// goes, when the weekly report goes), and a quiet-hours window holds
// non-urgent (notification) email until the morning.
//
// Nothing here is read when an email is queued: the email worker reads the
// switch and quiet hours when it is about to send (applyEmailAutomation),
// and each scheduler reads its timings on every pass. Settings are cached
// in Redis for emailAutomationCacheTTL and read from Postgres when Redis
// fails; if Postgres fails too, the code defaults apply, so email keeps
// going out.

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"math/rand/v2"
	"net/http"
	"sort"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/riverqueue/river"

	"github.com/spotto/server/internal/auth"
	"github.com/spotto/server/internal/cache"
	"github.com/spotto/server/internal/domain"
	"github.com/spotto/server/internal/rkeys"
	"github.com/spotto/server/internal/store/postgres"
)

const (
	PermEmailAutomationView   = "email_automation.view"
	PermEmailAutomationManage = "email_automation.manage"

	// A saved change reaches the API and the worker within this long, even
	// when a process can't see the other's cache delete (no shared Redis).
	emailAutomationCacheTTL = 60 * time.Second

	// emailQuietHoursKey is the settings row for quiet hours. Catalogue
	// keys all contain a dot, so it can't clash with one.
	emailQuietHoursKey = "quiet_hours"

	// Emails held by quiet hours are spread over this long after the
	// window ends, so they don't all hit the provider in the same second.
	emailQuietHoursSpread = 15 * time.Minute

	emailSkippedOffDetail = "turned off on the Email automations page"
)

func emailAutomationCacheKey() string { return rkeys.K("email", "automation") }

// Timing units, which the admin page uses to pick an input.
const (
	timingHours   = "hours"   // a number of hours
	timingHour    = "hour"    // an hour of the day, 0-23, Colombo time
	timingWeekday = "weekday" // 1 = Monday ... 7 = Sunday
)

// emailTimingDef is one adjustable timing of an email.
type emailTimingDef struct {
	Name    string `json:"name"`
	Label   string `json:"label"`
	Help    string `json:"help"`
	Unit    string `json:"unit"`
	Default int    `json:"default"`
	Min     int    `json:"min"`
	Max     int    `json:"max"`
}

// Timing names.
const (
	timingHoursBefore = "hours_before"
	timingSendWeekday = "send_weekday"
	timingSendHour    = "send_hour"
	timingStartHour   = "start_hour"
	timingEndHour     = "end_hour"
)

// emailTimingDefs lists the timings of each email that has any. An email
// added later with its own timing (a review request delay, a digest hour)
// adds its entry here and reads it with emailTiming.
var emailTimingDefs = map[string][]emailTimingDef{
	emailBookingReminder: {{
		Name: timingHoursBefore, Label: "Hours before the booking starts", Unit: timingHours,
		Help:    "A confirmed booking gets its reminder once it is this close. Bookings made later than this get it within the hour.",
		Default: int(defaultBookingReminderWindow / time.Hour), Min: 1, Max: 168,
	}},
	emailVendorWeeklyReport: {
		{Name: timingSendWeekday, Label: "Send on", Unit: timingWeekday,
			Help:    "The report covers the last full Monday-Sunday week and goes out on this day.",
			Default: 1, Min: 1, Max: 7},
		{Name: timingSendHour, Label: "Send from", Unit: timingHour,
			Help:    "Colombo time. Reports start going out at this hour.",
			Default: defaultVendorReportSendHour, Min: 0, Max: 23},
	},
}

// emailQuietHoursDefs are the quiet-hours window's timings.
var emailQuietHoursDefs = []emailTimingDef{
	{Name: timingStartHour, Label: "From", Unit: timingHour, Help: "Colombo time.", Default: 21, Min: 0, Max: 23},
	{Name: timingEndHour, Label: "Until", Unit: timingHour, Help: "Colombo time. Held email goes out from this hour.", Default: 7, Min: 0, Max: 23},
}

// emailCanTurnOff reports whether an admin may switch an email off.
// Security email can't be: people need it to sign in or set a password.
func emailCanTurnOff(key string) bool {
	k, ok := emailCatalogByKey[key]
	return ok && k.Category != postgres.EmailSecurity
}

// emailQuietable reports whether quiet hours hold email of this category.
// Security and transactional email (bookings, billing, support) are
// expected straight away, so only optional email waits.
func emailQuietable(category string) bool {
	return category != postgres.EmailSecurity && category != postgres.EmailTransactional
}

// emailAutomationState is every saved setting, keyed by email key.
type emailAutomationState struct {
	rows map[string]postgres.EmailAutomationSetting
}

func newEmailAutomationState(rows []postgres.EmailAutomationSetting) emailAutomationState {
	st := emailAutomationState{rows: make(map[string]postgres.EmailAutomationSetting, len(rows))}
	for _, r := range rows {
		st.rows[r.Key] = r
	}
	return st
}

// enabled reports whether an email may be sent. Security email always may;
// anything else is on unless an admin turned it off.
func (st emailAutomationState) enabled(key string) bool {
	if !emailCanTurnOff(key) {
		return true
	}
	if r, ok := st.rows[key]; ok {
		return r.Enabled
	}
	return true
}

// resolveTiming is the saved value when it's within the allowed range,
// otherwise the default.
func resolveTiming(row postgres.EmailAutomationSetting, found bool, d emailTimingDef) int {
	if found {
		if v, ok := row.Timings[d.Name]; ok && v >= d.Min && v <= d.Max {
			return v
		}
	}
	return d.Default
}

func findTimingDef(defs []emailTimingDef, name string) (emailTimingDef, bool) {
	for _, d := range defs {
		if d.Name == name {
			return d, true
		}
	}
	return emailTimingDef{}, false
}

// timing returns an email's timing. Asking for one that isn't defined is a
// programming error; it logs and returns 0.
func (st emailAutomationState) timing(key, name string) int {
	d, ok := findTimingDef(emailTimingDefs[key], name)
	if !ok {
		log.Printf("email automation: %s has no timing %q", key, name)
		return 0
	}
	r, found := st.rows[key]
	return resolveTiming(r, found, d)
}

// emailQuietHours is the resolved quiet-hours window.
type emailQuietHours struct {
	Enabled   bool `json:"enabled"`
	StartHour int  `json:"startHour"`
	EndHour   int  `json:"endHour"`
}

func (st emailAutomationState) quietHours() emailQuietHours {
	r, found := st.rows[emailQuietHoursKey]
	start, _ := findTimingDef(emailQuietHoursDefs, timingStartHour)
	end, _ := findTimingDef(emailQuietHoursDefs, timingEndHour)
	q := emailQuietHours{
		Enabled:   found && r.Enabled,
		StartHour: resolveTiming(r, found, start),
		EndHour:   resolveTiming(r, found, end),
	}
	if q.StartHour == q.EndHour {
		q.Enabled = false // an empty window holds nothing
	}
	return q
}

// holdFor is how long to wait before sending at now: zero outside the
// window, otherwise the time until it ends (Colombo time). The window may
// run over midnight (21 to 7).
func (q emailQuietHours) holdFor(now time.Time) time.Duration {
	if !q.Enabled || q.StartHour == q.EndHour {
		return 0
	}
	t := now.In(domain.ColomboTZ)
	h := t.Hour()
	var inside bool
	if q.StartHour < q.EndHour {
		inside = h >= q.StartHour && h < q.EndHour
	} else {
		inside = h >= q.StartHour || h < q.EndHour
	}
	if !inside {
		return 0
	}
	end := time.Date(t.Year(), t.Month(), t.Day(), q.EndHour, 0, 0, 0, domain.ColomboTZ)
	if !end.After(t) {
		end = end.AddDate(0, 0, 1)
	}
	return end.Sub(t)
}

// emailAutomation loads the settings: Redis first, then Postgres, then
// the code defaults (an empty state) if both fail.
func (s *Server) emailAutomation(ctx context.Context) emailAutomationState {
	if s.Cache != nil {
		if raw, ok, err := s.Cache.Get(ctx, emailAutomationCacheKey()); err == nil && ok {
			var rows []postgres.EmailAutomationSetting
			if json.Unmarshal(raw, &rows) == nil {
				return newEmailAutomationState(rows)
			}
		}
	}
	if s.Store == nil {
		return newEmailAutomationState(nil)
	}
	rows, err := s.Store.ListEmailAutomationSettings(ctx)
	if err != nil {
		log.Printf("email automation: load settings, using defaults: %v", err)
		return newEmailAutomationState(nil)
	}
	if s.Cache != nil {
		if raw, err := json.Marshal(rows); err == nil {
			_ = s.Cache.Set(ctx, emailAutomationCacheKey(), raw, cache.TTLWithJitter(emailAutomationCacheTTL, 0.15))
		}
	}
	return newEmailAutomationState(rows)
}

// emailEnabled reports whether an email is switched on now.
func (s *Server) emailEnabled(ctx context.Context, key string) bool {
	return s.emailAutomation(ctx).enabled(key)
}

// emailTiming returns an email's timing as set now.
func (s *Server) emailTiming(ctx context.Context, key, name string) int {
	return s.emailAutomation(ctx).timing(key, name)
}

func (s *Server) invalidateEmailAutomation(ctx context.Context) {
	if s.Cache != nil {
		if err := s.Cache.Del(ctx, emailAutomationCacheKey()); err != nil {
			log.Printf("email automation: clear settings cache (old settings may apply until it expires): %v", err)
		}
	}
}

// applyEmailAutomation runs in the email worker just before a send. done
// is true when the email must not go now: it was switched off (recorded as
// skipped) or quiet hours hold it (the job is snoozed to the window's end,
// which doesn't use up a retry). The caller returns err as is.
func (s *Server) applyEmailAutomation(ctx context.Context, m postgres.EmailMessage, now time.Time) (done bool, err error) {
	st := s.emailAutomation(ctx)
	if !st.enabled(m.Key) {
		return true, s.Store.MarkEmailNotSent(ctx, m.ID, postgres.EmailSkipped, emailSkippedOffDetail)
	}
	if emailQuietable(m.Category) {
		if d := st.quietHours().holdFor(now); d > 0 {
			return true, river.JobSnooze(d + rand.N(emailQuietHoursSpread))
		}
	}
	return false, nil
}

// ---- admin API ----

type emailTimingView struct {
	emailTimingDef
	Value int `json:"value"`
}

type emailAutomationView struct {
	Key       string            `json:"key"`
	Category  string            `json:"category"`
	Audience  string            `json:"audience"`
	About     string            `json:"about"`
	Enabled   bool              `json:"enabled"`
	CanOff    bool              `json:"canTurnOff"`
	Quietable bool              `json:"quietHoursApply"`
	Timings   []emailTimingView `json:"timings"`
	// Changed is true once an admin has saved this email.
	Changed   bool       `json:"changed"`
	UpdatedBy string     `json:"updatedBy,omitempty"`
	UpdatedAt *time.Time `json:"updatedAt,omitempty"`
}

type emailQuietHoursView struct {
	emailQuietHours
	Timings   []emailTimingView `json:"timings"`
	UpdatedBy string            `json:"updatedBy,omitempty"`
	UpdatedAt *time.Time        `json:"updatedAt,omitempty"`
}

type emailAutomationsResponse struct {
	Emails     []emailAutomationView `json:"emails"`
	QuietHours emailQuietHoursView   `json:"quietHours"`
}

func timingViews(defs []emailTimingDef, row postgres.EmailAutomationSetting, found bool) []emailTimingView {
	out := make([]emailTimingView, 0, len(defs))
	for _, d := range defs {
		out = append(out, emailTimingView{emailTimingDef: d, Value: resolveTiming(row, found, d)})
	}
	return out
}

func (st emailAutomationState) view(k emailKind) emailAutomationView {
	r, found := st.rows[k.Key]
	v := emailAutomationView{
		Key: k.Key, Category: k.Category, Audience: k.Audience, About: k.About,
		Enabled: st.enabled(k.Key), CanOff: emailCanTurnOff(k.Key), Quietable: emailQuietable(k.Category),
		Timings: timingViews(emailTimingDefs[k.Key], r, found),
	}
	if found {
		at := r.UpdatedAt
		v.Changed, v.UpdatedBy, v.UpdatedAt = true, r.UpdatedBy, &at
	}
	return v
}

func (st emailAutomationState) quietView() emailQuietHoursView {
	r, found := st.rows[emailQuietHoursKey]
	v := emailQuietHoursView{emailQuietHours: st.quietHours(), Timings: timingViews(emailQuietHoursDefs, r, found)}
	if found {
		at := r.UpdatedAt
		v.UpdatedBy, v.UpdatedAt = r.UpdatedBy, &at
	}
	return v
}

// loadEmailAutomationFresh reads the settings from Postgres, skipping the
// cache, so the admin page always shows what's saved.
func (s *Server) loadEmailAutomationFresh(ctx context.Context) (emailAutomationState, error) {
	rows, err := s.Store.ListEmailAutomationSettings(ctx)
	if err != nil {
		return emailAutomationState{}, err
	}
	return newEmailAutomationState(rows), nil
}

func (st emailAutomationState) response() emailAutomationsResponse {
	resp := emailAutomationsResponse{Emails: make([]emailAutomationView, 0, len(emailCatalog)), QuietHours: st.quietView()}
	for _, k := range emailCatalog {
		resp.Emails = append(resp.Emails, st.view(k))
	}
	// By audience, then key, so the page can group them and the order
	// stays put.
	sort.SliceStable(resp.Emails, func(i, j int) bool {
		a, b := resp.Emails[i], resp.Emails[j]
		if a.Audience != b.Audience {
			return a.Audience < b.Audience
		}
		return a.Key < b.Key
	})
	return resp
}

func (s *Server) handleAdminEmailAutomations(w http.ResponseWriter, r *http.Request) {
	st, err := s.loadEmailAutomationFresh(r.Context())
	if err != nil {
		storeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, st.response())
}

// emailAutomationInput is what the page sends for one email. A missing
// enabled keeps the current switch; timings may name only some timings.
type emailAutomationInput struct {
	Enabled *bool          `json:"enabled"`
	Timings map[string]int `json:"timings"`
}

// mergeTimings applies the posted values over the current ones, checking
// each against its definition. It returns a message for the admin when a
// value is unknown or out of range.
func mergeTimings(defs []emailTimingDef, current []emailTimingView, in map[string]int) (map[string]int, string) {
	out := make(map[string]int, len(current))
	for _, c := range current {
		out[c.Name] = c.Value
	}
	names := make([]string, 0, len(in))
	for n := range in {
		names = append(names, n)
	}
	sort.Strings(names)
	for _, n := range names {
		d, ok := findTimingDef(defs, n)
		if !ok {
			return nil, fmt.Sprintf("This email has no timing called %q.", n)
		}
		v := in[n]
		if v < d.Min || v > d.Max {
			return nil, fmt.Sprintf("%s must be between %d and %d.", d.Label, d.Min, d.Max)
		}
		out[n] = v
	}
	return out, ""
}

func (s *Server) adminEmailFromContext(ctx context.Context) string {
	if c := auth.FromContext(ctx); c != nil {
		if u, err := s.Store.UserByID(ctx, c.Subject); err == nil {
			return u.Email
		}
	}
	return ""
}

func (s *Server) handleAdminUpdateEmailAutomation(w http.ResponseWriter, r *http.Request) {
	key := chi.URLParam(r, "key")
	kind, ok := emailCatalogByKey[key]
	if !ok {
		writeErr(w, http.StatusNotFound, "There is no email called "+key+".")
		return
	}
	var in emailAutomationInput
	if !readJSON(w, r, &in) {
		return
	}
	st, err := s.loadEmailAutomationFresh(r.Context())
	if err != nil {
		storeErr(w, err)
		return
	}
	before := st.view(kind)
	enabled := before.Enabled
	if in.Enabled != nil {
		enabled = *in.Enabled
	}
	if !enabled && !emailCanTurnOff(key) {
		writeErr(w, http.StatusBadRequest, "Security emails can't be turned off: people need them to sign in or set a password.")
		return
	}
	timings, msg := mergeTimings(emailTimingDefs[key], before.Timings, in.Timings)
	if msg != "" {
		writeErr(w, http.StatusBadRequest, msg)
		return
	}
	saved, err := s.Store.SaveEmailAutomationSetting(r.Context(), postgres.EmailAutomationSetting{
		Key: key, Enabled: enabled, Timings: timings, UpdatedBy: s.adminEmailFromContext(r.Context()),
	})
	if err != nil {
		storeErr(w, err)
		return
	}
	s.invalidateEmailAutomation(r.Context())
	st.rows[key] = saved
	after := st.view(kind)
	s.logAdminAction(r.Context(), "email_automation.update", "email_automation", key, map[string]any{
		"before": map[string]any{"enabled": before.Enabled, "timings": timingValues(before.Timings)},
		"after":  map[string]any{"enabled": after.Enabled, "timings": timingValues(after.Timings)},
	})
	writeJSON(w, http.StatusOK, after)
}

func timingValues(ts []emailTimingView) map[string]int {
	out := make(map[string]int, len(ts))
	for _, t := range ts {
		out[t.Name] = t.Value
	}
	return out
}

type emailQuietHoursInput struct {
	Enabled   bool `json:"enabled"`
	StartHour int  `json:"startHour"`
	EndHour   int  `json:"endHour"`
}

func (s *Server) handleAdminUpdateEmailQuietHours(w http.ResponseWriter, r *http.Request) {
	var in emailQuietHoursInput
	if !readJSON(w, r, &in) {
		return
	}
	timings, msg := mergeTimings(emailQuietHoursDefs, nil, map[string]int{timingStartHour: in.StartHour, timingEndHour: in.EndHour})
	if msg != "" {
		writeErr(w, http.StatusBadRequest, msg)
		return
	}
	if in.Enabled && in.StartHour == in.EndHour {
		writeErr(w, http.StatusBadRequest, "Quiet hours need different start and end hours.")
		return
	}
	st, err := s.loadEmailAutomationFresh(r.Context())
	if err != nil {
		storeErr(w, err)
		return
	}
	before := st.quietHours()
	saved, err := s.Store.SaveEmailAutomationSetting(r.Context(), postgres.EmailAutomationSetting{
		Key: emailQuietHoursKey, Enabled: in.Enabled, Timings: timings, UpdatedBy: s.adminEmailFromContext(r.Context()),
	})
	if err != nil {
		storeErr(w, err)
		return
	}
	s.invalidateEmailAutomation(r.Context())
	st.rows[emailQuietHoursKey] = saved
	after := st.quietView()
	s.logAdminAction(r.Context(), "email_automation.quiet_hours", "email_automation", emailQuietHoursKey,
		map[string]any{"before": before, "after": after.emailQuietHours})
	writeJSON(w, http.StatusOK, after)
}

// registerEmailAutomationRoutes adds the admin routes; called from the
// admin group in server.go.
func (s *Server) registerEmailAutomationRoutes(r chi.Router) {
	r.With(s.RequireAdminPermission(PermEmailAutomationView, PermEmailAutomationManage)).Get("/admin/email-automations", s.handleAdminEmailAutomations)
	r.With(s.RequireAdminPermission(PermEmailAutomationManage)).Put("/admin/email-automations/quiet-hours", s.handleAdminUpdateEmailQuietHours)
	r.With(s.RequireAdminPermission(PermEmailAutomationManage)).Put("/admin/email-automations/{key}", s.handleAdminUpdateEmailAutomation)
}
