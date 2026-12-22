package tenancy

import (
	"context"

	"go.laravel.com/redis"
)

// This file holds the Go counterpart of the PHP RedisKeyPurger
// (api/packages/tenancy/src/Support/RedisKeyPurger.php): it deletes every
// Redis key of a tenant when the tenant is deprovisioned. The PHP purger
// uses a client without the platform's own key prefix, so the tenant prefix
// is matched as-is; the framework's Redis clients carry no application key
// prefix either, so the prefix matches as-is here too.

// PurgeRedisKeys deletes every Redis key that starts with prefix from the
// application's Redis connections — the default and the cache connection —
// and answers how many keys it deleted, the PHP RedisKeyPurger::purge. The
// PHP purger scans the default and the cache database of the default
// connection; the Go port scans the two connections, each with its own
// configured database.
//
// A deployment without a Redis server answers zero, not an error: the PHP
// purger answers 0 when the configured client is unknown or the phpredis
// extension is missing, and the Go port extends that to an unreachable
// server, because deleting a tenant must not fail over a cache that was
// never there (port/packages/tenancy/deviations.md).
func PurgeRedisKeys(ctx context.Context, prefix string) (int, error) {
	if prefix == "" {
		return 0, nil
	}

	deleted := 0
	for _, client := range []redis.Client{redis.From(ctx), redis.Connection(ctx, "cache")} {
		// A deployment without Redis: the ping fails, the connection is
		// skipped, and the purge answers what the other connections gave.
		if _, err := client.Ping(ctx).Result(); err != nil {
			continue
		}

		n, err := purgePrefix(ctx, client, prefix)
		if err != nil {
			return deleted, err
		}
		deleted += n
	}

	return deleted, nil
}

// purgePrefix SCANs the keys with the prefix and DELs them in batches of
// 500 until the cursor returns to zero, the PHP purgeWithPhpRedis and
// purgeWithPredis scan loops.
func purgePrefix(ctx context.Context, client redis.Client, prefix string) (int, error) {
	deleted := 0

	var cursor uint64
	for {
		keys, next, err := client.Scan(ctx, cursor, prefix+"*", 500).Result()
		if err != nil {
			return deleted, err
		}

		if len(keys) > 0 {
			n, err := client.Del(ctx, keys...).Result()
			if err != nil {
				return deleted, err
			}
			deleted += int(n)
		}

		cursor = next
		if cursor == 0 {
			break
		}
	}

	return deleted, nil
}