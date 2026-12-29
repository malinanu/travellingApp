package postgres

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/jackc/pgx/v5"

	"github.com/spotto/server/internal/brand"
	"github.com/spotto/server/internal/domain"
)

// DefaultAppConfig is used until an admin saves the App config page. It
// checks no versions, keeps every feature on and points support at the
// brand's support address.
func DefaultAppConfig() domain.AppConfig {
	flags := map[string]bool{}
	for _, f := range domain.AppFeatureFlags {
		flags[f.Key] = f.Default
	}
	return domain.AppConfig{
		Android:     domain.AppPlatformConfig{StoreURL: "https://play.google.com/store/apps/details?id=com.spotto.spotto"},
		Flags:       flags,
		VoiceSearch: domain.AppVoiceSearch{MaxQuestions: domain.VoiceMaxQuestionsDefault},
		AskAgain:    domain.AppAskAgain{NotNowSnoozeDays: domain.AskAgainSnoozeDaysDefault, MaxNotNow: domain.AskAgainMaxNotNowDefault},
		Links: domain.AppLinks{
			SupportEmail: brand.SupportEmail,
			PrivacyURL:   "https://" + brand.Domain + "/privacy",
			TermsURL:     "https://" + brand.Domain + "/terms",
		},

		GuideProximity: domain.DefaultGuideProximity(),
	}
}

// GetAppConfig returns the saved app config, with defaults for anything
// never saved (including flags added to the catalog later).
func (s *Store) GetAppConfig(ctx context.Context) (domain.AppConfig, error) {
	def := DefaultAppConfig()
	var raw []byte
	err := s.Pool.QueryRow(ctx, `SELECT value FROM platform_settings WHERE key = 'app_config'`).Scan(&raw)
	if errors.Is(err, pgx.ErrNoRows) {
		return def, nil
	}
	if err != nil {
		return def, wrapErr("GetAppConfig: select from platform_settings", err)
	}
	cfg := def
	cfg.Flags = nil
	if err := json.Unmarshal(raw, &cfg); err != nil {
		return def, wrapErr("GetAppConfig: decode json", err)
	}
	merged := def.Flags
	for k, v := range cfg.Flags {
		if _, known := merged[k]; known {
			merged[k] = v
		}
	}
	cfg.Flags = merged
	return cfg, nil
}

// SaveAppConfig stores the whole app config.
func (s *Store) SaveAppConfig(ctx context.Context, cfg domain.AppConfig) error {
	_, err := s.Pool.Exec(ctx, `
		INSERT INTO platform_settings (key, value) VALUES ('app_config', $1)
		ON CONFLICT (key) DO UPDATE SET value = EXCLUDED.value`, jsonb(cfg))
	return wrapErr("SaveAppConfig: insert into platform_settings", err)
}
