package tenancy_test

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"testing"
	"time"

	"go.laravel.com/laraveltest"
	"go.laravel.com/redis"

	"app/tenancy"
	"app/tests"
)

// TestPurgeRedisKeysDeletesTheTenantKeys runs the purger against the test
// Redis when one is configured: the keys with the tenant prefix are deleted
// from both the default and the cache connection, the others stay. Without
// a Redis server the test skips, with the reason recorded.
func TestPurgeRedisKeysDeletesTheTenantKeys(t *testing.T) {
	client := tests.New(t)
	ctx, cancel := context.WithTimeout(client.Context(), 15*time.Second)
	defer cancel()

	defaults := redis.From(ctx)
	cache := redis.Connection(ctx, "cache")
	if _, err := defaults.Ping(ctx).Result(); err != nil {
		t.Skipf("no Redis server for the purger test: %v", err)
	}

	prefix := "ulams_purger_" + uniqueSuffix(t)
	for _, target := range []redis.Client{defaults, cache} {
		if err := target.Set(ctx, prefix+"cache:key", "1", 0).Err(); err != nil {
			t.Fatalf("seeding the prefixed key: %v", err)
		}
	}
	if err := defaults.Set(ctx, "other:key", "1", 0).Err(); err != nil {
		t.Fatalf("seeding the unprefixed key: %v", err)
	}
	t.Cleanup(func() {
		_, _ = defaults.Del(ctx, "other:key").Result()
		_, _ = defaults.Del(ctx, prefix+"cache:key").Result()
		_, _ = cache.Del(ctx, prefix+"cache:key").Result()
	})

	deleted, err := tenancy.PurgeRedisKeys(ctx, prefix)
	if err != nil {
		t.Fatalf("purging: %v", err)
	}
	if deleted != 2 {
		t.Errorf("the purge deleted %d keys, want the 2 prefixed ones", deleted)
	}

	for _, target := range []redis.Client{defaults, cache} {
		exists, err := target.Exists(ctx, prefix+"cache:key").Result()
		if err != nil {
			t.Fatalf("checking the prefixed key: %v", err)
		}
		if exists != 0 {
			t.Error("the prefixed key survived the purge")
		}
	}

	exists, err := defaults.Exists(ctx, "other:key").Result()
	if err != nil {
		t.Fatalf("checking the unprefixed key: %v", err)
	}
	if exists != 1 {
		t.Error("the purge deleted the unprefixed key")
	}
}

// TestPurgeRedisKeysWithoutARedisServerAnswersZero covers the deployment
// without Redis: the purger answers zero, not an error, because deleting a
// tenant must not fail over a cache that was never there (the PHP purger
// answers 0 when its client is unknown or the extension is missing). The
// test points both Redis connections at a port nothing listens on.
func TestPurgeRedisKeysWithoutARedisServerAnswersZero(t *testing.T) {
	client := tests.New(t, laraveltest.Env(map[string]string{
		"REDIS_URL": "redis://127.0.0.1:16379",
	}))
	ctx, cancel := context.WithTimeout(client.Context(), 15*time.Second)
	defer cancel()

	deleted, err := tenancy.PurgeRedisKeys(ctx, "ulams_dead_")
	if err != nil {
		t.Fatalf("the purge without a Redis server = %v, want no error", err)
	}
	if deleted != 0 {
		t.Errorf("the purge without a Redis server deleted %d keys, want 0", deleted)
	}
}

// TestPurgeRedisKeysWithAnEmptyPrefixAnswersZero covers the PHP guard: an
// empty prefix purges nothing and answers zero without touching Redis.
func TestPurgeRedisKeysWithAnEmptyPrefixAnswersZero(t *testing.T) {
	client := tests.New(t)
	ctx, cancel := context.WithTimeout(client.Context(), 15*time.Second)
	defer cancel()

	deleted, err := tenancy.PurgeRedisKeys(ctx, "")
	if err != nil {
		t.Fatalf("purging with the empty prefix = %v, want no error", err)
	}
	if deleted != 0 {
		t.Errorf("the purge with the empty prefix deleted %d keys, want 0", deleted)
	}
}

// uniqueSuffix returns a short random suffix so two runs never share a key
// prefix.
func uniqueSuffix(t *testing.T) string {
	t.Helper()

	buf := make([]byte, 4)
	if _, err := rand.Read(buf); err != nil {
		t.Fatalf("generating a unique suffix: %v", err)
	}

	return hex.EncodeToString(buf)
}