package auth_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"testing"

	"go.laravel.com/model"

	"app/auth"
	"app/tenancy/tenancytest"
)

// This file ports the auth package's admin user settings and user interests
// API tests 1:1 (task 101336): the four test methods of
// api/packages/auth/tests/API/Admin/UserSettingsApiTest.php and the four of
// api/packages/auth/tests/API/Admin/UserInterestsApiTest.php as Go tests
// with the same names and the same assertions, against the admin user
// settings and interests routes the handlers_admin_user_settings.go and
// handlers_admin_user_interests.go files serve.
//
// The PHP tests run through the Laravel HTTP kernel with the
// WithoutMiddleware trait, which bypasses authentication; the Go port
// carries no such trait, so every request carries an explicit bearer token
// for a user holding the permission the route's policy checks (user_read
// for the reads, user_setting_update for the settings writes and
// user_interest_update for the interests writes). The UserSetting factory
// rows become the explicit createSetting/createNullableSetting writes and
// the Category factory rows become the categories 1 and 2 the
// setupAdminInterestsTenant helper creates. See
// port/packages/auth/deviations.md for the deviations.

// --- 1. testGetSettings -----------------------------------------------------------

// TestGetSettings ports UserSettingsApiTest::testGetSettings: the admin
// reads the student's settings; the answer carries the flat key → value
// object with both settings the test creates.
func TestGetSettings(t *testing.T) {
	client := handlerClient(t, nil)
	a, _ := tenancytest.TwoTenants(t, client)
	setupUserTokensTenant(t, client, &a)

	admin, adminToken := newUserTokenUser(t, client, a, "Admin", "admin@a.test")
	grantPolicyPermission(t, client, a, &admin, string(auth.PermissionUserRead))

	student, _ := newUserTokenUser(t, client, a, "Student", "student@a.test")

	createSetting(t, client, a, student.ID, "test key", "test value")
	createSetting(t, client, a, student.ID, "test key 2", "test value 2")

	res := client.Do(apiRequest(http.MethodGet, fmt.Sprintf("/api/admin/users/%d/settings", student.ID), tenancytest.HostA, "Bearer "+adminToken, nil))
	res.AssertOK()

	// The PHP assertJsonFragment: both settings answer with their values.
	body := res.JSON[settingsEnvelope]()
	if body.Data["test key"] != "test value" {
		t.Errorf("the answered test key = %v, want test value", body.Data["test key"])
	}
	if body.Data["test key 2"] != "test value 2" {
		t.Errorf("the answered test key 2 = %v, want test value 2", body.Data["test key 2"])
	}
}

// --- 2. testGetBooleanSettings ----------------------------------------------------

// TestGetBooleanSettings ports UserSettingsApiTest::testGetBooleanSettings:
// the admin reads the student's settings; the option_ keys read through the
// UserSettingValueCast — the "true" string answers true and the null value
// answers false.
func TestGetBooleanSettings(t *testing.T) {
	client := handlerClient(t, nil)
	a, _ := tenancytest.TwoTenants(t, client)
	setupUserTokensTenant(t, client, &a)

	admin, adminToken := newUserTokenUser(t, client, a, "Admin", "admin@a.test")
	grantPolicyPermission(t, client, a, &admin, string(auth.PermissionUserRead))

	student, _ := newUserTokenUser(t, client, a, "Student", "student@a.test")

	createSetting(t, client, a, student.ID, "option_test_key", "true")
	createNullableSetting(t, client, a, student.ID, "option_test_key2")

	res := client.Do(apiRequest(http.MethodGet, fmt.Sprintf("/api/admin/users/%d/settings", student.ID), tenancytest.HostA, "Bearer "+adminToken, nil))
	res.AssertOK()

	// The PHP assertJsonFragment: the cast reads "true" as true and the
	// null value as false.
	body := res.JSON[settingsEnvelope]()
	if body.Data["option_test_key"] != true {
		t.Errorf("the answered option_test_key = %v, want true", body.Data["option_test_key"])
	}
	if body.Data["option_test_key2"] != false {
		t.Errorf("the answered option_test_key2 = %v, want false", body.Data["option_test_key2"])
	}
}

// --- 3. testPatchSettings ---------------------------------------------------------

// TestPatchSettings ports UserSettingsApiTest::testPatchSettings: the admin
// patches one of the student's settings; the answer carries the patched
// value and the untouched one, the old value is gone, and the database
// carries the patch.
func TestPatchSettings(t *testing.T) {
	client := handlerClient(t, nil)
	a, _ := tenancytest.TwoTenants(t, client)
	setupUserTokensTenant(t, client, &a)

	admin, adminToken := newUserTokenUser(t, client, a, "Admin", "admin@a.test")
	grantPolicyPermission(t, client, a, &admin, string(auth.PermissionUserSettingUpdate))

	student, _ := newUserTokenUser(t, client, a, "Student", "student@a.test")

	createSetting(t, client, a, student.ID, "test key", "test value")
	createSetting(t, client, a, student.ID, "test key 2", "test value 2")

	patchValue := "test changed value"

	res := client.Do(apiRequest(http.MethodPatch, fmt.Sprintf("/api/admin/users/%d/settings", student.ID), tenancytest.HostA, "Bearer "+adminToken, map[string]any{
		"settings": []map[string]any{
			{"key": "test key 2", "value": patchValue},
		},
	}))
	res.AssertOK()

	// The PHP assertJsonFragment: the untouched setting keeps its value and
	// the patched one carries the new value.
	body := res.JSON[settingsEnvelope]()
	if body.Data["test key"] != "test value" {
		t.Errorf("the answered test key = %v, want test value", body.Data["test key"])
	}
	if body.Data["test key 2"] != patchValue {
		t.Errorf("the answered test key 2 = %v, want %s", body.Data["test key 2"], patchValue)
	}

	// The PHP assertJsonMissing: the patched setting's old value is gone.
	if body.Data["test key 2"] == "test value 2" {
		t.Errorf("the answered test key 2 still carries its old value, want it patched")
	}

	// The PHP $setting_to_be_patched->refresh(): the database carries the
	// patch.
	var patched auth.UserSetting
	tenancyRun(t, client, a, func(ctx context.Context) error {
		var err error
		patched, err = model.Query[auth.UserSetting]().
			WhereEq("user_id", student.ID).
			WhereEq("key", "test key 2").
			First(ctx)

		return err
	})
	if patched.Value == nil || *patched.Value != patchValue {
		t.Errorf("the stored test key 2 = %v, want %s", patched.Value, patchValue)
	}
}

// --- 4. testPutSettings -----------------------------------------------------------

// TestPutSettings ports UserSettingsApiTest::testPutSettings: the admin
// replaces the student's settings; the answer carries the new settings, the
// replaced ones are gone.
func TestPutSettings(t *testing.T) {
	client := handlerClient(t, nil)
	a, _ := tenancytest.TwoTenants(t, client)
	setupUserTokensTenant(t, client, &a)

	admin, adminToken := newUserTokenUser(t, client, a, "Admin", "admin@a.test")
	grantPolicyPermission(t, client, a, &admin, string(auth.PermissionUserSettingUpdate))

	student, _ := newUserTokenUser(t, client, a, "Student", "student@a.test")

	createSetting(t, client, a, student.ID, "test key", "test value")
	createSetting(t, client, a, student.ID, "test key 2", "test value 2")

	res := client.Do(apiRequest(http.MethodPut, fmt.Sprintf("/api/admin/users/%d/settings", student.ID), tenancytest.HostA, "Bearer "+adminToken, map[string]any{
		"settings": []map[string]any{
			{"key": "test key", "value": "test value new"},
			{"key": "test key 3", "value": "test value 3"},
		},
	}))
	res.AssertOK()

	// The PHP assertJsonFragment: the replacement settings answer.
	body := res.JSON[settingsEnvelope]()
	if body.Data["test key"] != "test value new" {
		t.Errorf("the answered test key = %v, want test value new", body.Data["test key"])
	}
	if body.Data["test key 3"] != "test value 3" {
		t.Errorf("the answered test key 3 = %v, want test value 3", body.Data["test key 3"])
	}

	// The PHP assertJsonMissing: the replaced settings are gone — the old
	// test key value and the unnamed test key 2.
	if v, ok := body.Data["test key"]; ok && v == "test value" {
		t.Errorf("the answered settings still carry the old test key value, want it replaced")
	}
	if _, ok := body.Data["test key 2"]; ok {
		t.Errorf("the answered settings carry test key 2, want it dropped")
	}
}

// --- 5. testGetInterests ----------------------------------------------------------

// TestGetInterests ports UserInterestsApiTest::testGetInterests: the admin
// reads the student's interests; the answer carries the list of {id, name}
// objects with both categories the student holds.
func TestGetInterests(t *testing.T) {
	client := profileInterestsClient(t)
	a, _ := tenancytest.TwoTenants(t, client)

	_, adminToken, student := setupAdminInterestsTenant(t, client, &a)

	attachInterest(t, client, a, student.ID, 1)
	attachInterest(t, client, a, student.ID, 2)

	res := client.Do(apiRequest(http.MethodGet, fmt.Sprintf("/api/admin/users/%d/interests", student.ID), tenancytest.HostA, "Bearer "+adminToken, nil))
	res.AssertOK()

	// The PHP assertJsonFragment: both interests answer with their ids.
	ids := interestIDs(res)
	if !containsID(ids, 1) {
		t.Errorf("the answered interests = %v, want them to carry the id 1", ids)
	}
	if !containsID(ids, 2) {
		t.Errorf("the answered interests = %v, want them to carry the id 2", ids)
	}
}

// --- 6. testUpdateInterests -------------------------------------------------------

// TestAdminUpdateInterests ports UserInterestsApiTest::testUpdateInterests:
// the admin replaces the student's interests; the answer carries both, the
// onboarding status flips from false to true (the PHP accessor counts the
// interests) and the interests carry the request's order. The Admin prefix
// keeps the exact PHP method name (TestUpdateInterests) free for the 1:1
// ProfileApiTest port in tests_profile_test.go (task 101337); see
// port/packages/auth/deviations.md.
func TestAdminUpdateInterests(t *testing.T) {
	client := profileInterestsClient(t)
	a, _ := tenancytest.TwoTenants(t, client)

	_, adminToken, student := setupAdminInterestsTenant(t, client, &a)

	// The PHP assertEquals(false, $user->onboarding_completed): the
	// accessor counts the interests, and the student holds none yet.
	before := readInterestIDs(t, client, a, student.ID)
	if len(before) != 0 {
		t.Errorf("the student's interests before the update = %v, want none (onboarding_completed false)", before)
	}

	res := client.Do(apiRequest(http.MethodPut, fmt.Sprintf("/api/admin/users/%d/interests", student.ID), tenancytest.HostA, "Bearer "+adminToken, map[string]any{
		"interests": []int64{1, 2},
	}))
	res.AssertOK()

	// The PHP assertJsonFragment: both interests answer with their ids.
	ids := interestIDs(res)
	if !containsID(ids, 1) {
		t.Errorf("the answered interests = %v, want them to carry the id 1", ids)
	}
	if !containsID(ids, 2) {
		t.Errorf("the answered interests = %v, want them to carry the id 2", ids)
	}

	// The PHP $user->refresh(): the onboarding status flips to true (the
	// accessor counts two interests) and the interests carry the request's
	// order.
	stored := readInterestIDs(t, client, a, student.ID)
	if len(stored) != 2 {
		t.Fatalf("the student's interests after the update = %v, want two (onboarding_completed true)", stored)
	}
	if stored[0] != 1 || stored[1] != 2 {
		t.Errorf("the student's interests = %v, want the order [1 2]", stored)
	}
}

// --- 7. testAddInterest -----------------------------------------------------------

// TestAddInterest ports UserInterestsApiTest::testAddInterest: the admin
// adds one interest to the student without detaching the others; the first
// read carries only the attached one, the add answers both, and the
// interests carry the attach order.
func TestAddInterest(t *testing.T) {
	client := profileInterestsClient(t)
	a, _ := tenancytest.TwoTenants(t, client)

	_, adminToken, student := setupAdminInterestsTenant(t, client, &a)

	attachInterest(t, client, a, student.ID, 1)

	// The first read: the attached interest answers, the other is missing.
	first := client.Do(apiRequest(http.MethodGet, fmt.Sprintf("/api/admin/users/%d/interests", student.ID), tenancytest.HostA, "Bearer "+adminToken, nil))
	first.AssertOK()

	firstIDs := interestIDs(first)
	if !containsID(firstIDs, 1) {
		t.Errorf("the first answered interests = %v, want them to carry the id 1", firstIDs)
	}
	if containsID(firstIDs, 2) {
		t.Errorf("the first answered interests = %v, want the id 2 missing", firstIDs)
	}

	// The add: both answer.
	added := client.Do(apiRequest(http.MethodPost, fmt.Sprintf("/api/admin/users/%d/interests", student.ID), tenancytest.HostA, "Bearer "+adminToken, map[string]any{
		"interest_id": 2,
	}))
	added.AssertOK()

	addedIDs := interestIDs(added)
	if !containsID(addedIDs, 1) {
		t.Errorf("the answered interests = %v, want them to carry the id 1", addedIDs)
	}
	if !containsID(addedIDs, 2) {
		t.Errorf("the answered interests = %v, want them to carry the id 2", addedIDs)
	}

	// The PHP $user->refresh(): the interests carry the attach order.
	stored := readInterestIDs(t, client, a, student.ID)
	if len(stored) != 2 || stored[0] != 1 || stored[1] != 2 {
		t.Errorf("the student's interests = %v, want the order [1 2]", stored)
	}
}

// --- 8. testRemoveInterest --------------------------------------------------------

// TestRemoveInterest ports UserInterestsApiTest::testRemoveInterest: the
// admin removes one of the student's interests; the answer carries the
// remaining one and the removed one is gone, and the student holds one
// interest after.
func TestRemoveInterest(t *testing.T) {
	client := profileInterestsClient(t)
	a, _ := tenancytest.TwoTenants(t, client)

	_, adminToken, student := setupAdminInterestsTenant(t, client, &a)

	attachInterest(t, client, a, student.ID, 1)
	attachInterest(t, client, a, student.ID, 2)

	// The PHP $user->refresh(): the student holds two interests.
	before := readInterestIDs(t, client, a, student.ID)
	if len(before) != 2 {
		t.Fatalf("the student's interests before the remove = %v, want two", before)
	}

	res := client.Do(apiRequest(http.MethodDelete, fmt.Sprintf("/api/admin/users/%d/interests/2", student.ID), tenancytest.HostA, "Bearer "+adminToken, nil))
	res.AssertOK()

	// The PHP assertJsonFragment/assertJsonMissing: the remaining interest
	// answers, the removed one is gone.
	ids := interestIDs(res)
	if !containsID(ids, 1) {
		t.Errorf("the answered interests = %v, want them to carry the id 1", ids)
	}
	if containsID(ids, 2) {
		t.Errorf("the answered interests = %v, want the id 2 missing", ids)
	}

	// The PHP $user->refresh(): the student holds one interest.
	after := readInterestIDs(t, client, a, student.ID)
	if len(after) != 1 {
		t.Errorf("the student's interests after the remove = %v, want one", after)
	}
}

// --- tenant isolation -------------------------------------------------------------

// TestUserSettingsApiIsInvisibleAcrossTenants proves the two-tenant
// isolation the admin user settings endpoints carry: tenant a's student's
// settings are invisible to tenant b — tenant b's admin reading tenant a's
// student id answers the UserNotFoundException's 422, and tenant b's own
// student answers the empty array the PHP ResourceCollection answers for a
// user without settings.
func TestUserSettingsApiIsInvisibleAcrossTenants(t *testing.T) {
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

	// Tenant b's admin cannot read tenant a's student.
	missing := client.Do(apiRequest(http.MethodGet, fmt.Sprintf("/api/admin/users/%d/settings", studentA.ID), tenancytest.HostB, "Bearer "+tokenB, nil))
	missing.AssertUnprocessable()
	missing.AssertJSONPath("message", "User Not Found")

	// Tenant b's own student answers the empty array: tenant a's settings
	// are invisible.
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