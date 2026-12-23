package domain

import "time"

// FieldCheckMethod is how the field team checked a business before go-live
// (spec section 6, V10).
type FieldCheckMethod string

const (
	FieldCheckVisit     FieldCheckMethod = "visit"
	FieldCheckVideoCall FieldCheckMethod = "video_call"
)

// VendorFieldCheck is the stored state of a vendor's field verification.
type VendorFieldCheck struct {
	VendorID          string           `json:"vendorId"`
	Method            FieldCheckMethod `json:"method,omitempty"`
	Notes             string           `json:"notes"`
	ConfirmedSpendLKR *int             `json:"confirmedSpendLkr,omitempty"`
	SpendConfirmedBy  string           `json:"spendConfirmedBy,omitempty"`
	SpendConfirmedAt  *time.Time       `json:"spendConfirmedAt,omitempty"`
	CompletedBy       string           `json:"completedBy,omitempty"`
	CompletedAt       *time.Time       `json:"completedAt,omitempty"`
	UpdatedBy         string           `json:"updatedBy,omitempty"`
	UpdatedAt         *time.Time       `json:"updatedAt,omitempty"`
}

// VendorFactCheck is staff's decision on one fact a vendor claimed.
type VendorFactCheck struct {
	FactID     string    `json:"factId"`
	Verified   bool      `json:"verified"`
	VerifiedBy string    `json:"verifiedBy"`
	VerifiedAt time.Time `json:"verifiedAt"`
}

// VendorPhotoCheck is staff's decision on one vendor photo.
type VendorPhotoCheck struct {
	MediaID   string    `json:"mediaId"`
	Approved  bool      `json:"approved"`
	CheckedBy string    `json:"checkedBy"`
	CheckedAt time.Time `json:"checkedAt"`
}
