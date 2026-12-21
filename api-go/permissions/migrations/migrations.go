// Package migrations holds the permissions package's database migrations:
// the five tables spatie/laravel-permission uses in the PHP application.
//
// The columns follow the PHP migration
// api/packages/core/database/migrations/2020_12_08_055436_create_permission_tables.php
// exactly. Every migration guards on the table's absence, the way the tenancy
// package's migration does, so running the Go migrations against a database
// the PHP application already migrated is a no-op.
package migrations

import (
	"context"

	"go.laravel.com/db"
	"go.laravel.com/schema"
)

// createPermissionsTable creates the permissions table: an auto-increment id,
// a name, a guard name and timestamps, as the PHP migration's
// $tableNames['permissions'] block does.
func createPermissionsTable(ctx context.Context) error {
	exists, err := schema.HasTable(ctx, "permissions")
	if err != nil {
		return err
	}
	if exists {
		return nil
	}

	return schema.Create(ctx, "permissions", func(table *schema.Blueprint) {
		table.ID()
		table.String("name")
		table.String("guard_name")
		table.Timestamps()
	})
}

// createRolesTable creates the roles table, the permissions table's twin.
func createRolesTable(ctx context.Context) error {
	exists, err := schema.HasTable(ctx, "roles")
	if err != nil {
		return err
	}
	if exists {
		return nil
	}

	return schema.Create(ctx, "roles", func(table *schema.Blueprint) {
		table.ID()
		table.String("name")
		table.String("guard_name")
		table.Timestamps()
	})
}

// createModelHasPermissionsTable creates the model_has_permissions table: the
// permissions granted directly to a morphable model. The PHP migration gives
// it an index on (model_id, model_type), a cascading foreign key to
// permissions and the composite primary key
// (permission_id, model_id, model_type).
func createModelHasPermissionsTable(ctx context.Context) error {
	exists, err := schema.HasTable(ctx, "model_has_permissions")
	if err != nil {
		return err
	}
	if exists {
		return nil
	}

	return schema.Create(ctx, "model_has_permissions", func(table *schema.Blueprint) {
		table.BigInteger("permission_id").Unsigned()
		table.String("model_type")
		table.BigInteger("model_id").Unsigned()
		table.Index("model_id", "model_type")
		table.Foreign("permission_id").References("permissions").CascadeOnDelete()
		table.Primary("permission_id", "model_id", "model_type")
	})
}

// createModelHasRolesTable creates the model_has_roles table: the roles a
// morphable model holds, with the same shape as model_has_permissions.
func createModelHasRolesTable(ctx context.Context) error {
	exists, err := schema.HasTable(ctx, "model_has_roles")
	if err != nil {
		return err
	}
	if exists {
		return nil
	}

	return schema.Create(ctx, "model_has_roles", func(table *schema.Blueprint) {
		table.BigInteger("role_id").Unsigned()
		table.String("model_type")
		table.BigInteger("model_id").Unsigned()
		table.Index("model_id", "model_type")
		table.Foreign("role_id").References("roles").CascadeOnDelete()
		table.Primary("role_id", "model_id", "model_type")
	})
}

// createRoleHasPermissionsTable creates the role_has_permissions table: the
// permissions a role carries, with cascading foreign keys to both tables and
// the composite primary key (permission_id, role_id).
func createRoleHasPermissionsTable(ctx context.Context) error {
	exists, err := schema.HasTable(ctx, "role_has_permissions")
	if err != nil {
		return err
	}
	if exists {
		return nil
	}

	return schema.Create(ctx, "role_has_permissions", func(table *schema.Blueprint) {
		table.BigInteger("permission_id").Unsigned()
		table.BigInteger("role_id").Unsigned()
		table.Foreign("permission_id").References("permissions").CascadeOnDelete()
		table.Foreign("role_id").References("roles").CascadeOnDelete()
		table.Primary("permission_id", "role_id")
	})
}

// All lists the package's migrations; the application registers them with
// Registrar.Migrations. The names order them so the pivot tables are created
// after the tables they reference.
var All = []db.Migration{
	{Name: "2026_12_21_000000_create_permissions_table", Run: createPermissionsTable},
	{Name: "2026_12_21_000001_create_roles_table", Run: createRolesTable},
	{Name: "2026_12_21_000002_create_model_has_permissions_table", Run: createModelHasPermissionsTable},
	{Name: "2026_12_21_000003_create_model_has_roles_table", Run: createModelHasRolesTable},
	{Name: "2026_12_21_000004_create_role_has_permissions_table", Run: createRoleHasPermissionsTable},
}