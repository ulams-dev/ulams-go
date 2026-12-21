package migrations_test

import (
	"context"
	"testing"

	"go.laravel.com/db"
	"go.laravel.com/schema"

	"app/core/migrations"
	"app/tests"
)

// These tests port api/packages/core/tests/Features/UlamsMigrationTest.php.
// The PHP UlamsMigration::create drops a pre-existing empty table, throws a
// RuntimeException when a table with data exists, and skips entirely when the
// ignore-migrations key is set. The Go port (migrations.Create) does the same.
//
// The test is an external test package (migrations_test) so it can import
// app/tests: app/core/migrations is imported by app/core, which app/tests
// imports through the application, and an internal test package would close
// that cycle.

// buildAbcTest is the blueprint the PHP test's create calls use: an id, a
// title and timestamps.
func buildAbcTest(table *schema.Blueprint) {
	table.ID()
	table.String("title")
	table.Timestamps()
}

// dropAbcTest drops the abc_test table when the test ends, on an
// uncancelled copy of the context: the test context is cancelled before the
// cleanups run.
func dropAbcTest(t *testing.T, ctx context.Context) {
	t.Helper()

	cleanupCtx := context.WithoutCancel(ctx)
	t.Cleanup(func() {
		if err := schema.DropIfExists(cleanupCtx, "abc_test"); err != nil {
			t.Errorf("dropping the abc_test table: %v", err)
		}
	})
}

// TestCreate ports testCreate: creating a table that does not exist answers
// no error and leaves the table in place.
func TestCreate(t *testing.T) {
	client := tests.New(t)
	ctx := client.Context()
	dropAbcTest(t, ctx)

	if err := migrations.Create(ctx, "abc_test", buildAbcTest); err != nil {
		t.Fatalf("Create: %v", err)
	}

	exists, err := schema.HasTable(ctx, "abc_test")
	if err != nil {
		t.Fatalf("HasTable: %v", err)
	}
	if !exists {
		t.Error("the abc_test table does not exist after Create")
	}
}

// TestDuplicateTable ports testDuplicateTable: creating a table that already
// exists with data answers an error, the RuntimeException the PHP version
// throws; creating one that exists but is empty drops it and recreates it.
func TestDuplicateTable(t *testing.T) {
	client := tests.New(t)
	ctx := client.Context()
	dropAbcTest(t, ctx)

	if err := migrations.Create(ctx, "abc_test", buildAbcTest); err != nil {
		t.Fatalf("the first Create: %v", err)
	}

	// A row makes the table carry data.
	if err := db.Table("abc_test").Insert(ctx, db.Values{"title": "test"}); err != nil {
		t.Fatalf("inserting the row: %v", err)
	}

	// Creating again over a table with data answers an error.
	err := migrations.Create(ctx, "abc_test", buildAbcTest)
	if err == nil {
		t.Fatal("Create over a table with data answered no error; want one")
	}

	// An empty table is dropped and recreated, the avoidDuplicateTable path.
	if _, err := db.Table("abc_test").Delete(ctx); err != nil {
		t.Fatalf("emptying the table: %v", err)
	}
	if err := migrations.Create(ctx, "abc_test", buildAbcTest); err != nil {
		t.Fatalf("Create over an empty table: %v", err)
	}

	exists, err := schema.HasTable(ctx, "abc_test")
	if err != nil {
		t.Fatalf("HasTable: %v", err)
	}
	if !exists {
		t.Error("the abc_test table does not exist after recreating it")
	}
}

// TestIgnoreMigrations proves the ignore-migrations key: when
// ULAMS_CORE_IGNORE_MIGRATIONS is set, Create skips entirely and leaves the
// table alone, the way the PHP core provider skips loading the package
// migrations.
func TestIgnoreMigrations(t *testing.T) {
	client := tests.New(t)
	ctx := client.Context()

	t.Setenv(migrations.IgnoreMigrationsEnv, "true")

	if !migrations.IgnoreMigrations() {
		t.Fatal("IgnoreMigrations is false with the key set")
	}

	// Create skips: no error, and the table is not created.
	if err := migrations.Create(ctx, "abc_test", buildAbcTest); err != nil {
		t.Fatalf("Create with the key set: %v", err)
	}

	exists, err := schema.HasTable(ctx, "abc_test")
	if err != nil {
		t.Fatalf("HasTable: %v", err)
	}
	if exists {
		t.Error("the abc_test table exists with the key set; Create should skip")
	}
}