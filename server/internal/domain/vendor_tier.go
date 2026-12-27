package domain

import "time"

// How a vendor's tier was changed (vendor_tier_changes.source).
const (
	TierSourceApproval = "approval" // picked while approving the vendor
	TierSourceAdmin    = "admin"    // changed on the vendor's detail page
	TierSourceBulk     = "bulk"     // moved with other vendors at once
	TierSourceBackfill = "backfill" // set by migration for an invalid tier
)

// MaxBulkTierMove bounds how many vendors one bulk move takes, so a single
// request can't lock the whole vendors table. Admins move more in batches.
const MaxBulkTierMove = 500

// TierReasonMax is the longest note an admin can leave with a tier change.
const TierReasonMax = 500

// VendorTierChange is one change of a vendor's tier: when, who and from
// what to what.
type VendorTierChange struct {
	ID             int64     `json:"id"`
	VendorID       string    `json:"vendorId"`
	FromTier       string    `json:"fromTier"`
	ToTier         string    `json:"toTier"`
	Source         string    `json:"source"`
	Reason         string    `json:"reason,omitempty"`
	ChangedBy      *string   `json:"changedBy,omitempty"`
	ChangedByEmail string    `json:"changedByEmail,omitempty"`
	ChangedByName  string    `json:"changedByName,omitempty"`
	CreatedAt      time.Time `json:"createdAt"`
}
