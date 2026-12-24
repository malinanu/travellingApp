package domain

import (
	"encoding/json"
	"time"
)

// AdminPlace is a place as the admin Spots page sees it: hidden and merged
// places included, with the fields an admin edits pulled out of Data.
type AdminPlace struct {
	ID             string          `json:"id"`
	Name           string          `json:"name"`
	VendorID       *string         `json:"vendorId,omitempty"`
	VendorStatus   string          `json:"vendorStatus,omitempty"`
	Lat            float64         `json:"lat"`
	Lng            float64         `json:"lng"`
	CategoryID     string          `json:"categoryId,omitempty"`
	Type           string          `json:"type,omitempty"`
	Region         string          `json:"region,omitempty"`
	Blurb          string          `json:"blurb,omitempty"`
	Address        string          `json:"address,omitempty"`
	Town           string          `json:"town,omitempty"`
	Source         string          `json:"source,omitempty"`
	Tags           []string        `json:"tags"`
	Reviews        int             `json:"reviews"`
	HiddenAt       *time.Time      `json:"hiddenAt,omitempty"`
	HiddenReason   string          `json:"hiddenReason,omitempty"`
	MergedInto     *string         `json:"mergedInto,omitempty"`
	MergedAt       *time.Time      `json:"mergedAt,omitempty"`
	AdminUpdatedAt *time.Time      `json:"adminUpdatedAt,omitempty"`
	Visit          *PlaceVisit     `json:"visit,omitempty"` // data.visit; nil when none
	Data           json.RawMessage `json:"-"`
}
