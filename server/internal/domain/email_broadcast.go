package domain

import "time"

// Email broadcast statuses (email_broadcasts.status).
const (
	BroadcastDraft     = "draft"
	BroadcastScheduled = "scheduled"
	BroadcastSending   = "sending"
	BroadcastSent      = "sent"
	BroadcastStopped   = "stopped"
	BroadcastCancelled = "cancelled"
)

// Broadcast audience kinds. A broadcast goes to exactly one of them.
const (
	AudienceTravellers = "travellers"
	AudienceVendors    = "vendors"
	AudienceNewsletter = "newsletter"
)

// AudienceSegment says who an admin broadcast reaches. Only people who
// opted in are ever included (travellers with "News and offers" on,
// vendor owners with "Growth tips" on, confirmed newsletter subscribers);
// the filters narrow that further. An empty filter means "any".
//
// Traveller filters: Areas are trip destination ids (destinations.id) a
// current or upcoming trip stays at; Countries are home countries;
// Interests match any of the traveller's interests; LastActiveDays keeps
// accounts used within that many days (0 = everyone). Vendor filters:
// Plans are package slugs (vendors.tier), Categories vendor categories,
// Statuses vendor statuses (empty = approved only).
//
// The push composer's audience (PushAudience) covers roles, platforms and
// last active; this segment is built so the push composer can adopt the
// same filters.
type AudienceSegment struct {
	Kind           string   `json:"kind"`
	Areas          []string `json:"areas,omitempty"`
	Countries      []string `json:"countries,omitempty"`
	Interests      []string `json:"interests,omitempty"`
	LastActiveDays int      `json:"lastActiveDays,omitempty"`
	Plans          []string `json:"plans,omitempty"`
	Categories     []string `json:"categories,omitempty"`
	Statuses       []string `json:"statuses,omitempty"`
}

// EmailBroadcast is one admin-written email to an audience.
type EmailBroadcast struct {
	ID          string          `json:"id"`
	Subject     string          `json:"subject"`
	Preheader   string          `json:"preheader"`
	Title       string          `json:"title"`
	Body        string          `json:"body"`
	ButtonLabel string          `json:"buttonLabel"`
	ButtonURL   string          `json:"buttonUrl"`
	Note        string          `json:"note"`
	Audience    AudienceSegment `json:"audience"`
	Status      string          `json:"status"`
	ScheduledAt *time.Time      `json:"scheduledAt,omitempty"`
	StartedAt   *time.Time      `json:"startedAt,omitempty"`
	FinishedAt  *time.Time      `json:"finishedAt,omitempty"`
	Recipients  int             `json:"recipients"`
	Error       string          `json:"error,omitempty"`
	CreatedBy   string          `json:"createdBy,omitempty"`
	// CreatedByName is the admin's name or email, for the list.
	CreatedByName string         `json:"createdByName,omitempty"`
	CreatedAt     time.Time      `json:"createdAt"`
	UpdatedAt     time.Time      `json:"updatedAt"`
	Stats         BroadcastStats `json:"stats"`
}

// BroadcastStats counts what happened to a broadcast's emails, from the
// email log. Waiting covers recipients not yet queued and emails queued
// but not yet handed to the provider. Sent counts every email the
// provider accepted (so it includes Delivered, Bounced and Complained).
// NotSent is suppressed, unsubscribed before sending, or no provider.
type BroadcastStats struct {
	Waiting      int `json:"waiting"`
	Sent         int `json:"sent"`
	Delivered    int `json:"delivered"`
	Bounced      int `json:"bounced"`
	Complained   int `json:"complained"`
	Failed       int `json:"failed"`
	NotSent      int `json:"notSent"`
	Unsubscribed int `json:"unsubscribed"`
}

// BroadcastRecipient is one queued-or-not recipient with the address to
// send to, as the sender reads it.
type BroadcastRecipient struct {
	Key     string
	UserID  string
	LeadID  string
	Address string
}
