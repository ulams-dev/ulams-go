package models

import (
	"time"

	"go.laravel.com/model"
)

// Role is a minimal row of the tenant database's roles table, the Go
// counterpart of the role model Ulams\Core\Models\User's HasRoles relation
// reads. The permissions package carries the full role model
// (permissions.Role); app/models cannot import app/permissions because the
// permissions package imports app/models, so the User roles relation names
// this minimal model instead (see port/packages/core/deviations.md). The
// columns match the roles table the permissions migration creates.
type Role struct {
	model.Model

	ID        int64     `json:"id"`
	Name      string    `json:"name"`
	GuardName string    `json:"guard_name"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

// TableName is the PHP table name; the convention would infer "roles"
// anyway, but the explicit name keeps the pair with the permissions
// package's Role obvious.
func (Role) TableName() string { return "roles" }