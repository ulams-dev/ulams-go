package tenancy_test

import (
	"context"
	"net/url"
	"strings"
	"testing"
	"time"

	laravel "go.laravel.com"
	"go.laravel.com/db"
	"go.laravel.com/db/postgres"
	"go.laravel.com/laraveltest"

	"app/tenancy"
	"app/tests"
)

// These tests port the PHP ManualDatabaseProvisionerTest and
// PostgresDatabaseProvisionerTest. The Postgres ones talk to the test
// PostgreSQL through the pgsql_admin connection the package registers from
// the DB_ADMIN_* environment (the PHP database.php env names); the test user
// is the postgres superuser, which holds CREATEROLE and CREATEDB.

// probeDB is the role and database the Postgres provisioner tests create and
// drop, the PHP test's ulams_tenancy_probe.
const probeDB = "ulams_tenancy_probe"

// adminEnv points the pgsql_admin connection at the test PostgreSQL: the
// compose file maps it to 127.0.0.1:5433 and trusts every user, so the
// superuser postgres needs no password.
func adminEnv() laraveltest.Option {
	return laraveltest.Env(map[string]string{
		"DB_ADMIN_HOST":     "127.0.0.1",
		"DB_ADMIN_PORT":     "5433",
		"DB_ADMIN_USERNAME": "postgres",
		"DB_ADMIN_DATABASE": "postgres",
	})
}

// TestSelectDatabaseProvisioner covers the PHP ManualDatabaseProvisionerTest
// testTheDefaultProvisionerCreatesDatabases and
// testManualModeIsSelectedByConfig: the deployment config
// (ulams_tenancy.database_provisioner) selects the implementation, the
// default "admin" the Postgres one, "manual" the manual one.
func TestSelectDatabaseProvisioner(t *testing.T) {
	if got := tenancy.SelectDatabaseProvisioner("admin", "pgsql_admin", "", nil); got == nil {
		t.Fatal("the admin selection answered nil")
	} else if _, ok := got.(*tenancy.PostgresDatabaseProvisioner); !ok {
		t.Errorf("the admin selection is a %T, want *tenancy.PostgresDatabaseProvisioner", got)
	}

	if got := tenancy.SelectDatabaseProvisioner("manual", "pgsql_admin", "postgres://x@127.0.0.1:5433/x", nil); got == nil {
		t.Fatal("the manual selection answered nil")
	} else if _, ok := got.(*tenancy.ManualDatabaseProvisioner); !ok {
		t.Errorf("the manual selection is a %T, want *tenancy.ManualDatabaseProvisioner", got)
	}

	// The package registers the selected provisioner as a service; the
	// default deployment gets the Postgres one.
	client := tests.New(t, adminEnv())
	provisioner := laravel.ServicesOf[tenancy.DatabaseProvisioner](client.Context())
	if _, ok := provisioner.(*tenancy.PostgresDatabaseProvisioner); !ok {
		t.Errorf("the registered provisioner is a %T, want *tenancy.PostgresDatabaseProvisioner", provisioner)
	}
}

// TestManualProvisionerUnreachableFailsWithoutLeakingThePassword ports the
// PHP testUnreachableDatabaseFailsWithoutLeakingThePassword: the error names
// the database and points at the operator's command, but never carries the
// password, because it is stored in tenants.last_error.
func TestManualProvisionerUnreachableFailsWithoutLeakingThePassword(t *testing.T) {
	// Port 1 refuses connections, the PHP test's port 1.
	provisioner := tenancy.SelectDatabaseProvisioner("manual", "pgsql_admin", "postgres://operator@127.0.0.1:1/none", []db.Driver{postgres.Driver})

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	err := provisioner.Ensure(ctx, "m1_acme", "m1_acme", "very-secret-password-123")
	if err == nil {
		t.Fatal("Ensure answered nil for an unreachable database, want an error")
	}
	if !strings.Contains(err.Error(), "'m1_acme'") {
		t.Errorf("the error does not name the database: %v", err)
	}
	if !strings.Contains(err.Error(), "devil pgsql db add") {
		t.Errorf("the error does not point at the operator's command: %v", err)
	}
	if strings.Contains(err.Error(), "very-secret-password-123") {
		t.Errorf("the error leaks the password: %v", err)
	}
}

// TestManualProvisionerDropLeavesTheDatabaseAlone ports the PHP
// testDropLeavesTheDatabaseAlone: the operator owns the database, so Drop is
// a no-op.
func TestManualProvisionerDropLeavesTheDatabaseAlone(t *testing.T) {
	provisioner := tenancy.SelectDatabaseProvisioner("manual", "pgsql_admin", "postgres://operator@127.0.0.1:1/none", []db.Driver{postgres.Driver})

	if err := provisioner.Drop(context.Background(), "m1_acme", "m1_acme"); err != nil {
		t.Errorf("Drop answered %v, want nil", err)
	}
}

// TestPostgresProvisionerCreatesRoleAndDatabaseIdempotentlyAndDropsThem ports
// the PHP testCreatesRoleAndDatabaseIdempotentlyAndDropsThem: Ensure creates
// the login role and the database it owns, a second Ensure resets the role's
// password and keeps the database, the role logs in with the latest password,
// and Drop removes both.
func TestPostgresProvisionerCreatesRoleAndDatabaseIdempotentlyAndDropsThem(t *testing.T) {
	client := tests.New(t, adminEnv())
	ctx := client.Context()

	// opCtx bounds the operations: the provisioner talks to PostgreSQL, so
	// a hung connection must not wedge the test.
	opCtx, cancelOps := context.WithTimeout(ctx, 60*time.Second)
	defer cancelOps()

	provisioner := laravel.ServicesOf[tenancy.DatabaseProvisioner](ctx)
	admin := db.Connection(opCtx, "pgsql_admin")

	// Drop whatever a previous failed run left behind, then clean up.
	if err := provisioner.Drop(opCtx, probeDB, probeDB); err != nil {
		t.Fatalf("dropping the leftover probe database: %v", err)
	}
	t.Cleanup(func() {
		// WithoutCancel keeps the application scope the context carries —
		// db.Connection reads the named connection from it — while the
		// test's own context is already cancelled by the time cleanups
		// run. The application is still open: its cleanup runs after this
		// one.
		cleanupCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
		defer cancel()
		if err := provisioner.Drop(cleanupCtx, probeDB, probeDB); err != nil {
			t.Errorf("dropping the probe database: %v", err)
		}
	})

	if err := provisioner.Ensure(opCtx, probeDB, probeDB, "first-password"); err != nil {
		t.Fatalf("the first Ensure failed: %v", err)
	}
	if err := provisioner.Ensure(opCtx, probeDB, probeDB, "second-'password"); err != nil {
		t.Fatalf("the second Ensure failed: %v", err)
	}

	// The role exists and owns the database.
	roles, err := db.From(admin).SelectOne[int64](admin, "SELECT count(*) FROM pg_roles WHERE rolname = ?", probeDB)
	if err != nil {
		t.Fatalf("counting the probe role: %v", err)
	}
	if roles != 1 {
		t.Errorf("the probe role count is %d, want 1", roles)
	}
	owner, err := db.From(admin).SelectOne[string](admin, "SELECT pg_get_userbyid(datdba) FROM pg_database WHERE datname = ?", probeDB)
	if err != nil {
		t.Fatalf("reading the probe database owner: %v", err)
	}
	if owner != probeDB {
		t.Errorf("the probe database owner is %q, want %q", owner, probeDB)
	}

	// The role logs in with the latest password and reaches its database.
	roleURL := (&url.URL{
		Scheme: "postgres",
		User:   url.UserPassword(probeDB, "second-'password"),
		Host:   "127.0.0.1:5433",
		Path:   "/" + probeDB,
	}).String()
	conn, err := db.Open(db.Config{URL: roleURL, MaxConnections: 1}, postgres.Driver)
	if err != nil {
		t.Fatalf("opening the probe database as the probe role: %v", err)
	}
	defer conn.Close()
	roleCtx := conn.Context(opCtx)
	name, err := db.From(roleCtx).SelectOne[string](roleCtx, "SELECT current_database()")
	if err != nil {
		t.Fatalf("the probe role cannot log in: %v", err)
	}
	if name != probeDB {
		t.Errorf("current_database() is %q, want %q", name, probeDB)
	}

	// Drop removes the database and the role.
	if err := provisioner.Drop(opCtx, probeDB, probeDB); err != nil {
		t.Fatalf("Drop failed: %v", err)
	}
	databases, err := db.From(admin).SelectOne[int64](admin, "SELECT count(*) FROM pg_database WHERE datname = ?", probeDB)
	if err != nil {
		t.Fatalf("counting the probe database: %v", err)
	}
	if databases != 0 {
		t.Errorf("the probe database count is %d after Drop, want 0", databases)
	}
	remaining, err := db.From(admin).SelectOne[int64](admin, "SELECT count(*) FROM pg_roles WHERE rolname = ?", probeDB)
	if err != nil {
		t.Fatalf("counting the probe role after Drop: %v", err)
	}
	if remaining != 0 {
		t.Errorf("the probe role count is %d after Drop, want 0", remaining)
	}
}

// TestPostgresProvisionerRejectsUnsafeIdentifiers ports the PHP
// testRejectsUnsafeIdentifiers: an identifier the PostgreSQL pattern does not
// allow is rejected before any statement runs.
func TestPostgresProvisionerRejectsUnsafeIdentifiers(t *testing.T) {
	client := tests.New(t, adminEnv())
	ctx := client.Context()
	provisioner := laravel.ServicesOf[tenancy.DatabaseProvisioner](ctx)

	err := provisioner.Ensure(ctx, `x"; DROP DATABASE default; --`, "x", "p")
	if err == nil {
		t.Fatal("Ensure accepted an unsafe database identifier, want an error")
	}
	if err := provisioner.Ensure(ctx, "safe", `x"; DROP; --`, "p"); err == nil {
		t.Fatal("Ensure accepted an unsafe user identifier, want an error")
	}
}