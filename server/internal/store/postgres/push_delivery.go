package postgres

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/spotto/server/internal/domain"
)

// Push delivery log, traveller push settings and the devices a send goes
// to (ClickUp BG4 part B). Migration 162.

// flashSaleAudienceSQL picks, from users u, the travellers a flash sale may
// reach: active travellers whose "nearby flash sales" switch is on (on
// unless they turned it off).
const flashSaleAudienceSQL = `u.role = 'traveller' AND u.account_status = 'active'
	AND COALESCE((SELECT ps.flash_sales FROM user_push_settings ps WHERE ps.user_id = u.id), true)`

// pushCampaignNewsSQL sends admin push campaigns ("Offers & promotions",
// stored as news) to every traveller except those who switched it off; a
// traveller with no settings row is on. Vendors and other roles are
// unaffected.
const pushCampaignNewsSQL = `(u.role <> 'traveller'
	OR COALESCE((SELECT ps.news FROM user_push_settings ps WHERE ps.user_id = u.id), true))`

func scanPushDevices(rows pgx.Rows) ([]domain.PushDevice, error) {
	defer rows.Close()
	var out []domain.PushDevice
	for rows.Next() {
		var d domain.PushDevice
		if err := rows.Scan(&d.ID, &d.UserID, &d.Token, &d.Platform); err != nil {
			return nil, wrapErr("scanPushDevices: read row", err)
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

// UserPushDevices lists a user's registered devices.
func (s *Store) UserPushDevices(ctx context.Context, userID string) ([]domain.PushDevice, error) {
	rows, err := s.Pool.Query(ctx, `
		SELECT id, user_id, device_token, platform FROM user_push_tokens
		WHERE user_id = $1 ORDER BY created_at`, userID)
	if err != nil {
		return nil, wrapErr("UserPushDevices: select from user_push_tokens", err)
	}
	return scanPushDevices(rows)
}

// FlashAudienceDevices lists every device of the travellers seen near the
// point on day who may get a flash sale push.
func (s *Store) FlashAudienceDevices(ctx context.Context, lat, lng, radiusKm float64, day time.Time) ([]domain.PushDevice, error) {
	rows, err := s.Pool.Query(ctx, nearbyTravellersCTE+`
		SELECT t.id, t.user_id, t.device_token, t.platform
		FROM near JOIN users u ON u.id = near.user_id
		JOIN user_push_tokens t ON t.user_id = u.id
		WHERE `+flashSaleAudienceSQL+`
		ORDER BY t.user_id, t.id`,
		lat, lng, radiusKm, day.Format("2006-01-02"))
	if err != nil {
		return nil, wrapErr("FlashAudienceDevices: query", err)
	}
	return scanPushDevices(rows)
}

// WritePushDeliveryLog saves one batch of outcomes. Rows for an account
// deleted meanwhile are skipped.
func (s *Store) WritePushDeliveryLog(ctx context.Context, entries []domain.PushDeliveryLog) error {
	if len(entries) == 0 {
		return nil
	}
	n := len(entries)
	users, vendors, devices := make([]string, n), make([]string, n), make([]string, n)
	platforms, kinds, statuses, codes := make([]string, n), make([]string, n), make([]string, n), make([]string, n)
	for i, e := range entries {
		users[i], vendors[i], devices[i] = e.UserID, e.VendorID, e.DeviceID
		platforms[i], kinds[i], statuses[i], codes[i] = e.Platform, e.Kind, e.Status, e.ErrorCode
	}
	_, err := s.Pool.Exec(ctx, `
		INSERT INTO push_delivery_log (user_id, vendor_id, device_id, platform, kind, status, error_code)
		SELECT l.user_id, NULLIF(l.vendor_id, ''), l.device_id, l.platform, l.kind, l.status, l.error_code
		FROM unnest($1::text[], $2::text[], $3::text[], $4::text[], $5::text[], $6::text[], $7::text[])
			AS l(user_id, vendor_id, device_id, platform, kind, status, error_code)
		WHERE EXISTS (SELECT 1 FROM users u WHERE u.id = l.user_id)`,
		users, vendors, devices, platforms, kinds, statuses, codes)
	return wrapErr("WritePushDeliveryLog: insert into push_delivery_log", err)
}

// PrunePushDeliveryLog deletes log rows older than cutoff, batch rows at a
// time so a large backlog never holds one long lock.
func (s *Store) PrunePushDeliveryLog(ctx context.Context, cutoff time.Time, batch int) (int64, error) {
	if batch <= 0 {
		batch = 10000
	}
	var total int64
	for {
		tag, err := s.Pool.Exec(ctx, `
			WITH old AS (
				SELECT id FROM push_delivery_log WHERE created_at < $1 ORDER BY id LIMIT $2
			)
			DELETE FROM push_delivery_log p USING old WHERE p.id = old.id`, cutoff, batch)
		if err != nil {
			return total, wrapErr("PrunePushDeliveryLog: delete from push_delivery_log", err)
		}
		total += tag.RowsAffected()
		if tag.RowsAffected() < int64(batch) {
			return total, nil
		}
		if err := ctx.Err(); err != nil {
			return total, err
		}
	}
}

// UserPushSettings returns a traveller's push switches, or the defaults if
// they never changed one.
func (s *Store) UserPushSettings(ctx context.Context, userID string) (domain.PushSettings, error) {
	var p domain.PushSettings
	err := s.Pool.QueryRow(ctx, `
		SELECT bookings, flash_sales, inspiration, news FROM user_push_settings WHERE user_id = $1`,
		userID).Scan(&p.Bookings, &p.FlashSales, &p.Inspiration, &p.News)
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.DefaultPushSettings(), nil
	}
	if err != nil {
		return domain.DefaultPushSettings(), wrapErr("UserPushSettings: select from user_push_settings", err)
	}
	return p, nil
}

// SetUserPushSettings saves all four switches.
func (s *Store) SetUserPushSettings(ctx context.Context, userID string, p domain.PushSettings) error {
	_, err := s.Pool.Exec(ctx, `
		INSERT INTO user_push_settings (user_id, bookings, flash_sales, inspiration, news, updated_at)
		VALUES ($1, $2, $3, $4, $5, now())
		ON CONFLICT (user_id) DO UPDATE SET
			bookings = EXCLUDED.bookings, flash_sales = EXCLUDED.flash_sales,
			inspiration = EXCLUDED.inspiration, news = EXCLUDED.news, updated_at = now()`,
		userID, p.Bookings, p.FlashSales, p.Inspiration, p.News)
	return wrapErr("SetUserPushSettings: insert into user_push_settings", err)
}
