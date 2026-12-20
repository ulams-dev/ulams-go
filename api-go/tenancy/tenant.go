package tenancy

import (
	"time"

	"go.laravel.com/crypt"
	"go.laravel.com/db"
	"go.laravel.com/model"
)

// The tenant statuses the PHP application uses (Ulams\Tenancy\Models\Tenant).
const (
	StatusProvisioning = "provisioning"
	StatusActive       = "active"
	StatusFailed       = "failed"
)

// Tenant is a provisioned tenant, a row of the platform database's tenants
// table. The secret columns are encrypted with the application key, the same
// way the PHP model's encrypted casts store them, so the framework's crypt
// package decrypts them on load and encrypts them on write.
type Tenant struct {
	model.Model

	ID         int64  `json:"id"`
	Slug       string `json:"slug"`
	Name       string `json:"name"`
	Theme      *string `json:"theme"`
	Accent     *string `json:"accent"`
	Demo       bool   `json:"demo"`
	APIHost    string `json:"api_host"`
	FrontHost  string `json:"front_host"`
	AdminHost  string `json:"admin_host"`
	DBName     string `json:"db_name"`
	DBUser     string `json:"db_user"`
	Bucket     string `json:"bucket"`
	RedisPrefix string `json:"redis_prefix"`
	Status     string `json:"status"`

	DBPassword            *crypt.Encrypted[string]             `json:"-" db:"db_password"`
	AppKey                *crypt.Encrypted[string]             `json:"-" db:"app_key"`
	PassportPrivateKey    *crypt.Encrypted[string]             `json:"-" db:"passport_private_key"`
	PassportPublicKey     *crypt.Encrypted[string]             `json:"-" db:"passport_public_key"`
	StorageKey            *crypt.Encrypted[string]             `json:"-" db:"storage_key"`
	StorageSecret         *crypt.Encrypted[string]             `json:"-" db:"storage_secret"`
	CommerceWebhookSecret *crypt.Encrypted[string]             `json:"-" db:"commerce_webhook_secret"`
	EnvOverrides          *crypt.Encrypted[map[string]string]  `json:"-" db:"env_overrides"`

	CommerceChannel *string                     `json:"commerce_channel"`
	Steps           *db.JSON[map[string]string] `json:"steps"`
	LastError       *string                     `json:"last_error"`
	CreatedAt       time.Time                   `json:"created_at"`
	UpdatedAt       time.Time                   `json:"updated_at"`
}

// Active reports whether the tenant serves requests. The PHP application
// gates requests on the presence of the tenant's env file, which provisioning
// writes once the tenant is active; the Go port reads the status column.
func (t Tenant) Active() bool {
	return t.Status == StatusActive
}