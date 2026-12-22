package tenancy_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	laravel "go.laravel.com"
	"go.laravel.com/console"
	"go.laravel.com/laraveltest"

	"app/tenancy"
	"app/tenancy/tenancytest"
	"app/tests"
)

// These tests port the PHP ProcessTenantCommandRunnerTest, adapted to the
// in-process runner: the Go runner does not spawn a child `php artisan`
// process, it resolves the tenant by host, binds it with tenancy.Run and
// calls the named command on the application. The PHP test's fake artisan
// script becomes a registered probe command; the env scrubbing (the PHP test
// testRunsArtisanForTheTenantWithoutInheritingPlatformEnv and
// testScrubsKeysOfBothEnvFiles) has no in-process counterpart: one process
// shares one environment, and a tenant's values come from its row's
// env_overrides, not from a child process's env.

// probeCommand prints the tenant bound to its context, standing in for the
// PHP test's artisan script that reports what it inherited.
type probeCommand struct{}

func (probeCommand) Name() string        { return "tenancy:probe" }
func (probeCommand) Description() string { return "Print the bound tenant" }

func (probeCommand) Run(ctx context.Context, c *console.Console) error {
	if tenant, ok := tenancy.From(ctx); ok {
		c.Line("tenant:" + tenant.Slug)
	} else {
		c.Line("tenant:none")
	}

	return nil
}

// failingCommand prints a line and then fails, standing in for the PHP test's
// artisan script that exits 3.
type failingCommand struct{}

func (failingCommand) Name() string        { return "tenancy:probe-fail" }
func (failingCommand) Description() string { return "Print a line, then fail" }

func (failingCommand) Run(ctx context.Context, c *console.Console) error {
	c.Line("probe output")

	return errors.New("probe failed")
}

// newRunnerClient builds the test application with the probe commands and two
// tenants provisioned, and answers the command runner and a context with a
// timeout: the runner talks to the database, so a hung connection must not
// wedge the test.
func newRunnerClient(t *testing.T) (tenancy.TenantCommandRunner, context.Context) {
	t.Helper()

	client := tests.New(t, laraveltest.OptionFunc(func(_ testing.TB, options *laravel.Options) {
		options.Commands = append(options.Commands, probeCommand{}, failingCommand{})
	}))
	tenancytest.TwoTenants(t, client)

	ctx, cancel := context.WithTimeout(client.Context(), 60*time.Second)
	t.Cleanup(cancel)

	return tenancy.CommandRunnerFrom(client.Context()), ctx
}

// TestCommandRunnerRunsTheCommandForTheTenant ports the PHP
// testRunsArtisanForTheTenantWithoutInheritingPlatformEnv: the command runs
// for the tenant that answers on the host — the probe prints the bound
// tenant's slug, which only tenancy.Run's binding can provide.
func TestCommandRunnerRunsTheCommandForTheTenant(t *testing.T) {
	runner, ctx := newRunnerClient(t)

	out, err := runner.Run(ctx, tenancytest.HostA, []string{"tenancy:probe"})
	if err != nil {
		t.Fatalf("the runner failed: %v", err)
	}
	if !strings.Contains(out, "tenant:a") {
		t.Errorf("the command ran for %q, want the tenant a.test answers on", out)
	}
}

// TestCommandRunnerFailureThrowsWithTheOutput ports the PHP
// testFailureThrowsWithTheOutput: a failing command answers an error carrying
// the command's output, the PHP RuntimeException.
func TestCommandRunnerFailureThrowsWithTheOutput(t *testing.T) {
	runner, ctx := newRunnerClient(t)

	out, err := runner.Run(ctx, tenancytest.HostA, []string{"tenancy:probe-fail"})
	if err == nil {
		t.Fatalf("the runner answered %q for a failing command, want an error", out)
	}
	if !strings.Contains(err.Error(), "probe output") {
		t.Errorf("the error does not carry the command output: %v", err)
	}
	if !strings.Contains(err.Error(), tenancytest.HostA) {
		t.Errorf("the error does not name the host: %v", err)
	}
}

// TestCommandRunnerUnknownHost covers the host resolution the PHP runner
// delegates to --domain: a host no tenant answers is an error, and the
// command does not run.
func TestCommandRunnerUnknownHost(t *testing.T) {
	runner, ctx := newRunnerClient(t)

	out, err := runner.Run(ctx, "nope.test", []string{"tenancy:probe"})
	if err == nil {
		t.Fatalf("the runner answered %q for an unknown host, want an error", out)
	}
	if !strings.Contains(err.Error(), "nope.test") {
		t.Errorf("the error does not name the host: %v", err)
	}
}