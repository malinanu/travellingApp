package postgres

import (
	"context"
	"time"
)

// JobSetting is an admin override for one scheduled task (job_settings).
type JobSetting struct {
	Kind         string    `json:"kind"`
	Paused       bool      `json:"paused"`
	IntervalSecs *int      `json:"intervalSecs,omitempty"` // nil: no interval override
	UpdatedBy    string    `json:"updatedBy,omitempty"`
	UpdatedAt    time.Time `json:"updatedAt"`
}

// JobSettings returns every override, keyed by task name.
func (s *Store) JobSettings(ctx context.Context) (map[string]JobSetting, error) {
	rows, err := s.Pool.Query(ctx, `SELECT kind, paused, interval_secs, updated_by, updated_at FROM job_settings`)
	if err != nil {
		return nil, wrapErr("JobSettings: select from job_settings", err)
	}
	defer rows.Close()
	out := map[string]JobSetting{}
	for rows.Next() {
		var j JobSetting
		if err := rows.Scan(&j.Kind, &j.Paused, &j.IntervalSecs, &j.UpdatedBy, &j.UpdatedAt); err != nil {
			return nil, wrapErr("JobSettings: read row", err)
		}
		out[j.Kind] = j
	}
	return out, rows.Err()
}

// JobPaused reports whether a task is paused. No row means not paused.
func (s *Store) JobPaused(ctx context.Context, kind string) (bool, error) {
	var paused bool
	err := s.Pool.QueryRow(ctx, `SELECT COALESCE((SELECT paused FROM job_settings WHERE kind = $1), false)`, kind).Scan(&paused)
	return paused, wrapErr("JobPaused: select", err)
}

// SetJobPaused pauses or resumes a task, keeping any interval override.
func (s *Store) SetJobPaused(ctx context.Context, kind string, paused bool, by string) error {
	_, err := s.Pool.Exec(ctx, `
		INSERT INTO job_settings (kind, paused, updated_by, updated_at) VALUES ($1, $2, $3, now())
		ON CONFLICT (kind) DO UPDATE SET paused = EXCLUDED.paused, updated_by = EXCLUDED.updated_by, updated_at = now()`,
		kind, paused, by)
	if err != nil {
		return wrapErr("SetJobPaused: insert into job_settings", err)
	}
	return s.pruneJobSetting(ctx, kind)
}

// SetJobInterval sets (secs > 0) or clears (secs nil) a task's interval
// override, keeping its paused flag.
func (s *Store) SetJobInterval(ctx context.Context, kind string, secs *int, by string) error {
	_, err := s.Pool.Exec(ctx, `
		INSERT INTO job_settings (kind, interval_secs, updated_by, updated_at) VALUES ($1, $2, $3, now())
		ON CONFLICT (kind) DO UPDATE SET interval_secs = EXCLUDED.interval_secs, updated_by = EXCLUDED.updated_by, updated_at = now()`,
		kind, secs, by)
	if err != nil {
		return wrapErr("SetJobInterval: insert into job_settings", err)
	}
	return s.pruneJobSetting(ctx, kind)
}

// pruneJobSetting drops a row that no longer overrides anything.
func (s *Store) pruneJobSetting(ctx context.Context, kind string) error {
	_, err := s.Pool.Exec(ctx, `DELETE FROM job_settings WHERE kind = $1 AND NOT paused AND interval_secs IS NULL`, kind)
	return wrapErr("pruneJobSetting: delete from job_settings", err)
}
