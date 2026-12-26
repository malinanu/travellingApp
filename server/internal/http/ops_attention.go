package httpapi

// Dashboard "Needs attention" tiles (GET /admin/ops/attention) and the
// ops buckets added to the bell. Any admin may call the endpoint, but each
// item only appears for admins who hold the permission for the page it
// links to, so it never shows counts an admin couldn't open.

import (
	"context"
	"fmt"
	"log"
	"net/http"
	"sync"
	"time"

	"github.com/spotto/server/internal/auth"
	"github.com/spotto/server/internal/domain"
	"github.com/spotto/server/internal/observability"
	"github.com/spotto/server/internal/store/postgres"
)

// opsAttentionTTL bounds how often the counts are read, however many admins
// have the dashboard or the bell open.
const opsAttentionTTL = 15 * time.Second

type opsAttentionCache struct {
	sync.Mutex
	at       time.Time
	counts   postgres.OpsAttentionCounts
	problems []JobProblemReport
	// seen records when an item with no timestamp of its own (job problems,
	// API errors) was first and last seen, so the bell can mark it unread
	// once rather than on every poll.
	seen map[string]opsSeen
}

type opsSeen struct{ first, last time.Time }

// opsSeenGap is how long an item may be absent before it counts as new
// when it shows up again.
const opsSeenGap = 2 * time.Minute

// opsFirstSeen returns when the item id was first seen in its current run.
func (s *Server) opsFirstSeen(id string) time.Time {
	c := &s.opsAttention
	c.Lock()
	defer c.Unlock()
	if c.seen == nil {
		c.seen = map[string]opsSeen{}
	}
	now := time.Now()
	e := c.seen[id]
	if e.first.IsZero() || now.Sub(e.last) > opsSeenGap {
		e.first = now
	}
	e.last = now
	c.seen[id] = e
	return e.first
}

// opsAttentionItem is one tile. Tone is "danger", "warn" or "info"; Bell is
// false for items that are news rather than something to act on.
type opsAttentionItem struct {
	ID     string     `json:"id"`
	Label  string     `json:"label"`
	Detail string     `json:"detail"`
	Count  int        `json:"count"`
	Tone   string     `json:"tone"`
	Href   string     `json:"href"`
	At     *time.Time `json:"at,omitempty"`
	Bell   bool       `json:"-"`
	icon   string
}

// opsSnapshot returns the cached counts and job problems, reading them again
// when older than opsAttentionTTL.
func (s *Server) opsSnapshot(ctx context.Context) (postgres.OpsAttentionCounts, []JobProblemReport, error) {
	c := &s.opsAttention
	c.Lock()
	defer c.Unlock()
	if !c.at.IsZero() && time.Since(c.at) < opsAttentionTTL {
		return c.counts, c.problems, nil
	}
	counts, err := s.Store.OpsAttentionCounts(ctx)
	if err != nil {
		return counts, nil, err
	}
	var problems []JobProblemReport
	if rep, err := s.jobHealth(ctx); err != nil {
		// Job health is one tile among many; don't fail the rest for it.
		log.Printf("ops attention: job health: %v", err)
	} else {
		problems = rep.Problems
	}
	c.at, c.counts, c.problems = time.Now(), counts, problems
	return counts, problems, nil
}

func countPhrase(n int, one, many string) string {
	if n == 1 {
		return fmt.Sprintf("1 %s", one)
	}
	return fmt.Sprintf("%d %s", n, many)
}

func atPtr(t time.Time) *time.Time {
	if t.IsZero() || t.Unix() <= 0 {
		return nil
	}
	u := t.UTC()
	return &u
}

// opsAttentionItems builds the items the admin (userID, email) may see.
func (s *Server) opsAttentionItems(ctx context.Context, userID, email string) ([]opsAttentionItem, error) {
	counts, problems, err := s.opsSnapshot(ctx)
	if err != nil {
		return nil, err
	}
	can := func(perms ...string) bool {
		for _, p := range perms {
			if s.hasAdminPermission(ctx, userID, email, p) {
				return true
			}
		}
		return false
	}
	out := []opsAttentionItem{}
	add := func(it opsAttentionItem) { out = append(out, it) }

	if can(PermJobsView) {
		if n := len(problems); n > 0 {
			add(opsAttentionItem{ID: "job-problems", Label: "Background jobs need a look", Count: n, Tone: "danger",
				Detail: problems[0].Detail, Href: "/system/jobs", Bell: true, icon: "Activity"})
		}
		if c := counts.OutboxFailed; c.Count > 0 {
			add(opsAttentionItem{ID: "outbox-failed", Label: "Outbox events failed", Count: c.Count, Tone: "danger",
				Detail: countPhrase(c.Count, "event gave up after retries", "events gave up after retries") + "; requeue them on Background jobs.",
				Href:   "/system/jobs", At: atPtr(c.Latest), Bell: true, icon: "Activity"})
		}
	}
	if can(PermFinanceView) {
		if c := counts.WebhookRejections24h; c.Count > 0 {
			add(opsAttentionItem{ID: "webhook-rejections", Label: "Payment webhooks rejected (24h)", Count: c.Count, Tone: "danger",
				Detail: "A gateway callback was refused. Check the signature secret if this keeps happening.",
				Href:   "/finance", At: atPtr(c.Latest), Bell: true, icon: "ShieldAlert"})
		}
		if c := counts.PaymentIssues24h; c.Count > 0 {
			add(opsAttentionItem{ID: "payment-issues", Label: "Payment issues (24h)", Count: c.Count, Tone: "warn",
				Detail: "Gateway notices that couldn't be applied, such as an amount mismatch, an unknown order or a chargeback.",
				Href:   "/finance", At: atPtr(c.Latest), Bell: true, icon: "Banknote"})
		}
	}
	if can(PermEmailView, PermEmailManage) {
		if c := counts.EmailFailures24h; c.Count > 0 {
			add(opsAttentionItem{ID: "email-failures", Label: "Emails failed or bounced (24h)", Count: c.Count, Tone: "warn",
				Detail: "Open the email log to see who missed a message and resend it.",
				Href:   "/emails", At: atPtr(c.Latest), Bell: true, icon: "Mail"})
		}
		out = append(out, s.emailHealthAttention(ctx)...) // email_health.go
	}
	if can("users.view") {
		if c := counts.OpenSupportTickets; c.Count > 0 {
			add(opsAttentionItem{ID: "support-open", Label: "Open support tickets", Count: c.Count, Tone: "warn",
				Detail: countPhrase(c.Count, "ticket is waiting for an answer", "tickets are waiting for an answer") + ".",
				Href:   "/support", At: atPtr(c.Latest), Bell: true, icon: "MessageSquare"})
		}
	}
	if can("vendors.moderate_reviews", "content.unpublish") {
		if c := counts.OpenReports; c.Count > 0 {
			add(opsAttentionItem{ID: "reports-open", Label: "Open user reports", Count: c.Count, Tone: "warn",
				Detail: countPhrase(c.Count, "report is waiting for review", "reports are waiting for review") + ".",
				Href:   "/reports", At: atPtr(c.Latest), Bell: true, icon: "Flag"})
		}
	}
	if can("push.view") {
		if c := counts.PushFailed7d; c.Count > 0 {
			add(opsAttentionItem{ID: "push-failed", Label: "Push campaigns failed (7 days)", Count: c.Count, Tone: "warn",
				Detail: "Open the campaign to see the error before sending again.",
				Href:   "/push", At: atPtr(c.Latest), Bell: true, icon: "Bell"})
		}
		if c := counts.PushScheduled; c.Count > 0 {
			detail := "Scheduled to go out."
			if next := atPtr(counts.NextPushAt); next != nil {
				detail = "The next one is due " + next.Format("Jan 2, 15:04 UTC") + "."
			}
			add(opsAttentionItem{ID: "push-scheduled", Label: "Push campaigns scheduled", Count: c.Count, Tone: "info",
				Detail: detail, Href: "/push", At: atPtr(counts.NextPushAt), icon: "Bell"})
		}
	}
	if can("system.health") {
		if it, ok := s.systemAttention(); ok {
			add(it)
		}
	}
	return out, nil
}

// systemAttention is a cheap version of the System health page's checks:
// only what this instance knows without a network call.
func (s *Server) systemAttention() (opsAttentionItem, bool) {
	sum := s.metrics().summary()
	switch {
	case sum.Requests >= 20 && sum.ErrorRate > 0.05:
		return opsAttentionItem{ID: "system-errors", Label: "API errors are high", Count: int(sum.ServerErrors), Tone: "danger",
			Detail: fmt.Sprintf("%.1f%% of requests failed in the last %d minutes on this server.", sum.ErrorRate*100, healthWindowMins),
			Href:   "/system", Bell: true, icon: "Activity"}, true
	case s.Cache != nil && !s.Cache.IsRedis() && s.IsProduction:
		return opsAttentionItem{ID: "system-cache", Label: "Redis isn't connected", Count: 1, Tone: "warn",
			Detail: "Rate limits and caches aren't shared between servers.", Href: "/system", icon: "Activity"}, true
	case !observability.SentryEnabled() && s.IsProduction:
		return opsAttentionItem{ID: "system-sentry", Label: "Error reporting is off", Count: 1, Tone: "info",
			Detail: "SENTRY_DSN isn't set, so crashes only reach the server log.", Href: "/system", icon: "Activity"}, true
	}
	return opsAttentionItem{}, false
}

func (s *Server) handleAdminOpsAttention(w http.ResponseWriter, r *http.Request) {
	c := auth.FromContext(r.Context())
	u, err := s.Store.UserByID(r.Context(), c.Subject)
	if err != nil {
		storeErr(w, err)
		return
	}
	items, err := s.opsAttentionItems(r.Context(), u.ID, u.Email)
	if err != nil {
		storeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items, "checkedAt": time.Now().UTC()})
}

// opsNotifications turns the bell-worthy items into bell buckets, marked
// unread when their newest row (or, with none, when the item was first
// seen) is after lastRead.
func (s *Server) opsNotifications(items []opsAttentionItem, lastRead time.Time) []domain.AdminNotification {
	out := []domain.AdminNotification{}
	for _, it := range items {
		if !it.Bell {
			continue
		}
		n := domain.AdminNotification{ID: it.ID, Icon: it.icon, Tone: "sun", Title: it.Label, Sub: it.Detail, Href: it.Href}
		if it.Count > 1 {
			n.Title = fmt.Sprintf("%s: %d", it.Label, it.Count)
		}
		if it.Tone == "danger" {
			n.Tone = "danger"
		}
		if it.At != nil {
			n.Time = it.At.Format("Jan 2, 3:04 PM")
			n.Unread = it.At.After(lastRead)
		} else {
			n.Unread = s.opsFirstSeen(it.ID).After(lastRead)
		}
		out = append(out, n)
	}
	return out
}
