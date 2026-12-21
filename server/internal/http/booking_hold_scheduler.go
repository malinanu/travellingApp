package httpapi

import "time"

// bookingHoldSchedulerInterval is how often the booking_holds task
// (river_jobs.go) releases unpaid holds and resends stuck refunds.
const bookingHoldSchedulerInterval = time.Minute
