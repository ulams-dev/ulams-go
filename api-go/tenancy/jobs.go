package tenancy

// The two queued jobs the platform API dispatches when a tenant is created or
// deleted through it (api/packages/tenancy/src/Jobs). Both are durable: their
// effects (database, bucket, env files, child processes) must survive a
// restart, and a crash mid-operation must not lose it (notes section 7).
//
// Both are PLATFORM jobs that visit one tenant: they carry the operation id,
// load the TenantOperation and the tenant from the platform database, and run
// the provisioner or the lifecycle, which binds the tenant with tenancy.Run
// for the steps that touch the tenant's database (provisioner.go runStep).
// They carry no tenant of their own and use no tenancy.Bind middleware: the
// dispatching context is the platform, so there is no tenant id in the job's
// payload for Bind to restore.

import (
	"context"
	"errors"
	"fmt"
	"time"

	laravel "go.laravel.com"
	"go.laravel.com/db"
	"go.laravel.com/model"
	"go.laravel.com/queue"
)

// LongJobConnection is the name of the queue connection the long jobs run on,
// registered by the package's Register: the database driver on the platform
// database, the PHP `database-long-job` connection (ADR 0083). PHP resolves
// the concrete connection at runtime from LONG_JOB_QUEUE_CONNECTION,
// LONG_JOB_CONNECTION or `<QUEUE_CONNECTION>-long-job`
// (api/config/queue.php `queue.long_job.connection`); the Go port uses this
// one fixed name (port/packages/tenancy/deviations.md).
const LongJobConnection = "long_job"

// LongJobQueue is the queue name the long jobs are dispatched to, the PHP
// `queue.long_job.queue` (LONG_JOB_QUEUE, default `queue-long-job`).
const LongJobQueue = "long_job"

// ProvisionTenantJob runs the steps of `ulams:tenant:create` for a tenant
// requested through the platform API and records each one on the operation,
// so a client can poll it, the PHP Ulams\Tenancy\Jobs\ProvisionTenantJob. A
// failure is kept on the operation and the tenant; asking for the same tenant
// again resumes at the first unfinished step.
//
// Durable: the PHP job declares $tries = 1 and $timeout = 1800, and its
// effects must survive a restart (notes section 7).
type ProvisionTenantJob struct {
	// OperationID is the tenant_operations row the steps are recorded on.
	OperationID string
	// Users is the demo user count the demo step seeds, the PHP constructor's
	// `$users` (default 5); the dispatching controller supplies it.
	Users int
}

// JobOptions carries the PHP job's $tries = 1 and $timeout = 1800 and routes
// it to the long-job queue (the PHP routeToLongQueue). The connection is
// chosen at dispatch time with queue.OnConnection(LongJobConnection): the
// framework's queue.Options carries no connection.
func (ProvisionTenantJob) JobOptions() queue.Options {
	return queue.Options{Tries: 1, Timeout: 1800 * time.Second, Queue: LongJobQueue}
}

// DispatchProvisionTenant pushes the job onto the long-job connection, the
// PHP ProvisionTenantJob::dispatch with its routeToLongQueue constructor.
func DispatchProvisionTenant(ctx context.Context, operationID string, users int) (queue.JobID, error) {
	return queue.OnConnection(LongJobConnection).Dispatch(ctx, ProvisionTenantJob{OperationID: operationID, Users: users})
}

// Handle runs the provisioning, the PHP handle: it loads the operation,
// resolves the tenant, runs the provisioner with a step reporter that records
// onto the operation, marks the operation failed on error (the tenant keeps
// its last_error) and hands the storage root over whatever the outcome, the
// PHP finally block.
//
// The operation and the tenant live in the platform database and the job runs
// on the platform context; the provisioner binds the tenant with tenancy.Run
// for the steps that touch the tenant's database.
func (j ProvisionTenantJob) Handle(ctx context.Context) error {
	operation, err := model.Find[TenantOperation](ctx, j.OperationID)
	if err != nil {
		return err
	}

	tenant, err := model.Query[Tenant]().WhereEq("slug", operation.TenantSlug).First(ctx)
	if err != nil {
		var notFound *db.NotFoundError
		if errors.As(err, &notFound) {
			return operation.MarkFailed(ctx, fmt.Sprintf("Tenant '%s' does not exist.", operation.TenantSlug))
		}

		return err
	}

	if err := operation.MarkRunning(ctx); err != nil {
		return err
	}

	// The storage root is handed over whatever the outcome, the PHP finally
	// block. A failure here does not change the operation's status: the PHP
	// handOver runs after the catch has already returned.
	defer func() {
		domains := laravel.ServicesOf[DomainRegistry](ctx)
		if storagePath, err := domains.StoragePath(ctx, tenant.APIHost); err == nil {
			_ = HandOverStorage(ctx, storagePath)
		}
	}()

	// The reporter records each step onto the operation. The provisioner's
	// report callback cannot return an error, so the first one is kept and
	// answered after the run: a step that cannot be recorded fails the
	// operation, the PHP recordStep throwing out of the provisioner.
	var reportErr error
	report := func(step, state string) {
		if reportErr == nil {
			reportErr = operation.RecordStep(ctx, step, state)
		}
	}

	err = Provision(ctx, &tenant, j.Users, report)
	if err == nil {
		err = reportErr
	}

	if err != nil {
		// The tenant keeps its last_error, which the provisioner set to
		// "[step] message"; the operation carries it too, the PHP
		// markFailed($tenant->last_error ?: $exception->getMessage()).
		message := err.Error()
		if tenant.LastError != nil && *tenant.LastError != "" {
			message = *tenant.LastError
		}
		if markErr := operation.MarkFailed(ctx, message); markErr != nil {
			return markErr
		}

		return nil
	}

	return operation.MarkSucceeded(ctx)
}

// DeleteTenantJob runs `ulams:tenant:delete --force` for a tenant deleted
// through the platform API, the PHP Ulams\Tenancy\Jobs\DeleteTenantJob.
//
// Durable: the PHP job declares $tries = 1 and $timeout = 1800, and its
// effects (drop database, delete bucket objects, remove env file, purge
// Redis) must survive a restart (notes section 7).
type DeleteTenantJob struct {
	// OperationID is the tenant_operations row the steps are recorded on.
	OperationID string
}

// JobOptions carries the PHP job's $tries = 1 and $timeout = 1800 and routes
// it to the long-job queue, the PHP routeToLongQueue. The connection is
// chosen at dispatch time with queue.OnConnection(LongJobConnection).
func (DeleteTenantJob) JobOptions() queue.Options {
	return queue.Options{Tries: 1, Timeout: 1800 * time.Second, Queue: LongJobQueue}
}

// DispatchDeleteTenant pushes the job onto the long-job connection, the PHP
// DeleteTenantJob::dispatch with its routeToLongQueue constructor.
func DispatchDeleteTenant(ctx context.Context, operationID string) (queue.JobID, error) {
	return queue.OnConnection(LongJobConnection).Dispatch(ctx, DeleteTenantJob{OperationID: operationID})
}

// Handle runs the deletion, the PHP handle: it loads the operation, resolves
// the tenant, runs the lifecycle with a step reporter that records each step
// as running onto the operation, and marks the operation failed on error.
// Unlike the provision job there is no storage hand-over: the tenant and its
// storage directory are gone.
func (j DeleteTenantJob) Handle(ctx context.Context) error {
	operation, err := model.Find[TenantOperation](ctx, j.OperationID)
	if err != nil {
		return err
	}

	tenant, err := model.Query[Tenant]().WhereEq("slug", operation.TenantSlug).First(ctx)
	if err != nil {
		var notFound *db.NotFoundError
		if errors.As(err, &notFound) {
			return operation.MarkFailed(ctx, fmt.Sprintf("Tenant '%s' does not exist.", operation.TenantSlug))
		}

		return err
	}

	if err := operation.MarkRunning(ctx); err != nil {
		return err
	}

	// The delete lifecycle reports each step as it starts; the operation
	// records it as running, the PHP fn (string $step) =>
	// $operation->recordStep($step, 'running').
	var reportErr error
	report := func(step string) {
		if reportErr == nil {
			reportErr = operation.RecordStep(ctx, step, stepRunning)
		}
	}

	err = Delete(ctx, &tenant, report, false)
	if err == nil {
		err = reportErr
	}

	if err != nil {
		if markErr := operation.MarkFailed(ctx, err.Error()); markErr != nil {
			return markErr
		}

		return nil
	}

	return operation.MarkSucceeded(ctx)
}