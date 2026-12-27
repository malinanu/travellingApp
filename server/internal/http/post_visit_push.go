package httpapi

// Core engine 8/9: "or a push 2 hours after, if notifications are on".
//
// The post_visit_push scheduled task (River) finds visits (a deal QR code
// staff scanned, or a reservation that started) from
// POST_VISIT_PUSH_DELAY_MINUTES ago (default 120), not yet answered or
// closed on the card, and sends one push per visit: "How was …?". Tapping
// it opens the app on that visit's card (data type visit_feedback). The
// card still also shows on the next app open, as before.
//
// It goes out only with the post-visit feedback switch on and the
// traveller's "Bookings" push switch on (the category for visits), never in
// the quiet hours (POST_VISIT_PUSH_QUIET_HOURS, Sri Lanka time, default
// 21:30-08:00), and never more than POST_VISIT_PUSH_MAX_LATE_MINUTES
// (default 14 hours) after it was due: a visit that missed its push is
// still asked on the next app open.

import (
	"context"
	"fmt"
	"log"
	"os"
	"strings"
	"time"

	"github.com/spotto/server/internal/bgjobs"
	"github.com/spotto/server/internal/domain"
	"github.com/spotto/server/internal/store/postgres"
	"github.com/spotto/server/internal/vendormodes"
)

const (
	postVisitPushTask     = "post_visit_push"
	postVisitPushInterval = 10 * time.Minute
	postVisitPushBatch    = 500
	postVisitPushQuietDef = "21:30-08:00"
)

// postVisitPushTiming reads the delay and how late a push may still go.
func postVisitPushTiming() (delay, maxLate time.Duration) {
	d := envIntInRange("POST_VISIT_PUSH_DELAY_MINUTES", 120, 60, 24*60)
	l := envIntInRange("POST_VISIT_PUSH_MAX_LATE_MINUTES", 14*60, 10, 48*60)
	return time.Duration(d) * time.Minute, time.Duration(l) * time.Minute
}

// quietHours is a daily window, in minutes from midnight Sri Lanka time;
// start > end runs past midnight. start == end is no quiet hours.
type quietHours struct{ start, end int }

// postVisitQuietHours reads POST_VISIT_PUSH_QUIET_HOURS ("HH:MM-HH:MM", or
// "off").
func postVisitQuietHours() quietHours {
	raw := strings.TrimSpace(os.Getenv("POST_VISIT_PUSH_QUIET_HOURS"))
	if strings.EqualFold(raw, "off") {
		return quietHours{}
	}
	if raw == "" {
		raw = postVisitPushQuietDef
	}
	q, err := parseQuietHours(raw)
	if err != nil {
		log.Printf("post-visit push: ignoring POST_VISIT_PUSH_QUIET_HOURS=%q (%v), using %s", raw, err, postVisitPushQuietDef)
		q, _ = parseQuietHours(postVisitPushQuietDef)
	}
	return q
}

func parseQuietHours(s string) (quietHours, error) {
	from, to, ok := strings.Cut(s, "-")
	if !ok {
		return quietHours{}, fmt.Errorf("want HH:MM-HH:MM")
	}
	a, err := vendormodes.ParseClock(strings.TrimSpace(from))
	if err != nil {
		return quietHours{}, err
	}
	b, err := vendormodes.ParseClock(strings.TrimSpace(to))
	if err != nil {
		return quietHours{}, err
	}
	return quietHours{a, b}, nil
}

// at reports whether t is inside the quiet hours.
func (q quietHours) at(t time.Time) bool {
	if q.start == q.end {
		return false
	}
	sl := inSriLanka(t)
	m := sl.Hour()*60 + sl.Minute()
	if q.start < q.end {
		return m >= q.start && m < q.end
	}
	return m >= q.start || m < q.end
}

func (s *Server) runPostVisitPush(ctx context.Context) error {
	_, err := s.RunPostVisitPush(ctx, time.Now())
	return err
}

// RunPostVisitPush is one pass of the post_visit_push task at now; it
// returns how many pushes it queued.
func (s *Server) RunPostVisitPush(ctx context.Context, now time.Time) (int, error) {
	if n, err := s.Store.PrunePostVisitPushes(ctx, now.Add(-2*domain.VisitFeedbackWindow)); err != nil {
		log.Printf("post-visit push: prune: %v", err)
	} else if n > 0 {
		log.Printf("post-visit push: pruned %d old records", n)
	}
	if !s.appConfig(ctx).FlagOn(domain.FlagPostVisitFeedback) || postVisitQuietHours().at(now) {
		return 0, nil
	}
	delay, maxLate := postVisitPushTiming()
	due, err := s.Store.DuePostVisitPushes(ctx, now, delay, maxLate, postVisitPushBatch)
	if err != nil {
		return 0, fmt.Errorf("post-visit push: due visits: %w", err)
	}
	sent := 0
	for _, d := range due {
		ok, err := s.Store.MarkPostVisitPush(ctx, d.UserID, d.VisitKind, d.VisitRef, now)
		if err != nil {
			return sent, fmt.Errorf("post-visit push: mark %s:%s: %w", d.VisitKind, d.VisitRef, err)
		}
		if !ok {
			continue
		}
		s.enqueue(ctx, postVisitPushFor(d), nil)
		sent++
	}
	if sent > 0 {
		log.Printf("post-visit push: %d queued", sent)
	}
	return sent, nil
}

// postVisitPushFor is the push for one due visit. Category bookings: the
// traveller's "Bookings" switch, and SendTravellerPush drops it when that
// switch is off (or the traveller turned all pushes off).
func postVisitPushFor(d postgres.DuePostVisitPush) bgjobs.UserPush {
	name := d.Name
	if name == "" {
		name = "your visit"
	}
	return bgjobs.UserPush{
		UserID:   d.UserID,
		Category: domain.PushCategoryBookings,
		Title:    "How was " + name + "?",
		Body:     "Two quick taps help us match you better.",
		Data: map[string]string{"type": "visit_feedback", "visitKind": d.VisitKind, "visitRef": d.VisitRef,
			"placeId": d.PlaceID},
	}
}
