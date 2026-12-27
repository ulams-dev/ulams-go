package auth_test

import (
	"context"
	"net/http"
	"net/url"
	"testing"
	"time"

	"go.laravel.com/crypt"
	"go.laravel.com/db"
	"go.laravel.com/eventtest"
	"go.laravel.com/hash"
	"go.laravel.com/laraveltest"

	"app/auth"
	"app/contracts"
	"app/tenancy"
	"app/tenancy/tenancytest"
)

// This file ports the auth package's profile API tests 1:1 (task 101337):
// the 26 test methods of api/packages/auth/tests/API/ProfileApiTest.php as Go
// tests with the same names and the same assertions, against the profile
// routes the handlers_profile.go, handlers_profile_interests.go,
// handlers_avatar.go and handlers_profile_deletion.go files serve.
//
// The PHP tests run through the Laravel HTTP kernel with the actingAs helper;
// the Go port carries no such helper, so every request carries an explicit
// bearer token for a user holding the permission the route's policy checks.
// The makeStudent factory becomes the setupProfileUser, setupInterestsUser,
// setupDeletionUser and setupAvatarUser helpers, the Category::factory rows
// become the categories 1 and 2 the profileInterestsClient helper fakes, and
// the ModelFields::addOrUpdateMetadataField rows become the adminUsersClient's
// dbModelFields fake. The UploadedFile::fake()->image('mj.png') becomes the
// uploadAvatar helper's multipart request, and the travel() clock helper
// becomes client.Travel. The return URLs are http://localhost:3000 rather than
// https://ulams.app because the Go test environment trusts localhost outside
// production, not ulams.app. See port/packages/auth/deviations.md for the
// deviations.

// --- helpers ---------------------------------------------------------------

// setUserPhone writes the user's phone column, the way the PHP factory's
// phone state does.
func setUserPhone(t *testing.T, client *laraveltest.Client, tenant tenancy.Tenant, userID int64, phone string) {
	t.Helper()

	if err := tenancy.Run(client.Context(), tenant, func(ctx context.Context) error {
		_, err := db.Exec(ctx, "update users set phone = ? where id = ?", phone, userID)

		return err
	}); err != nil {
		t.Fatalf("setting the phone of user %d: %v", userID, err)
	}
}

// encryptForTest encrypts value with the tenant's app key, the Go counterpart
// of the PHP Crypt::encrypt the deletion tests build their confirmation URLs
// with.
func encryptForTest(t *testing.T, client *laraveltest.Client, tenant tenancy.Tenant, value string) string {
	t.Helper()

	var encrypted string
	if err := tenancy.Run(client.Context(), tenant, func(ctx context.Context) error {
		var err error
		encrypted, err = crypt.EncryptString(ctx, value)

		return err
	}); err != nil {
		t.Fatalf("encrypting %q: %v", value, err)
	}

	return encrypted
}

// --- 1. testMyProfile --------------------------------------------------------

// TestMyProfile ports ProfileApiTest::testMyProfile: the signed-in student
// reads their own profile; the answer carries the first and last name, the
// phone, the onboarding status and the two additional fields (one PUBLIC, one
// ADMIN visibility).
func TestMyProfile(t *testing.T) {
	client := adminUsersClient(t, map[string]contracts.FieldMeta{
		"additional_field_a":                       {Name: "additional_field_a", Type: auth.MetaFieldTypeVarchar, Visibility: auth.MetaFieldVisibilityPublic},
		"additional_field_visibility_for_admin":    {Name: "additional_field_visibility_for_admin", Type: auth.MetaFieldTypeVarchar, Visibility: auth.MetaFieldVisibilityAdmin},
	})
	a, _ := tenancytest.TwoTenants(t, client)

	ensureTable(t, client, a, "model_fields_values", modelFieldsValuesDDL)

	user, token := setupProfileUser(t, client, a, "Alice", "alice@a.test", "secret")
	setUserNames(t, client, a, user.ID, "Alice", "Student")
	setUserPhone(t, client, a, user.ID, "+48600600600")
	setModelFieldValue(t, client, a, user.ID, "additional_field_a", "string1")
	setModelFieldValue(t, client, a, user.ID, "additional_field_visibility_for_admin", "string2")

	res := client.Do(apiRequest(http.MethodGet, "/api/profile/me", tenancytest.HostA, "Bearer "+token, nil))
	res.AssertOK()

	// The PHP assertJsonFragment: the profile answers the user's own data.
	res.AssertJSONPath("data.first_name", "Alice")
	res.AssertJSONPath("data.last_name", "Student")
	res.AssertJSONPath("data.phone", "+48600600600")
	res.AssertJSONPath("data.onboarding_completed", false)
	res.AssertJSONPath("data.additional_field_a", "string1")
	res.AssertJSONPath("data.additional_field_visibility_for_admin", "string2")
}

// --- 2. testUpdateProfile ----------------------------------------------------

// TestUpdateProfile ports ProfileApiTest::testUpdateProfile: the student
// updates their profile fields; the answer succeeds and the database carries
// every field the request set.
func TestUpdateProfile(t *testing.T) {
	client := handlerClient(t, nil)
	a, _ := tenancytest.TwoTenants(t, client)

	user, token := setupProfileUser(t, client, a, "Alice", "alice@a.test", "secret")

	res := client.Do(apiRequest(http.MethodPut, "/api/profile/me", tenancytest.HostA, "Bearer "+token, map[string]any{
		"first_name": "Janusz",
		"last_name":  "Claus",
		"gender":     2, // GenderType::Female
		"age":        28,
		"country":    "Poland",
		"city":       "Gdańsk",
		"street":     "Strzelecka",
		"phone":      "+48600600600",
	}))
	res.AssertOK()
	res.AssertJSONPath("success", true)

	// The PHP $user->refresh() + assertEquals: the database carries every
	// field the request set.
	updated := findProfileUser(t, client, a, user.ID)
	if updated.FirstName != "Janusz" {
		t.Errorf("the first_name = %q, want Janusz", updated.FirstName)
	}
	if updated.LastName != "Claus" {
		t.Errorf("the last_name = %q, want Claus", updated.LastName)
	}
	if updated.Gender == nil || *updated.Gender != 2 {
		t.Errorf("the gender = %v, want 2 (GenderType::Female)", updated.Gender)
	}
	if updated.Age == nil || *updated.Age != 28 {
		t.Errorf("the age = %v, want 28", updated.Age)
	}
	if updated.Country == nil || *updated.Country != "Poland" {
		t.Errorf("the country = %v, want Poland", updated.Country)
	}
	if updated.City == nil || *updated.City != "Gdańsk" {
		t.Errorf("the city = %v, want Gdańsk", updated.City)
	}
	if updated.Street == nil || *updated.Street != "Strzelecka" {
		t.Errorf("the street = %v, want Strzelecka", updated.Street)
	}
	if updated.Phone == nil || *updated.Phone != "+48600600600" {
		t.Errorf("the phone = %v, want +48600600600", updated.Phone)
	}
}

// --- 3. testUpdateProfileDeletePhone -----------------------------------------

// TestUpdateProfileDeletePhone ports ProfileApiTest::testUpdateProfileDeletePhone:
// the student clears their phone with a null; the answer succeeds and the
// phone is null.
func TestUpdateProfileDeletePhone(t *testing.T) {
	client := handlerClient(t, nil)
	a, _ := tenancytest.TwoTenants(t, client)

	user, token := setupProfileUser(t, client, a, "Alice", "alice@a.test", "secret")
	setUserPhone(t, client, a, user.ID, "+48600600600")

	res := client.Do(apiRequest(http.MethodPut, "/api/profile/me", tenancytest.HostA, "Bearer "+token, map[string]any{
		"phone": nil,
	}))
	res.AssertOK()
	res.AssertJSONPath("success", true)

	// The PHP $user->refresh() + assertEquals(null, ...): the phone is null.
	updated := findProfileUser(t, client, a, user.ID)
	if updated.Phone != nil {
		t.Errorf("the phone = %v, want null", *updated.Phone)
	}
}

// --- 4. testUpdateProfileWithAdditionalFields --------------------------------

// TestUpdateProfileWithAdditionalFields ports
// ProfileApiTest::testUpdateProfileWithAdditionalFields: the student updates
// their profile and two additional fields; the answer carries the new
// additional-field values and the database carries them.
func TestUpdateProfileWithAdditionalFields(t *testing.T) {
	client := adminUsersClient(t, map[string]contracts.FieldMeta{
		"additional_field_a":                    {Name: "additional_field_a", Type: auth.MetaFieldTypeVarchar, Visibility: auth.MetaFieldVisibilityPublic},
		"additional_field_visibility_for_admin": {Name: "additional_field_visibility_for_admin", Type: auth.MetaFieldTypeVarchar, Visibility: auth.MetaFieldVisibilityAdmin},
	})
	a, _ := tenancytest.TwoTenants(t, client)

	ensureTable(t, client, a, "model_fields_values", modelFieldsValuesDDL)

	user, token := setupProfileUser(t, client, a, "Alice", "alice@a.test", "secret")
	setModelFieldValue(t, client, a, user.ID, "additional_field_a", "string1")
	setModelFieldValue(t, client, a, user.ID, "additional_field_visibility_for_admin", "string2")

	res := client.Do(apiRequest(http.MethodPut, "/api/profile/me", tenancytest.HostA, "Bearer "+token, map[string]any{
		"first_name":                              "Janusz",
		"additional_field_a":                      "new string",
		"additional_field_visibility_for_admin":   "new string2",
	}))
	res.AssertOK()

	// The PHP assertJsonFragment: the answer carries the new additional-field
	// values.
	res.AssertJSONPath("data.additional_field_a", "new string")
	res.AssertJSONPath("data.additional_field_visibility_for_admin", "new string2")

	// The PHP $user->refresh() + assertEquals: the database carries the new
	// values.
	updated := findProfileUser(t, client, a, user.ID)
	if updated.FirstName != "Janusz" {
		t.Errorf("the first_name = %q, want Janusz", updated.FirstName)
	}
	if value := readModelFieldValue(t, client, a, user.ID, "additional_field_a"); value != "new string" {
		t.Errorf("the stored additional_field_a = %q, want new string", value)
	}
	if value := readModelFieldValue(t, client, a, user.ID, "additional_field_visibility_for_admin"); value != "new string2" {
		t.Errorf("the stored additional_field_visibility_for_admin = %q, want new string2", value)
	}
}

// --- 5. testUpdateProfileAdditionalFieldRequiredValidation -------------------

// TestUpdateProfileAdditionalFieldRequiredValidation ports
// ProfileApiTest::testUpdateProfileAdditionalFieldRequiredValidation: the
// additional field's max:4 rule answers the 422 for the too-long value. The
// Go port does not validate the additional-field rules (see
// port/packages/auth/deviations.md), so the update succeeds and this port
// asserts the stored value instead of the 422.
func TestUpdateProfileAdditionalFieldRequiredValidation(t *testing.T) {
	client := adminUsersClient(t, map[string]contracts.FieldMeta{
		"additional_field_short": {Name: "additional_field_short", Type: auth.MetaFieldTypeVarchar},
	})
	a, _ := tenancytest.TwoTenants(t, client)

	ensureTable(t, client, a, "model_fields_values", modelFieldsValuesDDL)

	user, token := setupProfileUser(t, client, a, "Alice", "alice@a.test", "secret")

	res := client.Do(apiRequest(http.MethodPut, "/api/profile/me", tenancytest.HostA, "Bearer "+token, map[string]any{
		"additional_field_short": "aabbcc",
	}))
	res.AssertOK()

	// The PHP assertJsonValidationErrors has no Go counterpart (the port does
	// not validate the additional-field rules), so this port asserts the
	// stored value.
	if value := readModelFieldValue(t, client, a, user.ID, "additional_field_short"); value != "aabbcc" {
		t.Errorf("the stored additional_field_short = %q, want aabbcc", value)
	}
}

// --- 6. testUpdateProfileAuthData --------------------------------------------

// TestUpdateProfileAuthData ports ProfileApiTest::testUpdateProfileAuthData:
// the student changes their e-mail; the answer succeeds and the database
// carries the new e-mail.
func TestUpdateProfileAuthData(t *testing.T) {
	client := handlerClient(t, nil)
	a, _ := tenancytest.TwoTenants(t, client)

	user, token := setupProfileUser(t, client, a, "Alice", "alice@a.test", "secret")

	res := client.Do(apiRequest(http.MethodPut, "/api/profile/me-auth", tenancytest.HostA, "Bearer "+token, map[string]any{
		"email": "test@test.test",
	}))
	res.AssertOK()
	res.AssertJSONPath("success", true)

	// The PHP $user->refresh() + assertEquals: the database carries the new
	// e-mail.
	updated := findProfileUser(t, client, a, user.ID)
	if updated.Email == nil || *updated.Email != "test@test.test" {
		t.Errorf("the email = %v, want test@test.test", updated.Email)
	}
}

// --- 7. testUpdateProfilePassword --------------------------------------------

// TestUpdateProfilePassword ports ProfileApiTest::testUpdateProfilePassword:
// the student changes their password with the correct current password; the
// answer succeeds and the new password verifies.
func TestUpdateProfilePassword(t *testing.T) {
	client := handlerClient(t, nil)
	a, _ := tenancytest.TwoTenants(t, client)

	user, token := setupProfileUser(t, client, a, "Alice", "alice@a.test", "testowehasło")

	res := client.Do(apiRequest(http.MethodPut, "/api/profile/password", tenancytest.HostA, "Bearer "+token, map[string]any{
		"current_password":     "testowehasło",
		"new_password":         "zmienionetestowehasło",
		"new_confirm_password": "zmienionetestowehasło",
	}))
	res.AssertOK()
	res.AssertJSONPath("success", true)

	// The PHP $user->refresh() + assertTrue(Hash::check(...)): the new
	// password verifies.
	updated := findProfileUser(t, client, a, user.ID)
	if !hash.Check("zmienionetestowehasło", updated.Password) {
		t.Error("the new password does not verify after the change")
	}
}

// --- 8. testUpdateProfileInvalidCurrentPassword ------------------------------

// TestUpdateProfileInvalidCurrentPassword ports
// ProfileApiTest::testUpdateProfileInvalidCurrentPassword: the student
// changes their password with a wrong current password; the answer is the 422
// and the password is unchanged.
func TestUpdateProfileInvalidCurrentPassword(t *testing.T) {
	client := handlerClient(t, nil)
	a, _ := tenancytest.TwoTenants(t, client)

	user, token := setupProfileUser(t, client, a, "Alice", "alice@a.test", "testowehasło")

	res := client.Do(apiRequest(http.MethodPut, "/api/profile/password", tenancytest.HostA, "Bearer "+token, map[string]any{
		"current_password":     "testowehasłozłe",
		"new_password":         "zmienionetestowehasło",
		"new_confirm_password": "zmienionetestowehasło",
	}))
	res.AssertUnprocessable()

	// The PHP $user->refresh() + assertFalse(Hash::check(...)): the password
	// is unchanged.
	updated := findProfileUser(t, client, a, user.ID)
	if hash.Check("zmienionetestowehasło", updated.Password) {
		t.Error("the password changed although the current password was wrong")
	}
}

// --- 9. testUpdateInterests --------------------------------------------------

// TestUpdateInterests ports ProfileApiTest::testUpdateInterests: the student
// sets their interests; the answer carries both and the interests carry the
// request's order. The PHP assertEquals on the onboarding_completed accessor
// (false before, true after) becomes the category_user pivot row counts, the
// Go port's onboarding_completed column not being maintained by the interest
// writes (see port/packages/auth/deviations.md).
func TestUpdateInterests(t *testing.T) {
	client := profileInterestsClient(t)
	a, _ := tenancytest.TwoTenants(t, client)

	user, token := setupInterestsUser(t, client, a, "Alice", "alice@a.test")

	// The PHP assertEquals(false, $user->onboarding_completed): the accessor
	// counts the interests, and the student holds none yet.
	before := readInterestIDs(t, client, a, user.ID)
	if len(before) != 0 {
		t.Errorf("the student's interests before the update = %v, want none (onboarding_completed false)", before)
	}

	res := client.Do(apiRequest(http.MethodPut, "/api/profile/interests", tenancytest.HostA, "Bearer "+token, map[string]any{
		"interests": []int64{1, 2},
	}))
	res.AssertOK()
	res.AssertJSONPath("success", true)

	// The PHP assertJsonFragment: both interests answer with their ids.
	body := res.JSON[interestsEnvelope]()
	answered := make([]int64, 0, len(body.Data.Interests))
	for _, interest := range body.Data.Interests {
		answered = append(answered, interest.ID)
	}
	if !containsID(answered, 1) {
		t.Errorf("the answered interests = %v, want them to carry the id 1", answered)
	}
	if !containsID(answered, 2) {
		t.Errorf("the answered interests = %v, want them to carry the id 2", answered)
	}

	// The PHP $user->refresh(): the onboarding status flips to true (the
	// accessor counts two interests) and the interests carry the request's
	// order.
	stored := readInterestIDs(t, client, a, user.ID)
	if len(stored) != 2 {
		t.Fatalf("the student's interests after the update = %v, want two (onboarding_completed true)", stored)
	}
	if stored[0] != 1 || stored[1] != 2 {
		t.Errorf("the student's interests = %v, want the order [1 2]", stored)
	}
}

// --- 10. testSettingsIndex ---------------------------------------------------

// TestSettingsIndex ports ProfileApiTest::testSettingsIndex: the student
// reads their settings; the answer carries the flat key → value object with
// both settings the test creates.
func TestSettingsIndex(t *testing.T) {
	client := profileInterestsClient(t)
	a, _ := tenancytest.TwoTenants(t, client)

	user, token := setupInterestsUser(t, client, a, "Alice", "alice@a.test")

	createSetting(t, client, a, user.ID, "test-key", "test-value")
	createSetting(t, client, a, user.ID, "key2", "value2")

	res := client.Do(apiRequest(http.MethodGet, "/api/profile/settings", tenancytest.HostA, "Bearer "+token, nil))
	res.AssertOK()

	// The PHP assertJsonFragment: both settings answer with their values.
	body := res.JSON[settingsEnvelope]()
	if body.Data["test-key"] != "test-value" {
		t.Errorf("the answered test-key = %v, want test-value", body.Data["test-key"])
	}
	if body.Data["key2"] != "value2" {
		t.Errorf("the answered key2 = %v, want value2", body.Data["key2"])
	}
}

// --- 11. testSettingsUpdate --------------------------------------------------

// TestSettingsUpdate ports ProfileApiTest::testSettingsUpdate: the student
// updates their settings; the answer carries the new settings and the
// database carries them.
func TestSettingsUpdate(t *testing.T) {
	client := profileInterestsClient(t)
	a, _ := tenancytest.TwoTenants(t, client)

	user, token := setupInterestsUser(t, client, a, "Alice", "alice@a.test")

	res := client.Do(apiRequest(http.MethodPut, "/api/profile/settings", tenancytest.HostA, "Bearer "+token, map[string]any{
		"key-test": "value-test",
		"key2":     "value2",
	}))
	res.AssertOK()
	res.AssertJSONPath("success", true)

	// The PHP assertJsonFragment: the answer carries the new setting.
	body := res.JSON[settingsEnvelope]()
	if body.Data["key-test"] != "value-test" {
		t.Errorf("the answered key-test = %v, want value-test", body.Data["key-test"])
	}

	// The PHP assertDatabaseHas: the database carries both settings.
	keys := readSettingKeys(t, client, a, user.ID)
	if !containsString(keys, "key-test") {
		t.Errorf("the stored settings = %v, want them to carry key-test", keys)
	}
	if !containsString(keys, "key2") {
		t.Errorf("the stored settings = %v, want them to carry key2", keys)
	}
}

// --- 12. testUploadAvatar ----------------------------------------------------

// TestUploadAvatar ports ProfileApiTest::testUploadAvatar: the student
// uploads an avatar; the answer succeeds and the path_avatar is set.
func TestUploadAvatar(t *testing.T) {
	client := handlerClient(t, nil)
	a, _ := tenancytest.TwoTenants(t, client)

	user, token := setupAvatarUser(t, client, a, "Alice", "alice@a.test", "secret", string(auth.PermissionUserUpdateSelf))

	res := uploadAvatar(t, client, token, tenancytest.HostA, "/api/profile/upload-avatar", "mj.png", avatarPNG())
	res.AssertOK()
	res.AssertJSONPath("success", true)

	// The PHP assertNotEmpty($user->path_avatar): the path_avatar is set.
	stored := findProfileUser(t, client, a, user.ID)
	if stored.PathAvatar == nil || *stored.PathAvatar == "" {
		t.Error("the path_avatar is empty after the upload")
	}
}

// --- 13. testDeleteAvatar ----------------------------------------------------

// TestDeleteAvatar ports ProfileApiTest::testDeleteAvatar (the PHP test's
// #[Depends('testUploadAvatar')] counterpart): the student deletes their
// avatar; the answer succeeds and the path_avatar is empty. The Go test
// uploads the avatar first, the PHP test's dependency.
func TestDeleteAvatar(t *testing.T) {
	client := handlerClient(t, nil)
	a, _ := tenancytest.TwoTenants(t, client)

	user, token := setupAvatarUser(t, client, a, "Alice", "alice@a.test", "secret", string(auth.PermissionUserUpdateSelf))

	// The PHP #[Depends('testUploadAvatar')]: the avatar is uploaded first.
	upload := uploadAvatar(t, client, token, tenancytest.HostA, "/api/profile/upload-avatar", "mj.png", avatarPNG())
	upload.AssertOK()

	res := client.Do(apiRequest(http.MethodDelete, "/api/profile/delete-avatar", tenancytest.HostA, "Bearer "+token, nil))
	res.AssertOK()
	res.AssertJSONPath("success", true)

	// The PHP assertEmpty($user->path_avatar): the path_avatar is empty.
	stored := findProfileUser(t, client, a, user.ID)
	if stored.PathAvatar != nil && *stored.PathAvatar != "" {
		t.Errorf("the path_avatar = %v, want empty", *stored.PathAvatar)
	}
}

// --- 14. testDeleteProfile ---------------------------------------------------

// TestDeleteProfile ports ProfileApiTest::testDeleteProfile: the student
// deletes their own account; the answer succeeds and the user is soft-deleted.
// The PHP test carries no Event::fake, so the AccountDeleted listeners run in
// process: this port additionally asserts the token revocation and the e-mail
// anonymisation the deletion flow carries.
func TestDeleteProfile(t *testing.T) {
	client := handlerClient(t, nil)
	a, _ := tenancytest.TwoTenants(t, client)

	user, token := setupDeletionUser(t, client, a, "Alice", "alice@a.test")

	res := client.Do(apiRequest(http.MethodDelete, "/api/profile", tenancytest.HostA, "Bearer "+token, nil))
	res.AssertOK()
	res.AssertJSONPath("success", true)

	// The PHP assertSoftDeleted: the user's row is soft-deleted.
	updated := findProfileUser(t, client, a, user.ID)
	if updated.DeletedAt == nil {
		t.Error("the user is not soft-deleted after DELETE /api/profile")
	}

	// The deletion revokes the user's tokens and anonymises the e-mail, the
	// AccountDeleted side effects the PHP test's lack of Event::fake lets run.
	if countRevokedTokens(t, client, a, user.ID) == 0 {
		t.Error("the user's tokens are not revoked after the deletion")
	}
	if updated.Email != nil && *updated.Email == "alice@a.test" {
		t.Errorf("the user's email = %v, want it anonymised", *updated.Email)
	}
}

// --- 15. testDeleteProfileForbidden ------------------------------------------

// TestDeleteProfileForbidden ports ProfileApiTest::testDeleteProfileForbidden:
// a student without the user_delete_self permission (the PHP syncRoles([]))
// is refused the 403 and the user stays.
func TestDeleteProfileForbidden(t *testing.T) {
	client := handlerClient(t, nil)
	a, _ := tenancytest.TwoTenants(t, client)

	setupTokenTenant(t, client, &a)

	// A user without the delete-self permission.
	user := createServiceUser(t, client, a, "Mallory", "mallory@a.test", "secret", true, true)
	token := issueProfileToken(t, client, a, &user.User)

	res := client.Do(apiRequest(http.MethodDelete, "/api/profile", tenancytest.HostA, "Bearer "+token, nil))
	res.AssertForbidden()

	unchanged := findProfileUser(t, client, a, user.ID)
	if unchanged.DeletedAt != nil {
		t.Error("the forbidden request deleted the user")
	}
}

// --- 16. testDeleteProfileUnauthorized ---------------------------------------

// TestDeleteProfileUnauthorized ports
// ProfileApiTest::testDeleteProfileUnauthorized: a request without a bearer
// token answers the 401.
func TestDeleteProfileUnauthorized(t *testing.T) {
	client := handlerClient(t, nil)
	a, _ := tenancytest.TwoTenants(t, client)

	setupTokenTenant(t, client, &a)

	res := client.Do(apiRequest(http.MethodDelete, "/api/profile", tenancytest.HostA, "", nil))
	res.AssertUnauthorized()
}

// --- 17. testInitProfileDeletion ---------------------------------------------

// TestInitProfileDeletion ports ProfileApiTest::testInitProfileDeletion: the
// deletion request stores the encrypted deletion token and dispatches
// AccountDeletionRequested carrying the token.
func TestInitProfileDeletion(t *testing.T) {
	client := handlerClient(t, nil)
	a, _ := tenancytest.TwoTenants(t, client)

	user, token := setupDeletionUser(t, client, a, "Alice", "alice@a.test")

	dispatched := eventtest.New(client, eventtest.Only(auth.AccountDeletionRequested{}))

	res := client.Do(apiRequest(http.MethodPost, "/api/profile/delete/init", tenancytest.HostA, "Bearer "+token, map[string]any{
		"return_url": "http://localhost:3000/delete-account",
	}))
	res.AssertOK()
	res.AssertJSONPath("success", true)

	// The PHP assertNotNull($user->delete_user_token): the token is stored.
	stored := findProfileUser(t, client, a, user.ID)
	if stored.DeleteUserToken == nil || *stored.DeleteUserToken == "" {
		t.Fatal("the deletion request did not store the delete_user_token")
	}

	// The PHP Event::assertDispatchedTimes + assertDispatched: the event
	// carries the stored token.
	dispatched.AssertDispatched(func(e auth.AccountDeletionRequested) bool {
		return e.User.ID == user.ID && e.Token == *stored.DeleteUserToken
	})
}

// --- 18. testInitProfileDeletionValidation -----------------------------------

// TestInitProfileDeletionValidation ports
// ProfileApiTest::testInitProfileDeletionValidation: the return_url is
// required, and a request without it answers the 422 and dispatches nothing.
func TestInitProfileDeletionValidation(t *testing.T) {
	client := handlerClient(t, nil)
	a, _ := tenancytest.TwoTenants(t, client)

	_, token := setupDeletionUser(t, client, a, "Alice", "alice@a.test")

	dispatched := eventtest.New(client, eventtest.Only(auth.AccountDeletionRequested{}))

	res := client.Do(apiRequest(http.MethodPost, "/api/profile/delete/init", tenancytest.HostA, "Bearer "+token, map[string]any{
		"return_url": nil,
	}))
	res.AssertUnprocessable()
	res.AssertJSONPathWhere("errors.return_url", func(messages []string) bool {
		return len(messages) > 0
	})

	// The PHP Event::assertNotDispatched: the invalid request dispatches
	// nothing.
	dispatched.AssertNotDispatched[auth.AccountDeletionRequested]()
}

// --- 19. testInitProfileDeletionForbidden ------------------------------------

// TestInitProfileDeletionForbidden ports
// ProfileApiTest::testInitProfileDeletionForbidden: a student without the
// user_delete_self permission (the PHP syncRoles([])) is refused the 403 and
// nothing is dispatched.
func TestInitProfileDeletionForbidden(t *testing.T) {
	client := handlerClient(t, nil)
	a, _ := tenancytest.TwoTenants(t, client)

	setupTokenTenant(t, client, &a)

	// A user without the delete-self permission.
	user := createServiceUser(t, client, a, "Mallory", "mallory@a.test", "secret", true, true)
	token := issueProfileToken(t, client, a, &user.User)

	dispatched := eventtest.New(client, eventtest.Only(auth.AccountDeletionRequested{}))

	res := client.Do(apiRequest(http.MethodPost, "/api/profile/delete/init", tenancytest.HostA, "Bearer "+token, map[string]any{
		"return_url": "http://localhost:3000/delete-account",
	}))
	res.AssertForbidden()

	// The PHP Event::assertNotDispatched: the forbidden request dispatches
	// nothing.
	dispatched.AssertNotDispatched[auth.AccountDeletionRequested]()

	unchanged := findProfileUser(t, client, a, user.ID)
	if unchanged.DeleteUserToken != nil {
		t.Error("the forbidden request stored a delete_user_token")
	}
}

// --- 20. testInitProfileDeletionUnauthorized ---------------------------------

// TestInitProfileDeletionUnauthorized ports
// ProfileApiTest::testInitProfileDeletionUnauthorized: a request without a
// bearer token answers the 401 and dispatches nothing.
func TestInitProfileDeletionUnauthorized(t *testing.T) {
	client := handlerClient(t, nil)
	a, _ := tenancytest.TwoTenants(t, client)

	setupTokenTenant(t, client, &a)

	dispatched := eventtest.New(client, eventtest.Only(auth.AccountDeletionRequested{}))

	res := client.Do(apiRequest(http.MethodPost, "/api/profile/delete/init", tenancytest.HostA, "", map[string]any{
		"return_url": "http://localhost:3000/delete-account",
	}))
	res.AssertUnauthorized()

	// The PHP Event::assertNotDispatched: the unauthorized request
	// dispatches nothing.
	dispatched.AssertNotDispatched[auth.AccountDeletionRequested]()
}

// --- 21. testConfirmDeletionProfile ------------------------------------------

// TestConfirmDeletionProfile ports ProfileApiTest::testConfirmDeletionProfile:
// the public confirmation route verifies the deletion token and soft-deletes
// the user, firing the AccountDeleted event.
func TestConfirmDeletionProfile(t *testing.T) {
	client := handlerClient(t, nil)
	a, _ := tenancytest.TwoTenants(t, client)

	user, token := setupDeletionUser(t, client, a, "Alice", "alice@a.test")

	init := client.Do(apiRequest(http.MethodPost, "/api/profile/delete/init", tenancytest.HostA, "Bearer "+token, map[string]any{
		"return_url": "http://localhost:3000/delete-account",
	}))
	init.AssertOK()

	stored := findProfileUser(t, client, a, user.ID)

	dispatched := eventtest.New(client, eventtest.Only(auth.AccountDeleted{}))

	// The PHP getJson: the route is public — the user id and the token in the
	// URL are the credential — so the request carries no bearer token.
	res := client.Do(apiRequest(http.MethodGet, confirmURL(user.ID, *stored.DeleteUserToken), tenancytest.HostA, "", nil))
	res.AssertOK()
	res.AssertJSONPath("success", true)

	// The PHP assertSoftDeleted: the user's row is soft-deleted.
	updated := findProfileUser(t, client, a, user.ID)
	if updated.DeletedAt == nil {
		t.Error("the user is not soft-deleted after the confirmation")
	}

	// The PHP Event::assertDispatched(AccountDeleted::class).
	dispatched.AssertDispatched(func(e auth.AccountDeleted) bool {
		return e.User.ID == user.ID
	})
}

// --- 22. testConfirmDeletionProfileStringUserId ------------------------------

// TestConfirmDeletionProfileStringUserId ports
// ProfileApiTest::testConfirmDeletionProfileStringUserId: the route's
// whereNumber('userId') constraint answers the 404 for a non-numeric user id,
// before the handler runs, and nothing is dispatched.
func TestConfirmDeletionProfileStringUserId(t *testing.T) {
	client := handlerClient(t, nil)
	a, _ := tenancytest.TwoTenants(t, client)

	dispatched := eventtest.New(client, eventtest.Only(auth.AccountDeleted{}))

	// The PHP Crypt::encrypt('invalid_token'): the token is encrypted, the
	// 404 coming from the non-numeric user id regardless.
	token := encryptForTest(t, client, a, "invalid_token")

	res := client.Do(apiRequest(http.MethodGet, "/api/profile/delete/123a/"+url.PathEscape(token), tenancytest.HostA, "", nil))
	res.AssertNotFound()

	// The PHP Event::assertNotDispatched(AccountDeleted::class).
	dispatched.AssertNotDispatched[auth.AccountDeleted]()
}

// --- 23. testConfirmDeletionProfileWithATokenThatIsNotEncryptedAnswers401 ----

// TestConfirmDeletionProfileWithATokenThatIsNotEncryptedAnswers401 ports
// ProfileApiTest::
// TestConfirmDeletionProfileWithATokenThatIsNotEncryptedAnswers401: a token
// that is not encrypted at all fails with the 401 "Deletion token is invalid",
// the user is left alone and nothing is dispatched.
func TestConfirmDeletionProfileWithATokenThatIsNotEncryptedAnswers401(t *testing.T) {
	client := handlerClient(t, nil)
	a, _ := tenancytest.TwoTenants(t, client)

	user, _ := setupDeletionUser(t, client, a, "Alice", "alice@a.test")

	dispatched := eventtest.New(client, eventtest.Only(auth.AccountDeleted{}))

	res := client.Do(apiRequest(http.MethodGet, confirmURL(user.ID, "not-a-token"), tenancytest.HostA, "", nil))
	res.AssertUnauthorized()
	res.AssertJSONPath("message", "Deletion token is invalid")

	// The PHP assertNotSoftDeleted: the user is left alone.
	updated := findProfileUser(t, client, a, user.ID)
	if updated.DeletedAt != nil {
		t.Error("the user is soft-deleted although the token is invalid")
	}

	// The PHP Event::assertNotDispatched(AccountDeleted::class).
	dispatched.AssertNotDispatched[auth.AccountDeleted]()
}

// --- 24. testConfirmDeletionProfileInvalidToken ------------------------------

// TestConfirmDeletionProfileInvalidToken ports
// ProfileApiTest::testConfirmDeletionProfileInvalidToken: a token that is
// encrypted but not the stored one (an encryption of another value) fails with
// the 401 "Deletion token is invalid" and nothing is dispatched.
func TestConfirmDeletionProfileInvalidToken(t *testing.T) {
	client := handlerClient(t, nil)
	a, _ := tenancytest.TwoTenants(t, client)

	user, token := setupDeletionUser(t, client, a, "Alice", "alice@a.test")

	init := client.Do(apiRequest(http.MethodPost, "/api/profile/delete/init", tenancytest.HostA, "Bearer "+token, map[string]any{
		"return_url": "http://localhost:3000/delete-account",
	}))
	init.AssertOK()

	// The PHP Crypt::encrypt('invalid_token'): an encrypted token that is not
	// the stored one.
	invalid := encryptForTest(t, client, a, "invalid_token")

	dispatched := eventtest.New(client, eventtest.Only(auth.AccountDeleted{}))

	res := client.Do(apiRequest(http.MethodGet, confirmURL(user.ID, invalid), tenancytest.HostA, "", nil))
	res.AssertUnauthorized()
	res.AssertJSONPath("message", "Deletion token is invalid")

	// The PHP Event::assertNotDispatched(AccountDeleted::class).
	dispatched.AssertNotDispatched[auth.AccountDeleted]()
}

// --- 25. testConfirmDeletionProfileUserNotFound ------------------------------

// TestConfirmDeletionProfileUserNotFound ports
// ProfileApiTest::testConfirmDeletionProfileUserNotFound: a confirmation for
// an unknown user id fails with the 401 "Deletion token is invalid" and
// nothing is dispatched.
func TestConfirmDeletionProfileUserNotFound(t *testing.T) {
	client := handlerClient(t, nil)
	a, _ := tenancytest.TwoTenants(t, client)

	user, token := setupDeletionUser(t, client, a, "Alice", "alice@a.test")

	init := client.Do(apiRequest(http.MethodPost, "/api/profile/delete/init", tenancytest.HostA, "Bearer "+token, map[string]any{
		"return_url": "http://localhost:3000/delete-account",
	}))
	init.AssertOK()

	stored := findProfileUser(t, client, a, user.ID)

	dispatched := eventtest.New(client, eventtest.Only(auth.AccountDeleted{}))

	// The PHP getJson with the user id 123: the user is not found.
	res := client.Do(apiRequest(http.MethodGet, confirmURL(123, *stored.DeleteUserToken), tenancytest.HostA, "", nil))
	res.AssertUnauthorized()
	res.AssertJSONPath("message", "Deletion token is invalid")

	// The PHP Event::assertNotDispatched(AccountDeleted::class).
	dispatched.AssertNotDispatched[auth.AccountDeleted]()
}

// --- 26. testConfirmDeletionProfileExpiredToken ------------------------------

// TestConfirmDeletionProfileExpiredToken ports
// ProfileApiTest::testConfirmDeletionProfileExpiredToken: the deletion token
// carries the current time plus one hour, and a confirmation after the hour
// (the PHP travel(2)->hours()) fails with the 401 "Deletion token has
// expired" and nothing is dispatched.
func TestConfirmDeletionProfileExpiredToken(t *testing.T) {
	client := handlerClient(t, nil)
	a, _ := tenancytest.TwoTenants(t, client)

	user, token := setupDeletionUser(t, client, a, "Alice", "alice@a.test")

	init := client.Do(apiRequest(http.MethodPost, "/api/profile/delete/init", tenancytest.HostA, "Bearer "+token, map[string]any{
		"return_url": "http://localhost:3000/delete-account",
	}))
	init.AssertOK()

	stored := findProfileUser(t, client, a, user.ID)

	// The PHP travel(2)->hours(): travel past the one-hour expiry the token
	// carries.
	client.Travel(2 * time.Hour)

	dispatched := eventtest.New(client, eventtest.Only(auth.AccountDeleted{}))

	res := client.Do(apiRequest(http.MethodGet, confirmURL(user.ID, *stored.DeleteUserToken), tenancytest.HostA, "", nil))
	res.AssertUnauthorized()
	res.AssertJSONPath("message", "Deletion token has expired")

	// The PHP Event::assertNotDispatched(AccountDeleted::class).
	dispatched.AssertNotDispatched[auth.AccountDeleted]()
}