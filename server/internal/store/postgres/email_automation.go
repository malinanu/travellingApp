package postgres

import (
	"context"
	"encoding/json"
	"time"
)

// EmailAutomationSetting is an admin's saved switch and timings for one
// catalogue email (or the quiet-hours row). See migration 169.
type EmailAutomationSetting struct {
	Key       string         `json:"key"`
	Enabled   bool           `json:"enabled"`
	Timings   map[string]int `json:"timings"`
	UpdatedBy string         `json:"updatedBy,omitempty"`
	UpdatedAt time.Time      `json:"updatedAt"`
}

// ListEmailAutomationSettings returns every saved row.
func (s *Store) ListEmailAutomationSettings(ctx context.Context) ([]EmailAutomationSetting, error) {
	rows, err := s.Pool.Query(ctx, `
		SELECT email_key, enabled, timings, updated_by, updated_at
		FROM email_automation_settings ORDER BY email_key`)
	if err != nil {
		return nil, wrapErr("ListEmailAutomationSettings: select from email_automation_settings", err)
	}
	defer rows.Close()
	out := []EmailAutomationSetting{}
	for rows.Next() {
		var st EmailAutomationSetting
		var raw []byte
		if err := rows.Scan(&st.Key, &st.Enabled, &raw, &st.UpdatedBy, &st.UpdatedAt); err != nil {
			return nil, wrapErr("ListEmailAutomationSettings: read row", err)
		}
		st.Timings = map[string]int{}
		if len(raw) > 0 {
			// A value that isn't a whole number is dropped, not fatal: the
			// code default applies instead.
			var loose map[string]any
			if json.Unmarshal(raw, &loose) == nil {
				for k, v := range loose {
					if f, ok := v.(float64); ok && f == float64(int(f)) {
						st.Timings[k] = int(f)
					}
				}
			}
		}
		out = append(out, st)
	}
	return out, rows.Err()
}

// SaveEmailAutomationSetting inserts or replaces one row and returns it as
// stored.
func (s *Store) SaveEmailAutomationSetting(ctx context.Context, st EmailAutomationSetting) (EmailAutomationSetting, error) {
	if st.Timings == nil {
		st.Timings = map[string]int{}
	}
	err := s.Pool.QueryRow(ctx, `
		INSERT INTO email_automation_settings (email_key, enabled, timings, updated_by, updated_at)
		VALUES ($1, $2, $3, $4, now())
		ON CONFLICT (email_key) DO UPDATE SET
			enabled = EXCLUDED.enabled, timings = EXCLUDED.timings,
			updated_by = EXCLUDED.updated_by, updated_at = now()
		RETURNING updated_at`,
		st.Key, st.Enabled, jsonb(st.Timings), st.UpdatedBy).Scan(&st.UpdatedAt)
	return st, wrapErr("SaveEmailAutomationSetting: insert into email_automation_settings", err)
}
