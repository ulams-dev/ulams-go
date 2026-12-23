package settings

import (
	"time"

	"go.laravel.com/config"
)

// The administrable-config constants: the cache key the service stores the
// writable config under, and the environment variable the
// ulams_settings.use_database config key reads.
//
// The PHP package publishes its config as config/ulams_settings.php with a
// single key, use_database (api/packages/settings/src/config.php), read
// through Config::get('ulams_settings.use_database'). The Go port has no
// config files, so the value is read from the CONFIG_USE_DATABASE environment
// variable instead; see port/packages/settings/deviations.md.
const (
	// CacheKey is the cache key AdministrableConfigService stores the
	// writable (non-readonly) config under, the PHP
	// AdministrableConfigService::CACHE_KEY. The tenancy cache prefixes it
	// with the tenant id, so every tenant holds its own copy.
	CacheKey = "ulams_config_cache"

	// UseDatabaseEnv is the environment variable behind the PHP
	// ulams_settings.use_database config key: whether administrable config
	// persists to the config table (true) or to config files (false). It
	// defaults to false.
	UseDatabaseEnv = "CONFIG_USE_DATABASE"

	// ConfigPathEnv overrides the directory the published PHP config files
	// live in, the PHP App::configPath. It defaults to the config directory
	// beneath the application's base path.
	ConfigPathEnv = "ULAMS_CONFIG_PATH"
)

// cacheForever is the time-to-live the Go port gives the cache entry that
// stands in for PHP's Cache::forever. The framework's cache.Put removes the
// key when the ttl is zero or negative and has no "forever" ttl, so the port
// stores the entry for a century, which outlives any process. See
// port/packages/settings/deviations.md.
const cacheForever = 100 * 365 * 24 * time.Hour

// useDatabase reports whether administrable config persists to the config
// table, the PHP Config::get('ulams_settings.use_database') check. The Go
// port reads the CONFIG_USE_DATABASE environment variable, defaulting to
// false the way the PHP config file does.
func useDatabase(env *config.Env) bool {
	return env.Bool(UseDatabaseEnv, false)
}