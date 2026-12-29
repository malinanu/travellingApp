package httpapi

// Admin push log page (ClickUp BG5, Command Center > Push notifications >
// Delivery log). Reads push_delivery_log (migration 162), which the shared
// send helper (push_delivery.go) and admin campaigns write.
//
// push.view: search the log (status, person, vendor, kind, platform,
//            dates), see failure counts and one person's devices.
// push.send: "Send test push" to one person's devices. Audit-logged as
//            push.test_user, and capped per person per hour.
//
// Settings (env, read when used):
//   PUSH_TEST_MAX_PER_HOUR  test pushes to one person per hour, 1-100 (default 5)

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/spotto/server/internal/domain"
	"github.com/spotto/server/internal/store/postgres"
)

const (
	pushTestMaxPerHourDefault = 5
	pushLogPageDefault        = 100
	pushLogPageMax            = 500
	pushLogTopErrors          = 10
	pushTestKind              = "admin_test"
	pushTestTitle             = "Test notification"
	pushTestBody              = "This is a test from the team. If you can see it, notifications work on this phone."
)

func pushTestMaxPerHour() int {
	return envIntInRange("PUSH_TEST_MAX_PER_HOUR", pushTestMaxPerHourDefault, 1, 100)
}

func (s *Server) registerPushLogAdminRoutes(r chi.Router) {
	r.With(s.RequireAdminPermission("push.view")).Get("/admin/push/log", s.handleAdminPushLog)
	r.With(s.RequireAdminPermission("push.view")).Get("/admin/push/users/{id}/devices", s.handleAdminUserPushDevices)
	r.With(s.RequireAdminPermission("push.send")).Post("/admin/push/users/{id}/test", s.handleAdminUserTestPush)
}

// pushLogFilterFrom reads the page's query. It returns a message for the
// admin when a value is off.
func pushLogFilterFrom(q map[string][]string) (postgres.PushLogFilter, string) {
	get := func(k string) string {
		if v := q[k]; len(v) > 0 {
			return strings.TrimSpace(v[0])
		}
		return ""
	}
	f := postgres.PushLogFilter{
		Status:   get("status"),
		VendorID: get("vendor"),
		Kind:     get("kind"),
		Platform: strings.ToLower(get("platform")),
		Limit:    pushLogPageDefault,
	}
	switch f.Status {
	case "", domain.PushLogSent, domain.PushLogFailed, domain.PushLogPruned:
	default:
		return f, "Status can be sent, failed or pruned."
	}
	if d := get("from"); d != "" {
		t, err := parseLocalDate(d)
		if err != nil {
			return f, "From must be a date like 2026-12-24."
		}
		f.Since = t
	}
	if d := get("until"); d != "" {
		t, err := parseLocalDate(d)
		if err != nil {
			return f, "Until must be a date like 2026-12-24."
		}
		f.Until = t.AddDate(0, 0, 1) // the whole day
	}
	if b := get("before"); b != "" {
		n, err := strconv.ParseInt(b, 10, 64)
		if err != nil || n <= 0 {
			return f, "The page cursor isn't valid. Reload the list and try again."
		}
		f.Before = n
	}
	if l := get("limit"); l != "" {
		n, err := strconv.Atoi(l)
		if err != nil || n < 1 || n > pushLogPageMax {
			return f, "Limit must be from 1 to " + strconv.Itoa(pushLogPageMax) + "."
		}
		f.Limit = n
	}
	return f, ""
}

// resolvePushLogUser turns the "user" box (an email or an account ID) into
// an account ID. found is false for an email no account uses.
func (s *Server) resolvePushLogUser(ctx context.Context, v string) (id string, found bool, err error) {
	v = strings.TrimSpace(v)
	if v == "" {
		return "", true, nil
	}
	if !strings.Contains(v, "@") {
		return v, true, nil
	}
	u, err := s.Store.UserByEmail(ctx, strings.ToLower(v))
	if errors.Is(err, postgres.ErrNotFound) {
		return "", false, nil
	}
	if err != nil {
		return "", false, fmt.Errorf("push log: look up user by email: %w", err)
	}
	return u.ID, true, nil
}

func (s *Server) handleAdminPushLog(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	f, msg := pushLogFilterFrom(q)
	if msg != "" {
		writeErr(w, http.StatusBadRequest, msg)
		return
	}
	retentionDays := int(pushLogRetention() / (24 * time.Hour))
	client, err := s.pushClient(r.Context())
	if err != nil {
		log.Printf("push log: messaging client (shown as not configured): %v", err)
	}
	resp := map[string]any{
		"items":         []postgres.PushLogEntry{},
		"summary":       postgres.PushLogSummary{Errors: []postgres.PushLogCount{}},
		"kinds":         []postgres.PushLogCount{},
		"retentionDays": retentionDays,
		"configured":    client != nil,
	}
	userID, found, err := s.resolvePushLogUser(r.Context(), q.Get("user"))
	if err != nil {
		storeErr(w, err)
		return
	}
	kinds, err := s.Store.PushDeliveryKinds(r.Context(), time.Now().Add(-pushLogRetention()), 50)
	if err != nil {
		storeErr(w, err)
		return
	}
	resp["kinds"] = kinds
	if !found {
		resp["userNotFound"] = true
		writeJSON(w, http.StatusOK, resp)
		return
	}
	f.UserID = userID

	limit := f.Limit
	f.Limit = limit + 1 // one extra row says whether there is a next page
	items, err := s.Store.ListPushDeliveryLog(r.Context(), f)
	if err != nil {
		storeErr(w, err)
		return
	}
	if len(items) > limit {
		items = items[:limit]
		resp["next"] = strconv.FormatInt(items[len(items)-1].ID, 10)
	}
	resp["items"] = items
	// Counts only on the first page: they don't change as the admin pages.
	if f.Before == 0 {
		sum, err := s.Store.PushDeliverySummary(r.Context(), f, pushLogTopErrors)
		if err != nil {
			storeErr(w, err)
			return
		}
		resp["summary"] = sum
	}
	writeJSON(w, http.StatusOK, resp)
}

// handleAdminUserPushDevices lists one person's devices and how pushes to
// each went within the log's retention.
func (s *Server) handleAdminUserPushDevices(w http.ResponseWriter, r *http.Request) {
	u, err := s.Store.UserByID(r.Context(), chi.URLParam(r, "id"))
	if err != nil {
		storeErr(w, err)
		return
	}
	devices, err := s.Store.AdminUserPushDevices(r.Context(), u.ID, time.Now().Add(-pushLogRetention()))
	if err != nil {
		storeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"user":         map[string]string{"id": u.ID, "email": u.Email, "name": u.Name, "role": string(u.Role)},
		"devices":      devices,
		"testsPerHour": pushTestMaxPerHour(),
	})
}

// handleAdminUserTestPush sends a fixed test notification to every
// registered device of one person, through the shared send helper, so the
// outcome per device lands in the delivery log.
func (s *Server) handleAdminUserTestPush(w http.ResponseWriter, r *http.Request) {
	u, err := s.Store.UserByID(r.Context(), chi.URLParam(r, "id"))
	if err != nil {
		storeErr(w, err)
		return
	}
	client, err := s.pushClient(r.Context())
	if err != nil {
		log.Printf("push test user=%s: messaging client: %v", u.ID, err)
		writeErr(w, http.StatusServiceUnavailable, "Couldn't reach Firebase. Try again in a minute.")
		return
	}
	if client == nil {
		writeErr(w, http.StatusServiceUnavailable, "Push notifications aren't set up on this server (Firebase isn't configured).")
		return
	}
	limit := pushTestMaxPerHour()
	n, err := s.Store.RecentAdminActions(r.Context(), "push.test_user", "user", u.ID, time.Now().Add(-time.Hour))
	if err != nil {
		storeErr(w, err)
		return
	}
	if n >= limit {
		writeErr(w, http.StatusTooManyRequests, "This person already got "+strconv.Itoa(n)+" test notifications in the last hour. Try again later.")
		return
	}
	devices, err := s.Store.UserPushDevices(r.Context(), u.ID)
	if err != nil {
		storeErr(w, err)
		return
	}
	if len(devices) == 0 {
		writeErr(w, http.StatusConflict, "This person has no phone registered for notifications. They need to sign in to the app and allow notifications.")
		return
	}
	res := s.sendToDevices(r.Context(), client, devices,
		PushMessage{Title: pushTestTitle, Body: pushTestBody, Data: map[string]string{"type": pushTestKind}},
		pushLogMeta{Kind: pushTestKind})
	s.logAdminAction(r.Context(), "push.test_user", "user", u.ID, map[string]int{
		"devices": len(devices), "sent": res.Sent, "failed": res.Failed, "pruned": res.Pruned,
	})
	writeJSON(w, http.StatusOK, map[string]int{
		"devices": len(devices), "sent": res.Sent, "failed": res.Failed, "pruned": res.Pruned,
	})
}

// pushTargetsOf turns devices into campaign targets.
func pushTargetsOf(devices []domain.PushDevice) []domain.PushTarget {
	out := make([]domain.PushTarget, len(devices))
	for i, d := range devices {
		out[i] = domain.PushTarget{UserID: d.UserID, Token: d.Token, DeviceID: d.ID, Platform: d.Platform}
	}
	return out
}

// campaignDeliveryLog builds the delivery log rows for one campaign batch.
// sendErr is a whole-batch refusal; deadRemoved says whether the tokens
// FCM called gone were deleted (if not they are logged as failed).
//
// When the sender gives no per-token outcomes (a custom PushSender), dead
// tokens are logged as pruned and, of the rest, the first res.Sent as sent
// and the others as failed with code UNKNOWN.
func campaignDeliveryLog(targets []domain.PushTarget, res PushBatchResult, sendErr error, deadRemoved bool, kind string) []domain.PushDeliveryLog {
	out := make([]domain.PushDeliveryLog, len(targets))
	for i, t := range targets {
		out[i] = domain.PushDeliveryLog{UserID: t.UserID, DeviceID: t.DeviceID, Platform: t.Platform, Kind: kind}
	}
	if sendErr != nil {
		code := fcmErrorCode(sendErr)
		for i := range out {
			out[i].Status, out[i].ErrorCode = domain.PushLogFailed, code
		}
		return out
	}
	pruned := func(i int, code string) {
		if deadRemoved {
			out[i].Status, out[i].ErrorCode = domain.PushLogPruned, code
		} else {
			out[i].Status, out[i].ErrorCode = domain.PushLogFailed, code
		}
	}
	if len(res.Outcomes) == len(targets) {
		for i, o := range res.Outcomes {
			switch o.Status {
			case domain.PushLogSent:
				out[i].Status = domain.PushLogSent
			case domain.PushLogPruned:
				pruned(i, o.ErrorCode)
			default:
				code := o.ErrorCode
				if code == "" {
					code = "UNKNOWN"
				}
				out[i].Status, out[i].ErrorCode = domain.PushLogFailed, code
			}
		}
		return out
	}
	dead := make(map[string]bool, len(res.DeadTokens))
	for _, t := range res.DeadTokens {
		dead[t] = true
	}
	sentLeft := res.Sent
	for i, t := range targets {
		switch {
		case dead[t.Token]:
			pruned(i, "UNREGISTERED")
		case sentLeft > 0:
			out[i].Status = domain.PushLogSent
			sentLeft--
		default:
			out[i].Status, out[i].ErrorCode = domain.PushLogFailed, "UNKNOWN"
		}
	}
	return out
}
