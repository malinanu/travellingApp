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
	// QueueTranscripts holds the long audio transcription jobs, so a batch
	// of audiobooks can't take every slot from email and push.
	QueueTranscripts = "transcripts"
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

// Message sends one business-initiated WhatsApp or SMS message through
// messaging.Notifier, which picks the channel from the admin settings.
// The fields mirror messaging.Message (this package can't import it).
type Message struct {
	MessageKind    string   `json:"kind"`
	Phone          string   `json:"phone"`
	SMSText        string   `json:"sms_text,omitempty"`
	TemplateParams []string `json:"template_params,omitempty"`
}

func (Message) Kind() string { return "message.send" }

func (Message) InsertOpts() river.InsertOpts {
	return river.InsertOpts{Queue: QueueDefault, MaxAttempts: 5}
}

// EmailMessage sends one email from the email log (email_messages). The
// row holds the address, subject and body; the job only carries its id,
// so no email content sits in the jobs table. It is inserted in the same
// transaction as the row (Store.QueueEmail).
type EmailMessage struct {
	MessageID string `json:"message_id" river:"unique"`
}

func (EmailMessage) Kind() string { return "email.message" }

func (EmailMessage) InsertOpts() river.InsertOpts {
	return river.InsertOpts{
		Queue: QueueDefault,
		// attempt^4 seconds of backoff: 10 attempts cover about 3 hours of
		// provider outage.
		MaxAttempts: 10,
		UniqueOpts:  river.UniqueOpts{ByArgs: true, ByState: ActiveStates},
	}
}

// UserPush sends a push notification to every device of one user.
// Push delivery isn't idempotent on the device, so it isn't retried after
// a send: MaxAttempts only covers a crash or timeout before sending.
// Category, when set, is a traveller push category (domain.PushCategory*):
// the push goes out only if the user has that switch on.
type UserPush struct {
	UserID   string            `json:"user_id"`
	Category string            `json:"category,omitempty"`
	Title    string            `json:"title"`
	Body     string            `json:"body"`
	Data     map[string]string `json:"data,omitempty"`
}

func (UserPush) Kind() string { return "push.user" }

func (UserPush) InsertOpts() river.InsertOpts {
	return river.InsertOpts{Queue: QueueDefault, MaxAttempts: 2}
}

// FlashSalePush sends one vendor's flash sale to every device of the
// travellers seen near (Lat, Lng) on Day (YYYY-MM-DD, Sri Lanka) who have
// flash sale pushes on, in FCM batches. Not retried: a second run could
// notify people twice.
type FlashSalePush struct {
	VendorID string            `json:"vendor_id"`
	Lat      float64           `json:"lat"`
	Lng      float64           `json:"lng"`
	RadiusKm float64           `json:"radius_km"`
	Day      string            `json:"day"`
	Title    string            `json:"title"`
	Body     string            `json:"body"`
	Data     map[string]string `json:"data,omitempty"`
}

func (FlashSalePush) Kind() string { return "push.flash_sale" }

func (FlashSalePush) InsertOpts() river.InsertOpts {
	return river.InsertOpts{Queue: QueueDefault, MaxAttempts: 1}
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

// Transcript makes the transcript of one audio guide upload with Gemini
// (content_transcripts holds its state; the worker is in
// internal/http/transcript_job.go). Unique by post and recording while
// active: re-queueing the same upload doesn't run it twice, and a new
// upload gets a job of its own (the old one then finds its audio replaced
// and stops).
type Transcript struct {
	ContentID string `json:"content_id" river:"unique"`
	AudioPath string `json:"audio_path" river:"unique"`
}

func (Transcript) Kind() string { return "transcript.audio" }

func (Transcript) InsertOpts() river.InsertOpts {
	return river.InsertOpts{
		Queue: QueueTranscripts,
		// A Gemini outage or quota pause is ridden out over these tries;
		// the worker spaces them 10, 20 and 30 minutes apart.
		MaxAttempts: TranscriptMaxAttempts,
		UniqueOpts:  river.UniqueOpts{ByArgs: true, ByState: ActiveStates},
	}
}

// TranscriptMaxAttempts caps tries per recording.
const TranscriptMaxAttempts = 4

// ---- scheduled jobs ----

// Scheduled runs one pass of a named periodic task (see the task table in
// internal/http/river_jobs.go). Unique by task across ActiveStates, so a
// pass that's still running (or waiting to retry) makes the next tick a
// no-op rather than a second concurrent pass, on any number of workers.
type Scheduled struct {
	Task string `json:"task" river:"unique"`
	// Manual marks an admin's Run now, which runs even while the task is
	// paused. Not part of the unique key.
	Manual bool `json:"manual,omitempty"`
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
