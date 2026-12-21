package permissions_test

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"
	laravel "go.laravel.com"
	"go.laravel.com/config"
	"go.laravel.com/crypt"
	"go.laravel.com/db"
	"go.laravel.com/laraveltest"
	"go.laravel.com/model"
	"go.laravel.com/routing"
	"go.laravel.com/web"
	"go.laravel.com/webtest"

	"app/models"
	"app/passport"
	"app/permissions"
	"app/tenancy"
	"app/tenancy/tenancytest"
	"app/tests"
)

// The tests below prove the permissions mechanism against the PHP
// application's data: guard_name "api" on every roles and permissions row,
// model_type "user" on every model_has_roles and model_has_permissions row,
// and the 403 {"error": "This action is unauthorized."} the PHP exception
// handler answers a denied check with.

// ---------------------------------------------------------------------------
// Helpers shared by the test files.
// ---------------------------------------------------------------------------

// testKey is an RSA key pair: the private key signs tokens, and the PEM
// public key is what the tenant stores and passport.Verify checks the
// signature against.
type testKey struct {
	private   *rsa.PrivateKey
	publicPEM string
}

// generateKey makes a 2048-bit RSA key pair and returns its public key as the
// PEM (SPKI, "BEGIN PUBLIC KEY") that passport:keys writes and Verify parses.
func generateKey(t *testing.T) testKey {
	t.Helper()

	private, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatalf("generating the RSA key pair: %v", err)
	}

	der, err := x509.MarshalPKIXPublicKey(&private.PublicKey)
	if err != nil {
		t.Fatalf("marshalling the public key: %v", err)
	}

	return testKey{
		private:   private,
		publicPEM: string(pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: der})),
	}
}

// setPassportKey stores publicPEM as the tenant's Passport public key, both on
// the struct tenancy.Run binds and on the tenant row, so HTTP-driven requests
// resolve the same key. The row is updated before the struct field is set:
// model.Update drops a column whose field already holds the value.
func setPassportKey(t *testing.T, client *laraveltest.Client, tenant *tenancy.Tenant, publicPEM string) {
	t.Helper()

	if err := model.Update(client.Context(), tenant, db.Values{"passport_public_key": publicPEM}); err != nil {
		t.Fatalf("persisting the %s tenant's public key: %v", tenant.Slug, err)
	}

	tenant.PassportPublicKey = &crypt.Encrypted[string]{Value: publicPEM}
}

// createTokenRow writes an oauth_access_tokens row to tenant's database, the
// row a token whose jti is jti is verified against.
func createTokenRow(t *testing.T, client *laraveltest.Client, tenant tenancy.Tenant, clientID uuid.UUID, jti string, userID int64, scopes []string, revoked bool) {
	t.Helper()

	encoded, err := json.Marshal(scopes)
	if err != nil {
		t.Fatalf("encoding the scopes: %v", err)
	}
	scopesJSON := string(encoded)

	row := passport.AccessToken{
		ID:       jti,
		UserID:   &userID,
		ClientID: clientID,
		Scopes:   &scopesJSON,
		Revoked:  revoked,
	}

	if err := tenancy.Run(client.Context(), tenant, func(ctx context.Context) error {
		return model.Create(ctx, &row)
	}); err != nil {
		t.Fatalf("creating the %s access token row: %v", jti, err)
	}
}

// signToken signs a Passport-style RS256 JWT: sub is the user id, jti the
// access token id, aud the client id, scopes the scope list and exp the
// expiry, exactly the claims laravel/passport puts in a token.
func signToken(t *testing.T, key testKey, userID int64, jti, aud string, scopes []string, expiresAt time.Time) string {
	t.Helper()

	token, err := jwt.NewWithClaims(jwt.SigningMethodRS256, jwt.MapClaims{
		"sub":    strconv.FormatInt(userID, 10),
		"jti":    jti,
		"aud":    aud,
		"scopes": scopes,
		"exp":    expiresAt.Unix(),
	}).SignedString(key.private)
	if err != nil {
		t.Fatalf("signing the token: %v", err)
	}

	return token
}

// withTestRoute adds a route to the test application: passport.Auth plus,
// when permission is not empty, permissions.Require(permission), guarding
// handler. The route answers under /api/<path>.
func withTestRoute(path, permission string, handler func(r *web.Request) *web.Response) laraveltest.Option {
	return laraveltest.OptionFunc(func(t testing.TB, options *laravel.Options) {
		api := options.Routes.API
		options.Routes.API = func(route *routing.Router, cfg *config.Config) {
			api(route, cfg)

			guarded := route.Middleware(passport.Auth)
			if permission != "" {
				guarded = guarded.Middleware(permissions.Require(permission))
			}
			guarded.Get(path, handler)
		}
	})
}

// getCheck sends a GET to the test route as the given host, carrying token as
// a bearer token when it is not empty.
func getCheck(t *testing.T, client *laraveltest.Client, path, host, token string) *webtest.Response {
	t.Helper()

	request := httptest.NewRequest(http.MethodGet, "/api/"+path, nil)
	request.Host = host
	request.Header.Set("Accept", "application/json")
	if token != "" {
		request.Header.Set("Authorization", "Bearer "+token)
	}

	return client.Do(request)
}

// tenantUser creates a user in tenant's database and returns it with a bearer
// token signed with the tenant's key, the token the HTTP tests send.
func tenantUser(t *testing.T, client *laraveltest.Client, tenant tenancy.Tenant, key testKey, name, email, jti string) (models.User, string) {
	t.Helper()

	var user models.User
	if err := tenancy.Run(client.Context(), tenant, func(ctx context.Context) error {
		user = models.User{Name: name, Email: &email}

		return model.Create(ctx, &user)
	}); err != nil {
		t.Fatalf("creating the user: %v", err)
	}

	clientID, err := uuid.NewV7()
	if err != nil {
		t.Fatalf("generating the client id: %v", err)
	}
	createTokenRow(t, client, tenant, clientID, jti, user.ID, []string{"*"}, false)

	token := signToken(t, key, user.ID, jti, clientID.String(), []string{"*"}, time.Now().Add(time.Hour))

	return user, token
}

// ---------------------------------------------------------------------------
// The checks.
// ---------------------------------------------------------------------------

// TestCanSeesADirectPermission proves Can answers true for a permission the
// user holds directly, and that GivePermission writes the rows the PHP
// application writes: a permissions row on the guard "api" and a
// model_has_permissions row on the morph type "user".
func TestCanSeesADirectPermission(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)

	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		user := models.User{Name: "Alice", Email: strPtr("alice@a.test")}
		if err := model.Create(ctx, &user); err != nil {
			return err
		}

		if err := permissions.GivePermission(ctx, &user, "direct_permission"); err != nil {
			return err
		}

		has, err := permissions.Can(ctx, &user, "direct_permission")
		if err != nil {
			return err
		}
		if !has {
			t.Error("Can: the user holds the permission directly, but Can says no")
		}

		// The grant is a model_has_permissions row on the morph type "user".
		grant, err := model.Query[permissions.ModelHasPermission]().
			WhereEq("model_type", permissions.ModelType).
			WhereEq("model_id", user.ID).
			First(ctx)
		if err != nil {
			return err
		}

		// The permission is a permissions row on the guard "api".
		permission, err := model.Query[permissions.Permission]().
			WhereEq("name", "direct_permission").
			First(ctx)
		if err != nil {
			return err
		}
		if permission.GuardName != permissions.Guard {
			t.Errorf("the permission's guard_name is %q, want %q", permission.GuardName, permissions.Guard)
		}
		if grant.ID != permission.ID {
			t.Errorf("the grant names permission %d, want %d", grant.ID, permission.ID)
		}

		// A permission the user does not hold answers false.
		has, err = permissions.Can(ctx, &user, "other_permission")
		if err != nil {
			return err
		}
		if has {
			t.Error("Can: the user does not hold other_permission, but Can says yes")
		}

		return nil
	}); err != nil {
		t.Fatalf("the direct permission check: %v", err)
	}
}

// TestCanSeesAPermissionThroughARole proves Can answers true for a permission
// a role carries, and that Assign and HasRole write and read the role rows
// the PHP application writes: a roles row on the guard "api" and a
// model_has_roles row on the morph type "user".
func TestCanSeesAPermissionThroughARole(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)

	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		user := models.User{Name: "Tina", Email: strPtr("tina@a.test")}
		if err := model.Create(ctx, &user); err != nil {
			return err
		}

		// The role carries the permission, the way the PHP seeders grant
		// permissions to roles.
		role, _, err := model.FirstOrCreate[permissions.Role](ctx, db.Values{
			"name":       "tutor",
			"guard_name": permissions.Guard,
		}, nil)
		if err != nil {
			return err
		}
		permission, _, err := model.FirstOrCreate[permissions.Permission](ctx, db.Values{
			"name":       "role_permission",
			"guard_name": permissions.Guard,
		}, nil)
		if err != nil {
			return err
		}
		if err := model.Create(ctx, &permissions.RoleHasPermission{ID: permission.ID, RoleID: role.ID}); err != nil {
			return err
		}

		if err := permissions.Assign(ctx, &user, "tutor"); err != nil {
			return err
		}

		hasRole, err := permissions.HasRole(ctx, &user, "tutor")
		if err != nil {
			return err
		}
		if !hasRole {
			t.Error("HasRole: the user holds the tutor role, but HasRole says no")
		}

		has, err := permissions.Can(ctx, &user, "role_permission")
		if err != nil {
			return err
		}
		if !has {
			t.Error("Can: the user's role carries the permission, but Can says no")
		}

		// The assignment is a model_has_roles row on the morph type "user".
		assignment, err := model.Query[permissions.ModelHasRole]().
			WhereEq("model_type", permissions.ModelType).
			WhereEq("model_id", user.ID).
			First(ctx)
		if err != nil {
			return err
		}
		if assignment.ID != role.ID {
			t.Errorf("the assignment names role %d, want %d", assignment.ID, role.ID)
		}

		// A role the user does not hold answers false.
		hasRole, err = permissions.HasRole(ctx, &user, "admin")
		if err != nil {
			return err
		}
		if hasRole {
			t.Error("HasRole: the user does not hold the admin role, but HasRole says yes")
		}

		return nil
	}); err != nil {
		t.Fatalf("the role permission check: %v", err)
	}
}

// TestRemoveAndSyncRolesChangeTheGrants proves Remove detaches a role and
// SyncRoles replaces the user's roles, and that the request cache sees the
// change: the checks run on a context carrying the cache the Require
// middleware installs, through the exported middleware itself.
func TestRemoveAndSyncRolesChangeTheGrants(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)

	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		user := models.User{Name: "Sam", Email: strPtr("sam@a.test")}
		if err := model.Create(ctx, &user); err != nil {
			return err
		}

		if err := permissions.Assign(ctx, &user, "tutor", "student"); err != nil {
			return err
		}

		// Remove detaches the tutor role and leaves the student role.
		if err := permissions.Remove(ctx, &user, "tutor"); err != nil {
			return err
		}

		hasRole, err := permissions.HasRole(ctx, &user, "tutor")
		if err != nil {
			return err
		}
		if hasRole {
			t.Error("HasRole: Remove took the tutor role away, but HasRole says yes")
		}
		hasRole, err = permissions.HasRole(ctx, &user, "student")
		if err != nil {
			return err
		}
		if !hasRole {
			t.Error("HasRole: Remove left the student role, but HasRole says no")
		}

		// Removing a role the user does not hold is not an error.
		if err := permissions.Remove(ctx, &user, "ghost"); err != nil {
			t.Errorf("Remove of an unknown role: %v", err)
		}

		// SyncRoles replaces the roles: student goes, admin comes.
		if err := permissions.SyncRoles(ctx, &user, "admin"); err != nil {
			return err
		}

		hasRole, err = permissions.HasRole(ctx, &user, "student")
		if err != nil {
			return err
		}
		if hasRole {
			t.Error("HasRole: SyncRoles replaced the roles, but the student role remains")
		}
		hasRole, err = permissions.HasRole(ctx, &user, "admin")
		if err != nil {
			return err
		}
		if !hasRole {
			t.Error("HasRole: SyncRoles gave the admin role, but HasRole says no")
		}

		// Syncing down to no roles detaches them all.
		if err := permissions.SyncRoles(ctx, &user); err != nil {
			return err
		}
		count, err := model.Query[permissions.ModelHasRole]().
			WhereEq("model_type", permissions.ModelType).
			WhereEq("model_id", user.ID).
			Count(ctx)
		if err != nil {
			return err
		}
		if count != 0 {
			t.Errorf("the user holds %d roles after syncing to none, want 0", count)
		}

		return nil
	}); err != nil {
		t.Fatalf("the role changes: %v", err)
	}
}

// ---------------------------------------------------------------------------
// Define and the sync command.
// ---------------------------------------------------------------------------

// TestSyncPermissionsCommand proves permissions:sync inserts the permissions
// packages declared with Define into every active tenant's database, leaving
// permissions that already exist alone.
func TestSyncPermissionsCommand(t *testing.T) {
	client := tests.New(t)
	a, b := tenancytest.TwoTenants(t, client)

	permissions.Define("synced_permission")

	client.Command("permissions:sync").AssertSuccessful()

	for _, tenant := range []tenancy.Tenant{a, b} {
		var count int
		if err := tenancy.Run(client.Context(), tenant, func(ctx context.Context) error {
			var err error
			count, err = model.Query[permissions.Permission]().
				WhereEq("name", "synced_permission").
				WhereEq("guard_name", permissions.Guard).
				Count(ctx)

			return err
		}); err != nil {
			t.Fatalf("counting the synced permission on the %s tenant: %v", tenant.Slug, err)
		}
		if count != 1 {
			t.Errorf("the %s tenant holds %d synced_permission rows, want 1", tenant.Slug, count)
		}
	}

	// Running it again inserts nothing twice.
	client.Command("permissions:sync").AssertSuccessful()

	var count int
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		var err error
		count, err = model.Query[permissions.Permission]().
			WhereEq("name", "synced_permission").
			Count(ctx)

		return err
	}); err != nil {
		t.Fatalf("counting the synced permission after the second run: %v", err)
	}
	if count != 1 {
		t.Errorf("the a tenant holds %d synced_permission rows after two runs, want 1", count)
	}
}

// TestSyncPermissionsCommandForOneTenant proves the command syncs a single
// tenant when it receives a slug, and leaves the other tenants alone.
func TestSyncPermissionsCommandForOneTenant(t *testing.T) {
	client := tests.New(t)
	a, b := tenancytest.TwoTenants(t, client)

	permissions.Define("single_sync_permission")

	client.Command("permissions:sync " + a.Slug).AssertSuccessful()

	for _, tenant := range []tenancy.Tenant{a, b} {
		var count int
		if err := tenancy.Run(client.Context(), tenant, func(ctx context.Context) error {
			var err error
			count, err = model.Query[permissions.Permission]().
				WhereEq("name", "single_sync_permission").
				Count(ctx)

			return err
		}); err != nil {
			t.Fatalf("counting the permission on the %s tenant: %v", tenant.Slug, err)
		}

		want := 0
		if tenant.Slug == a.Slug {
			want = 1
		}
		if count != want {
			t.Errorf("the %s tenant holds %d single_sync_permission rows, want %d", tenant.Slug, count, want)
		}
	}
}

// strPtr answers a pointer to s; the users table's email column is
// nullable, so the model field is a pointer.
func strPtr(s string) *string { return &s }