package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/golang-jwt/jwt/v5"

	"github.com/spotto/server/internal/auth"
	"github.com/spotto/server/internal/domain"
)

func TestNormalizeEventTags(t *testing.T) {
	got, err := normalizeEventTags([]string{" Music ", "music", "", "Night Life"}, 10)
	if err != nil || strings.Join(got, "|") != "music|night life" {
		t.Fatalf("tags = %v, %v", got, err)
	}
	if _, err := normalizeEventTags([]string{"a", "b", "c"}, 2); err == nil {
		t.Error("over the cap accepted")
	}
	if _, err := normalizeEventTags([]string{strings.Repeat("x", 41)}, 5); err == nil {
		t.Error("long tag accepted")
	}
	if got, _ := normalizeEventTags(nil, 5); got == nil || len(got) != 0 {
		t.Errorf("nil tags = %#v, want empty slice", got)
	}
}

func TestValidTicketURL(t *testing.T) {
	for _, ok := range []string{"", "https://tickets.example.lk/e/1", "http://example.com"} {
		if !validTicketURL(ok) {
			t.Errorf("%q rejected", ok)
		}
	}
	for _, bad := range []string{"javascript:alert(1)", "tickets.example.lk", "ftp://x.y", "https://"} {
		if validTicketURL(bad) {
			t.Errorf("%q accepted", bad)
		}
	}
}

func TestEventChangeNotice(t *testing.T) {
	now := time.Date(2027, 1, 10, 0, 0, 0, 0, time.UTC)
	base := domain.Event{
		Title: "Jazz night", Status: domain.EventPublished,
		StartsAt:  time.Date(2027, 1, 15, 12, 30, 0, 0, time.UTC), // 6:00 PM in Colombo
		VenueName: "Galle Face", Lat: 6.92, Lng: 79.84,
	}
	same := base
	if got := eventChangeNotice(base, same, now); got != "" {
		t.Errorf("no change: %q", got)
	}
	moved := base
	moved.StartsAt = base.StartsAt.Add(time.Hour)
	if got := eventChangeNotice(base, moved, now); got != "New time: Fri 15 Jan, 7:00 PM" {
		t.Errorf("time moved: %q", got)
	}
	venue := base
	venue.VenueName, venue.Lat = "Viharamahadevi Park", 6.91
	if got := eventChangeNotice(base, venue, now); got != "New venue: Viharamahadevi Park" {
		t.Errorf("venue: %q", got)
	}
	both := moved
	both.VenueName = "Park"
	if got := eventChangeNotice(base, both, now); !strings.Contains(got, "New time") || !strings.Contains(got, "New venue: Park") {
		t.Errorf("both: %q", got)
	}
	cancelled := base
	cancelled.Status = domain.EventCancelled
	if got := eventChangeNotice(base, cancelled, now); got != "This event has been cancelled." {
		t.Errorf("cancelled: %q", got)
	}
	// Drafts and events already over tell nobody.
	draft := base
	draft.Status = domain.EventDraft
	if got := eventChangeNotice(draft, moved, now); got != "" {
		t.Errorf("draft: %q", got)
	}
	if got := eventChangeNotice(base, moved, base.StartsAt.Add(48*time.Hour)); got != "" {
		t.Errorf("past event: %q", got)
	}
	unpublished := moved
	unpublished.Status = domain.EventDraft
	if got := eventChangeNotice(base, unpublished, now); got != "" {
		t.Errorf("moved back to draft: %q", got)
	}
	// A past event moved into the future does tell savers.
	if got := eventChangeNotice(base, func() domain.Event { e := base; e.StartsAt = base.StartsAt.Add(72 * time.Hour); return e }(),
		base.StartsAt.Add(time.Hour)); got == "" {
		t.Error("event moved later than now: no notice")
	}
}

func TestApplyAdminEventEdit(t *testing.T) {
	existing := domain.Event{ID: "evt_1", Title: "Old", Category: "music", Currency: "LKR", Status: domain.EventPublished,
		Featured: true, IsCommunity: false, VendorID: "ven_1", Tags: []string{"old"}}
	f := false
	req := adminEventEditReq{
		eventUpsertReq: eventUpsertReq{Title: " New ", StartsAt: "2027-01-15T18:00:00+05:30", EndsAt: "2027-01-15T21:00:00+05:30",
			VenueName: "Park", PriceMinor: 150000, CoverURL: "https://cdn/x.jpg"},
		TicketURL: "https://tickets.lk/1", Tags: []string{"Jazz"}, Featured: &f,
	}
	ev, msg := applyAdminEventEdit(existing, req, 10)
	if msg != "" {
		t.Fatal(msg)
	}
	if ev.Title != "New" || ev.Category != "music" || ev.Status != domain.EventPublished || ev.Featured ||
		ev.TicketURL != "https://tickets.lk/1" || strings.Join(ev.Tags, ",") != "jazz" || ev.VendorID != "ven_1" ||
		ev.EndsAt == nil || ev.StartsAt.UTC().Hour() != 12 {
		t.Errorf("edited = %+v", ev)
	}
	// Featured kept when not sent; status validated.
	req.Featured = nil
	if ev, _ := applyAdminEventEdit(existing, req, 10); !ev.Featured {
		t.Error("featured dropped when not sent")
	}
	for name, bad := range map[string]adminEventEditReq{
		"no title":   {eventUpsertReq: eventUpsertReq{StartsAt: "2027-01-15T18:00:00Z"}},
		"bad time":   {eventUpsertReq: eventUpsertReq{Title: "x", StartsAt: "tomorrow"}},
		"bad status": {eventUpsertReq: eventUpsertReq{Title: "x", StartsAt: "2027-01-15T18:00:00Z", Status: "live"}},
		"bad ticket": {eventUpsertReq: eventUpsertReq{Title: "x", StartsAt: "2027-01-15T18:00:00Z"}, TicketURL: "javascript:x"},
		"neg price":  {eventUpsertReq: eventUpsertReq{Title: "x", StartsAt: "2027-01-15T18:00:00Z", PriceMinor: -1}},
		"many tags":  {eventUpsertReq: eventUpsertReq{Title: "x", StartsAt: "2027-01-15T18:00:00Z"}, Tags: []string{"a", "b", "c"}},
	} {
		if _, msg := applyAdminEventEdit(existing, bad, 2); msg == "" {
			t.Errorf("%s accepted", name)
		}
	}
}

func TestEventEditDiff(t *testing.T) {
	a := domain.Event{Title: "A", VenueName: "X", Tags: []string{"t"}}
	b := a
	b.Title, b.Featured = "B", true
	d := eventEditDiff(a, b)
	if len(d) != 2 || d["title"] == nil || d["featured"] == nil {
		t.Errorf("diff = %v", d)
	}
}

// eventReq calls a handler with a JSON body, route params and a subject.
func eventReq(t *testing.T, h http.HandlerFunc, method, subject string, body any, params map[string]string) (int, []byte) {
	t.Helper()
	var buf bytes.Buffer
	if body != nil {
		_ = json.NewEncoder(&buf).Encode(body)
	} else {
		buf.WriteString("{}")
	}
	req := httptest.NewRequest(method, "/", &buf)
	req.Header.Set("Content-Type", "application/json")
	rc := chi.NewRouteContext()
	for k, v := range params {
		rc.URLParams.Add(k, v)
	}
	ctx := context.WithValue(req.Context(), chi.RouteCtxKey, rc)
	ctx = auth.WithClaims(ctx, &auth.Claims{RegisteredClaims: jwt.RegisteredClaims{Subject: subject}})
	rec := httptest.NewRecorder()
	h(rec, req.WithContext(ctx))
	return rec.Code, rec.Body.Bytes()
}

func TestAdminEventEditDB(t *testing.T) {
	store := connectTestStore(t)
	s := &Server{Store: store}
	ctx := context.Background()
	admin := pushTestUser(t, store)
	traveller := pushTestUser(t, store)
	var ids []string
	t.Cleanup(func() {
		store.Pool.Exec(ctx, `DELETE FROM admin_audit_log WHERE target_type='event' AND target_id = ANY($1)`, ids)
		store.Pool.Exec(ctx, `DELETE FROM events WHERE id = ANY($1)`, ids)
		store.Pool.Exec(ctx, `DELETE FROM users WHERE id = ANY($1)`, []string{admin, traveller})
	})
	start := time.Now().Add(72 * time.Hour).Truncate(time.Minute)

	// Create with the new fields.
	code, raw := eventReq(t, s.handleAdminCreateEvent, http.MethodPost, admin, map[string]any{
		"title": "Jazz night", "startsAt": start.Format(time.RFC3339), "venueName": "Galle Face",
		"ticketUrl": "https://tickets.lk/j", "tags": []string{"Jazz", "music"}, "featured": true,
	}, nil)
	if code != http.StatusCreated {
		t.Fatalf("create: %d %s", code, raw)
	}
	var ev domain.Event
	must(t, json.Unmarshal(raw, &ev))
	ids = append(ids, ev.ID)
	if ev.Status != domain.EventPublished || !ev.Featured || ev.TicketURL != "https://tickets.lk/j" || strings.Join(ev.Tags, ",") != "jazz,music" {
		t.Fatalf("created = %+v", ev)
	}

	// A traveller saves it; it shows in their saved list and by tag.
	code, raw = eventReq(t, s.handleSaveEvent, http.MethodPost, traveller, nil, map[string]string{"id": ev.ID})
	if code != http.StatusOK {
		t.Fatalf("save: %d %s", code, raw)
	}
	_, _ = eventReq(t, s.handleSaveEvent, http.MethodPost, traveller, nil, map[string]string{"id": ev.ID}) // twice is fine
	code, raw = eventReq(t, s.handleListSavedEvents, http.MethodGet, traveller, nil, nil)
	var saved []domain.Event
	must(t, json.Unmarshal(raw, &saved))
	if code != http.StatusOK || len(saved) != 1 || saved[0].ID != ev.ID {
		t.Fatalf("saved list: %d %s", code, raw)
	}

	// Moving the time notifies the one saver; a title-only edit doesn't.
	edit := map[string]any{"title": "Jazz night", "startsAt": start.Add(time.Hour).Format(time.RFC3339),
		"venueName": "Galle Face", "ticketUrl": "https://tickets.lk/j", "tags": []string{"jazz"}}
	code, raw = eventReq(t, s.handleAdminUpdateEvent, http.MethodPut, admin, edit, map[string]string{"id": ev.ID})
	if code != http.StatusOK {
		t.Fatalf("update: %d %s", code, raw)
	}
	var meta []byte
	must(t, store.Pool.QueryRow(ctx, `SELECT metadata FROM admin_audit_log WHERE action='event.update' AND target_id=$1 ORDER BY id DESC LIMIT 1`, ev.ID).Scan(&meta))
	if !strings.Contains(string(meta), `"saversNotified": 1`) || !strings.Contains(string(meta), `"startsAt"`) {
		t.Errorf("update audit = %s", meta)
	}
	edit["title"] = "Jazz Night"
	edit["startsAt"] = start.Add(time.Hour).Format(time.RFC3339)
	_, _ = eventReq(t, s.handleAdminUpdateEvent, http.MethodPut, admin, edit, map[string]string{"id": ev.ID})
	must(t, store.Pool.QueryRow(ctx, `SELECT metadata FROM admin_audit_log WHERE action='event.update' AND target_id=$1 ORDER BY id DESC LIMIT 1`, ev.ID).Scan(&meta))
	if !strings.Contains(string(meta), `"saversNotified": 0`) {
		t.Errorf("title-only audit = %s", meta)
	}
	got, err := store.EventByID(ctx, ev.ID)
	must(t, err)
	if got.Title != "Jazz Night" || !got.StartsAt.Equal(start.Add(time.Hour)) || !got.Featured || strings.Join(got.Tags, ",") != "jazz" {
		t.Errorf("stored = %+v", got)
	}

	// Published events can't be deleted; cancelling is audited and notifies.
	if code, _ := eventReq(t, s.handleAdminDeleteEvent, http.MethodDelete, admin, nil, map[string]string{"id": ev.ID}); code != http.StatusConflict {
		t.Errorf("delete published = %d", code)
	}
	code, _ = eventReq(t, s.handleAdminSetEventStatus, http.MethodPost, admin, map[string]string{"status": "cancelled"}, map[string]string{"id": ev.ID})
	if code != http.StatusOK {
		t.Fatalf("cancel = %d", code)
	}
	must(t, store.Pool.QueryRow(ctx, `SELECT metadata FROM admin_audit_log WHERE action='event.status' AND target_id=$1 ORDER BY id DESC LIMIT 1`, ev.ID).Scan(&meta))
	if !strings.Contains(string(meta), `"saversNotified": 1`) {
		t.Errorf("status audit = %s", meta)
	}
	// A cancelled event drops out of the saved list.
	_, raw = eventReq(t, s.handleListSavedEvents, http.MethodGet, traveller, nil, nil)
	if strings.TrimSpace(string(raw)) != "[]" {
		t.Errorf("saved after cancel = %s", raw)
	}

	// Drafts can be deleted, and that is audited.
	code, raw = eventReq(t, s.handleAdminCreateEvent, http.MethodPost, admin, map[string]any{
		"title": "Draft", "startsAt": start.Format(time.RFC3339), "status": "draft"}, nil)
	must(t, json.Unmarshal(raw, &ev))
	ids = append(ids, ev.ID)
	if code != http.StatusCreated || ev.Status != domain.EventDraft {
		t.Fatalf("draft: %d %s", code, raw)
	}
	if code, _ := eventReq(t, s.handleSaveEvent, http.MethodPost, traveller, nil, map[string]string{"id": ev.ID}); code != http.StatusNotFound {
		t.Errorf("save draft = %d", code)
	}
	if code, _ := eventReq(t, s.handleAdminDeleteEvent, http.MethodDelete, admin, nil, map[string]string{"id": ev.ID}); code != http.StatusNoContent {
		t.Errorf("delete draft = %d", code)
	}
	var n int
	must(t, store.Pool.QueryRow(ctx, `SELECT count(*) FROM admin_audit_log WHERE target_type='event' AND target_id = ANY($1)`, ids).Scan(&n))
	// create, update, update, status, create, delete; the refused delete isn't logged.
	if n != 6 {
		t.Errorf("audit rows = %d, want 6", n)
	}
}
