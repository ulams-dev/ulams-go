package tenancy_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	laravel "go.laravel.com"
	"go.laravel.com/config"
	"go.laravel.com/db"
	"go.laravel.com/laraveltest"
	"go.laravel.com/routing"
	"go.laravel.com/web"
	"go.laravel.com/webtest"

	"app/tests"
	"app/tenancy"
	"app/tenancy/tenancytest"
)

// probeForm is the body of the probe's write route.
type probeForm struct {
	Name  string `json:"name"`
	Email string `json:"email"`
}

// probeOption adds two API routes that write and read the users table through
// the request's own connection, so a test can see which tenant database a
// request reached and prove the tenants stay apart.
type probeOption struct{}

func (probeOption) Install(_ testing.TB, options *laravel.Options) {
	api := options.Routes.API
	options.Routes.API = func(route *routing.Router, cfg *config.Config) {
		api(route, cfg)

		route.Post("/tenancy/users", func(r *web.Request) *web.Response {
			form, err := r.Bind[probeForm]()
			if err != nil {
				return web.Fail(err)
			}

			err = db.Table("users").Insert(r, db.Values{
				"name":     form.Name,
				"email":    form.Email,
				"password": "secret",
			})
			if err != nil {
				return web.Fail(err)
			}

			return web.NoContent()
		})

		route.Get("/tenancy/users", func(r *web.Request) *web.Response {
			count, err := db.Table("users").Count(r)
			if err != nil {
				return web.Fail(err)
			}

			emails, err := db.Select[string](r, "select email from users order by id")
			if err != nil {
				return web.Fail(err)
			}

			return web.JSON(map[string]any{"count": count, "emails": emails})
		})
	}
}

// post sends a JSON POST request to path as the given host.
func post(t *testing.T, client *laraveltest.Client, host, path string, body any) *webtest.Response {
	t.Helper()

	encoded, err := json.Marshal(body)
	if err != nil {
		t.Fatalf("encoding the request body: %v", err)
	}

	request := httptest.NewRequest(http.MethodPost, path, bytes.NewReader(encoded))
	request.Host = host
	request.Header.Set("Accept", "application/json")
	request.Header.Set("Content-Type", "application/json")

	return client.Do(request)
}

const probePath = "/api/tenancy/users"

// TestATenantOnlySeesItsOwnData writes a row through a request to a.test and
// checks it is visible on a.test and not on b.test: the Identify middleware
// bound each request to its own tenant database.
func TestATenantOnlySeesItsOwnData(t *testing.T) {
	client := tests.New(t, probeOption{})
	tenancytest.TwoTenants(t, client)

	post(t, client, tenancytest.HostA, probePath, probeForm{
		Name:  "Alice",
		Email: "alice@a.test",
	}).AssertStatus(http.StatusNoContent)

	get(t, client, tenancytest.HostA, probePath).
		AssertOK().
		AssertJSONPath("count", 1).
		AssertJSONPath("emails.0", "alice@a.test")

	get(t, client, tenancytest.HostB, probePath).
		AssertOK().
		AssertJSONPath("count", 0)
}

// TestConcurrentRequestsDoNotMixConnections runs 50 requests to each of two
// hosts in parallel and checks each tenant's database holds exactly its own
// rows, so the per-tenant connection pools never cross. Run with -race to
// check the pools' map.
func TestConcurrentRequestsDoNotMixConnections(t *testing.T) {
	client := tests.New(t, probeOption{})
	tenancytest.TwoTenants(t, client)

	const requests = 50
	var wg sync.WaitGroup
	for i := range requests {
		wg.Go(func() {
			post(t, client, tenancytest.HostA, probePath, probeForm{
				Name:  fmt.Sprintf("A%d", i),
				Email: fmt.Sprintf("a%d@a.test", i),
			}).AssertStatus(http.StatusNoContent)
		})
		wg.Go(func() {
			post(t, client, tenancytest.HostB, probePath, probeForm{
				Name:  fmt.Sprintf("B%d", i),
				Email: fmt.Sprintf("b%d@b.test", i),
			}).AssertStatus(http.StatusNoContent)
		})
	}
	wg.Wait()

	get(t, client, tenancytest.HostA, probePath).
		AssertOK().
		AssertJSONPath("count", requests)

	get(t, client, tenancytest.HostB, probePath).
		AssertOK().
		AssertJSONPath("count", requests)
}

// TestRunBindsTheTenantDatabase checks tenancy.Run runs its function on the
// tenant's database: the row it writes is visible on that tenant's host and
// not the other's, and tenancy.From reports the tenant.
func TestRunBindsTheTenantDatabase(t *testing.T) {
	client := tests.New(t, probeOption{})
	a, _ := tenancytest.TwoTenants(t, client)

	err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		tenant, ok := tenancy.From(ctx)
		if !ok || tenant.Slug != "a" {
			return fmt.Errorf("tenancy.From returned %q (%v), want the a tenant", tenant.Slug, ok)
		}

		return db.Table("users").Insert(ctx, db.Values{
			"name":     "ViaRun",
			"email":    "run@a.test",
			"password": "secret",
		})
	})
	if err != nil {
		t.Fatalf("tenancy.Run: %v", err)
	}

	get(t, client, tenancytest.HostA, probePath).
		AssertOK().
		AssertJSONPath("count", 1).
		AssertJSONPath("emails.0", "run@a.test")

	get(t, client, tenancytest.HostB, probePath).
		AssertOK().
		AssertJSONPath("count", 0)
}

// TestEachVisitsEveryActiveTenant checks tenancy.Each runs its function once
// per active tenant, each bound to that tenant.
func TestEachVisitsEveryActiveTenant(t *testing.T) {
	client := tests.New(t)
	tenancytest.TwoTenants(t, client)

	var visited []string
	err := tenancy.Each(client.Context(), func(ctx context.Context, tenant tenancy.Tenant) error {
		resolved, ok := tenancy.From(ctx)
		if !ok || resolved.ID != tenant.ID {
			return fmt.Errorf("tenancy.From returned %q (%v), want tenant %q", resolved.Slug, ok, tenant.Slug)
		}

		visited = append(visited, tenant.Slug)

		return nil
	})
	if err != nil {
		t.Fatalf("tenancy.Each: %v", err)
	}

	if len(visited) != 2 {
		t.Fatalf("Each visited %d tenants (%v), want 2", len(visited), visited)
	}
	if visited[0] != "a" || visited[1] != "b" {
		t.Errorf("Each visited %v, want [a b]", visited)
	}
}

// TestEachContinuesAfterAnError checks tenancy.Each keeps going after one
// tenant fails and returns the errors joined, labelled with the tenant.
func TestEachContinuesAfterAnError(t *testing.T) {
	client := tests.New(t)
	tenancytest.TwoTenants(t, client)

	var visited []string
	err := tenancy.Each(client.Context(), func(_ context.Context, tenant tenancy.Tenant) error {
		visited = append(visited, tenant.Slug)
		if tenant.Slug == "a" {
			return errors.New("boom")
		}

		return nil
	})

	if len(visited) != 2 {
		t.Fatalf("Each visited %d tenants (%v), want 2", len(visited), visited)
	}
	if err == nil {
		t.Fatal("Each returned no error, want the joined tenant error")
	}
	if !strings.Contains(err.Error(), "tenant a") || !strings.Contains(err.Error(), "boom") {
		t.Errorf("Each returned %v, want an error naming tenant a and boom", err)
	}
}