package postgres

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/jackc/pgx/v5"

	"github.com/spotto/server/internal/domain"
)

// SponsoredSlotSettings returns the sponsored slot config staff saved
// (platform_settings key "sponsored_slot"), or the defaults until then.
// Keys an older saved value lacks keep their defaults.
func (s *Store) SponsoredSlotSettings(ctx context.Context) (domain.SponsoredSlotConfig, error) {
	if s == nil || s.Pool == nil {
		return domain.SponsoredSlotDefaults(), nil
	}
	var raw []byte
	err := s.Pool.QueryRow(ctx, `SELECT value FROM platform_settings WHERE key = $1`, domain.SponsoredSlotSettingsKey).Scan(&raw)
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.SponsoredSlotDefaults(), nil
	}
	if err != nil {
		return domain.SponsoredSlotDefaults(), wrapErr("SponsoredSlotSettings: select from platform_settings", err)
	}
	cfg := domain.SponsoredSlotDefaults()
	if err := json.Unmarshal(raw, &cfg); err != nil {
		return domain.SponsoredSlotDefaults(), wrapErr("SponsoredSlotSettings: decode json", err)
	}
	if err := cfg.Validate(); err != nil {
		return domain.SponsoredSlotDefaults(), err
	}
	return cfg, nil
}

// SetSponsoredSlotSettings saves the sponsored slot config. The caller
// validates it.
func (s *Store) SetSponsoredSlotSettings(ctx context.Context, cfg domain.SponsoredSlotConfig) error {
	_, err := s.Pool.Exec(ctx, `
		INSERT INTO platform_settings (key, value) VALUES ($1, $2)
		ON CONFLICT (key) DO UPDATE SET value = EXCLUDED.value`, domain.SponsoredSlotSettingsKey, jsonb(cfg))
	return wrapErr("SetSponsoredSlotSettings: insert into platform_settings", err)
}
