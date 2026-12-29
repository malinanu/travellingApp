package postgres

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/jackc/pgx/v5"

	"github.com/spotto/server/internal/matching"
)

// MatchVisitorSettings returns the visitor matching config staff saved
// (platform_settings key "matching_visitor"), or the defaults until then.
// Keys an older saved config lacks keep their defaults.
func (s *Store) MatchVisitorSettings(ctx context.Context) (matching.VisitorConfig, error) {
	var raw []byte
	err := s.Pool.QueryRow(ctx, `SELECT value FROM platform_settings WHERE key = $1`, matching.VisitorSettingsKey).Scan(&raw)
	if errors.Is(err, pgx.ErrNoRows) {
		return matching.VisitorDefaults(), nil
	}
	if err != nil {
		return matching.VisitorDefaults(), wrapErr("MatchVisitorSettings: select from platform_settings", err)
	}
	cfg := matching.VisitorDefaults()
	if err := json.Unmarshal(raw, &cfg); err != nil {
		return matching.VisitorDefaults(), wrapErr("MatchVisitorSettings: decode json", err)
	}
	return cfg.Normalize(), nil
}

// SetMatchVisitorSettings saves the visitor matching config. The caller
// validates it.
func (s *Store) SetMatchVisitorSettings(ctx context.Context, cfg matching.VisitorConfig) error {
	_, err := s.Pool.Exec(ctx, `
		INSERT INTO platform_settings (key, value) VALUES ($1, $2)
		ON CONFLICT (key) DO UPDATE SET value = EXCLUDED.value`, matching.VisitorSettingsKey, jsonb(cfg))
	return wrapErr("SetMatchVisitorSettings: insert into platform_settings", err)
}
