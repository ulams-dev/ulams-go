package tenancy_test

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	laravel "go.laravel.com"
	"go.laravel.com/config"
	"go.laravel.com/crypt"
	"go.laravel.com/laraveltest"
	"go.laravel.com/model"

	"app/contracts"
	"app/tenancy"
	"app/tests"
)

// The fakes below follow the PHP tests/Mocks fakes: FakeTenantCommandRunner,
// FakeStorageIdentityProvisioner and FakeCommerceChannelProvisioner record
// calls and fail on demand instead of doing the real work.

// fakeDatabase records the database provisioner calls.
type fakeDatabase struct {
	ensures []string
	drops   []string
	failOn  string
}

func (f *fakeDatabase) Ensure(ctx context.Context, database, user, password string) error {
	f.ensures = append(f.ensures, database+":"+user+":"+password)
	if f.failOn == "Ensure" {
		return errors.New("database ensure exploded")
	}

	return nil
}

func (f *fakeDatabase) Drop(ctx context.Context, database, user string) error {
	f.drops = append(f.drops, database+":"+user)
	if f.failOn == "Drop" {
		return errors.New("database drop exploded")
	}

	return nil
}

// fakeBucket records the bucket provisioner calls.
type fakeBucket struct {
	ensured []string
	deleted []string
	failOn  string
}

func (f *fakeBucket) Ensure(ctx context.Context, bucket string) error {
	f.ensured = append(f.ensured, bucket)
	if f.failOn == "Ensure" {
		return errors.New("bucket ensure exploded")
	}

	return nil
}

func (f *fakeBucket) Delete(ctx context.Context, bucket string) error {
	f.deleted = append(f.deleted, bucket)
	if f.failOn == "Delete" {
		return errors.New("bucket delete exploded")
	}

	return nil
}

// fakeDomain records the domain registry calls and answers a storage directory
// beneath a base directory the test controls.
type fakeDomain struct {
	adds    []string
	removes []string
	base    string
}

func (f *fakeDomain) Add(ctx context.Context, host string, values map[string]string) error {
	f.adds = append(f.adds, host)

	return nil
}

func (f *fakeDomain) Remove(ctx context.Context, host string) error {
	f.removes = append(f.removes, host)

	return nil
}

func (f *fakeDomain) IsRegistered(ctx context.Context, host string) (bool, error) {
	return slices.Contains(f.adds, host), nil
}

func (f *fakeDomain) StoragePath(ctx context.Context, host string) (string, error) {
	return filepath.Join(f.base, host), nil
}

// fakeIdentities is an object store's identity API in memory: one identity per
// slug, the PHP FakeStorageIdentityProvisioner.
type fakeIdentities struct {
	keys    map[string][]string
	counter int
	log     []string
	failOn  string
}

func (f *fakeIdentities) Ensure(ctx context.Context, slug, bucket string, current *tenancy.StorageCredentials) (*tenancy.StorageCredentials, error) {
	f.log = append(f.log, "ensure:"+slug)
	if f.failOn == "Ensure" {
		return nil, errors.New("identity ensure exploded")
	}
	if current != nil && slices.Contains(f.keys[slug], current.AccessKey) {
		return current, nil
	}

	issued := f.issue(slug)
	f.keys[slug] = []string{issued.AccessKey}

	return &issued, nil
}

func (f *fakeIdentities) Rotate(ctx context.Context, slug, bucket string) (*tenancy.StorageCredentials, error) {
	f.log = append(f.log, "rotate:"+slug)
	if f.failOn == "Rotate" {
		return nil, errors.New("identity rotate exploded")
	}

	issued := f.issue(slug)

	return &issued, nil
}

func (f *fakeIdentities) Prune(ctx context.Context, slug string, keep tenancy.StorageCredentials) error {
	f.log = append(f.log, "prune:"+slug)
	kept := []string{}
	if slices.Contains(f.keys[slug], keep.AccessKey) {
		kept = append(kept, keep.AccessKey)
	}
	f.keys[slug] = kept

	return nil
}

func (f *fakeIdentities) Revoke(ctx context.Context, slug string) error {
	f.log = append(f.log, "revoke:"+slug)
	delete(f.keys, slug)

	return nil
}

func (f *fakeIdentities) issue(slug string) tenancy.StorageCredentials {
	f.counter++
	credentials := tenancy.NewStorageCredentials(
		fmt.Sprintf("AKIA%s%d", slug, f.counter),
		fmt.Sprintf("secret-%s-%d-%s", slug, f.counter, strings.Repeat("x", 20)),
	)
	f.keys[slug] = append(f.keys[slug], credentials.AccessKey)

	return credentials
}

// fakeChannel is one recorded channel of the fake commerce provider.
type fakeChannel struct {
	url    string
	secret string
	calls  int
}

// fakeCommerce is an in-memory commerce provider with channels, the PHP
// FakeCommerceChannelProvisioner.
type fakeCommerce struct {
	on           bool
	fail         string
	disableFails bool
	channels     map[string]fakeChannel
	disabled     []string
}

func (f *fakeCommerce) Enabled(ctx context.Context) (bool, error) {
	return f.on, nil
}

func (f *fakeCommerce) Ensure(ctx context.Context, tenantSlug, webhookURL, webhookSecret string) (string, error) {
	if f.fail != "" {
		return "", errors.New(f.fail)
	}

	channel := f.channels[tenantSlug]
	channel.url = webhookURL
	channel.secret = webhookSecret
	channel.calls++
	f.channels[tenantSlug] = channel

	return tenantSlug, nil
}

func (f *fakeCommerce) Disable(ctx context.Context, tenantSlug string) error {
	if f.disableFails {
		return errors.New("Sylius is down")
	}

	f.disabled = append(f.disabled, tenantSlug)

	return nil
}

// fakePackage installs the fakes as the application's services and contract
// providers, following port/CONTRACTS.md "How a test supplies a fake". The
// tenancy contracts go through app.Services (the provisioner reads them with
// laravel.ServicesOf); the commerce provider goes through contracts.Provide.
type fakePackage struct {
	database   tenancy.DatabaseProvisioner
	buckets    tenancy.BucketProvisioner
	domains    tenancy.DomainRegistry
	identities tenancy.StorageIdentityProvisioner
	commerce   contracts.CommerceChannelProvisioner
	commands   map[string]tenancy.TenantCommand
}

func (p fakePackage) Register(app *laravel.Registrar) error {
	if p.database != nil {
		app.Services(p.database)
	}
	if p.buckets != nil {
		app.Services(p.buckets)
	}
	if p.domains != nil {
		app.Services(p.domains)
	}
	if p.identities != nil {
		app.Services(p.identities)
	}
	if p.commerce != nil {
		contracts.Provide[contracts.CommerceChannelProvisioner](app, p.commerce)
	}
	for name, run := range p.commands {
		laravel.Builder[tenancy.TenantCommands](app).Register(name, run)
	}

	return nil
}

// newFakeClient builds the test application with the fakes installed, plus
// any extra test options the caller passes. The fake package goes first: the
// tenancy package registers its real implementations as services in its own
// Register, and laravel.ServicesOf answers the first registered service of a
// type, so a fake only wins when it registers before the package under test.
func newFakeClient(t *testing.T, fp fakePackage, with ...laraveltest.Option) *laraveltest.Client {
	t.Helper()

	return tests.New(t, append([]laraveltest.Option{
		laraveltest.OptionFunc(func(_ testing.TB, options *laravel.Options) {
			options.Packages = append([]laravel.Package{fp}, options.Packages...)
		}),
	}, with...)...)
}

// tenantDBConfig answers the database name, user and password of the test
// database, which doubles as the tenant database: it is migrated, so the
// migrate step is a no-op and the passport and permissions steps have their
// tables.
func tenantDBConfig(t *testing.T, ctx context.Context) (string, string, *crypt.Encrypted[string]) {
	t.Helper()

	raw := config.From(ctx).Database.URL
	if raw == "" {
		t.Fatal("the test application has no database URL")
	}
	u, err := url.Parse(raw)
	if err != nil {
		t.Fatalf("parsing the test database URL: %v", err)
	}

	dbName := strings.TrimPrefix(u.Path, "/")
	dbUser := "postgres"
	// The test database trusts its host (POSTGRES_HOST_AUTH_METHOD=trust), so
	// the pool connects with any password; the column is NOT NULL, so answer a
	// non-nil one.
	dbPassword := &crypt.Encrypted[string]{Value: "db-secret"}
	if u.User != nil {
		dbUser = u.User.Username()
		if password, ok := u.User.Password(); ok {
			dbPassword = &crypt.Encrypted[string]{Value: password}
		}
	}

	return dbName, dbUser, dbPassword
}

// createProvisionTenant writes a tenant row in the provisioning state whose
// database is the test database, so the migrate, passport and permissions
// steps run against a real, migrated database.
func createProvisionTenant(t *testing.T, ctx context.Context, slug string) tenancy.Tenant {
	t.Helper()

	dbName, dbUser, dbPassword := tenantDBConfig(t, ctx)
	tenant := tenancy.Tenant{
		Slug:        slug,
		Name:        slug,
		APIHost:     slug + ".test",
		FrontHost:   slug + ".app.test",
		AdminHost:   slug + ".admin.test",
		DBName:      dbName,
		DBUser:      dbUser,
		DBPassword:  dbPassword,
		AppKey:      &crypt.Encrypted[string]{Value: "base64:AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA="},
		Bucket:      "ulams-" + slug,
		RedisPrefix: "ulams_" + slug + "_",
		Status:      tenancy.StatusProvisioning,
	}
	if err := model.Create(ctx, &tenant); err != nil {
		t.Fatalf("creating the %s tenant: %v", slug, err)
	}

	return tenant
}

// TestProvisionRunsTheStepsInOrder covers the PHP provision happy path: every
// unfinished step runs in order, is reported running then done, is recorded on
// the tenant row, and the tenant ends active.
func TestProvisionRunsTheStepsInOrder(t *testing.T) {
	domains := &fakeDomain{base: t.TempDir()}
	database := &fakeDatabase{}
	buckets := &fakeBucket{}
	identities := &fakeIdentities{keys: map[string][]string{}}
	commerce := &fakeCommerce{on: true, channels: map[string]fakeChannel{}}

	client := newFakeClient(t, fakePackage{
		database:   database,
		buckets:    buckets,
		domains:    domains,
		identities: identities,
		commerce:   commerce,
		commands: map[string]tenancy.TenantCommand{
			"ulams:lti:rotate-keys":  func(ctx context.Context, args []string) error { return nil },
			"ulams:tenant:seed-demo": func(ctx context.Context, args []string) error { return nil },
		},
	})
	ctx := client.Context()
	tenant := createProvisionTenant(t, ctx, "order")

	var events []string
	err := tenancy.Provision(ctx, &tenant, 5, func(step, state string) {
		events = append(events, step+":"+state)
	})
	if err != nil {
		t.Fatalf("provisioning the tenant: %v", err)
	}

	var want []string
	for _, step := range tenancy.Steps {
		want = append(want, step+":running", step+":done")
	}
	if !slices.Equal(events, want) {
		t.Errorf("the report events are\n%v\nwant\n%v", events, want)
	}

	if tenant.Status != tenancy.StatusActive {
		t.Errorf("the tenant status is %q, want active", tenant.Status)
	}
	for _, step := range tenancy.Steps {
		if !tenant.HasCompleted(step) {
			t.Errorf("the step %q is not recorded", step)
		}
	}

	if len(database.ensures) != 1 {
		t.Errorf("the database step ran %d times, want 1", len(database.ensures))
	}
	if len(buckets.ensured) != 1 {
		t.Errorf("the bucket step ran %d times, want 1", len(buckets.ensured))
	}
	if !slices.Contains(domains.adds, tenant.APIHost) {
		t.Errorf("the env step did not register the host: %v", domains.adds)
	}
}

// TestProvisionResumesAfterFailure covers the resume rule: the steps a failed
// run finished are reported skipped and not run again when it is run again.
func TestProvisionResumesAfterFailure(t *testing.T) {
	domains := &fakeDomain{base: t.TempDir()}
	database := &fakeDatabase{}
	buckets := &fakeBucket{failOn: "Ensure"}

	client := newFakeClient(t, fakePackage{
		database: database,
		buckets:  buckets,
		domains:  domains,
	})
	ctx := client.Context()
	tenant := createProvisionTenant(t, ctx, "resume")

	// The first run fails at the bucket step, after the database step is done.
	err := tenancy.Provision(ctx, &tenant, 5, nil)
	if err == nil {
		t.Fatal("the first run succeeded, want the bucket failure")
	}
	if !tenant.HasCompleted(tenancy.StepDatabase) {
		t.Fatal("the database step is not recorded after the first run")
	}

	// The second run skips the database step and runs the bucket step again.
	buckets.failOn = ""
	var events []string
	err = tenancy.Provision(ctx, &tenant, 5, func(step, state string) {
		events = append(events, step+":"+state)
	})
	if err != nil {
		t.Fatalf("the second run failed: %v", err)
	}

	if !slices.Contains(events, "database:skipped") {
		t.Errorf("the database step was not skipped on the resume: %v", events)
	}
	if slices.Contains(events, "database:running") {
		t.Errorf("the database step ran again on the resume: %v", events)
	}
}

// TestProvisionFailurePath covers the failure rule: the tenant is marked failed
// with last_error "[step] message" and the error is rethrown.
func TestProvisionFailurePath(t *testing.T) {
	client := newFakeClient(t, fakePackage{
		database: &fakeDatabase{failOn: "Ensure"},
		buckets:  &fakeBucket{},
		domains:  &fakeDomain{base: t.TempDir()},
	})
	ctx := client.Context()
	tenant := createProvisionTenant(t, ctx, "failing")

	err := tenancy.Provision(ctx, &tenant, 5, nil)
	if err == nil {
		t.Fatal("provisioning succeeded, want the database failure")
	}
	if err.Error() != "database ensure exploded" {
		t.Errorf("the rethrown error is %q", err.Error())
	}

	stored, err := model.Find[tenancy.Tenant](ctx, tenant.ID)
	if err != nil {
		t.Fatalf("reloading the tenant: %v", err)
	}
	if stored.Status != tenancy.StatusFailed {
		t.Errorf("the tenant status is %q, want failed", stored.Status)
	}
	if stored.LastError == nil || *stored.LastError != "[database] database ensure exploded" {
		t.Errorf("the last_error is %v, want [database] database ensure exploded", stored.LastError)
	}
}

// TestProvisionSkipsCommerceWithoutRecording covers the rule that the
// commerce step is skipped without recording when the commerce provisioner is
// disabled, so the first upgrade after commerce is switched on creates it.
func TestProvisionSkipsCommerceWithoutRecording(t *testing.T) {
	client := newFakeClient(t, fakePackage{
		database: &fakeDatabase{},
		buckets:  &fakeBucket{},
		domains:  &fakeDomain{base: t.TempDir()},
		// No commerce provider: CommerceEnabled answers false.
	})
	ctx := client.Context()
	tenant := createProvisionTenant(t, ctx, "nocommerce")

	// Mark every step but commerce done, so the run reaches the commerce step.
	for _, step := range tenancy.Steps {
		if step != tenancy.StepCommerceChannel {
			if err := tenant.MarkCompleted(ctx, step); err != nil {
				t.Fatalf("marking %s: %v", step, err)
			}
		}
	}

	var events []string
	err := tenancy.Provision(ctx, &tenant, 5, func(step, state string) {
		events = append(events, step+":"+state)
	})
	if err != nil {
		t.Fatalf("provisioning the tenant: %v", err)
	}

	if !slices.Contains(events, "commerce_channel:skipped") {
		t.Errorf("the commerce step was not skipped: %v", events)
	}
	if tenant.HasCompleted(tenancy.StepCommerceChannel) {
		t.Error("the commerce step was recorded, want it skipped without recording")
	}
	if tenant.Status != tenancy.StatusActive {
		t.Errorf("the tenant status is %q, want active", tenant.Status)
	}
}

// TestEnsureCommerceChannel covers the PHP ensureCommerceChannel: it creates
// the whsec_ webhook secret once, records the channel and the step, and points
// the provider's webhook at the tenant API.
func TestEnsureCommerceChannel(t *testing.T) {
	commerce := &fakeCommerce{on: true, channels: map[string]fakeChannel{}}
	client := newFakeClient(t, fakePackage{
		database: &fakeDatabase{},
		buckets:  &fakeBucket{},
		domains:  &fakeDomain{base: t.TempDir()},
		commerce: commerce,
	})
	ctx := client.Context()
	tenant := createProvisionTenant(t, ctx, "shop")

	channel, err := tenancy.EnsureCommerceChannel(ctx, &tenant)
	if err != nil {
		t.Fatalf("ensuring the commerce channel: %v", err)
	}

	if channel != "shop" {
		t.Errorf("the channel is %q, want shop", channel)
	}
	if tenant.CommerceWebhookSecret == nil || !strings.HasPrefix(tenant.CommerceWebhookSecret.Value, "whsec_") {
		t.Errorf("the webhook secret is %v, want a whsec_ secret", tenant.CommerceWebhookSecret)
	}
	if len(tenant.CommerceWebhookSecret.Value) != len("whsec_")+64 {
		t.Errorf("the webhook secret is %d characters, want %d", len(tenant.CommerceWebhookSecret.Value), len("whsec_")+64)
	}
	if tenant.CommerceChannel == nil || *tenant.CommerceChannel != "shop" {
		t.Errorf("the commerce channel is %v, want shop", tenant.CommerceChannel)
	}
	if !tenant.HasCompleted(tenancy.StepCommerceChannel) {
		t.Error("the commerce step is not recorded")
	}

	recorded, ok := commerce.channels["shop"]
	if !ok {
		t.Fatal("the commerce provider recorded no channel")
	}
	if !strings.HasPrefix(recorded.secret, "whsec_") {
		t.Errorf("the provider's webhook secret is %q, want a whsec_ secret", recorded.secret)
	}
	if !strings.HasSuffix(recorded.url, "/api/commerce/webhooks/sylius") {
		t.Errorf("the webhook URL is %q", recorded.url)
	}
}

// TestSyncRuntimeRebuilds covers the PHP syncRuntime: it rewrites the env file
// and restores the Passport keys for an already-provisioned tenant.
func TestSyncRuntimeRebuilds(t *testing.T) {
	domains := &fakeDomain{base: t.TempDir()}
	client := newFakeClient(t, fakePackage{
		database: &fakeDatabase{},
		buckets:  &fakeBucket{},
		domains:  domains,
	})
	ctx := client.Context()
	tenant := createProvisionTenant(t, ctx, "rebuild")

	if err := tenant.MarkCompleted(ctx, tenancy.StepEnv); err != nil {
		t.Fatalf("marking the env step: %v", err)
	}
	tenant.PassportPrivateKey = &crypt.Encrypted[string]{Value: "PRIVATE"}
	tenant.PassportPublicKey = &crypt.Encrypted[string]{Value: "PUBLIC"}
	if err := model.Save(ctx, &tenant); err != nil {
		t.Fatalf("saving the tenant: %v", err)
	}

	if err := tenancy.SyncRuntime(ctx, &tenant, false); err != nil {
		t.Fatalf("syncing the runtime: %v", err)
	}

	if !slices.Contains(domains.adds, tenant.APIHost) {
		t.Errorf("the env file was not rewritten: %v", domains.adds)
	}

	// The Passport keys are restored into the tenant's storage directory.
	directory := filepath.Join(domains.base, tenant.APIHost)
	private, err := os.ReadFile(filepath.Join(directory, tenancy.PassportPrivateKeyFile))
	if err != nil {
		t.Fatalf("reading the restored private key: %v", err)
	}
	if string(private) != "PRIVATE" {
		t.Errorf("the restored private key is %q, want PRIVATE", private)
	}
}

// TestSyncRuntimeSkipsWithoutEnv covers the guard: syncRuntime does nothing
// while the env step is not done.
func TestSyncRuntimeSkipsWithoutEnv(t *testing.T) {
	domains := &fakeDomain{base: t.TempDir()}
	client := newFakeClient(t, fakePackage{
		database: &fakeDatabase{},
		buckets:  &fakeBucket{},
		domains:  domains,
	})
	ctx := client.Context()
	tenant := createProvisionTenant(t, ctx, "noenv")

	if err := tenancy.SyncRuntime(ctx, &tenant, false); err != nil {
		t.Fatalf("syncing the runtime: %v", err)
	}
	if len(domains.adds) != 0 {
		t.Errorf("the env file was rewritten without the env step: %v", domains.adds)
	}
}

// TestDeprovisionOrder covers the PHP deprovision: the commerce channel is
// disabled first, then the database is dropped, the identity revoked, the
// bucket deleted and the env file removed, reported in that order.
func TestDeprovisionOrder(t *testing.T) {
	domains := &fakeDomain{base: t.TempDir()}
	database := &fakeDatabase{}
	buckets := &fakeBucket{}
	identities := &fakeIdentities{keys: map[string][]string{}}
	commerce := &fakeCommerce{on: true, channels: map[string]fakeChannel{}}

	client := newFakeClient(t, fakePackage{
		database:   database,
		buckets:    buckets,
		domains:    domains,
		identities: identities,
		commerce:   commerce,
	})
	ctx := client.Context()
	tenant := createProvisionTenant(t, ctx, "doomed")
	tenant.CommerceChannel = strPtr("doomed")
	if err := model.Save(ctx, &tenant); err != nil {
		t.Fatalf("saving the tenant: %v", err)
	}

	var events []string
	err := tenancy.Deprovision(ctx, &tenant, func(step string) {
		events = append(events, step)
	})
	if err != nil {
		t.Fatalf("deprovisioning the tenant: %v", err)
	}

	want := []string{tenancy.StepDatabase, tenancy.StepBucket, tenancy.StepEnv}
	if !slices.Equal(events, want) {
		t.Errorf("the deprovision steps are %v, want %v", events, want)
	}

	if !slices.Contains(commerce.disabled, "doomed") {
		t.Errorf("the commerce channel was not disabled: %v", commerce.disabled)
	}
	if len(database.drops) != 1 {
		t.Errorf("the database was dropped %d times, want 1", len(database.drops))
	}
	if !slices.Contains(identities.log, "revoke:doomed") {
		t.Errorf("the storage identity was not revoked: %v", identities.log)
	}
	if len(buckets.deleted) != 1 {
		t.Errorf("the bucket was deleted %d times, want 1", len(buckets.deleted))
	}
	if !slices.Contains(domains.removes, tenant.APIHost) {
		t.Errorf("the env file was not removed: %v", domains.removes)
	}
}

// TestRotateStorageKey covers the PHP rotateStorageKey: with no stored
// credentials it ensures an identity, stores the key and records the step.
func TestRotateStorageKey(t *testing.T) {
	domains := &fakeDomain{base: t.TempDir()}
	identities := &fakeIdentities{keys: map[string][]string{}}
	client := newFakeClient(t, fakePackage{
		database:   &fakeDatabase{},
		buckets:    &fakeBucket{},
		domains:    domains,
		identities: identities,
	})
	ctx := client.Context()
	tenant := createProvisionTenant(t, ctx, "rotate")

	rotated, err := tenancy.RotateStorageKey(ctx, &tenant)
	if err != nil {
		t.Fatalf("rotating the storage key: %v", err)
	}
	if !rotated {
		t.Fatal("RotateStorageKey answered false, want true")
	}
	if tenant.StorageKey == nil || !strings.HasPrefix(tenant.StorageKey.Value, "AKIA") {
		t.Errorf("the storage key is %v, want an issued key", tenant.StorageKey)
	}
	if !tenant.HasCompleted(tenancy.StepStorageIdentity) {
		t.Error("the storage_identity step is not recorded")
	}
}

// TestPruneStorageKeys covers the PHP pruneStorageKeys: it answers false with
// no stored credentials and prunes the identity's keys otherwise.
func TestPruneStorageKeys(t *testing.T) {
	identities := &fakeIdentities{keys: map[string][]string{}}
	client := newFakeClient(t, fakePackage{
		database:   &fakeDatabase{},
		buckets:    &fakeBucket{},
		domains:    &fakeDomain{base: t.TempDir()},
		identities: identities,
	})
	ctx := client.Context()
	tenant := createProvisionTenant(t, ctx, "prune")

	pruned, err := tenancy.PruneStorageKeys(ctx, &tenant)
	if err != nil {
		t.Fatalf("pruning the storage keys: %v", err)
	}
	if pruned {
		t.Error("PruneStorageKeys answered true with no stored credentials, want false")
	}

	// Store a key pair, then prune keeps only it.
	credentials := tenancy.NewStorageCredentials("AKIAkeep", "secret")
	tenant.StorageKey = &crypt.Encrypted[string]{Value: credentials.AccessKey}
	tenant.StorageSecret = &crypt.Encrypted[string]{Value: credentials.Secret()}
	identities.keys["prune"] = []string{"AKIAkeep", "AKIAold"}

	pruned, err = tenancy.PruneStorageKeys(ctx, &tenant)
	if err != nil {
		t.Fatalf("pruning the storage keys: %v", err)
	}
	if !pruned {
		t.Error("PruneStorageKeys answered false with stored credentials, want true")
	}
	if !slices.Contains(identities.log, "prune:prune") {
		t.Errorf("the identity was not pruned: %v", identities.log)
	}
}