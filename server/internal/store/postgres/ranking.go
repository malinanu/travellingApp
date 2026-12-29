package postgres

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/jackc/pgx/v5"

	"github.com/spotto/server/internal/matching"
)

// RankingSettings returns the unified-ranking switch and search blend staff
// saved (platform_settings key "ranking_unified"), or the defaults (on)
// until then. Keys an older saved value lacks keep their defaults.
func (s *Store) RankingSettings(ctx context.Context) (matching.RankingConfig, error) {
	if s == nil || s.Pool == nil {
		return matching.RankingDefaults(), nil
	}
	var raw []byte
	err := s.Pool.QueryRow(ctx, `SELECT value FROM platform_settings WHERE key = $1`, matching.RankingSettingsKey).Scan(&raw)
	if errors.Is(err, pgx.ErrNoRows) {
		return matching.RankingDefaults(), nil
	}
	if err != nil {
		return matching.RankingDefaults(), wrapErr("RankingSettings: select from platform_settings", err)
	}
	cfg := matching.RankingDefaults()
	if err := json.Unmarshal(raw, &cfg); err != nil || cfg.Validate() != nil {
		return matching.RankingDefaults(), wrapErr("RankingSettings: decode json", err)
	}
	return cfg, nil
}

// SetRankingSettings saves the unified-ranking config. The caller validates it.
func (s *Store) SetRankingSettings(ctx context.Context, cfg matching.RankingConfig) error {
	_, err := s.Pool.Exec(ctx, `
		INSERT INTO platform_settings (key, value) VALUES ($1, $2)
		ON CONFLICT (key) DO UPDATE SET value = EXCLUDED.value`, matching.RankingSettingsKey, jsonb(cfg))
	return wrapErr("SetRankingSettings: insert into platform_settings", err)
}
