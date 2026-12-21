package httpapi

// Booking reminders run as the booking_reminders scheduled task on the
// worker (river_jobs.go): a reminder email for confirmed bookings starting
// soon.

import (
	"context"
	"errors"
	"fmt"
	"log"
	"time"

	"github.com/spotto/server/internal/bgjobs"
	"github.com/spotto/server/internal/brand"
)

const bookingReminderSchedulerInterval = 1 * time.Hour

// bookingReminderWindow is how far ahead of a booking's start time this
// scheduler starts considering it "due" â€” a booking is only ever emailed
// once, gated by BookingsForReminder's reminder_sent_at IS NULL filter, so
// widening this window doesn't risk duplicate reminders on a slow tick.
const bookingReminderWindow = 24 * time.Hour

// runBookingReminderCheck queues a reminder email for every confirmed
// booking starting within bookingReminderWindow that hasn't had one, then
// marks it reminded. The email is queued before the mark, with the booking
// as its dedupe key: a pass that dies in between re-queues nothing the next
// time, and a mark can never record an email that was never queued.
func (s *Server) runBookingReminderCheck(ctx context.Context) error {
	now := time.Now()
	due, err := s.Store.BookingsForReminder(ctx, now, now.Add(bookingReminderWindow))
	if err != nil {
		return fmt.Errorf("booking reminders: list due bookings: %w", err)
	}
	for _, b := range due {
		if b.TravellerEmail == "" {
			continue
		}
		if s.River == nil {
			return errors.New("booking reminders: no job queue")
		}
		subject := "Your " + brand.Name + " booking is coming up"
		body := bookingReminderEmailHTML(b, s.paidLabel(ctx, b))
		if _, err := s.River.Insert(ctx, bgjobs.Email{
			To: b.TravellerEmail, Subject: subject, HTML: body, DedupeKey: "booking_reminder:" + b.ID,
		}, bgjobs.DedupeOpts()); err != nil {
			log.Printf("booking reminder scheduler: queue booking=%s: %v", b.ID, err)
			continue
		}
		if err := s.Store.MarkBookingReminderSent(ctx, b.ID); err != nil {
			log.Printf("booking reminder scheduler: mark sent booking=%s: %v", b.ID, err)
		}
	}
	return nil
}
