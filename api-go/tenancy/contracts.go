package tenancy

import (
	"context"
	"fmt"

	laravel "go.laravel.com"
)

// This file holds the Go counterparts of the five service contracts the PHP
// tenancy package declares in src/Services/Contracts/. The provisioner and
// the infrastructure services are written against them, so the PHP code only
// knows the contract, never the driver behind it.
//
// The five contracts stay inside the tenancy package: the demo,
// policy-lifecycle and course-builder packages read the command runner by
// importing app/tenancy directly — it is a shared package, so no contracts
// entry is needed. The one contract that crosses a package boundary, the
// commerce channel provisioner, lives in app/contracts as
// contracts.CommerceChannelProvisioner (port/CONTRACTS.md).
//
// Every method takes the context the caller carries first, so the
// implementation runs on the tenant's database, cache and storage; the PHP
// methods take no context because each PHP process belongs to one tenant.

// BucketProvisioner gives a tenant its object-store bucket, the PHP
// BucketProvisionerContract (src/Services/Contracts/BucketProvisionerContract.php).
type BucketProvisioner interface {
	// Ensure creates the bucket when missing and applies an anonymous
	// read-only policy. It answers an error when the store refuses.
	Ensure(ctx context.Context, bucket string) error
	// Delete deletes every object and the bucket itself. A missing bucket
	// is ignored.
	Delete(ctx context.Context, bucket string) error
}

// DatabaseProvisioner gives a tenant its PostgreSQL login role and database,
// the PHP DatabaseProvisionerContract
// (src/Services/Contracts/DatabaseProvisionerContract.php).
type DatabaseProvisioner interface {
	// Ensure creates the login role and the database it owns. Idempotent:
	// an existing role gets its password reset, an existing database is
	// kept.
	Ensure(ctx context.Context, database, user, password string) error
	// Drop drops the database (terminating its connections) and the role.
	// Missing ones are ignored.
	Drop(ctx context.Context, database, user string) error
}

// DomainRegistry is the per-host registration the PHP
// DomainRegistryContract
// (src/Services/Contracts/DomainRegistryContract.php) declares: in PHP it
// is the laravel-multidomain registry of `.env.<host>` files, `config/domain.php`
// and the per-host storage directories. The Go port backs it with the
// platform database's tenants table (task 101105).
type DomainRegistry interface {
	// Add writes (or updates) the host's environment values, registers the
	// host and creates its storage directories.
	Add(ctx context.Context, host string, values map[string]string) error
	// Remove removes the env file, the storage directory and the
	// registration.
	Remove(ctx context.Context, host string) error
	// IsRegistered reports whether the host is registered and has its own
	// env file.
	IsRegistered(ctx context.Context, host string) (bool, error)
	// StoragePath answers the host's storage directory.
	StoragePath(ctx context.Context, host string) (string, error)
}

// StorageIdentityProvisioner gives a tenant its own object-store identity,
// allowed to use that tenant's bucket and nothing else (ADR 0041), the PHP
// StorageIdentityProvisionerContract
// (src/Services/Contracts/StorageIdentityProvisionerContract.php). A nil
// return means the driver manages no identities and the tenant keeps using
// the platform keys.
type StorageIdentityProvisioner interface {
	// Ensure makes sure the tenant has an identity limited to its bucket
	// and returns the key to use. It keeps current when the store still
	// knows it, so running a step twice never changes a working key; it
	// issues a new key when current is unknown to the store or missing (a
	// lost record).
	Ensure(ctx context.Context, slug, bucket string, current *StorageCredentials) (*StorageCredentials, error)
	// Rotate issues an additional key for the tenant's identity. The old
	// keys keep working until Prune, so the new one can be stored and
	// rolled out first.
	Rotate(ctx context.Context, slug, bucket string) (*StorageCredentials, error)
	// Prune deletes every key of the tenant's identity except keep.
	Prune(ctx context.Context, slug string, keep StorageCredentials) error
	// Revoke deletes the tenant's identity and all its keys. A missing
	// identity is ignored.
	Revoke(ctx context.Context, slug string) error
}

// TenantCommandRunner runs a console command for one tenant, the PHP
// TenantCommandRunnerContract
// (src/Services/Contracts/TenantCommandRunnerContract.php). PHP spawns
// `php artisan <arguments> --domain=<host>` in a separate process so the
// command boots with the tenant `.env`; the Go port runs commands
// in-process for the tenant (task 101105 builds the implementation).
type TenantCommandRunner interface {
	// Run runs `artisan <arguments>` for the tenant that answers on host
	// and answers the combined output. It answers an error when the
	// command fails, the PHP RuntimeException.
	Run(ctx context.Context, host string, arguments []string) (string, error)
}

// commandRunner is the default TenantCommandRunner the package registers as
// an application service. Task 101105 replaces it with the in-process
// runner that resolves the tenant by host and calls the named command on
// the application; until then it answers an error, so a caller that reaches
// it learns the runner is not wired yet instead of silently doing nothing.
type commandRunner struct{}

// Run answers the not-wired-yet error.
func (commandRunner) Run(ctx context.Context, host string, arguments []string) (string, error) {
	return "", fmt.Errorf("tenancy: the in-process command runner is built by task 101105")
}

// CommandRunnerFrom returns the TenantCommandRunner ctx's application
// installed, the way RegistryFrom and PoolsFrom read the package's other
// services. It panics when the application carries no command runner; the
// tenancy package registers the default one in its Register.
func CommandRunnerFrom(ctx context.Context) TenantCommandRunner {
	return laravel.ServicesOf[TenantCommandRunner](ctx)
}