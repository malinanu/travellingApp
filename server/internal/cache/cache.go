// Package cache provides a shared key-value cache and distributed counter
// backed by Redis when REDIS_URL is configured, falling back to an
// in-memory store for single-node dev and tests. All keys are prefixed with
// "spotto:" so Spotto stays isolated under a shared Redis ACL user.
package cache

import (
	"bufio"
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"log"
	"math"
	"math/rand/v2"
	"net"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/spotto/server/internal/rkeys"
)

// KeyPrefix isolates all Spotto keys on a shared Redis server.
const KeyPrefix = rkeys.Prefix

// EnforceKeyPrefix, when true (set in tests), causes cache operations to reject
// keys that were not built with rkeys.K().
var EnforceKeyPrefix bool

// PrefixKey prepends KeyPrefix if not already present.
func PrefixKey(key string) string {
	if rkeys.HasPrefix(key) {
		return key
	}
	return rkeys.Prefix + key
}

func checkKey(key string) (string, error) {
	if EnforceKeyPrefix && !rkeys.HasPrefix(key) {
		return "", fmt.Errorf("cache: key %q must be built with rkeys.K()", key)
	}
	return PrefixKey(key), nil
}

// TTLWithJitter adds symmetric random jitter (up to +-pct of base) to avoid
// thundering-herd cache stampedes.
func TTLWithJitter(base time.Duration, pct float64) time.Duration {
	if base <= 0 || pct <= 0 {
		return base
	}
	if pct > 0.5 {
		pct = 0.5
	}
	delta := float64(base) * pct * (2*rand.Float64() - 1)
	out := time.Duration(float64(base) + delta)
	if out < time.Second {
		return time.Second
	}
	return out
}

// Store is the shared cache and counter interface used by HTTP handlers and
// distributed rate limiters.
type Store interface {
	Get(ctx context.Context, key string) ([]byte, bool, error)
	Set(ctx context.Context, key string, val []byte, ttl time.Duration) error
	Del(ctx context.Context, keys ...string) error
	IncrWithWindow(ctx context.Context, key string, window time.Duration) (int64, error)
	IsRedis() bool
	Close() error
}

// New returns a Redis-backed Store when redisURL is non-empty, or an in-memory
// Store otherwise.
func New(redisURL string) (Store, error) {
	u := strings.TrimSpace(redisURL)
	if u == "" {
		return NewMemoryStore(), nil
	}
	return NewRedisStore(u)
}

// ---- In-memory fallback ----

type memEntry struct {
	val       []byte
	expiresAt time.Time
}

type memCounter struct {
	count     int64
	expiresAt time.Time
}

// MemoryStore is an in-process Store with TTL expiration.
type MemoryStore struct {
	mu       sync.Mutex
	entries  map[string]memEntry
	counters map[string]memCounter
}

func NewMemoryStore() *MemoryStore {
	return &MemoryStore{
		entries:  make(map[string]memEntry),
		counters: make(map[string]memCounter),
	}
}

func (m *MemoryStore) IsRedis() bool { return false }
func (m *MemoryStore) Close() error  { return nil }

func (m *MemoryStore) Get(_ context.Context, key string) ([]byte, bool, error) {
	k, err := checkKey(key)
	if err != nil {
		return nil, false, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	e, ok := m.entries[k]
	if !ok {
		return nil, false, nil
	}
	if !e.expiresAt.IsZero() && time.Now().After(e.expiresAt) {
		delete(m.entries, k)
		return nil, false, nil
	}
	cp := make([]byte, len(e.val))
	copy(cp, e.val)
	return cp, true, nil
}

func (m *MemoryStore) Set(_ context.Context, key string, val []byte, ttl time.Duration) error {
	if ttl <= 0 {
		return errors.New("cache: Set requires positive TTL")
	}
	k, err := checkKey(key)
	if err != nil {
		return err
	}
	cp := make([]byte, len(val))
	copy(cp, val)
	exp := time.Now().Add(ttl)
	m.mu.Lock()
	m.entries[k] = memEntry{val: cp, expiresAt: exp}
	m.mu.Unlock()
	return nil
}

func (m *MemoryStore) Del(_ context.Context, keys ...string) error {
	prefixed := make([]string, 0, len(keys))
	for _, key := range keys {
		k, err := checkKey(key)
		if err != nil {
			return err
		}
		prefixed = append(prefixed, k)
	}
	m.mu.Lock()
	for _, k := range prefixed {
		delete(m.entries, k)
	}
	m.mu.Unlock()
	return nil
}

func (m *MemoryStore) IncrWithWindow(_ context.Context, key string, window time.Duration) (int64, error) {
	k, err := checkKey(key)
	if err != nil {
		return 0, err
	}
	now := time.Now()
	m.mu.Lock()
	defer m.mu.Unlock()
	c, ok := m.counters[k]
	if !ok || now.After(c.expiresAt) {
		m.counters[k] = memCounter{count: 1, expiresAt: now.Add(window)}
		return 1, nil
	}
	c.count++
	m.counters[k] = c
	return c.count, nil
}

// ---- Lightweight RESP2 Redis client ----

// RedisStore implements Store over RESP2 (redis:// and rediss://) with
// connection pooling and ACL user support, requiring zero external modules.
type RedisStore struct {
	addr     string
	username string
	password string
	db       int
	useTLS   bool

	mu   sync.Mutex
	idle []*redisConn
}

type redisConn struct {
	netConn net.Conn
	r       *bufio.Reader
}

// NewRedisStore parses redisURL, connects, and verifies with PING.
func NewRedisStore(redisURL string) (*RedisStore, error) {
	parsed, err := url.Parse(redisURL)
	if err != nil {
		// url.Parse's error quotes the whole address, password included,
		// so only its reason is kept.
		var ue *url.Error
		if errors.As(err, &ue) {
			return nil, fmt.Errorf("cache: REDIS_URL is not a valid URL (value hidden): %v", ue.Err)
		}
		return nil, errors.New("cache: REDIS_URL is not a valid URL (value hidden)")
	}
	if parsed.Scheme != "redis" && parsed.Scheme != "rediss" {
		return nil, fmt.Errorf("cache: unsupported REDIS_URL scheme %q", parsed.Scheme)
	}
	host := parsed.Host
	if host == "" {
		return nil, errors.New("cache: missing host in REDIS_URL")
	}
	if _, _, err := net.SplitHostPort(host); err != nil {
		host = net.JoinHostPort(host, "6379")
	}
	var user, pass string
	if parsed.User != nil {
		user = parsed.User.Username()
		pass, _ = parsed.User.Password()
	}
	db := 0
	if p := strings.TrimPrefix(parsed.Path, "/"); p != "" {
		n, err := strconv.Atoi(p)
		if err != nil || n < 0 {
			return nil, fmt.Errorf("cache: invalid Redis db %q", p)
		}
		db = n
	}

	rs := &RedisStore{
		addr:     host,
		username: user,
		password: pass,
		db:       db,
		useTLS:   parsed.Scheme == "rediss",
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	c, err := rs.borrow(ctx)
	if err != nil {
		return nil, fmt.Errorf("cache: connect to redis at %s: %w", host, err)
	}
	if _, err := c.do(ctx, "PING"); err != nil {
		c.close()
		return nil, fmt.Errorf("cache: redis PING failed: %w", err)
	}
	rs.release(c)
	return rs, nil
}

func (r *RedisStore) IsRedis() bool { return true }

func (r *RedisStore) Close() error {
	r.mu.Lock()
	conns := r.idle
	r.idle = nil
	r.mu.Unlock()
	for _, c := range conns {
		c.close()
	}
	return nil
}

func (r *RedisStore) dial(ctx context.Context) (*redisConn, error) {
	d := net.Dialer{Timeout: 2 * time.Second}
	var nc net.Conn
	var err error
	if r.useTLS {
		nc, err = (&tls.Dialer{NetDialer: &d, Config: &tls.Config{MinVersion: tls.VersionTLS12}}).DialContext(ctx, "tcp", r.addr)
	} else {
		nc, err = d.DialContext(ctx, "tcp", r.addr)
	}
	if err != nil {
		return nil, fmt.Errorf("cache: dial redis %s (tls=%t): %w", r.addr, r.useTLS, err)
	}
	c := &redisConn{netConn: nc, r: bufio.NewReader(nc)}
	if r.password != "" {
		var args []string
		if r.username != "" {
			args = []string{"AUTH", r.username, r.password}
		} else {
			args = []string{"AUTH", r.password}
		}
		if _, err := c.do(ctx, args...); err != nil {
			c.close()
			return nil, fmt.Errorf("cache: redis AUTH failed: %w", err)
		}
	}
	if r.db != 0 {
		if _, err := c.do(ctx, "SELECT", strconv.Itoa(r.db)); err != nil {
			c.close()
			return nil, fmt.Errorf("cache: redis SELECT %d failed: %w", r.db, err)
		}
	}
	return c, nil
}

func (r *RedisStore) borrow(ctx context.Context) (*redisConn, error) {
	r.mu.Lock()
	if n := len(r.idle); n > 0 {
		c := r.idle[n-1]
		r.idle = r.idle[:n-1]
		r.mu.Unlock()
		return c, nil
	}
	r.mu.Unlock()
	return r.dial(ctx)
}

func (r *RedisStore) release(c *redisConn) {
	if c == nil {
		return
	}
	r.mu.Lock()
	if len(r.idle) < 8 {
		r.idle = append(r.idle, c)
		r.mu.Unlock()
		return
	}
	r.mu.Unlock()
	c.close()
}

// exec runs one command. Errors name the command only, never its
// arguments: keys can hold phone or email keys and values cached data.
func (r *RedisStore) exec(ctx context.Context, args ...string) (respVal, error) {
	c, err := r.borrow(ctx)
	if err != nil {
		return respVal{}, fmt.Errorf("cache: redis %s: %w", args[0], err)
	}
	v, err := c.do(ctx, args...)
	if err != nil {
		c.close()
		// Retry once on a fresh connection in case an idle socket was closed by Redis.
		c2, err2 := r.dial(ctx)
		if err2 != nil {
			return respVal{}, fmt.Errorf("cache: redis %s: %w (reconnect also failed: %v)", args[0], err, err2)
		}
		v, err = c2.do(ctx, args...)
		if err != nil {
			c2.close()
			return respVal{}, fmt.Errorf("cache: redis %s (after reconnect): %w", args[0], err)
		}
		r.release(c2)
		return v, nil
	}
	r.release(c)
	return v, nil
}

func (r *RedisStore) Get(ctx context.Context, key string) ([]byte, bool, error) {
	k, err := checkKey(key)
	if err != nil {
		return nil, false, err
	}
	v, err := r.exec(ctx, "GET", k)
	if err != nil {
		return nil, false, err
	}
	if v.isNull {
		return nil, false, nil
	}
	return v.bulk, true, nil
}

func (r *RedisStore) Set(ctx context.Context, key string, val []byte, ttl time.Duration) error {
	if ttl <= 0 {
		return errors.New("cache: Set requires positive TTL")
	}
	k, err := checkKey(key)
	if err != nil {
		return err
	}
	secs := int64(math.Ceil(ttl.Seconds()))
	if secs < 1 {
		secs = 1
	}
	_, err = r.exec(ctx, "SET", k, string(val), "EX", strconv.FormatInt(secs, 10))
	return err
}

func (r *RedisStore) Del(ctx context.Context, keys ...string) error {
	if len(keys) == 0 {
		return nil
	}
	args := make([]string, 0, len(keys)+1)
	args = append(args, "DEL")
	for _, k := range keys {
		args = append(args, PrefixKey(k))
	}
	_, err := r.exec(ctx, args...)
	return err
}

func (r *RedisStore) IncrWithWindow(ctx context.Context, key string, window time.Duration) (int64, error) {
	pk := PrefixKey(key)
	v, err := r.exec(ctx, "INCR", pk)
	if err != nil {
		return 0, err
	}
	if window <= 0 {
		return v.num, nil
	}
	secs := int64(math.Ceil(window.Seconds()))
	if secs < 1 {
		secs = 1
	}
	ttl := strconv.FormatInt(secs, 10)
	if v.num == 1 {
		// INCR and EXPIRE are two calls, so a dropped connection between
		// them would leave a counter that never expires, and a rate limit
		// on it would lock that user or IP out for good. Drop the counter
		// instead, so the next call starts a fresh window, and report the
		// error so the caller uses its in-memory fallback this once.
		if _, err := r.exec(ctx, "EXPIRE", pk, ttl); err != nil {
			log.Printf("cache: set %ds expiry on a new counter failed, dropping it (rate limit uses in-memory fallback once): %v", secs, err)
			_, _ = r.exec(ctx, "DEL", pk)
			return 0, err
		}
		return 1, nil
	}
	if v.num%counterTTLCheckEvery == 0 {
		// Repair a counter that still lost its expiry (the DEL above
		// failed too, or an older build wrote it): TTL -1 means none.
		if t, err := r.exec(ctx, "TTL", pk); err == nil && t.num == -1 {
			_, _ = r.exec(ctx, "EXPIRE", pk, ttl)
		}
	}
	return v.num, nil
}

// counterTTLCheckEvery is how often (every Nth count) IncrWithWindow checks
// that a counter still has an expiry. A locked-out caller keeps counting,
// so a counter without one is repaired within this many calls.
const counterTTLCheckEvery = 16

func (c *redisConn) close() { _ = c.netConn.Close() }

type respVal struct {
	str    string
	bulk   []byte
	num    int64
	isNull bool
}

func (c *redisConn) do(ctx context.Context, args ...string) (respVal, error) {
	deadline := time.Now().Add(2 * time.Second)
	if d, ok := ctx.Deadline(); ok && d.Before(deadline) {
		deadline = d
	}
	_ = c.netConn.SetDeadline(deadline)

	var sb strings.Builder
	sb.WriteByte('*')
	sb.WriteString(strconv.Itoa(len(args)))
	sb.WriteString("\r\n")
	for _, a := range args {
		sb.WriteByte('$')
		sb.WriteString(strconv.Itoa(len(a)))
		sb.WriteString("\r\n")
		sb.WriteString(a)
		sb.WriteString("\r\n")
	}
	if _, err := io.WriteString(c.netConn, sb.String()); err != nil {
		return respVal{}, err
	}
	return c.readResp()
}

func (c *redisConn) readResp() (respVal, error) {
	line, err := c.r.ReadString('\n')
	if err != nil {
		return respVal{}, err
	}
	if len(line) < 3 {
		return respVal{}, errors.New("cache: malformed RESP line")
	}
	body := strings.TrimSuffix(line, "\r\n")
	switch body[0] {
	case '+':
		return respVal{str: body[1:]}, nil
	case '-':
		return respVal{}, errors.New("cache: redis error: " + body[1:])
	case ':':
		n, err := strconv.ParseInt(body[1:], 10, 64)
		return respVal{num: n}, err
	case '$':
		n, err := strconv.Atoi(body[1:])
		if err != nil {
			return respVal{}, err
		}
		if n < 0 {
			return respVal{isNull: true}, nil
		}
		buf := make([]byte, n+2)
		if _, err := io.ReadFull(c.r, buf); err != nil {
			return respVal{}, err
		}
		return respVal{bulk: buf[:n]}, nil
	default:
		return respVal{}, fmt.Errorf("cache: unexpected RESP prefix %q", body[0])
	}
}
