package httpapi

import (
	"context"
	"testing"
	"time"

	"github.com/spotto/server/internal/cache"
)

type fakeRedisCache struct {
	*cache.MemoryStore
}

func (f *fakeRedisCache) IsRedis() bool { return true }

func TestPhase2DistributedRateLimiterUnit(t *testing.T) {
	store := &fakeRedisCache{MemoryStore: cache.NewMemoryStore()}
	lim := newRateLimiterWithCache(2, time.Minute, "analytics", store)

	if !lim.allowInc("user_1") {
		t.Fatal("1st request should be allowed")
	}
	if !lim.allowInc("user_1") {
		t.Fatal("2nd request should be allowed")
	}
	if lim.allowInc("user_1") {
		t.Fatal("3rd request should be rate limited across shared cache")
	}
	if !lim.allowInc("user_2") {
		t.Fatal("different key user_2 should be allowed")
	}
}

func TestPhase2CategoriesCacheInvalidationUnit(t *testing.T) {
	store := cache.NewMemoryStore()
	ctx := context.Background()
	if err := store.Set(ctx, "categories:all", []byte(`[{"id":"cafe"}]`), time.Minute); err != nil {
		t.Fatal(err)
	}
	s := &Server{Cache: store}
	s.invalidateCategoriesCache(ctx)
	if _, ok, err := store.Get(ctx, "categories:all"); err != nil || ok {
		t.Fatalf("expected categories:all invalidated, got ok=%v err=%v", ok, err)
	}
}
