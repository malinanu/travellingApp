package httpapi

import (
	"testing"
	"time"
)

func TestOpsNotificationsUnreadAndBell(t *testing.T) {
	s := &Server{}
	now := time.Now().UTC()
	old, recent := now.Add(-time.Hour), now.Add(-time.Minute)
	lastRead := now.Add(-10 * time.Minute)
	items := []opsAttentionItem{
		{ID: "support-open", Label: "Open support tickets", Count: 3, Tone: "warn", Href: "/support", At: &recent, Bell: true},
		{ID: "reports-open", Label: "Open user reports", Count: 1, Tone: "warn", Href: "/reports", At: &old, Bell: true},
		{ID: "push-scheduled", Label: "Push campaigns scheduled", Count: 2, Tone: "info", Href: "/push", At: &recent},
		{ID: "job-problems", Label: "Background jobs need a look", Count: 1, Tone: "danger", Href: "/system/jobs", Bell: true},
	}
	got := s.opsNotifications(items, lastRead)
	if len(got) != 3 {
		t.Fatalf("got %d buckets, want 3 (scheduled push isn't a bell item)", len(got))
	}
	byID := map[string]bool{}
	for _, n := range got {
		byID[n.ID] = n.Unread
		if n.Href == "" {
			t.Errorf("%s: no href", n.ID)
		}
	}
	if !byID["support-open"] || byID["reports-open"] {
		t.Errorf("unread by timestamp wrong: %v", byID)
	}
	if !byID["job-problems"] {
		t.Errorf("a newly seen job problem should be unread")
	}
	// Marked read after it was first seen: stays read on the next poll.
	again := s.opsNotifications(items[3:], time.Now().Add(time.Second))
	if again[0].Unread {
		t.Errorf("job problem still unread after marking read")
	}
	if got[0].Title != "Open support tickets: 3" {
		t.Errorf("title = %q", got[0].Title)
	}
}
