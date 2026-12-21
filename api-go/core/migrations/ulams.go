package migrations

import (
	"context"
	"fmt"
	"os"
	"strings"

	"go.laravel.com/db"
	"go.laravel.com/schema"
)

// IgnoreMigrationsEnv is the environment variable the Go port reads the
// ulams.core.ignore_migrations configuration from: the PHP core provider
// skips loading the package migrations when the key is true
// (api/packages/core/src/UlamsServiceProvider.php). The framework has no
// config files, so the key is an environment variable, the way the tags
// package reads ULAMS_TAGS_TAG_MODEL_MAP.
const IgnoreMigrationsEnv = "ULAMS_CORE_IGNORE_MIGRATIONS"

// Create is the Go port of UlamsMigration::create
// (api/packages/core/src/Migrations/UlamsMigration.php): it drops a
// pre-existing empty table, answers an error when a table with data exists,
// and skips entirely when the ignore-migrations key is set. The core
// package's own migrations use the house HasTable guards instead; the helper
// exists for parity and for future package migrations that want the PHP
// behaviour.
func Create(ctx context.Context, table string, build func(*schema.Blueprint)) error {
	if IgnoreMigrations() {
		return nil
	}

	exists, err := schema.HasTable(ctx, table)
	if err != nil {
		return err
	}

	if exists {
		count, err := db.Table(table).Count(ctx)
		if err != nil {
			return err
		}
		if count > 0 {
			return fmt.Errorf("your database already has %s table with data. Disable LMS migrations by setting ulams.core.ignore_migrations to true, and publish them.", table)
		}
		// The PHP avoidDuplicateTable drops the empty table through the
		// migration's down(); the Go port drops it here.
		if err := schema.Drop(ctx, table); err != nil {
			return err
		}
	}

	return schema.Create(ctx, table, build)
}

// IgnoreMigrations reports whether the ulams.core.ignore_migrations key is
// set: the environment variable holds a truthy value.
func IgnoreMigrations() bool {
	switch strings.ToLower(strings.TrimSpace(os.Getenv(IgnoreMigrationsEnv))) {
	case "1", "true", "yes", "on":
		return true
	default:
		return false
	}
}