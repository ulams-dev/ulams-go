package tenancy_test

import (
	"context"
	"testing"
	"time"

	"go.laravel.com/redis"

	"app/tenancy"
	"app/tests"
)

// This file ports api/packages/tenancy/tests/Integration/RedisKeyPurgerTest.php:
// against the Redis of the test environment, only the keys with the tenant
// prefix go, and the others stay. The PHP test loops over the phpredis and
// predis clients; the Go port has a single Redis client implementation, so the
// "with either client" half of the PHP test has no counterpart (recorded in
// port/packages/tenancy/deviations.md).
//
// The test environment has no Redis server: port/compose.yml provides
// PostgreSQL only and the committed test environment (app/tests) sets no
// REDIS_URL, so the framework default redis://127.0.0.1:6379 has nothing
// listening. The test skips with that reason when the ping fails, the way the
// PHP test marks itself skipped when no Redis is reachable.

// TestPurgesOnlyTheTenantPrefix ports the PHP
// testPurgesOnlyThePrefixWithBothClients: seed two keys with the tenant prefix
// and one without, purge the prefix, and assert only the prefixed keys go.
func TestPurgesOnlyTheTenantPrefix(t *testing.T) {
	client := tests.New(t)
	ctx, cancel := context.WithTimeout(client.Context(), 30*time.Second)
	defer cancel()

	defaults := redis.From(ctx)
	if _, err := defaults.Ping(ctx).Result(); err != nil {
		t.Skipf("no Redis server in the test environment (port/compose.yml provides PostgreSQL only and the test environment sets no REDIS_URL): %v", err)
	}

	// A unique prefix so two runs never share keys.
	prefix := "ulams_purgetest_" + uniqueSuffix(t)

	// Seed the two tenant-prefixed keys and the key that must survive, on the
	// default connection, the way the PHP test seeds the default connection.
	for _, key := range []string{prefix + "a", prefix + "b"} {
		if err := defaults.Set(ctx, key, "1", 0).Err(); err != nil {
			t.Fatalf("seeding the prefixed key %s: %v", key, err)
		}
	}
	keep := "ulams_keepme_purgetest"
	if err := defaults.Set(ctx, keep, "1", 0).Err(); err != nil {
		t.Fatalf("seeding the unprefixed key: %v", err)
	}
	t.Cleanup(func() {
		_, _ = defaults.Del(ctx, keep).Result()
	})

	// The purge deletes only the prefixed keys.
	deleted, err := tenancy.PurgeRedisKeys(ctx, prefix)
	if err != nil {
		t.Fatalf("purging: %v", err)
	}
	if deleted != 2 {
		t.Errorf("the purge deleted %d keys, want the 2 prefixed ones", deleted)
	}

	// The prefixed keys are gone...
	for _, key := range []string{prefix + "a", prefix + "b"} {
		exists, err := defaults.Exists(ctx, key).Result()
		if err != nil {
			t.Fatalf("checking the prefixed key %s: %v", key, err)
		}
		if exists != 0 {
			t.Errorf("the prefixed key %s survived the purge", key)
		}
	}

	// ...and the unprefixed key stays.
	exists, err := defaults.Exists(ctx, keep).Result()
	if err != nil {
		t.Fatalf("checking the unprefixed key: %v", err)
	}
	if exists != 1 {
		t.Error("the purge deleted the unprefixed key")
	}
}