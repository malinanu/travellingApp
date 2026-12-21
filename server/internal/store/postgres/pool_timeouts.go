package postgres

import (
	"context"
	"log"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

// Timeouts are Postgres session limits set on every pooled connection.
// Zero leaves that limit off.
//
// statement_timeout stops one runaway query from holding a connection
// (and its locks) after the request that started it has given up: the
// API's http.Server write timeout doesn't cancel the handler's context,
// so without it a slow query keeps running and a few of them can drain
// the pool. idle_in_transaction_session_timeout ends a session that
// opened a transaction and stopped, which would otherwise hold row locks
// and block vacuum.
type Timeouts struct {
	Statement     time.Duration
	IdleInTx      time.Duration
	envStatement  string
	envIdleInTx   string
	defaultSource string
}

// APITimeouts are the limits for the API process: 30s per statement (the
// same as the HTTP write timeout, past which nobody gets the answer) and
// 60s idle in a transaction. DB_STATEMENT_TIMEOUT and
// DB_IDLE_IN_TX_TIMEOUT override them ("0" or "off" turns one off).
func APITimeouts() Timeouts {
	return Timeouts{
		Statement: 30 * time.Second, IdleInTx: time.Minute,
		envStatement: "DB_STATEMENT_TIMEOUT", envIdleInTx: "DB_IDLE_IN_TX_TIMEOUT",
		defaultSource: "api",
	}.fromEnv()
}

// WorkerTimeouts are the limits for the worker. Each job already has its
// own timeout, which cancels its queries, so no statement limit is set by
// default; a transaction left idle is ended after 5 minutes.
// DB_WORKER_STATEMENT_TIMEOUT and DB_WORKER_IDLE_IN_TX_TIMEOUT override them.
func WorkerTimeouts() Timeouts {
	return Timeouts{
		Statement: 0, IdleInTx: 5 * time.Minute,
		envStatement: "DB_WORKER_STATEMENT_TIMEOUT", envIdleInTx: "DB_WORKER_IDLE_IN_TX_TIMEOUT",
		defaultSource: "worker",
	}.fromEnv()
}

func (t Timeouts) fromEnv() Timeouts {
	if d, ok := parseTimeoutEnv(t.envStatement); ok {
		t.Statement = d
	}
	if d, ok := parseTimeoutEnv(t.envIdleInTx); ok {
		t.IdleInTx = d
	}
	return t
}

// parseTimeoutEnv reads a Go duration ("45s", "2m") or a bare number of
// seconds. "0", "off" and "none" mean no limit. A value that doesn't parse
// is logged and ignored, so a typo keeps the default rather than turning
// the limit off.
func parseTimeoutEnv(name string) (time.Duration, bool) {
	if name == "" {
		return 0, false
	}
	v := strings.ToLower(strings.TrimSpace(os.Getenv(name)))
	switch v {
	case "":
		return 0, false
	case "0", "off", "none", "disabled":
		return 0, true
	}
	if d, err := time.ParseDuration(v); err == nil && d >= 0 {
		return d, true
	}
	if n, err := strconv.Atoi(v); err == nil && n >= 0 {
		return time.Duration(n) * time.Second, true
	}
	log.Printf("postgres: ignoring %s=%q (want a duration like 30s, or off)", name, v)
	return 0, false
}

// apply sets the limits as startup parameters, unless the connection URL
// already sets them (a URL option always wins).
func (t Timeouts) apply(cfg *pgxpool.Config, url string) {
	set := func(param string, d time.Duration) {
		if d <= 0 || strings.Contains(url, param) {
			return
		}
		if cfg.ConnConfig.RuntimeParams == nil {
			cfg.ConnConfig.RuntimeParams = map[string]string{}
		}
		cfg.ConnConfig.RuntimeParams[param] = strconv.FormatInt(d.Milliseconds(), 10)
	}
	set("statement_timeout", t.Statement)
	set("idle_in_transaction_session_timeout", t.IdleInTx)
}

// ConnectWithTimeouts opens the pool like Connect and sets t on every
// connection. The API and the worker use it; one-off commands (seed,
// imports) use Connect, which sets no limits.
func ConnectWithTimeouts(ctx context.Context, url string, t Timeouts) (*Store, error) {
	cfg, err := poolConfigFromEnv(url)
	if err != nil {
		return nil, err
	}
	t.apply(cfg, url)
	if t.defaultSource == "" {
		t.defaultSource = "custom"
	}
	log.Printf("postgres (%s): statement_timeout=%s idle_in_transaction_session_timeout=%s",
		t.defaultSource, describeTimeout(cfg, "statement_timeout"), describeTimeout(cfg, "idle_in_transaction_session_timeout"))
	return connectPool(ctx, cfg)
}

func describeTimeout(cfg *pgxpool.Config, param string) string {
	if v, ok := cfg.ConnConfig.RuntimeParams[param]; ok {
		return v + "ms"
	}
	return "server default"
}

// migrationPool opens a two-connection pool to the same database with the
// session limits of p lifted.
func migrationPool(ctx context.Context, p *pgxpool.Pool) (*pgxpool.Pool, error) {
	cfg := p.Config()
	cfg.MaxConns = 2
	cfg.MinConns = 0
	params := map[string]string{}
	for k, v := range cfg.ConnConfig.RuntimeParams {
		params[k] = v
	}
	params["statement_timeout"] = "0"
	params["idle_in_transaction_session_timeout"] = "0"
	cfg.ConnConfig.RuntimeParams = params
	return pgxpool.NewWithConfig(ctx, cfg)
}
