package httpapi

import (
	"context"
	"fmt"
	"log"
)

// vendorPlaceBackfillTask puts on the map every approved business that has
// a location but no spot. Until approval made the spot (admin.go), a
// business approved straight after sign-up stayed off the map. The worker
// runs it when it starts, so the first deploy with this task fixes the
// businesses already affected; after that it finds none. Businesses that
// already have a spot are never touched. JOB_INTERVAL_VENDOR_PLACE_BACKFILL
// changes how often it checks again, or "off" stops it.
const vendorPlaceBackfillTask = "vendor_place_backfill"

// vendorPlaceBackfillBatch is how many businesses one pass handles; a
// longer list is finished by the next pass.
const vendorPlaceBackfillBatch = 500

func (s *Server) runVendorPlaceBackfill(ctx context.Context) error {
	ids, err := s.Store.ApprovedVendorIDsWithoutPlace(ctx, vendorPlaceBackfillBatch)
	if err != nil {
		return fmt.Errorf("vendor place backfill: %w", err)
	}
	if len(ids) == 0 {
		return nil
	}
	made := 0
	for _, id := range ids {
		if err := ctx.Err(); err != nil {
			break
		}
		v, err := s.Store.VendorByID(ctx, id)
		if err != nil {
			log.Printf("vendor place backfill: load vendor failed (vendor_id=%s): %v", id, err)
			continue
		}
		if err := s.syncVendorPlace(ctx, v); err != nil {
			log.Printf("vendor place backfill: put vendor on the map failed (vendor_id=%s): %v", id, err)
			continue
		}
		made++
	}
	if made > 0 {
		s.invalidatePlaces(ctx)
	}
	log.Printf("vendor place backfill: put %d of %d approved businesses on the map", made, len(ids))
	return nil
}
