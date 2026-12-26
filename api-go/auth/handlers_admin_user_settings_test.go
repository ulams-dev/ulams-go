package auth_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"testing"

	"go.laravel.com/laraveltest"
	"go.laravel.com/model"

	"app/auth"
	"app/tenancy"
	"app/tenancy/tenancytest"
)

// This file ports the admin user settings handler tests (task 101328):
// the settings read (UserSettingsController@listUserSettings), the
// partial update (@patchUserSettings) and the replacement
// (@putUserSettings) behind the admin user settings routes. It covers
// the behaviour the PHP UserSettingsApiTest asserts for these routes —
// the user's settings answered as the flat key → value object, the
// option_ keys read through the UserSettingValueCast, the patched keys
// changing while the others stay, the replaced settings dropping the
// ones the body does not name — plus the two-tenant isolation test
// every new endpoint gets. The full 1:1 port of
// tests/API/Admin/UserSettingsApiTest.php lands in task 101336.

// --- GET api/admin/users/{id}/settings -----------------------------------------

// TestAdminUserSettingsList ports UserSettingsController@
// listUserSettings: the admin reads the route user's settings behind the
// success envelope with the "User settings" message, the flat key → value
// object the UserSettingCollection renders, every option_ key's value read
// through the UserSettingValueCast; a user without user_read is refused
// and a missing user answers the UserNotFoundException's 422.
func TestAdminUserSettingsList(t *testing.T) {
	client := handlerClient(t, nil)
	a, _ := tenancytest.TwoTenants(t, client)
	setupUserTokensTenant(t, client, &a)

	admin, adminToken := newUserTokenUser(t, client, a, "Admin", "admin@a.test")
	grantPolicyPermission(t, client, a, &admin, string(auth.PermissionUserRead))

	student, _ := newUserTokenUser(t, client, a, "Student", "student@a.test")

	createSetting(t, client, a, student.ID, "test key", "test value")
	createSetting(t, client, a, student.ID, "test key 2", "test value 2")
	createSetting(t, client, a, student.ID, "option_test_key", "true")
	createNullableSetting(t, client, a, student.ID, "option_test_key2")

	path := fmt.Sprintf("/api/admin/users/%d/settings", student.ID)

	res := client.Do(apiRequest(http.MethodGet, path, tenancytest.HostA, "Bearer "+adminToken, nil))
	res.AssertOK()
	res.AssertJSONPath("success", true)
	res.AssertJSONPath("message", "User settings")

	body := res.JSON[settingsEnvelope]()
	if body.Data["test key"] != "test value" {
		t.Errorf("the answered test key = %v, want test value", body.Data["test key"])
	}
	if body.Data["test key 2"] != "test value 2" {
		t.Errorf("the answered test key 2 = %v, want test value 2", body.Data["test key 2"])
	}
	// The option_ keys read through the UserSettingValueCast: "true" is
	// true, the null value is false.
	if body.Data["option_test_key"] != true {
		t.Errorf("the answered option_test_key = %v, want true", body.Data["option_test_key"])
	}
	if body.Data["option_test_key2"] != false {
		t.Errorf("the answered option_test_key2 = %v, want false", body.Data["option_test_key2"])
	}

	// The permission: a user without user_read is refused.
	_, plainToken := newUserTokenUser(t, client, a, "Plain", "plain@a.test")

	refused := client.Do(apiRequest(http.MethodGet, path, tenancytest.HostA, "Bearer "+plainToken, nil))
	refused.AssertForbidden()

	// The missing user: the PHP UserNotFoundException's 422.
	missing := client.Do(apiRequest(http.MethodGet, "/api/admin/users/999999/settings", tenancytest.HostA, "Bearer "+adminToken, nil))
	missing.AssertUnprocessable()
	missing.AssertJSONPath("message", "User Not Found")
}

// --- PATCH api/admin/users/{id}/settings ---------------------------------------

// TestAdminUserSettingsPatch ports UserSettingsController@
// patchUserSettings: the admin's settings merge into the route user's —
// the named keys change, the settings the body does not name stay — and
// the user's settings answer behind the success envelope with the
// "User settings" message; the missing settings body answers the 422 and
// a user without user-setting_update is refused.
func TestAdminUserSettingsPatch(t *testing.T) {
	client := handlerClient(t, nil)
	a, _ := tenancytest.TwoTenants(t, client)
	setupUserTokensTenant(t, client, &a)

	admin, adminToken := newUserTokenUser(t, client, a, "Admin", "admin@a.test")
	grantPolicyPermission(t, client, a, &admin, string(auth.PermissionUserSettingUpdate))

	student, _ := newUserTokenUser(t, client, a, "Student", "student@a.test")

	createSetting(t, client, a, student.ID, "test key", "test value")
	createSetting(t, client, a, student.ID, "test key 2", "test value 2")

	path := fmt.Sprintf("/api/admin/users/%d/settings", student.ID)

	res := client.Do(apiRequest(http.MethodPatch, path, tenancytest.HostA, "Bearer "+adminToken, map[string]any{
		"settings": []map[string]any{
			{"key": "test key 2", "value": "test changed value"},
		},
	}))
	res.AssertOK()
	res.AssertJSONPath("success", true)
	res.AssertJSONPath("message", "User settings")

	body := res.JSON[settingsEnvelope]()
	// The patched key carries the new value; the setting the body does
	// not name stays.
	if body.Data["test key"] != "test value" {
		t.Errorf("the answered test key = %v, want test value", body.Data["test key"])
	}
	if body.Data["test key 2"] != "test changed value" {
		t.Errorf("the answered test key 2 = %v, want test changed value", body.Data["test key 2"])
	}

	// The database carries the patched value.
	tenancyRun(t, client, a, func(ctx context.Context) error {
		setting, err := model.Query[auth.UserSetting]().
			WhereEq("user_id", student.ID).
			WhereEq("key", "test key 2").
			First(ctx)
		if err != nil {
			return err
		}
		if setting.Value == nil || *setting.Value != "test changed value" {
			t.Errorf("the stored test key 2 = %v, want test changed value", setting.Value)
		}

		return nil
	})

	// The validation: the missing settings body answers the 422.
	invalid := client.Do(apiRequest(http.MethodPatch, path, tenancytest.HostA, "Bearer "+adminToken, map[string]any{}))
	invalid.AssertUnprocessable()
	invalid.AssertJSONPathWhere("errors.settings", func(messages []string) bool { return len(messages) > 0 })

	// The permission: a user without user-setting_update is refused.
	_, plainToken := newUserTokenUser(t, client, a, "Plain", "plain@a.test")

	refused := client.Do(apiRequest(http.MethodPatch, path, tenancytest.HostA, "Bearer "+plainToken, map[string]any{
		"settings": []map[string]any{{"key": "k", "value": "v"}},
	}))
	refused.AssertForbidden()
}

// --- PUT api/admin/users/{id}/settings -----------------------------------------

// TestAdminUserSettingsPut ports UserSettingsController@
// putUserSettings: the admin's settings replace the route user's — the
// settings the body does not name are deleted — and the user's settings
// answer behind the success envelope with the "User settings" message; a
// user without user-setting_update is refused.
func TestAdminUserSettingsPut(t *testing.T) {
	client := handlerClient(t, nil)
	a, _ := tenancytest.TwoTenants(t, client)
	setupUserTokensTenant(t, client, &a)

	admin, adminToken := newUserTokenUser(t, client, a, "Admin", "admin@a.test")
	grantPolicyPermission(t, client, a, &admin, string(auth.PermissionUserSettingUpdate))

	student, _ := newUserTokenUser(t, client, a, "Student", "student@a.test")

	createSetting(t, client, a, student.ID, "test key", "test value")
	createSetting(t, client, a, student.ID, "test key 2", "test value 2")

	path := fmt.Sprintf("/api/admin/users/%d/settings", student.ID)

	res := client.Do(apiRequest(http.MethodPut, path, tenancytest.HostA, "Bearer "+adminToken, map[string]any{
		"settings": []map[string]any{
			{"key": "test key", "value": "test value new"},
			{"key": "test key 3", "value": "test value 3"},
		},
	}))
	res.AssertOK()
	res.AssertJSONPath("success", true)
	res.AssertJSONPath("message", "User settings")

	body := res.JSON[settingsEnvelope]()
	if body.Data["test key"] != "test value new" {
		t.Errorf("the answered test key = %v, want test value new", body.Data["test key"])
	}
	if body.Data["test key 3"] != "test value 3" {
		t.Errorf("the answered test key 3 = %v, want test value 3", body.Data["test key 3"])
	}
	// The setting the body does not name is gone from the answer.
	if _, ok := body.Data["test key 2"]; ok {
		t.Errorf("the answered settings carry test key 2, want it dropped")
	}

	// The database carries the replacement: the unnamed setting deleted.
	keys := readSettingKeys(t, client, a, student.ID)
	if !containsString(keys, "test key") || !containsString(keys, "test key 3") {
		t.Errorf("the user's stored settings = %v, want them to carry test key and test key 3", keys)
	}
	if containsString(keys, "test key 2") {
		t.Errorf("the user's stored settings = %v, want test key 2 dropped", keys)
	}

	// The permission: a user without user-setting_update is refused.
	_, plainToken := newUserTokenUser(t, client, a, "Plain", "plain@a.test")

	refused := client.Do(apiRequest(http.MethodPut, path, tenancytest.HostA, "Bearer "+plainToken, map[string]any{
		"settings": []map[string]any{{"key": "k", "value": "v"}},
	}))
	refused.AssertForbidden()
}

// --- tenant isolation ----------------------------------------------------------

// TestAdminUserSettingsAreInvisibleAcrossTenants proves the tenant
// isolation the admin user settings endpoints carry: tenant a's user's
// settings are invisible to tenant b — tenant b's admin reading tenant
// a's user id answers the UserNotFoundException's 422, and tenant b's
// own user answers the empty array the PHP ResourceCollection answers
// for a user without settings.
func TestAdminUserSettingsAreInvisibleAcrossTenants(t *testing.T) {
	client := handlerClient(t, nil)
	a, b := tenancytest.TwoTenants(t, client)
	setupUserTokensTenant(t, client, &a)
	setupUserTokensTenant(t, client, &b)

	adminA, tokenA := newUserTokenUser(t, client, a, "Admin", "admin@a.test")
	grantPolicyPermission(t, client, a, &adminA, string(auth.PermissionUserRead))
	studentA, _ := newUserTokenUser(t, client, a, "Student", "student@a.test")

	createSetting(t, client, a, studentA.ID, "a-key", "a-value")

	adminB, tokenB := newUserTokenUser(t, client, b, "Admin", "admin@b.test")
	grantPolicyPermission(t, client, b, &adminB, string(auth.PermissionUserRead))

	// Tenant a's admin reads its student's settings.
	onA := client.Do(apiRequest(http.MethodGet, fmt.Sprintf("/api/admin/users/%d/settings", studentA.ID), tenancytest.HostA, "Bearer "+tokenA, nil))
	onA.AssertOK()

	bodyA := onA.JSON[settingsEnvelope]()
	if bodyA.Data["a-key"] != "a-value" {
		t.Errorf("tenant a's answered a-key = %v, want a-value", bodyA.Data["a-key"])
	}

	// Tenant b's admin cannot read tenant a's student: tenant b carries
	// only its own admin so far, and tenant a's student — the second
	// user of tenant a — names no row of tenant b's database.
	missing := client.Do(apiRequest(http.MethodGet, fmt.Sprintf("/api/admin/users/%d/settings", studentA.ID), tenancytest.HostB, "Bearer "+tokenB, nil))
	missing.AssertUnprocessable()
	missing.AssertJSONPath("message", "User Not Found")

	// Tenant b's own student answers the empty array: tenant a's
	// settings are invisible.
	studentB, _ := newUserTokenUser(t, client, b, "Student", "student@b.test")

	onB := client.Do(apiRequest(http.MethodGet, fmt.Sprintf("/api/admin/users/%d/settings", studentB.ID), tenancytest.HostB, "Bearer "+tokenB, nil))
	onB.AssertOK()

	raw := onB.JSON[struct {
		Data json.RawMessage `json:"data"`
	}]()
	if string(raw.Data) != "[]" {
		t.Errorf("tenant b's settings = %s, want the empty array", raw.Data)
	}
}

// createNullableSetting writes one user_settings row of the user with a
// null value in tenant's database.
func createNullableSetting(t *testing.T, client *laraveltest.Client, tenant tenancy.Tenant, userID int64, key string) {
	t.Helper()

	if err := tenancy.Run(client.Context(), tenant, func(ctx context.Context) error {
		return model.Create(ctx, &auth.UserSetting{ID: userID, Key: key, Value: nil})
	}); err != nil {
		t.Fatalf("creating the %s setting: %v", key, err)
	}
}