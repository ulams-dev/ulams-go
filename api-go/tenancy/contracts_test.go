package tenancy_test

import (
	"testing"

	"app/tenancy"
	"app/tests"
)

// TestCommandRunnerFromResolvesTheDefault covers the wiring the task
// requires: the package registers the in-process TenantCommandRunner as an
// application service and CommandRunnerFrom reads it back. The runner
// resolves the tenant by host, so a host no tenant answers gets an error;
// command_runner_test.go covers the runner against a real tenant.
func TestCommandRunnerFromResolvesTheDefault(t *testing.T) {
	client := tests.New(t)

	runner := tenancy.CommandRunnerFrom(client.Context())
	if runner == nil {
		t.Fatal("CommandRunnerFrom answered nil, want the registered default")
	}

	out, err := runner.Run(client.Context(), "a.test", []string{"list"})
	if err == nil {
		t.Fatalf("the runner answered %q for an unregistered host, want an error", out)
	}
}