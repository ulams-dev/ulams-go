package tenancy

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/hex"
	"encoding/pem"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"time"

	"github.com/google/uuid"

	laravel "go.laravel.com"
	"go.laravel.com/crypt"
	"go.laravel.com/db"
	"go.laravel.com/hash"
	"go.laravel.com/model"

	"app/contracts"
)

// This file holds the Go counterpart of the PHP TenantProvisioner
// (api/packages/tenancy/src/Services/TenantProvisioner.php): the eleven
// provisioning steps, the runtime rebuild, the deprovision and the commerce
// and storage-key operations.
//
// In PHP every step shells out to a child `php artisan --domain=<host>`
// process. In Go the steps run in-process: the provisioner runs on the
// platform context (the tenant row lives in the platform database), and the
// steps that touch the tenant database wrap their work in Run so the queries
// land on the tenant's pool (port/packages/tenancy/deviations.md).
//
// The services the PHP constructor injects are resolved from the application:
// the five tenancy contracts through laravel.ServicesOf, the commerce channel
// provisioner through contracts.Use, and the optional H5P exporter through an
// interface declared here and implemented by task 101107.

// The provisioning steps, in the order Provision runs them, the PHP
// TenantProvisioner::STEPS.
const (
	StepDatabase        = "database"
	StepBucket          = "bucket"
	StepStorageIdentity = "storage_identity"
	StepEnv             = "env"
	StepMigrate         = "migrate"
	StepPassportKeys    = "passport_keys"
	StepPassportClient  = "passport_client"
	StepPermissions     = "permissions"
	StepCommerceChannel = "commerce_channel"
	StepLtiKeys         = "lti_keys"
	StepDemo            = "demo"
)

// Steps is the provisioning order, the PHP TenantProvisioner::STEPS.
var Steps = []string{
	StepDatabase,
	StepBucket,
	StepStorageIdentity,
	StepEnv,
	StepMigrate,
	StepPassportKeys,
	StepPassportClient,
	StepPermissions,
	StepCommerceChannel,
	StepLtiKeys,
	StepDemo,
}

// The states the Provision report callback receives, the PHP
// 'skipped'|'running'|'done'.
const (
	StateSkipped = "skipped"
	StateRunning = "running"
	StateDone    = "done"
)

// The commands the lti_keys and demo steps delegate to other packages. The
// lti package registers ulams:lti:rotate-keys and the demo package
// ulams:tenant:seed-demo with TenantCommands.Register; until a package is
// ported its command is not registered and the step is skipped.
const (
	ltiRotateKeysCommand = "ulams:lti:rotate-keys"
	seedDemoCommand      = "ulams:tenant:seed-demo"
)

// tenantMigrations is the application's full migration list, which the
// migrate step runs against a tenant's database. bootstrap.Options sets it
// with SetTenantMigrations once the options are built; until then the migrate
// step answers an error.
var tenantMigrations []db.Migration

// SetTenantMigrations records the application's migrations for the migrate
// step. bootstrap.Options calls it with laravel.Migrations(options), the same
// list laraveltest.RefreshDatabase runs on the platform database, so every
// tenant database gets the same schema.
func SetTenantMigrations(migrations []db.Migration) {
	tenantMigrations = migrations
}

// H5PConfigExporter writes a tenant's H5P configuration into the tenant's
// storage directory and removes it when the tenant is deleted, the PHP
// H5PServiceConfigExporter. Task 101107 implements it; the provisioner calls
// it through this interface and skips the call when no implementation is
// installed (port/packages/tenancy/deviations.md).
type H5PConfigExporter interface {
	// ExportTenant writes the H5P configuration for host into storagePath.
	ExportTenant(ctx context.Context, host, storagePath string) error
	// Remove deletes the H5P configuration for host.
	Remove(ctx context.Context, host string) error
}

// TenantCommand is the in-process implementation of one of the console
// commands a provisioning step delegates to another package. It runs on a
// context bound to the tenant, with the command's arguments.
type TenantCommand func(ctx context.Context, args []string) error

// TenantCommands collects the in-process implementations of the commands the
// provisioning steps delegate to other packages. The packages that own the
// commands register them during their Register with
// laravel.Builder[TenantCommands](app).Register(name, run); the provisioner
// looks a command up at provisioning time and skips the step when the command
// is not registered, the way a package that is not ported yet has no command
// to run. Each application gets its own registry, so a test's fake never
// leaks into another test.
type TenantCommands struct {
	mu   sync.RWMutex
	cmds map[string]TenantCommand
}

// Register stores run under name, replacing any earlier command of that name.
func (c *TenantCommands) Register(name string, run TenantCommand) {
	c.mu.Lock()
	defer c.mu.Unlock()

	if c.cmds == nil {
		c.cmds = map[string]TenantCommand{}
	}
	c.cmds[name] = run
}

// Lookup returns the command registered under name and whether it is there.
func (c *TenantCommands) Lookup(name string) (TenantCommand, bool) {
	c.mu.RLock()
	defer c.mu.RUnlock()

	run, ok := c.cmds[name]

	return run, ok
}

// TenantCommandsFrom returns the TenantCommands ctx's application installed.
func TenantCommandsFrom(ctx context.Context) *TenantCommands {
	return laravel.ServicesOf[*TenantCommands](ctx)
}

// Provision runs the tenant's unfinished provisioning steps in order and
// records each on the tenant row, so a failed run resumes from the first
// unfinished step when it is run again, the PHP TenantProvisioner::provision.
//
// report, when not nil, receives every step as (step, 'skipped'|'running'|
// 'done'). The commerce_channel step is skipped without recording when the
// commerce provisioner is disabled, and the lti_keys and demo steps are
// skipped without recording while the package that owns their command is not
// registered, so the first run after it arrives runs them. On a step failure
// the tenant is marked failed with last_error "[step] message" and the error
// is returned; on success the tenant is marked active.
func Provision(ctx context.Context, tenant *Tenant, users int, report func(step, state string)) error {
	if report == nil {
		report = func(string, string) {}
	}

	if tenant.Status != StatusProvisioning {
		tenant.Status = StatusProvisioning
		tenant.LastError = nil
		if err := model.Save(ctx, tenant); err != nil {
			return err
		}
	}

	for _, step := range Steps {
		if tenant.HasCompleted(step) {
			report(step, StateSkipped)
			continue
		}

		skip, err := stepWillSkip(ctx, step)
		if err != nil {
			return err
		}
		if skip {
			// not recorded: the first run after the provider or the package
			// arrives runs the step
			report(step, StateSkipped)
			continue
		}

		report(step, StateRunning)
		if err := runStep(ctx, tenant, step, users); err != nil {
			tenant.Status = StatusFailed
			message := fmt.Sprintf("[%s] %s", step, err.Error())
			tenant.LastError = &message
			if saveErr := model.Save(ctx, tenant); saveErr != nil {
				return errors.Join(err, saveErr)
			}

			return err
		}

		if err := tenant.MarkCompleted(ctx, step); err != nil {
			return err
		}
		report(step, StateDone)
	}

	if exporter, ok := optionalService[H5PConfigExporter](ctx); ok {
		domains := laravel.ServicesOf[DomainRegistry](ctx)
		storagePath, err := domains.StoragePath(ctx, tenant.APIHost)
		if err != nil {
			return err
		}
		if err := exporter.ExportTenant(ctx, tenant.APIHost, storagePath); err != nil {
			return err
		}
	}

	tenant.Status = StatusActive
	tenant.LastError = nil

	return model.Save(ctx, tenant)
}

// SyncRuntime rebuilds the runtime state that is not stored in a database —
// the env file, the registration, the Passport keys and the H5P export — for
// an already-provisioned tenant, e.g. on a fresh container, the PHP
// TenantProvisioner::syncRuntime. With migrate, it also runs the application's
// migrations against the tenant database when the migrate step is done. It
// does nothing while the env step is not done.
func SyncRuntime(ctx context.Context, tenant *Tenant, migrate bool) error {
	if !tenant.HasCompleted(StepEnv) {
		return nil
	}

	domains := laravel.ServicesOf[DomainRegistry](ctx)
	values, err := EnvValues(ctx, *tenant)
	if err != nil {
		return err
	}
	if err := domains.Add(ctx, tenant.APIHost, values); err != nil {
		return err
	}

	if _, err := restorePassportKeys(ctx, tenant, domains); err != nil {
		return err
	}

	if exporter, ok := optionalService[H5PConfigExporter](ctx); ok {
		storagePath, err := domains.StoragePath(ctx, tenant.APIHost)
		if err != nil {
			return err
		}
		if err := exporter.ExportTenant(ctx, tenant.APIHost, storagePath); err != nil {
			return err
		}
	}

	if migrate && tenant.HasCompleted(StepMigrate) {
		return migrateTenant(ctx, tenant)
	}

	return nil
}

// Deprovision drops everything a tenant owns — the database, the storage
// identity, the bucket, the env file and the H5P export — the PHP
// TenantProvisioner::deprovision. report, when not nil, receives each step as
// it starts. The commerce channel is disabled first, best effort: a provider
// that is down must not stop a tenant from being deleted.
func Deprovision(ctx context.Context, tenant *Tenant, report func(step string)) error {
	if report == nil {
		report = func(string) {}
	}

	if err := disableCommerceChannel(ctx, tenant); err != nil {
		return err
	}

	report(StepDatabase)
	database := laravel.ServicesOf[DatabaseProvisioner](ctx)
	if err := database.Drop(ctx, tenant.DBName, tenant.DBUser); err != nil {
		return err
	}

	report(StepBucket)
	// the identity first: nothing may be left that could write to a bucket
	// name another tenant may take
	if identities, ok := optionalService[StorageIdentityProvisioner](ctx); ok {
		if err := identities.Revoke(ctx, tenant.Slug); err != nil {
			return err
		}
	}
	buckets := laravel.ServicesOf[BucketProvisioner](ctx)
	if err := buckets.Delete(ctx, tenant.Bucket); err != nil {
		return err
	}

	report(StepEnv)
	domains := laravel.ServicesOf[DomainRegistry](ctx)
	if err := domains.Remove(ctx, tenant.APIHost); err != nil {
		return err
	}
	if exporter, ok := optionalService[H5PConfigExporter](ctx); ok {
		if err := exporter.Remove(ctx, tenant.APIHost); err != nil {
			return err
		}
	}

	return nil
}

// CommerceEnabled reports whether a commerce provider is configured for the
// deployment, the PHP TenantProvisioner::commerceEnabled. With no provider
// installed the answer is false, the PHP null provisioner.
func CommerceEnabled(ctx context.Context) (bool, error) {
	commerce, ok := commerceProvisioner(ctx)
	if !ok {
		return false, nil
	}

	return commerce.Enabled(ctx)
}

// EnsureCommerceChannel creates the tenant's commerce channel (or repairs it)
// and records it on the tenant row, then rewrites the env file so the tenant
// API knows its channel and webhook secret, the PHP
// TenantProvisioner::ensureCommerceChannel. The secret is made once and kept,
// so running this again never changes a working secret. It returns the channel
// code.
func EnsureCommerceChannel(ctx context.Context, tenant *Tenant) (string, error) {
	channel, err := commerceChannel(ctx, tenant)
	if err != nil {
		return "", err
	}

	if err := tenant.MarkCompleted(ctx, StepCommerceChannel); err != nil {
		return "", err
	}

	if tenant.HasCompleted(StepEnv) {
		if err := SyncRuntime(ctx, tenant, false); err != nil {
			return "", err
		}
	}

	return channel, nil
}

// RotateStorageKey creates the tenant's object-store identity when it has
// none, else issues an additional key, stores it and rewrites the env file,
// the PHP TenantProvisioner::rotateStorageKey. The old keys keep working
// until PruneStorageKeys, so the new key can reach every process first. It
// returns false when the identity driver manages no identities.
func RotateStorageKey(ctx context.Context, tenant *Tenant) (bool, error) {
	identities, ok := optionalService[StorageIdentityProvisioner](ctx)
	if !ok {
		return false, nil
	}

	var credentials *StorageCredentials
	var err error
	if current := tenant.StorageCredentials(); current == nil {
		credentials, err = identities.Ensure(ctx, tenant.Slug, tenant.Bucket, nil)
	} else {
		credentials, err = identities.Rotate(ctx, tenant.Slug, tenant.Bucket)
	}
	if err != nil {
		return false, err
	}
	if credentials == nil {
		return false, nil
	}

	if err := saveStorageCredentials(ctx, tenant, credentials); err != nil {
		return false, err
	}
	if err := tenant.MarkCompleted(ctx, StepStorageIdentity); err != nil {
		return false, err
	}
	if err := SyncRuntime(ctx, tenant, false); err != nil {
		return false, err
	}

	return true, nil
}

// PruneStorageKeys deletes every key of the tenant's identity except the one
// stored on the tenant row, the PHP TenantProvisioner::pruneStorageKeys. It
// returns false when the tenant stores no keys.
func PruneStorageKeys(ctx context.Context, tenant *Tenant) (bool, error) {
	credentials := tenant.StorageCredentials()
	if credentials == nil {
		return false, nil
	}

	if identities, ok := optionalService[StorageIdentityProvisioner](ctx); ok {
		if err := identities.Prune(ctx, tenant.Slug, *credentials); err != nil {
			return false, err
		}
	}

	return true, nil
}

// stepWillSkip reports whether the step is skipped without running: the
// commerce step when the commerce provisioner is disabled, and the lti_keys
// and demo steps while the package that owns their command has not registered
// it. A skipped step is not recorded.
func stepWillSkip(ctx context.Context, step string) (bool, error) {
	switch step {
	case StepCommerceChannel:
		enabled, err := CommerceEnabled(ctx)
		if err != nil {
			return false, err
		}

		return !enabled, nil
	case StepLtiKeys:
		_, ok := TenantCommandsFrom(ctx).Lookup(ltiRotateKeysCommand)

		return !ok, nil
	case StepDemo:
		_, ok := TenantCommandsFrom(ctx).Lookup(seedDemoCommand)

		return !ok, nil
	}

	return false, nil
}

// runStep runs one provisioning step, the PHP TenantProvisioner::runStep. The
// steps that touch the tenant database wrap their work in Run so the queries
// land on the tenant's pool; the rest run on the platform context, where the
// tenant row lives.
func runStep(ctx context.Context, tenant *Tenant, step string, users int) error {
	switch step {
	case StepDatabase:
		database := laravel.ServicesOf[DatabaseProvisioner](ctx)

		return database.Ensure(ctx, tenant.DBName, tenant.DBUser, decrypted(tenant.DBPassword))

	case StepBucket:
		buckets := laravel.ServicesOf[BucketProvisioner](ctx)

		return buckets.Ensure(ctx, tenant.Bucket)

	case StepStorageIdentity:
		return storageIdentity(ctx, tenant)

	case StepEnv:
		domains := laravel.ServicesOf[DomainRegistry](ctx)
		values, err := EnvValues(ctx, *tenant)
		if err != nil {
			return err
		}

		return domains.Add(ctx, tenant.APIHost, values)

	case StepMigrate:
		return migrateTenant(ctx, tenant)

	case StepPassportKeys:
		return passportKeys(ctx, tenant)

	case StepPassportClient:
		name := tenant.Name + " Personal Access Client"

		return Run(ctx, *tenant, func(ctx context.Context) error {
			return createPersonalAccessClient(ctx, name)
		})

	case StepPermissions:
		sync, err := contracts.Use[contracts.PermissionsSync](ctx)
		if err != nil {
			return err
		}

		return Run(ctx, *tenant, func(ctx context.Context) error {
			return sync.SyncTenant(ctx)
		})

	case StepCommerceChannel:
		return commerceChannelStep(ctx, tenant)

	case StepLtiKeys:
		return runTenantCommand(ctx, tenant, ltiRotateKeysCommand, []string{"--init"})

	case StepDemo:
		args, err := demoArgs(ctx, tenant, users)
		if err != nil {
			return err
		}

		return runTenantCommand(ctx, tenant, seedDemoCommand, args)
	}

	return fmt.Errorf("tenancy: unknown provisioning step %q", step)
}

// migrateTenant runs the application's migrations against the tenant's
// database. The framework's migrate command only serves config-declared
// connections, so the step drives db.Migrator directly on the tenant-bound
// context (port/packages/tenancy/deviations.md).
func migrateTenant(ctx context.Context, tenant *Tenant) error {
	if tenantMigrations == nil {
		return errors.New("tenancy: the application's migrations are not set; bootstrap.Options must call SetTenantMigrations")
	}

	return Run(ctx, *tenant, func(ctx context.Context) error {
		_, err := db.Migrator{DB: db.From(ctx), Migrations: tenantMigrations}.Migrate(ctx)

		return err
	})
}

// runTenantCommand runs the command registered under name for the tenant. It
// answers an error when the command is not registered, which stepSkipped
// normally rules out before the step runs.
func runTenantCommand(ctx context.Context, tenant *Tenant, name string, args []string) error {
	run, ok := TenantCommandsFrom(ctx).Lookup(name)
	if !ok {
		return fmt.Errorf("tenancy: the %s command is not registered", name)
	}

	return Run(ctx, *tenant, func(ctx context.Context) error {
		return run(ctx, args)
	})
}

// demoArgs builds the ulams:tenant:seed-demo arguments, the PHP
// TenantProvisioner::runStep demo case: the user count, the display name, the
// optional theme and accent, the front URL and the email domain.
func demoArgs(ctx context.Context, tenant *Tenant, users int) ([]string, error) {
	frontURL, err := tenant.FrontURL(ctx)
	if err != nil {
		return nil, err
	}

	args := []string{
		"--users=" + strconv.Itoa(max(0, users)),
		"--name=" + tenant.Name,
	}
	if tenant.Theme != nil && *tenant.Theme != "" {
		args = append(args, "--theme="+*tenant.Theme)
	}
	if tenant.Accent != nil && *tenant.Accent != "" {
		args = append(args, "--accent="+*tenant.Accent)
	}
	args = append(args,
		"--front-url="+frontURL,
		"--email-domain="+EmailDomain(ctx, *tenant),
	)

	return args, nil
}

// commerceChannelStep is the commerce_channel provisioning step: the channel,
// then the env file again, which now carries its code and secret, the PHP
// TenantProvisioner::commerceChannelStep.
func commerceChannelStep(ctx context.Context, tenant *Tenant) error {
	if _, err := commerceChannel(ctx, tenant); err != nil {
		return err
	}

	domains := laravel.ServicesOf[DomainRegistry](ctx)
	values, err := EnvValues(ctx, *tenant)
	if err != nil {
		return err
	}

	return domains.Add(ctx, tenant.APIHost, values)
}

// commerceChannel creates or repairs the tenant's channel and records it on
// the tenant row, the PHP TenantProvisioner::commerceChannel. The webhook
// secret is made once ('whsec_' plus 32 random bytes in hex) and kept, so
// running this again never changes a working secret. It returns the channel
// code.
func commerceChannel(ctx context.Context, tenant *Tenant) (string, error) {
	commerce, ok := commerceProvisioner(ctx)
	if !ok {
		return "", errors.New("tenancy: no commerce channel provisioner is installed")
	}

	if tenant.CommerceWebhookSecret == nil || tenant.CommerceWebhookSecret.Value == "" {
		secret := "whsec_" + hex.EncodeToString(randomBytes(32))
		tenant.CommerceWebhookSecret = &crypt.Encrypted[string]{Value: secret}
		if err := model.Save(ctx, tenant); err != nil {
			return "", err
		}
	}

	origin, err := Origin(ctx, tenant.APIHost)
	if err != nil {
		return "", err
	}
	webhookURL := origin + "/api/commerce/webhooks/sylius"

	channel, err := commerce.Ensure(ctx, tenant.Slug, webhookURL, tenant.CommerceWebhookSecret.Value)
	if err != nil {
		return "", err
	}

	tenant.CommerceChannel = &channel
	if err := model.Save(ctx, tenant); err != nil {
		return "", err
	}

	return channel, nil
}

// disableCommerceChannel takes the tenant's channel off sale, best effort: a
// provider that is down must not stop a tenant from being deleted, and the
// channel can be disabled by hand, the PHP
// TenantProvisioner::disableCommerceChannel.
func disableCommerceChannel(ctx context.Context, tenant *Tenant) error {
	if tenant.CommerceChannel == nil || *tenant.CommerceChannel == "" {
		return nil
	}

	commerce, ok := commerceProvisioner(ctx)
	if !ok {
		return nil
	}

	enabled, err := commerce.Enabled(ctx)
	if err != nil {
		return err
	}
	if !enabled {
		return nil
	}

	// best effort: the PHP logs a warning and moves on
	_ = commerce.Disable(ctx, tenant.Slug)

	return nil
}

// storageIdentity gives the tenant its own object-store key pair, limited to
// its bucket, and keeps an encrypted copy on the tenant row, the PHP
// TenantProvisioner::storageIdentity. With no identity driver installed the
// tenant keeps using the platform keys.
func storageIdentity(ctx context.Context, tenant *Tenant) error {
	identities, ok := optionalService[StorageIdentityProvisioner](ctx)
	if !ok {
		return nil
	}

	credentials, err := identities.Ensure(ctx, tenant.Slug, tenant.Bucket, tenant.StorageCredentials())
	if err != nil {
		return err
	}

	return saveStorageCredentials(ctx, tenant, credentials)
}

// saveStorageCredentials stores an issued key pair on the tenant row, the PHP
// TenantProvisioner::saveStorageCredentials. A nil pair leaves the row alone.
func saveStorageCredentials(ctx context.Context, tenant *Tenant, credentials *StorageCredentials) error {
	if credentials == nil {
		return nil
	}

	tenant.StorageKey = &crypt.Encrypted[string]{Value: credentials.AccessKey}
	tenant.StorageSecret = &crypt.Encrypted[string]{Value: credentials.Secret()}

	return model.Save(ctx, tenant)
}

// passportKeys generates the tenant's own Passport key pair — tokens of one
// tenant are rejected by every other — or restores the pair already stored on
// the tenant row, and keeps an encrypted copy so it can be restored, the PHP
// TenantProvisioner::passportKeys.
//
// The PHP runs `passport:keys --force` and reads the files back; the passport
// package does not expose key-pair generation, so the step generates the RSA
// pair itself (port/packages/tenancy/deviations.md).
func passportKeys(ctx context.Context, tenant *Tenant) error {
	domains := laravel.ServicesOf[DomainRegistry](ctx)

	restored, err := restorePassportKeys(ctx, tenant, domains)
	if err != nil {
		return err
	}
	if restored {
		return nil
	}

	directory, err := domains.StoragePath(ctx, tenant.APIHost)
	if err != nil {
		return err
	}

	privatePEM, publicPEM, err := generatePassportKeys()
	if err != nil {
		return err
	}

	if err := os.MkdirAll(directory, 0o777); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(directory, PassportPrivateKeyFile), []byte(privatePEM), 0o600); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(directory, PassportPublicKeyFile), []byte(publicPEM), 0o640); err != nil {
		return err
	}
	if err := ApplyPassportKeyPermissions(directory); err != nil {
		return err
	}

	tenant.PassportPrivateKey = &crypt.Encrypted[string]{Value: privatePEM}
	tenant.PassportPublicKey = &crypt.Encrypted[string]{Value: publicPEM}

	return model.Save(ctx, tenant)
}

// restorePassportKeys writes the key pair stored on the tenant row back into
// the tenant's storage directory when the files are missing or differ, the
// PHP TenantProvisioner::restorePassportKeys. It returns false when the tenant
// stores no pair.
func restorePassportKeys(ctx context.Context, tenant *Tenant, domains DomainRegistry) (bool, error) {
	if tenant.PassportPrivateKey == nil || tenant.PassportPublicKey == nil {
		return false, nil
	}

	directory, err := domains.StoragePath(ctx, tenant.APIHost)
	if err != nil {
		return false, err
	}

	if err := os.MkdirAll(directory, 0o777); err != nil {
		return false, err
	}

	for _, key := range []struct{ file, contents string }{
		{PassportPrivateKeyFile, tenant.PassportPrivateKey.Value},
		{PassportPublicKeyFile, tenant.PassportPublicKey.Value},
	} {
		path := filepath.Join(directory, key.file)
		if existing, err := os.ReadFile(path); err != nil || string(existing) != key.contents {
			if err := os.WriteFile(path, []byte(key.contents), 0o600); err != nil {
				return false, err
			}
		}
	}

	if err := ApplyPassportKeyPermissions(directory); err != nil {
		return false, err
	}

	return true, nil
}

// generatePassportKeys generates an RSA 2048 key pair and encodes it the way
// Passport 13 stores it: the private key as a PKCS#1 PEM ("RSA PRIVATE KEY",
// which jwt.ParseRSAPrivateKeyFromPEM reads) and the public key as a Subject
// PublicKeyInfo PEM ("PUBLIC KEY").
func generatePassportKeys() (privatePEM, publicPEM string, err error) {
	privateKey, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		return "", "", fmt.Errorf("tenancy: generating the passport key pair: %w", err)
	}

	privatePEM = string(pem.EncodeToMemory(&pem.Block{
		Type:  "RSA PRIVATE KEY",
		Bytes: x509.MarshalPKCS1PrivateKey(privateKey),
	}))

	der, err := x509.MarshalPKIXPublicKey(&privateKey.PublicKey)
	if err != nil {
		return "", "", fmt.Errorf("tenancy: encoding the passport public key: %w", err)
	}
	publicPEM = string(pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: der}))

	return privatePEM, publicPEM, nil
}

// oauthClient is the tenancy package's view of the tenant database's
// oauth_clients table: the personal access client the passport_client step
// creates. It mirrors passport.Client, which tenancy cannot import because the
// passport package imports tenancy, so the step inserts the row through this
// local model (port/packages/tenancy/deviations.md). The id is a UUID; the
// step generates a version 7 UUID for it.
type oauthClient struct {
	model.Model

	ID           uuid.UUID `json:"id" db:"id"`
	OwnerType    *string   `json:"owner_type" db:"owner_type"`
	OwnerID      *int64    `json:"owner_id" db:"owner_id"`
	Name         string    `json:"name" db:"name"`
	Secret       *string   `json:"secret" db:"secret"`
	Provider     *string   `json:"provider" db:"provider"`
	RedirectURIs string    `json:"redirect_uris" db:"redirect_uris"`
	GrantTypes   string    `json:"grant_types" db:"grant_types"`
	Revoked      bool      `json:"revoked" db:"revoked"`
	CreatedAt    time.Time `json:"created_at" db:"created_at"`
	UpdatedAt    time.Time `json:"updated_at" db:"updated_at"`
}

// TableName is the PHP table name; the convention would infer "clients".
func (oauthClient) TableName() string { return "oauth_clients" }

// createPersonalAccessClient inserts the tenant's personal access client, the
// row `php artisan passport:client --personal` creates: a confidential client
// bound to the users provider whose grant types carry personal_access, the
// client passport.Issue issues tokens for.
func createPersonalAccessClient(ctx context.Context, name string) error {
	secret, err := hash.Make(ctx, strRandom(40))
	if err != nil {
		return fmt.Errorf("tenancy: hashing the personal access client secret: %w", err)
	}

	clientID, err := uuid.NewV7()
	if err != nil {
		return fmt.Errorf("tenancy: generating the personal access client id: %w", err)
	}

	provider := "users"
	row := oauthClient{
		ID:           clientID,
		Name:         name,
		Secret:       &secret,
		Provider:     &provider,
		RedirectURIs: "[]",
		GrantTypes:   `["personal_access","refresh_token"]`,
	}

	return model.Create(ctx, &row)
}

// commerceProvisioner returns the commerce channel provisioner the application
// registered, reporting whether one is installed. With none, the PHP null
// provisioner answers Enabled false, so a missing provider reads as disabled.
func commerceProvisioner(ctx context.Context) (contracts.CommerceChannelProvisioner, bool) {
	if commerce, err := contracts.Use[contracts.CommerceChannelProvisioner](ctx); err == nil {
		return commerce, true
	}

	// No package provided the contract: fall back to the null provisioner
	// the tenancy package registers as a service, the PHP container's
	// default binding. A provider that Provides the contract always wins,
	// the way the PHP container's last binding does.
	return optionalService[contracts.CommerceChannelProvisioner](ctx)
}

// optionalService returns the service of type T ctx's application installed,
// reporting whether it is there. laravel.ServicesOf panics when the service is
// missing; the provisioner treats a missing optional service — the storage
// identity driver, the H5P exporter — as "not configured", the way the PHP
// constructor's null defaults do.
func optionalService[T any](ctx context.Context) (service T, found bool) {
	defer func() {
		if recover() != nil {
			var zero T
			service, found = zero, false
		}
	}()

	service = laravel.ServicesOf[T](ctx)
	found = true

	return
}