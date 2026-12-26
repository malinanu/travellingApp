package httpapi

import (
	"strings"
	"testing"
	"time"

	"github.com/spotto/server/internal/domain"
)

func TestSupportOverdue(t *testing.T) {
	now := time.Now()
	sla := 24 * time.Hour
	old, fresh := now.Add(-25*time.Hour), now.Add(-time.Hour)
	cases := []struct {
		name string
		t    domain.SupportTicket
		want bool
	}{
		{"open past SLA", domain.SupportTicket{Status: "open", AwaitingSince: &old}, true},
		{"open within SLA", domain.SupportTicket{Status: "open", AwaitingSince: &fresh}, false},
		{"waiting on user", domain.SupportTicket{Status: "answered", AwaitingSince: &old}, false},
		{"resolved", domain.SupportTicket{Status: "closed"}, false},
		{"open, no clock", domain.SupportTicket{Status: "open"}, false},
	}
	for _, c := range cases {
		if got := supportOverdue(c.t, now, sla); got != c.want {
			t.Errorf("%s: overdue=%v, want %v", c.name, got, c.want)
		}
	}
}

func TestSupportSubject(t *testing.T) {
	if got := supportSubject("  Refund please ", "payment", "x"); got != "Refund please" {
		t.Errorf("typed subject = %q", got)
	}
	if got := supportSubject("", "booking", "My  booking\nwas cancelled"); got != "Booking: My booking was cancelled" {
		t.Errorf("derived subject = %q", got)
	}
	long := supportSubject("", "nope", strings.Repeat("a", 100))
	if !strings.HasPrefix(long, "Question: ") || !strings.HasSuffix(long, "…") || len([]rune(long)) != len("Question: ")+61 {
		t.Errorf("long subject = %q", long)
	}
}

func TestSupportSettingsFromEnv(t *testing.T) {
	t.Setenv("SUPPORT_SLA_HOURS", "")
	t.Setenv("SUPPORT_TICKETS_PER_DAY", "")
	if supportSLA() != 24*time.Hour || supportTicketsPerDay() != 5 {
		t.Fatalf("defaults: sla=%v perDay=%d", supportSLA(), supportTicketsPerDay())
	}
	t.Setenv("SUPPORT_SLA_HOURS", "8")
	t.Setenv("SUPPORT_TICKETS_PER_DAY", "0") // out of range: default
	if supportSLA() != 8*time.Hour || supportTicketsPerDay() != 5 {
		t.Fatalf("env: sla=%v perDay=%d", supportSLA(), supportTicketsPerDay())
	}
}
