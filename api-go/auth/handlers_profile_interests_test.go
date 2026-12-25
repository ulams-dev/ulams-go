package auth_test

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"

	laravel "go.laravel.com"
	"go.laravel.com/laraveltest"
	"go.laravel.com/model"

	"app/auth"
	"app/contracts"
	"app/models"
	"app/tenancy"
	"app/tenancy/tenancytest"
	"app/tests"
)

// This file ports the profile interests and settings handler tests for the
// three handlers (task 101319): ProfileAPIController@interests, @settings
// and @settingsUpdate. It covers the behaviour the PHP ProfileApiTest
// asserts for these routes — the interests replaced and the refreshed
// user's interests answered, the settings read back as a flat key → value
// object with the UserSettingValueCast applied to the option_ keys, and
// the settings written one row per key — plus the two-tenant isolation
// test every new endpoint gets. The full 1:1 port of
// tests/API/ProfileApiTest.php lands in task 101337.
//
// The categories package is not ported, so the tests fake it through the
// contracts registry (the profileCategoriesPackage helper below, over the
// fakeCategories the user-repository tests define) and create the
// categories table the interests relation's eager load reads; the
// model-fields fake carries no fields, so the additional-fields step is a
// no-op. The tokens are plain passport tokens without an api_token_meta
// row, the login tokens: the EnforceTokenScopes middleware maps the
// profile interests and settings endpoints to the "learner" area, which a
// login token with no token context passes (the middleware lets a context-
// less token through).

// profileCategoriesPackage provides the contracts.Categories fake over the
// given existing category ids, the port/CONTRACTS.md test pattern.
type profileCategoriesPackage struct {
	existing map[int64]bool
}

// Register provides the fake categories over the given ids.
func (p profileCategoriesPackage) Register(app *laravel.Registrar) error {
	contracts.Provide[contracts.Categories](app, fakeCategories{existing: p.existing})

	return nil
}

// profileInterestsClient builds the test client the interests and settings
// handler tests need: the administrable-config and model-fields fakes the
// other handler tests carry and a categories fake confirming the category
// ids 1 and 2.
func profileInterestsClient(t *testing.T) *laraveltest.Client {
	t.Helper()

	return tests.New(t,
		laraveltest.OptionFunc(func(t testing.TB, options *laravel.Options) {
			options.Packages = append(options.Packages,
				fakeAdministrableConfigPackage{values: map[string]any{}},
				fakeModelFieldsPackage{fieldTypes: map[string]contracts.FieldMeta{}},
				profileCategoriesPackage{existing: map[int64]bool{1: true, 2: true}},
			)
		}),
	)
}

// setupInterestsUser prepares tenant for the interests and settings
// handler tests: the Passport key pair, the personal access client, the
// categories table the interests relation's eager load reads, a user
// holding the user-interest_update_self and user-setting_update_self
// permissions the UserPolicy's self branches check, and a bearer token
// issued for the user. It answers the user and the token.
func setupInterestsUser(t *testing.T, client *laraveltest.Client, tenant tenancy.Tenant, name, email string) (models.User, string) {
	t.Helper()

	setupTokenTenant(t, client, &tenant)
	ensureTable(t, client, tenant, "categories", categoriesDDL)

	user := createServiceUser(t, client, tenant, name, email, "secret", true, true)

	grantPolicyPermission(t, client, tenant, &user.User, string(auth.PermissionUserInterestUpdateSelf))
	grantPolicyPermission(t, client, tenant, &user.User, string(auth.PermissionUserSettingUpdateSelf))

	token := issueProfileToken(t, client, tenant, &user.User)

	return user.User, token
}

// createSetting writes one user_settings row of the user in tenant's
// database.
func createSetting(t *testing.T, client *laraveltest.Client, tenant tenancy.Tenant, userID int64, key, value string) {
	t.Helper()

	if err := tenancy.Run(client.Context(), tenant, func(ctx context.Context) error {
		return model.Create(ctx, &auth.UserSetting{ID: userID, Key: key, Value: &value})
	}); err != nil {
		t.Fatalf("creating the %s setting: %v", key, err)
	}
}

// readSettingKeys answers the keys of the user's user_settings rows in
// tenant's database, for the database-side assertions.
func readSettingKeys(t *testing.T, client *laraveltest.Client, tenant tenancy.Tenant, userID int64) []string {
	t.Helper()

	var keys []string
	if err := tenancy.Run(client.Context(), tenant, func(ctx context.Context) error {
		var err error
		keys, err = model.Query[auth.UserSetting]().
			WhereEq("user_id", userID).
			Pluck[string](ctx, "key")

		return err
	}); err != nil {
		t.Fatalf("reading the %s settings: %v", tenant.Slug, err)
	}

	return keys
}

// readInterestIDs answers the category ids of the user's category_user
// pivot rows in tenant's database, for the database-side assertions.
func readInterestIDs(t *testing.T, client *laraveltest.Client, tenant tenancy.Tenant, userID int64) []int64 {
	t.Helper()

	var ids []int64
	if err := tenancy.Run(client.Context(), tenant, func(ctx context.Context) error {
		var err error
		ids, err = model.Query[auth.CategoryUser]().
			WhereEq("user_id", userID).
			Pluck[int64](ctx, "category_id")

		return err
	}); err != nil {
		t.Fatalf("reading the %s interests: %v", tenant.Slug, err)
	}

	return ids
}

// interestsEnvelope decodes the compat.OK body around the refreshed user:
// the interests the UserFullResource renders.
type interestsEnvelope struct {
	Success bool   `json:"success"`
	Message string `json:"message"`
	Data    struct {
		ID        int64 `json:"id"`
		Interests []struct {
			ID   int64  `json:"id"`
			Name string `json:"name"`
		} `json:"interests"`
	} `json:"data"`
}

// settingsEnvelope decodes the compat.OK body around the settings: the
// flat key → value object the UserSettingCollection renders.
type settingsEnvelope struct {
	Success bool           `json:"success"`
	Message string         `json:"message"`
	Data    map[string]any `json:"data"`
}

// containsID reports whether the interest ids carry the given id.
func containsID(ids []int64, id int64) bool {
	for _, have := range ids {
		if have == id {
			return true
		}
	}

	return false
}

// TestProfileInterestsReplacesTheInterests ports ProfileAPIController@
// interests: the request's category ids replace the user's interests (the
// pivot sync) and the refreshed user's UserFullResource answers behind the
// success envelope with the "Updated user interests" message, the
// interests rendered through the categories contract.
func TestProfileInterestsReplacesTheInterests(t *testing.T) {
	client := profileInterestsClient(t)
	a, _ := tenancytest.TwoTenants(t, client)

	user, token := setupInterestsUser(t, client, a, "Alice", "alice@a.test")

	// The first update attaches both interests.
	res := client.Do(apiRequest(http.MethodPut, "/api/profile/interests", tenancytest.HostA, "Bearer "+token, map[string]any{
		"interests": []int64{1, 2},
	}))
	res.AssertOK()
	res.AssertJSONPath("success", true)
	res.AssertJSONPath("message", "Updated user interests")

	body := res.JSON[interestsEnvelope]()
	if body.Data.ID != user.ID {
		t.Errorf("the answered user id = %d, want %d", body.Data.ID, user.ID)
	}
	answered := make([]int64, 0, len(body.Data.Interests))
	for _, interest := range body.Data.Interests {
		answered = append(answered, interest.ID)
	}
	if !containsID(answered, 1) || !containsID(answered, 2) {
		t.Errorf("the answered interests = %v, want the ids 1 and 2", answered)
	}

	stored := readInterestIDs(t, client, a, user.ID)
	if !containsID(stored, 1) || !containsID(stored, 2) || len(stored) != 2 {
		t.Errorf("the user's stored interests = %v, want the ids 1 and 2", stored)
	}

	// The second update replaces them: only the interest it names remains.
	replaced := client.Do(apiRequest(http.MethodPut, "/api/profile/interests", tenancytest.HostA, "Bearer "+token, map[string]any{
		"interests": []int64{2},
	}))
	replaced.AssertOK()

	stored = readInterestIDs(t, client, a, user.ID)
	if len(stored) != 1 || stored[0] != 2 {
		t.Errorf("the user's stored interests after the replacement = %v, want [2]", stored)
	}
}

// TestProfileInterestsValidatesAgainstCategories ports the UpdateInterests
// request's rules: the interests a required list of at least one category
// id, every id an integer the categories contract confirms — the
// exists:categories,id rule through contracts.Categories.
func TestProfileInterestsValidatesAgainstCategories(t *testing.T) {
	client := profileInterestsClient(t)
	a, _ := tenancytest.TwoTenants(t, client)

	_, token := setupInterestsUser(t, client, a, "Alice", "alice@a.test")

	// An id the categories contract does not confirm fails the rule. The
	// error key carries the item's position ("interests.1"), so the body
	// decodes into the errors map and the key is looked up directly.
	unknown := client.Do(apiRequest(http.MethodPut, "/api/profile/interests", tenancytest.HostA, "Bearer "+token, map[string]any{
		"interests": []int64{1, 99},
	}))
	unknown.AssertUnprocessable()
	errBody := unknown.JSON[struct {
		Errors map[string][]string `json:"errors"`
	}]()
	if len(errBody.Errors["interests.1"]) == 0 {
		t.Errorf("the validation errors = %v, want interests.1 to carry a message", errBody.Errors)
	}

	// An empty list fails the min:1 rule.
	empty := client.Do(apiRequest(http.MethodPut, "/api/profile/interests", tenancytest.HostA, "Bearer "+token, map[string]any{
		"interests": []int64{},
	}))
	empty.AssertUnprocessable()

	// A missing list fails the required rule.
	missing := client.Do(apiRequest(http.MethodPut, "/api/profile/interests", tenancytest.HostA, "Bearer "+token, map[string]any{}))
	missing.AssertUnprocessable()
}

// TestProfileInterestsDeniedWithoutThePermission proves the
// UserPolicy@updateInterests self check the FormRequest's authorize()
// carries: a user without the permission answers the 403.
func TestProfileInterestsDeniedWithoutThePermission(t *testing.T) {
	client := profileInterestsClient(t)
	a, _ := tenancytest.TwoTenants(t, client)

	setupTokenTenant(t, client, &a)
	ensureTable(t, client, a, "categories", categoriesDDL)

	user := createServiceUser(t, client, a, "Alice", "alice@a.test", "secret", true, true)
	token := issueProfileToken(t, client, a, &user.User)

	res := client.Do(apiRequest(http.MethodPut, "/api/profile/interests", tenancytest.HostA, "Bearer "+token, map[string]any{
		"interests": []int64{1},
	}))
	res.AssertStatus(http.StatusForbidden)
	res.AssertJSONPath("error", "This action is unauthorized.")
}

// TestProfileSettingsReadsTheSettings ports ProfileAPIController@settings:
// the user's settings answer as the flat key → value object the
// UserSettingCollection renders, every option_ key's value read through
// the UserSettingValueCast.
func TestProfileSettingsReadsTheSettings(t *testing.T) {
	client := profileInterestsClient(t)
	a, _ := tenancytest.TwoTenants(t, client)

	user, token := setupInterestsUser(t, client, a, "Alice", "alice@a.test")

	createSetting(t, client, a, user.ID, "test-key", "test-value")
	createSetting(t, client, a, user.ID, "key2", "value2")
	createSetting(t, client, a, user.ID, "option_dark", "true")
	createSetting(t, client, a, user.ID, "option_light", "0")

	res := client.Do(apiRequest(http.MethodGet, "/api/profile/settings", tenancytest.HostA, "Bearer "+token, nil))
	res.AssertOK()
	res.AssertJSONPath("success", true)
	res.AssertJSONPath("message", "User settings")

	body := res.JSON[settingsEnvelope]()
	if body.Data["test-key"] != "test-value" {
		t.Errorf("the answered test-key = %v, want test-value", body.Data["test-key"])
	}
	if body.Data["key2"] != "value2" {
		t.Errorf("the answered key2 = %v, want value2", body.Data["key2"])
	}
	// The option_ keys read through the UserSettingValueCast: "true" is
	// true, "0" is false.
	if body.Data["option_dark"] != true {
		t.Errorf("the answered option_dark = %v, want true", body.Data["option_dark"])
	}
	if body.Data["option_light"] != false {
		t.Errorf("the answered option_light = %v, want false", body.Data["option_light"])
	}
}

// TestProfileSettingsUpdateWritesTheSettings ports ProfileAPIController@
// settingsUpdate: the request's settings write one user_settings row per
// key (created when absent, updated when present — the PHP updateSettings
// carries no removal of the settings the body does not name), the
// additional_field:* keys drop before the write, and the user's settings
// answer behind the success envelope with the "User interests" message the
// PHP settingsUpdate branch carries.
func TestProfileSettingsUpdateWritesTheSettings(t *testing.T) {
	client := profileInterestsClient(t)
	a, _ := tenancytest.TwoTenants(t, client)

	user, token := setupInterestsUser(t, client, a, "Alice", "alice@a.test")

	createSetting(t, client, a, user.ID, "keep-me", "kept")
	createSetting(t, client, a, user.ID, "key-test", "old-value")

	res := client.Do(apiRequest(http.MethodPut, "/api/profile/settings", tenancytest.HostA, "Bearer "+token, map[string]any{
		"key-test":             "value-test",
		"key2":                 "value2",
		"additional_field:foo": "bar",
	}))
	res.AssertOK()
	res.AssertJSONPath("success", true)
	res.AssertJSONPath("message", "User interests")

	body := res.JSON[settingsEnvelope]()
	if body.Data["key-test"] != "value-test" {
		t.Errorf("the answered key-test = %v, want value-test", body.Data["key-test"])
	}

	keys := readSettingKeys(t, client, a, user.ID)
	for _, key := range []string{"keep-me", "key-test", "key2"} {
		if !containsString(keys, key) {
			t.Errorf("the user's stored settings = %v, want it to carry %s", keys, key)
		}
	}
	if containsString(keys, "additional_field:foo") {
		t.Errorf("the user's stored settings = %v, want the additional_field key dropped", keys)
	}
}

// containsString reports whether the list carries the given string.
func containsString(list []string, want string) bool {
	for _, have := range list {
		if have == want {
			return true
		}
	}

	return false
}

// TestTenantIsolationForProfileInterestsAndSettings proves the two-tenant
// isolation the interests and settings handlers carry: tenant a's
// interests and settings are invisible to tenant b, and tenant b's token
// does not authenticate on tenant a.
func TestTenantIsolationForProfileInterestsAndSettings(t *testing.T) {
	client := profileInterestsClient(t)
	a, b := tenancytest.TwoTenants(t, client)

	userA, tokenA := setupInterestsUser(t, client, a, "Alice", "alice@a.test")
	userB, tokenB := setupInterestsUser(t, client, b, "Bob", "bob@b.test")

	// Tenant a's user holds interests and settings.
	interests := client.Do(apiRequest(http.MethodPut, "/api/profile/interests", tenancytest.HostA, "Bearer "+tokenA, map[string]any{
		"interests": []int64{1, 2},
	}))
	interests.AssertOK()

	settings := client.Do(apiRequest(http.MethodPut, "/api/profile/settings", tenancytest.HostA, "Bearer "+tokenA, map[string]any{
		"a-key": "a-value",
	}))
	settings.AssertOK()

	// Tenant b's user reads its own settings: the empty array the PHP
	// ResourceCollection answers for a user without settings, tenant a's
	// invisible.
	onB := client.Do(apiRequest(http.MethodGet, "/api/profile/settings", tenancytest.HostB, "Bearer "+tokenB, nil))
	onB.AssertOK()
	raw := onB.JSON[struct {
		Data json.RawMessage `json:"data"`
	}]()
	if string(raw.Data) != "[]" {
		t.Errorf("tenant b's settings = %s, want the empty array", raw.Data)
	}

	// Tenant b's user holds its own interest: tenant a's pivot rows stay.
	onBInterest := client.Do(apiRequest(http.MethodPut, "/api/profile/interests", tenancytest.HostB, "Bearer "+tokenB, map[string]any{
		"interests": []int64{1},
	}))
	onBInterest.AssertOK()

	bIDs := readInterestIDs(t, client, b, userB.ID)
	if len(bIDs) != 1 || bIDs[0] != 1 {
		t.Errorf("tenant b's user's interests = %v, want [1]", bIDs)
	}

	aIDs := readInterestIDs(t, client, a, userA.ID)
	if len(aIDs) != 2 {
		t.Errorf("tenant a's user's interests = %v, want the two it set", aIDs)
	}

	aKeys := readSettingKeys(t, client, a, userA.ID)
	if !containsString(aKeys, "a-key") {
		t.Errorf("tenant a's user's settings = %v, want it to carry a-key", aKeys)
	}

	// Tenant b's token does not authenticate on tenant a.
	foreign := client.Do(apiRequest(http.MethodGet, "/api/profile/settings", tenancytest.HostA, "Bearer "+tokenB, nil))
	foreign.AssertUnauthorized()
}
