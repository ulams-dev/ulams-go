package tenancy_test

import (
	"context"
	"testing"
	"time"

	"go.laravel.com/config"
	"go.laravel.com/model"
	"go.laravel.com/queue"

	"app/tenancy"
	"app/tests"
)

// The fakes (fakePackage, newFakeClient, createProvisionTenant,
// tenantDBConfig) live in provisioner_test.go; the job tests install them the
// same way the provisioner tests do.

// startOperation records a tenant operation for the job tests, the PHP
// PlatformTenantController creating the operation before it dispatches the
// job. steps is the list of step names the operation starts with.
func startOperation(t *testing.T, ctx context.Context, kind, tenantSlug string, steps []string) tenancy.TenantOperation {
	t.Helper()

	operation, err := tenancy.StartOperation(ctx, kind, tenantSlug, steps, nil, nil)
	if err != nil {
		t.Fatalf("starting the %s operation: %v", kind, err)
	}

	return operation
}

// reloadTenant reads the tenant row back from the platform database.
func reloadTenant(t *testing.T, ctx context.Context, id int64) tenancy.Tenant {
	t.Helper()

	tenant, err := model.Find[tenancy.Tenant](ctx, id)
	if err != nil {
		t.Fatalf("reloading the tenant: %v", err)
	}

	return tenant
}

// TestProvisionTenantJobRunsTheProvisionerAndRecordsTheOperation covers the
// PHP ProvisionTenantJob happy path: the job runs the provisioner, the step
// reporter lands every step on the operation, the operation ends succeeded and
// the tenant ends active.
func TestProvisionTenantJobRunsTheProvisionerAndRecordsTheOperation(t *testing.T) {
	client := newFakeClient(t, fakePackage{
		database:   &fakeDatabase{},
		buckets:    &fakeBucket{},
		domains:    &fakeDomain{base: t.TempDir()},
		identities: &fakeIdentities{keys: map[string][]string{}},
		commerce:   &fakeCommerce{on: true, channels: map[string]fakeChannel{}},
		commands: map[string]tenancy.TenantCommand{
			"ulams:lti:rotate-keys":  func(ctx context.Context, args []string) error { return nil },
			"ulams:tenant:seed-demo": func(ctx context.Context, args []string) error { return nil },
		},
	})
	ctx := client.Context()
	tenant := createProvisionTenant(t, ctx, "order")
	operation := startOperation(t, ctx, tenancy.KindCreate, tenant.Slug, tenancy.Steps)

	client.Attempt(tenancy.ProvisionTenantJob{OperationID: operation.ID, Users: 5}).AssertSucceeded()

	found := reloadOperation(t, ctx, operation.ID)
	if found.Status != tenancy.StatusSucceeded {
		t.Errorf("the operation status is %q, want %q", found.Status, tenancy.StatusSucceeded)
	}
	if found.Error != nil {
		t.Errorf("the succeeded operation carries an error: %q", *found.Error)
	}
	if found.FinishedAt == nil {
		t.Error("the succeeded operation has no finished_at")
	}

	// Every provisioner step is recorded on the operation as succeeded: the
	// reporter landed each (step, running) and (step, done) pair.
	steps := found.Steps.V
	if len(steps) != len(tenancy.Steps) {
		t.Fatalf("the operation carries %d steps, want %d", len(steps), len(tenancy.Steps))
	}
	for _, step := range steps {
		if step.Status != "succeeded" {
			t.Errorf("the step %q is %q, want succeeded", step.Name, step.Status)
		}
		if step.StartedAt == nil || step.FinishedAt == nil {
			t.Errorf("the step %q is missing its timestamps: %+v", step.Name, step)
		}
	}

	// The tenant is active.
	tenantFound := reloadTenant(t, ctx, tenant.ID)
	if tenantFound.Status != tenancy.StatusActive {
		t.Errorf("the tenant status is %q, want active", tenantFound.Status)
	}
}

// TestProvisionTenantJobMarksTheOperationFailedOnFailure covers the PHP
// ProvisionTenantJob failure path: a step failure marks the operation failed
// with the tenant's last_error, and the tenant keeps its last_error. The job
// itself succeeds — the failure is kept on the operation, not retried.
func TestProvisionTenantJobMarksTheOperationFailedOnFailure(t *testing.T) {
	client := newFakeClient(t, fakePackage{
		database: &fakeDatabase{},
		buckets:  &fakeBucket{failOn: "Ensure"},
		domains:  &fakeDomain{base: t.TempDir()},
	})
	ctx := client.Context()
	tenant := createProvisionTenant(t, ctx, "broken")
	operation := startOperation(t, ctx, tenancy.KindCreate, tenant.Slug, tenancy.Steps)

	client.Attempt(tenancy.ProvisionTenantJob{OperationID: operation.ID, Users: 5}).AssertSucceeded()

	found := reloadOperation(t, ctx, operation.ID)
	if found.Status != tenancy.StatusFailed {
		t.Fatalf("the operation status is %q, want failed", found.Status)
	}
	if found.Error == nil || *found.Error == "" {
		t.Fatal("the failed operation carries no error")
	}
	// The operation carries the tenant's last_error, "[step] message".
	if *found.Error != "[bucket] bucket ensure exploded" {
		t.Errorf("the operation error is %q, want the tenant's last_error", *found.Error)
	}

	// The tenant keeps its last_error and is failed.
	tenantFound := reloadTenant(t, ctx, tenant.ID)
	if tenantFound.Status != tenancy.StatusFailed {
		t.Errorf("the tenant status is %q, want failed", tenantFound.Status)
	}
	if tenantFound.LastError == nil || *tenantFound.LastError != "[bucket] bucket ensure exploded" {
		t.Errorf("the tenant last_error is %v, want the bucket failure", tenantFound.LastError)
	}
}

// TestProvisionTenantJobFailsWhenTheTenantIsMissing covers the PHP
// ProvisionTenantJob guard: an operation whose tenant slug has no tenant row
// marks the operation failed and the job does not run the provisioner.
func TestProvisionTenantJobFailsWhenTheTenantIsMissing(t *testing.T) {
	client := newFakeClient(t, fakePackage{
		database: &fakeDatabase{},
		buckets:  &fakeBucket{},
		domains:  &fakeDomain{base: t.TempDir()},
	})
	ctx := client.Context()
	operation := startOperation(t, ctx, tenancy.KindCreate, "ghost", tenancy.Steps)

	client.Attempt(tenancy.ProvisionTenantJob{OperationID: operation.ID, Users: 5}).AssertSucceeded()

	found := reloadOperation(t, ctx, operation.ID)
	if found.Status != tenancy.StatusFailed {
		t.Fatalf("the operation status is %q, want failed", found.Status)
	}
	if found.Error == nil || *found.Error != "Tenant 'ghost' does not exist." {
		t.Errorf("the operation error is %v, want the missing-tenant message", found.Error)
	}
}

// TestDeleteTenantJobRunsTheLifecycleAndRecordsTheOperation covers the PHP
// DeleteTenantJob: the job runs the lifecycle, the step reporter lands the
// steps on the operation, the operation ends succeeded and the tenant row is
// gone.
func TestDeleteTenantJobRunsTheLifecycleAndRecordsTheOperation(t *testing.T) {
	database := &fakeDatabase{}
	buckets := &fakeBucket{}
	domains := &fakeDomain{base: t.TempDir()}

	client := newFakeClient(t, fakePackage{
		database:   database,
		buckets:    buckets,
		domains:    domains,
		identities: &fakeIdentities{keys: map[string][]string{}},
	}, deadRedisEnv())
	ctx := client.Context()
	tenant := createProvisionTenant(t, ctx, "doomed")
	// The test environment has no Redis server and the go-redis pool keeps
	// dialing an unreachable server until the context's deadline, so an empty
	// redis prefix makes the purge answer zero without dialing. The job reloads
	// the tenant from the database, so the saved row must carry the empty
	// prefix.
	tenant.RedisPrefix = ""
	if err := model.Save(ctx, &tenant); err != nil {
		t.Fatalf("clearing the tenant's redis prefix: %v", err)
	}
	operation := startOperation(t, ctx, tenancy.KindDelete, tenant.Slug, []string{"database", "bucket", "env", "redis"})

	client.Attempt(tenancy.DeleteTenantJob{OperationID: operation.ID}).AssertSucceeded()

	found := reloadOperation(t, ctx, operation.ID)
	if found.Status != tenancy.StatusSucceeded {
		t.Errorf("the operation status is %q, want succeeded", found.Status)
	}

	// The lifecycle dropped the database and deleted the bucket.
	if len(database.drops) != 1 {
		t.Errorf("the database step ran %d times, want 1", len(database.drops))
	}
	if len(buckets.deleted) != 1 {
		t.Errorf("the bucket step ran %d times, want 1", len(buckets.deleted))
	}

	// The tenant row is gone.
	if _, err := model.Find[tenancy.Tenant](ctx, tenant.ID); err == nil {
		t.Error("the tenant row survived the delete")
	}
}

// TestDeleteTenantJobMarksTheOperationFailedOnFailure covers the PHP
// DeleteTenantJob failure path: a lifecycle failure marks the operation failed
// with the exception message.
func TestDeleteTenantJobMarksTheOperationFailedOnFailure(t *testing.T) {
	client := newFakeClient(t, fakePackage{
		database: &fakeDatabase{failOn: "Drop"},
		buckets:  &fakeBucket{},
		domains:  &fakeDomain{base: t.TempDir()},
	})
	ctx := client.Context()
	tenant := createProvisionTenant(t, ctx, "stuck")
	operation := startOperation(t, ctx, tenancy.KindDelete, tenant.Slug, []string{"database", "bucket", "env", "redis"})

	client.Attempt(tenancy.DeleteTenantJob{OperationID: operation.ID}).AssertSucceeded()

	found := reloadOperation(t, ctx, operation.ID)
	if found.Status != tenancy.StatusFailed {
		t.Fatalf("the operation status is %q, want failed", found.Status)
	}
	if found.Error == nil || *found.Error == "" {
		t.Fatal("the failed operation carries no error")
	}
}

// TestDeleteTenantJobFailsWhenTheTenantIsMissing covers the PHP
// DeleteTenantJob guard: an operation whose tenant slug has no tenant row
// marks the operation failed.
func TestDeleteTenantJobFailsWhenTheTenantIsMissing(t *testing.T) {
	client := newFakeClient(t, fakePackage{
		database: &fakeDatabase{},
		buckets:  &fakeBucket{},
		domains:  &fakeDomain{base: t.TempDir()},
	})
	ctx := client.Context()
	operation := startOperation(t, ctx, tenancy.KindDelete, "ghost", []string{"database"})

	client.Attempt(tenancy.DeleteTenantJob{OperationID: operation.ID}).AssertSucceeded()

	found := reloadOperation(t, ctx, operation.ID)
	if found.Status != tenancy.StatusFailed {
		t.Fatalf("the operation status is %q, want failed", found.Status)
	}
	if found.Error == nil || *found.Error != "Tenant 'ghost' does not exist." {
		t.Errorf("the operation error is %v, want the missing-tenant message", found.Error)
	}
}

// TestTenantJobsCarryTheLongJobOptions covers the PHP jobs' $tries = 1,
// $timeout = 1800 and long-job queue routing: both jobs answer the same
// options, and the long-job queue connection is registered on the application.
func TestTenantJobsCarryTheLongJobOptions(t *testing.T) {
	client := tests.New(t)

	assertLongJobOptions(t, tenancy.ProvisionTenantJob{}.JobOptions())
	assertLongJobOptions(t, tenancy.DeleteTenantJob{}.JobOptions())

	// The long-job connection is registered on the application's queue config,
	// the database driver on the platform database.
	conn, ok := config.From(client.Context()).Queue.Connections[tenancy.LongJobConnection]
	if !ok {
		t.Fatalf("the %q queue connection is not registered", tenancy.LongJobConnection)
	}
	if conn.Driver != "database" {
		t.Errorf("the %q connection driver is %q, want database", tenancy.LongJobConnection, conn.Driver)
	}
}

// assertLongJobOptions checks the options both tenant jobs carry: one try, a
// 1800 second timeout and the long-job queue.
func assertLongJobOptions(t *testing.T, options queue.Options) {
	t.Helper()

	if options.Tries != 1 {
		t.Errorf("the job tries is %d, want 1", options.Tries)
	}
	if options.Timeout != 1800*time.Second {
		t.Errorf("the job timeout is %v, want 1800s", options.Timeout)
	}
	if options.Queue != tenancy.LongJobQueue {
		t.Errorf("the job queue is %q, want %q", options.Queue, tenancy.LongJobQueue)
	}
}