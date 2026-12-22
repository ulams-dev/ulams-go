package tenancy_test

import (
	"testing"

	"app/tenancy"
	"app/tests"
)

// TestCommandRunnerFromResolvesTheDefault covers the wiring the task
// requires: the package registers the default TenantCommandRunner as an
// application service and CommandRunnerFrom reads it back. The default is
// the not-wired-yet stub until task 101105 replaces it with the in-process
// runner, so it answers an error.
func TestCommandRunnerFromResolvesTheDefault(t *testing.T) {
	client := tests.New(t)

	runner := tenancy.CommandRunnerFrom(client.Context())
	if runner == nil {
		t.Fatal("CommandRunnerFrom answered nil, want the registered default")
	}

	out, err := runner.Run(client.Context(), "a.test", []string{"list"})
	if err == nil {
		t.Fatalf("the default runner answered %q, want the not-wired-yet error", out)
	}
}