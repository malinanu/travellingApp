package domain

import (
	"strings"
	"sync"
)

// VendorSegmentInfo is one row of the vendor_segments table: a group of
// categories (Food & Drink, Things to do, ...) as admin-managed data.
// PinTone is a key of the app's pin palette (see PinTones).
type VendorSegmentInfo struct {
	ID          VendorSegment `json:"id"`
	Label       string        `json:"label"`
	PinTone     string        `json:"pinTone"`
	Sort        int           `json:"sort"`
	Onboardable bool          `json:"onboardable"`
	Active      bool          `json:"active"`
}

// ReviewDimension is one review sub-rating question (row of
// review_dimensions). Icon is a Lucide icon name.
type ReviewDimension struct {
	ID     string `json:"id"`
	Label  string `json:"label"`
	Icon   string `json:"icon"`
	Sort   int    `json:"sort"`
	Active bool   `json:"active"`
}

// PinTones are the pin colours a segment can use; they mirror the keys of
// app/lib/core/theme/palette.dart's pinTones.
var PinTones = []string{"coral", "sun", "plum", "clay", "teal"}

// ValidPinTone reports whether t is one of PinTones.
func ValidPinTone(t string) bool {
	for _, p := range PinTones {
		if p == t {
			return true
		}
	}
	return false
}

var (
	segmentsMu     sync.RWMutex
	vendorSegments []VendorSegmentInfo
)

// InitVendorSegments loads the segment list (from the vendor_segments
// table) for the lookups below.
func InitVendorSegments(segs []VendorSegmentInfo) {
	segmentsMu.Lock()
	defer segmentsMu.Unlock()
	vendorSegments = append([]VendorSegmentInfo(nil), segs...)
}

// PutVendorSegment adds or replaces one loaded segment after an admin edit.
func PutVendorSegment(seg VendorSegmentInfo) {
	segmentsMu.Lock()
	defer segmentsMu.Unlock()
	for i, s := range vendorSegments {
		if s.ID == seg.ID {
			vendorSegments[i] = seg
			return
		}
	}
	vendorSegments = append(vendorSegments, seg)
}

// SegmentByID returns a loaded segment.
func SegmentByID(id string) (VendorSegmentInfo, bool) {
	segmentsMu.RLock()
	defer segmentsMu.RUnlock()
	id = strings.TrimSpace(id)
	for _, s := range vendorSegments {
		if string(s.ID) == id {
			return s, true
		}
	}
	return VendorSegmentInfo{}, false
}

// SegmentOnboardable reports whether a business can sign up under a
// category of this segment: the loaded segment is active and onboardable.
// Before segments are loaded (or for a segment the table doesn't hold) it
// falls back to the built-in rule: everything but SegmentFuture.
func SegmentOnboardable(seg VendorSegment) bool {
	if s, ok := SegmentByID(string(seg)); ok {
		return s.Active && s.Onboardable
	}
	return seg != SegmentFuture && seg != ""
}
