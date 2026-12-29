package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/spotto/server/internal/domain"
)

// ErrPushState: the campaign isn't in a status that allows this (e.g.
// editing one that already went out).
var ErrPushState = errors.New("push campaign can't do that in its current state")

const pushCampaignCols = `c.id, c.title, c.body, c.route, c.audience, c.status, c.scheduled_at,
	c.started_at, c.finished_at, c.recipients, c.devices, c.sent_count, c.failed_count,
	c.removed_tokens, c.error, COALESCE(c.created_by, ''), COALESCE(u.name, u.email, ''),
	c.created_at, c.updated_at`

func scanPushCampaign(row pgx.Row) (domain.PushCampaign, error) {
	var c domain.PushCampaign
	var aud []byte
	err := row.Scan(&c.ID, &c.Title, &c.Body, &c.Route, &aud, &c.Status, &c.ScheduledAt,
		&c.StartedAt, &c.FinishedAt, &c.Recipients, &c.Devices, &c.SentCount, &c.FailedCount,
		&c.RemovedTokens, &c.Error, &c.CreatedBy, &c.CreatedByName, &c.CreatedAt, &c.UpdatedAt)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return c, ErrNotFound
		}
		return c, wrapErr("scanPushCampaign: read row", err)
	}
	_ = json.Unmarshal(aud, &c.Audience)
	return c, nil
}

// CreatePushCampaign stores a new campaign (normally a draft).
func (s *Store) CreatePushCampaign(ctx context.Context, c domain.PushCampaign) error {
	_, err := s.Pool.Exec(ctx, `
		INSERT INTO push_campaigns (id, title, body, route, audience, status, scheduled_at, created_by)
		VALUES ($1, $2, $3, $4, $5, $6, $7, NULLIF($8, ''))`,
		c.ID, c.Title, c.Body, c.Route, jsonb(c.Audience), c.Status, c.ScheduledAt, c.CreatedBy)
	return wrapErr("CreatePushCampaign: insert into push_campaigns", err)
}

// UpdatePushCampaignDraft rewrites a draft's text and audience. Only
// drafts can change; anything else returns ErrConflict.
func (s *Store) UpdatePushCampaignDraft(ctx context.Context, c domain.PushCampaign) error {
	tag, err := s.Pool.Exec(ctx, `
		UPDATE push_campaigns SET title=$2, body=$3, route=$4, audience=$5, updated_at=now()
		WHERE id=$1 AND status='draft'`,
		c.ID, c.Title, c.Body, c.Route, jsonb(c.Audience))
	if err != nil {
		return wrapErr("UpdatePushCampaignDraft: update push_campaigns", err)
	}
	if tag.RowsAffected() == 0 {
		return s.pushCampaignMissingOr(ctx, c.ID)
	}
	return nil
}

// pushCampaignMissingOr tells "no such campaign" from "wrong status".
func (s *Store) pushCampaignMissingOr(ctx context.Context, id string) error {
	var exists bool
	if err := s.Pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM push_campaigns WHERE id=$1)`, id).Scan(&exists); err != nil {
		return wrapErr("pushCampaignMissingOr: select", err)
	}
	if !exists {
		return ErrNotFound
	}
	return ErrPushState
}

// PushCampaign loads one campaign.
func (s *Store) PushCampaign(ctx context.Context, id string) (domain.PushCampaign, error) {
	return scanPushCampaign(s.Pool.QueryRow(ctx, `
		SELECT `+pushCampaignCols+` FROM push_campaigns c
		LEFT JOIN users u ON u.id = c.created_by WHERE c.id=$1`, id))
}

// PushCampaigns lists campaigns newest first.
func (s *Store) PushCampaigns(ctx context.Context, limit int) ([]domain.PushCampaign, error) {
	if limit <= 0 || limit > 200 {
		limit = 100
	}
	rows, err := s.Pool.Query(ctx, `
		SELECT `+pushCampaignCols+` FROM push_campaigns c
		LEFT JOIN users u ON u.id = c.created_by
		ORDER BY c.created_at DESC LIMIT $1`, limit)
	if err != nil {
		return nil, wrapErr("PushCampaigns: query", err)
	}
	defer rows.Close()
	out := []domain.PushCampaign{}
	for rows.Next() {
		c, err := scanPushCampaign(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// SchedulePushCampaign moves a draft to scheduled for sendAt.
func (s *Store) SchedulePushCampaign(ctx context.Context, id string, sendAt time.Time) error {
	tag, err := s.Pool.Exec(ctx, `
		UPDATE push_campaigns SET status='scheduled', scheduled_at=$2, updated_at=now()
		WHERE id=$1 AND status='draft'`, id, sendAt)
	if err != nil {
		return wrapErr("SchedulePushCampaign: update push_campaigns", err)
	}
	if tag.RowsAffected() == 0 {
		return s.pushCampaignMissingOr(ctx, id)
	}
	return nil
}

// CancelPushCampaign takes a scheduled campaign back to draft, or cancels
// a draft outright.
func (s *Store) CancelPushCampaign(ctx context.Context, id string) (string, error) {
	var status string
	err := s.Pool.QueryRow(ctx, `
		UPDATE push_campaigns
		SET status = CASE status WHEN 'scheduled' THEN 'draft' ELSE 'cancelled' END,
		    scheduled_at = NULL, updated_at = now()
		WHERE id=$1 AND status IN ('draft', 'scheduled')
		RETURNING status`, id).Scan(&status)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", s.pushCampaignMissingOr(ctx, id)
	}
	return status, wrapErr("CancelPushCampaign: update push_campaigns", err)
}

// ClaimPushCampaign marks a draft as sending, for "send now". Only one
// caller can win the claim, so a double click sends once.
func (s *Store) ClaimPushCampaign(ctx context.Context, id string) (domain.PushCampaign, error) {
	tag, err := s.Pool.Exec(ctx, `
		UPDATE push_campaigns SET status='sending', started_at=now(), updated_at=now()
		WHERE id=$1 AND status='draft'`, id)
	if err != nil {
		return domain.PushCampaign{}, wrapErr("ClaimPushCampaign: update push_campaigns", err)
	}
	if tag.RowsAffected() == 0 {
		return domain.PushCampaign{}, s.pushCampaignMissingOr(ctx, id)
	}
	return s.PushCampaign(ctx, id)
}

// ClaimDuePushCampaigns marks every scheduled campaign whose time has come
// as sending and returns them. SKIP LOCKED keeps two API instances (or a
// River worker later) from claiming the same row.
func (s *Store) ClaimDuePushCampaigns(ctx context.Context, now time.Time) ([]string, error) {
	rows, err := s.Pool.Query(ctx, `
		UPDATE push_campaigns SET status='sending', started_at=now(), updated_at=now()
		WHERE id IN (
			SELECT id FROM push_campaigns
			WHERE status='scheduled' AND scheduled_at <= $1
			ORDER BY scheduled_at
			FOR UPDATE SKIP LOCKED
			LIMIT 10)
		RETURNING id`, now)
	if err != nil {
		return nil, wrapErr("ClaimDuePushCampaigns: update push_campaigns", err)
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, wrapErr("ClaimDuePushCampaigns: read row", err)
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

// FailStalePushCampaigns marks campaigns stuck in sending (the process
// stopped mid-send) as failed. They are not resent, since some devices
// may already have the message.
func (s *Store) FailStalePushCampaigns(ctx context.Context, olderThan time.Duration) (int64, error) {
	tag, err := s.Pool.Exec(ctx, `
		UPDATE push_campaigns
		SET status='failed', finished_at=now(), updated_at=now(),
		    error='Sending stopped part way (the server restarted). Check the counts before sending again.'
		WHERE status='sending' AND started_at < now() - make_interval(secs => $1)`,
		olderThan.Seconds())
	if err != nil {
		return 0, wrapErr("FailStalePushCampaigns: update push_campaigns", err)
	}
	return tag.RowsAffected(), nil
}

// UpdatePushCampaignProgress saves counts while a campaign sends.
func (s *Store) UpdatePushCampaignProgress(ctx context.Context, c domain.PushCampaign) error {
	_, err := s.Pool.Exec(ctx, `
		UPDATE push_campaigns SET recipients=$2, devices=$3, sent_count=$4, failed_count=$5,
		       removed_tokens=$6, updated_at=now()
		WHERE id=$1`,
		c.ID, c.Recipients, c.Devices, c.SentCount, c.FailedCount, c.RemovedTokens)
	return wrapErr("UpdatePushCampaignProgress: update push_campaigns", err)
}

// FinishPushCampaign records the end of a send.
func (s *Store) FinishPushCampaign(ctx context.Context, c domain.PushCampaign) error {
	_, err := s.Pool.Exec(ctx, `
		UPDATE push_campaigns SET status=$2, recipients=$3, devices=$4, sent_count=$5,
		       failed_count=$6, removed_tokens=$7, error=$8, finished_at=now(), updated_at=now()
		WHERE id=$1`,
		c.ID, c.Status, c.Recipients, c.Devices, c.SentCount, c.FailedCount, c.RemovedTokens, c.Error)
	return wrapErr("FinishPushCampaign: update push_campaigns", err)
}

// pushAudienceWhere builds the user/device filter for an audience.
func pushAudienceWhere(a domain.PushAudience) (string, []any) {
	roles := make([]string, 0, len(a.Roles))
	for _, r := range a.Roles {
		roles = append(roles, string(r))
	}
	args := []any{roles}
	where := []string{`u.role = ANY($1)`, `u.account_status = 'active'`, pushCampaignNewsSQL}
	if len(a.Platforms) > 0 {
		args = append(args, a.Platforms)
		where = append(where, fmt.Sprintf(`t.platform = ANY($%d)`, len(args)))
	}
	if a.LastActiveDays > 0 {
		args = append(args, a.LastActiveDays)
		where = append(where, fmt.Sprintf(`EXISTS (SELECT 1 FROM user_sessions us
			WHERE us.user_id = u.id AND us.last_used_at > now() - make_interval(days => $%d))`, len(args)))
	}
	return strings.Join(where, " AND "), args
}

// PushAudienceSize counts the people and devices an audience reaches.
func (s *Store) PushAudienceSize(ctx context.Context, a domain.PushAudience) (users, devices int, err error) {
	where, args := pushAudienceWhere(a)
	err = s.Pool.QueryRow(ctx, `
		SELECT COUNT(DISTINCT u.id), COUNT(*)
		FROM user_push_tokens t JOIN users u ON u.id = t.user_id
		WHERE `+where, args...).Scan(&users, &devices)
	return users, devices, wrapErr("PushAudienceSize: query row", err)
}

// PushAudienceTargets lists every device an audience reaches.
func (s *Store) PushAudienceTargets(ctx context.Context, a domain.PushAudience) ([]domain.PushTarget, error) {
	where, args := pushAudienceWhere(a)
	rows, err := s.Pool.Query(ctx, `
		SELECT u.id, t.device_token, t.id, t.platform
		FROM user_push_tokens t JOIN users u ON u.id = t.user_id
		WHERE `+where+` ORDER BY u.id`, args...)
	if err != nil {
		return nil, wrapErr("PushAudienceTargets: query", err)
	}
	defer rows.Close()
	var out []domain.PushTarget
	for rows.Next() {
		var t domain.PushTarget
		if err := rows.Scan(&t.UserID, &t.Token, &t.DeviceID, &t.Platform); err != nil {
			return nil, wrapErr("PushAudienceTargets: read row", err)
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// DeletePushTokensByValue drops device tokens FCM says are no longer
// registered (app uninstalled or token rotated).
func (s *Store) DeletePushTokensByValue(ctx context.Context, tokens []string) (int64, error) {
	if len(tokens) == 0 {
		return 0, nil
	}
	tag, err := s.Pool.Exec(ctx, `DELETE FROM user_push_tokens WHERE device_token = ANY($1)`, tokens)
	if err != nil {
		return 0, wrapErr("DeletePushTokensByValue: delete from user_push_tokens", err)
	}
	return tag.RowsAffected(), nil
}
