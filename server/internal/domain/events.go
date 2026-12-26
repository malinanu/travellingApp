package domain

import "time"

// EventStatus represents the lifecycle state of a Spotto event.
type EventStatus string

const (
	EventDraft     EventStatus = "draft"
	EventPublished EventStatus = "published"
	EventCancelled EventStatus = "cancelled"
)

// Event is a dated, recurring, or one-off community or vendor event.
type Event struct {
	ID             string      `json:"id"`
	VendorID       string      `json:"vendorId,omitempty"`
	PlaceID        string      `json:"placeId,omitempty"`
	Title          string      `json:"title"`
	Description    string      `json:"description"`
	Category       string      `json:"category"`
	StartsAt       time.Time   `json:"startsAt"`
	EndsAt         *time.Time  `json:"endsAt,omitempty"`
	RecurrenceRule string      `json:"recurrenceRule,omitempty"`
	PriceMinor     int64       `json:"priceMinor"`
	Currency       string      `json:"currency"`
	CoverURL       string      `json:"coverUrl,omitempty"`
	Status         EventStatus `json:"status"`
	IsCommunity    bool        `json:"isCommunity"`
	Lat            float64     `json:"lat"`
	Lng            float64     `json:"lng"`
	RegionID       string      `json:"regionId,omitempty"`
	VenueName      string      `json:"venueName,omitempty"`
	TicketURL      string      `json:"ticketUrl,omitempty"`
	Tags           []string    `json:"tags"`
	Featured       bool        `json:"featured"`
	CreatedBy      string      `json:"createdBy,omitempty"`
	CreatedAt      time.Time   `json:"createdAt"`
	UpdatedAt      time.Time   `json:"updatedAt"`
	DistanceKm     *float64    `json:"distanceKm,omitempty"`
}
