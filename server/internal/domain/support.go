package domain

import "time"

// Support ticket audiences, categories and statuses (support_tickets).
const (
	SupportAudienceTraveller = "traveller"
	SupportAudienceVendor    = "vendor"

	SupportStatusOpen     = "open"     // waiting on staff
	SupportStatusAnswered = "answered" // waiting on the user
	SupportStatusClosed   = "closed"   // resolved
)

// SupportCategories are the ticket categories, in the order the app lists them.
var SupportCategories = []string{"booking", "payment", "account", "place_info", "other"}

// ValidSupportCategory reports whether c is a known ticket category.
func ValidSupportCategory(c string) bool {
	for _, k := range SupportCategories {
		if k == c {
			return true
		}
	}
	return false
}

// ValidSupportStatus reports whether s is a ticket status.
func ValidSupportStatus(s string) bool {
	return s == SupportStatusOpen || s == SupportStatusAnswered || s == SupportStatusClosed
}

// SupportMessage is one message in a ticket's thread.
type SupportMessage struct {
	ID            string    `json:"id"`
	TicketID      string    `json:"ticketId"`
	AuthorID      *string   `json:"authorId,omitempty"`
	AuthorName    string    `json:"authorName,omitempty"`
	AuthorKind    string    `json:"authorKind"` // user | staff
	Body          string    `json:"body"`
	Internal      bool      `json:"internal"` // staff-only note
	AttachmentURL string    `json:"attachmentUrl,omitempty"`
	CreatedAt     time.Time `json:"createdAt"`
}

// SupportCannedReply is a saved reply admins can drop into a ticket.
type SupportCannedReply struct {
	ID        string    `json:"id"`
	Title     string    `json:"title"`
	Body      string    `json:"body"`
	CreatedBy *string   `json:"createdBy,omitempty"`
	CreatedAt time.Time `json:"createdAt"`
	UpdatedAt time.Time `json:"updatedAt"`
}

// SupportTicketFilter narrows the admin inbox list.
type SupportTicketFilter struct {
	Audience string // "" = all
	Category string
	Status   string
	// Assignee: "" = anyone, "none" = unassigned, else a user ID.
	Assignee string
	// OverdueBefore, when set, keeps open tickets waiting since before it.
	OverdueBefore *time.Time
	Limit         int
}

// SupportBookingSummary is what the admin ticket view shows of a linked booking.
type SupportBookingSummary struct {
	ID            string     `json:"id"`
	Code          string     `json:"code"`
	Status        string     `json:"status"`
	PaymentStatus string     `json:"paymentStatus"`
	AmountMinor   int64      `json:"amountMinor"`
	RefundedMinor int64      `json:"refundedMinor"`
	Currency      string     `json:"currency"`
	StartAt       time.Time  `json:"startAt"`
	VendorID      string     `json:"vendorId"`
	VendorName    string     `json:"vendorName"`
	PlaceID       string     `json:"placeId"`
	CancelledAt   *time.Time `json:"cancelledAt,omitempty"`
}

// SupportAssignee is an admin a ticket can be assigned to.
type SupportAssignee struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Email string `json:"email"`
}
