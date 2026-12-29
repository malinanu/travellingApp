package postgres

import (
	"context"
	"encoding/json"
	"log"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/spotto/server/internal/domain"
)

var (
	pkgMemMu      sync.RWMutex
	pkgMemCfg     *domain.PackagesConfig
	legacyPkgOnce sync.Once
)

// GetVendorPackages returns the vendor subscription packages and feature pool configuration.
// If not yet saved in platform_settings, it returns the default
// tiers (small cafe, mid-range, upper range: LKR 3,000, 6,000, 12,000 a month).
func (s *Store) GetVendorPackages(ctx context.Context) (domain.PackagesConfig, error) {
	if s == nil || s.Pool == nil {
		pkgMemMu.RLock()
		defer pkgMemMu.RUnlock()
		if pkgMemCfg != nil {
			return domain.UpgradeCatalogue(*pkgMemCfg), nil
		}
		return domain.DefaultPackagesConfig(), nil
	}

	var val string
	err := s.Pool.QueryRow(ctx, `SELECT value FROM platform_settings WHERE key = 'vendor_packages'`).Scan(&val)
	if err == pgx.ErrNoRows {
		def := domain.DefaultPackagesConfig()
		return def, nil
	}
	if err != nil {
		pkgMemMu.RLock()
		defer pkgMemMu.RUnlock()
		if pkgMemCfg != nil {
			return domain.UpgradeCatalogue(*pkgMemCfg), nil
		}
		return domain.DefaultPackagesConfig(), wrapErr("GetVendorPackages: select from platform_settings", err)
	}

	var cfg domain.PackagesConfig
	if err := json.Unmarshal([]byte(val), &cfg); err != nil {
		log.Printf("packages: saved vendor_packages setting isn't valid JSON, serving built-in packages until an admin re-saves: %v", err)
		return domain.DefaultPackagesConfig(), nil
	}

	// Safety check: ensure packages array is not empty
	if len(cfg.Packages) == 0 {
		return domain.DefaultPackagesConfig(), nil
	}
	// A config saved before prices moved to LKR has no currency and USD
	// prices under other keys; charging those numbers as rupees would be
	// wrong, so serve the LKR defaults until an admin saves again.
	if cfg.Packages[0].Currency != domain.PackageCurrency {
		legacyPkgOnce.Do(func() {
			log.Printf("packages: saved config predates LKR pricing; serving defaults until an admin re-saves")
		})
		return domain.DefaultPackagesConfig(), nil
	}

	// A config saved before the analytics features and promotions existed
	// gets them with their defaults, keeping every edit the admin made.
	cfg = domain.UpgradeCatalogue(cfg)
	domain.FillPackageLimitDefaults(&cfg)
	return cfg, nil
}

// SaveVendorPackages updates the vendor subscription packages and master feature pool in platform_settings.
func (s *Store) SaveVendorPackages(ctx context.Context, cfg domain.PackagesConfig) error {
	cfg.UpdatedAt = time.Now()
	domain.FillPackageLimitDefaults(&cfg)

	pkgMemMu.Lock()
	pkgMemCfg = &cfg
	pkgMemMu.Unlock()

	if s == nil || s.Pool == nil {
		return nil
	}

	b, err := json.Marshal(cfg)
	if err != nil {
		return wrapErr("SaveVendorPackages: encode json", err)
	}

	_, err = s.Pool.Exec(ctx, `
		INSERT INTO platform_settings (key, value) VALUES ('vendor_packages', $1)
		ON CONFLICT (key) DO UPDATE SET value = EXCLUDED.value
	`, b)
	return wrapErr("SaveVendorPackages: insert into platform_settings", err)
}
