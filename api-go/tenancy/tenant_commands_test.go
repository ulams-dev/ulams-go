package tenancy_test

// The Go port of the sync-env, set-env, delete and list tests of
// tests/Feature/CreateTenantCommandTest.php, plus the Go-only recreate-views
// tests. The commands are driven through client.Command, the way the create
// command tests do it.

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"go.laravel.com/crypt"
	"go.laravel.com/db"
	"go.laravel.com/model"

	"app/tenancy"
)

// TestSyncEnvRebuildsEnvFileAndKeysOfProvisionedTenants covers the PHP
// testSyncEnvRebuildsEnvFileAndKeysOfProvisionedTenants: after the storage
// directory is cleared, sync-env --migrate rewrites the tenant's env file and
// restores the Passport keys from the tenant row.
func TestSyncEnvRebuildsEnvFileAndKeysOfProvisionedTenants(t *testing.T) {
	client, fakes := newCreateClient(t)

	client.Command("ulams:tenant:create acme").AssertSuccessful()

	// The PHP test deletes the storage directory and resets the recorded
	// commands; the Go migrate step is native, so the assertion is the
	// rebuilt env file and the restored key files instead of the recorded
	// migrate call.
	if err := os.RemoveAll(filepath.Join(fakes.domains.base, "acme.localhost")); err != nil {
		t.Fatalf("clearing the storage directory: %v", err)
	}
	addsBefore := len(fakes.domains.adds)

	client.Command("ulams:tenant:sync-env --migrate").AssertSuccessful()

	// sync-env rewrote the env file of the tenant
	var synced bool
	for _, add := range fakes.domains.adds[addsBefore:] {
		if add.host != "acme.localhost" {
			continue
		}
		synced = true
		if add.values["DB_DATABASE"] != "ulams_acme" {
			t.Errorf("the env value DB_DATABASE is %q, want ulams_acme", add.values["DB_DATABASE"])
		}
	}
	if !synced {
		t.Error("sync-env did not rewrite the env file of acme.localhost")
	}

	// The Passport keys are restored from the tenant row
	for _, file := range []string{tenancy.PassportPrivateKeyFile, tenancy.PassportPublicKeyFile} {
		contents, err := os.ReadFile(filepath.Join(fakes.domains.base, "acme.localhost", file))
		if err != nil {
			t.Fatalf("reading the restored %s: %v", file, err)
		}
		if len(contents) == 0 {
			t.Errorf("the restored %s is empty", file)
		}
	}
}

// TestSyncEnvKeepsPlatformAiSettingsAndTenantOverridesWin covers the PHP
// testSyncEnvKeepsPlatformAiSettingsAndTenantOverridesWin: the platform's
// inherited AI settings reach every tenant's env file, the tenant's own
// overrides win for the allow-listed keys, and non-allow-listed overrides are
// left out. The command never prints the secret values.
func TestSyncEnvKeepsPlatformAiSettingsAndTenantOverridesWin(t *testing.T) {
	t.Setenv("ANTHROPIC_API_KEY", "sk-platform-secret")
	t.Setenv("AI_DRIVER", "anthropic")
	t.Setenv("AI_MODEL_DEFAULT", "model-from-platform")

	client, fakes := newCreateClient(t)

	client.Command("ulams:tenant:create acme").AssertSuccessful()
	client.Command("ulams:tenant:create bravo").AssertSuccessful()

	ctx := boundedContext(t, client.Context())

	bravo := createTenantRow(t, ctx, "bravo")
	bravo.EnvOverrides = &crypt.Encrypted[map[string]string]{Value: map[string]string{"AI_DRIVER": "fake", "NOT_ALLOWED": "x"}}
	if err := model.Save(ctx, &bravo); err != nil {
		t.Fatalf("saving the bravo overrides: %v", err)
	}

	addsBefore := len(fakes.domains.adds)
	result := client.Command("ulams:tenant:sync-env").AssertSuccessful()

	// The command never prints the platform secret
	if strings.Contains(result.Stdout, "sk-platform-secret") || strings.Contains(result.Stderr, "sk-platform-secret") {
		t.Error("the command printed the platform secret")
	}

	// The env writes of the sync: acme gets the platform values, bravo the
	// platform values with its own override winning.
	seen := map[string]map[string]string{}
	for _, add := range fakes.domains.adds[addsBefore:] {
		seen[add.host] = add.values
	}

	acme := seen["acme.localhost"]
	if acme["ANTHROPIC_API_KEY"] != "sk-platform-secret" {
		t.Errorf("acme ANTHROPIC_API_KEY is %q, want the platform secret", acme["ANTHROPIC_API_KEY"])
	}
	if acme["AI_DRIVER"] != "anthropic" {
		t.Errorf("acme AI_DRIVER is %q, want anthropic", acme["AI_DRIVER"])
	}
	if _, ok := acme["AI_MODEL_LIGHT"]; ok {
		t.Error("acme carries AI_MODEL_LIGHT, want it left out while unset")
	}

	bravoValues := seen["bravo.localhost"]
	if bravoValues["AI_DRIVER"] != "fake" {
		t.Errorf("bravo AI_DRIVER is %q, want the tenant override fake", bravoValues["AI_DRIVER"])
	}
	if bravoValues["ANTHROPIC_API_KEY"] != "sk-platform-secret" {
		t.Errorf("bravo ANTHROPIC_API_KEY is %q, want the platform secret", bravoValues["ANTHROPIC_API_KEY"])
	}
	if _, ok := bravoValues["NOT_ALLOWED"]; ok {
		t.Error("bravo carries NOT_ALLOWED, want the non-allow-listed key left out")
	}
}

// TestSyncEnvRotatesPrunesAndLimitsToTenants covers the sync-env storage-key
// options: --rotate-storage-keys issues a key, --prune-storage-keys deletes
// the old ones, and --tenant limits the rotation to the named slugs.
func TestSyncEnvRotatesPrunesAndLimitsToTenants(t *testing.T) {
	client, fakes := newCreateClient(t)

	client.Command("ulams:tenant:create acme").AssertSuccessful()
	client.Command("ulams:tenant:create bravo").AssertSuccessful()

	// The --tenant limit rotates acme only; bravo is synced but not rotated.
	result := client.Command("ulams:tenant:sync-env --rotate-storage-keys --tenant=acme").AssertSuccessful()
	if !strings.Contains(result.Stdout, "storage key issued acme") {
		t.Errorf("the rotation output is %q, want acme rotated", result.Stdout)
	}
	if strings.Contains(result.Stdout, "storage key issued bravo") {
		t.Errorf("the rotation output is %q, want bravo untouched", result.Stdout)
	}
	if len(fakes.identities.keys["acme"]) < 2 {
		t.Errorf("acme holds %d keys, want the rotation to have issued one more", len(fakes.identities.keys["acme"]))
	}
	if len(fakes.identities.keys["bravo"]) != 1 {
		t.Errorf("bravo holds %d keys, want it untouched by the limited rotation", len(fakes.identities.keys["bravo"]))
	}

	// The prune without a limit deletes the old keys of both tenants.
	result = client.Command("ulams:tenant:sync-env --prune-storage-keys").AssertSuccessful()
	if !strings.Contains(result.Stdout, "old storage keys deleted acme") {
		t.Errorf("the prune output is %q, want acme pruned", result.Stdout)
	}
	if !strings.Contains(result.Stdout, "old storage keys deleted bravo") {
		t.Errorf("the prune output is %q, want bravo pruned", result.Stdout)
	}
	if len(fakes.identities.keys["acme"]) != 1 || len(fakes.identities.keys["bravo"]) != 1 {
		t.Errorf("after the prune acme holds %d and bravo %d keys, want one each", len(fakes.identities.keys["acme"]), len(fakes.identities.keys["bravo"]))
	}
}

// TestSetEnvStoresOverridesEncryptedAndNeverPrintsThem covers the PHP
// testSetEnvStoresOverridesEncryptedAndNeverPrintsThem: the override is stored
// encrypted, the command prints the key names only, a key outside the
// allow-list is refused, and unsetting drops the override.
func TestSetEnvStoresOverridesEncryptedAndNeverPrintsThem(t *testing.T) {
	client := newFakeClient(t, fakePackage{
		database: &fakeDatabase{},
		buckets:  &fakeBucket{},
		domains:  &fakeDomain{base: t.TempDir()},
	})
	ctx := boundedContext(t, client.Context())

	if _, err := tenancy.Prepare(ctx, "keyed", tenancy.PrepareOptions{}, nil); err != nil {
		t.Fatalf("preparing the tenant: %v", err)
	}

	result := client.Command("ulams:tenant:set-env keyed --set=ANTHROPIC_API_KEY=sk-tenant-secret").AssertSuccessful()

	// The output carries the key name, never the value
	if strings.Contains(result.Stdout, "sk-tenant-secret") || strings.Contains(result.Stderr, "sk-tenant-secret") {
		t.Error("the command printed the secret value")
	}
	if !strings.Contains(result.Stdout, "ANTHROPIC_API_KEY") {
		t.Error("the command did not print the key name")
	}

	// The column is encrypted at rest
	raw, err := db.Select[string](ctx, "select env_overrides from tenants where slug = ?", "keyed")
	if err != nil {
		t.Fatalf("reading the raw column: %v", err)
	}
	if len(raw) != 1 {
		t.Fatalf("the raw column has %d rows, want 1", len(raw))
	}
	if strings.Contains(raw[0], "sk-tenant-secret") {
		t.Error("the raw column carries the secret in plain text")
	}

	// The model reads the value back
	tenant := createTenantRow(t, ctx, "keyed")
	if tenant.EnvOverrides == nil || tenant.EnvOverrides.Value["ANTHROPIC_API_KEY"] != "sk-tenant-secret" {
		t.Errorf("the env overrides are %v, want ANTHROPIC_API_KEY=sk-tenant-secret", tenant.EnvOverrides)
	}

	// A key outside the allow-list is refused
	client.Command("ulams:tenant:set-env keyed --set=DB_PASSWORD=x").AssertFailed()

	// Unsetting drops the override
	client.Command("ulams:tenant:set-env keyed --unset=ANTHROPIC_API_KEY").AssertSuccessful()
	tenant = createTenantRow(t, ctx, "keyed")
	if tenant.EnvOverrides != nil {
		t.Error("the env overrides are still set after the unset")
	}
}

// TestDeleteRequiresForceAndRemovesEverything covers the PHP
// testDeleteRequiresForceAndRemovesEverything: the delete is refused without
// --force and the row stays, and with --force the tenant is deprovisioned and
// its row deleted.
func TestDeleteRequiresForceAndRemovesEverything(t *testing.T) {
	database := &fakeDatabase{}
	buckets := &fakeBucket{}
	domains := &fakeDomain{base: t.TempDir()}
	identities := &fakeIdentities{keys: map[string][]string{}}
	client := newFakeClient(t, fakePackage{
		database:   database,
		buckets:    buckets,
		domains:    domains,
		identities: identities,
	}, deadRedisEnv())
	ctx := boundedContext(t, client.Context())

	if _, err := tenancy.Prepare(ctx, "acme", tenancy.PrepareOptions{}, nil); err != nil {
		t.Fatalf("preparing the tenant: %v", err)
	}
	// No Redis in the test environment: an empty prefix makes the purge answer
	// zero without dialing (see TestDeleteWithDerivedChildren).
	tenant := createTenantRow(t, ctx, "acme")
	tenant.RedisPrefix = ""
	if err := model.Save(ctx, &tenant); err != nil {
		t.Fatalf("clearing the redis prefix: %v", err)
	}

	// Without --force the delete is refused and the row stays.
	client.Command("ulams:tenant:delete acme").AssertFailed()
	createTenantRow(t, ctx, "acme")

	// With --force the tenant is deleted.
	client.Command("ulams:tenant:delete acme --force").AssertSuccessful()
	assertTenantGone(t, ctx, "acme")

	// The deprovision dropped the database, deleted the bucket and removed
	// the env file.
	if !slices.Equal(database.drops, []string{"ulams_acme:ulams_acme"}) {
		t.Errorf("the database drops are %v, want [ulams_acme:ulams_acme]", database.drops)
	}
	if !slices.Equal(buckets.deleted, []string{"ulams-acme"}) {
		t.Errorf("the bucket deletes are %v, want [ulams-acme]", buckets.deleted)
	}
	if !slices.Equal(domains.removes, []string{"acme.localhost"}) {
		t.Errorf("the domain removes are %v, want [acme.localhost]", domains.removes)
	}
}

// TestDeleteWithDerivedFlag covers the command-level --with-derived: a tenant
// with tenants created from it is refused without the flag, and with it the
// derived tenants go first.
func TestDeleteWithDerivedFlag(t *testing.T) {
	client := newFakeClient(t, fakePackage{
		database:   &fakeDatabase{},
		buckets:    &fakeBucket{},
		domains:    &fakeDomain{base: t.TempDir()},
		identities: &fakeIdentities{keys: map[string][]string{}},
	}, deadRedisEnv())
	ctx := boundedContext(t, client.Context())

	for _, slug := range []string{"parentco", "childco"} {
		if _, err := tenancy.Prepare(ctx, slug, tenancy.PrepareOptions{}, nil); err != nil {
			t.Fatalf("preparing %s: %v", slug, err)
		}
		tenant := createTenantRow(t, ctx, slug)
		tenant.RedisPrefix = ""
		if err := model.Save(ctx, &tenant); err != nil {
			t.Fatalf("clearing the redis prefix of %s: %v", slug, err)
		}
	}

	if _, err := tenancy.RegisterDerivation(ctx, "childco", "parentco", "academy", "ref-1", nil, nil); err != nil {
		t.Fatalf("registering the derivation: %v", err)
	}

	// Without --with-derived the parent is refused.
	client.Command("ulams:tenant:delete parentco --force").AssertFailed()
	createTenantRow(t, ctx, "parentco")

	// With --with-derived the child goes first and the parent follows.
	client.Command("ulams:tenant:delete parentco --force --with-derived").AssertSuccessful()
	assertTenantGone(t, ctx, "parentco")
	assertTenantGone(t, ctx, "childco")
}

// TestListShowsTenants covers the PHP testListShowsTenants and the --hosts
// form: the table lists every tenant with its hosts and step count, and
// --hosts prints only the API hosts of the active tenants.
func TestListShowsTenants(t *testing.T) {
	client := newFakeClient(t, fakePackage{})
	ctx := boundedContext(t, client.Context())

	if _, err := tenancy.Prepare(ctx, "listed", tenancy.PrepareOptions{}, nil); err != nil {
		t.Fatalf("preparing the listed tenant: %v", err)
	}
	if _, err := tenancy.Prepare(ctx, "pending", tenancy.PrepareOptions{}, nil); err != nil {
		t.Fatalf("preparing the pending tenant: %v", err)
	}
	// The listed tenant is active, the pending one stays in provisioning.
	tenant := createTenantRow(t, ctx, "listed")
	tenant.Status = tenancy.StatusActive
	if err := model.Save(ctx, &tenant); err != nil {
		t.Fatalf("activating the listed tenant: %v", err)
	}

	// The table form lists every tenant.
	result := client.Command("ulams:tenant:list").AssertSuccessful()
	for _, want := range []string{"listed", "pending", "listed.localhost", "pending.localhost"} {
		if !strings.Contains(result.Stdout, want) {
			t.Errorf("the table output does not contain %q:\n%s", want, result.Stdout)
		}
	}

	// The --hosts form prints only the active tenants' API hosts.
	hosts := client.Command("ulams:tenant:list --hosts").AssertSuccessful()
	if !strings.Contains(hosts.Stdout, "listed.localhost") {
		t.Errorf("the hosts output does not contain the active tenant's host:\n%s", hosts.Stdout)
	}
	if strings.Contains(hosts.Stdout, "pending.localhost") {
		t.Errorf("the hosts output contains the provisioning tenant's host:\n%s", hosts.Stdout)
	}
}

// TestRecreateViewsIsANoopWithoutTheWebinarTables covers the Go-side safety:
// the webinar and stationary-events packages are not ported, so the tables are
// missing and the command is a no-op.
func TestRecreateViewsIsANoopWithoutTheWebinarTables(t *testing.T) {
	client := newFakeClient(t, fakePackage{})

	result := client.Command("ulams:db:recreate-views").AssertSuccessful()
	if !strings.Contains(result.Stdout, "webinars or stationary_events missing; nothing to recreate.") {
		t.Errorf("the output is %q, want the missing-tables line", result.Stdout)
	}
}

// TestRecreateViewsCreatesTheViewWhenTheTablesExist creates the probe tables
// the PHP application's webinar package would provide, runs the command and
// checks the view carries the current class names and the published filter.
func TestRecreateViewsCreatesTheViewWhenTheTablesExist(t *testing.T) {
	client := newFakeClient(t, fakePackage{})
	ctx := boundedContext(t, client.Context())

	for _, statement := range []string{
		"create table webinars (id bigserial primary key, yt_id text, yt_stream_key text, yt_stream_url text, active_from timestamp, active_to timestamp, status text, created_at timestamp)",
		"create table stationary_events (id bigserial primary key, started_at timestamp, finished_at timestamp, created_at timestamp)",
		"insert into webinars (yt_id, yt_stream_key, yt_stream_url, active_from, active_to, status, created_at) values ('yt-1', 'key-1', 'url-1', now(), now(), 'published', now())",
		"insert into webinars (yt_id, yt_stream_key, yt_stream_url, active_from, active_to, status, created_at) values ('yt-2', 'key-2', 'url-2', now(), now(), 'draft', now())",
		"insert into stationary_events (started_at, finished_at, created_at) values (now(), now(), now())",
	} {
		if _, err := db.Exec(ctx, statement); err != nil {
			t.Fatalf("setting up the probe tables: %v", err)
		}
	}

	result := client.Command("ulams:db:recreate-views").AssertSuccessful()
	if !strings.Contains(result.Stdout, "searchable_events recreated.") {
		t.Fatalf("the output is %q, want the recreated line", result.Stdout)
	}

	// The view carries both class names and leaves the draft webinar out.
	rows, err := db.Select[string](ctx, "select event_type from searchable_events order by event_type")
	if err != nil {
		t.Fatalf("reading the view: %v", err)
	}
	want := []string{`\App\Models\StationaryEvent`, `\App\Models\Webinar`}
	if !slices.Equal(rows, want) {
		t.Errorf("the view rows are %v, want %v", rows, want)
	}
}