package tenancy

import (
	"time"

	"go.laravel.com/model"
)

// The derivation statuses the PHP application uses
// (Ulams\Tenancy\Models\TenantDerivation).
const (
	DerivationActive  = "active"
	DerivationDeleted = "deleted"
)

// TenantDerivation records "this tenant was created by that tenant for this
// purpose", a row of the platform database's tenant_derivations table. One
// row per (parent, purpose, reference): asking again for the same reference
// finds the tenant that exists. The row is kept after the tenant is deleted,
// with the deleted status, as the record. The deleted_at column is a manual
// timestamp, not the SoftDeletes trait: the row is never hidden by it.
type TenantDerivation struct {
	model.Model

	ID           int64      `json:"id"`
	TenantSlug   string     `json:"tenant_slug"`
	ParentSlug   string     `json:"parent_slug"`
	TemplateSlug *string    `json:"template_slug"`
	Purpose      string     `json:"purpose"`
	Reference    string     `json:"reference"`
	RequestedBy  *string    `json:"requested_by"`
	Status       string     `json:"status" db:",default"`
	DeletedAt    *time.Time `json:"deleted_at"`
	CreatedAt    time.Time  `json:"created_at"`
	UpdatedAt    time.Time  `json:"updated_at"`
}

// TableName is the table name; the convention would infer "tenant_derivations"
// anyway, and the explicit name keeps the pair with the migration obvious.
func (TenantDerivation) TableName() string { return "tenant_derivations" }