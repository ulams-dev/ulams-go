package tenancy_test

import (
	"context"
	"testing"

	"app/tenancy"
	"app/tests"
)

// The strPtr helper lives in models_test.go.

// TestUpgradeRegistryForScopeFiltersByScope covers the PHP UpgradeSteps::
// forScope: the steps scoped to both always run; the platform steps run for
// the platform and the tenant steps for tenants.
func TestUpgradeRegistryForScopeFiltersByScope(t *testing.T) {
	tenancy.Flush()
	t.Cleanup(tenancy.Flush)

	tenancy.Register("both_step", func(ctx context.Context, c *tenancy.UpgradeContext) (string, error) { return "", nil }, nil, true, tenancy.ScopeBoth, nil)
	tenancy.Register("platform_step", func(ctx context.Context, c *tenancy.UpgradeContext) (string, error) { return "", nil }, nil, true, tenancy.ScopePlatform, nil)
	tenancy.Register("tenant_step", func(ctx context.Context, c *tenancy.UpgradeContext) (string, error) { return "", nil }, nil, true, tenancy.ScopeTenant, nil)

	platform := names(tenancy.ForScope(true))
	if !equal(platform, []string{"both_step", "platform_step"}) {
		t.Errorf("the platform scope runs %v, want [both_step platform_step]", platform)
	}

	tenant := names(tenancy.ForScope(false))
	if !equal(tenant, []string{"both_step", "tenant_step"}) {
		t.Errorf("the tenant scope runs %v, want [both_step tenant_step]", tenant)
	}
}

// TestUpgradeRegistryCommandWrapper covers the PHP UpgradeSteps::command: the
// registered step's callback runs the named command with its arguments through
// the context's artisan, and requiresCommand turns the command into the step's
// RequiresCommand.
func TestUpgradeRegistryCommandWrapper(t *testing.T) {
	tenancy.Flush()
	t.Cleanup(tenancy.Flush)

	tenancy.Command("my_step", "my:command", []string{"--flag", "value"}, strPtr("1.0"), false, tenancy.ScopeBoth, true)

	steps := tenancy.All()
	if len(steps) != 1 {
		t.Fatalf("the registry carries %d steps, want 1", len(steps))
	}
	step := steps[0]
	if step.Name != "my_step" {
		t.Errorf("the step name is %q, want my_step", step.Name)
	}
	if step.Once {
		t.Error("the step is once, want every upgrade")
	}
	if step.Since == nil || *step.Since != "1.0" {
		t.Errorf("the step since is %v, want 1.0", step.Since)
	}
	if step.RequiresCommand == nil || *step.RequiresCommand != "my:command" {
		t.Errorf("the step requiresCommand is %v, want my:command", step.RequiresCommand)
	}

	// The callback runs the command through the context's artisan.
	var gotCommand string
	var gotArgs []string
	c := tenancy.NewUpgradeContext("target", strPtr("target.test"), func(ctx context.Context, command string, arguments []string) (string, error) {
		gotCommand = command
		gotArgs = arguments

		return "the output", nil
	})

	output, err := step.Callback(context.Background(), c)
	if err != nil {
		t.Fatalf("the step callback failed: %v", err)
	}
	if output != "the output" {
		t.Errorf("the step output is %q, want the artisan output", output)
	}
	if gotCommand != "my:command" {
		t.Errorf("the artisan ran %q, want my:command", gotCommand)
	}
	if !equal(gotArgs, []string{"--flag", "value"}) {
		t.Errorf("the artisan arguments are %v, want [--flag value]", gotArgs)
	}
}

// TestUpgradeRegistryOnceVsEvery covers the once flag: a step registered with
// once runs a single time per target, a step registered with every runs on
// every upgrade; the registry keeps the flag the caller gave.
func TestUpgradeRegistryOnceVsEvery(t *testing.T) {
	tenancy.Flush()
	t.Cleanup(tenancy.Flush)

	tenancy.Register("one_shot", func(ctx context.Context, c *tenancy.UpgradeContext) (string, error) { return "", nil }, nil, true, tenancy.ScopeBoth, nil)
	tenancy.Register("always", func(ctx context.Context, c *tenancy.UpgradeContext) (string, error) { return "", nil }, nil, false, tenancy.ScopeBoth, nil)

	byName := map[string]tenancy.UpgradeStep{}
	for _, step := range tenancy.All() {
		byName[step.Name] = step
	}

	if !byName["one_shot"].Once {
		t.Error("one_shot is not once, want once")
	}
	if byName["always"].Once {
		t.Error("always is once, want every upgrade")
	}
}

// TestDefaultUpgradeStepsFlags covers the PHP DefaultUpgradeSteps::register:
// the ten default steps in order, with their since, once, scope and
// requiresCommand flags.
func TestDefaultUpgradeStepsFlags(t *testing.T) {
	tenancy.RegisterDefaultUpgradeSteps()

	steps := tenancy.All()
	if len(steps) != 10 {
		t.Fatalf("the registry carries %d steps, want 10", len(steps))
	}

	want := []struct {
		name            string
		since           string
		once            bool
		scope           string
		requiresCommand string
	}{
		{"sync_env", "", false, tenancy.ScopePlatform, ""},
		{"h5p_export_config", "", false, tenancy.ScopePlatform, ""},
		{"migrate", "", false, tenancy.ScopeBoth, ""},
		{"permissions", "", false, tenancy.ScopeBoth, ""},
		{"commerce_channel", "", false, tenancy.ScopePlatform, ""},
		{"lti_keys", "", false, tenancy.ScopeBoth, "ulams:lti:rotate-keys"},
		{"cmi5_move_to_bucket", "0.2", true, tenancy.ScopeBoth, "cmi5:move-to-bucket"},
		{"meetings_purge_frames", "0.2", true, tenancy.ScopeBoth, "meetings:purge-frames"},
		{"disarm_legacy_social_passwords", "0.3", true, tenancy.ScopeBoth, "ulams:auth:disarm-legacy-social-passwords"},
		{"recreate_views", "0.2", true, tenancy.ScopeBoth, ""},
	}

	for i, w := range want {
		step := steps[i]
		if step.Name != w.name {
			t.Errorf("step %d is %q, want %q", i, step.Name, w.name)
		}
		if step.Once != w.once {
			t.Errorf("the step %q once is %v, want %v", w.name, step.Once, w.once)
		}
		if step.Scope != w.scope {
			t.Errorf("the step %q scope is %q, want %q", w.name, step.Scope, w.scope)
		}
		if step.Since == nil && w.since != "" {
			t.Errorf("the step %q has no since, want %q", w.name, w.since)
		}
		if step.Since != nil && *step.Since != w.since {
			t.Errorf("the step %q since is %q, want %q", w.name, *step.Since, w.since)
		}
		if step.RequiresCommand == nil && w.requiresCommand != "" {
			t.Errorf("the step %q has no requiresCommand, want %q", w.name, w.requiresCommand)
		}
		if step.RequiresCommand != nil && *step.RequiresCommand != w.requiresCommand {
			t.Errorf("the step %q requiresCommand is %q, want %q", w.name, *step.RequiresCommand, w.requiresCommand)
		}
	}
}

// TestCommandRegisteredAnswersForUnportedPackages covers the PHP
// UpgradeCommand's Artisan::all() check: a command the framework provides is
// registered, and a command of a package that is not ported yet is not. The
// upgrade command skips a step whose RequiresCommand is not registered.
func TestCommandRegisteredAnswersForUnportedPackages(t *testing.T) {
	client := tests.New(t)
	ctx := client.Context()

	if !tenancy.CommandRegistered(ctx, "migrate") {
		t.Error("the migrate command is not registered, want it")
	}
	if !tenancy.CommandRegistered(ctx, "db:seed") {
		t.Error("the db:seed command is not registered, want it")
	}
	if tenancy.CommandRegistered(ctx, "cmi5:move-to-bucket") {
		t.Error("the cmi5:move-to-bucket command is registered, want it not (cmi5 is not ported)")
	}
	if tenancy.CommandRegistered(ctx, "ulams:lti:rotate-keys") {
		t.Error("the ulams:lti:rotate-keys command is registered, want it not (lti is not ported)")
	}
	if tenancy.CommandRegistered(ctx, "meetings:purge-frames") {
		t.Error("the meetings:purge-frames command is registered, want it not (meetings is not ported)")
	}
}

// TestUpgradeContextIsPlatform covers the PHP UpgradeContext::isPlatform: the
// platform target has no host, a tenant target carries its api_host.
func TestUpgradeContextIsPlatform(t *testing.T) {
	platform := tenancy.UpgradeContextFor(tenancy.Platform, nil)
	if !platform.IsPlatform() {
		t.Error("the platform context is not reported as the platform")
	}

	tenant := tenancy.UpgradeContextFor("acme", strPtr("acme.test"))
	if tenant.IsPlatform() {
		t.Error("the tenant context is reported as the platform")
	}
	if tenant.Host == nil || *tenant.Host != "acme.test" {
		t.Errorf("the tenant context host is %v, want acme.test", tenant.Host)
	}
}

// names returns the step names in order.
func names(steps []tenancy.UpgradeStep) []string {
	out := make([]string, 0, len(steps))
	for _, step := range steps {
		out = append(out, step.Name)
	}

	return out
}

// equal reports whether two string slices carry the same values in order.
func equal(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}

	return true
}