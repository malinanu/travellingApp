package httpapi

import (
	"time"

	"github.com/spotto/server/internal/domain"
)

// bookingAvailabilityError is a user-facing rejection reason ("closed that
// day", "outside business hours") â€” mapped to 409 by its callers, distinct
// from postgres.ErrNotFound (404) and store.ErrBookingFull (also 409, but a
// capacity conflict rather than a scheduling one).
type bookingAvailabilityError struct{ reason string }

func (e *bookingAvailabilityError) Error() string { return e.reason }

// checkVendorOpen applies the same open-at rules as todayHoursAndOpenNow
// (openWindowAt in vendor.go, including overnight shifts carried over from
// the previous day) to an arbitrary future instant: rejects
// session/table bookings on a day the vendor's Hours mark closed, outside
// their hours, or on an explicit HolidayOverrides closure for that date.
// Not applied to stay bookings (a hotel's front-desk hours don't gate
// reserving a room), so callers only invoke this for session/table.
func checkVendorOpen(profile vendorProfileDoc, at time.Time) error {
	at = inSriLanka(at)
	if _, _, open := openWindowAt(profile, at); open {
		return nil
	}
	if ov, closed := closedOverrideFor(profile, at.Format("2006-01-02")); closed {
		name := ov.Name
		if name == "" {
			name = "a public holiday"
		}
		return &bookingAvailabilityError{"The business is closed that day (" + name + "). Please pick another day."}
	}
	if _, ok := hoursEntry(profile, at); !ok {
		return &bookingAvailabilityError{"The business is closed that day. Please pick another day."}
	}
	return &bookingAvailabilityError{"That time is outside the business's opening hours. Please pick another time."}
}

// checkServiceAvailability validates a session/table booking's start/end
// against the service's own weekly windows â€” nil Availability means
// unrestricted (the vendor's own Hours, checked separately via
// checkVendorOpen, is the only gate). Assumes startAt/endAt fall on the
// same calendar day, true for every session/table booking (short,
// same-day by construction).
func checkServiceAvailability(availability *domain.ServiceAvailabilityDoc, startAt, endAt time.Time) error {
	if availability == nil {
		return nil
	}
	startAt, endAt = inSriLanka(startAt), inSriLanka(endAt)
	windows := (*availability)[weekdayKey(startAt)]
	if len(windows) == 0 {
		return &bookingAvailabilityError{"This service isn't available that day. Please pick another day."}
	}
	startStr, endStr := startAt.Format("15:04"), endAt.Format("15:04")
	for _, win := range windows {
		if startStr >= win.Start && endStr <= win.End {
			return nil
		}
	}
	return &bookingAvailabilityError{"That time is outside this service's available hours. Please pick another time."}
}
