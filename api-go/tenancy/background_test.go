package tenancy_test

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"testing"
	"time"

	laravel "go.laravel.com"
	"go.laravel.com/config"
	"go.laravel.com/db"
	"go.laravel.com/laraveltest"
	"go.laravel.com/log"
	"go.laravel.com/queue"
	"go.laravel.com/routing"
	"go.laravel.com/storage"
	"go.laravel.com/web"

	"app/tenancy"
	"app/tenancy/tenancytest"
	"app/tests"
)

// insertUserJob writes a row into the users table of whichever database its
// context is bound to. It carries the tenancy job middleware, so a worker
// runs it on the tenant it was dispatched from.
type insertUserJob struct {
	Name  string
	Email string
}

func (j insertUserJob) Handle(ctx context.Context) error {
	return db.Table("users").Insert(ctx, db.Values{
		"name":     j.Name,
		"email":    j.Email,
		"password": "secret",
	})
}

func (insertUserJob) Middleware() []queue.Middleware {
	return []queue.Middleware{tenancy.Bind}
}

// queueOption registers insertUserJob and adds a route that dispatches it,
// so a test can dispatch a job from a request to a tenant's host.
type queueOption struct{}

func (queueOption) Install(_ testing.TB, options *laravel.Options) {
	options.Jobs = append(options.Jobs, insertUserJob{})

	api := options.Routes.API
	options.Routes.API = func(route *routing.Router, cfg *config.Config) {
		api(route, cfg)

		route.Post("/tenancy/queue", func(r *web.Request) *web.Response {
			if _, err := queue.Dispatch(r, insertUserJob{Name: "Queued", Email: "queued@a.test"}); err != nil {
				return web.Fail(err)
			}

			return web.NoContent()
		})
	}
}

const queuePath = "/api/tenancy/queue"

// TestAJobFromATenantRequestWritesToThatTenant dispatches a job from a
// request to a.test: the job writes into tenant A's database only, never
// tenant B's.
func TestAJobFromATenantRequestWritesToThatTenant(t *testing.T) {
	client := tests.New(t, probeOption{}, queueOption{})
	tenancytest.TwoTenants(t, client)

	post(t, client, tenancytest.HostA, queuePath, nil).AssertStatus(http.StatusNoContent)

	get(t, client, tenancytest.HostA, probePath).
		AssertOK().
		AssertJSONPath("count", 1).
		AssertJSONPath("emails.0", "queued@a.test")

	get(t, client, tenancytest.HostB, probePath).
		AssertOK().
		AssertJSONPath("count", 0)
}

// TestBindRunsAJobOnTheTenantItCarries simulates a worker: a context that
// carries the application but no tenant, holding the hidden tenant id the
// queue's payload restores into the job. Bind reads the id and runs the job
// on that tenant's database.
func TestBindRunsAJobOnTheTenantItCarries(t *testing.T) {
	client := tests.New(t, probeOption{}, queueOption{})
	a, _ := tenancytest.TwoTenants(t, client)

	ctx := log.WithHidden(client.Context(), tenancy.TenantIDKey, a.ID)

	if err := queue.DispatchSync(ctx, insertUserJob{Name: "Bound", Email: "bound@a.test"}); err != nil {
		t.Fatalf("dispatching the job: %v", err)
	}

	get(t, client, tenancytest.HostA, probePath).
		AssertOK().
		AssertJSONPath("count", 1).
		AssertJSONPath("emails.0", "bound@a.test")

	get(t, client, tenancytest.HostB, probePath).
		AssertOK().
		AssertJSONPath("count", 0)
}

// TestAJobWithoutATenantRunsOnThePlatformConnection dispatches a job from a
// context that carries no tenant: the job runs on the platform connection, so
// its row lands in the platform database, not in a tenant's.
func TestAJobWithoutATenantRunsOnThePlatformConnection(t *testing.T) {
	client := tests.New(t, probeOption{}, queueOption{})
	tenancytest.TwoTenants(t, client)

	if err := queue.DispatchSync(client.Context(), insertUserJob{Name: "Platform", Email: "platform@localhost"}); err != nil {
		t.Fatalf("dispatching the job: %v", err)
	}

	count, err := db.Table("users").Count(client.Context())
	if err != nil {
		t.Fatal(err)
	}
	if count != 1 {
		t.Errorf("the platform database holds %d users, want the job's row", count)
	}

	get(t, client, tenancytest.HostA, probePath).AssertOK().AssertJSONPath("count", 0)
	get(t, client, tenancytest.HostB, probePath).AssertOK().AssertJSONPath("count", 0)
}

// TestCacheKeysAreIsolatedBetweenTenants writes the same key through two
// tenants: each tenant's cache holds its own value under the key, and the
// platform cache holds neither.
func TestCacheKeysAreIsolatedBetweenTenants(t *testing.T) {
	client := tests.New(t)
	a, b := tenancytest.TwoTenants(t, client)

	write := func(tenant tenancy.Tenant, value string) {
		t.Helper()

		err := tenancy.Run(client.Context(), tenant, func(ctx context.Context) error {
			return tenancy.Cache(ctx).Put(ctx, "greeting", value, time.Minute)
		})
		if err != nil {
			t.Fatalf("writing the cache for %s: %v", tenant.Slug, err)
		}
	}
	read := func(tenant tenancy.Tenant) (string, bool) {
		t.Helper()

		var value string
		var found bool
		err := tenancy.Run(client.Context(), tenant, func(ctx context.Context) error {
			got, ok, err := tenancy.Cache(ctx).Get[string](ctx, "greeting")
			value, found = got, ok

			return err
		})
		if err != nil {
			t.Fatalf("reading the cache for %s: %v", tenant.Slug, err)
		}

		return value, found
	}

	write(a, "hello A")
	write(b, "hello B")

	if got, found := read(a); !found || got != "hello A" {
		t.Errorf("tenant A read %q (%v), want its own value", got, found)
	}
	if got, found := read(b); !found || got != "hello B" {
		t.Errorf("tenant B read %q (%v), want its own value", got, found)
	}

	// The platform cache holds neither value under the same key.
	if _, found, err := tenancy.Cache(client.Context()).Get[string](client.Context(), "greeting"); err != nil {
		t.Fatal(err)
	} else if found {
		t.Error("the platform cache found a tenant's key, want it isolated")
	}
}

// TestTenantDisksAreIsolated writes a file through each tenant's disk: the
// file is listed on its own tenant's disk and not on the other's.
func TestTenantDisksAreIsolated(t *testing.T) {
	client := tests.New(t)
	a, b := tenancytest.TwoTenants(t, client)

	diskA := diskFor(t, client, a)
	diskB := diskFor(t, client, b)

	t.Cleanup(func() {
		base := config.From(client.Context()).App
		_ = os.RemoveAll(base.StoragePath("app", "tenants", a.Slug))
		_ = os.RemoveAll(base.StoragePath("app", "tenants", b.Slug))
	})

	write := func(disk *storage.Disk, tenant tenancy.Tenant, name, contents string) {
		t.Helper()

		err := tenancy.Run(client.Context(), tenant, func(ctx context.Context) error {
			return disk.Put(ctx, name, []byte(contents))
		})
		if err != nil {
			t.Fatalf("writing %s on the %s disk: %v", name, tenant.Slug, err)
		}
	}
	list := func(disk *storage.Disk) []string {
		t.Helper()

		var names []string
		for name, err := range disk.AllFiles(client.Context(), "") {
			if err != nil {
				t.Fatalf("listing the disk: %v", err)
			}
			names = append(names, name)
		}

		return names
	}

	write(diskA, a, "a.txt", "A's file")
	write(diskB, b, "b.txt", "B's file")

	if !contains(list(diskA), "a.txt") || contains(list(diskA), "b.txt") {
		t.Errorf("tenant A's disk lists %v, want a.txt and not b.txt", list(diskA))
	}
	if !contains(list(diskB), "b.txt") || contains(list(diskB), "a.txt") {
		t.Errorf("tenant B's disk lists %v, want b.txt and not a.txt", list(diskB))
	}
}

// diskFor returns the disk tenancy.Disk gives tenant.
func diskFor(t *testing.T, client *laraveltest.Client, tenant tenancy.Tenant) *storage.Disk {
	t.Helper()

	var disk *storage.Disk
	err := tenancy.Run(client.Context(), tenant, func(ctx context.Context) error {
		var err error
		disk, err = tenancy.Disk(ctx)

		return err
	})
	if err != nil {
		t.Fatalf("building the %s tenant's disk: %v", tenant.Slug, err)
	}

	return disk
}

// contains reports whether names holds name.
func contains(names []string, name string) bool {
	for _, candidate := range names {
		if candidate == name {
			return true
		}
	}

	return false
}

// TestScheduleRunsTheFunctionForEveryTenant checks tenancy.Schedule runs a
// scheduled function once per active tenant, each with a context bound to
// that tenant.
func TestScheduleRunsTheFunctionForEveryTenant(t *testing.T) {
	client := tests.New(t)
	tenancytest.TwoTenants(t, client)

	var visited []string
	err := tenancy.Schedule(func(ctx context.Context, tenant tenancy.Tenant) error {
		resolved, ok := tenancy.From(ctx)
		if !ok || resolved.ID != tenant.ID {
			return fmt.Errorf("tenancy.From returned %q (%v), want tenant %q", resolved.Slug, ok, tenant.Slug)
		}

		visited = append(visited, tenant.Slug)

		return nil
	})(client.Context())
	if err != nil {
		t.Fatalf("the scheduled function: %v", err)
	}

	if len(visited) != 2 || visited[0] != "a" || visited[1] != "b" {
		t.Errorf("the scheduled function visited %v, want [a b]", visited)
	}
}