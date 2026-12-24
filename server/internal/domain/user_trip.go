package domain

import (
	"encoding/json"
	"time"
)

// UserTrip is one of a traveller's trips (user_trips, migration 140). A
// traveller can keep several; IsCurrent marks the one the app's trip
// planner shows (GET/PUT /me/trip). Doc is the app's whole trip document
// (Trip.toJson()), kept as sent; it is only returned for a single trip.
type UserTrip struct {
	ID         string          `json:"id"`
	OwnerID    string          `json:"-"`
	Name       string          `json:"name"`
	StartDate  string          `json:"startDate"` // "YYYY-MM-DD", "" when unset
	EndDate    string          `json:"endDate"`
	Party      string          `json:"party"` // "", solo, couple, family, friends
	Interests  []string        `json:"interests"`
	BudgetTier *int            `json:"budgetTier"` // 1-4, null when unset
	Pace       string          `json:"pace"`       // "", relaxed, balanced, packed
	IsCurrent  bool            `json:"isCurrent"`
	Stops      []TripStop      `json:"stops"`
	Items      []TripItem      `json:"items"`
	Doc        json.RawMessage `json:"doc,omitempty"`
	CreatedAt  time.Time       `json:"createdAt"`
	UpdatedAt  time.Time       `json:"updatedAt"`
}

// TripStop is a place the trip stays, in order (Kandy 10-12 Jan, then Ella).
// DestinationID is a destination id (the app's hyphen area ids: kandy,
// nuwara-eliya, ...) or "" for a place typed in by name (BaseLabel).
type TripStop struct {
	ID            string   `json:"id"`
	DestinationID string   `json:"destinationId"`
	Lat           *float64 `json:"lat"`
	Lng           *float64 `json:"lng"`
	StartDate     string   `json:"startDate"`
	EndDate       string   `json:"endDate"`
	BaseLabel     string   `json:"baseLabel,omitempty"`
}

// TripItem is one thing planned on a day of a trip: a place, a content item
// (an audio guide story) or a typed-in line. Time is minutes since midnight.
type TripItem struct {
	ID        string    `json:"id"`
	Date      string    `json:"date"`
	Slot      string    `json:"slot"`
	Time      *int      `json:"time"`
	PlaceID   string    `json:"placeId,omitempty"`
	ContentID string    `json:"contentId,omitempty"`
	Custom    string    `json:"custom,omitempty"`
	By        string    `json:"by"`
	Skipped   bool      `json:"skipped"`
	CreatedAt time.Time `json:"createdAt"`
}

// TripFeedback is a pick, skip or swap of a suggested place on a trip day.
type TripFeedback struct {
	ID        int64     `json:"id"`
	TripID    string    `json:"tripId"`
	UserID    string    `json:"-"`
	PlaceID   string    `json:"placeId"`
	Action    string    `json:"action"` // pick, skip, swap
	Slot      string    `json:"slot"`
	Date      string    `json:"date"`
	CreatedAt time.Time `json:"createdAt"`
}
