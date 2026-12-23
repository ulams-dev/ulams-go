package tenancy_test

// The Go port of tests/Feature/UpgradeCommandTest.php: the per-target
// upgrade runner over the registry, driven through client.Command("ulams:
// upgrade"). The tenant command runner is a fake that records calls, the PHP
// FakeTenantCommandRunner, so the tests assert which commands ran on which
// host without executing them.

import (
	"bytes"
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	laravel "go.laravel.com"
	"go.laravel.com/console"
	"go.laravel.com/crypt"
	"go.laravel.com/db"
	"go.laravel.com/laraveltest"
	"go.laravel.com/model"

	"app/tenancy"
	"app/tests"
)

// fakeCall is one recorded tenant command runner call.
type fakeCall struct {
	host      string
	arguments []string
}

// fakeRunner records the tenant command runner calls and answers empty output,
// the PHP FakeTenantCommandRunner.
type fakeRunner struct {
	calls []fakeCall
}

func (f *fakeRunner) Run(_ context.Context, host string, arguments []string) (string, error) {
	f.calls = append(f.calls, fakeCall{host: host, arguments: arguments})

	return "", nil
}

// ran answers the hosts the named command ran on, in order, the PHP test's
// ran() helper.
func (f *fakeRunner) ran(command string) []string {
	var hosts []string
	for _, call := range f.calls {
		if len(call.arguments) > 0 && call.arguments[0] == command {
			hosts = append(hosts, call.host)
		}
	}

	return hosts
}

// upgradeFakePackage installs the fake tenant command runner and any probe
// commands. It goes first in the package list: laravel.ServicesOf answers the
// first registered service of a type, so the fake runner wins over the tenancy
// package's real in-process runner, the way the PHP test binds its fake over
// the contract.
type upgradeFakePackage struct {
	runner   *fakeRunner
	commands []laravel.Command
}

func (p upgradeFakePackage) Register(app *laravel.Registrar) error {
	app.Services(p.runner)
	app.Commands(p.commands...)

	return nil
}

// newUpgradeClient builds the test application with the fake tenant command
// runner installed, plus any probe commands the test needs registered.
func newUpgradeClient(t *testing.T, runner *fakeRunner, commands ...laravel.Command) *laraveltest.Client {
	t.Helper()

	return tests.New(t, laraveltest.OptionFunc(func(_ testing.TB, options *laravel.Options) {
		options.Packages = append([]laravel.Package{
			upgradeFakePackage{runner: runner, commands: commands},
		}, options.Packages...)
	}))
}

// upgradeProbeCommand is a command whose only job is to be registered: the
// fake runner intercepts the step's artisan call, and CommandRegistered only
// probes `name --help`, so the body never runs in these tests.
type upgradeProbeCommand struct{ name string }

func (p *upgradeProbeCommand) Name() string      { return p.name }
func (*upgradeProbeCommand) Description() string { return "A probe command for the upgrade tests" }
func (*upgradeProbeCommand) Run(context.Context, *console.Console) error { return nil }

// createUpgradeTenant writes a tenant row whose database is the test database
// and whose provisioning has finished, the PHP test's tenant() helper.
func createUpgradeTenant(t *testing.T, client *laraveltest.Client, slug, status string) tenancy.Tenant {
	t.Helper()

	ctx := client.Context()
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
		Status:      status,
	}
	if err := model.Create(ctx, &tenant); err != nil {
		t.Fatalf("creating the %s tenant: %v", slug, err)
	}
	if err := tenant.MarkCompleted(ctx, tenancy.StepEnv); err != nil {
		t.Fatalf("marking the %s tenant's env step: %v", slug, err)
	}

	return tenant
}

// TestUpgradeRunsDefaultStepsPerTenantOnce covers the PHP default-steps happy
// path: the both-scoped default steps run on every tenant on every upgrade,
// the one-off steps run once per tenant and are recorded, and the steps whose
// commands are not registered in this build are skipped and not recorded.
func TestUpgradeRunsDefaultStepsPerTenantOnce(t *testing.T) {
	runner := &fakeRunner{}
	client := newUpgradeClient(t, runner)
	createUpgradeTenant(t, client, "a", tenancy.StatusActive)
	createUpgradeTenant(t, client, "b", tenancy.StatusActive)
	tenancy.RegisterDefaultUpgradeSteps()

	client.Command("ulams:upgrade --tenant=a --tenant=b").AssertSuccessful()
	client.Command("ulams:upgrade --tenant=a --tenant=b").AssertSuccessful()

	// every upgrade: migrations and permissions
	if got := runner.ran("migrate"); !slices.Equal(got, []string{"a.test", "b.test", "a.test", "b.test"}) {
		t.Errorf("migrate ran on %v, want every tenant on both upgrades", got)
	}
	if got := len(runner.ran("db:seed")); got != 4 {
		t.Errorf("db:seed ran %d times, want 4", got)
	}
	// one-off: recreate the views, recorded per tenant
	if got := runner.ran("ulams:db:recreate-views"); !slices.Equal(got, []string{"a.test", "b.test"}) {
		t.Errorf("ulams:db:recreate-views ran on %v, want each tenant once", got)
	}
	client.AssertDatabaseHas("tenant_upgrade_steps", db.Values{"target": "a", "step": "recreate_views"})
	client.AssertDatabaseHas("tenant_upgrade_steps", db.Values{"target": "b", "step": "recreate_views"})
	client.AssertDatabaseMissing("tenant_upgrade_steps", db.Values{"step": "migrate"})
	// the platform steps are not run for tenants, and the steps whose commands
	// are not registered in this build (lti, cmi5, meetings, auth) are skipped
	if got := runner.ran("ulams:tenant:sync-env"); len(got) != 0 {
		t.Errorf("ulams:tenant:sync-env ran on %v, want nothing", got)
	}
}

// TestUpgradeLegacySocialPasswordStep covers the PHP legacy social password
// step: registered once, for both scopes, behind the auth package's command.
func TestUpgradeLegacySocialPasswordStep(t *testing.T) {
	tenancy.RegisterDefaultUpgradeSteps()

	for _, step := range tenancy.All() {
		if step.Name != "disarm_legacy_social_passwords" {
			continue
		}
		if !step.Once {
			t.Error("disarm_legacy_social_passwords is not once, so a second upgrade would repeat it")
		}
		if step.Scope != tenancy.ScopeBoth {
			t.Errorf("disarm_legacy_social_passwords scope is %q, want %q", step.Scope, tenancy.ScopeBoth)
		}
		if step.RequiresCommand == nil || *step.RequiresCommand != "ulams:auth:disarm-legacy-social-passwords" {
			t.Errorf("disarm_legacy_social_passwords requiresCommand is %v, want ulams:auth:disarm-legacy-social-passwords", step.RequiresCommand)
		}

		return
	}

	t.Error("disarm_legacy_social_passwords is not registered")
}

// TestUpgradeStepRunsOnceAndAgainWithForceStep covers the PHP one-off step: it
// runs once, is recorded with its since, and --force-step runs it again without
// adding a second row.
func TestUpgradeStepRunsOnceAndAgainWithForceStep(t *testing.T) {
	runner := &fakeRunner{}
	client := newUpgradeClient(t, runner)
	createUpgradeTenant(t, client, "a", tenancy.StatusActive)

	tenancy.Flush()
	count := 0
	tenancy.Register("count_me", func(_ context.Context, c *tenancy.UpgradeContext) (string, error) {
		count++

		return "counted for " + c.Target, nil
	}, strPtr("1.2"), true, tenancy.ScopeBoth, nil)

	client.Command("ulams:upgrade --tenant=a").
		AssertSuccessful().
		AssertOutputContains("counted for a")
	client.Command("ulams:upgrade --tenant=a").AssertSuccessful()
	if count != 1 {
		t.Errorf("count_me ran %d times, want 1 (the second upgrade skips it)", count)
	}
	client.AssertDatabaseHas("tenant_upgrade_steps", db.Values{"target": "a", "step": "count_me", "since": "1.2"})

	client.Command("ulams:upgrade --tenant=a --force-step=count_me").AssertSuccessful()
	if count != 2 {
		t.Errorf("count_me ran %d times, want 2 after --force-step", count)
	}
	client.AssertDatabaseCount("tenant_upgrade_steps", 1)
}

// TestUpgradeFailureInOneTenantDoesNotStopTheOthers covers the PHP failure
// isolation: a failing step stops its own target and records nothing, the other
// targets finish, and a repeat with the cause gone finishes the failed target.
func TestUpgradeFailureInOneTenantDoesNotStopTheOthers(t *testing.T) {
	runner := &fakeRunner{}
	client := newUpgradeClient(t, runner)
	createUpgradeTenant(t, client, "a", tenancy.StatusActive)
	createUpgradeTenant(t, client, "b", tenancy.StatusActive)

	tenancy.Flush()
	var later []string
	tenancy.Register("flaky", func(_ context.Context, c *tenancy.UpgradeContext) (string, error) {
		if c.Target == "a" {
			return "", errors.New("a exploded")
		}

		return "", nil
	}, nil, true, tenancy.ScopeBoth, nil)
	tenancy.Register("after", func(_ context.Context, c *tenancy.UpgradeContext) (string, error) {
		later = append(later, c.Target)

		return "", nil
	}, nil, true, tenancy.ScopeBoth, nil)

	client.Command("ulams:upgrade --tenant=a --tenant=b").
		AssertFailed().
		AssertErrorOutputContains("a exploded")

	// a stopped at the failing step and recorded nothing; b ran everything
	if !slices.Equal(later, []string{"b"}) {
		t.Errorf("later is %v, want [b]", later)
	}
	client.AssertDatabaseMissing("tenant_upgrade_steps", db.Values{"target": "a"})
	client.AssertDatabaseHas("tenant_upgrade_steps", db.Values{"target": "b", "step": "flaky"})
	client.AssertDatabaseHas("tenant_upgrade_steps", db.Values{"target": "b", "step": "after"})

	// a repeat, with the cause gone, finishes a
	tenancy.Register("flaky", func(_ context.Context, _ *tenancy.UpgradeContext) (string, error) {
		return "", nil
	}, nil, true, tenancy.ScopeBoth, nil)
	client.Command("ulams:upgrade --tenant=a --tenant=b").AssertSuccessful()
	if !slices.Equal(later, []string{"b", "a"}) {
		t.Errorf("later is %v, want [b a]", later)
	}
}

// TestUpgradeDryRunChangesAndRecordsNothing covers the PHP dry run: it lists
// what would run and changes and records nothing.
func TestUpgradeDryRunChangesAndRecordsNothing(t *testing.T) {
	runner := &fakeRunner{}
	client := newUpgradeClient(t, runner)
	createUpgradeTenant(t, client, "a", tenancy.StatusActive)
	tenancy.RegisterDefaultUpgradeSteps()

	client.Command("ulams:upgrade --tenant=a --dry-run").
		AssertSuccessful().
		AssertOutputContains("would run recreate_views")

	if len(runner.calls) != 0 {
		t.Errorf("the dry run ran %d commands, want none", len(runner.calls))
	}
	client.AssertDatabaseCount("tenant_upgrade_steps", 0)
}

// TestUpgradeStepWhoseCommandIsMissingIsSkippedAndNotRecorded covers the PHP
// missing-command skip, and proves both paths of a requiresCommand step: the
// step whose command is not registered is skipped and not recorded, and the
// step whose command is registered (a probe) runs.
func TestUpgradeStepWhoseCommandIsMissingIsSkippedAndNotRecorded(t *testing.T) {
	runner := &fakeRunner{}
	client := newUpgradeClient(t, runner, &upgradeProbeCommand{name: "probe:available"})
	createUpgradeTenant(t, client, "a", tenancy.StatusActive)

	tenancy.Flush()
	tenancy.Command("future", "ulams:not-there-yet", nil, nil, true, tenancy.ScopeBoth, true)
	tenancy.Command("present", "probe:available", nil, nil, true, tenancy.ScopeBoth, true)

	client.Command("ulams:upgrade --tenant=a").
		AssertSuccessful().
		AssertOutputContains("ulams:not-there-yet is not available")

	// the skip path: the missing command never ran and the step is not recorded
	if got := runner.ran("ulams:not-there-yet"); len(got) != 0 {
		t.Errorf("ulams:not-there-yet ran on %v, want nothing (command not registered)", got)
	}
	client.AssertDatabaseMissing("tenant_upgrade_steps", db.Values{"step": "future"})
	// the run path: the registered command ran for the tenant and the step is recorded
	if got := runner.ran("probe:available"); !slices.Equal(got, []string{"a.test"}) {
		t.Errorf("probe:available ran on %v, want [a.test]", got)
	}
	client.AssertDatabaseHas("tenant_upgrade_steps", db.Values{"target": "a", "step": "present"})
}

// TestUpgradePlatformIsUpgradedInThisProcessAndRecordedAsPlatform covers the
// PHP platform target: it runs in this process, is recorded as "platform", and
// the scopes keep the platform-only and tenant-only steps apart.
func TestUpgradePlatformIsUpgradedInThisProcessAndRecordedAsPlatform(t *testing.T) {
	runner := &fakeRunner{}
	client := newUpgradeClient(t, runner)
	createUpgradeTenant(t, client, "a", tenancy.StatusActive)
	createUpgradeTenant(t, client, "b", tenancy.StatusActive)

	tenancy.Flush()
	var targets []string
	record := func(_ context.Context, c *tenancy.UpgradeContext) (string, error) {
		suffix := ":tenant"
		if c.IsPlatform() {
			suffix = ":platform"
		}
		targets = append(targets, c.Target+suffix)

		return "", nil
	}
	tenancy.Register("everywhere", record, nil, true, tenancy.ScopeBoth, nil)
	tenancy.Register("platform_only", func(_ context.Context, _ *tenancy.UpgradeContext) (string, error) { return "", nil }, nil, true, tenancy.ScopePlatform, nil)
	tenancy.Register("tenant_only", func(_ context.Context, _ *tenancy.UpgradeContext) (string, error) { return "", nil }, nil, true, tenancy.ScopeTenant, nil)

	client.Command("ulams:upgrade").AssertSuccessful()

	if !slices.Equal(targets, []string{"platform:platform", "a:tenant", "b:tenant"}) {
		t.Errorf("targets are %v, want [platform:platform a:tenant b:tenant]", targets)
	}
	client.AssertDatabaseHas("tenant_upgrade_steps", db.Values{"target": "platform", "step": "platform_only"})
	client.AssertDatabaseMissing("tenant_upgrade_steps", db.Values{"target": "platform", "step": "tenant_only"})
	client.AssertDatabaseMissing("tenant_upgrade_steps", db.Values{"target": "a", "step": "platform_only"})

	client.Command("ulams:upgrade --platform-only").AssertSuccessful()
	if !slices.Equal(targets, []string{"platform:platform", "a:tenant", "b:tenant"}) {
		t.Errorf("targets are %v after --platform-only, want the one-off steps not to repeat", targets)
	}
}

// TestUpgradeTenantsThatAreNotActiveAreSkipped covers the PHP inactive skip: a
// tenant whose status is not active is skipped with a warning and runs nothing.
func TestUpgradeTenantsThatAreNotActiveAreSkipped(t *testing.T) {
	runner := &fakeRunner{}
	client := newUpgradeClient(t, runner)
	createUpgradeTenant(t, client, "gamma", tenancy.StatusFailed)
	tenancy.RegisterDefaultUpgradeSteps()

	client.Command("ulams:upgrade --tenant=gamma").
		AssertSuccessful().
		AssertErrorOutputContains("status is 'failed'")

	if len(runner.calls) != 0 {
		t.Errorf("the skipped tenant ran %d commands, want none", len(runner.calls))
	}
}

// TestUpgradeUnknownTenantAndUnknownStepAreErrors covers the PHP validation: a
// named tenant that does not exist and a force-step that names no registered
// step are both errors.
func TestUpgradeUnknownTenantAndUnknownStepAreErrors(t *testing.T) {
	runner := &fakeRunner{}
	client := newUpgradeClient(t, runner)
	createUpgradeTenant(t, client, "a", tenancy.StatusActive)
	tenancy.Flush()

	client.Command("ulams:upgrade --tenant=nope").
		AssertFailed().
		AssertErrorOutputContains("Tenant 'nope' does not exist.")

	client.Command("ulams:upgrade --force-step=nope").
		AssertFailed().
		AssertErrorOutputContains("Unknown step 'nope'")
}

// TestUpgradeRefusesToRunInsideATenant covers the PHP TenantContext::isPlatform
// guard: the command refuses a tenant context. The client runs commands on the
// platform context, so the guard is exercised by running the command directly
// on a tenant-bound context.
func TestUpgradeRefusesToRunInsideATenant(t *testing.T) {
	runner := &fakeRunner{}
	client := newUpgradeClient(t, runner)
	tenant := createUpgradeTenant(t, client, "a", tenancy.StatusActive)

	var stdout, stderr bytes.Buffer
	var runErr error
	err := tenancy.Run(client.Context(), tenant, func(ctx context.Context) error {
		con := console.New(strings.NewReader(""), &stdout, &stderr)
		runErr = (&tenancy.UpgradeCommand{}).Run(ctx, con)

		return nil
	})
	if err != nil {
		t.Fatalf("running the command on a tenant context: %v", err)
	}

	var exitErr *console.ExitError
	if !errors.As(runErr, &exitErr) || exitErr.Code != 1 {
		t.Errorf("the command exited with %v, want exit 1", runErr)
	}
	if !strings.Contains(stderr.String(), "Run the upgrade on the platform") {
		t.Errorf("stderr is %q, want it to say the upgrade runs on the platform", stderr.String())
	}
}

// TestUpgradeArgumentsBecomeCommandLineTokens covers the PHP tokens()
// conversion: a positional argument becomes its value, a true option becomes
// its bare name, false and nil are dropped, and every other value becomes
// --key=value (a slice repeats the option once per item).
func TestUpgradeArgumentsBecomeCommandLineTokens(t *testing.T) {
	got := tenancy.Tokens([]tenancy.UpgradeArgument{
		{Key: "--force", Value: true},
		{Key: "--class", Value: "PermissionsSeeder"},
		{Key: "--skip", Value: false},
		{Key: "--none", Value: nil},
		{Key: "--a", Value: []int{1, 2}},
		{Key: "", Value: "positional"},
	})
	want := []string{"--force", "--class=PermissionsSeeder", "--a=1", "--a=2", "positional"}
	if !slices.Equal(got, want) {
		t.Errorf("Tokens = %v, want %v", got, want)
	}
}