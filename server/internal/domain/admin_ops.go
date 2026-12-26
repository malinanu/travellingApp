package domain

import "time"

// ContentReport is a traveller-submitted report against a place, review, or photo.
type ContentReport struct {
	ID             string     `json:"id"`
	TargetType     string     `json:"targetType"` // place | review | photo
	TargetID       string     `json:"targetId"`
	PlaceID        string     `json:"placeId"`
	ReporterID     string     `json:"reporterId"`
	ReporterName   string     `json:"reporterName,omitempty"`
	Reason         string     `json:"reason"` // wrong_info | closed | inappropriate | spam
	Details        string     `json:"details"`
	Status         string     `json:"status"` // open | resolved | dismissed
	ResolvedBy     *string    `json:"resolvedBy,omitempty"`
	ResolutionNote string     `json:"resolutionNote,omitempty"`
	ResolvedAt     *time.Time `json:"resolvedAt,omitempty"`
	CreatedAt      time.Time  `json:"createdAt"`
	// AuthorID is who posted the reported review or photo (empty for a
	// place), so the queue can suspend them in one step.
	AuthorID     string `json:"authorId,omitempty"`
	AuthorName   string `json:"authorName,omitempty"`
	AuthorStatus string `json:"authorStatus,omitempty"`
}

// SupportTicket is a traveller or vendor question answered by Spotto admins
// in the shared Support inbox (see support.go for the thread types).
type SupportTicket struct {
	ID         string     `json:"id"`
	VendorID   *string    `json:"vendorId,omitempty"`
	VendorName string     `json:"vendorName,omitempty"`
	UserID     string     `json:"userId"`
	UserEmail  string     `json:"userEmail,omitempty"`
	UserName   string     `json:"userName,omitempty"`
	Subject    string     `json:"subject"`
	Message    string     `json:"message"`              // the opening message
	Status     string     `json:"status"`               // open | answered (waiting on user) | closed (resolved)
	AdminReply string     `json:"adminReply,omitempty"` // latest public staff reply
	RepliedBy  *string    `json:"repliedBy,omitempty"`
	RepliedAt  *time.Time `json:"repliedAt,omitempty"`
	CreatedAt  time.Time  `json:"createdAt"`
	UpdatedAt  time.Time  `json:"updatedAt"`

	Audience      string     `json:"audience"` // traveller | vendor
	Category      string     `json:"category"` // booking | payment | account | place_info | other
	BookingID     *string    `json:"bookingId,omitempty"`
	BookingCode   string     `json:"bookingCode,omitempty"`
	PlaceID       string     `json:"placeId,omitempty"`
	PlaceName     string     `json:"placeName,omitempty"`
	AssigneeID    *string    `json:"assigneeId,omitempty"`
	AssigneeName  string     `json:"assigneeName,omitempty"`
	AwaitingSince *time.Time `json:"awaitingSince,omitempty"`
	// Overdue: open and waiting on staff longer than the SLA (computed).
	Overdue bool `json:"overdue"`
}

// AdminGrowthPoint is one daily or weekly bucket on the admin growth chart.
type AdminGrowthPoint struct {
	Bucket          string `json:"bucket"`
	NewUsers        int    `json:"newUsers"`
	ActiveUsers     int    `json:"activeUsers"`
	ApprovedVendors int    `json:"approvedVendors"`
	Claims          int    `json:"claims"`
	Redemptions     int    `json:"redemptions"`
	Bookings        int    `json:"bookings"`
	RevenueMinor    int64  `json:"revenueMinor"`
}
