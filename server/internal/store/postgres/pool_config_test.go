package postgres

import (
	"testing"
	"time"
)

func TestPoolConfig(t *testing.T) {
	const base = "postgres://u:p@localhost:5432/db?sslmode=disable"

	cfg, err := PoolConfig(base, 0)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.MaxConns != DefaultMaxConns {
		t.Fatalf("default MaxConns = %d, want %d", cfg.MaxConns, DefaultMaxConns)
	}
	if cfg.MaxConnIdleTime != 5*time.Minute || cfg.MaxConnLifetime != time.Hour {
		t.Fatalf("idle/lifetime = %v/%v", cfg.MaxConnIdleTime, cfg.MaxConnLifetime)
	}

	cfg, _ = PoolConfig(base, 40)
	if cfg.MaxConns != 40 {
		t.Fatalf("DB_MAX_CONNS ignored: %d", cfg.MaxConns)
	}

	cfg, _ = PoolConfig(base, 1<<40)
	if cfg.MaxConns != MaxPoolConns {
		t.Fatalf("huge DB_MAX_CONNS not capped: %d", cfg.MaxConns)
	}

	// pool_max_conns in the URL wins over DB_MAX_CONNS.
	cfg, _ = PoolConfig(base+"&pool_max_conns=7", 40)
	if cfg.MaxConns != 7 {
		t.Fatalf("URL pool_max_conns ignored: %d", cfg.MaxConns)
	}
}
