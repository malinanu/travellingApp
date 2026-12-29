package httpapi

import (
	"context"
	"fmt"
	"log"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"firebase.google.com/go/v4/messaging"
	"github.com/go-chi/chi/v5"
	"github.com/riverqueue/river"

	"github.com/spotto/server/internal/auth"
	"github.com/spotto/server/internal/bgjobs"
	"github.com/spotto/server/internal/domain"
)

// Shared "send and prune" helper for transactional pushes (ClickUp BG4):
// every push to a user's devices, a vendor's team or a flash sale audience
// goes through sendToDevices, which sends in batches through FCM's HTTP v1
// API, deletes tokens FCM reports as gone, and writes one
// push_delivery_log row per device.
//
// Settings (env, read when used):
//   PUSH_BATCH_SIZE          devices per FCM call, 1-500 (default 500)
//   PUSH_BATCH_CONCURRENCY   batches sent at once, 1-10 (default 2)
//   PUSH_LOG_RETENTION_DAYS  days delivery log rows are kept, 1-3650 (default 30)

const (
	pushBatchSizeDefault        = 500 // also FCM's limit per multicast
	pushBatchConcurrencyDefault = 2
	pushLogRetentionDaysDefault = 30
	pushLogPruneBatch           = 10000
)

// envIntInRange reads a whole number from env, falling back to def when
// it is unset or outside [lo, hi].
func envIntInRange(name string, def, lo, hi int) int {
	raw := strings.TrimSpace(os.Getenv(name))
	if raw == "" {
		return def
	}
	n, err := strconv.Atoi(raw)
	if err != nil || n < lo || n > hi {
		log.Printf("push: ignoring %s=%q (want a whole number from %d to %d)", name, raw, lo, hi)
		return def
	}
	return n
}

func pushBatchSizeSetting() int {
	return envIntInRange("PUSH_BATCH_SIZE", pushBatchSizeDefault, 1, pushBatchSizeDefault)
}

func pushBatchConcurrencySetting() int {
	return envIntInRange("PUSH_BATCH_CONCURRENCY", pushBatchConcurrencyDefault, 1, 10)
}

func pushLogRetention() time.Duration {
	return time.Duration(envIntInRange("PUSH_LOG_RETENTION_DAYS", pushLogRetentionDaysDefault, 1, 3650)) * 24 * time.Hour
}

// pushLogMeta says what a send was for, for the delivery log.
type pushLogMeta struct {
	Kind     string // the data "type" (flash_sale, claim, ...)
	VendorID string // the vendor the push was for, if any
}

// pushSendResult counts one send's outcomes across every device.
type pushSendResult struct {
	Sent, Failed, Pruned int
	// Retryable counts failures worth retrying (FCM down, quota, auth).
	Retryable int
	LastErr   error
}

func (r *pushSendResult) add(o pushSendResult) {
	r.Sent += o.Sent
	r.Failed += o.Failed
	r.Pruned += o.Pruned
	r.Retryable += o.Retryable
	if o.LastErr != nil {
		r.LastErr = o.LastErr
	}
}

// fcmErrorCode names an FCM error for the delivery log.
func fcmErrorCode(err error) string {
	switch {
	case err == nil:
		return ""
	case messaging.IsUnregistered(err):
		return "UNREGISTERED"
	case messaging.IsSenderIDMismatch(err):
		return "SENDER_ID_MISMATCH"
	case messaging.IsInvalidArgument(err):
		return "INVALID_ARGUMENT"
	case messaging.IsQuotaExceeded(err):
		return "QUOTA_EXCEEDED"
	case messaging.IsThirdPartyAuthError(err):
		return "THIRD_PARTY_AUTH_ERROR"
	case messaging.IsUnavailable(err):
		return "UNAVAILABLE"
	case messaging.IsInternal(err):
		return "INTERNAL"
	default:
		return "UNKNOWN"
	}
}

// sendToDevices sends msg to every device, PUSH_BATCH_SIZE devices per FCM
// call and PUSH_BATCH_CONCURRENCY calls at once.
//
// Tokens FCM reports as gone (app uninstalled, token rotated, wrong
// project) are deleted. An invalid-argument error only removes a token
// when another device in the same batch got the message, which shows the
// message itself was fine.
func (s *Server) sendToDevices(ctx context.Context, client pushSender, devices []domain.PushDevice, msg PushMessage, meta pushLogMeta) pushSendResult {
	var total pushSendResult
	if client == nil || len(devices) == 0 {
		return total
	}
	size := pushBatchSizeSetting()
	var (
		mu  sync.Mutex
		wg  sync.WaitGroup
		sem = make(chan struct{}, pushBatchConcurrencySetting())
	)
	for start := 0; start < len(devices); start += size {
		batch := devices[start:min(start+size, len(devices))]
		sem <- struct{}{}
		wg.Add(1)
		go func() {
			defer wg.Done()
			defer func() { <-sem }()
			res := s.sendPushBatch(ctx, client, batch, msg, meta)
			mu.Lock()
			total.add(res)
			mu.Unlock()
		}()
	}
	wg.Wait()
	return total
}

// sendPushBatch sends one FCM call's worth of devices, prunes the dead
// ones and logs every outcome.
func (s *Server) sendPushBatch(ctx context.Context, client pushSender, batch []domain.PushDevice, msg PushMessage, meta pushLogMeta) pushSendResult {
	var res pushSendResult
	entries := make([]domain.PushDeliveryLog, len(batch))
	for i, d := range batch {
		entries[i] = domain.PushDeliveryLog{
			UserID: d.UserID, VendorID: meta.VendorID, DeviceID: d.ID, Platform: d.Platform, Kind: meta.Kind,
		}
	}
	defer func() { s.writePushLog(ctx, entries) }()

	tokens := make([]string, len(batch))
	for i, d := range batch {
		tokens[i] = d.Token
	}
	resp, err := client.SendEachForMulticast(ctx, &messaging.MulticastMessage{
		Tokens:       tokens,
		Notification: &messaging.Notification{Title: msg.Title, Body: msg.Body},
		Data:         msg.Data,
	})
	if err != nil {
		code := fcmErrorCode(err)
		for i := range entries {
			entries[i].Status, entries[i].ErrorCode = domain.PushLogFailed, code
		}
		res.Failed, res.Retryable, res.LastErr = len(batch), len(batch), err
		return res
	}

	var dead, invalid []int
	for i := range batch {
		if i >= len(resp.Responses) {
			entries[i].Status, entries[i].ErrorCode = domain.PushLogFailed, "NO_RESPONSE"
			res.Failed++
			continue
		}
		r := resp.Responses[i]
		switch {
		case r.Success:
			entries[i].Status = domain.PushLogSent
			res.Sent++
		case messaging.IsUnregistered(r.Error) || messaging.IsSenderIDMismatch(r.Error):
			dead = append(dead, i)
		case messaging.IsInvalidArgument(r.Error):
			invalid = append(invalid, i)
		default:
			entries[i].Status, entries[i].ErrorCode = domain.PushLogFailed, fcmErrorCode(r.Error)
			res.Failed++
			res.Retryable++
			res.LastErr = r.Error
		}
	}
	if res.Sent > 0 {
		dead = append(dead, invalid...)
	} else {
		if len(invalid) > 0 {
			log.Printf("push %s: %d tokens rejected as invalid and none accepted; keeping them (the message may be malformed)", meta.Kind, len(invalid))
		}
		for _, i := range invalid {
			entries[i].Status, entries[i].ErrorCode = domain.PushLogFailed, "INVALID_ARGUMENT"
			res.Failed++
		}
	}
	if len(dead) == 0 {
		return res
	}
	deadTokens := make([]string, len(dead))
	for k, i := range dead {
		deadTokens[k] = batch[i].Token
	}
	n, delErr := s.Store.DeleteDeadPushTokens(ctx, deadTokens)
	if delErr != nil {
		log.Printf("push %s: delete %d dead device tokens failed (vendor_id=%s): %v", meta.Kind, len(deadTokens), orDash(meta.VendorID), delErr)
	} else if n > 0 {
		log.Printf("push %s: removed %d dead device tokens", meta.Kind, n)
	}
	for _, i := range dead {
		code := fcmErrorCode(resp.Responses[i].Error)
		if delErr != nil {
			entries[i].Status, entries[i].ErrorCode = domain.PushLogFailed, code
			res.Failed++
			continue
		}
		entries[i].Status, entries[i].ErrorCode = domain.PushLogPruned, code
		res.Pruned++
	}
	return res
}

// writePushLog saves a batch's outcomes. A failure is logged only: the
// push has already gone out.
func (s *Server) writePushLog(ctx context.Context, entries []domain.PushDeliveryLog) {
	if s.Store == nil || len(entries) == 0 {
		return
	}
	wctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()
	if err := s.Store.WritePushDeliveryLog(wctx, entries); err != nil {
		log.Printf("push: write delivery log failed (%d rows): %v", len(entries), err)
	}
}

// sendUserPush sends msg to every device of one user. It returns an error
// only when every device failed for a reason worth retrying, so a River
// retry never sends a second copy to a device that already got the first.
func (s *Server) sendUserPush(ctx context.Context, userID, vendorID string, msg PushMessage) error {
	client, err := s.pushClient(ctx)
	if err != nil {
		return fmt.Errorf("push: messaging client: %w", err)
	}
	if client == nil {
		return nil // push not configured
	}
	devices, err := s.Store.UserPushDevices(ctx, userID)
	if err != nil {
		return fmt.Errorf("push: load devices: %w", err)
	}
	res := s.sendToDevices(ctx, client, devices, msg, pushLogMeta{Kind: msg.Data["type"], VendorID: vendorID})
	if res.Sent == 0 && res.Retryable > 0 {
		return fmt.Errorf("push: user=%s: no device reached: %w", userID, res.LastErr)
	}
	if res.Retryable > 0 {
		log.Printf("push: some devices failed (user_id=%s sent=%d failed=%d): %v", userID, res.Sent, res.Failed, res.LastErr)
	}
	return nil
}

// travellerPushAllowed reports whether the user's switch for a traveller
// push category is on. If the settings can't be read the category's
// default applies.
func (s *Server) travellerPushAllowed(ctx context.Context, userID, category string) bool {
	p, err := s.Store.UserPushSettings(ctx, userID)
	if err != nil {
		log.Printf("push: load push settings failed, using defaults (user_id=%s): %v", userID, err)
	}
	return p.Allows(category)
}

// SendTravellerPush sends a push of one traveller category (bookings,
// flash_sales, inspiration, news) when the user has that switch on.
func (s *Server) SendTravellerPush(ctx context.Context, userID, category, title, body string, data map[string]string) error {
	if !s.travellerPushAllowed(ctx, userID, category) {
		return nil
	}
	return s.sendUserPush(ctx, userID, "", PushMessage{Title: title, Body: body, Data: data})
}

// SendFlashSalePush sends one flash sale to every nearby traveller who has
// flash sale pushes on, in batches (the push.flash_sale job).
func (s *Server) SendFlashSalePush(ctx context.Context, a bgjobs.FlashSalePush) error {
	client, err := s.pushClient(ctx)
	if err != nil {
		return fmt.Errorf("flash sale push: messaging client: %w", err)
	}
	if client == nil {
		return nil
	}
	day, err := time.Parse("2006-01-02", a.Day)
	if err != nil {
		return river.JobCancel(fmt.Errorf("flash sale push vendor=%s: bad day %q", a.VendorID, a.Day))
	}
	devices, err := s.Store.FlashAudienceDevices(ctx, a.Lat, a.Lng, a.RadiusKm, day)
	if err != nil {
		return fmt.Errorf("flash sale push vendor=%s: audience: %w", a.VendorID, err)
	}
	res := s.sendToDevices(ctx, client, devices, PushMessage{Title: a.Title, Body: a.Body, Data: a.Data},
		pushLogMeta{Kind: "flash_sale", VendorID: a.VendorID})
	log.Printf("flash sale push vendor=%s: %d devices: %d sent, %d failed, %d pruned",
		a.VendorID, len(devices), res.Sent, res.Failed, res.Pruned)
	return nil // never retried: a second run would notify people twice
}

type flashSalePushWorker struct {
	river.WorkerDefaults[bgjobs.FlashSalePush]
	s *Server
}

func (w *flashSalePushWorker) Timeout(*river.Job[bgjobs.FlashSalePush]) time.Duration {
	return 10 * time.Minute
}

func (w *flashSalePushWorker) Work(ctx context.Context, job *river.Job[bgjobs.FlashSalePush]) error {
	return w.s.SendFlashSalePush(ctx, job.Args)
}

// runPushLogRetention is the push_log_retention scheduled task.
func (s *Server) runPushLogRetention(ctx context.Context) error {
	n, err := s.Store.PrunePushDeliveryLog(ctx, time.Now().Add(-pushLogRetention()), pushLogPruneBatch)
	if err != nil {
		return fmt.Errorf("push log retention: %w", err)
	}
	if n > 0 {
		log.Printf("push log retention: deleted %d old delivery rows", n)
	}
	return nil
}

// ---- traveller push settings API ----

func (s *Server) registerPushSettingsRoutes(r chi.Router) {
	r.Get("/me/push-settings", s.handleGetPushSettings)
	r.Put("/me/push-settings", s.handlePutPushSettings)
}

func (s *Server) handleGetPushSettings(w http.ResponseWriter, r *http.Request) {
	c := auth.FromContext(r.Context())
	p, err := s.Store.UserPushSettings(r.Context(), c.Subject)
	if err != nil {
		storeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, p)
}

// handlePutPushSettings changes only the switches sent.
func (s *Server) handlePutPushSettings(w http.ResponseWriter, r *http.Request) {
	c := auth.FromContext(r.Context())
	var req struct {
		Bookings    *bool `json:"bookings"`
		FlashSales  *bool `json:"flashSales"`
		Inspiration *bool `json:"inspirationReady"`
		News        *bool `json:"news"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	p, err := s.Store.UserPushSettings(r.Context(), c.Subject)
	if err != nil {
		storeErr(w, err)
		return
	}
	for _, f := range []struct {
		in  *bool
		out *bool
	}{{req.Bookings, &p.Bookings}, {req.FlashSales, &p.FlashSales}, {req.Inspiration, &p.Inspiration}, {req.News, &p.News}} {
		if f.in != nil {
			*f.out = *f.in
		}
	}
	if err := s.Store.SetUserPushSettings(r.Context(), c.Subject, p); err != nil {
		storeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, p)
}
