package permissions_test

import (
	"context"
	"net/http"
	"testing"

	"go.laravel.com/db"
	"go.laravel.com/model"
	"go.laravel.com/web"

	"app/passport"
	"app/permissions"
	"app/tenancy"
	"app/tenancy/tenancytest"
	"app/tests"
)

// okHandler answers 200 with {"status": "ok"}, the response a guarded route
// gives a request that passes the permission check.
func okHandler(r *web.Request) *web.Response {
	return web.JSON(map[string]string{"status": "ok"})
}

// TestRequireAnswersADeniedCheckWithThePHP403 proves the middleware over HTTP:
// an authenticated user who lacks the permission gets the 403 the PHP
// application answers a denied check with, a user who holds the permission
// directly reaches the handler, and a user who holds it through a role reaches
// it too.
func TestRequireAnswersADeniedCheckWithThePHP403(t *testing.T) {
	client := tests.New(t, withTestRoute("permissions-check", "check_permission", okHandler))
	a, _ := tenancytest.TwoTenants(t, client)

	keyA := generateKey(t)
	setPassportKey(t, client, &a, keyA.publicPEM)

	// The registry caches resolved tenants; drop the entry so the next
	// request reads the tenant row with its new passport key.
	registry := tenancy.RegistryFrom(client.Context())
	registry.Forget(tenancytest.HostA)

	// Three users of tenant a: one holding the permission directly, one
	// holding it through a role, one holding nothing.
	direct, directToken := tenantUser(t, client, a, keyA, "Direct", "direct@a.test", "check-direct")
	viaRole, viaRoleToken := tenantUser(t, client, a, keyA, "ViaRole", "via@a.test", "check-role")
	_, noneToken := tenantUser(t, client, a, keyA, "None", "none@a.test", "check-none")

	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		if err := permissions.GivePermission(ctx, &direct, "check_permission"); err != nil {
			return err
		}

		role, _, err := model.FirstOrCreate[permissions.Role](ctx, db.Values{
			"name":       "checker",
			"guard_name": permissions.Guard,
		}, nil)
		if err != nil {
			return err
		}
		permission, _, err := model.FirstOrCreate[permissions.Permission](ctx, db.Values{
			"name":       "check_permission",
			"guard_name": permissions.Guard,
		}, nil)
		if err != nil {
			return err
		}
		if err := model.Create(ctx, &permissions.RoleHasPermission{ID: permission.ID, RoleID: role.ID}); err != nil {
			return err
		}

		return permissions.Assign(ctx, &viaRole, "checker")
	}); err != nil {
		t.Fatalf("granting the permissions: %v", err)
	}

	t.Run("a user holding the permission directly reaches the handler", func(t *testing.T) {
		getCheck(t, client, "permissions-check", tenancytest.HostA, directToken).
			AssertOK().
			AssertExactJSON(map[string]string{"status": "ok"})
	})

	t.Run("a user holding the permission through a role reaches the handler", func(t *testing.T) {
		getCheck(t, client, "permissions-check", tenancytest.HostA, viaRoleToken).
			AssertOK().
			AssertExactJSON(map[string]string{"status": "ok"})
	})

	t.Run("a user without the permission gets the PHP 403", func(t *testing.T) {
		res := getCheck(t, client, "permissions-check", tenancytest.HostA, noneToken)
		res.AssertStatus(http.StatusForbidden)
		res.AssertExactJSON(map[string]string{"error": "This action is unauthorized."})
	})
}

// TestRequireIsolatesTenants proves the check reads the tenant database the
// request runs in: two tenants hold users with the same id, only one of them
// holds the permission, and the same route answers 200 on one tenant and the
// 403 on the other.
func TestRequireIsolatesTenants(t *testing.T) {
	client := tests.New(t, withTestRoute("permissions-check", "isolated_permission", okHandler))
	a, b := tenancytest.TwoTenants(t, client)

	keyA := generateKey(t)
	keyB := generateKey(t)
	setPassportKey(t, client, &a, keyA.publicPEM)
	setPassportKey(t, client, &b, keyB.publicPEM)

	registry := tenancy.RegistryFrom(client.Context())
	registry.Forget(tenancytest.HostA)
	registry.Forget(tenancytest.HostB)

	userA, tokenA := tenantUser(t, client, a, keyA, "Alice", "alice@a.test", "isolation-a")
	userB, tokenB := tenantUser(t, client, b, keyB, "Bob", "bob@b.test", "isolation-b")

	// Both users carry the same id: the databases are separate.
	if userA.ID != userB.ID {
		t.Fatalf("the users' ids differ (%d and %d), want the same id in both databases", userA.ID, userB.ID)
	}

	// Only tenant a's user holds the permission.
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		return permissions.GivePermission(ctx, &userA, "isolated_permission")
	}); err != nil {
		t.Fatalf("granting the permission: %v", err)
	}

	t.Run("the tenant whose user holds the permission answers 200", func(t *testing.T) {
		getCheck(t, client, "permissions-check", tenancytest.HostA, tokenA).
			AssertOK().
			AssertExactJSON(map[string]string{"status": "ok"})
	})

	t.Run("the tenant whose user does not answer the 403", func(t *testing.T) {
		res := getCheck(t, client, "permissions-check", tenancytest.HostB, tokenB)
		res.AssertStatus(http.StatusForbidden)
		res.AssertExactJSON(map[string]string{"error": "This action is unauthorized."})
	})
}

// TestTheRequestCacheSeesChanges proves the per-request cache the Require
// middleware installs: the handler's checks answer from the cache the
// middleware's own check filled, a grant written behind the cache's back stays
// invisible until GivePermission invalidates the cached entry.
func TestTheRequestCacheSeesChanges(t *testing.T) {
	client := tests.New(t, withTestRoute("cache-check", "cache_gate", func(r *web.Request) *web.Response {
		user := passport.User(r)

		// The middleware's check for cache_gate filled the cache; this check
		// answers from it.
		before, err := permissions.Can(r, user, "cache_permission")
		if err != nil {
			return web.Fail(err)
		}

		// A grant written behind the cache's back, the way a seeder or
		// another process would write it.
		permission, _, err := model.FirstOrCreate[permissions.Permission](r, db.Values{
			"name":       "cache_permission",
			"guard_name": permissions.Guard,
		}, nil)
		if err != nil {
			return web.Fail(err)
		}
		if _, _, err := model.FirstOrCreate[permissions.ModelHasPermission](r, db.Values{
			"permission_id": permission.ID,
			"model_type":    permissions.ModelType,
			"model_id":      user.ID,
		}, nil); err != nil {
			return web.Fail(err)
		}

		behindTheCache, err := permissions.Can(r, user, "cache_permission")
		if err != nil {
			return web.Fail(err)
		}

		// GivePermission invalidates the user's cached entry, so this check
		// reads the database again.
		if err := permissions.GivePermission(r, user, "cache_permission"); err != nil {
			return web.Fail(err)
		}
		afterInvalidation, err := permissions.Can(r, user, "cache_permission")
		if err != nil {
			return web.Fail(err)
		}

		return web.JSON(map[string]bool{
			"before":           before,
			"behind_the_cache": behindTheCache,
			"after_invalidate": afterInvalidation,
		})
	}))
	a, _ := tenancytest.TwoTenants(t, client)

	keyA := generateKey(t)
	setPassportKey(t, client, &a, keyA.publicPEM)

	registry := tenancy.RegistryFrom(client.Context())
	registry.Forget(tenancytest.HostA)

	user, token := tenantUser(t, client, a, keyA, "Cache", "cache@a.test", "cache-user")

	// The user holds the gate permission, so the request reaches the handler.
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		return permissions.GivePermission(ctx, &user, "cache_gate")
	}); err != nil {
		t.Fatalf("granting the gate permission: %v", err)
	}

	getCheck(t, client, "cache-check", tenancytest.HostA, token).
		AssertOK().
		AssertExactJSON(map[string]bool{
			"before":           false,
			"behind_the_cache": false,
			"after_invalidate": true,
		})
}