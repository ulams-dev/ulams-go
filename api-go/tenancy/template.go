package tenancy

import (
	"time"

	"go.laravel.com/crypt"
	"go.laravel.com/model"
)

// TenantTemplate is a named starting point for new tenants, a row of the
// platform database's tenant_templates table. It is applied when a tenant is
// created; changing a template later never changes the tenants made from it.
// The env_overrides column is encrypted by the model cast, allow-listed keys
// only (TenantNaming::inheritableKeys), and hidden from responses the way the
// PHP model's $hidden does.
type TenantTemplate struct {
	model.Model

	ID           int64                               `json:"id"`
	Slug         string                              `json:"slug"`
	Name         string                              `json:"name"`
	Theme        *string                             `json:"theme"`
	Accent       *string                             `json:"accent"`
	Demo         bool                                `json:"demo"`
	Users        int16                               `json:"users"`
	EnvOverrides *crypt.Encrypted[map[string]string] `json:"-" db:"env_overrides"`
	CreatedAt    time.Time                           `json:"created_at"`
	UpdatedAt    time.Time                           `json:"updated_at"`
}

// TableName is the table name; the convention would infer "tenant_templates"
// anyway, and the explicit name keeps the pair with the migration obvious.
func (TenantTemplate) TableName() string { return "tenant_templates" }