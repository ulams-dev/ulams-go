package permissions

import (
	"time"

	"go.laravel.com/model"
)

// Role is a row of the tenant database's roles table, the table
// spatie/laravel-permission keeps in the PHP application. The PHP migration
// is api/packages/core/database/migrations/2020_12_08_055436_create_permission_tables.php.
type Role struct {
	model.Model

	ID        int64     `json:"id"`
	Name      string    `json:"name"`
	GuardName string    `json:"guard_name"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

// TableName is the PHP table name; the convention would infer "roles" anyway,
// but the explicit name keeps the pair with Permission obvious.
func (Role) TableName() string { return "roles" }

// Permission is a row of the tenant database's permissions table.
type Permission struct {
	model.Model

	ID        int64     `json:"id"`
	Name      string    `json:"name"`
	GuardName string    `json:"guard_name"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

// TableName is the PHP table name.
func (Permission) TableName() string { return "permissions" }

// ModelHasRole is a row of the tenant database's model_has_roles table: one
// role held by one morphable model. The table has a composite primary key
// (role_id, model_id, model_type) and no id column; the framework requires a
// model's key to be an ID field mapped to a column, so the ID field maps to
// role_id (the framework's own tests use the same shape for a custom key).
// Deletes and updates therefore go through the query builder's conditions,
// never through the key alone.
type ModelHasRole struct {
	model.Model

	ID        int64  `json:"role_id" db:"role_id"`
	ModelType string `json:"model_type"`
	ModelID   int64  `json:"model_id"`
}

// TableName is the PHP table name; the convention would infer "model_has_roles".
func (ModelHasRole) TableName() string { return "model_has_roles" }

// ModelHasPermission is a row of the tenant database's
// model_has_permissions table: one permission granted directly to one
// morphable model. As on ModelHasRole, the ID field maps to permission_id
// because the table has no id column.
type ModelHasPermission struct {
	model.Model

	ID        int64  `json:"permission_id" db:"permission_id"`
	ModelType string `json:"model_type"`
	ModelID   int64  `json:"model_id"`
}

// TableName is the PHP table name.
func (ModelHasPermission) TableName() string { return "model_has_permissions" }

// RoleHasPermission is a row of the tenant database's
// role_has_permissions table: one permission carried by one role. The table
// has a composite primary key (permission_id, role_id) and no id column; the
// ID field maps to permission_id for the same reason as on ModelHasRole.
type RoleHasPermission struct {
	model.Model

	ID           int64 `json:"permission_id" db:"permission_id"`
	RoleID       int64 `json:"role_id"`
}

// TableName is the PHP table name.
func (RoleHasPermission) TableName() string { return "role_has_permissions" }