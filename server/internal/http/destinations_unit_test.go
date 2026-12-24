package httpapi

// Unit tests for destinations.go that need no database: the Redis cache
// with its Postgres fallback, and trip-ideas request checks.

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/spotto/server/internal/cache"
	"github.com/spotto/server/internal/domain"
	"github.com/spotto/server/internal/rkeys"
	"github.com/spotto/server/internal/tripideas"
)

// destBrokenCache fails every call, like Redis being down.
type destBrokenCache struct{ gets, sets int }

var errDestRedisDown = errors.New("redis down")

func (b *destBrokenCache) Get(context.Context, string) ([]byte, bool, error) {
	b.gets++
	return nil, false, errDestRedisDown
}
func (b *destBrokenCache) Set(context.Context, string, []byte, time.Duration) error {
	b.sets++
	return errDestRedisDown
}
func (b *destBrokenCache) Del(context.Context, ...string) error { return errDestRedisDown }
func (b *destBrokenCache) IncrWithWindow(context.Context, string, time.Duration) (int64, error) {
	return 0, errDestRedisDown
}
func (b *destBrokenCache) IsRedis() bool { return true }
func (b *destBrokenCache) Close() error  { return nil }

// destTTLCache records the TTL of every Set.
type destTTLCache struct {
	*cache.MemoryStore
	ttls []time.Duration
}

func (c *destTTLCache) Set(ctx context.Context, key string, val []byte, ttl time.Duration) error {
	c.ttls = append(c.ttls, ttl)
	return c.MemoryStore.Set(ctx, key, val, ttl)
}

func fakeLoader(calls *int, list []domain.Destination, err error) func(context.Context) ([]domain.Destination, error) {
	return func(context.Context) ([]domain.Destination, error) {
		*calls++
		return list, err
	}
}

var testDestinations = []domain.Destination{
	{ID: "kandy", Name: "Kandy", Region: "hill_country", Lat: 7.29, Lng: 80.63, RadiusKm: 15, BestMonths: []int{1, 2}, Tags: []string{"heritage"}, AreaIDs: []string{"area_kandy"}, Sort: 10, Active: true},
	{ID: "ella", Name: "Ella", Region: "hill_country", Lat: 6.87, Lng: 81.05, RadiusKm: 12, BestMonths: []int{1, 2}, Tags: []string{"hiking"}, AreaIDs: []string{}, Sort: 20, Active: true},
}

func TestCachedDestinationsFallsBackToPostgresWhenRedisFails(t *testing.T) {
	ctx := context.Background()
	c := &destBrokenCache{}
	calls := 0
	got, err := cachedDestinations(ctx, c, fakeLoader(&calls, testDestinations, nil))
	if err != nil {
		t.Fatalf("Redis errors must not fail the request: %v", err)
	}
	if len(got) != 2 || got[0].ID != "kandy" || calls != 1 {
		t.Fatalf("got %d destinations after %d loads", len(got), calls)
	}
	if c.gets != 1 || c.sets != 1 {
		t.Errorf("cache gets=%d sets=%d, want one of each attempted", c.gets, c.sets)
	}
	// Nil cache (no Redis configured, unit tests) works too.
	if got, err := cachedDestinations(ctx, nil, fakeLoader(&calls, testDestinations, nil)); err != nil || len(got) != 2 {
		t.Fatalf("nil cache: %v %d", err, len(got))
	}
}

func TestCachedDestinationsServesFromCacheUntilBusted(t *testing.T) {
	cache.EnforceKeyPrefix = true
	t.Cleanup(func() { cache.EnforceKeyPrefix = false })
	ctx := context.Background()
	c := &destTTLCache{MemoryStore: cache.NewMemoryStore()}
	calls := 0
	load := fakeLoader(&calls, testDestinations, nil)

	for i := 0; i < 3; i++ {
		got, err := cachedDestinations(ctx, c, load)
		if err != nil || len(got) != 2 || got[1].ID != "ella" || got[0].AreaIDs[0] != "area_kandy" {
			t.Fatalf("read %d: %v %+v", i, err, got)
		}
	}
	if calls != 1 {
		t.Errorf("Postgres read %d times for 3 requests, want 1", calls)
	}
	if len(c.ttls) != 1 || c.ttls[0] <= 0 || c.ttls[0] < destinationsCacheTTL*80/100 || c.ttls[0] > destinationsCacheTTL*120/100 {
		t.Errorf("TTLs %v: want one positive TTL near %v (with jitter)", c.ttls, destinationsCacheTTL)
	}
	if k := destinationsCacheKey(); !rkeys.HasPrefix(k) {
		t.Errorf("key %q not built with rkeys.K", k)
	}

	// An admin write busts the key; the next read goes to Postgres.
	s := &Server{Cache: c}
	s.invalidateDestinationsCache(ctx)
	if _, err := cachedDestinations(ctx, c, load); err != nil || calls != 2 {
		t.Errorf("after bust: err=%v loads=%d, want 2", err, calls)
	}

	// A corrupt entry is ignored rather than served.
	_ = c.MemoryStore.Set(ctx, destinationsCacheKey(), []byte("not json"), time.Minute)
	if got, err := cachedDestinations(ctx, c, load); err != nil || len(got) != 2 || calls != 3 {
		t.Errorf("corrupt entry: err=%v n=%d loads=%d", err, len(got), calls)
	}
}

func TestCachedDestinationsReportsPostgresErrors(t *testing.T) {
	calls := 0
	boom := errors.New("db down")
	if _, err := cachedDestinations(context.Background(), &destBrokenCache{}, fakeLoader(&calls, nil, boom)); !errors.Is(err, boom) {
		t.Fatalf("err = %v, want the store error", err)
	}
}

func TestValidateTripIdeasRequest(t *testing.T) {
	known := func(id string) bool { return id == "kandy" }
	ok := tripideas.Request{Days: 7, Month: 3}
	if msg := validateTripIdeasRequest(ok, known); msg != "" {
		t.Errorf("valid request refused: %s", msg)
	}
	for name, req := range map[string]tripideas.Request{
		"no days":       {Month: 3},
		"too long":      {Days: 91, Month: 3},
		"bad month":     {Days: 7, Month: 13},
		"unknown start": {Days: 7, Month: 3, StartDestinationID: "atlantis"},
	} {
		if validateTripIdeasRequest(req, known) == "" {
			t.Errorf("%s: accepted", name)
		}
	}
	if msg := validateTripIdeasRequest(tripideas.Request{Days: 5, StartDestinationID: "Kandy"}, known); msg != "" {
		t.Errorf("start id should be case-insensitive and month optional: %s", msg)
	}
}

func TestToPublicDestinationsDropsAdminFields(t *testing.T) {
	out := toPublicDestinations(testDestinations)
	if len(out) != 2 || out[0].ID != "kandy" || out[0].RadiusKm != 15 || out[0].Sort != 10 {
		t.Fatalf("%+v", out)
	}
}
