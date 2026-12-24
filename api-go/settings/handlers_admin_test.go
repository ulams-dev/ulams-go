package settings_test

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/pem"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/google/uuid"
	"go.laravel.com/crypt"
	"go.laravel.com/db"
	"go.laravel.com/laraveltest"
	"go.laravel.com/model"

	"app/models"
	"app/passport"
	"app/permissions"
	"app/settings"
	"app/tenancy"
	"app/tenancy/tenancytest"
	"app/tests"
)

// This file ports the settings package's admin read-endpoint tests: the
// SettingsAnonymousAdminTest PHPUnit test
// (api/packages/settings/tests/API/SettingsAnonymousAdminTest.php) — the
// anonymous requests to the admin endpoints answer 401 — the
// SettingsTutorTest (api/packages/settings/tests/API/SettingsTutorTest.php)
// — a user holding only settings_list_readonly can list — and the read tests
// of SettingsAdminTest (api/packages/settings/tests/API/SettingsAdminTest.php,
// the index, the search, the pagination, the show and the groups; the write
// tests belong to task 101208). Plus the two-tenant isolation test every new
// endpoint gets and a test that proves the two policy checks split: the list
// policy (settings_list OR settings_list_readonly) on the index, the view
// policy (settings_read) on the show.
//
// The settings fixtures come from the package's DatabaseSeeder
// (settings.SeedDatabase), the Go counterpart of the PHP test's setUp seed;
// the users hold the permissions directly through permissions.GivePermission,
// the Go counterpart of the PHP test's assignRole.

// newAdminClient builds the test client with the application name the PHP
// test's TestCase sets ($app['config']->set('app.name', 'Lorem IPSUM')), so
// the config-type setting's data — the PHP config($key) accessor — resolves
// to it the way the PHP test asserts, and with the platform's S3 disk
// pointed at a fixed public URL (the newSettingsClient setup), so the
// DatabaseSeeder's image and file settings resolve their data to a disk URL
// the way the PHP Storage::url does.
func newAdminClient(t *testing.T) *laraveltest.Client {
	t.Helper()

	return tests.New(t, laraveltest.Env(map[string]string{
		"APP_NAME":              "Lorem IPSUM",
		"AWS_BUCKET":            "platform-bucket",
		"AWS_DEFAULT_REGION":    "us-east-1",
		"AWS_ACCESS_KEY_ID":     "key",
		"AWS_SECRET_ACCESS_KEY": "secret",
		"AWS_URL":               "http://example.storage",
	}))
}

// setupUser prepares tenant for an HTTP test: it stores a fresh Passport key
// pair on the tenant, creates the personal access client passport.Issue
// issues tokens for, drops the registry's cached entry so requests resolve
// the tenant with its new keys, creates a user holding the named permissions
// and returns the user with a bearer token issued for it, plus the tenant
// struct carrying the new keys — later helpers need it to issue more tokens
// for the same tenant.
func setupUser(t *testing.T, client *laraveltest.Client, tenant tenancy.Tenant, name, email string, perms ...string) (models.User, string, tenancy.Tenant) {
	t.Helper()

	setPassportKeys(t, client, &tenant)
	tenancy.RegistryFrom(client.Context()).Forget(tenant.APIHost)
	createPersonalAccessClient(t, client, tenant)

	user := createUser(t, client, tenant, name, email)

	if len(perms) > 0 {
		if err := tenancy.Run(client.Context(), tenant, func(ctx context.Context) error {
			return permissions.GivePermission(ctx, &user, perms...)
		}); err != nil {
			t.Fatalf("granting the permissions: %v", err)
		}
	}

	return user, issueToken(t, client, tenant, &user), tenant
}

// newToken creates a user of tenant and returns a bearer token issued for
// it, without granting any permission.
func newToken(t *testing.T, client *laraveltest.Client, tenant tenancy.Tenant, name, email string) string {
	t.Helper()

	user := createUser(t, client, tenant, name, email)

	return issueToken(t, client, tenant, &user)
}

// setPassportKeys stores a fresh RSA key pair on tenant: the private key PEM
// signs the tokens passport.Issue issues and the public key PEM is what
// passport.Verify checks them against. Both the tenant row and the struct
// are updated, the row first: model.Update drops a column whose field
// already holds the value.
func setPassportKeys(t *testing.T, client *laraveltest.Client, tenant *tenancy.Tenant) {
	t.Helper()

	private, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatalf("generating the RSA key pair: %v", err)
	}

	privatePEM := string(pem.EncodeToMemory(&pem.Block{
		Type:  "RSA PRIVATE KEY",
		Bytes: x509.MarshalPKCS1PrivateKey(private),
	}))

	der, err := x509.MarshalPKIXPublicKey(&private.PublicKey)
	if err != nil {
		t.Fatalf("marshalling the public key: %v", err)
	}
	publicPEM := string(pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: der}))

	if err := model.Update(client.Context(), tenant, db.Values{
		"passport_private_key": privatePEM,
		"passport_public_key":  publicPEM,
	}); err != nil {
		t.Fatalf("persisting the %s tenant's passport keys: %v", tenant.Slug, err)
	}

	tenant.PassportPrivateKey = &crypt.Encrypted[string]{Value: privatePEM}
	tenant.PassportPublicKey = &crypt.Encrypted[string]{Value: publicPEM}
}

// createPersonalAccessClient writes the oauth_clients row
// `php artisan passport:client --personal` creates for the tenant: the
// client passport.Issue issues tokens for.
func createPersonalAccessClient(t *testing.T, client *laraveltest.Client, tenant tenancy.Tenant) {
	t.Helper()

	clientID, err := uuid.NewV7()
	if err != nil {
		t.Fatalf("generating the client id: %v", err)
	}

	provider := "users"
	secret := "$2y$10$c2VjcmV0c2VjcmV0c2VjcmV0c2VjcmV0c2VjcmV0c2VjcmV0"
	row := passport.Client{
		ID:           clientID,
		Name:         tenant.Name + " Personal Access Client",
		Secret:       &secret,
		Provider:     &provider,
		RedirectURIs: "[]",
		GrantTypes:   `["personal_access","refresh_token"]`,
	}

	if err := tenancy.Run(client.Context(), tenant, func(ctx context.Context) error {
		return model.Create(ctx, &row)
	}); err != nil {
		t.Fatalf("creating the %s personal access client: %v", tenant.Slug, err)
	}
}

// createUser creates a user in tenant's database and returns it.
func createUser(t *testing.T, client *laraveltest.Client, tenant tenancy.Tenant, name, email string) models.User {
	t.Helper()

	var user models.User
	if err := tenancy.Run(client.Context(), tenant, func(ctx context.Context) error {
		user = models.User{Name: name, Email: &email}

		return model.Create(ctx, &user)
	}); err != nil {
		t.Fatalf("creating the user: %v", err)
	}

	return user
}

// issueToken issues a personal access token for user in tenant's context.
func issueToken(t *testing.T, client *laraveltest.Client, tenant tenancy.Tenant, user *models.User) string {
	t.Helper()

	var issued passport.IssuedToken
	if err := tenancy.Run(client.Context(), tenant, func(ctx context.Context) error {
		var err error
		issued, err = passport.Issue(ctx, user, "test", []string{"*"})

		return err
	}); err != nil {
		t.Fatalf("issuing the token: %v", err)
	}

	return issued.Token
}

// seedDatabase runs the package's DatabaseSeeder on tenant, the Go
// counterpart of the PHP test's setUp $this->seed(DatabaseSeeder::class):
// the eight sample settings the admin endpoints list.
func seedDatabase(t *testing.T, client *laraveltest.Client, tenant tenancy.Tenant) {
	t.Helper()

	if err := tenancy.Run(client.Context(), tenant, func(ctx context.Context) error {
		return settings.SeedDatabase(ctx)
	}); err != nil {
		t.Fatalf("seeding the database: %v", err)
	}
}

// firstSettingID answers the id of the first setting of tenant, the Go
// counterpart of the PHP test's Setting::first()->id.
func firstSettingID(t *testing.T, client *laraveltest.Client, tenant tenancy.Tenant) int64 {
	t.Helper()

	var setting settings.Setting
	if err := tenancy.Run(client.Context(), tenant, func(ctx context.Context) error {
		var err error
		setting, err = model.Query[settings.Setting]().First(ctx)

		return err
	}); err != nil {
		t.Fatalf("reading the first setting: %v", err)
	}

	return setting.ID
}

// TestAdminSettingsRequireAuthentication ports
// SettingsAnonymousAdminTest::test_admin_anonymous_fetch,
// test_admin_anonymous_fetch_paginate, test_admin_anonymous_show,
// test_admin_anonymous_groups, test_admin_anonymous_update and
// test_admin_anonymous_delete: an anonymous request to each admin settings
// endpoint answers the 401 the passport guard answers. The seventh method,
// test_admin_anonymous_create, is covered by
// TestThemeSettingsStudentsAndAnonymousCannotWrite (the anonymous POST to
// the same endpoint).
func TestAdminSettingsRequireAuthentication(t *testing.T) {
	client := newAdminClient(t)
	a, _ := tenancytest.TwoTenants(t, client)
	seedDatabase(t, client, a)

	id := strconv.FormatInt(firstSettingID(t, client, a), 10)

	anonymous := client.Do(apiRequest(http.MethodGet, "/api/admin/settings", tenancytest.HostA, "", nil))
	anonymous.AssertUnauthorized()

	paginated := client.Do(apiRequest(http.MethodGet, "/api/admin/settings?page=2", tenancytest.HostA, "", nil))
	paginated.AssertUnauthorized()

	show := client.Do(apiRequest(http.MethodGet, "/api/admin/settings/"+id, tenancytest.HostA, "", nil))
	show.AssertUnauthorized()

	groups := client.Do(apiRequest(http.MethodGet, "/api/admin/settings/groups", tenancytest.HostA, "", nil))
	groups.AssertUnauthorized()

	update := client.Do(apiRequest(http.MethodPut, "/api/admin/settings/"+id, tenancytest.HostA, "", map[string]any{
		"group":      "config",
		"key":        "app.env",
		"value":      "app.env",
		"public":     true,
		"enumerable": true,
		"type":       "config",
	}))
	update.AssertUnauthorized()

	destroy := client.Do(apiRequest(http.MethodDelete, "/api/admin/settings/"+id, tenancytest.HostA, "", nil))
	destroy.AssertUnauthorized()
}

// TestTutorCanListSettings ports SettingsTutorTest::test_settings_index: a
// user holding only settings_list_readonly — the permission the PHP seeder
// grants the tutor role — can list the settings. The answer carries the
// pagination envelope with the computed data of the seeded settings.
func TestTutorCanListSettings(t *testing.T) {
	client := newAdminClient(t)
	a, _ := tenancytest.TwoTenants(t, client)
	seedDatabase(t, client, a)

	_, token, _ := setupUser(t, client, a, "Tessa", "tessa@a.test",
		string(settings.PermissionSettingsListReadonly))

	response := client.Do(apiRequest(http.MethodGet, "/api/admin/settings", tenancytest.HostA, token, nil))
	response.AssertOK()
	response.AssertJSONPath("success", true)
	response.AssertJSONPath("message", "Order search results")
	response.AssertJSONPath("meta.current_page", 1)
	response.AssertJSONPath("meta.total", 8)

	// The computed data of the seeded settings: the enum setting's data
	// decodes to ["USD", "EUR"] and the config app.name setting's data is
	// the application name the client carries.
	response.AssertJSONPathWhere("data", func(items []map[string]any) bool {
		enum, config := false, false
		for _, item := range items {
			switch data := item["data"].(type) {
			case []any:
				if len(data) == 2 && data[0] == "USD" && data[1] == "EUR" {
					enum = true
				}
			case string:
				if data == "Lorem IPSUM" {
					config = true
				}
			}
		}

		return enum && config
	})
}

// TestAdminSettingsIndex ports SettingsAdminTest::test_admin_fetch: an
// admin user can list the settings through the pagination envelope.
func TestAdminSettingsIndex(t *testing.T) {
	client := newAdminClient(t)
	a, _ := tenancytest.TwoTenants(t, client)
	seedDatabase(t, client, a)

	_, token, _ := setupUser(t, client, a, "Alice", "alice@a.test",
		string(settings.PermissionSettingsList), string(settings.PermissionSettingsRead))

	response := client.Do(apiRequest(http.MethodGet, "/api/admin/settings", tenancytest.HostA, token, nil))
	response.AssertOK()
	response.AssertJSONPath("success", true)
	response.AssertJSONPath("message", "Order search results")
	response.AssertJSONPath("meta.current_page", 1)
	response.AssertJSONPath("meta.total", 8)

	response.AssertJSONPathWhere("data", func(items []map[string]any) bool {
		enum, config := false, false
		for _, item := range items {
			switch data := item["data"].(type) {
			case []any:
				if len(data) == 2 && data[0] == "USD" && data[1] == "EUR" {
					enum = true
				}
			case string:
				if data == "Lorem IPSUM" {
					config = true
				}
			}
		}

		return enum && config
	})
}

// TestAdminSettingsIndexWithoutPagination ports
// SettingsAdminTest::test_admin_fetch_without_pagination: per_page of zero
// or less answers the full list — the plain envelope without the meta key,
// the way the PHP sendResponseForResource answers a Collection.
func TestAdminSettingsIndexWithoutPagination(t *testing.T) {
	client := newAdminClient(t)
	a, _ := tenancytest.TwoTenants(t, client)
	seedDatabase(t, client, a)

	_, token, _ := setupUser(t, client, a, "Alice", "alice@a.test",
		string(settings.PermissionSettingsList))

	response := client.Do(apiRequest(http.MethodGet, "/api/admin/settings?per_page=-1", tenancytest.HostA, token, nil))
	response.AssertOK()
	response.AssertJSONPath("success", true)
	response.AssertJSONPath("message", "Order search results")
	response.AssertJSONCount("data", 8)
	response.AssertJSONMissingPath("meta")
}

// TestAdminSettingsIndexPaginate ports SettingsAdminTest::test_admin_fetch_paginate:
// the page query parameter selects the page; the answer carries the
// paginator state with current_page 2.
func TestAdminSettingsIndexPaginate(t *testing.T) {
	client := newAdminClient(t)
	a, _ := tenancytest.TwoTenants(t, client)
	seedDatabase(t, client, a)

	_, token, _ := setupUser(t, client, a, "Alice", "alice@a.test",
		string(settings.PermissionSettingsList))

	response := client.Do(apiRequest(http.MethodGet, "/api/admin/settings?page=2", tenancytest.HostA, token, nil))
	response.AssertOK()
	response.AssertJSONPath("meta.current_page", 2)
	response.AssertJSONPath("meta.total", 8)
}

// TestAdminSettingsIndexSearch ports SettingsAdminTest::test_admin_fetch_search:
// the group query parameter filters the settings by group, and the key
// parameter narrows the answer to the one setting the group and key name.
func TestAdminSettingsIndexSearch(t *testing.T) {
	client := newAdminClient(t)
	a, _ := tenancytest.TwoTenants(t, client)
	seedDatabase(t, client, a)

	_, token, _ := setupUser(t, client, a, "Alice", "alice@a.test",
		string(settings.PermissionSettingsList))

	// The DatabaseSeeder seeds images/tutor; the group filter answers the
	// images group and nothing else.
	byGroup := client.Do(apiRequest(http.MethodGet, "/api/admin/settings?group=images", tenancytest.HostA, token, nil))
	byGroup.AssertOK()
	byGroup.AssertJSONPathWhere("data", func(items []map[string]any) bool {
		if len(items) == 0 {
			return false
		}

		for _, item := range items {
			if item["group"] != "images" {
				return false
			}
		}

		return true
	})

	// The second setting the PHP test creates through firstOrCreate.
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		_, err := createSetting(ctx, "images", "test_test_test", "tutor_avatar.jpg", true, true, settings.SettingTypeImage, 0)

		return err
	}); err != nil {
		t.Fatalf("creating the second images setting: %v", err)
	}

	byKey := client.Do(apiRequest(http.MethodGet, "/api/admin/settings?group=images&key=test_test_test", tenancytest.HostA, token, nil))
	byKey.AssertOK()
	byKey.AssertJSONCount("data", 1)
	byKey.AssertJSONPath("data.0.key", "test_test_test")
	byKey.AssertJSONPath("data.0.group", "images")
}

// TestAdminSettingsShow ports SettingsAdminTest::test_admin_show: an admin
// user can read one setting through the SettingResource shape.
func TestAdminSettingsShow(t *testing.T) {
	client := newAdminClient(t)
	a, _ := tenancytest.TwoTenants(t, client)

	var setting settings.Setting
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		var err error
		setting, err = createSetting(ctx, "theme", "name", "ULAMS", true, true, settings.SettingTypeText, 0)

		return err
	}); err != nil {
		t.Fatalf("creating the setting: %v", err)
	}

	_, token, _ := setupUser(t, client, a, "Alice", "alice@a.test",
		string(settings.PermissionSettingsRead))

	response := client.Do(apiRequest(http.MethodGet, "/api/admin/settings/"+strconv.FormatInt(setting.ID, 10), tenancytest.HostA, token, nil))
	response.AssertOK()
	response.AssertJSONPath("success", true)
	response.AssertJSONPath("message", "Setting retrieved successfully")
	response.AssertJSONPath("data.id", setting.ID)
	response.AssertJSONPath("data.key", "name")
	response.AssertJSONPath("data.group", "theme")
	response.AssertJSONPath("data.value", "ULAMS")
	response.AssertJSONPath("data.public", true)
	response.AssertJSONPath("data.enumerable", true)
	response.AssertJSONPath("data.sort", 0)
	response.AssertJSONPath("data.type", "text")
	response.AssertJSONPath("data.data", "ULAMS")
}

// TestAdminSettingsShowNotFound ports SettingsAdminTest::test_not_found_show:
// a missing id answers the 404 the PHP sendError builds, with the sendError
// envelope.
func TestAdminSettingsShowNotFound(t *testing.T) {
	client := newAdminClient(t)
	a, _ := tenancytest.TwoTenants(t, client)

	_, token, _ := setupUser(t, client, a, "Alice", "alice@a.test",
		string(settings.PermissionSettingsRead))

	response := client.Do(apiRequest(http.MethodGet, "/api/admin/settings/9999", tenancytest.HostA, token, nil))
	response.AssertNotFound()
	response.AssertJSONPath("success", false)
	response.AssertJSONPath("message", "Setting not found")
}

// TestAdminSettingsGroups ports SettingsAdminTest::test_admin_groups: the
// groups endpoint answers the distinct group values of the settings table.
func TestAdminSettingsGroups(t *testing.T) {
	client := newAdminClient(t)
	a, _ := tenancytest.TwoTenants(t, client)
	seedDatabase(t, client, a)

	_, token, _ := setupUser(t, client, a, "Alice", "alice@a.test",
		string(settings.PermissionSettingsList))

	response := client.Do(apiRequest(http.MethodGet, "/api/admin/settings/groups", tenancytest.HostA, token, nil))
	response.AssertOK()
	response.AssertJSONPath("success", true)
	response.AssertJSONPath("message", "Settings groups retrieved successfully")
	response.AssertJSONPathWhere("data", func(groups []string) bool {
		return slices.Contains(groups, "currencies") && slices.Contains(groups, "images")
	})
}

// TestAdminSettingsTheTwoPoliciesSplit proves the two policy checks the PHP
// SettingsPolicy carries ride on the routes separately: the list policy
// (settings_list OR settings_list_readonly) answers the index, the view
// policy (settings_read) answers the show. A user holding only the readonly
// permission can list but not show; a user holding only the read permission
// can show but not list.
func TestAdminSettingsTheTwoPoliciesSplit(t *testing.T) {
	client := newAdminClient(t)
	a, _ := tenancytest.TwoTenants(t, client)
	seedDatabase(t, client, a)

	id := strconv.FormatInt(firstSettingID(t, client, a), 10)

	// The readonly user: the index answers, the show answers the 403.
	_, readonly, _ := setupUser(t, client, a, "Rita", "rita@a.test",
		string(settings.PermissionSettingsListReadonly))

	list := client.Do(apiRequest(http.MethodGet, "/api/admin/settings", tenancytest.HostA, readonly, nil))
	list.AssertOK()

	show := client.Do(apiRequest(http.MethodGet, "/api/admin/settings/"+id, tenancytest.HostA, readonly, nil))
	show.AssertForbidden()
	show.AssertExactJSON(map[string]string{"error": "This action is unauthorized."})

	// The read-only user: the show answers, the index answers the 403.
	_, reader, _ := setupUser(t, client, a, "Sara", "sara@a.test",
		string(settings.PermissionSettingsRead))

	read := client.Do(apiRequest(http.MethodGet, "/api/admin/settings/"+id, tenancytest.HostA, reader, nil))
	read.AssertOK()

	denied := client.Do(apiRequest(http.MethodGet, "/api/admin/settings", tenancytest.HostA, reader, nil))
	denied.AssertForbidden()
	denied.AssertExactJSON(map[string]string{"error": "This action is unauthorized."})
}

// TestAdminSettingsAreInvisibleAcrossTenants is the isolation test every new
// endpoint gets: a setting stored on tenant a is invisible to tenant b — the
// index is empty, the groups list is empty and the setting's id answers 404
// on b's host. The two tenants run on separate databases the tenancytest
// helper provisions; the handlers carry no tenancy code, the Identify
// middleware binds the database.
func TestAdminSettingsAreInvisibleAcrossTenants(t *testing.T) {
	client := newAdminClient(t)
	a, b := tenancytest.TwoTenants(t, client)

	seedDatabase(t, client, a)

	_, tokenA, _ := setupUser(t, client, a, "Alice", "alice@a.test",
		string(settings.PermissionSettingsList), string(settings.PermissionSettingsRead))
	_, tokenB, _ := setupUser(t, client, b, "Bob", "bob@b.test",
		string(settings.PermissionSettingsList), string(settings.PermissionSettingsRead))

	id := strconv.FormatInt(firstSettingID(t, client, a), 10)

	// The settings are visible on tenant a...
	listA := client.Do(apiRequest(http.MethodGet, "/api/admin/settings", tenancytest.HostA, tokenA, nil))
	listA.AssertOK()
	listA.AssertJSONPath("meta.total", 8)

	groupsA := client.Do(apiRequest(http.MethodGet, "/api/admin/settings/groups", tenancytest.HostA, tokenA, nil))
	groupsA.AssertOK()
	groupsA.AssertJSONPathWhere("data", func(groups []string) bool {
		return slices.Contains(groups, "currencies")
	})

	// ...and invisible on tenant b: the index is empty...
	listB := client.Do(apiRequest(http.MethodGet, "/api/admin/settings", tenancytest.HostB, tokenB, nil))
	listB.AssertOK()
	listB.AssertJSONPath("meta.total", 0)
	listB.AssertJSONPath("data", []any{})

	// ...the groups list is empty...
	groupsB := client.Do(apiRequest(http.MethodGet, "/api/admin/settings/groups", tenancytest.HostB, tokenB, nil))
	groupsB.AssertOK()
	groupsB.AssertJSONPath("data", []any{})

	// ...and the setting's id answers 404 there.
	missing := client.Do(apiRequest(http.MethodGet, "/api/admin/settings/"+id, tenancytest.HostB, tokenB, nil))
	missing.AssertNotFound()
}

// ---- Admin write endpoints (task 101208) ----
//
// The tests below port the write half of SettingsAdminTest
// (api/packages/settings/tests/API/SettingsAdminTest.php, lines 143-466):
// the store, update and destroy endpoints and the number/boolean/array type
// validation. The PHP tests act as an admin user holding every permission and
// read Setting::first(); the Go tests grant the one write permission each
// endpoint needs and read the first seeded setting the same way. The PHP
// sendResponse answers 200 for the store; the Go port answers 201 per the
// task's JSON shape (see port/packages/settings/deviations.md), so the create
// tests assert AssertCreated.

// settingIDWhere answers the id of the setting of tenant matching group and
// key — the Go counterpart of the PHP tests'
// Setting::query()->where(...)->value('id').
func settingIDWhere(t *testing.T, client *laraveltest.Client, tenant tenancy.Tenant, group, key string) int64 {
	t.Helper()

	var id int64
	if err := tenancy.Run(client.Context(), tenant, func(ctx context.Context) error {
		var err error
		id, err = model.Query[settings.Setting]().WhereEq("group", group).WhereEq("key", key).Value[int64](ctx, "id")

		return err
	}); err != nil {
		t.Fatalf("reading the setting id: %v", err)
	}

	return id
}

// settingValueWhere answers the value column of the setting of tenant
// matching group and key — the Go counterpart of the PHP tests'
// Setting::query()->where(...)->value('value').
func settingValueWhere(t *testing.T, client *laraveltest.Client, tenant tenancy.Tenant, group, key string) string {
	t.Helper()

	var value string
	if err := tenancy.Run(client.Context(), tenant, func(ctx context.Context) error {
		var err error
		value, err = model.Query[settings.Setting]().WhereEq("group", group).WhereEq("key", key).Value[string](ctx, "value")

		return err
	}); err != nil {
		t.Fatalf("reading the setting value: %v", err)
	}

	return value
}

// settingCountWhere answers how many settings of tenant match group and key —
// the Go counterpart of the PHP tests' Setting::query()->where(...)->count().
func settingCountWhere(t *testing.T, client *laraveltest.Client, tenant tenancy.Tenant, group, key string) int {
	t.Helper()

	var count int
	if err := tenancy.Run(client.Context(), tenant, func(ctx context.Context) error {
		var err error
		count, err = model.Query[settings.Setting]().WhereEq("group", group).WhereEq("key", key).Count(ctx)

		return err
	}); err != nil {
		t.Fatalf("counting the settings: %v", err)
	}

	return count
}

// deleteSettings removes the settings of tenant in group and, when key is not
// empty, in key — the Go counterpart of the PHP tests' setUp cleanup
// Setting::query()->where(...)->delete().
func deleteSettings(t *testing.T, client *laraveltest.Client, tenant tenancy.Tenant, group, key string) {
	t.Helper()

	if err := tenancy.Run(client.Context(), tenant, func(ctx context.Context) error {
		query := model.Query[settings.Setting]().WhereEq("group", group)
		if key != "" {
			query = query.WhereEq("key", key)
		}

		_, err := query.Delete(ctx)

		return err
	}); err != nil {
		t.Fatalf("deleting the settings: %v", err)
	}
}

// TestAdminSettingsCreate ports SettingsAdminTest::test_admin_create: an
// admin user stores a setting through POST /api/admin/settings and the answer
// carries the SettingResource of the created setting. The Go port answers 201
// (the PHP sendResponse answers 200; see deviations.md).
func TestAdminSettingsCreate(t *testing.T) {
	client := newAdminClient(t)
	a, _ := tenancytest.TwoTenants(t, client)
	seedDatabase(t, client, a)

	_, token, _ := setupUser(t, client, a, "Alice", "alice@a.test",
		string(settings.PermissionSettingsCreate))

	body := map[string]any{
		"group":      "config",
		"key":        "app.env",
		"value":      "app.env",
		"public":     true,
		"enumerable": true,
		"type":       "config",
	}

	response := client.Do(apiRequest(http.MethodPost, "/api/admin/settings", tenancytest.HostA, token, body))
	response.AssertCreated()
	response.AssertJSONPath("success", true)
	response.AssertJSONPath("message", "Setting saved successfully")
	response.AssertJSONPath("data.key", "app.env")
	response.AssertJSONPath("data.group", "config")
	response.AssertJSONPath("data.value", "app.env")
	response.AssertJSONPath("data.type", "config")
	response.AssertJSONPathWhere("data.id", func(id int64) bool { return id > 0 })
}

// TestAdminSettingsCreateNotDuplicate ports
// SettingsAdminTest::test_admin_create_not_duplicate: storing the same
// group and key twice find-or-creates one row — the second answer carries the
// first setting's id and the settings table holds a single row.
func TestAdminSettingsCreateNotDuplicate(t *testing.T) {
	client := newAdminClient(t)
	a, _ := tenancytest.TwoTenants(t, client)
	seedDatabase(t, client, a)

	_, token, _ := setupUser(t, client, a, "Alice", "alice@a.test",
		string(settings.PermissionSettingsCreate))

	body := map[string]any{
		"group":      "global",
		"key":        "logo",
		"value":      "//logo.png",
		"public":     true,
		"enumerable": true,
		"type":       "image",
	}

	first := client.Do(apiRequest(http.MethodPost, "/api/admin/settings", tenancytest.HostA, token, body))
	first.AssertCreated()
	first.AssertJSONPath("data.value", "//logo.png")

	var id int64
	first.AssertJSONPathWhere("data.id", func(v int64) bool { id = v; return v > 0 })

	second := client.Do(apiRequest(http.MethodPost, "/api/admin/settings", tenancytest.HostA, token, body))
	second.AssertCreated()
	second.AssertJSONPath("data.id", id)
	second.AssertJSONPath("data.value", "//logo.png")

	if count := settingCountWhere(t, client, a, "global", "logo"); count != 1 {
		t.Errorf("want 1 row, got %d", count)
	}
}

// TestAdminSettingsCreateTypedValues ports
// SettingsAdminTest::test_admin_create_number, test_admin_create_boolean and
// test_admin_create_array: the number, boolean and array types store their
// value and the answer's computed data carries it — the number as a float,
// the boolean as a bool and the array decoded. (The PHP array test reuses the
// boolean_field key; the Go test gives the array its own key so the three
// creates do not collide on the find-or-create.)
func TestAdminSettingsCreateTypedValues(t *testing.T) {
	client := newAdminClient(t)
	a, _ := tenancytest.TwoTenants(t, client)
	seedDatabase(t, client, a)

	_, token, _ := setupUser(t, client, a, "Alice", "alice@a.test",
		string(settings.PermissionSettingsCreate))

	number := client.Do(apiRequest(http.MethodPost, "/api/admin/settings", tenancytest.HostA, token, map[string]any{
		"group": "texts", "key": "number_field", "value": 123, "public": true, "enumerable": true, "type": "number",
	}))
	number.AssertCreated()
	number.AssertJSONPath("data.data", 123)

	boolean := client.Do(apiRequest(http.MethodPost, "/api/admin/settings", tenancytest.HostA, token, map[string]any{
		"group": "texts", "key": "boolean_field", "value": true, "public": true, "enumerable": true, "type": "boolean",
	}))
	boolean.AssertCreated()
	boolean.AssertJSONPath("data.data", true)

	array := client.Do(apiRequest(http.MethodPost, "/api/admin/settings", tenancytest.HostA, token, map[string]any{
		"group": "texts", "key": "array_field", "value": []any{"test1", "test2"}, "public": true, "enumerable": true, "type": "array",
	}))
	array.AssertCreated()
	array.AssertJSONPath("data.data", []any{"test1", "test2"})
}

// TestAdminSettingsCreateTypedValuesInvalid ports
// SettingsAdminTest::test_admin_create_number_invalid and
// test_admin_create_boolean_invalid: a value that is not a number or a
// boolean answers the 422 the validation throws.
func TestAdminSettingsCreateTypedValuesInvalid(t *testing.T) {
	client := newAdminClient(t)
	a, _ := tenancytest.TwoTenants(t, client)
	seedDatabase(t, client, a)

	_, token, _ := setupUser(t, client, a, "Alice", "alice@a.test",
		string(settings.PermissionSettingsCreate))

	number := client.Do(apiRequest(http.MethodPost, "/api/admin/settings", tenancytest.HostA, token, map[string]any{
		"group": "texts", "key": "number_field", "value": "invalid value", "public": true, "enumerable": true, "type": "number",
	}))
	number.AssertUnprocessable()

	boolean := client.Do(apiRequest(http.MethodPost, "/api/admin/settings", tenancytest.HostA, token, map[string]any{
		"group": "texts", "key": "boolean_field", "value": "invalid value", "public": true, "enumerable": true, "type": "boolean",
	}))
	boolean.AssertUnprocessable()
}

// TestAdminSettingsUpdate ports SettingsAdminTest::test_admin_update: an
// admin user updates a setting through PUT /api/admin/settings/{setting} and
// the answer carries the SettingResource of the updated setting; a missing id
// answers the 404.
func TestAdminSettingsUpdate(t *testing.T) {
	client := newAdminClient(t)
	a, _ := tenancytest.TwoTenants(t, client)
	seedDatabase(t, client, a)

	_, token, _ := setupUser(t, client, a, "Alice", "alice@a.test",
		string(settings.PermissionSettingsUpdate))

	id := strconv.FormatInt(firstSettingID(t, client, a), 10)

	body := map[string]any{
		"group":      "config",
		"key":        "app.env",
		"value":      "app.env",
		"public":     true,
		"enumerable": true,
		"type":       "config",
	}

	response := client.Do(apiRequest(http.MethodPut, "/api/admin/settings/"+id, tenancytest.HostA, token, body))
	response.AssertOK()
	response.AssertJSONPath("success", true)
	response.AssertJSONPath("message", "Setting updated successfully")
	response.AssertJSONPath("data.key", "app.env")
	response.AssertJSONPath("data.group", "config")
	response.AssertJSONPath("data.value", "app.env")

	missing := client.Do(apiRequest(http.MethodPut, "/api/admin/settings/9999", tenancytest.HostA, token, body))
	missing.AssertNotFound()
}

// TestAdminSettingsUpdateTypedValues ports
// SettingsAdminTest::test_admin_update_number, test_admin_update_boolean and
// test_admin_update_array: updating a setting to the number, boolean and
// array types stores their value and the answer's computed data carries it.
func TestAdminSettingsUpdateTypedValues(t *testing.T) {
	client := newAdminClient(t)
	a, _ := tenancytest.TwoTenants(t, client)
	seedDatabase(t, client, a)

	_, token, _ := setupUser(t, client, a, "Alice", "alice@a.test",
		string(settings.PermissionSettingsUpdate))

	id := strconv.FormatInt(firstSettingID(t, client, a), 10)
	path := "/api/admin/settings/" + id

	number := client.Do(apiRequest(http.MethodPut, path, tenancytest.HostA, token, map[string]any{
		"group": "config", "key": "number_field", "value": 123, "public": true, "enumerable": true, "type": "number",
	}))
	number.AssertOK()
	number.AssertJSONPath("data.data", 123)

	boolean := client.Do(apiRequest(http.MethodPut, path, tenancytest.HostA, token, map[string]any{
		"group": "texts", "key": "boolean_field", "value": true, "public": true, "enumerable": true, "type": "boolean",
	}))
	boolean.AssertOK()
	boolean.AssertJSONPath("data.data", true)

	array := client.Do(apiRequest(http.MethodPut, path, tenancytest.HostA, token, map[string]any{
		"group": "texts", "key": "array_field", "value": []any{"test1"}, "public": true, "enumerable": true, "type": "array",
	}))
	array.AssertOK()
	array.AssertJSONPath("data.data", []any{"test1"})
}

// TestAdminSettingsUpdateTypedValuesInvalid ports
// SettingsAdminTest::test_admin_update_number_invalid and
// test_admin_update_boolean_invalid: a value that is not a number or a
// boolean answers the 422 the validation throws.
func TestAdminSettingsUpdateTypedValuesInvalid(t *testing.T) {
	client := newAdminClient(t)
	a, _ := tenancytest.TwoTenants(t, client)
	seedDatabase(t, client, a)

	_, token, _ := setupUser(t, client, a, "Alice", "alice@a.test",
		string(settings.PermissionSettingsUpdate))

	id := strconv.FormatInt(firstSettingID(t, client, a), 10)
	path := "/api/admin/settings/" + id

	number := client.Do(apiRequest(http.MethodPut, path, tenancytest.HostA, token, map[string]any{
		"group": "config", "key": "number_field", "value": "invalid", "public": true, "enumerable": true, "type": "number",
	}))
	number.AssertUnprocessable()

	boolean := client.Do(apiRequest(http.MethodPut, path, tenancytest.HostA, token, map[string]any{
		"group": "config", "key": "boolean_field", "value": "invalid", "public": true, "enumerable": true, "type": "boolean",
	}))
	boolean.AssertUnprocessable()
}

// TestAdminSettingsDelete ports SettingsAdminTest::test_admin_delete: an
// admin user deletes a setting through DELETE /api/admin/settings/{setting};
// the answer is the sendSuccess body without a data key, and deleting the
// same setting again answers the 404.
func TestAdminSettingsDelete(t *testing.T) {
	client := newAdminClient(t)
	a, _ := tenancytest.TwoTenants(t, client)
	seedDatabase(t, client, a)

	_, token, _ := setupUser(t, client, a, "Alice", "alice@a.test",
		string(settings.PermissionSettingsDelete))

	id := strconv.FormatInt(firstSettingID(t, client, a), 10)

	deleted := client.Do(apiRequest(http.MethodDelete, "/api/admin/settings/"+id, tenancytest.HostA, token, nil))
	deleted.AssertOK()
	deleted.AssertJSONPath("success", true)
	deleted.AssertJSONPath("message", "Setting deleted successfully")
	deleted.AssertJSONMissingPath("data")

	again := client.Do(apiRequest(http.MethodDelete, "/api/admin/settings/"+id, tenancytest.HostA, token, nil))
	again.AssertNotFound()
}

// ---- Theme and language validation hooks (task 101208) ----
//
// The tests below port ThemeSettingsTest
// (api/packages/settings/tests/API/ThemeSettingsTest.php) and
// DefaultLanguageTest
// (api/packages/settings/tests/API/DefaultLanguageTest.php): the theme group
// and the global.language setting the create and update requests validate
// through the ThemeSettings and DefaultLanguage hooks. The PHP tests seed the
// database, drop the group's settings and act as an admin; the Go tests seed
// the database, drop the group's settings and grant the write permissions.

// themeBody builds the create input the ThemeSettingsTest sends: a theme
// group setting of the text type.
func themeBody(key, value string) map[string]any {
	return map[string]any{
		"group": "theme", "key": key, "type": "text", "value": value,
		"public": true, "enumerable": true,
	}
}

// languageBody builds the create input the DefaultLanguageTest sends: the
// global.language setting of the text type.
func languageBody(value string) map[string]any {
	return map[string]any{
		"group": "global", "key": "language", "type": "text", "value": value,
		"public": true, "enumerable": true,
	}
}

// TestThemeSettingsAcceptsEveryPreset ports
// ThemeSettingsTest::testEveryPresetOfTheListIsAccepted: every preset of the
// manifest is accepted as the theme.theme value and the public list publishes
// it.
func TestThemeSettingsAcceptsEveryPreset(t *testing.T) {
	client := newAdminClient(t)
	a, _ := tenancytest.TwoTenants(t, client)
	seedDatabase(t, client, a)
	deleteSettings(t, client, a, "theme", "")

	_, token, _ := setupUser(t, client, a, "Alice", "alice@a.test",
		string(settings.PermissionSettingsCreate))

	for _, preset := range []string{"coffee", "oncall", "nightsky", "gravity", "poland", "ulam"} {
		deleteSettings(t, client, a, "theme", "theme")

		created := client.Do(apiRequest(http.MethodPost, "/api/admin/settings", tenancytest.HostA, token, themeBody("theme", preset)))
		created.AssertCreated()

		list := client.Do(apiRequest(http.MethodGet, "/api/settings", tenancytest.HostA, "", nil))
		list.AssertOK()
		list.AssertJSONPath("data.theme.theme", preset)
	}
}

// TestThemeSettingsRefusesPresetOutsideTheList ports
// ThemeSettingsTest::testAPresetOutsideTheListIsRefused: a value that is not
// a preset of the manifest answers the 422 and nothing is stored.
func TestThemeSettingsRefusesPresetOutsideTheList(t *testing.T) {
	client := newAdminClient(t)
	a, _ := tenancytest.TwoTenants(t, client)
	seedDatabase(t, client, a)
	deleteSettings(t, client, a, "theme", "")

	_, token, _ := setupUser(t, client, a, "Alice", "alice@a.test",
		string(settings.PermissionSettingsCreate))

	for _, value := range []string{"platform", "Poland", "dark", ""} {
		response := client.Do(apiRequest(http.MethodPost, "/api/admin/settings", tenancytest.HostA, token, themeBody("theme", value)))
		response.AssertUnprocessable()
	}

	if count := settingCountWhere(t, client, a, "theme", "theme"); count != 0 {
		t.Errorf("want 0 rows, got %d", count)
	}
}

// TestThemeSettingsAccentIsHexColour ports
// ThemeSettingsTest::testTheAccentIsASixDigitHexColour: the theme.accent
// value is a six digit hex colour; anything else answers the 422 and the
// stored value stays the accepted one.
func TestThemeSettingsAccentIsHexColour(t *testing.T) {
	client := newAdminClient(t)
	a, _ := tenancytest.TwoTenants(t, client)
	seedDatabase(t, client, a)
	deleteSettings(t, client, a, "theme", "")

	_, token, _ := setupUser(t, client, a, "Alice", "alice@a.test",
		string(settings.PermissionSettingsCreate))

	good := client.Do(apiRequest(http.MethodPost, "/api/admin/settings", tenancytest.HostA, token, themeBody("accent", "#C8102e")))
	good.AssertCreated()

	for _, value := range []string{"c8102e", "#fff", "red", "rgb(1,2,3)", "#c8102e; background:red", "#c8102eaa", ""} {
		response := client.Do(apiRequest(http.MethodPost, "/api/admin/settings", tenancytest.HostA, token, themeBody("accent", value)))
		response.AssertUnprocessable()
	}

	if value := settingValueWhere(t, client, a, "theme", "accent"); value != "#C8102e" {
		t.Errorf("want #C8102e, got %q", value)
	}
}

// TestThemeSettingsUpdateIsCheckedToo ports
// ThemeSettingsTest::testUpdatingTheStoredSettingIsCheckedToo: the update
// request validates the theme value too — reading the stored row's group and
// key when the body names neither.
func TestThemeSettingsUpdateIsCheckedToo(t *testing.T) {
	client := newAdminClient(t)
	a, _ := tenancytest.TwoTenants(t, client)
	seedDatabase(t, client, a)
	deleteSettings(t, client, a, "theme", "")

	_, token, _ := setupUser(t, client, a, "Alice", "alice@a.test",
		string(settings.PermissionSettingsCreate), string(settings.PermissionSettingsUpdate))

	created := client.Do(apiRequest(http.MethodPost, "/api/admin/settings", tenancytest.HostA, token, themeBody("theme", "coffee")))
	created.AssertCreated()

	id := settingIDWhere(t, client, a, "theme", "theme")
	path := "/api/admin/settings/" + strconv.FormatInt(id, 10)

	bad := client.Do(apiRequest(http.MethodPut, path, tenancytest.HostA, token, map[string]any{"value": "neon"}))
	bad.AssertUnprocessable()

	good := client.Do(apiRequest(http.MethodPut, path, tenancytest.HostA, token, map[string]any{"value": "poland"}))
	good.AssertOK()

	if value := settingValueWhere(t, client, a, "theme", "theme"); value != "poland" {
		t.Errorf("want poland, got %q", value)
	}
}

// TestThemeSettingsLogoRefused ports
// ThemeSettingsTest::testTheLogoCannotBeSetThroughTheGenericEndpoints: the
// theme.logo value is refused on the generic endpoints — the logo is written
// only by the logo endpoint.
func TestThemeSettingsLogoRefused(t *testing.T) {
	client := newAdminClient(t)
	a, _ := tenancytest.TwoTenants(t, client)
	seedDatabase(t, client, a)
	deleteSettings(t, client, a, "theme", "")

	_, token, _ := setupUser(t, client, a, "Alice", "alice@a.test",
		string(settings.PermissionSettingsCreate))

	response := client.Do(apiRequest(http.MethodPost, "/api/admin/settings", tenancytest.HostA, token, themeBody("logo", "https://evil.example/x.png")))
	response.AssertUnprocessable()

	if count := settingCountWhere(t, client, a, "theme", "logo"); count != 0 {
		t.Errorf("want 0 rows, got %d", count)
	}
}

// TestThemeSettingsAltTextLimit ports ThemeSettingsTest::testTheAltTextHasALimit:
// the theme.logoAlt value is text of at most 120 characters.
func TestThemeSettingsAltTextLimit(t *testing.T) {
	client := newAdminClient(t)
	a, _ := tenancytest.TwoTenants(t, client)
	seedDatabase(t, client, a)
	deleteSettings(t, client, a, "theme", "")

	_, token, _ := setupUser(t, client, a, "Alice", "alice@a.test",
		string(settings.PermissionSettingsCreate))

	good := client.Do(apiRequest(http.MethodPost, "/api/admin/settings", tenancytest.HostA, token, themeBody("logoAlt", "Acme Coffee")))
	good.AssertCreated()

	bad := client.Do(apiRequest(http.MethodPost, "/api/admin/settings", tenancytest.HostA, token, themeBody("logoAlt", strings.Repeat("a", 121))))
	bad.AssertUnprocessable()
}

// TestThemeSettingsOtherGroupsUnaffected ports
// ThemeSettingsTest::testOtherGroupsAreNotAffected: the theme hook only
// touches the theme group; another group's theme key is a plain setting.
func TestThemeSettingsOtherGroupsUnaffected(t *testing.T) {
	client := newAdminClient(t)
	a, _ := tenancytest.TwoTenants(t, client)
	seedDatabase(t, client, a)

	_, token, _ := setupUser(t, client, a, "Alice", "alice@a.test",
		string(settings.PermissionSettingsCreate))

	body := map[string]any{
		"group": "other", "key": "theme", "type": "text", "value": "whatever",
		"public": true, "enumerable": true,
	}

	response := client.Do(apiRequest(http.MethodPost, "/api/admin/settings", tenancytest.HostA, token, body))
	response.AssertCreated()
}

// TestThemeSettingsStudentsAndAnonymousCannotWrite ports
// ThemeSettingsTest::testStudentsAndAnonymousCannotWrite: an anonymous
// request answers the 401 and a user without the create permission answers
// the 403; nothing is stored.
func TestThemeSettingsStudentsAndAnonymousCannotWrite(t *testing.T) {
	client := newAdminClient(t)
	a, _ := tenancytest.TwoTenants(t, client)
	seedDatabase(t, client, a)
	deleteSettings(t, client, a, "theme", "")

	anonymous := client.Do(apiRequest(http.MethodPost, "/api/admin/settings", tenancytest.HostA, "", themeBody("theme", "poland")))
	anonymous.AssertUnauthorized()

	_, student, _ := setupUser(t, client, a, "Stu", "stu@a.test")
	forbidden := client.Do(apiRequest(http.MethodPost, "/api/admin/settings", tenancytest.HostA, student, themeBody("theme", "poland")))
	forbidden.AssertForbidden()

	if count := settingCountWhere(t, client, a, "theme", "theme"); count != 0 {
		t.Errorf("want 0 rows, got %d", count)
	}
}

// TestDefaultLanguageCreatesAndPublishes ports
// DefaultLanguageTest::testCreatesTheDefaultLanguageAndPublishesIt: the
// global.language setting is created for en, pl and zh and the public list
// publishes it.
func TestDefaultLanguageCreatesAndPublishes(t *testing.T) {
	client := newAdminClient(t)
	a, _ := tenancytest.TwoTenants(t, client)
	seedDatabase(t, client, a)
	deleteSettings(t, client, a, "global", "language")

	_, token, _ := setupUser(t, client, a, "Alice", "alice@a.test",
		string(settings.PermissionSettingsCreate))

	for _, code := range []string{"en", "pl", "zh"} {
		deleteSettings(t, client, a, "global", "language")

		created := client.Do(apiRequest(http.MethodPost, "/api/admin/settings", tenancytest.HostA, token, languageBody(code)))
		created.AssertCreated()

		list := client.Do(apiRequest(http.MethodGet, "/api/settings", tenancytest.HostA, "", nil))
		list.AssertOK()
		list.AssertJSONPath("data.global.language", code)
	}
}

// TestDefaultLanguageRefusesUnknown ports
// DefaultLanguageTest::testRefusesALanguageTheLearnerAppDoesNotKnow: a
// language code the learner app does not know answers the 422 and nothing is
// stored.
func TestDefaultLanguageRefusesUnknown(t *testing.T) {
	client := newAdminClient(t)
	a, _ := tenancytest.TwoTenants(t, client)
	seedDatabase(t, client, a)
	deleteSettings(t, client, a, "global", "language")

	_, token, _ := setupUser(t, client, a, "Alice", "alice@a.test",
		string(settings.PermissionSettingsCreate))

	for _, code := range []string{"de", "PL", "pl-PL", "Polish", ""} {
		response := client.Do(apiRequest(http.MethodPost, "/api/admin/settings", tenancytest.HostA, token, languageBody(code)))
		response.AssertUnprocessable()
	}

	if count := settingCountWhere(t, client, a, "global", "language"); count != 0 {
		t.Errorf("want 0 rows, got %d", count)
	}
}

// TestDefaultLanguageUpdateIsCheckedToo ports
// DefaultLanguageTest::testUpdatingTheStoredSettingIsCheckedToo: the update
// request validates the language value too — reading the stored row's group
// and key when the body names neither.
func TestDefaultLanguageUpdateIsCheckedToo(t *testing.T) {
	client := newAdminClient(t)
	a, _ := tenancytest.TwoTenants(t, client)
	seedDatabase(t, client, a)
	deleteSettings(t, client, a, "global", "language")

	_, token, _ := setupUser(t, client, a, "Alice", "alice@a.test",
		string(settings.PermissionSettingsCreate), string(settings.PermissionSettingsUpdate))

	created := client.Do(apiRequest(http.MethodPost, "/api/admin/settings", tenancytest.HostA, token, languageBody("pl")))
	created.AssertCreated()

	id := settingIDWhere(t, client, a, "global", "language")
	path := "/api/admin/settings/" + strconv.FormatInt(id, 10)

	bad := client.Do(apiRequest(http.MethodPut, path, tenancytest.HostA, token, map[string]any{"value": "de"}))
	bad.AssertUnprocessable()

	good := client.Do(apiRequest(http.MethodPut, path, tenancytest.HostA, token, map[string]any{"value": "zh"}))
	good.AssertOK()

	if value := settingValueWhere(t, client, a, "global", "language"); value != "zh" {
		t.Errorf("want zh, got %q", value)
	}
}

// TestDefaultLanguageOtherSettingsUnaffected ports
// DefaultLanguageTest::testOtherSettingsAreNotAffected: the language hook
// only touches global.language; another global key is a plain setting.
func TestDefaultLanguageOtherSettingsUnaffected(t *testing.T) {
	client := newAdminClient(t)
	a, _ := tenancytest.TwoTenants(t, client)
	seedDatabase(t, client, a)

	_, token, _ := setupUser(t, client, a, "Alice", "alice@a.test",
		string(settings.PermissionSettingsCreate))

	body := map[string]any{
		"group": "global", "key": "companyName", "type": "text", "value": "Not a language code",
		"public": true, "enumerable": true,
	}

	response := client.Do(apiRequest(http.MethodPost, "/api/admin/settings", tenancytest.HostA, token, body))
	response.AssertCreated()
}

// TestDefaultLanguageAdminOnly ports
// DefaultLanguageTest::testNobodyWithoutAnAdminRoleCanChangeIt: an anonymous
// request answers the 401 and a user without the create permission answers
// the 403; nothing is stored.
func TestDefaultLanguageAdminOnly(t *testing.T) {
	client := newAdminClient(t)
	a, _ := tenancytest.TwoTenants(t, client)
	seedDatabase(t, client, a)
	deleteSettings(t, client, a, "global", "language")

	anonymous := client.Do(apiRequest(http.MethodPost, "/api/admin/settings", tenancytest.HostA, "", languageBody("pl")))
	anonymous.AssertUnauthorized()

	_, student, _ := setupUser(t, client, a, "Stu", "stu@a.test")
	forbidden := client.Do(apiRequest(http.MethodPost, "/api/admin/settings", tenancytest.HostA, student, languageBody("pl")))
	forbidden.AssertForbidden()

	if count := settingCountWhere(t, client, a, "global", "language"); count != 0 {
		t.Errorf("want 0 rows, got %d", count)
	}
}

// ---- ThemePresets structural checks (task 101208) ----
//
// The tests below port the structural checks of ThemePresetsTest
// (api/packages/settings/tests/Unit/ThemePresetsTest.php). The PHP
// testTheApiCopyIsTheCatalogueManifest compares the API manifest against
// front/ui/catalogue/themes.json across repositories; the Go port embeds the
// manifest, so that cross-repo check is not ported (see deviations.md).

// TestThemePresetsTokensAndBackground ports
// ThemePresetsTest::testEveryPresetHasItsTokensAndAReadableBackground: the
// preset list holds the six presets in display order, every preset carries
// its colour tokens as six digit hex colours and its background is readable.
func TestThemePresetsTokensAndBackground(t *testing.T) {
	presets := settings.ThemePresets{}

	wantNames := []string{"coffee", "oncall", "nightsky", "gravity", "poland", "ulam"}
	if !slices.Equal(presets.Names(), wantNames) {
		t.Fatalf("want names %v, got %v", wantNames, presets.Names())
	}

	tokenPattern := regexp.MustCompile(`^#[0-9a-f]{6}$`)
	tokens := []string{"bg", "card", "text", "muted", "primary", "onPrimary", "accent", "border", "themeColor"}
	for name, preset := range presets.All() {
		for _, token := range tokens {
			value, _ := preset[token].(string)
			if !tokenPattern.MatchString(value) {
				t.Errorf("%s.%s: want a six digit hex colour, got %q", name, token, value)
			}
		}

		background, found := presets.Background(name)
		if !found {
			t.Errorf("%s: the background is not readable", name)

			continue
		}

		if want, _ := preset["bg"].(string); background != want {
			t.Errorf("%s: background %q, want %q", name, background, want)
		}
	}
}

// TestThemePresetsLookups ports ThemePresetsTest::testLookups: the has,
// background and isAccent lookups answer what the PHP class answers.
func TestThemePresetsLookups(t *testing.T) {
	presets := settings.ThemePresets{}

	if !presets.Has("poland") {
		t.Error("poland is a preset")
	}
	if presets.Has("platform") {
		t.Error("platform is not a preset")
	}
	if presets.Has([]string{"poland"}) {
		t.Error("a list is not a preset name")
	}
	if _, found := presets.Background("nope"); found {
		t.Error("nope has no background")
	}
	if !presets.IsAccent("#c8102E") {
		t.Error("#c8102E is a six digit hex colour")
	}
	for _, bad := range []any{"c8102e", "#fff", "#c8102e00", "red", "", nil, 12} {
		if presets.IsAccent(bad) {
			t.Errorf("%v is a six digit hex colour", bad)
		}
	}
}

// TestAdminSettingsWritesAreInvisibleAcrossTenants is the isolation test
// every new endpoint gets: a setting created on tenant a is invisible to
// tenant b — updating and deleting a's setting answer the 404 on b, and the
// setting stays on a. The two tenants run on separate databases the
// tenancytest helper provisions; the handlers carry no tenancy code.
func TestAdminSettingsWritesAreInvisibleAcrossTenants(t *testing.T) {
	client := newAdminClient(t)
	a, b := tenancytest.TwoTenants(t, client)

	_, tokenA, _ := setupUser(t, client, a, "Alice", "alice@a.test",
		string(settings.PermissionSettingsRead), string(settings.PermissionSettingsCreate), string(settings.PermissionSettingsUpdate), string(settings.PermissionSettingsDelete))
	_, tokenB, _ := setupUser(t, client, b, "Bob", "bob@b.test",
		string(settings.PermissionSettingsRead), string(settings.PermissionSettingsCreate), string(settings.PermissionSettingsUpdate), string(settings.PermissionSettingsDelete))

	body := map[string]any{
		"group": "config", "key": "isolated", "value": "a-value",
		"public": true, "enumerable": true, "type": "text",
	}

	created := client.Do(apiRequest(http.MethodPost, "/api/admin/settings", tenancytest.HostA, tokenA, body))
	created.AssertCreated()

	var id int64
	created.AssertJSONPathWhere("data.id", func(v int64) bool { id = v; return true })
	path := "/api/admin/settings/" + strconv.FormatInt(id, 10)

	// The setting is visible on tenant a...
	showA := client.Do(apiRequest(http.MethodGet, path, tenancytest.HostA, tokenA, nil))
	showA.AssertOK()
	showA.AssertJSONPath("data.value", "a-value")

	// ...updating a's setting answers the 404 on tenant b...
	updateB := client.Do(apiRequest(http.MethodPut, path, tenancytest.HostB, tokenB, map[string]any{"value": "b-value"}))
	updateB.AssertNotFound()

	// ...and deleting a's setting answers the 404 on tenant b...
	deleteB := client.Do(apiRequest(http.MethodDelete, path, tenancytest.HostB, tokenB, nil))
	deleteB.AssertNotFound()

	// The setting is still on tenant a, untouched by b.
	showA2 := client.Do(apiRequest(http.MethodGet, path, tenancytest.HostA, tokenA, nil))
	showA2.AssertOK()
	showA2.AssertJSONPath("data.value", "a-value")
}
