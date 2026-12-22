package tenancy

import (
	"context"
	"time"

	"go.laravel.com/crypt"
	"go.laravel.com/date"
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

// APIURL returns the tenant's API origin, the PHP Tenant::apiUrl: the
// scheme and the api_host with the optional non-default gateway port
// (TenantNaming::origin).
func (t Tenant) APIURL(ctx context.Context) (string, error) {
	return Origin(ctx, t.APIHost)
}

// FrontURL returns the tenant's frontend origin, the PHP Tenant::frontUrl.
func (t Tenant) FrontURL(ctx context.Context) (string, error) {
	return Origin(ctx, t.FrontHost)
}

// AdminURL returns the tenant's admin origin, the PHP Tenant::adminUrl.
func (t Tenant) AdminURL(ctx context.Context) (string, error) {
	return Origin(ctx, t.AdminHost)
}

// StorageCredentials returns the tenant's own object-store key pair, or nil
// while it uses the platform keys, the PHP model's storageCredentials.
func (t Tenant) StorageCredentials() *StorageCredentials {
	if t.StorageKey == nil || t.StorageSecret == nil {
		return nil
	}

	credentials := NewStorageCredentials(t.StorageKey.Value, t.StorageSecret.Value)

	return &credentials
}

// HasCompleted reports whether the one-off step already ran for the tenant,
// the PHP model's hasCompleted.
func (t Tenant) HasCompleted(step string) bool {
	if t.Steps == nil {
		return false
	}

	_, ok := t.Steps.V[step]

	return ok
}

// MarkCompleted records that the one-off step ran: it writes an ISO-8601
// timestamp into the steps column and saves, the PHP model's markCompleted.
func (t *Tenant) MarkCompleted(ctx context.Context, step string) error {
	steps := t.Steps
	if steps == nil {
		steps = &db.JSON[map[string]string]{}
		t.Steps = steps
	}
	if steps.V == nil {
		steps.V = map[string]string{}
	}
	steps.V[step] = date.Now(ctx).Format(time.RFC3339)

	return model.Save(ctx, t)
}

// Forget removes the step keys from the in-memory steps column without
// saving, the PHP model's forget.
func (t *Tenant) Forget(steps ...string) {
	if t.Steps == nil {
		return
	}

	for _, step := range steps {
		delete(t.Steps.V, step)
	}
}