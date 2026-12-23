package tenancy_test

// The Go port of tests/Feature/CreateTenantCommandTest.php: the
// ulams:tenant:create command driven through client.Command, with the
// provisioner fakes of the provisioner tests and recording tenant commands.
// The sync-env, set-env, delete and list tests belong to task 101112.

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"go.laravel.com/console"
	"go.laravel.com/laraveltest"
	"go.laravel.com/model"

	"app/tenancy"
)

// recordingDomain records the env values the command writes and answers a
// storage directory beneath a base directory the test controls, the PHP test's
// domains mock with its storagePath answer.
type recordingDomain struct {
	adds []recordingDomainAdd
	base string
}

// recordingDomainAdd is one recorded env write.
type recordingDomainAdd struct {
	host   string
	values map[string]string
}

func (f *recordingDomain) Add(ctx context.Context, host string, values map[string]string) error {
	f.adds = append(f.adds, recordingDomainAdd{host: host, values: values})

	return nil
}

func (*recordingDomain) Remove(ctx context.Context, host string) error { return nil }

func (*recordingDomain) IsRegistered(ctx context.Context, host string) (bool, error) {
	return false, nil
}

func (f *recordingDomain) StoragePath(ctx context.Context, host string) (string, error) {
	return filepath.Join(f.base, host), nil
}

// commandCall is one recorded tenant command call.
type commandCall struct {
	name string
	args []string
}

// commandRecorder records the tenant commands the provisioning steps run and
// can fail one of them, the PHP FakeTenantCommandRunner with its failOn map.
type commandRecorder struct {
	calls  []commandCall
	failOn string
}

// command answers the TenantCommand that records the call and fails on demand.
func (r *commandRecorder) command(name string) tenancy.TenantCommand {
	return func(ctx context.Context, args []string) error {
		r.calls = append(r.calls, commandCall{name: name, args: args})
		if r.failOn == name {
			return errors.New(name + " exploded")
		}

		return nil
	}
}

// names answers the recorded command names, in order.
func (r *commandRecorder) names() []string {
	var names []string
	for _, call := range r.calls {
		names = append(names, call.name)
	}

	return names
}

// createDatabase records the database step calls and creates the tenant's
// role and database through the real Postgres provisioner, so the native
// migrate step has a database to run against. The PHP test's database mock
// records the call; the Go migrate step is native and needs the role and
// database the database step creates (port/packages/tenancy/deviations.md).
type createDatabase struct {
	inner   tenancy.DatabaseProvisioner
	ensures []string
}

func (f *createDatabase) Ensure(ctx context.Context, database, user, password string) error {
	f.ensures = append(f.ensures, database+":"+user+":"+password)

	return f.inner.Ensure(ctx, database, user, password)
}

func (f *createDatabase) Drop(ctx context.Context, database, user string) error {
	return f.inner.Drop(ctx, database, user)
}

// createFakes holds the provisioner fakes the create-command tests install.
type createFakes struct {
	database   *createDatabase
	buckets    *fakeBucket
	domains    *recordingDomain
	identities *fakeIdentities
	commands   *commandRecorder
	commerce   *fakeCommerce
}

// newCreateClient builds the test application with the provisioner fakes and
// recording tenant commands installed, the PHP test's setUp. The lti and demo
// commands are registered so their provisioning steps run and are recorded,
// the way the PHP test binds its FakeTenantCommandRunner. The database step
// runs the real Postgres provisioner (adminEnv points its admin connection at
// the test PostgreSQL) so the native migrate step has a database. Extra test
// options (deadRedisEnv and the like) are appended after adminEnv.
func newCreateClient(t *testing.T, with ...laraveltest.Option) (*laraveltest.Client, *createFakes) {
	t.Helper()

	fakes := &createFakes{
		database: &createDatabase{
			inner: tenancy.SelectDatabaseProvisioner("admin", "pgsql_admin", "", nil),
		},
		buckets:    &fakeBucket{},
		domains:    &recordingDomain{base: t.TempDir()},
		identities: &fakeIdentities{keys: map[string][]string{}},
		commands:   &commandRecorder{},
		// The commerce provider starts disabled, the PHP null provisioner, so
		// the create tests that do not care about commerce keep their steps;
		// the commerce tests switch it on (task 101114).
		commerce: &fakeCommerce{on: false, channels: map[string]fakeChannel{}},
	}
	client := newFakeClient(t, fakePackage{
		database:   fakes.database,
		buckets:    fakes.buckets,
		domains:    fakes.domains,
		identities: fakes.identities,
		commerce:   fakes.commerce,
		commands: map[string]tenancy.TenantCommand{
			"ulams:lti:rotate-keys":  fakes.commands.command("ulams:lti:rotate-keys"),
			"ulams:tenant:seed-demo": fakes.commands.command("ulams:tenant:seed-demo"),
		},
	}, append([]laraveltest.Option{adminEnv()}, with...)...)

	return client, fakes
}

// createTenantRow answers the tenant row of slug.
func createTenantRow(t *testing.T, ctx context.Context, slug string) tenancy.Tenant {
	t.Helper()

	tenant, err := model.Query[tenancy.Tenant]().WhereEq("slug", slug).First(ctx)
	if err != nil {
		t.Fatalf("the %s tenant row: %v", slug, err)
	}

	return tenant
}

// TestCreateProvisionsEveryStepInOrder covers the PHP happy path: every step
// runs in order against the fakes, the env file carries the tenant's values,
// the demo command receives the tenant's settings, and the tenant row ends
// active with every step recorded.
func TestCreateProvisionsEveryStepInOrder(t *testing.T) {
	client, fakes := newCreateClient(t)

	client.Command("ulams:tenant:create acme --name='Acme Academy' --theme=coffee --accent=#C2552D --users=3").
		AssertSuccessful()

	ctx := boundedContext(t, client.Context())

	// the database step ran once with the tenant's own credentials and a
	// 40-character generated password
	if len(fakes.database.ensures) != 1 {
		t.Fatalf("the database step ran %d times, want 1", len(fakes.database.ensures))
	}
	parts := strings.SplitN(fakes.database.ensures[0], ":", 3)
	if len(parts) != 3 || parts[0] != "ulams_acme" || parts[1] != "ulams_acme" || len(parts[2]) != 40 {
		t.Errorf("the database step ran with %q, want ulams_acme:ulams_acme:<40-char password>", fakes.database.ensures[0])
	}

	// the bucket step ran once with the tenant's bucket
	if !slices.Equal(fakes.buckets.ensured, []string{"ulams-acme"}) {
		t.Errorf("the bucket step ran with %v, want [ulams-acme]", fakes.buckets.ensured)
	}

	// the env step wrote the tenant's env values
	if len(fakes.domains.adds) != 1 {
		t.Fatalf("the env step ran %d times, want 1", len(fakes.domains.adds))
	}
	add := fakes.domains.adds[0]
	if add.host != "acme.localhost" {
		t.Errorf("the env step wrote host %q, want acme.localhost", add.host)
	}
	for key, want := range map[string]string{
		"APP_NAME":           "Acme Academy",
		"APP_URL":            "http://acme.localhost",
		"TENANT_SLUG":        "acme",
		"DB_DATABASE":        "ulams_acme",
		"AWS_BUCKET":         "ulams-acme",
		"REDIS_PREFIX":       "ulams_acme_",
		"FILESYSTEM_DRIVER":  "s3",
		"INITIAL_USER_EMAIL": "admin@acme.ulams.app",
	} {
		if add.values[key] != want {
			t.Errorf("the env value %s is %q, want %q", key, add.values[key], want)
		}
	}
	if !strings.HasPrefix(add.values["CACHE_PREFIX"], "ulams_acme_") {
		t.Errorf("CACHE_PREFIX is %q, want it to start with ulams_acme_", add.values["CACHE_PREFIX"])
	}
	if !strings.HasPrefix(add.values["HORIZON_PREFIX"], "ulams_acme_") {
		t.Errorf("HORIZON_PREFIX is %q, want it to start with ulams_acme_", add.values["HORIZON_PREFIX"])
	}
	if !strings.HasPrefix(add.values["APP_KEY"], "base64:") {
		t.Errorf("APP_KEY is %q, want it to start with base64:", add.values["APP_KEY"])
	}

	// the lti_keys and demo steps ran their commands, the demo with the
	// tenant's settings
	if got := fakes.commands.names(); !slices.Equal(got, []string{"ulams:lti:rotate-keys", "ulams:tenant:seed-demo"}) {
		t.Errorf("the tenant commands ran %v, want the lti keys and the demo seeding", got)
	}
	var demoArgs []string
	for _, call := range fakes.commands.calls {
		if call.name == "ulams:tenant:seed-demo" {
			demoArgs = call.args
		}
	}
	for _, want := range []string{"--users=3", "--theme=coffee", "--accent=#C2552D", "--front-url=http://acme.app.localhost"} {
		if !slices.Contains(demoArgs, want) {
			t.Errorf("the demo arguments %v do not contain %q", demoArgs, want)
		}
	}

	// the tenant row is active with the derived hosts and every step recorded
	tenant := createTenantRow(t, ctx, "acme")
	if tenant.Status != tenancy.StatusActive {
		t.Errorf("the tenant status is %q, want active", tenant.Status)
	}
	if tenant.FrontHost != "acme.app.localhost" {
		t.Errorf("the front host is %q, want acme.app.localhost", tenant.FrontHost)
	}
	if tenant.AdminHost != "acme.admin.localhost" {
		t.Errorf("the admin host is %q, want acme.admin.localhost", tenant.AdminHost)
	}
	for _, step := range []string{"database", "bucket", "storage_identity", "env", "migrate", "passport_keys", "passport_client", "permissions", "lti_keys", "demo"} {
		if !tenant.HasCompleted(step) {
			t.Errorf("the step %q is not recorded", step)
		}
	}
	if tenant.HasCompleted(tenancy.StepCommerceChannel) {
		t.Error("the commerce step was recorded, want it skipped without recording")
	}
	if tenant.PassportPrivateKey == nil || tenant.PassportPublicKey == nil {
		t.Error("the Passport keys are not stored on the tenant row")
	}
}

// TestCreateDbPasswordOptionIsUsedForTheDatabaseStep covers the PHP rule: the
// --db-password value reaches the database step, the env file and the tenant
// row.
func TestCreateDbPasswordOptionIsUsedForTheDatabaseStep(t *testing.T) {
	client, fakes := newCreateClient(t)

	client.Command("ulams:tenant:create acme --db-password=a-password-of-16-chars").
		AssertSuccessful()

	ctx := boundedContext(t, client.Context())

	if len(fakes.database.ensures) != 1 {
		t.Fatalf("the database step ran %d times, want 1", len(fakes.database.ensures))
	}
	if !strings.HasSuffix(fakes.database.ensures[0], ":a-password-of-16-chars") {
		t.Errorf("the database step ran with %q, want the given password", fakes.database.ensures[0])
	}
	if len(fakes.domains.adds) != 1 {
		t.Fatalf("the env step ran %d times, want 1", len(fakes.domains.adds))
	}
	if fakes.domains.adds[0].values["DB_PASSWORD"] != "a-password-of-16-chars" {
		t.Errorf("the env DB_PASSWORD is %q, want the given password", fakes.domains.adds[0].values["DB_PASSWORD"])
	}

	tenant := createTenantRow(t, ctx, "acme")
	if tenant.DBPassword == nil || tenant.DBPassword.Value != "a-password-of-16-chars" {
		t.Errorf("the stored db password is %v, want the given one", tenant.DBPassword)
	}
}

// TestCreateShortDbPasswordIsRejected covers the PHP rule: a database password
// shorter than 16 characters is refused and no tenant row is made.
func TestCreateShortDbPasswordIsRejected(t *testing.T) {
	client, _ := newCreateClient(t)

	client.Command("ulams:tenant:create acme --db-password=short").
		AssertFailed().
		AssertErrorOutputContains("at least 16 characters")

	ctx := boundedContext(t, client.Context())
	if tenant, err := model.Query[tenancy.Tenant]().WhereEq("slug", "acme").First(ctx); err == nil {
		t.Errorf("the %s tenant row exists, want none", tenant.Slug)
	}
}

// TestCreateDbPasswordDoesNotChangeADatabaseThatIsAlreadySetUp covers the PHP
// rule: the --db-password value applies only until the database step is done.
func TestCreateDbPasswordDoesNotChangeADatabaseThatIsAlreadySetUp(t *testing.T) {
	client, _ := newCreateClient(t)

	client.Command("ulams:tenant:create acme").AssertSuccessful()
	ctx := boundedContext(t, client.Context())
	before := createTenantRow(t, ctx, "acme").DBPassword.Value

	client.Command("ulams:tenant:create acme --db-password=another-password-16-chars").AssertSuccessful()

	after := createTenantRow(t, ctx, "acme").DBPassword.Value
	if before != after {
		t.Errorf("the db password changed from %q to %q, want it kept", before, after)
	}
}

// TestCreateRerunSkipsFinishedSteps covers the PHP rule: a second run reports
// the finished steps skipped and runs no command again.
func TestCreateRerunSkipsFinishedSteps(t *testing.T) {
	client, fakes := newCreateClient(t)

	client.Command("ulams:tenant:create acme").AssertSuccessful()
	fakes.commands.calls = nil

	client.Command("ulams:tenant:create acme").
		AssertSuccessful().
		AssertOutputContains("skip  database (already done)")

	if len(fakes.commands.calls) != 0 {
		t.Errorf("the tenant commands ran %v, want none", fakes.commands.names())
	}
}

// TestCreateFailedStepIsRecordedAndTheNextRunResumesFromIt covers the PHP
// resume rule: a failed step marks the tenant failed with its error, the steps
// before it stay recorded, and the next run resumes from the failed step. The
// PHP test fails the migrate step through its command runner; the Go migrate
// step is native, so this test fails the lti_keys step through the recorded
// tenant command (port/packages/tenancy/deviations.md).
func TestCreateFailedStepIsRecordedAndTheNextRunResumesFromIt(t *testing.T) {
	client, fakes := newCreateClient(t)
	fakes.commands.failOn = "ulams:lti:rotate-keys"

	client.Command("ulams:tenant:create acme").AssertFailed()

	ctx := boundedContext(t, client.Context())
	tenant := createTenantRow(t, ctx, "acme")
	if tenant.Status != tenancy.StatusFailed {
		t.Errorf("the tenant status is %q, want failed", tenant.Status)
	}
	if tenant.LastError == nil || !strings.Contains(*tenant.LastError, "[lti_keys]") {
		t.Errorf("the last_error is %v, want it to carry [lti_keys]", tenant.LastError)
	}
	for _, step := range []string{"database", "bucket", "storage_identity", "env", "migrate", "passport_keys", "passport_client", "permissions"} {
		if !tenant.HasCompleted(step) {
			t.Errorf("the step %q is not recorded after the failure", step)
		}
	}
	if tenant.HasCompleted(tenancy.StepLtiKeys) {
		t.Error("the lti_keys step is recorded, want it failed")
	}
	if tenant.HasCompleted(tenancy.StepDemo) {
		t.Error("the demo step is recorded, want it not reached")
	}

	// the next run resumes from the failed step
	fakes.commands.failOn = ""
	fakes.commands.calls = nil
	client.Command("ulams:tenant:create acme").AssertSuccessful()

	if got := fakes.commands.names(); !slices.Equal(got, []string{"ulams:lti:rotate-keys", "ulams:tenant:seed-demo"}) {
		t.Errorf("the resumed run ran %v, want the lti keys and the demo seeding", got)
	}
	tenant = createTenantRow(t, ctx, "acme")
	if tenant.Status != tenancy.StatusActive {
		t.Errorf("the tenant status is %q, want active", tenant.Status)
	}
	if tenant.LastError != nil {
		t.Errorf("the last_error is %q, want none", *tenant.LastError)
	}
}

// TestCreateChangingTheThemeRewritesEnvAndDemoOnly covers the PHP rule: a
// theme change forgets the env and demo steps and re-runs only those.
func TestCreateChangingTheThemeRewritesEnvAndDemoOnly(t *testing.T) {
	client, fakes := newCreateClient(t)

	client.Command("ulams:tenant:create acme --theme=coffee").AssertSuccessful()
	fakes.commands.calls = nil
	envAdds := len(fakes.domains.adds)

	client.Command("ulams:tenant:create acme --theme=nightsky").AssertSuccessful()

	if got := fakes.commands.names(); !slices.Equal(got, []string{"ulams:tenant:seed-demo"}) {
		t.Errorf("the second run ran %v, want only the demo seeding", got)
	}
	if len(fakes.domains.adds) != envAdds+1 {
		t.Errorf("the env step ran %d times in total, want %d", len(fakes.domains.adds), envAdds+1)
	}
	tenant := createTenantRow(t, boundedContext(t, client.Context()), "acme")
	if tenant.Theme == nil || *tenant.Theme != "nightsky" {
		t.Errorf("the theme is %v, want nightsky", tenant.Theme)
	}
}

// TestCreateTheNewDemoPresetsAreAcceptedAsThemes covers the PHP rule: the demo
// presets gravity, poland and ulam are accepted as themes and accents.
func TestCreateTheNewDemoPresetsAreAcceptedAsThemes(t *testing.T) {
	client, _ := newCreateClient(t)
	ctx := boundedContext(t, client.Context())

	for slug, accent := range map[string]string{"gravity": "#3DD6F5", "poland": "#C8102E", "ulam": "#1D3B8F"} {
		client.Command("ulams:tenant:create " + slug + " --theme=" + slug + " --accent=" + accent).AssertSuccessful()
		tenant := createTenantRow(t, ctx, slug)
		if tenant.Theme == nil || *tenant.Theme != slug {
			t.Errorf("the %s theme is %v, want %s", slug, tenant.Theme, slug)
		}
		if tenant.Accent == nil || *tenant.Accent != accent {
			t.Errorf("the %s accent is %v, want %s", slug, tenant.Accent, accent)
		}
	}
}

// TestCreateDemoModeIsWrittenToTheEnvFileAndCanBeToggled covers the PHP rule:
// the demo flag is written to the env file as DEMO_MODE and toggling it
// rewrites only the env file.
func TestCreateDemoModeIsWrittenToTheEnvFileAndCanBeToggled(t *testing.T) {
	client, fakes := newCreateClient(t)

	client.Command("ulams:tenant:create acme").AssertSuccessful()
	fakes.commands.calls = nil

	client.Command("ulams:tenant:create acme --demo=on").AssertSuccessful()

	if len(fakes.domains.adds) != 2 {
		t.Fatalf("the env step ran %d times, want 2", len(fakes.domains.adds))
	}
	if fakes.domains.adds[0].values["DEMO_MODE"] != "false" {
		t.Errorf("the first DEMO_MODE is %q, want false", fakes.domains.adds[0].values["DEMO_MODE"])
	}
	if fakes.domains.adds[1].values["DEMO_MODE"] != "true" {
		t.Errorf("the second DEMO_MODE is %q, want true", fakes.domains.adds[1].values["DEMO_MODE"])
	}
	for _, add := range fakes.domains.adds {
		if add.values["ADMIN_URL"] != "http://acme.admin.localhost" {
			t.Errorf("the ADMIN_URL is %q, want http://acme.admin.localhost", add.values["ADMIN_URL"])
		}
	}
	if len(fakes.commands.calls) != 0 {
		t.Errorf("the tenant commands ran %v, want none", fakes.commands.names())
	}
	tenant := createTenantRow(t, boundedContext(t, client.Context()), "acme")
	if !tenant.Demo {
		t.Error("the demo flag is false, want true")
	}
}

// TestCreateRedoRerunsTheGivenStep covers the PHP rule: --redo forgets the
// named step and re-runs only it. The PHP test redoes the migrate step and
// observes it through its command runner; the Go migrate step is native, so
// this test redoes the demo step and observes the recorded tenant command
// (port/packages/tenancy/deviations.md).
func TestCreateRedoRerunsTheGivenStep(t *testing.T) {
	client, fakes := newCreateClient(t)

	client.Command("ulams:tenant:create acme").AssertSuccessful()
	fakes.commands.calls = nil

	client.Command("ulams:tenant:create acme --redo=demo").AssertSuccessful()

	if got := fakes.commands.names(); !slices.Equal(got, []string{"ulams:tenant:seed-demo"}) {
		t.Errorf("the redo run ran %v, want only the demo seeding", got)
	}
}

// TestCreateStoredPassportKeysAreReusedInsteadOfRegenerated covers the PHP
// rule: when the storage directory loses the keys, the passport_keys step
// restores the pair stored on the tenant row instead of generating a new one.
func TestCreateStoredPassportKeysAreReusedInsteadOfRegenerated(t *testing.T) {
	client, fakes := newCreateClient(t)

	client.Command("ulams:tenant:create acme").AssertSuccessful()
	ctx := boundedContext(t, client.Context())
	storedPrivate := createTenantRow(t, ctx, "acme").PassportPrivateKey.Value

	// remove the storage directory, then redo the passport_keys step
	if err := os.RemoveAll(filepath.Join(fakes.domains.base, "acme.localhost")); err != nil {
		t.Fatalf("removing the storage directory: %v", err)
	}
	fakes.commands.calls = nil

	client.Command("ulams:tenant:create acme --redo=passport_keys").AssertSuccessful()

	restored, err := os.ReadFile(filepath.Join(fakes.domains.base, "acme.localhost", tenancy.PassportPrivateKeyFile))
	if err != nil {
		t.Fatalf("reading the restored private key: %v", err)
	}
	if string(restored) != storedPrivate {
		t.Error("the restored private key differs from the stored one, want it reused")
	}
	after := createTenantRow(t, ctx, "acme")
	if after.PassportPrivateKey == nil || after.PassportPrivateKey.Value != storedPrivate {
		t.Error("the stored private key changed, want it reused")
	}
	if len(fakes.commands.calls) != 0 {
		t.Errorf("the tenant commands ran %v, want none", fakes.commands.names())
	}
}

// TestCreateRejectsInvalidInput covers the PHP rule: a bad slug, a reserved
// slug, a bad accent, an unknown redo step and a bad demo value are refused
// and no tenant row is made.
func TestCreateRejectsInvalidInput(t *testing.T) {
	client, _ := newCreateClient(t)

	client.Command("ulams:tenant:create Bad_Slug").AssertFailed()
	client.Command("ulams:tenant:create admin").AssertFailed()
	client.Command("ulams:tenant:create acme --accent=red").AssertFailed()
	client.Command("ulams:tenant:create acme --redo=nope").AssertFailed()
	client.Command("ulams:tenant:create acme --demo=maybe").AssertFailed()

	ctx := boundedContext(t, client.Context())
	if tenant, err := model.Query[tenancy.Tenant]().WhereEq("slug", "acme").First(ctx); err == nil {
		t.Errorf("the %s tenant row exists, want none", tenant.Slug)
	}
}

// TestCreateRefusesToRunInsideATenant covers the PHP TenantContext::isPlatform
// guard: the command refuses a tenant context. The client runs commands on the
// platform context, so the guard is exercised by running the command directly
// on a tenant-bound context.
func TestCreateRefusesToRunInsideATenant(t *testing.T) {
	client, _ := newCreateClient(t)
	tenant := createUpgradeTenant(t, client, "coffee", tenancy.StatusActive)

	var stdout, stderr bytes.Buffer
	var runErr error
	err := tenancy.Run(boundedContext(t, client.Context()), tenant, func(ctx context.Context) error {
		con := console.New(strings.NewReader(""), &stdout, &stderr)
		runErr = (&tenancy.CreateTenantCommand{}).Run(ctx, con)

		return nil
	})
	if err != nil {
		t.Fatalf("running the command on a tenant context: %v", err)
	}

	var exitErr *console.ExitError
	if !errors.As(runErr, &exitErr) || exitErr.Code != 1 {
		t.Errorf("the command exited with %v, want exit 1", runErr)
	}
	if !strings.Contains(stderr.String(), "Run tenant commands on the platform") {
		t.Errorf("stderr is %q, want it to say the command runs on the platform", stderr.String())
	}
}
