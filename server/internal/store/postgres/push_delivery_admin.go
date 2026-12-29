package postgres

import (
	"context"
	"fmt"
	"strings"
	"time"
)

// Admin push log page (ClickUp BG5): reads push_delivery_log (migration
// 162) with filters, counts outcomes, and lists one user's devices with
// how pushes to each went. Tokens are never returned.

// PushLogFilter narrows the push delivery log.
type PushLogFilter struct {
	Status   string // sent | failed | pruned
	UserID   string
	VendorID string
	Kind     string
	Platform string
	Since    time.Time // created at or after
	Until    time.Time // created before
	Before   int64     // id of the last row of the previous page
	Limit    int
}

// PushLogEntry is one delivery row with the account's name for display.
type PushLogEntry struct {
	ID         int64     `json:"id"`
	CreatedAt  time.Time `json:"createdAt"`
	UserID     string    `json:"userId"`
	UserEmail  string    `json:"userEmail"`
	UserName   string    `json:"userName"`
	UserRole   string    `json:"userRole"`
	VendorID   string    `json:"vendorId,omitempty"`
	VendorName string    `json:"vendorName,omitempty"`
	DeviceID   string    `json:"deviceId"`
	Platform   string    `json:"platform"`
	Kind       string    `json:"kind"`
	Status     string    `json:"status"`
	ErrorCode  string    `json:"errorCode,omitempty"`
}

// PushLogCount is a count for one value (an error code or a kind).
type PushLogCount struct {
	Value string `json:"value"`
	Count int    `json:"count"`
}

// PushLogSummary counts outcomes for a filter, whatever its status.
type PushLogSummary struct {
	Sent   int            `json:"sent"`
	Failed int            `json:"failed"`
	Pruned int            `json:"pruned"`
	Errors []PushLogCount `json:"errors"` // failure codes, most common first
}

// where builds the condition for the filter. withStatus false leaves the
// status and page cursor out, for the summary.
func (f PushLogFilter) where(withStatus bool) (string, []any) {
	var conds []string
	var args []any
	add := func(cond string, v any) {
		args = append(args, v)
		conds = append(conds, fmt.Sprintf(cond, len(args)))
	}
	if withStatus && f.Status != "" {
		add("l.status = $%d", f.Status)
	}
	if f.UserID != "" {
		add("l.user_id = $%d", f.UserID)
	}
	if f.VendorID != "" {
		add("l.vendor_id = $%d", f.VendorID)
	}
	if f.Kind != "" {
		add("l.kind = $%d", f.Kind)
	}
	if f.Platform != "" {
		add("l.platform = $%d", f.Platform)
	}
	if !f.Since.IsZero() {
		add("l.created_at >= $%d", f.Since)
	}
	if !f.Until.IsZero() {
		add("l.created_at < $%d", f.Until)
	}
	if withStatus && f.Before > 0 {
		add("l.id < $%d", f.Before)
	}
	if len(conds) == 0 {
		return "", nil
	}
	return " WHERE " + strings.Join(conds, " AND "), args
}

// ListPushDeliveryLog returns delivery rows newest first.
func (s *Store) ListPushDeliveryLog(ctx context.Context, f PushLogFilter) ([]PushLogEntry, error) {
	if f.Limit <= 0 || f.Limit > 501 {
		f.Limit = 100
	}
	where, args := f.where(true)
	rows, err := s.Pool.Query(ctx, `
		SELECT l.id, l.created_at, l.user_id, COALESCE(u.email, ''), COALESCE(u.name, ''), COALESCE(u.role, ''),
			COALESCE(l.vendor_id, ''), COALESCE(v.name, ''), l.device_id, l.platform, l.kind, l.status, l.error_code
		FROM push_delivery_log l
		LEFT JOIN users u ON u.id = l.user_id
		LEFT JOIN vendors v ON v.id = l.vendor_id`+where+
		fmt.Sprintf(` ORDER BY l.id DESC LIMIT %d`, f.Limit), args...)
	if err != nil {
		return nil, wrapErr("ListPushDeliveryLog: query", err)
	}
	defer rows.Close()
	out := []PushLogEntry{}
	for rows.Next() {
		var e PushLogEntry
		if err := rows.Scan(&e.ID, &e.CreatedAt, &e.UserID, &e.UserEmail, &e.UserName, &e.UserRole,
			&e.VendorID, &e.VendorName, &e.DeviceID, &e.Platform, &e.Kind, &e.Status, &e.ErrorCode); err != nil {
			return nil, wrapErr("ListPushDeliveryLog: read row", err)
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

// PushDeliverySummary counts sent, failed and pruned rows for the filter
// (its status and cursor ignored) and the most common failure codes.
func (s *Store) PushDeliverySummary(ctx context.Context, f PushLogFilter, maxCodes int) (PushLogSummary, error) {
	out := PushLogSummary{Errors: []PushLogCount{}}
	where, args := f.where(false)
	rows, err := s.Pool.Query(ctx, `
		SELECT l.status, CASE WHEN l.status = 'sent' THEN '' ELSE l.error_code END, count(*)
		FROM push_delivery_log l`+where+`
		GROUP BY 1, 2`, args...)
	if err != nil {
		return out, wrapErr("PushDeliverySummary: query", err)
	}
	defer rows.Close()
	codes := map[string]int{}
	for rows.Next() {
		var status, code string
		var n int
		if err := rows.Scan(&status, &code, &n); err != nil {
			return out, wrapErr("PushDeliverySummary: read row", err)
		}
		switch status {
		case "sent":
			out.Sent += n
		case "failed":
			out.Failed += n
			codes[code] += n
		case "pruned":
			out.Pruned += n
		}
	}
	if err := rows.Err(); err != nil {
		return out, wrapErr("PushDeliverySummary: read rows", err)
	}
	out.Errors = topCounts(codes, maxCodes)
	return out, nil
}

// PushDeliveryKinds lists the kinds of push logged since a time, most
// common first, for the page's filter.
func (s *Store) PushDeliveryKinds(ctx context.Context, since time.Time, max int) ([]PushLogCount, error) {
	if max <= 0 || max > 100 {
		max = 50
	}
	rows, err := s.Pool.Query(ctx, `
		SELECT kind, count(*) FROM push_delivery_log
		WHERE created_at >= $1 AND kind <> ''
		GROUP BY kind ORDER BY count(*) DESC, kind LIMIT $2`, since, max)
	if err != nil {
		return nil, wrapErr("PushDeliveryKinds: select from push_delivery_log", err)
	}
	defer rows.Close()
	out := []PushLogCount{}
	for rows.Next() {
		var c PushLogCount
		if err := rows.Scan(&c.Value, &c.Count); err != nil {
			return nil, wrapErr("PushDeliveryKinds: read row", err)
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// topCounts sorts counts by size (then value) and keeps the first max.
func topCounts(m map[string]int, max int) []PushLogCount {
	out := make([]PushLogCount, 0, len(m))
	for v, n := range m {
		if v == "" {
			v = "UNKNOWN"
		}
		out = append(out, PushLogCount{Value: v, Count: n})
	}
	for i := 1; i < len(out); i++ { // small lists: insertion sort
		for j := i; j > 0 && (out[j].Count > out[j-1].Count || (out[j].Count == out[j-1].Count && out[j].Value < out[j-1].Value)); j-- {
			out[j], out[j-1] = out[j-1], out[j]
		}
	}
	if max > 0 && len(out) > max {
		out = out[:max]
	}
	return out
}

// AdminPushDevice is one of a user's devices with how pushes to it went
// since a time. Registered is false for a device that is only in the log
// (its token was pruned or the user signed out on it).
type AdminPushDevice struct {
	ID           string     `json:"id"`
	Platform     string     `json:"platform"`
	Registered   bool       `json:"registered"`
	RegisteredAt *time.Time `json:"registeredAt,omitempty"`
	RefreshedAt  *time.Time `json:"refreshedAt,omitempty"`
	Sent         int        `json:"sent"`
	Failed       int        `json:"failed"`
	Pruned       int        `json:"pruned"`
	LastAt       *time.Time `json:"lastAt,omitempty"`
	LastStatus   string     `json:"lastStatus,omitempty"`
	LastError    string     `json:"lastError,omitempty"`
}

// AdminUserPushDevices lists a user's registered devices, and devices that
// only appear in the log since since, with per-device counts.
func (s *Store) AdminUserPushDevices(ctx context.Context, userID string, since time.Time) ([]AdminPushDevice, error) {
	rows, err := s.Pool.Query(ctx, `
		WITH stats AS (
			SELECT device_id, max(platform) AS platform,
				count(*) FILTER (WHERE status = 'sent') AS sent,
				count(*) FILTER (WHERE status = 'failed') AS failed,
				count(*) FILTER (WHERE status = 'pruned') AS pruned,
				max(created_at) AS last_at,
				(array_agg(status ORDER BY id DESC))[1] AS last_status,
				(array_agg(error_code ORDER BY id DESC) FILTER (WHERE status <> 'sent'))[1] AS last_error
			FROM push_delivery_log
			WHERE user_id = $1 AND created_at >= $2
			GROUP BY device_id
		), tok AS (
			SELECT id, platform, created_at, updated_at FROM user_push_tokens WHERE user_id = $1
		)
		SELECT COALESCE(t.id, s.device_id), COALESCE(t.platform, s.platform, ''), t.id IS NOT NULL,
			t.created_at, t.updated_at,
			COALESCE(s.sent, 0), COALESCE(s.failed, 0), COALESCE(s.pruned, 0),
			s.last_at, COALESCE(s.last_status, ''), COALESCE(s.last_error, '')
		FROM tok t FULL JOIN stats s ON s.device_id = t.id
		ORDER BY t.id IS NULL, COALESCE(t.updated_at, s.last_at) DESC NULLS LAST`, userID, since)
	if err != nil {
		return nil, wrapErr("AdminUserPushDevices: query tok", err)
	}
	defer rows.Close()
	out := []AdminPushDevice{}
	for rows.Next() {
		var d AdminPushDevice
		if err := rows.Scan(&d.ID, &d.Platform, &d.Registered, &d.RegisteredAt, &d.RefreshedAt,
			&d.Sent, &d.Failed, &d.Pruned, &d.LastAt, &d.LastStatus, &d.LastError); err != nil {
			return nil, wrapErr("AdminUserPushDevices: read row", err)
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

// RecentAdminActions counts audit log entries of one action on one target
// since a time (used to cap test pushes to one person).
func (s *Store) RecentAdminActions(ctx context.Context, action, targetType, targetID string, since time.Time) (int, error) {
	var n int
	err := s.Pool.QueryRow(ctx, `
		SELECT count(*) FROM admin_audit_log
		WHERE target_type = $1 AND target_id = $2 AND action = $3 AND created_at >= $4`,
		targetType, targetID, action, since).Scan(&n)
	return n, wrapErr("RecentAdminActions: select from admin_audit_log", err)
}
