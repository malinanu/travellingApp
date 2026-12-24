package domain

import "time"

// Push campaign statuses.
const (
	PushDraft     = "draft"
	PushScheduled = "scheduled"
	PushSending   = "sending"
	PushSent      = "sent"
	PushCancelled = "cancelled"
	PushFailed    = "failed"
)

// PushAudience says who a push campaign goes to. Empty Platforms means
// every platform; LastActiveDays 0 means everyone, otherwise only accounts
// that used the app within that many days.
type PushAudience struct {
	Roles          []Role   `json:"roles"`
	Platforms      []string `json:"platforms"`
	LastActiveDays int      `json:"lastActiveDays"`
}

// PushCampaign is one admin-written push notification.
type PushCampaign struct {
	ID            string       `json:"id"`
	Title         string       `json:"title"`
	Body          string       `json:"body"`
	Route         string       `json:"route"`
	Audience      PushAudience `json:"audience"`
	Status        string       `json:"status"`
	ScheduledAt   *time.Time   `json:"scheduledAt,omitempty"`
	StartedAt     *time.Time   `json:"startedAt,omitempty"`
	FinishedAt    *time.Time   `json:"finishedAt,omitempty"`
	Recipients    int          `json:"recipients"`
	Devices       int          `json:"devices"`
	SentCount     int          `json:"sentCount"`
	FailedCount   int          `json:"failedCount"`
	RemovedTokens int          `json:"removedTokens"`
	Error         string       `json:"error,omitempty"`
	CreatedBy     string       `json:"createdBy,omitempty"`
	CreatedByName string       `json:"createdByName,omitempty"`
	CreatedAt     time.Time    `json:"createdAt"`
	UpdatedAt     time.Time    `json:"updatedAt"`
}

// PushTarget is one device a campaign is sent to.
type PushTarget struct {
	UserID   string
	Token    string
	DeviceID string // user_push_tokens.id, for the delivery log
	Platform string
}
