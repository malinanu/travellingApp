package domain

import "time"

// AccountStatus is whether a user may sign in and post. Admins move
// traveller (and vendor staff) accounts between these.
type AccountStatus string

const (
	AccountActive    AccountStatus = "active"
	AccountSuspended AccountStatus = "suspended"
	AccountBanned    AccountStatus = "banned"
)

// Valid reports whether s is one of the known statuses.
func (s AccountStatus) Valid() bool {
	switch s {
	case AccountActive, AccountSuspended, AccountBanned:
		return true
	}
	return false
}

// AccountStanding is a user's moderation state.
type AccountStanding struct {
	Status         AccountStatus `json:"status"`
	SuspendedUntil *time.Time    `json:"suspendedUntil,omitempty"`
	Reason         string        `json:"reason,omitempty"`
	ChangedBy      *string       `json:"changedBy,omitempty"`
	ChangedAt      *time.Time    `json:"changedAt,omitempty"`
}

// Blocked reports whether the account may not sign in or post at now.
// A suspension whose date has passed no longer blocks.
func (a AccountStanding) Blocked(now time.Time) bool {
	switch a.Status {
	case AccountBanned:
		return true
	case AccountSuspended:
		return a.SuspendedUntil == nil || now.Before(*a.SuspendedUntil)
	}
	return false
}
