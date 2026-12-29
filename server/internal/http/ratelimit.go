package httpapi

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"log"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/spotto/server/internal/cache"
	"github.com/spotto/server/internal/rkeys"
	"github.com/spotto/server/internal/store/postgres"
)

// loginLimiter is a per-key fixed-window failure counter that blunts
// brute-force and credential stuffing. Keys are typically "clientIP:identity"
// so one attacker can't lock out unrelated users, but also can't hammer one
// account from a single source indefinitely.
//
// Counters are shared by every API instance: in Redis when it is configured,
// otherwise in Postgres (auth_attempts). Keys are hashed before they leave
// the process. If the shared backend errors, the limiter falls back to this
// instance's memory, so an outage never turns into an open door or a 500.
type loginLimiter struct {
	name   string
	max    int
	window time.Duration
	cache  cache.Store
	db     attemptDB

	mu       sync.Mutex
	attempts map[string]*attemptWindow
}

// attemptDB is the Postgres backend for login limiters (*postgres.Store).
type attemptDB interface {
	AuthAttemptCount(ctx context.Context, keyHash string) (int, error)
	AuthAttemptRecord(ctx context.Context, keyHash string, window time.Duration) (int, error)
	AuthAttemptReset(ctx context.Context, keyHash string) error
}

type attemptWindow struct {
	count   int
	resetAt time.Time
}

// sharedStoreTimeout bounds every limiter call to Redis or Postgres so a
// slow backend can't stall sign-in.
const sharedStoreTimeout = 2 * time.Second

func newLoginLimiter(max int, window time.Duration) *loginLimiter {
	l := &loginLimiter{attempts: make(map[string]*attemptWindow), max: max, window: window}
	go l.cleanupLoop()
	return l
}

// shared makes the limiter count in Redis (when c is Redis) or Postgres
// (when db is set) under name. Each limiter needs its own name.
func (l *loginLimiter) shared(name string, c cache.Store, db attemptDB) *loginLimiter {
	l.name = name
	if c != nil && c.IsRedis() {
		l.cache = c
	}
	l.db = db
	return l
}

func (l *loginLimiter) hashKey(key string) string {
	h := sha256.Sum256([]byte(l.name + "\x00" + key))
	return hex.EncodeToString(h[:16])
}

func (l *loginLimiter) redisKey(key string) string {
	return rkeys.K("la", l.name, l.hashKey(key))
}

// allow reports whether key is still under the attempt limit.
func (l *loginLimiter) allow(key string) bool {
	ctx, cancel := context.WithTimeout(context.Background(), sharedStoreTimeout)
	defer cancel()
	if l.cache != nil {
		b, ok, err := l.cache.Get(ctx, l.redisKey(key))
		if err == nil {
			if !ok {
				return true
			}
			n, perr := strconv.Atoi(strings.TrimSpace(string(b)))
			return perr != nil || n < l.max
		}
		log.Printf("ratelimit %s: redis read failed, using in-memory count: %v", l.name, err)
	} else if l.db != nil {
		n, err := l.db.AuthAttemptCount(ctx, l.hashKey(key))
		if err == nil {
			return n < l.max
		}
		log.Printf("ratelimit %s: postgres read failed, using in-memory count: %v", l.name, err)
	}
	return l.memAllow(key)
}

// recordFailure counts one more failed attempt against key, starting a
// fresh window if the previous one expired.
func (l *loginLimiter) recordFailure(key string) {
	ctx, cancel := context.WithTimeout(context.Background(), sharedStoreTimeout)
	defer cancel()
	if l.cache != nil {
		_, err := l.cache.IncrWithWindow(ctx, l.redisKey(key), l.window)
		if err == nil {
			return
		}
		log.Printf("ratelimit %s: redis increment failed, counting in memory: %v", l.name, err)
	} else if l.db != nil {
		_, err := l.db.AuthAttemptRecord(ctx, l.hashKey(key), l.window)
		if err == nil {
			return
		}
		log.Printf("ratelimit %s: postgres record failed, counting in memory: %v", l.name, err)
	}
	l.memRecord(key)
}

// reset clears key's counter: call on a successful attempt.
func (l *loginLimiter) reset(key string) {
	ctx, cancel := context.WithTimeout(context.Background(), sharedStoreTimeout)
	defer cancel()
	if l.cache != nil {
		if err := l.cache.Del(ctx, l.redisKey(key)); err != nil {
			log.Printf("ratelimit %s: redis reset failed: %v", l.name, err)
		}
	} else if l.db != nil {
		if err := l.db.AuthAttemptReset(ctx, l.hashKey(key)); err != nil {
			log.Printf("ratelimit %s: postgres reset failed: %v", l.name, err)
		}
	}
	l.mu.Lock()
	delete(l.attempts, key)
	l.mu.Unlock()
}

func (l *loginLimiter) memAllow(key string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	w, ok := l.attempts[key]
	if !ok || time.Now().After(w.resetAt) {
		return true
	}
	return w.count < l.max
}

func (l *loginLimiter) memRecord(key string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	w, ok := l.attempts[key]
	if !ok || time.Now().After(w.resetAt) {
		w = &attemptWindow{resetAt: time.Now().Add(l.window)}
		l.attempts[key] = w
	}
	w.count++
}

func (l *loginLimiter) cleanupLoop() {
	ticker := time.NewTicker(10 * time.Minute)
	defer ticker.Stop()
	for range ticker.C {
		l.mu.Lock()
		now := time.Now()
		for k, w := range l.attempts {
			if now.After(w.resetAt) {
				delete(l.attempts, k)
			}
		}
		l.mu.Unlock()
	}
}

// resolveProxyIP extracts the real client IP from reverse-proxy headers (X-Forwarded-For or X-Real-IP).
// If X-Forwarded-For has multiple entries, it inspects from right to left, skipping internal/private
// network hops (e.g. docker bridge, loopback) to find the public IP seen by the outer proxy.
func resolveProxyIP(xff, xri string) string {
	if xff != "" {
		parts := strings.Split(xff, ",")
		var candidate string
		for i := len(parts) - 1; i >= 0; i-- {
			ipStr := strings.TrimSpace(parts[i])
			if ipStr == "" {
				continue
			}
			ip := net.ParseIP(ipStr)
			if ip == nil {
				continue
			}
			if candidate == "" {
				candidate = ipStr
			}
			if !ip.IsLoopback() && !ip.IsPrivate() && !ip.IsUnspecified() {
				return ipStr
			}
		}
		if candidate != "" {
			return candidate
		}
	}
	if xri = strings.TrimSpace(xri); xri != "" {
		if ip := net.ParseIP(xri); ip != nil {
			return xri
		}
	}
	return ""
}

// trustedProxyPeer reports whether the TCP peer may set forwarding headers:
// only a loopback or private-network address, i.e. our own reverse proxy on
// the host or the Docker network. A client reaching the API port directly
// from the internet can't choose its own IP (and so its rate-limit bucket)
// by sending X-Forwarded-For.
func trustedProxyPeer(remoteAddr string) bool {
	host, _, err := net.SplitHostPort(remoteAddr)
	if err != nil {
		host = remoteAddr
	}
	ip := net.ParseIP(host)
	return ip != nil && (ip.IsLoopback() || ip.IsPrivate())
}

// realIP resolves r.RemoteAddr to the actual client IP observed by upstream
// proxies, when the request came through one (see trustedProxyPeer).
func realIP(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if trustedProxyPeer(r.RemoteAddr) {
			if ip := resolveProxyIP(r.Header.Get("X-Forwarded-For"), r.Header.Get("X-Real-IP")); ip != "" {
				r.RemoteAddr = net.JoinHostPort(ip, "0")
			}
		}
		next.ServeHTTP(w, r)
	})
}

// clientIP extracts the request's client IP: from proxy headers only when
// the peer is a trusted proxy, otherwise the peer address itself.
func clientIP(r *http.Request) string {
	if trustedProxyPeer(r.RemoteAddr) {
		if ip := resolveProxyIP(r.Header.Get("X-Forwarded-For"), r.Header.Get("X-Real-IP")); ip != "" {
			return ip
		}
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

func writeTooManyRequests(w http.ResponseWriter) {
	writeErr(w, http.StatusTooManyRequests, "Too many attempts. Please wait a few minutes and try again.")
}

// rateLimitFallbackLogged is when (unix nanos) a shared-store fallback was
// last logged, so a Redis outage logs about once a minute, not once per
// request.
var rateLimitFallbackLogged atomic.Int64

// logRateLimitFallback notes that a limiter fell back to its in-memory
// window because the shared store failed.
func logRateLimitFallback(bucket string, err error) {
	now := time.Now().UnixNano()
	last := rateLimitFallbackLogged.Load()
	if now-last < int64(time.Minute) || !rateLimitFallbackLogged.CompareAndSwap(last, now) {
		return
	}
	log.Printf("ratelimit %s: shared store failed, using this instance's in-memory limit (logged at most once a minute): %v", orDash(bucket), err)
}

type rateLimiter struct {
	mu       sync.Mutex
	requests map[string]*requestWindow
	max      int
	window   time.Duration
	bucket   string
	store    cache.Store
}

type requestWindow struct {
	count   int
	resetAt time.Time
}

func newRateLimiter(max int, window time.Duration) *rateLimiter {
	l := &rateLimiter{requests: make(map[string]*requestWindow), max: max, window: window}
	go l.cleanupLoop()
	return l
}

func newRateLimiterWithCache(max int, window time.Duration, bucket string, store cache.Store) *rateLimiter {
	l := newRateLimiter(max, window)
	l.bucket = bucket
	l.store = store
	return l
}

func (l *rateLimiter) allowInc(key string) bool {
	// Deliberate degradation policy: if Redis is unreachable or returns an
	// error, fall back to the per-instance in-memory window so transient Redis
	// blips never cause API 500s or lock out legitimate users.
	if l.store != nil && l.store.IsRedis() {
		count, err := l.store.IncrWithWindow(context.Background(), rkeys.K("rl", l.bucket, key), l.window)
		if err == nil {
			return count <= int64(l.max)
		}
		logRateLimitFallback(l.bucket, err)
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	now := time.Now()
	w, ok := l.requests[key]
	if !ok || now.After(w.resetAt) {
		l.requests[key] = &requestWindow{
			count:   1,
			resetAt: now.Add(l.window),
		}
		return true
	}
	if w.count >= l.max {
		return false
	}
	w.count++
	return true
}

func (l *rateLimiter) cleanupLoop() {
	ticker := time.NewTicker(5 * time.Minute)
	defer ticker.Stop()
	for range ticker.C {
		l.mu.Lock()
		now := time.Now()
		for k, w := range l.requests {
			if now.After(w.resetAt) {
				delete(l.requests, k)
			}
		}
		l.mu.Unlock()
	}
}

// dynamicRateLimiter is a per-key request limiter whose limit admins can
// change at runtime. With Redis configured the window is shared by every API
// instance; otherwise (or if Redis errors) each instance counts on its own,
// so the effective limit is the setting times the number of instances.
type dynamicRateLimiter struct {
	mu       sync.Mutex
	requests map[string]*requestWindow
	maxLimit int
	window   time.Duration
	bucket   string
	store    cache.Store
}

func newDynamicRateLimiter(initialMax int, window time.Duration) *dynamicRateLimiter {
	l := &dynamicRateLimiter{
		requests: make(map[string]*requestWindow),
		maxLimit: initialMax,
		window:   window,
	}
	go l.cleanupLoop()
	return l
}

// shared makes the limiter count in Redis under bucket when c is Redis.
func (l *dynamicRateLimiter) shared(bucket string, c cache.Store) *dynamicRateLimiter {
	if c != nil && c.IsRedis() {
		l.bucket = bucket
		l.store = c
	}
	return l
}

func (l *dynamicRateLimiter) setMax(max int) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.maxLimit = max
}

func (l *dynamicRateLimiter) allowInc(key string) bool {
	l.mu.Lock()
	max := l.maxLimit
	l.mu.Unlock()
	if l.store != nil {
		ctx, cancel := context.WithTimeout(context.Background(), sharedStoreTimeout)
		count, err := l.store.IncrWithWindow(ctx, rkeys.K("rl", l.bucket, key), l.window)
		cancel()
		if err == nil {
			return count <= int64(max)
		}
		logRateLimitFallback(l.bucket, err)
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	now := time.Now()
	w, ok := l.requests[key]
	if !ok || now.After(w.resetAt) {
		l.requests[key] = &requestWindow{
			count:   1,
			resetAt: now.Add(l.window),
		}
		return true
	}
	if w.count >= l.maxLimit {
		return false
	}
	w.count++
	return true
}

func (l *dynamicRateLimiter) cleanupLoop() {
	ticker := time.NewTicker(5 * time.Minute)
	defer ticker.Stop()
	for range ticker.C {
		l.mu.Lock()
		now := time.Now()
		for k, w := range l.requests {
			if now.After(w.resetAt) {
				delete(l.requests, k)
			}
		}
		l.mu.Unlock()
	}
}

func (s *Server) GlobalRateLimitMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if s.globalLimit == nil {
			next.ServeHTTP(w, r)
			return
		}
		ip := clientIP(r)
		// Payment notifications come from a few gateway servers, so they get
		// their own, higher per-address limit: under the app's limit a busy
		// minute would turn PayHere away after a vendor or traveller paid.
		if isProviderNotify(r.URL.Path) {
			if s.webhookLimit != nil && !s.webhookLimit.allowInc(ip) {
				writeTooManyRequests(w)
				return
			}
			next.ServeHTTP(w, r)
			return
		}
		if !s.globalLimit.allowInc(ip) {
			writeTooManyRequests(w)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// isProviderNotify reports whether path is a route that payment gateways or
// message providers call: /billing/payhere/notify, /payments/{gateway}/notify,
// /purchases/{gateway}/notify and /webhooks/...
func isProviderNotify(path string) bool {
	if path == "/billing/payhere/notify" || strings.HasPrefix(path, "/webhooks/") {
		return true
	}
	for _, p := range []string{"/payments/", "/purchases/"} {
		if rest, ok := strings.CutPrefix(path, p); ok && strings.Count(rest, "/") == 1 && strings.HasSuffix(rest, "/notify") {
			return true
		}
	}
	return false
}

// newWebhookLimiter returns the per-address limiter for provider
// notifications, or nil when perMin is 0 (no limit).
func newWebhookLimiter(perMin int, c cache.Store) *rateLimiter {
	if perMin <= 0 {
		return nil
	}
	return newRateLimiterWithCache(perMin, time.Minute, "webhook", c)
}

// limiterDB returns store as the Postgres backend for login limiters, or nil
// (in-memory) when there is no database connection, as in unit tests.
func limiterDB(store *postgres.Store) attemptDB {
	if store == nil || store.Pool == nil {
		return nil
	}
	return store
}
