package tenancy

import (
	"cmp"
	"context"
	"fmt"
	"net"
	"net/url"
	"regexp"
	"strings"

	"go.laravel.com/config"
	"go.laravel.com/db"
)

// This file holds the two DatabaseProvisioner implementations: the Postgres one
// that creates a tenant's login role and database through a privileged admin
// connection, and the manual one for hosts that grant the application no
// CREATEROLE/CREATEDB right and only check that the tenant can log in. The
// deployment config (ulams_tenancy.database_provisioner, 'admin' or 'manual')
// selects between them; SelectDatabaseProvisioner is the selection helper task
// 101119 wires to the config.

// identifierPattern is the safe PostgreSQL identifier the PHP
// PostgresDatabaseProvisioner accepts: a lower-case letter or underscore
// followed by up to 62 lower-case letters, digits or underscores.
var identifierPattern = regexp.MustCompile(`^[a-z_][a-z0-9_]{0,62}$`)

// PostgresDatabaseProvisioner creates a tenant's login role and database
// through the named admin connection, the PHP PostgresDatabaseProvisioner. It
// needs an admin connection whose user holds CREATEROLE and CREATEDB.
type PostgresDatabaseProvisioner struct {
	// adminConnection names the privileged connection in
	// config.Database.Connections the provisioner runs its statements on.
	adminConnection string
}

// Ensure creates the login role and the database it owns. Idempotent: an
// existing role gets its password reset, an existing database is kept.
func (p *PostgresDatabaseProvisioner) Ensure(ctx context.Context, database, user, password string) error {
	if err := assertIdentifier(database); err != nil {
		return err
	}
	if err := assertIdentifier(user); err != nil {
		return err
	}

	ctx = db.Connection(ctx, p.adminConnection)

	roleExists, err := exists(ctx, "SELECT count(*) FROM pg_roles WHERE rolname = ?", user)
	if err != nil {
		return err
	}

	verb := "CREATE"
	if roleExists {
		verb = "ALTER"
	}
	if _, err := db.Exec(ctx, fmt.Sprintf("%s ROLE %q WITH LOGIN PASSWORD %s", verb, user, quoteLiteral(password))); err != nil {
		return err
	}

	databaseExists, err := exists(ctx, "SELECT count(*) FROM pg_database WHERE datname = ?", database)
	if err != nil {
		return err
	}
	if !databaseExists {
		if _, err := db.Exec(ctx, fmt.Sprintf("CREATE DATABASE %q OWNER %q ENCODING 'UTF8'", database, user)); err != nil {
			return err
		}
	}

	_, err = db.Exec(ctx, fmt.Sprintf("REVOKE ALL ON DATABASE %q FROM PUBLIC", database))

	return err
}

// Drop drops the database, terminating its connections first, and the role.
// Missing ones are ignored.
func (p *PostgresDatabaseProvisioner) Drop(ctx context.Context, database, user string) error {
	if err := assertIdentifier(database); err != nil {
		return err
	}
	if err := assertIdentifier(user); err != nil {
		return err
	}

	ctx = db.Connection(ctx, p.adminConnection)

	if _, err := db.Exec(ctx, "SELECT pg_terminate_backend(pid) FROM pg_stat_activity WHERE datname = ? AND pid <> pg_backend_pid()", database); err != nil {
		return err
	}
	if _, err := db.Exec(ctx, fmt.Sprintf("DROP DATABASE IF EXISTS %q", database)); err != nil {
		return err
	}
	_, err := db.Exec(ctx, fmt.Sprintf("DROP ROLE IF EXISTS %q", user))

	return err
}

// ManualDatabaseProvisioner is for hosts that give the application no
// CREATEROLE/CREATEDB right (shared hosting, managed PostgreSQL): the operator
// creates the database and its user, and this only checks that the tenant can
// log in to it. Drop leaves them alone; the operator removes them (ADR 0091).
type ManualDatabaseProvisioner struct {
	// platformURL is the application's DATABASE_URL; the tenant supplies the
	// database name, user and password, the pools' tenantURL pattern.
	platformURL string
	drivers     []db.Driver
}

// Ensure checks that the tenant can log in to its database. The error message
// never contains the password: it is stored in tenants.last_error.
func (p *ManualDatabaseProvisioner) Ensure(ctx context.Context, database, user, password string) error {
	u, err := p.tenantURL(database, user, password)
	if err != nil {
		return unreachableDatabase(database, user)
	}

	// db.Open is lazy: it validates the URL without connecting, so a wrong
	// password or a missing database surfaces on the SELECT 1 below.
	conn, err := db.Open(db.Config{URL: u}, p.drivers...)
	if err != nil {
		return unreachableDatabase(database, user)
	}

	if _, err := db.Exec(conn.Context(ctx), "SELECT 1"); err != nil {
		return unreachableDatabase(database, user)
	}

	return nil
}

// Drop is a no-op: the database and the user are not ours to drop, the operator
// owns them.
func (p *ManualDatabaseProvisioner) Drop(ctx context.Context, database, user string) error {
	return nil
}

// tenantURL builds the tenant's database URL: the platform's scheme, host and
// options with the tenant's own user, password and database name, the pools'
// tenantURL pattern.
func (p *ManualDatabaseProvisioner) tenantURL(database, user, password string) (string, error) {
	u, err := url.Parse(p.platformURL)
	if err != nil {
		return "", err
	}
	u.User = url.UserPassword(user, password)
	u.Path = "/" + database

	return u.String(), nil
}

// unreachableDatabase is the error the manual provisioner answers when the
// tenant cannot log in. It names the database and the user and points at the
// operator's command, but never the password.
func unreachableDatabase(database, user string) error {
	return fmt.Errorf("PostgreSQL database '%s' is not reachable as user '%s'. TENANCY_DATABASE_PROVISIONER=manual: create the database and the user yourself (MyDevil: devil pgsql db add), with the password you gave to --db-password, then run the same command again", database, user)
}

// SelectDatabaseProvisioner returns the DatabaseProvisioner the deployment
// selects. kind is ulams_tenancy.database_provisioner: "manual" selects the
// manual provisioner, any other value (the default "admin") selects the
// Postgres one. Task 101119 reads the setting and calls this to register the
// selected implementation.
func SelectDatabaseProvisioner(kind, adminConnection, platformURL string, drivers []db.Driver) DatabaseProvisioner {
	if kind == "manual" {
		return &ManualDatabaseProvisioner{platformURL: platformURL, drivers: drivers}
	}

	return &PostgresDatabaseProvisioner{adminConnection: adminConnection}
}

// adminConnectionURL builds the privileged admin connection's URL from the
// environment, the env names the PHP database.php pgsql_admin block uses: every
// DB_ADMIN_* setting falls back to its DB_* counterpart and then to the PHP
// default.
func adminConnectionURL(env *config.Env) string {
	host := cmp.Or(env.String("DB_ADMIN_HOST", ""), env.String("DB_HOST", ""), "127.0.0.1")
	port := cmp.Or(env.String("DB_ADMIN_PORT", ""), env.String("DB_PORT", ""), "5432")
	database := cmp.Or(env.String("DB_ADMIN_DATABASE", ""), env.String("DB_DATABASE", ""), "postgres")
	username := cmp.Or(env.String("DB_ADMIN_USERNAME", ""), env.String("DB_USERNAME", ""), "default")
	password := cmp.Or(env.String("DB_ADMIN_PASSWORD", ""), env.String("DB_PASSWORD", ""), "secret")

	return (&url.URL{
		Scheme: "postgres",
		User:   url.UserPassword(username, password),
		Host:   net.JoinHostPort(host, port),
		Path:   "/" + database,
	}).String()
}

// exists reports whether the query matches at least one row.
func exists(ctx context.Context, query, arg string) (bool, error) {
	count, err := db.From(ctx).SelectOne[int64](ctx, query, arg)
	if err != nil {
		return false, err
	}

	return count > 0, nil
}

// assertIdentifier rejects an identifier the PostgreSQL identifier pattern does
// not allow, the PHP assertIdentifier.
func assertIdentifier(identifier string) error {
	if !identifierPattern.MatchString(identifier) {
		return fmt.Errorf("unsafe PostgreSQL identifier '%s'", identifier)
	}

	return nil
}

// quoteLiteral quotes a string as a PostgreSQL string literal, doubling every
// single quote, the PDO::quote the PHP provisioner uses for the password.
func quoteLiteral(value string) string {
	return "'" + strings.ReplaceAll(value, "'", "''") + "'"
}