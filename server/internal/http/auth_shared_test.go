package httpapi

import (
	"bytes"
	"context"
	"errors"
	"strconv"
	"strings"
	"testing"
	"time"
)

// Two API instances share one database: failures recorded on one must
// lock the key on the other, and a success on either clears it.
func TestLoginLimiterSharedAcrossInstances(t *testing.T) {
	store := connectTestStore(t)
	a := newLoginLimiter(3, time.Minute).shared("test-login", nil, limiterDB(store))
	b := newLoginLimiter(3, time.Minute).shared("test-login", nil, limiterDB(store))
	key := "203.0.113.9:" + newID("u") + "@example.com"
	t.Cleanup(func() { a.reset(key) })

	for i := 0; i < 3; i++ {
		if !b.allow(key) {
			t.Fatalf("attempt %d: blocked too early", i+1)
		}
		a.recordFailure(key)
	}
	if b.allow(key) {
		t.Fatal("instance b still allows the key after 3 failures on instance a")
	}
	b.reset(key)
	if !a.allow(key) {
		t.Fatal("instance a still blocks the key after a reset on instance b")
	}

	// The same key under another limiter name is a separate counter.
	other := newLoginLimiter(3, time.Minute).shared("test-other", nil, limiterDB(store))
	for i := 0; i < 3; i++ {
		a.recordFailure(key)
	}
	if !other.allow(key) {
		t.Fatal("limiters with different names share a counter")
	}
	if !strings.HasPrefix(key, "203.0.113.9:") || a.hashKey(key) == other.hashKey(key) {
		t.Fatal("hashKey must depend on the limiter name")
	}
}

type failingAttemptDB struct{}

func (failingAttemptDB) AuthAttemptCount(context.Context, string) (int, error) {
	return 0, errors.New("db down")
}
func (failingAttemptDB) AuthAttemptRecord(context.Context, string, time.Duration) (int, error) {
	return 0, errors.New("db down")
}
func (failingAttemptDB) AuthAttemptReset(context.Context, string) error { return errors.New("db down") }

// When the shared backend errors the limiter still limits, per instance.
func TestLoginLimiterFallsBackToMemory(t *testing.T) {
	l := newLoginLimiter(2, time.Minute).shared("test-down", nil, failingAttemptDB{})
	l.recordFailure("k")
	l.recordFailure("k")
	if l.allow("k") {
		t.Fatal("limiter allowed the key past its limit while the database was down")
	}
	l.reset("k")
	if !l.allow("k") {
		t.Fatal("reset didn't clear the in-memory fallback")
	}
}

// A code minted on one instance can be redeemed on another, exactly once,
// and the database row doesn't hold the payload in readable form.
func TestAuthCodeSharedAcrossInstances(t *testing.T) {
	store := connectTestStore(t)
	ctx := context.Background()
	a := newAuthCodeStore(authCodeBackend(store))
	b := newAuthCodeStore(authCodeBackend(store))
	payload := []byte(`{"token":"secret-session-token"}`)
	code := newAuthCode()
	if len(code) < 40 {
		t.Fatalf("exchange code %q is too short", code)
	}
	if err := a.put(ctx, code, payload); err != nil {
		t.Fatalf("put: %v", err)
	}
	var raw []byte
	if err := store.Pool.QueryRow(ctx, `SELECT payload FROM auth_exchange_codes WHERE code_hash = $1`, authCodeHash(code)).Scan(&raw); err != nil {
		t.Fatalf("read row: %v", err)
	}
	if bytes.Contains(raw, []byte("secret-session-token")) {
		t.Fatal("exchange code payload is stored in plain text")
	}
	if got, ok := b.take(ctx, code); !ok || !bytes.Equal(got, payload) {
		t.Fatalf("take on instance b = %q, %v", got, ok)
	}
	if _, ok := a.take(ctx, code); ok {
		t.Fatal("code was redeemed twice")
	}
	if _, ok := b.take(ctx, newAuthCode()); ok {
		t.Fatal("unknown code was accepted")
	}

	// Expired codes are refused.
	old := newAuthCode()
	sealed, err := sealAuthPayload(old, payload)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.PutAuthExchangeCode(ctx, authCodeHash(old), sealed, time.Now().Add(-time.Second)); err != nil {
		t.Fatal(err)
	}
	if _, ok := b.take(ctx, old); ok {
		t.Fatal("expired code was accepted")
	}
}

// fakeRedis behaves like cache.RedisStore for counters: INCR keys read back
// as decimal strings through Get.
type fakeRedis struct {
	n    map[string]int64
	fail bool
}

func (f *fakeRedis) Get(_ context.Context, key string) ([]byte, bool, error) {
	if f.fail {
		return nil, false, errors.New("redis down")
	}
	v, ok := f.n[key]
	if !ok {
		return nil, false, nil
	}
	return []byte(strconv.FormatInt(v, 10)), true, nil
}
func (f *fakeRedis) Set(context.Context, string, []byte, time.Duration) error { return nil }
func (f *fakeRedis) Del(_ context.Context, keys ...string) error {
	for _, k := range keys {
		delete(f.n, k)
	}
	return nil
}
func (f *fakeRedis) IncrWithWindow(_ context.Context, key string, _ time.Duration) (int64, error) {
	if f.fail {
		return 0, errors.New("redis down")
	}
	f.n[key]++
	return f.n[key], nil
}
func (f *fakeRedis) IsRedis() bool { return true }
func (f *fakeRedis) Close() error  { return nil }

// With Redis configured, counters go to Redis under the spotto: prefix and
// Postgres isn't touched.
func TestLoginLimiterPrefersRedis(t *testing.T) {
	r := &fakeRedis{n: map[string]int64{}}
	l := newLoginLimiter(2, time.Minute).shared("test-redis", r, failingAttemptDB{})
	l.recordFailure("k")
	l.recordFailure("k")
	if l.allow("k") {
		t.Fatal("limiter allowed the key past its limit")
	}
	for k := range r.n {
		if !strings.HasPrefix(k, "spotto:la:test-redis:") || strings.Contains(k, ":k") {
			t.Fatalf("unexpected redis key %q", k)
		}
	}
	l.reset("k")
	if !l.allow("k") || len(r.n) != 0 {
		t.Fatal("reset didn't clear the redis counter")
	}

	g := newDynamicRateLimiter(2, time.Minute).shared("test-global", r)
	if !g.allowInc("ip") || !g.allowInc("ip") || g.allowInc("ip") {
		t.Fatal("dynamic limiter didn't apply its limit through redis")
	}
	g.setMax(5)
	if !g.allowInc("ip") {
		t.Fatal("dynamic limiter ignored a raised limit")
	}
	r.fail = true
	if !g.allowInc("other") {
		t.Fatal("dynamic limiter failed closed when redis was down")
	}
}
