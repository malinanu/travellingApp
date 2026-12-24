package httpapi

import (
	"context"
	"time"
)

// RunPayoutPeriodAsOf exposes one automatic payout run to the black-box
// tests: the week comes from now, the drafts from what's payable at asOf.
func (s *Server) RunPayoutPeriodAsOf(ctx context.Context, trigger string, now, asOf time.Time) error {
	return s.runPayoutPeriodAsOf(ctx, trigger, now, asOf)
}
