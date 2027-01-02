package httpapi

// Background jobs on River (see internal/bgjobs for the why).
//
// The API process builds an insert-only River client: request handlers
// queue work with s.enqueue and never run it. cmd/worker builds a full
// client with NewWorkerClient, which works the request-triggered jobs and
// runs every periodic task in scheduledTasks. River elects one worker as
// leader to insert periodic jobs, and every periodic job is unique by task
// while queued or running, so running more than one worker replica never
// runs the same sweep twice at once.

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/riverqueue/river"
	"github.com/riverqueue/river/riverdriver/riverpgxv5"

	"github.com/spotto/server/internal/bgjobs"
	"github.com/spotto/server/internal/domain"
	"github.com/spotto/server/internal/messaging"
	"github.com/spotto/server/internal/store/postgres"
)

// newInsertOnlyClient is the API's River client: no queues or workers, so
// it can only insert. Nil when there's no database (unit tests).
func newInsertOnlyClient(store *postgres.Store) *river.Client[pgx.Tx] {
	if store == nil || store.Pool == nil {
		return nil
	}
	client, err := river.NewClient(riverpgxv5.New(store.Pool), &river.Config{})
	if err != nil {
		// Only a bad config gets here, which is a programming error.
		log.Fatalf("river: insert-only client: %v", err)
	}
	// The store queues jobs inside its own transactions (the PayHere cancel
	// on a plan switch), so the job exists exactly when the write commits.
	store.Jobs = client
	return client
}

// enqueue queues one job. A failure to queue is logged, never returned:
// the request that triggered it has already done its real work.
func (s *Server) enqueue(ctx context.Context, args river.JobArgs, opts *river.InsertOpts) {
	if s.River == nil {
		log.Printf("jobs: no job queue configured, dropping %s", args.Kind())
		return
	}
	// The request may be finishing; the insert shouldn't fail with it.
	ictx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	if _, err := s.River.Insert(ictx, args, opts); err != nil {
		log.Printf("jobs: queue job failed, it will not run (kind=%s): %v", args.Kind(), err)
	}
}

// enqueueMany queues a batch in one round trip.
func (s *Server) enqueueMany(ctx context.Context, params []river.InsertManyParams) {
	if len(params) == 0 {
		return
	}
	if s.River == nil {
		log.Printf("jobs: no job queue configured, dropping %d %s jobs", len(params), params[0].Args.Kind())
		return
	}
	ictx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 15*time.Second)
	defer cancel()
	if _, err := s.River.InsertMany(ictx, params); err != nil {
		log.Printf("jobs: queue %d jobs failed, they will not run (kind=%s): %v", len(params), params[0].Args.Kind(), err)
	}
}

// ---- workers for request-triggered jobs ----

type pushCampaignWorker struct {
	river.WorkerDefaults[bgjobs.PushCampaign]
	s *Server
}

func (w *pushCampaignWorker) Timeout(*river.Job[bgjobs.PushCampaign]) time.Duration {
	return pushStaleAfter
}

func (w *pushCampaignWorker) Work(ctx context.Context, job *river.Job[bgjobs.PushCampaign]) error {
	return w.s.DeliverPushCampaign(ctx, job.Args.CampaignID)
}

// EnqueueMessage queues a WhatsApp/SMS send (messaging.Enqueuer).
func (s *Server) EnqueueMessage(ctx context.Context, m messaging.Message) {
	s.enqueue(ctx, bgjobs.Message{MessageKind: m.Kind, Phone: m.Phone, SMSText: m.SMSText, TemplateParams: m.TemplateParams}, nil)
}

type messageWorker struct {
	river.WorkerDefaults[bgjobs.Message]
	s *Server
}

func (w *messageWorker) Timeout(*river.Job[bgjobs.Message]) time.Duration {
	return bgjobs.DefaultTimeout
}

func (w *messageWorker) Work(ctx context.Context, job *river.Job[bgjobs.Message]) error {
	_, err := w.s.Messages.Send(ctx, messaging.Message{
		Kind: job.Args.MessageKind, Phone: job.Args.Phone, SMSText: job.Args.SMSText, TemplateParams: job.Args.TemplateParams,
	})
	if errors.Is(err, messaging.ErrNoChannel) {
		// No channel will appear by retrying; Send has logged it.
		return river.JobCancel(err)
	}
	if err != nil {
		return fmt.Errorf("send %s message (attempt %d/%d): %w", job.Args.MessageKind, job.Attempt, job.MaxAttempts, err)
	}
	return nil
}

type userPushWorker struct {
	river.WorkerDefaults[bgjobs.UserPush]
	s *Server
}

func (w *userPushWorker) Timeout(*river.Job[bgjobs.UserPush]) time.Duration { return 30 * time.Second }

func (w *userPushWorker) Work(ctx context.Context, job *river.Job[bgjobs.UserPush]) error {
	if job.Args.Category != "" {
		return w.s.SendTravellerPush(ctx, job.Args.UserID, job.Args.Category, job.Args.Title, job.Args.Body, job.Args.Data)
	}
	return w.s.SendUserPushNotification(ctx, job.Args.UserID, job.Args.Title, job.Args.Body, job.Args.Data)
}

type vendorTeamPushWorker struct {
	river.WorkerDefaults[bgjobs.VendorTeamPush]
	s *Server
}

func (w *vendorTeamPushWorker) Timeout(*river.Job[bgjobs.VendorTeamPush]) time.Duration {
	return bgjobs.DefaultTimeout
}

func (w *vendorTeamPushWorker) Work(ctx context.Context, job *river.Job[bgjobs.VendorTeamPush]) error {
	team, err := w.s.Store.VendorTeamMembers(ctx, job.Args.VendorID)
	if err != nil {
		return fmt.Errorf("vendor team push: load team of vendor %s: %w", job.Args.VendorID, err)
	}
	// A retry would re-send to members already reached, so a failure for
	// one member is logged rather than failing the job.
	for _, member := range team {
		if !vendorPushWanted(member, job.Args.Pref) {
			continue
		}
		if err := w.s.sendUserPush(ctx, member.ID, job.Args.VendorID, PushMessage{Title: job.Args.Title, Body: job.Args.Body, Data: job.Args.Data}); err != nil {
			log.Printf("vendor team push: send to member failed (vendor_id=%s user_id=%s): %v", job.Args.VendorID, member.ID, err)
		}
	}
	return nil
}

// vendorPushWanted reports whether a team member's settings allow a push
// of the given preference kind.
func vendorPushWanted(u domain.User, pref string) bool {
	switch pref {
	case bgjobs.PushPrefRedemptions:
		return u.NotifyRedemptions
	case bgjobs.PushPrefReviews:
		return u.NotifyReviews
	default:
		return true
	}
}

type payHereCancelWorker struct {
	river.WorkerDefaults[bgjobs.PayHereCancelSubscription]
	s *Server
}

func (w *payHereCancelWorker) Timeout(*river.Job[bgjobs.PayHereCancelSubscription]) time.Duration {
	return 30 * time.Second
}

func (w *payHereCancelWorker) Work(ctx context.Context, job *river.Job[bgjobs.PayHereCancelSubscription]) error {
	err := w.s.PayHere.CancelSubscription(ctx, job.Args.SubscriptionID)
	if err == nil {
		log.Printf("billing: cancelled replaced PayHere subscription %s for vendor=%s", job.Args.SubscriptionID, job.Args.VendorID)
		return nil
	}
	if job.Attempt >= job.MaxAttempts {
		log.Printf("billing: ALERT vendor=%s replaced plan still recurring at PayHere (subscription %s) after %d attempts, cancel it in the PayHere dashboard: %v",
			job.Args.VendorID, job.Args.SubscriptionID, job.Attempt, err)
	} else {
		log.Printf("billing: cancel PayHere subscription %s vendor=%s attempt %d/%d: %v",
			job.Args.SubscriptionID, job.Args.VendorID, job.Attempt, job.MaxAttempts, err)
	}
	return err
}

// ---- scheduled tasks ----

// scheduledTask is one periodic sweep. Its interval can be changed without
// a code change with JOB_INTERVAL_<NAME> (e.g. JOB_INTERVAL_WEATHER_WARM=1h,
// or "off" to stop it), read when the worker starts. Admins can pause it
// or override the interval within its safe bounds (job_settings.go).
type scheduledTask struct {
	name       string
	every      time.Duration
	schedule   river.PeriodicSchedule // a calendar schedule instead of every
	runOnStart bool
	timeout    time.Duration
	run        func(ctx context.Context) error
}

// scheduledTasks lists every periodic sweep the worker runs. Each run
// function is safe to run twice: they work from database state (due rows,
// unsent flags, upserts with deterministic ids), not from what a previous
// pass remembers.
func (s *Server) scheduledTasks() []scheduledTask {
	noErr := func(fn func(context.Context)) func(context.Context) error {
		return func(ctx context.Context) error { fn(ctx); return nil }
	}
	return []scheduledTask{
		{name: "holiday_check", every: holidaySchedulerInterval, runOnStart: true, timeout: 10 * time.Minute,
			run: noErr(s.runHolidayCheck)},
		{name: "weather_warm", every: weatherSchedulerInterval, runOnStart: true, timeout: 30 * time.Minute,
			run: noErr(s.runWeatherWarm)},
		{name: "br_cert", every: brCertSchedulerInterval, runOnStart: true, timeout: 30 * time.Minute,
			run: noErr(s.runBRCertSweep)},
		{name: "booking_reminders", every: bookingReminderSchedulerInterval, runOnStart: true, timeout: 15 * time.Minute,
			run: s.runBookingReminderCheck},
		{name: "booking_holds", every: bookingHoldSchedulerInterval, timeout: 5 * time.Minute,
			run: s.runBookingHolds},
		{name: "email_retention", every: 24 * time.Hour, timeout: 10 * time.Minute,
			run: s.runEmailRetention},
		{name: emailHealthTask, every: emailHealthInterval, runOnStart: true, timeout: 5 * time.Minute,
			run: s.runEmailHealthCheck}, // email_health.go
		{name: "offer_schedules", every: offerSchedulerInterval, timeout: 5 * time.Minute,
			run: s.runOfferAndAdSchedules},
		{name: "place_hours", every: placeHoursInterval, runOnStart: true, timeout: 5 * time.Minute,
			run: func(ctx context.Context) error { s.RefreshPlaceHours(ctx, time.Now()); return nil }},
		{name: "payouts", schedule: payoutSchedule{}, timeout: payoutRunTimeout,
			run: s.runScheduledPayouts},
		{name: "payout_catchup", every: payoutCatchupInterval, runOnStart: true, timeout: payoutRunTimeout,
			run: s.runPayoutCatchup},
		{name: "vendor_reports", every: vendorReportSchedulerInterval, runOnStart: true, timeout: time.Hour,
			run: func(ctx context.Context) error { s.RunVendorReports(ctx, time.Now()); return nil }},
		{name: "billing_expiry", every: billingSchedulerInterval, runOnStart: true, timeout: 15 * time.Minute,
			run: func(ctx context.Context) error { s.RunBillingExpiry(ctx, time.Now()); return nil }},
		{name: dealsFreePeriodTask, every: dealsFreePeriodInterval, runOnStart: true, timeout: 15 * time.Minute,
			run: s.runDealsFreePeriod}, // deals_free_period.go
		{name: "housekeeping", every: housekeepingInterval, runOnStart: true, timeout: 15 * time.Minute,
			run: func(ctx context.Context) error { s.RunHousekeeping(ctx, time.Now()); return nil }},
		{name: "outbox_retention", every: outboxRetentionInterval, runOnStart: true, timeout: 15 * time.Minute,
			run: func(ctx context.Context) error { return s.RunOutboxRetention(ctx, time.Now()) }},
		{name: "presence_prune", every: 24 * time.Hour, runOnStart: true, timeout: 15 * time.Minute,
			run: s.runPresencePrune},
		{name: seedPhotoPurgeTask, every: 6 * time.Hour, runOnStart: true, timeout: 30 * time.Minute,
			run: s.runSeedPhotoPurge}, // seed_photo_purge.go; does nothing unless PURGE_SEED_GOOGLE_PHOTOS is set
		{name: "thumbnails", every: thumbnailWorkerInterval, runOnStart: true, timeout: 5 * time.Minute,
			run: noErr(s.runThumbnailSweep)},
		{name: "embeddings", every: embeddingWorkerInterval, runOnStart: true, timeout: 10 * time.Minute,
			run: noErr(s.runEmbeddingSweep)},
		{name: "inspiration", every: inspirationWorkerInterval, runOnStart: true,
			timeout: 3*inspirationJobTimeout + time.Minute, run: noErr(s.runInspirationSweep)},
		{name: "inspiration_requeue_stuck", every: 5 * time.Minute, runOnStart: true, timeout: time.Minute,
			run: s.requeueStuckExtractions},
		{name: "fx_refresh", every: fxRefreshInterval, runOnStart: true, timeout: 2 * time.Minute,
			run: s.runFxRefresh},
		{name: "analytics_mv", every: 5 * time.Minute, timeout: 10 * time.Minute,
			run: s.Store.RefreshVendorDailyStatsMV},
		{name: investorMetricsTask, every: time.Hour, runOnStart: true, timeout: 30 * time.Minute,
			run: s.runInvestorMetricsRollup}, // investor_metrics.go
		{name: "push_campaigns", every: pushSchedulerTick, timeout: pushStaleAfter,
			run: s.runPushCampaigns},
		{name: broadcastTaskName, every: broadcastTick, timeout: 5 * time.Minute, // email_broadcasts.go
			run: s.runEmailBroadcasts},
		{name: "push_log_retention", every: 24 * time.Hour, runOnStart: true, timeout: 15 * time.Minute,
			run: s.runPushLogRetention},
		{name: "vendor_insights", schedule: insightsSchedule{}, runOnStart: true, timeout: 30 * time.Minute,
			run: s.runVendorInsights},
		{name: "transcript_backfill", every: 10 * time.Minute, runOnStart: true, timeout: 2 * time.Minute,
			run: s.runTranscriptBackfill},
		{name: vendorPlaceBackfillTask, every: 24 * time.Hour, runOnStart: true, timeout: 10 * time.Minute,
			run: s.runVendorPlaceBackfill}, // vendor_place_backfill.go
		{name: paymentReconTask, every: paymentReconInterval, runOnStart: true, timeout: 30 * time.Minute,
			run: s.runPaymentReconcile},
		{name: dataRetentionTask, schedule: dataRetentionSchedule{}, timeout: time.Hour, // data_retention.go
			run: func(ctx context.Context) error { return s.RunDataRetention(ctx, time.Now()) }},
		{name: r2OrphanTask, schedule: r2OrphanSchedule{}, timeout: 90 * time.Minute, // r2_orphans.go
			run: func(ctx context.Context) error { return s.RunR2OrphanReport(ctx, time.Now()) }},
		{name: reelCookieTask, every: reelCookieCheckInterval, runOnStart: true, timeout: 2 * time.Minute,
			run: s.runReelCookieCheck}, // reel_queue.go
		{name: "retention_emails", every: time.Hour, runOnStart: true, timeout: time.Hour, // email_retention.go
			run: s.runRetentionEmails},
		{name: growthTipsBroadcastTask, every: growthTipsTaskInterval, timeout: 25 * time.Minute, // growth_tips_broadcast.go
			run: s.RunGrowthTipsBroadcasts},
		{name: "lifecycle_emails", every: lifecycleEmailsInterval, runOnStart: true, timeout: 15 * time.Minute,
			run: func(ctx context.Context) error { return s.RunLifecycleEmails(ctx, time.Now()) }}, // email_lifecycle_send.go
		{name: opsAlertsTask, every: opsAlertsInterval, timeout: 5 * time.Minute, // ops_alerts.go
			run: func(ctx context.Context) error { return s.RunOpsAlerts(ctx, time.Now()) }},
		{name: textLKBalanceTask, every: textLKBalanceInterval, runOnStart: true, timeout: 2 * time.Minute,
			run: s.runTextLKBalanceCheck}, // sms_health.go
		{name: postVisitPushTask, every: postVisitPushInterval, timeout: 5 * time.Minute,
			run: s.runPostVisitPush}, // post_visit_push.go
		{name: engineLearningTask, every: engineLearningInterval, timeout: engineLearningBudget + 5*time.Minute,
			run: s.runEngineLearning}, // engine_learning.go
		{name: tasteTask, every: tasteInterval, timeout: tasteBudget + 15*time.Minute,
			run: s.runTasteProfiles}, // taste.go
		{name: vendorDealReportTask, every: vendorDealReportInterval, runOnStart: true, timeout: time.Hour,
			run: s.runVendorDealReports}, // deal_report.go
	}
}

func (s *Server) runBookingHolds(ctx context.Context) error {
	var errs []error
	if n, err := s.Store.ExpireBookingHolds(ctx); err != nil {
		errs = append(errs, fmt.Errorf("booking holds: %w", err))
	} else if n > 0 {
		log.Printf("booking holds: %d unpaid booking(s) expired", n)
	}
	// Refunds recorded but never sent to the gateway (the process stopped
	// in between) are picked up here.
	if stuck, err := s.Store.StaleRequestedRefunds(ctx, staleRefundAge); err != nil {
		errs = append(errs, fmt.Errorf("refund sweep: %w", err))
	} else {
		for _, rf := range stuck {
			s.processRefund(ctx, rf)
		}
	}
	return errors.Join(errs...)
}

func (s *Server) runOfferAndAdSchedules(ctx context.Context) error {
	_, err1 := s.RunOfferSchedules(ctx, time.Now())
	_, err2 := s.RunAdSchedules(ctx, time.Now())
	s.expireVendorBoosts(ctx, time.Now())
	return errors.Join(err1, err2)
}

func (s *Server) runPresencePrune(ctx context.Context) error {
	n, err := s.Store.PruneTravellerPresence(ctx, time.Now().Add(-presenceRetention))
	if err != nil {
		return fmt.Errorf("prune traveller presence: %w", err)
	}
	if n > 0 {
		log.Printf("pruned %d old traveller presence rows", n)
	}
	return nil
}

// requeueStuckExtractions puts back reel extractions whose worker died
// mid-job (claimed long ago, never finished).
func (s *Server) requeueStuckExtractions(ctx context.Context) error {
	n, err := s.Store.ResetStuckExtractions(ctx, 10*time.Minute)
	if err != nil {
		return fmt.Errorf("inspiration: reset stuck jobs: %w", err)
	}
	if n > 0 {
		log.Printf("inspiration worker: requeued %d interrupted jobs", n)
	}
	return nil
}

// payoutSchedule fires every Monday 03:00 Sri Lanka time (nextPayoutRun).
type payoutSchedule struct{}

func (payoutSchedule) Next(t time.Time) time.Time { return nextPayoutRun(t) }

// taskInterval reads JOB_INTERVAL_<NAME>. ok is false when the task is
// turned off ("off", "0" or "false").
func taskInterval(name string, def time.Duration) (every time.Duration, ok bool) {
	raw := strings.TrimSpace(os.Getenv("JOB_INTERVAL_" + strings.ToUpper(name)))
	switch strings.ToLower(raw) {
	case "":
		return def, true
	case "off", "0", "false":
		return 0, false
	}
	d, err := time.ParseDuration(raw)
	if err != nil || d < time.Second {
		log.Printf("worker: ignoring JOB_INTERVAL_%s=%q (want a Go duration of at least 1s, or off)", strings.ToUpper(name), raw)
		return def, true
	}
	return d, true
}

type scheduledWorker struct {
	river.WorkerDefaults[bgjobs.Scheduled]
	tasks map[string]scheduledTask
	// record stores how each pass ended, for the job-health view.
	record func(ctx context.Context, task string, started time.Time, err error)
	// paused reports an admin pause (job_settings.go); a paused task's
	// periodic passes are skipped, an admin's Run now still runs.
	paused func(ctx context.Context, task string) bool
}

func (w *scheduledWorker) Timeout(job *river.Job[bgjobs.Scheduled]) time.Duration {
	if t, ok := w.tasks[job.Args.Task]; ok && t.timeout > 0 {
		return t.timeout
	}
	return 10 * time.Minute
}

func (w *scheduledWorker) Work(ctx context.Context, job *river.Job[bgjobs.Scheduled]) error {
	t, ok := w.tasks[job.Args.Task]
	if !ok {
		// A task removed in a newer release, left in the table by an older one.
		return river.JobCancel(fmt.Errorf("unknown scheduled task %q", job.Args.Task))
	}
	if !job.Args.Manual && w.paused != nil && w.paused(ctx, t.name) {
		log.Printf("scheduled %s: paused from admin, skipping this pass", t.name)
		return nil
	}
	started := time.Now()
	err := t.run(ctx)
	if w.record != nil {
		w.record(ctx, t.name, started, err)
	}
	if err != nil {
		log.Printf("scheduled %s: attempt %d/%d failed: %v", t.name, job.Attempt, job.MaxAttempts, err)
		return err
	}
	return nil
}

// runScheduledNow queues one pass of a scheduled task now (an admin
// action), even while it's paused. A no-op while a pass is already queued
// or running.
func (s *Server) runScheduledNow(ctx context.Context, task string) {
	s.enqueue(ctx, bgjobs.Scheduled{Task: task, Manual: true}, nil)
}

// WorkerQueues sets how many jobs of each queue one worker process runs at
// once. Every scheduled task can run alongside every other, as when they
// were goroutines in the API.
func WorkerQueues() map[string]river.QueueConfig {
	return map[string]river.QueueConfig{
		bgjobs.QueueDefault:   {MaxWorkers: 20},
		bgjobs.QueueScheduled: {MaxWorkers: 20},
		// Each transcript holds up to one piece of audio (or a whole M4A)
		// in memory and makes Gemini calls one after another.
		bgjobs.QueueTranscripts: {MaxWorkers: 2},
	}
}

// NewWorkerClient builds the worker process's River client: it works every
// job kind and runs the periodic tasks. It also becomes s.River, so jobs
// that queue other jobs (a sweep sending email) use it.
func (s *Server) NewWorkerClient() (*river.Client[pgx.Tx], error) {
	workers := river.NewWorkers()
	river.AddWorker(workers, &emailMessageWorker{s: s})
	river.AddWorker(workers, &pushCampaignWorker{s: s})
	river.AddWorker(workers, &messageWorker{s: s})
	river.AddWorker(workers, &userPushWorker{s: s})
	river.AddWorker(workers, &vendorTeamPushWorker{s: s})
	river.AddWorker(workers, &flashSalePushWorker{s: s})
	river.AddWorker(workers, &payHereCancelWorker{s: s})
	river.AddWorker(workers, &transcriptWorker{s: s})
	river.AddWorker(workers, &attractionImportWorker{s: s})

	tasks := s.scheduledTasks()
	byName := make(map[string]scheduledTask, len(tasks))
	settings := s.startupJobSettings() // admin overrides (job_settings.go)
	var periodic []*river.PeriodicJob
	for _, t := range tasks {
		byName[t.name] = t
		schedule := t.schedule
		if schedule == nil {
			every, ok := effectiveEvery(t, settingFor(settings, t.name))
			if !ok {
				log.Printf("worker: scheduled task %s is off (JOB_INTERVAL_%s)", t.name, strings.ToUpper(t.name))
				continue
			}
			schedule = river.PeriodicInterval(every)
			s.jobSettings.setApplied(t.name, every)
		}
		periodic = append(periodic, newScheduledPeriodicJob(t.name, schedule, t.runOnStart))
	}
	river.AddWorker(workers, &scheduledWorker{tasks: byName, record: s.recordScheduledRun, paused: s.taskPaused})

	client, err := river.NewClient(riverpgxv5.New(s.Store.Pool), &river.Config{
		Queues:       WorkerQueues(),
		Workers:      workers,
		PeriodicJobs: periodic,
		// A job that outlives its own timeout by this much is assumed lost
		// with its worker and is retried. Longer than the longest timeout.
		RescueStuckJobsAfter: 2 * time.Hour,
	})
	if err != nil {
		return nil, fmt.Errorf("build river worker client: %w", err)
	}
	s.River = client
	s.Store.Jobs = client
	return client, nil
}
