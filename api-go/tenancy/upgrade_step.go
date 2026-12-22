package tenancy

import (
	"time"

	"go.laravel.com/model"
)

// Platform is the upgrade-step target of the steps that ran for the platform
// itself; every other target is a tenant slug. The PHP model's
// TenantUpgradeStep::PLATFORM.
const Platform = "platform"

// TenantUpgradeStep records a one-off upgrade step that finished for a
// target (Platform or a tenant slug), a row of the platform database's
// tenant_upgrade_steps table. The table carries no timestamps: the PHP model
// sets $timestamps = false, and the Go model simply has no created_at or
// updated_at fields. ran_at defaults to the current timestamp in the
// database, the way the PHP migration's useCurrent does.
type TenantUpgradeStep struct {
	model.Model

	ID     int64     `json:"id"`
	Target string    `json:"target"`
	Step   string    `json:"step"`
	Since  *string   `json:"since"`
	RanAt  time.Time `json:"ran_at" db:",default"`
}

// TableName is the table name; the convention would infer "tenant_upgrade_steps"
// anyway, and the explicit name keeps the pair with the migration obvious.
func (TenantUpgradeStep) TableName() string { return "tenant_upgrade_steps" }