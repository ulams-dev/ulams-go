package tenancy_test

// The Go port of tests/Feature/TenantTemplateTest.php and
// tests/Feature/DerivedTenantTest.php: the ulams:tenant:template command and
// the derivation flow of ulams:tenant:create --derived-from and
// ulams:tenant:delete --with-derived, driven through client.Command with the
// provisioner fakes and the recording tenant commands of the create-command
// tests.

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"

	"go.laravel.com/db"
	"go.laravel.com/laraveltest"
	"go.laravel.com/model"

	"app/tenancy"
)

// seedDemoArgs answers the arguments of the recorded
// ulams:tenant:seed-demo call, the PHP test's seedDemoArguments.
func seedDemoArgs(fakes *createFakes) []string {
	for _, call := range fakes.commands.calls {
		if call.name == "ulams:tenant:seed-demo" {
			return call.args
		}
	}

	return nil
}

// TestTemplateCommandCreatesChangesAndRemovesATemplate covers the PHP
// testACommandCreatesChangesAndRemovesATemplate: the command creates the
// template with the given values (the accent stored upper-cased), a later run
// changes only the given fields, and --delete removes the template.
func TestTemplateCommandCreatesChangesAndRemovesATemplate(t *testing.T) {
	client, _ := newCreateClient(t)

	client.Command("ulams:tenant:template policy-academy --name='Policy academy' --theme=coffee --accent=#c2552d --users=2 --demo=off --set=AI_DRIVER=fake").
		AssertSuccessful()

	ctx := boundedContext(t, client.Context())

	template, err := model.Query[tenancy.TenantTemplate]().WhereEq("slug", "policy-academy").First(ctx)
	if err != nil {
		t.Fatalf("reading the template: %v", err)
	}
	if template.Name != "Policy academy" {
		t.Errorf("the name is %q, want %q", template.Name, "Policy academy")
	}
	if template.Theme == nil || *template.Theme != "coffee" {
		t.Errorf("the theme is %v, want coffee", template.Theme)
	}
	if template.Accent == nil || *template.Accent != "#C2552D" {
		t.Errorf("the accent is %v, want the upper-cased #C2552D", template.Accent)
	}
	if template.Users != 2 {
		t.Errorf("the users is %d, want 2", template.Users)
	}
	if template.Demo {
		t.Error("the demo flag is true, want false")
	}
	if template.EnvOverrides == nil || template.EnvOverrides.Value["AI_DRIVER"] != "fake" {
		t.Errorf("the env overrides are %v, want {AI_DRIVER: fake}", template.EnvOverrides)
	}

	// Only the given fields change.
	client.Command("ulams:tenant:template policy-academy --theme=nightsky").AssertSuccessful()

	template, err = model.Query[tenancy.TenantTemplate]().WhereEq("slug", "policy-academy").First(ctx)
	if err != nil {
		t.Fatalf("reloading the template: %v", err)
	}
	if template.Theme == nil || *template.Theme != "nightsky" {
		t.Errorf("the theme is %v, want nightsky", template.Theme)
	}
	if template.Accent == nil || *template.Accent != "#C2552D" {
		t.Errorf("the accent changed to %v, want it kept", template.Accent)
	}
	if template.Users != 2 {
		t.Errorf("the users changed to %d, want it kept", template.Users)
	}

	// The delete removes the template.
	client.Command("ulams:tenant:template policy-academy --delete").AssertSuccessful()

	if _, err := model.Query[tenancy.TenantTemplate]().WhereEq("slug", "policy-academy").First(ctx); err == nil {
		t.Error("the template row exists after the delete, want none")
	}
}

// TestTemplateCommandRefusesInvalidTemplates covers the PHP
// testInvalidTemplatesAreRefused: a bad slug, a bad accent, an out-of-range
// users count and settings outside the allow-list or with an empty value are
// refused, and no template row is made.
func TestTemplateCommandRefusesInvalidTemplates(t *testing.T) {
	client, _ := newCreateClient(t)

	client.Command("ulams:tenant:template 'Bad Slug'").AssertFailed()
	client.Command("ulams:tenant:template ok-slug --accent=red").AssertFailed()
	client.Command("ulams:tenant:template ok-slug --users=99").AssertFailed()
	client.Command("ulams:tenant:template ok-slug --set=DB_PASSWORD=x").AssertFailed()
	client.Command("ulams:tenant:template ok-slug --set=AI_DRIVER=").AssertFailed()

	ctx := boundedContext(t, client.Context())

	count, err := model.Query[tenancy.TenantTemplate]().Count(ctx)
	if err != nil {
		t.Fatalf("counting the templates: %v", err)
	}
	if count != 0 {
		t.Errorf("there are %d templates, want none", count)
	}
}

// TestNewTenantStartsFromTheTemplateAndExplicitOptionsWin covers the PHP
// testANewTenantStartsFromTheTemplateAndExplicitOptionsWin: a new tenant
// carries the template's name, theme and settings, the explicit --accent wins
// over the template's, and the demo arguments carry the template's users and
// theme with the explicit accent.
func TestNewTenantStartsFromTheTemplateAndExplicitOptionsWin(t *testing.T) {
	client, fakes := newCreateClient(t)

	client.Command("ulams:tenant:template policy-academy --name='Policy academy' --theme=coffee --accent=#C2552D --users=2 --set=AI_DRIVER=fake").AssertSuccessful()
	client.Command("ulams:tenant:create acme --template=policy-academy --accent=#112233").AssertSuccessful()

	ctx := boundedContext(t, client.Context())

	tenant := createTenantRow(t, ctx, "acme")
	if tenant.Name != "Policy academy" {
		t.Errorf("the name is %q, want the template's", tenant.Name)
	}
	if tenant.Theme == nil || *tenant.Theme != "coffee" {
		t.Errorf("the theme is %v, want the template's coffee", tenant.Theme)
	}
	if tenant.Accent == nil || *tenant.Accent != "#112233" {
		t.Errorf("the accent is %v, want the explicit #112233", tenant.Accent)
	}
	if tenant.EnvOverrides == nil || tenant.EnvOverrides.Value["AI_DRIVER"] != "fake" {
		t.Errorf("the env overrides are %v, want the template's", tenant.EnvOverrides)
	}

	demoArgs := seedDemoArgs(fakes)
	for _, want := range []string{"--users=2", "--theme=coffee", "--accent=#112233"} {
		if !slices.Contains(demoArgs, want) {
			t.Errorf("the demo arguments %v do not contain %q", demoArgs, want)
		}
	}
}

// TestTheUsersOptionBeatsTheTemplate covers the PHP
// testTheUsersOptionBeatsTheTemplate: the explicit --users wins over the
// template's users count.
func TestTheUsersOptionBeatsTheTemplate(t *testing.T) {
	client, fakes := newCreateClient(t)

	client.Command("ulams:tenant:template policy-academy --users=2").AssertSuccessful()
	client.Command("ulams:tenant:create acme --template=policy-academy --users=0").AssertSuccessful()

	demoArgs := seedDemoArgs(fakes)
	if !slices.Contains(demoArgs, "--users=0") {
		t.Errorf("the demo arguments %v do not contain --users=0", demoArgs)
	}
}

// TestTemplateNeverChangesAnExistingTenant covers the PHP
// testATemplateNeverChangesAnExistingTenant: a template is the starting point
// of a tenant that does not exist yet; an existing tenant keeps its name,
// theme and settings.
func TestTemplateNeverChangesAnExistingTenant(t *testing.T) {
	client, _ := newCreateClient(t)

	client.Command("ulams:tenant:create acme --name='Acme Academy' --theme=nightsky").AssertSuccessful()
	client.Command("ulams:tenant:template policy-academy --name='Policy academy' --theme=coffee --set=AI_DRIVER=fake").AssertSuccessful()
	client.Command("ulams:tenant:create acme --template=policy-academy").AssertSuccessful()

	ctx := boundedContext(t, client.Context())

	tenant := createTenantRow(t, ctx, "acme")
	if tenant.Name != "Acme Academy" {
		t.Errorf("the name is %q, want the existing tenant's", tenant.Name)
	}
	if tenant.Theme == nil || *tenant.Theme != "nightsky" {
		t.Errorf("the theme is %v, want the existing tenant's nightsky", tenant.Theme)
	}
	if tenant.EnvOverrides != nil {
		t.Errorf("the env overrides are %v, want none", tenant.EnvOverrides)
	}
}

// TestUnknownTemplateStopsBeforeAnythingIsCreated covers the PHP
// testAnUnknownTemplateStopsBeforeAnythingIsCreated: an unknown template
// refuses the create before a tenant row or a provisioning step exists.
func TestUnknownTemplateStopsBeforeAnythingIsCreated(t *testing.T) {
	client, fakes := newCreateClient(t)

	client.Command("ulams:tenant:create acme --template=nope").
		AssertFailed().
		AssertErrorOutputContains("Unknown tenant template 'nope'")

	ctx := boundedContext(t, client.Context())

	if _, err := model.Query[tenancy.Tenant]().WhereEq("slug", "acme").First(ctx); err == nil {
		t.Error("the acme tenant row exists, want none")
	}
	if len(fakes.commands.calls) != 0 {
		t.Errorf("the tenant commands ran %v, want none", fakes.commands.names())
	}
}

// TestChangingATemplateLaterLeavesTheTenantsMadeFromItAlone covers the PHP
// testChangingATemplateLaterLeavesTheTenantsMadeFromItAlone: changing and
// deleting a template never changes the tenants made from it.
func TestChangingATemplateLaterLeavesTheTenantsMadeFromItAlone(t *testing.T) {
	client, _ := newCreateClient(t)

	client.Command("ulams:tenant:template policy-academy --theme=coffee").AssertSuccessful()
	client.Command("ulams:tenant:create acme --template=policy-academy").AssertSuccessful()
	client.Command("ulams:tenant:template policy-academy --theme=nightsky").AssertSuccessful()
	client.Command("ulams:tenant:template policy-academy --delete").AssertSuccessful()

	ctx := boundedContext(t, client.Context())

	tenant := createTenantRow(t, ctx, "acme")
	if tenant.Theme == nil || *tenant.Theme != "coffee" {
		t.Errorf("the theme is %v, want the coffee the tenant was made with", tenant.Theme)
	}
}

// TestTemplateCommandSettingsAreEncryptedAtRest covers the PHP
// testTemplateSettingsAreEncryptedAtRest: the raw env_overrides column does
// not carry the plain setting value.
func TestTemplateCommandSettingsAreEncryptedAtRest(t *testing.T) {
	client, _ := newCreateClient(t)

	client.Command("ulams:tenant:template policy-academy --set=AI_DRIVER=fake").AssertSuccessful()

	ctx := boundedContext(t, client.Context())

	raw, err := db.SelectOne[string](ctx, "select env_overrides from tenant_templates where slug = ?", "policy-academy")
	if err != nil {
		t.Fatalf("reading the raw env_overrides: %v", err)
	}
	if strings.Contains(raw, "fake") {
		t.Errorf("the raw env_overrides %q carries the plain value, want it encrypted", raw)
	}
}

// newDerivedClient builds the test application the PHP DerivedTenantTest's
// setUp does: the provisioner fakes, the recording tenant commands, a dead
// Redis and the parent tenant acme created with --users=0.
func newDerivedClient(t *testing.T) (*laraveltest.Client, *createFakes) {
	t.Helper()

	client, fakes := newCreateClient(t, deadRedisEnv())
	client.Command("ulams:tenant:create acme --users=0").AssertSuccessful()

	return client, fakes
}

// derive runs the ulams:tenant:create command the PHP DerivedTenantTest's
// derive helper does: a tenant created from acme for a purpose and a
// reference, requested by the owner.
func derive(t *testing.T, client *laraveltest.Client, slug, reference string) {
	t.Helper()

	client.Command(fmt.Sprintf(
		"ulams:tenant:create %s --users=0 --derived-from=acme --purpose=policy_department --reference=%s --requested-by=owner@example.test",
		slug, reference,
	)).AssertSuccessful()
}

// deriveLine builds the command line the PHP derive helper builds, for the
// tests that expect a refusal.
func deriveLine(slug, reference string) string {
	return fmt.Sprintf(
		"ulams:tenant:create %s --users=0 --derived-from=acme --purpose=policy_department --reference=%s --requested-by=owner@example.test",
		slug, reference,
	)
}

// clearRedisPrefix empties the tenant's Redis prefix so the delete's purge
// answers zero without dialing: the test environment has no Redis server and
// the go-redis pool keeps dialing an unreachable server until the context's
// deadline (the pattern of TestDeleteWithDerivedChildren and
// TestDeleteRequiresForceAndRemovesEverything). It also proves the tenant row
// exists.
func clearRedisPrefix(t *testing.T, ctx context.Context, slug string) {
	t.Helper()

	tenant := createTenantRow(t, ctx, slug)
	tenant.RedisPrefix = ""
	if err := model.Save(ctx, &tenant); err != nil {
		t.Fatalf("clearing the redis prefix of %s: %v", slug, err)
	}
}

// TestDerivedTenantIsRecordedWithWhoAskedAndForWhat covers the PHP
// testADerivedTenantIsRecordedWithWhoAskedAndForWhat: the ledger row carries
// the tenant, the parent, the purpose, the reference, the requester and the
// active status, and the derived tenant is active.
func TestDerivedTenantIsRecordedWithWhoAskedAndForWhat(t *testing.T) {
	client, _ := newDerivedClient(t)

	client.Command(deriveLine("acmesales", "policy-1:variant-1")).AssertSuccessful()

	ctx := boundedContext(t, client.Context())

	rows, err := model.Query[tenancy.TenantDerivation]().Get(ctx)
	if err != nil {
		t.Fatalf("reading the derivations: %v", err)
	}
	if len(rows) != 1 {
		t.Fatalf("there are %d derivation rows, want 1", len(rows))
	}
	row := rows[0]
	if row.TenantSlug != "acmesales" || row.ParentSlug != "acme" {
		t.Errorf("the derivation is %+v", row)
	}
	if row.Purpose != "policy_department" || row.Reference != "policy-1:variant-1" {
		t.Errorf("the derivation is %+v", row)
	}
	if row.RequestedBy == nil || *row.RequestedBy != "owner@example.test" {
		t.Errorf("the derivation lost the requester: %+v", row)
	}
	if row.Status != tenancy.DerivationActive {
		t.Errorf("the derivation status is %q, want active", row.Status)
	}

	tenant := createTenantRow(t, ctx, "acmesales")
	if tenant.Status != tenancy.StatusActive {
		t.Errorf("the tenant status is %q, want active", tenant.Status)
	}
}

// TestAskingAgainForTheSameReferenceResumesTheSameTenantAndRecordsItOnce
// covers the PHP
// testAskingAgainForTheSameReferenceResumesTheSameTenantAndRecordsItOnce: the
// same reference for the same tenant resumes it, the ledger keeps one row and
// the finished provisioning steps are skipped.
func TestAskingAgainForTheSameReferenceResumesTheSameTenantAndRecordsItOnce(t *testing.T) {
	client, fakes := newDerivedClient(t)

	derive(t, client, "acmesales", "policy-1:variant-1")
	creates := len(fakes.commands.calls)

	derive(t, client, "acmesales", "policy-1:variant-1")

	ctx := boundedContext(t, client.Context())

	derivations, err := model.Query[tenancy.TenantDerivation]().Count(ctx)
	if err != nil {
		t.Fatalf("counting the derivations: %v", err)
	}
	if derivations != 1 {
		t.Errorf("there are %d derivation rows, want 1", derivations)
	}

	tenants, err := model.Query[tenancy.Tenant]().WhereEq("slug", "acmesales").Count(ctx)
	if err != nil {
		t.Fatalf("counting the tenants: %v", err)
	}
	if tenants != 1 {
		t.Errorf("there are %d acmesales tenant rows, want 1", tenants)
	}

	if len(fakes.commands.calls) != creates {
		t.Errorf("the tenant commands ran %d times in total, want the finished steps skipped", len(fakes.commands.calls))
	}
}

// TestAReferenceHasOneTenantAndATenantHasOnePurpose covers the PHP
// testAReferenceHasOneTenantAndATenantHasOnePurpose: the same reference for
// another tenant is refused, and a tenant that serves one purpose cannot take
// another.
func TestAReferenceHasOneTenantAndATenantHasOnePurpose(t *testing.T) {
	client, _ := newDerivedClient(t)

	derive(t, client, "acmesales", "policy-1:variant-1")

	client.Command(deriveLine("acmeother", "policy-1:variant-1")).
		AssertFailed().
		AssertErrorOutputContains("already has the tenant 'acmesales'")

	client.Command(deriveLine("acmesales", "policy-2:variant-1")).
		AssertFailed().
		AssertErrorOutputContains("created for another purpose")

	ctx := boundedContext(t, client.Context())

	if _, err := model.Query[tenancy.Tenant]().WhereEq("slug", "acmeother").First(ctx); err == nil {
		t.Error("the acmeother tenant row exists, want none")
	}

	derivations, err := model.Query[tenancy.TenantDerivation]().Count(ctx)
	if err != nil {
		t.Fatalf("counting the derivations: %v", err)
	}
	if derivations != 1 {
		t.Errorf("there are %d derivation rows, want 1", derivations)
	}
}

// TestAParentCannotGoOverItsQuota covers the PHP
// testAParentCannotGoOverItsQuota: the parent refuses more active derivations
// than ulams_tenancy.derived.max_per_parent, before a tenant row exists.
func TestAParentCannotGoOverItsQuota(t *testing.T) {
	t.Setenv("TENANCY_MAX_DERIVED_PER_PARENT", "2")

	client, _ := newDerivedClient(t)

	derive(t, client, "acmea", "r1")
	derive(t, client, "acmeb", "r2")

	client.Command(deriveLine("acmec", "r3")).
		AssertFailed().
		AssertErrorOutputContains("the limit is 2")

	ctx := boundedContext(t, client.Context())

	if _, err := model.Query[tenancy.Tenant]().WhereEq("slug", "acmec").First(ctx); err == nil {
		t.Error("the acmec tenant row exists, want none")
	}

	derivations, err := model.Query[tenancy.TenantDerivation]().Count(ctx)
	if err != nil {
		t.Fatalf("counting the derivations: %v", err)
	}
	if derivations != 2 {
		t.Errorf("there are %d derivation rows, want 2", derivations)
	}
}

// TestADerivedTenantCannotCreateTenantsAndTheParentMustExist covers the PHP
// testADerivedTenantCannotCreateTenantsAndTheParentMustExist: no chains, the
// parent must exist, and --purpose without --derived-from is refused.
func TestADerivedTenantCannotCreateTenantsAndTheParentMustExist(t *testing.T) {
	client, _ := newDerivedClient(t)

	derive(t, client, "acmesales", "r1")

	client.Command("ulams:tenant:create grandchild --derived-from=acmesales --purpose=policy_department --reference=r").
		AssertFailed().
		AssertErrorOutputContains("cannot create tenants")

	client.Command("ulams:tenant:create orphan --derived-from=nobody --purpose=policy_department --reference=r").
		AssertFailed().
		AssertErrorOutputContains("'nobody' does not exist")

	client.Command("ulams:tenant:create loose --purpose=policy_department").
		AssertFailed().
		AssertErrorOutputContains("go with --derived-from")
}

// TestARefusedOptionLeavesNoRecordBehind covers the PHP
// testARefusedOptionLeavesNoRecordBehind: when the provisioning input is
// refused after the ledger row was written, the row is rolled back and no
// tenant row exists.
func TestARefusedOptionLeavesNoRecordBehind(t *testing.T) {
	client, _ := newDerivedClient(t)

	client.Command(deriveLine("acmesales", "r1") + " --accent=red").AssertFailed()

	ctx := boundedContext(t, client.Context())

	derivations, err := model.Query[tenancy.TenantDerivation]().Count(ctx)
	if err != nil {
		t.Fatalf("counting the derivations: %v", err)
	}
	if derivations != 0 {
		t.Errorf("there are %d derivation rows, want none", derivations)
	}

	if _, err := model.Query[tenancy.Tenant]().WhereEq("slug", "acmesales").First(ctx); err == nil {
		t.Error("the acmesales tenant row exists, want none")
	}
}

// TestAParentWithDerivedTenantsIsNotDeletedUnlessTheyGoWithIt covers the PHP
// testAParentWithDerivedTenantsIsNotDeletedUnlessTheyGoWithIt: a parent with
// derived tenants is refused without --with-derived, and with it the derived
// tenants go first and the ledger keeps the deleted record.
func TestAParentWithDerivedTenantsIsNotDeletedUnlessTheyGoWithIt(t *testing.T) {
	client, _ := newDerivedClient(t)

	derive(t, client, "acmesales", "r1")

	client.Command("ulams:tenant:delete acme --force").
		AssertFailed().
		AssertErrorOutputContains("has tenants created from it")

	ctx := boundedContext(t, client.Context())

	// The empty Redis prefixes keep the delete's purge from dialing the
	// unreachable test Redis, which would outlast this test's context.
	clearRedisPrefix(t, ctx, "acme")
	clearRedisPrefix(t, ctx, "acmesales")

	client.Command("ulams:tenant:delete acme --force --with-derived").AssertSuccessful()

	assertTenantGone(t, ctx, "acme")
	assertTenantGone(t, ctx, "acmesales")

	rows, err := model.Query[tenancy.TenantDerivation]().Get(ctx)
	if err != nil {
		t.Fatalf("reading the derivations: %v", err)
	}
	if len(rows) != 1 || rows[0].Status != tenancy.DerivationDeleted {
		t.Errorf("the ledger holds %+v, want the single deleted record", rows)
	}
}

// TestDeletingADerivedTenantKeepsTheRecordAndFreesTheQuotaAndTheReference
// covers the PHP
// testDeletingADerivedTenantKeepsTheRecordAndFreesTheQuotaAndTheReference:
// deleting a derived tenant keeps the ledger row as the deleted record, and
// the freed quota and reference let the same tenant be derived again.
func TestDeletingADerivedTenantKeepsTheRecordAndFreesTheQuotaAndTheReference(t *testing.T) {
	t.Setenv("TENANCY_MAX_DERIVED_PER_PARENT", "1")

	client, _ := newDerivedClient(t)

	derive(t, client, "acmesales", "r1")

	ctx := boundedContext(t, client.Context())

	// The empty Redis prefix keeps the delete's purge from dialing the
	// unreachable test Redis, which would outlast this test's context.
	clearRedisPrefix(t, ctx, "acmesales")

	client.Command("ulams:tenant:delete acmesales --force").AssertSuccessful()

	rows, err := model.Query[tenancy.TenantDerivation]().Get(ctx)
	if err != nil {
		t.Fatalf("reading the derivations: %v", err)
	}
	if len(rows) != 1 {
		t.Fatalf("there are %d derivation rows, want 1", len(rows))
	}
	if rows[0].Status != tenancy.DerivationDeleted {
		t.Errorf("the status is %q, want deleted", rows[0].Status)
	}
	if rows[0].DeletedAt == nil {
		t.Error("the deleted derivation carries no deleted_at")
	}

	// The freed quota and reference let the same tenant be derived again.
	derive(t, client, "acmesales", "r1")

	rows, err = model.Query[tenancy.TenantDerivation]().Get(ctx)
	if err != nil {
		t.Fatalf("reading the derivations: %v", err)
	}
	if len(rows) != 1 || rows[0].Status != tenancy.DerivationActive {
		t.Errorf("the ledger holds %+v, want the single active record", rows)
	}
}