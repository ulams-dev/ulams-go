package tenancy_test

import (
	"context"
	"testing"
	"time"

	"go.laravel.com/laraveltest"
	"go.laravel.com/crypt"
	"go.laravel.com/model"

	"app/tenancy"
)

// deadRedisEnv points both Redis connections at a port nothing listens on, so
// the Delete tests exercise the deployment without a Redis server: the purge
// answers zero instead of hanging over an unreachable server.
func deadRedisEnv() laraveltest.Option {
	return laraveltest.Env(map[string]string{"REDIS_URL": "redis://127.0.0.1:16379"})
}

// boundedContext returns the client context with a deadline, so a Redis dial
// that never answers cannot wedge the test: the go-redis pool retries dials
// until the context's deadline (port/packages/tenancy/deviations.md).
//
// The deadline is generous (two minutes) because it is wall-clock from
// creation while the test's slow `ulams:tenant:create`/`delete` commands run
// on the unbounded client context: under the full suite's parallel load those
// commands take tens of seconds, and a tight deadline expired before the
// test's own queries ran (the TestDeletingATenantTakesItsChannelOffSale
// context-deadline failure). Two minutes still bounds a hanging dial, the
// purpose the deadline carries.
func boundedContext(t *testing.T, ctx context.Context) context.Context {
	t.Helper()

	bounded, cancel := context.WithTimeout(ctx, 120*time.Second)
	t.Cleanup(cancel)

	return bounded
}

// The lifecycle tests drive Prepare, ApplyEnv and Delete against the fakes the
// provisioner tests install, following the PHP TenantLifecycle tests.

// TestPrepareTemplateStartingPoint covers the PHP prepare template rule: a
// template is the starting point of a tenant that does not exist yet, so the
// new tenant carries the template's name, theme, accent, demo flag and env
// overrides.
func TestPrepareTemplateStartingPoint(t *testing.T) {
	client := newFakeClient(t, fakePackage{
		database: &fakeDatabase{},
		buckets:  &fakeBucket{},
		domains:  &fakeDomain{base: t.TempDir()},
	})
	ctx := client.Context()

	template := tenancy.TenantTemplate{
		Slug:         "school-template",
		Name:         "School Template",
		Theme:        strPtr("school"),
		Accent:       strPtr("#123456"),
		Demo:         true,
		EnvOverrides: &crypt.Encrypted[map[string]string]{Value: map[string]string{"AI_MODEL_DEFAULT": "school-model"}},
	}
	if err := model.Create(ctx, &template); err != nil {
		t.Fatalf("creating the template: %v", err)
	}

	tenant, err := tenancy.Prepare(ctx, "newtenant", tenancy.PrepareOptions{Template: strPtr("school-template")}, nil)
	if err != nil {
		t.Fatalf("preparing from the template: %v", err)
	}

	if tenant.Name != "School Template" {
		t.Errorf("the name is %q, want the template's name", tenant.Name)
	}
	if tenant.Theme == nil || *tenant.Theme != "school" {
		t.Errorf("the theme is %v, want the template's theme", tenant.Theme)
	}
	if tenant.Accent == nil || *tenant.Accent != "#123456" {
		t.Errorf("the accent is %v, want the template's accent", tenant.Accent)
	}
	if !tenant.Demo {
		t.Error("the demo flag is false, want the template's demo flag")
	}
	if tenant.EnvOverrides == nil || tenant.EnvOverrides.Value["AI_MODEL_DEFAULT"] != "school-model" {
		t.Errorf("the env overrides are %v, want the template's overrides", tenant.EnvOverrides)
	}
}

// TestPrepareExplicitOptionsWinOverTemplate covers the rule that the explicit
// options win over the template for a tenant that does not exist yet.
func TestPrepareExplicitOptionsWinOverTemplate(t *testing.T) {
	client := newFakeClient(t, fakePackage{
		database: &fakeDatabase{},
		buckets:  &fakeBucket{},
		domains:  &fakeDomain{base: t.TempDir()},
	})
	ctx := client.Context()

	template := tenancy.TenantTemplate{
		Slug:  "school-template",
		Name:  "School Template",
		Theme: strPtr("school"),
	}
	if err := model.Create(ctx, &template); err != nil {
		t.Fatalf("creating the template: %v", err)
	}

	tenant, err := tenancy.Prepare(ctx, "newtenant", tenancy.PrepareOptions{
		Template: strPtr("school-template"),
		Name:     strPtr("Chosen Name"),
		Theme:    strPtr("chosen"),
	}, nil)
	if err != nil {
		t.Fatalf("preparing from the template: %v", err)
	}

	if tenant.Name != "Chosen Name" {
		t.Errorf("the name is %q, want the explicit name", tenant.Name)
	}
	if tenant.Theme == nil || *tenant.Theme != "chosen" {
		t.Errorf("the theme is %v, want the explicit theme", tenant.Theme)
	}
}

// TestPrepareForgetsEnvAndDemoWhenNameChanges covers the PHP prepare redo
// rule: the display name and theme live in the env file and the settings
// table, so changing them forgets the env and demo steps.
func TestPrepareForgetsEnvAndDemoWhenNameChanges(t *testing.T) {
	client := newFakeClient(t, fakePackage{
		database: &fakeDatabase{},
		buckets:  &fakeBucket{},
		domains:  &fakeDomain{base: t.TempDir()},
	})
	ctx := client.Context()
	tenant := createProvisionTenant(t, ctx, "forgettest")

	for _, step := range []string{tenancy.StepDatabase, tenancy.StepEnv, tenancy.StepDemo} {
		if err := tenant.MarkCompleted(ctx, step); err != nil {
			t.Fatalf("marking %s: %v", step, err)
		}
	}

	updated, err := tenancy.Prepare(ctx, "forgettest", tenancy.PrepareOptions{Name: strPtr("New Name")}, nil)
	if err != nil {
		t.Fatalf("preparing: %v", err)
	}

	if updated.Name != "New Name" {
		t.Errorf("the name is %q, want New Name", updated.Name)
	}
	if updated.HasCompleted(tenancy.StepEnv) {
		t.Error("the env step was not forgotten after the name change")
	}
	if updated.HasCompleted(tenancy.StepDemo) {
		t.Error("the demo step was not forgotten after the name change")
	}
	if !updated.HasCompleted(tenancy.StepDatabase) {
		t.Error("the database step was forgotten, want it kept")
	}
}

// TestPrepareForgetsEnvWhenOnlyDemoChanges covers the rule that DEMO_MODE
// lives in the env file only, so changing only the demo flag forgets the env
// step and keeps the demo step.
func TestPrepareForgetsEnvWhenOnlyDemoChanges(t *testing.T) {
	client := newFakeClient(t, fakePackage{
		database: &fakeDatabase{},
		buckets:  &fakeBucket{},
		domains:  &fakeDomain{base: t.TempDir()},
	})
	ctx := client.Context()
	tenant := createProvisionTenant(t, ctx, "forgetdemo")

	for _, step := range []string{tenancy.StepEnv, tenancy.StepDemo} {
		if err := tenant.MarkCompleted(ctx, step); err != nil {
			t.Fatalf("marking %s: %v", step, err)
		}
	}

	updated, err := tenancy.Prepare(ctx, "forgetdemo", tenancy.PrepareOptions{Demo: strPtr("on")}, nil)
	if err != nil {
		t.Fatalf("preparing: %v", err)
	}

	if !updated.Demo {
		t.Error("the demo flag is false, want true")
	}
	if updated.HasCompleted(tenancy.StepEnv) {
		t.Error("the env step was not forgotten after the demo change")
	}
	if !updated.HasCompleted(tenancy.StepDemo) {
		t.Error("the demo step was forgotten, want it kept")
	}
}

// TestPrepareRedoSteps covers the --redo rule: the named steps are forgotten
// and an unknown step name is the invalid-argument error.
func TestPrepareRedoSteps(t *testing.T) {
	client := newFakeClient(t, fakePackage{
		database: &fakeDatabase{},
		buckets:  &fakeBucket{},
		domains:  &fakeDomain{base: t.TempDir()},
	})
	ctx := client.Context()
	tenant := createProvisionTenant(t, ctx, "redotest")

	if err := tenant.MarkCompleted(ctx, tenancy.StepEnv); err != nil {
		t.Fatalf("marking the env step: %v", err)
	}

	updated, err := tenancy.Prepare(ctx, "redotest", tenancy.PrepareOptions{}, []string{tenancy.StepEnv})
	if err != nil {
		t.Fatalf("preparing with redo: %v", err)
	}
	if updated.HasCompleted(tenancy.StepEnv) {
		t.Error("the env step was not forgotten by --redo")
	}

	if _, err := tenancy.Prepare(ctx, "redotest", tenancy.PrepareOptions{}, []string{"not_a_step"}); err == nil {
		t.Error("the unknown redo step was accepted, want the invalid-argument error")
	}
}

// TestPrepareRejectsInvalidOptions covers the PHP prepare validation: a bad
// slug, theme, accent, demo value, short database password or unknown template
// is the invalid-argument error.
func TestPrepareRejectsInvalidOptions(t *testing.T) {
	client := newFakeClient(t, fakePackage{
		database: &fakeDatabase{},
		buckets:  &fakeBucket{},
		domains:  &fakeDomain{base: t.TempDir()},
	})
	ctx := client.Context()

	if _, err := tenancy.Prepare(ctx, "A", tenancy.PrepareOptions{}, nil); err == nil {
		t.Error("the invalid slug was accepted")
	}
	if _, err := tenancy.Prepare(ctx, "validslug", tenancy.PrepareOptions{Theme: strPtr("bad theme!")}, nil); err == nil {
		t.Error("the invalid theme was accepted")
	}
	if _, err := tenancy.Prepare(ctx, "validslug", tenancy.PrepareOptions{Accent: strPtr("red")}, nil); err == nil {
		t.Error("the invalid accent was accepted")
	}
	if _, err := tenancy.Prepare(ctx, "validslug", tenancy.PrepareOptions{Demo: strPtr("maybe")}, nil); err == nil {
		t.Error("the invalid demo value was accepted")
	}
	if _, err := tenancy.Prepare(ctx, "validslug", tenancy.PrepareOptions{DBPassword: strPtr("short")}, nil); err == nil {
		t.Error("the short database password was accepted")
	}
	if _, err := tenancy.Prepare(ctx, "validslug", tenancy.PrepareOptions{Template: strPtr("missing-template")}, nil); err == nil {
		t.Error("the unknown template was accepted")
	}
}

// TestApplyEnvAllowList covers the PHP applyEnv: an allow-listed key is set,
// a key outside the allow-list or an empty value is the invalid-argument
// error, and an unset key is removed.
func TestApplyEnvAllowList(t *testing.T) {
	client := newFakeClient(t, fakePackage{
		database: &fakeDatabase{},
		buckets:  &fakeBucket{},
		domains:  &fakeDomain{base: t.TempDir()},
	})
	ctx := client.Context()
	tenant := createProvisionTenant(t, ctx, "envtest")

	updated, err := tenancy.ApplyEnv(ctx, &tenant, map[string]string{"AI_MODEL_DEFAULT": "my-model"}, nil)
	if err != nil {
		t.Fatalf("applying the env override: %v", err)
	}
	if updated.EnvOverrides == nil || updated.EnvOverrides.Value["AI_MODEL_DEFAULT"] != "my-model" {
		t.Errorf("the override is %v, want AI_MODEL_DEFAULT=my-model", updated.EnvOverrides)
	}

	if _, err := tenancy.ApplyEnv(ctx, updated, map[string]string{"NOT_A_KEY": "x"}, nil); err == nil {
		t.Error("the key outside the allow-list was accepted")
	}
	if _, err := tenancy.ApplyEnv(ctx, updated, map[string]string{"AI_MODEL_DEFAULT": ""}, nil); err == nil {
		t.Error("the empty value was accepted")
	}

	updated, err = tenancy.ApplyEnv(ctx, updated, nil, []string{"AI_MODEL_DEFAULT"})
	if err != nil {
		t.Fatalf("unsetting the env override: %v", err)
	}
	if updated.EnvOverrides != nil {
		if _, ok := updated.EnvOverrides.Value["AI_MODEL_DEFAULT"]; ok {
			t.Error("the override was not unset")
		}
	}
}

// TestDeleteWithDerivedChildren covers the PHP delete: a tenant with tenants
// created from it is refused unless withDerived is set, and then the derived
// tenants go first and the row is deleted.
func TestDeleteWithDerivedChildren(t *testing.T) {
	client := newFakeClient(t, fakePackage{
		database: &fakeDatabase{},
		buckets:  &fakeBucket{},
		domains:  &fakeDomain{base: t.TempDir()},
	}, deadRedisEnv())
	ctx := boundedContext(t, client.Context())

	parent := createProvisionTenant(t, ctx, "deleteparent")
	child := createProvisionTenant(t, ctx, "deletechild")
	// The test environment has no Redis server and the go-redis pool keeps
	// dialing an unreachable server until the context's deadline, so an empty
	// redis prefix makes the purge answer zero without dialing. The child is
	// reloaded from the database inside Delete, so its row carries the empty
	// prefix too.
	parent.RedisPrefix = ""
	child.RedisPrefix = ""
	if err := model.Save(ctx, &parent); err != nil {
		t.Fatalf("clearing the parent's redis prefix: %v", err)
	}
	if err := model.Save(ctx, &child); err != nil {
		t.Fatalf("clearing the child's redis prefix: %v", err)
	}

	if _, err := tenancy.RegisterDerivation(ctx, "deletechild", "deleteparent", "academy", "ref-1", nil, nil); err != nil {
		t.Fatalf("registering the derivation: %v", err)
	}

	if err := tenancy.Delete(ctx, &parent, nil, false); err == nil {
		t.Error("the delete succeeded with derived children, want the refusal")
	}

	if err := tenancy.Delete(ctx, &parent, nil, true); err != nil {
		t.Fatalf("deleting with derived children: %v", err)
	}

	assertTenantGone(t, ctx, "deleteparent")
	assertTenantGone(t, ctx, "deletechild")
}

// TestDeleteWithoutDerivedChildren covers the PHP delete happy path: a tenant
// with no derived tenants is deprovisioned and its row deleted.
func TestDeleteWithoutDerivedChildren(t *testing.T) {
	client := newFakeClient(t, fakePackage{
		database: &fakeDatabase{},
		buckets:  &fakeBucket{},
		domains:  &fakeDomain{base: t.TempDir()},
	}, deadRedisEnv())
	ctx := boundedContext(t, client.Context())
	tenant := createProvisionTenant(t, ctx, "deletedirect")
	// No Redis in the test environment: an empty prefix makes the purge answer
	// zero without dialing (see TestDeleteWithDerivedChildren).
	tenant.RedisPrefix = ""
	if err := model.Save(ctx, &tenant); err != nil {
		t.Fatalf("clearing the redis prefix: %v", err)
	}

	if err := tenancy.Delete(ctx, &tenant, nil, false); err != nil {
		t.Fatalf("deleting the tenant: %v", err)
	}

	assertTenantGone(t, ctx, "deletedirect")
}

// assertTenantGone fails when a tenant row with the slug is still present.
func assertTenantGone(t *testing.T, ctx context.Context, slug string) {
	t.Helper()

	exists, err := model.Query[tenancy.Tenant]().WhereEq("slug", slug).Exists(ctx)
	if err != nil {
		t.Fatalf("checking the %s tenant: %v", slug, err)
	}
	if exists {
		t.Errorf("the %s tenant row still exists", slug)
	}
}