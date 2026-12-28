//go:build e2e

package e2e

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
)

// TestApprovedBusinessesBackfilledOntoMap: a business approved before the
// approval step made its spot has no spot on the map. The worker's
// vendor_place_backfill task puts it there from its sign-up location, and
// leaves alone a business that already has a spot and one still waiting
// for approval.
func TestApprovedBusinessesBackfilledOntoMap(t *testing.T) {
	ctx := context.Background()
	placeID := func(vendorID string) string {
		var id string
		err := db.QueryRow(ctx, `SELECT id FROM places WHERE vendor_id=$1`, vendorID).Scan(&id)
		if errors.Is(err, pgx.ErrNoRows) {
			return ""
		}
		if err != nil {
			t.Fatalf("read spot of %s: %v", vendorID, err)
		}
		return id
	}

	// Already on the map: its spot must keep its id.
	kept := liveVendor(t)
	keptSpot := placeOf(t, signUpTraveller(t).client, kept)

	// Approved the old way: the approval made no spot.
	missing := liveVendor(t)
	if _, err := db.Exec(ctx, `DELETE FROM places WHERE vendor_id=$1`, missing.VendorID); err != nil {
		t.Fatalf("remove the spot to copy an old approval: %v", err)
	}

	// Still waiting for approval: stays off the map.
	pending := signUpVendor(t, "coffee")

	tr := signUpTraveller(t).client
	got := placeOf(t, tr, missing)
	p := tr.mustGet("/places/" + got).M(t)
	if str(p, "name") != missing.Business {
		t.Fatalf("backfilled spot name %q, want %q", str(p, "name"), missing.Business)
	}
	if lat, _ := p["lat"].(float64); lat < 7.29 || lat > 7.30 {
		t.Fatalf("backfilled spot at lat %v, want the sign-up location 7.2936", p["lat"])
	}

	// A few more passes run; nothing else changes.
	time.Sleep(7 * time.Second)
	if id := placeID(kept.VendorID); id != keptSpot {
		t.Fatalf("business that had a spot now has %q, want it kept as %q", id, keptSpot)
	}
	if id := placeID(missing.VendorID); id != got {
		t.Fatalf("backfilled spot changed from %q to %q on a later pass", got, id)
	}
	if id := placeID(pending.VendorID); id != "" {
		t.Fatalf("business waiting for approval got spot %q", id)
	}
}
