// Package bgjobs holds the argument types of Spotto's background jobs.
//
// Jobs live in Postgres (River, github.com/riverqueue/river): the API only
// inserts them, often in the same transaction as the write that caused
// them, and the worker binary (cmd/worker) is the only process that works
// them. A job inserted by a request survives a restart of either process,
// is retried with backoff when it fails, and has a timeout and panic
// recovery of its own.
//
// This package only describes jobs; the workers that run them live next to
// the code they call (internal/http/river_jobs.go). It imports nothing from
// the rest of the server so the store can insert jobs inside its own
// transactions without an import cycle.
package bgjobs

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/riverqueue/river"
	"github.com/riverqueue/river/rivertype"
)

// Queues. Request-triggered work (email, push, gateway calls) and the
// scheduled sweeps get separate queues so a slow sweep can never hold up a
// password-reset email.
const (
	QueueDefault   = river.QueueDefault
	QueueScheduled = "scheduled"
)

// ActiveStates is the unique-state set used to say "at most one of these
// queued or running at a time": a duplicate is refused while a matching job
// waits, runs or waits for a retry, and allowed again once it has finished.
var ActiveStates = []rivertype.JobState{
	rivertype.JobStateAvailable,
	rivertype.JobStatePending,
	rivertype.JobStateRunning,
	rivertype.JobStateRetryable,
	rivertype.JobStateScheduled,
}

// Inserter is the part of *river.Client the request handlers need. An
// insert-only client (no queues, no workers) satisfies it in the API.
type Inserter interface {
	Insert(ctx context.Context, args river.JobArgs, opts *river.InsertOpts) (*rivertype.JobInsertResult, error)
	InsertMany(ctx context.Context, params []river.InsertManyParams) ([]*rivertype.JobInsertResult, error)
}

// TxInserter inserts a job inside the caller's transaction, so the job
// exists if and only if the transaction commits.
type TxInserter interface {
	InsertTx(ctx context.Context, tx pgx.Tx, args river.JobArgs, opts *river.InsertOpts) (*rivertype.JobInsertResult, error)
}

// ---- request-triggered jobs ----

// PushCampaign sends an admin push campaign that the admin chose to send
// now (the campaign row is already claimed as "sending"). It is not
// retried: a second run could notify people twice, and a send that stops
// midway is marked failed by the push_campaigns sweep.
type PushCampaign struct {
	CampaignID string `json:"campaign_id"`
}

func (PushCampaign) Kind() string { return "push.campaign" }

func (PushCampaign) InsertOpts() river.InsertOpts {
	return river.InsertOpts{Queue: QueueDefault, MaxAttempts: 1}
}

// Email sends one transactional email.
//
// DedupeKey, when set (with UniqueOpts on insert, see DedupeOpts), makes a
// second insert with the same key a no-op while the first is queued,
// running or recently completed. Callers that may run twice for the same
// event (a scheduler tick that crashes after enqueueing) set it.
type Email struct {
	To        string `json:"to"`
	Subject   string `json:"subject"`
	HTML      string `json:"html"`
	DedupeKey string `json:"dedupe_key,omitempty" river:"unique"`
}

func (Email) Kind() string { return "email.send" }

func (Email) InsertOpts() river.InsertOpts {
	return river.InsertOpts{Queue: QueueDefault, MaxAttempts: 8}
}

// DedupeOpts returns insert options that refuse a second Email with the
// same DedupeKey while the first one is still in the jobs table (queued,
// running, retrying, or completed within River's completed-job retention).
func DedupeOpts() *river.InsertOpts {
	return &river.InsertOpts{UniqueOpts: river.UniqueOpts{ByArgs: true}}
}

// VendorOwnerEmail emails a vendor's owner, looked up when the job runs.
// Pref names the owner notification setting that has to be on ("payouts"
// is the only one used today).
type VendorOwnerEmail struct {
	VendorID string `json:"vendor_id"`
	Subject  string `json:"subject"`
	HTML     string `json:"html"`
	Pref     string `json:"pref,omitempty"`
}

func (VendorOwnerEmail) Kind() string { return "email.vendor_owner" }

func (VendorOwnerEmail) InsertOpts() river.InsertOpts {
	return river.InsertOpts{Queue: QueueDefault, MaxAttempts: 8}
}

// UserPush sends a push notification to every device of one user.
// Push delivery isn't idempotent on the device, so it isn't retried after
// a send: MaxAttempts only covers a crash or timeout before sending.
type UserPush struct {
	UserID string            `json:"user_id"`
	Title  string            `json:"title"`
	Body   string            `json:"body"`
	Data   map[string]string `json:"data,omitempty"`
}

func (UserPush) Kind() string { return "push.user" }

func (UserPush) InsertOpts() river.InsertOpts {
	return river.InsertOpts{Queue: QueueDefault, MaxAttempts: 2}
}

// Vendor team members' push preferences (users.notify_*). A VendorTeamPush
// only reaches members with its Pref switched on.
const (
	PushPrefRedemptions = "redemptions"
	PushPrefReviews     = "reviews"
)

// VendorTeamPush sends a push notification to every member of a vendor's
// team who has Pref switched on. An empty Pref reaches everyone.
type VendorTeamPush struct {
	VendorID string            `json:"vendor_id"`
	Pref     string            `json:"pref,omitempty"`
	Title    string            `json:"title"`
	Body     string            `json:"body"`
	Data     map[string]string `json:"data,omitempty"`
}

func (VendorTeamPush) Kind() string { return "push.vendor_team" }

func (VendorTeamPush) InsertOpts() river.InsertOpts {
	return river.InsertOpts{Queue: QueueDefault, MaxAttempts: 2}
}

// PayHereCancelSubscription stops a recurring PayHere plan the vendor has
// replaced. It's inserted in the same transaction that records the new
// plan, so a crash can't leave the old plan charging. Unique by
// subscription: a repeated notify doesn't queue a second cancel.
type PayHereCancelSubscription struct {
	SubscriptionID string `json:"subscription_id" river:"unique"`
	VendorID       string `json:"vendor_id"`
}

func (PayHereCancelSubscription) Kind() string { return "payhere.cancel_subscription" }

func (PayHereCancelSubscription) InsertOpts() river.InsertOpts {
	return river.InsertOpts{
		Queue: QueueDefault,
		// River's backoff (attempt^4 seconds) spreads 12 attempts over
		// roughly a day and a half, long enough to ride out a PayHere outage.
		MaxAttempts: 12,
		UniqueOpts:  river.UniqueOpts{ByArgs: true, ByState: ActiveStates},
	}
}

// ---- scheduled jobs ----

// Scheduled runs one pass of a named periodic task (see the task table in
// internal/http/river_jobs.go). Unique by task across ActiveStates, so a
// pass that's still running (or waiting to retry) makes the next tick a
// no-op rather than a second concurrent pass, on any number of workers.
type Scheduled struct {
	Task string `json:"task" river:"unique"`
}

func (Scheduled) Kind() string { return "scheduled" }

func (Scheduled) InsertOpts() river.InsertOpts {
	return river.InsertOpts{
		Queue:       QueueScheduled,
		MaxAttempts: 3,
		UniqueOpts:  river.UniqueOpts{ByArgs: true, ByState: ActiveStates},
	}
}

// DefaultTimeout bounds a request-triggered job (an email, a push, a
// gateway call).
const DefaultTimeout = time.Minute
