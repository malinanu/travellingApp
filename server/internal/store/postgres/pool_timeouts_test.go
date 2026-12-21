package postgres

import (
	"context"
	"errors"
	"os"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

func TestTimeoutsFromEnv(t *testing.T) {
	t.Setenv("DB_STATEMENT_TIMEOUT", "")
	t.Setenv("DB_IDLE_IN_TX_TIMEOUT", "")
	api := APITimeouts()
	if api.Statement != 30*time.Second || api.IdleInTx != time.Minute {
		t.Fatalf("api defaults = %v/%v", api.Statement, api.IdleInTx)
	}
	t.Setenv("DB_WORKER_STATEMENT_TIMEOUT", "")
	t.Setenv("DB_WORKER_IDLE_IN_TX_TIMEOUT", "")
	w := WorkerTimeouts()
	if w.Statement != 0 || w.IdleInTx != 5*time.Minute {
		t.Fatalf("worker defaults = %v/%v", w.Statement, w.IdleInTx)
	}

	for in, want := range map[string]time.Duration{"45s": 45 * time.Second, "2m": 2 * time.Minute, "90": 90 * time.Second, "off": 0, "0": 0} {
		t.Setenv("DB_STATEMENT_TIMEOUT", in)
		if got := APITimeouts().Statement; got != want {
			t.Errorf("DB_STATEMENT_TIMEOUT=%q: got %v, want %v", in, got, want)
		}
	}
	// A typo keeps the default instead of switching the limit off.
	t.Setenv("DB_STATEMENT_TIMEOUT", "30 seconds")
	if got := APITimeouts().Statement; got != 30*time.Second {
		t.Errorf("bad value: got %v, want the 30s default", got)
	}
}

func TestTimeoutsApply(t *testing.T) {
	const base = "postgres://u:p@localhost:5432/db?sslmode=disable"
	cfg, _ := PoolConfig(base, 0)
	Timeouts{Statement: 30 * time.Second, IdleInTx: time.Minute}.apply(cfg, base)
	if cfg.ConnConfig.RuntimeParams["statement_timeout"] != "30000" ||
		cfg.ConnConfig.RuntimeParams["idle_in_transaction_session_timeout"] != "60000" {
		t.Fatalf("params = %v", cfg.ConnConfig.RuntimeParams)
	}
	// Off leaves the server default alone.
	cfg, _ = PoolConfig(base, 0)
	Timeouts{}.apply(cfg, base)
	if _, ok := cfg.ConnConfig.RuntimeParams["statement_timeout"]; ok {
		t.Fatal("zero timeout should not be set")
	}
	// A URL that sets it wins.
	url := base + "&statement_timeout=5000"
	cfg, _ = PoolConfig(url, 0)
	Timeouts{Statement: 30 * time.Second}.apply(cfg, url)
	if cfg.ConnConfig.RuntimeParams["statement_timeout"] != "5000" {
		t.Fatalf("URL value overridden: %v", cfg.ConnConfig.RuntimeParams)
	}
}

// On a real database: a slow query is cancelled, migrating still works
// with the limit on (and doesn't leave it lifted), and a transaction left
// idle is ended.
func TestTimeoutsOnDatabase(t *testing.T) {
	url := os.Getenv("SPOTTO_TEST_DATABASE_URL")
	if url == "" {
		url = "postgres://postgres:admin123@localhost:5432/spotto?sslmode=disable"
	}
	ctx := context.Background()
	cctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	t.Setenv("DB_MAX_CONNS", "2")
	store, err := ConnectWithTimeouts(cctx, url, Timeouts{Statement: 300 * time.Millisecond, IdleInTx: 500 * time.Millisecond})
	if err != nil {
		if os.Getenv("SPOTTO_REQUIRE_DB") == "1" {
			t.Fatalf("SPOTTO_REQUIRE_DB=1 but the test database is unreachable: %v", err)
		}
		t.Skipf("skipping: no local postgres available: %v", err)
	}
	defer store.Close()

	_, err = store.Pool.Exec(ctx, `SELECT pg_sleep(2)`)
	var pgErr *pgconn.PgError
	if !errors.As(err, &pgErr) || pgErr.Code != "57014" {
		t.Fatalf("slow query: want query_canceled (57014), got %v", err)
	}

	mp, err := migrationPool(ctx, store.Pool)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := mp.Exec(ctx, `SELECT pg_sleep(0.6)`); err != nil {
		t.Fatalf("migration pool should have no statement limit: %v", err)
	}
	mp.Close()

	if err := store.Migrate(ctx); err != nil {
		t.Fatalf("migrate with a statement timeout: %v", err)
	}
	// Every pooled connection still carries the limit afterwards.
	c1, err := store.Pool.Acquire(ctx)
	if err != nil {
		t.Fatal(err)
	}
	c2, err := store.Pool.Acquire(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []interface {
		QueryRow(context.Context, string, ...any) pgx.Row
	}{c1, c2} {
		var v string
		if err := c.QueryRow(ctx, `SHOW statement_timeout`).Scan(&v); err != nil {
			t.Fatal(err)
		}
		if v != "300ms" {
			t.Fatalf("statement_timeout after migrate = %q, want 300ms", v)
		}
	}
	c1.Release()
	c2.Release()

	tx, err := store.Pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec(ctx, `SELECT 1`); err != nil {
		t.Fatal(err)
	}
	time.Sleep(1200 * time.Millisecond)
	if _, err := tx.Exec(ctx, `SELECT 1`); err == nil {
		t.Fatal("transaction left idle should have been ended")
	}
	_ = tx.Rollback(ctx)
}
