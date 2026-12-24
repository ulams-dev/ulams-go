package tenancy_test

// The Go port of tests/Feature/SeedTenantDemoCommandTest.php. The demo seeder
// runs inside a tenant, so the tests drive it through the in-process command
// runner (the Go counterpart of `php artisan --domain=<host>`), the way
// command_runner_test.go does. The settings package is ported, but a fake
// contracts.Settings provider still records what the seeder writes, isolating
// the seeder's settings writes from the database; the PHP test reads the
// settings back through GET /api/settings and the Setting model, the Go test
// asserts against the fake's recorded map instead.

import (
	"context"
	"testing"
	"time"

	laravel "go.laravel.com"
	"go.laravel.com/db"
	"go.laravel.com/hash"
	"go.laravel.com/laraveltest"

	"app/contracts"
	"app/tenancy"
	"app/tenancy/tenancytest"
	"app/tests"
)

// fakeSettings records the settings the demo seeder writes, standing in for
// the settings package that is not ported yet. It answers Has from the map and
// Put into it, the PHP Setting::updateOrCreate.
type fakeSettings struct {
	values map[string]map[string]string
}

func (f *fakeSettings) Has(_ context.Context, group, key string) (bool, error) {
	_, ok := f.values[group][key]

	return ok, nil
}

func (f *fakeSettings) Put(_ context.Context, group, key, value string) error {
	if f.values[group] == nil {
		f.values[group] = map[string]string{}
	}
	f.values[group][key] = value

	return nil
}

// fakeSettingsPackage installs the fake settings provider, the way the
// settings package's own task will provide the real one.
type fakeSettingsPackage struct {
	settings *fakeSettings
}

func (p fakeSettingsPackage) Register(app *laravel.Registrar) error {
	contracts.Provide[contracts.Settings](app, p.settings)

	return nil
}

// newSeedDemoClient builds the test application with the fake settings
// provider installed after the packages, so it is the last provider of
// contracts.Settings and wins. contracts.Provide is last-wins (a second
// Provide replaces the first), and the settings package — ported since this
// test was written — provides the real contracts.Settings from its own
// Register; installing the fake ahead of the packages let the real provider
// replace it, so the seeder wrote to the database and the fake recorded
// nothing. Appending the fake registers it last, so the seeder finds it.
func newSeedDemoClient(t *testing.T, settings *fakeSettings) *laraveltest.Client {
	t.Helper()

	return tests.New(t, laraveltest.OptionFunc(func(_ testing.TB, options *laravel.Options) {
		options.Packages = append(options.Packages, fakeSettingsPackage{settings: settings})
	}))
}

// seedDemoTenant provisions two tenants and answers the command runner, a
// context with a timeout (the runner talks to the databases, so a hung
// connection must not wedge the test) and the first tenant.
func seedDemoTenant(t *testing.T, client *laraveltest.Client) (tenancy.TenantCommandRunner, context.Context, tenancy.Tenant) {
	t.Helper()

	a, _ := tenancytest.TwoTenants(t, client)

	ctx, cancel := context.WithTimeout(client.Context(), 60*time.Second)
	t.Cleanup(cancel)

	return tenancy.CommandRunnerFrom(client.Context()), ctx, a
}

// assertDemoUser checks one seeded demo user in the tenant database: exactly
// one row with the email, a non-empty first name, the shared password and the
// role attached under the "api" guard.
func assertDemoUser(t *testing.T, ctx context.Context, email, role, password string) {
	t.Helper()

	count, err := db.Table("users").WhereEq("email", email).Count(ctx)
	if err != nil {
		t.Errorf("counting the users with %s: %v", email, err)

		return
	}
	if count != 1 {
		t.Errorf("there are %d users with %s, want 1", count, email)

		return
	}

	firstName, err := db.Table("users").WhereEq("email", email).Value[string](ctx, "first_name")
	if err != nil {
		t.Errorf("reading the first name of %s: %v", email, err)
	} else if firstName == "" {
		t.Errorf("the first name of %s is empty", email)
	}

	hashed, err := db.Table("users").WhereEq("email", email).Value[string](ctx, "password")
	if err != nil {
		t.Errorf("reading the password of %s: %v", email, err)
	} else if !hash.Check(password, hashed) {
		t.Errorf("the password of %s is not %q", email, password)
	}

	userID, err := db.Table("users").WhereEq("email", email).Value[int64](ctx, "id")
	if err != nil {
		t.Errorf("reading the id of %s: %v", email, err)

		return
	}
	roleID, err := db.Table("roles").WhereEq("name", role).WhereEq("guard_name", "api").Value[int64](ctx, "id")
	if err != nil {
		t.Errorf("reading the %s role: %v", role, err)

		return
	}
	attached, err := db.Table("model_has_roles").
		WhereEq("role_id", roleID).
		WhereEq("model_type", "user").
		WhereEq("model_id", userID).
		Exists(ctx)
	if err != nil {
		t.Errorf("checking the %s role of %s: %v", role, email, err)

		return
	}
	if !attached {
		t.Errorf("%s does not carry the %s role", email, role)
	}
}

// TestSeedDemoCreatesDemoUsersAndPublicSettings ports the PHP
// testCreatesDemoUsersAndPublicSettings: the admin, the tutor and the students
// are created with their roles and the shared password, the public settings are
// written, and a re-run is idempotent.
func TestSeedDemoCreatesDemoUsersAndPublicSettings(t *testing.T) {
	settings := &fakeSettings{values: map[string]map[string]string{}}
	client := newSeedDemoClient(t, settings)
	runner, ctx, tenant := seedDemoTenant(t, client)

	t.Setenv("INITIAL_USER_EMAIL", "admin@coffee.ulams.app")
	t.Setenv("INITIAL_USER_PASSWORD", "demo-pass")

	_, err := runner.Run(ctx, tenancytest.HostA, []string{
		"ulams:tenant:seed-demo",
		"--users=2",
		"--name=The Coffee Atlas",
		"--theme=coffee",
		"--accent=#C2552D",
		"--front-url=http://coffee.app.localhost",
		"--email-domain=coffee.ulams.app",
	})
	if err != nil {
		t.Fatalf("the first seed-demo run failed: %v", err)
	}

	// The re-run is idempotent: the PHP test runs the command twice.
	_, err = runner.Run(ctx, tenancytest.HostA, []string{
		"ulams:tenant:seed-demo",
		"--users=2",
		"--email-domain=coffee.ulams.app",
	})
	if err != nil {
		t.Fatalf("the idempotent seed-demo run failed: %v", err)
	}

	expected := map[string]string{
		"admin@coffee.ulams.app":    "admin",
		"tutor@coffee.ulams.app":    "tutor",
		"student1@coffee.ulams.app": "student",
		"student2@coffee.ulams.app": "student",
	}
	if err := tenancy.Run(ctx, tenant, func(ctx context.Context) error {
		for email, role := range expected {
			assertDemoUser(t, ctx, email, role, "demo-pass")
		}

		return nil
	}); err != nil {
		t.Fatalf("checking the demo users: %v", err)
	}

	if settings.values["global"]["companyName"] != "The Coffee Atlas" {
		t.Errorf("companyName is %q, want The Coffee Atlas", settings.values["global"]["companyName"])
	}
	if settings.values["global"]["frontURL"] != "http://coffee.app.localhost" {
		t.Errorf("frontURL is %q, want http://coffee.app.localhost", settings.values["global"]["frontURL"])
	}
	if settings.values["theme"]["theme"] != "coffee" {
		t.Errorf("theme.theme is %q, want coffee", settings.values["theme"]["theme"])
	}
	if settings.values["theme"]["accent"] != "#C2552D" {
		t.Errorf("theme.accent is %q, want #C2552D", settings.values["theme"]["accent"])
	}
}

// TestSeedDemoSeedsTheDefaultLanguageAndKeepsAnExistingChoice ports the PHP
// testSeedsTheDefaultLanguageAndKeepsAnExistingChoice: without --language the
// default en is written once, an explicit choice wins, and a re-run without the
// option keeps the admin's choice.
func TestSeedDemoSeedsTheDefaultLanguageAndKeepsAnExistingChoice(t *testing.T) {
	settings := &fakeSettings{values: map[string]map[string]string{}}
	client := newSeedDemoClient(t, settings)
	runner, ctx, _ := seedDemoTenant(t, client)

	_, err := runner.Run(ctx, tenancytest.HostA, []string{
		"ulams:tenant:seed-demo", "--users=0", "--email-domain=coffee.ulams.app",
	})
	if err != nil {
		t.Fatalf("the first seed-demo run failed: %v", err)
	}
	if settings.values["global"]["language"] != "en" {
		t.Errorf("the language is %q, want en", settings.values["global"]["language"])
	}

	_, err = runner.Run(ctx, tenancytest.HostA, []string{
		"ulams:tenant:seed-demo", "--users=0", "--email-domain=coffee.ulams.app", "--language=pl",
	})
	if err != nil {
		t.Fatalf("the --language=pl run failed: %v", err)
	}
	if settings.values["global"]["language"] != "pl" {
		t.Errorf("the language is %q, want pl", settings.values["global"]["language"])
	}

	// A re-run without the option leaves the admin's choice alone.
	_, err = runner.Run(ctx, tenancytest.HostA, []string{
		"ulams:tenant:seed-demo", "--users=0", "--email-domain=coffee.ulams.app",
	})
	if err != nil {
		t.Fatalf("the re-run failed: %v", err)
	}
	if settings.values["global"]["language"] != "pl" {
		t.Errorf("the language is %q after the re-run, want pl", settings.values["global"]["language"])
	}
}

// TestSeedDemoRefusesALanguageTheLearnerAppDoesNotKnow ports the PHP
// testRefusesALanguageTheLearnerAppDoesNotKnow: an unknown --language is
// refused with exit 1 and no language setting is written.
func TestSeedDemoRefusesALanguageTheLearnerAppDoesNotKnow(t *testing.T) {
	settings := &fakeSettings{values: map[string]map[string]string{}}
	client := newSeedDemoClient(t, settings)
	runner, ctx, _ := seedDemoTenant(t, client)

	_, err := runner.Run(ctx, tenancytest.HostA, []string{
		"ulams:tenant:seed-demo", "--language=de",
	})
	if err == nil {
		t.Fatal("the --language=de run succeeded, want an error")
	}
	if _, ok := settings.values["global"]["language"]; ok {
		t.Error("the language setting was written, want it refused")
	}
}

// TestSeedDemoRefusesToSeedThePlatform ports the PHP
// testRefusesToSeedThePlatform: on the platform, with no tenant bound, the
// command is refused with exit 1.
func TestSeedDemoRefusesToSeedThePlatform(t *testing.T) {
	settings := &fakeSettings{values: map[string]map[string]string{}}
	client := newSeedDemoClient(t, settings)

	client.Command("ulams:tenant:seed-demo").AssertFailed()
}