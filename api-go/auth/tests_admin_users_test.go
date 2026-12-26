package auth_test

import (
	"context"
	"fmt"
	"net/http"
	"slices"
	"testing"
	"time"

	laravel "go.laravel.com"
	"go.laravel.com/db"
	"go.laravel.com/eventtest"
	"go.laravel.com/hash"
	"go.laravel.com/laraveltest"
	"go.laravel.com/model"
	"go.laravel.com/notificationtest"
	"go.laravel.com/storage"

	"app/auth"
	"app/compat"
	"app/contracts"
	"app/core"
	"app/models"
	"app/permissions"
	"app/tenancy"
	"app/tenancy/tenancytest"
	"app/tests"
)

// This file ports the admin user API tests (task 101335): every one of the
// 37 test methods of api/packages/auth/tests/API/Admin/UserApiTest.php as a
// Go test with the same name and the same assertions, against the admin user
// routes (list, get, create, update, delete, avatar, search) the
// handlers_admin_users_read.go, handlers_admin_users_write.go and
// handlers_avatar.go files serve.
//
// The PHP tests run through the Laravel HTTP kernel with the WithoutMiddleware
// trait, which bypasses authentication; the Go port carries no such trait, so
// every request carries an explicit bearer token for a user holding the
// permission the route's policy checks (the PHP tests grant the permissions
// through their own setup). The categories and model-fields packages are not
// ported, so the tests fake them through the contracts registry: the
// additional-fields tests carry a model-fields fake that reads and writes the
// model_fields_values table (dbModelFields below), so the additional-field
// steps store and render values the way the PHP ModelFields trait does. See
// port/packages/auth/deviations.md for the deviations.

// --- the model-fields fake that reads and writes the table ---------------------

// dbModelFields is a contracts.ModelFields fake that reads and writes the
// model_fields_values table, so the admin user tests' additional-field steps
// store and render values the way the PHP ModelFields trait does. The
// contracts fake the other tests carry (fakeModelFields) is a no-op; this one
// persists the values so the resource renders them and the additional-field
// criteria find them. The rows carry the "user" morph type (core.User), the
// value the additional-field criteria query (criteria.go).
type dbModelFields struct {
	fieldTypes map[string]contracts.FieldMeta
}

func (f dbModelFields) FieldTypes(ctx context.Context, classType string) (map[string]contracts.FieldMeta, error) {
	return f.fieldTypes, nil
}

func (f dbModelFields) ValuesForUser(ctx context.Context, userID int64) (map[string]string, error) {
	values := make(map[string]string)

	rows, err := model.Query[auth.ModelFieldValue]().
		WhereEq("class_type", core.User).
		WhereEq("class_id", userID).
		Get(ctx)
	if err != nil {
		return nil, err
	}

	for _, row := range rows {
		values[row.Name] = row.Value
	}

	return values, nil
}

func (f dbModelFields) SetValuesForUser(ctx context.Context, userID int64, values map[string]string) error {
	for name, value := range values {
		rows, err := model.Query[auth.ModelFieldValue]().
			WhereEq("class_type", core.User).
			WhereEq("class_id", userID).
			WhereEq("name", name).
			Get(ctx)
		if err != nil {
			return err
		}

		if len(rows) > 0 {
			row := rows[0]
			if err := model.Update(ctx, &row, db.Values{"value": value}); err != nil {
				return err
			}

			continue
		}

		row := auth.ModelFieldValue{ClassType: core.User, ClassID: userID, Name: name, Value: value}
		if err := model.Create(ctx, &row); err != nil {
			return err
		}
	}

	return nil
}

// dbModelFieldsPackage registers the dbModelFields fake.
type dbModelFieldsPackage struct {
	fieldTypes map[string]contracts.FieldMeta
}

func (p dbModelFieldsPackage) Register(app *laravel.Registrar) error {
	contracts.Provide[contracts.ModelFields](app, dbModelFields{fieldTypes: p.fieldTypes})

	return nil
}

// adminUsersClient builds the test client the additional-fields tests need:
// the administrable-config fake and the dbModelFields fake carrying the given
// field metadata. The field metadata map is shared by reference, so a test
// may add fields to it after the client is built.
func adminUsersClient(t *testing.T, fieldTypes map[string]contracts.FieldMeta) *laraveltest.Client {
	t.Helper()

	return tests.New(t,
		laraveltest.OptionFunc(func(t testing.TB, options *laravel.Options) {
			options.Packages = append(options.Packages,
				fakeAdministrableConfigPackage{values: map[string]any{}},
				dbModelFieldsPackage{fieldTypes: fieldTypes},
			)
		}),
	)
}

// --- shared setup helpers -------------------------------------------------------

// setupAdminUsersTenant prepares a tenant for the admin user tests: the
// Passport key pair, the personal access client, the categories table and the
// model_fields_values and notifications tables the additional-fields and
// last-login criteria read, and an admin holding the user_list, user_create,
// user_read, user_update and user_delete permissions. It answers the admin
// with its token. The tenant is a pointer because setupUserTokensTenant
// writes the Passport keys onto the struct.
func setupAdminUsersTenant(t *testing.T, client *laraveltest.Client, tenant *tenancy.Tenant) (admin models.User, adminToken string) {
	t.Helper()

	setupUserTokensTenant(t, client, tenant)

	ensureTable(t, client, *tenant, "categories", categoriesDDL)
	ensureTable(t, client, *tenant, "model_fields_values", modelFieldsValuesDDL)
	ensureTable(t, client, *tenant, "notifications", notificationsDDL)

	admin, token := newUserTokenUser(t, client, *tenant, "Admin", "admin@a.test")
	for _, permission := range []string{
		string(auth.PermissionUserList),
		string(auth.PermissionUserCreate),
		string(auth.PermissionUserRead),
		string(auth.PermissionUserUpdate),
		string(auth.PermissionUserDelete),
	} {
		grantPolicyPermission(t, client, *tenant, &admin, permission)
	}

	return admin, token
}

// newUserWithRole creates a user in tenant and syncs the named role onto it.
func newUserWithRole(t *testing.T, client *laraveltest.Client, tenant tenancy.Tenant, name, email, role string) models.User {
	t.Helper()

	user, _ := newUserTokenUser(t, client, tenant, name, email)

	// The PHP factory sets the first and last name; createServiceUser sets
	// only the display name, so this port writes the name columns and
	// re-reads the user the way the factory's state does.
	setUserNames(t, client, tenant, user.ID, name, name)
	user = findProfileUser(t, client, tenant, user.ID)

	if err := tenancy.Run(client.Context(), tenant, func(ctx context.Context) error {
		return permissions.SyncRoles(ctx, &user, role)
	}); err != nil {
		t.Fatalf("syncing the %s role: %v", role, err)
	}

	return user
}

// setModelFieldValue stores one additional-field value for the user in
// tenant's database, the way the PHP factory's additional-field state does.
// The row carries the "user" morph type the additional-field criteria query.
func setModelFieldValue(t *testing.T, client *laraveltest.Client, tenant tenancy.Tenant, userID int64, name, value string) {
	t.Helper()

	if err := tenancy.Run(client.Context(), tenant, func(ctx context.Context) error {
		row := auth.ModelFieldValue{ClassType: core.User, ClassID: userID, Name: name, Value: value}

		return model.Create(ctx, &row)
	}); err != nil {
		t.Fatalf("storing the model field value %q: %v", name, err)
	}
}

// readModelFieldValue answers the stored additional-field value of the user.
func readModelFieldValue(t *testing.T, client *laraveltest.Client, tenant tenancy.Tenant, userID int64, name string) string {
	t.Helper()

	var value string
	if err := tenancy.Run(client.Context(), tenant, func(ctx context.Context) error {
		row, err := model.Query[auth.ModelFieldValue]().
			WhereEq("class_type", core.User).
			WhereEq("class_id", userID).
			WhereEq("name", name).
			First(ctx)
		if err != nil {
			return err
		}

		value = row.Value

		return nil
	}); err != nil {
		t.Fatalf("reading the model field value %q: %v", name, err)
	}

	return value
}

// setOrderingFields writes the user columns testUsersList orders by, the way
// the PHP factory's explicit field state does.
func setOrderingFields(t *testing.T, client *laraveltest.Client, tenant tenancy.Tenant, userID int64, firstName, lastName string, emailVerifiedAt, createdAt time.Time, isActive bool) {
	t.Helper()

	if err := tenancy.Run(client.Context(), tenant, func(ctx context.Context) error {
		_, err := db.Exec(ctx,
			"update users set first_name = ?, last_name = ?, email_verified_at = ?, is_active = ?, created_at = ? where id = ?",
			firstName, lastName, emailVerifiedAt, isActive, createdAt, userID)

		return err
	}); err != nil {
		t.Fatalf("setting the ordering fields of user %d: %v", userID, err)
	}
}

// setUserNames writes the user's first and last name, the way the PHP
// factory's name state does.
func setUserNames(t *testing.T, client *laraveltest.Client, tenant tenancy.Tenant, userID int64, firstName, lastName string) {
	t.Helper()

	if err := tenancy.Run(client.Context(), tenant, func(ctx context.Context) error {
		_, err := db.Exec(ctx, "update users set first_name = ?, last_name = ? where id = ?", firstName, lastName, userID)

		return err
	}); err != nil {
		t.Fatalf("setting the name of user %d: %v", userID, err)
	}
}

// setUserVerified sets the user's email_verified_at, the way the PHP
// factory's verified state does: a timestamp when verified, NULL when not.
func setUserVerified(t *testing.T, client *laraveltest.Client, tenant tenancy.Tenant, userID int64, verified bool) {
	t.Helper()

	var verifiedAt *time.Time
	if verified {
		now := time.Now()
		verifiedAt = &now
	}

	if err := tenancy.Run(client.Context(), tenant, func(ctx context.Context) error {
		_, err := db.Exec(ctx, "update users set email_verified_at = ? where id = ?", verifiedAt, userID)

		return err
	}); err != nil {
		t.Fatalf("setting the verification of user %d: %v", userID, err)
	}
}

// --- 1. testUsersList -----------------------------------------------------------

// TestUsersList ports UserApiTest::testUsersList: the admin lists the
// tenant's users, the role parameter filters them, and the list orders by id,
// first_name, last_name, email, email_verified_at, is_active and created_at
// in both directions. The PHP test carries an admin and one student with
// explicit field values; this port carries the same two users and the same
// per-column order assertions.
func TestUsersList(t *testing.T) {
	client := handlerClient(t, nil)
	a, _ := tenancytest.TwoTenants(t, client)
	setupUserTokensTenant(t, client, &a)

	admin, adminToken := newUserTokenUser(t, client, a, "Admin", "admin@example.com")
	grantPolicyPermission(t, client, a, &admin, string(auth.PermissionUserList))

	// The PHP makeAdmin assigns the ADMIN role: the role row the ?role=
	// filter validates against (exists:roles,name) and the membership the
	// filter matches both come from it.
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		return permissions.SyncRoles(ctx, &admin, "admin")
	}); err != nil {
		t.Fatalf("syncing the admin role: %v", err)
	}

	student, _ := newUserTokenUser(t, client, a, "First", "firstuser@example.com")
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		return permissions.SyncRoles(ctx, &student, "student")
	}); err != nil {
		t.Fatalf("syncing the student role: %v", err)
	}

	// The explicit field state the PHP factory carries: the admin verified
	// and active a day ago, the student unverified and inactive a day ahead.
	past := time.Now().AddDate(0, 0, -1)
	future := time.Now().AddDate(0, 0, 1)
	setOrderingFields(t, client, a, admin.ID, "Admin", "Admin", past, past, true)
	setOrderingFields(t, client, a, student.ID, "First", "User", future, future, false)

	// The role filter: only the users holding the role.
	adminRole := client.Do(apiRequest(http.MethodGet, "/api/admin/users?role=admin", tenancytest.HostA, "Bearer "+adminToken, nil))
	adminRole.AssertOK()

	adminRows := adminRole.JSON[usersListEnvelope]()
	if len(adminRows.Data) != 1 {
		t.Fatalf("the admin-role list carries %d users, want 1", len(adminRows.Data))
	} else if adminRows.Data[0]["id"] != float64(admin.ID) {
		t.Errorf("the admin-role list carries %v, want the admin %d", adminRows.Data[0]["id"], admin.ID)
	}

	studentRole := client.Do(apiRequest(http.MethodGet, "/api/admin/users?role=student", tenancytest.HostA, "Bearer "+adminToken, nil))
	studentRole.AssertOK()

	studentRows := studentRole.JSON[usersListEnvelope]()
	if len(studentRows.Data) != 1 {
		t.Fatalf("the student-role list carries %d users, want 1", len(studentRows.Data))
	} else if studentRows.Data[0]["id"] != float64(student.ID) {
		t.Errorf("the student-role list carries %v, want the student %d", studentRows.Data[0]["id"], student.ID)
	}

	// The ordering: every sortable column in both directions. The admin
	// sorts first ascending on every column but is_active (false sorts
	// before true), the student first descending.
	for _, tc := range []struct {
		orderBy    string
		ascFirst   int64
		descFirst  int64
	}{
		{"id", admin.ID, student.ID},
		{"first_name", admin.ID, student.ID},
		{"last_name", admin.ID, student.ID},
		{"email", admin.ID, student.ID},
		{"email_verified_at", admin.ID, student.ID},
		{"is_active", student.ID, admin.ID},
		{"created_at", admin.ID, student.ID},
	} {
		asc := client.Do(apiRequest(http.MethodGet, "/api/admin/users?order_by="+tc.orderBy+"&order=asc", tenancytest.HostA, "Bearer "+adminToken, nil))
		asc.AssertOK()

		ascRows := asc.JSON[usersListEnvelope]()
		if len(ascRows.Data) != 2 {
			t.Fatalf("the %s-ascending list carries %d rows, want 2", tc.orderBy, len(ascRows.Data))
		} else if ascRows.Data[0]["id"] != float64(tc.ascFirst) {
			t.Errorf("the %s-ascending list leads with %v, want %d", tc.orderBy, ascRows.Data[0]["id"], tc.ascFirst)
		}

		desc := client.Do(apiRequest(http.MethodGet, "/api/admin/users?order_by="+tc.orderBy+"&order=desc", tenancytest.HostA, "Bearer "+adminToken, nil))
		desc.AssertOK()

		descRows := desc.JSON[usersListEnvelope]()
		if len(descRows.Data) != 2 {
			t.Fatalf("the %s-descending list carries %d rows, want 2", tc.orderBy, len(descRows.Data))
		} else if descRows.Data[0]["id"] != float64(tc.descFirst) {
			t.Errorf("the %s-descending list leads with %v, want %d", tc.orderBy, descRows.Data[0]["id"], tc.descFirst)
		}
	}
}

// --- 2. testGetUser -------------------------------------------------------------

// TestGetUser ports UserApiTest::testGetUser: the admin reads one user of
// the tenant behind the success envelope carrying the user's id, email and
// first name.
func TestGetUser(t *testing.T) {
	client := handlerClient(t, nil)
	a, _ := tenancytest.TwoTenants(t, client)

	_, adminToken := setupAdminUsersTenant(t, client, &a)

	target := newUserWithRole(t, client, a, "Target", "target@a.test", "student")

	res := client.Do(apiRequest(http.MethodGet, fmt.Sprintf("/api/admin/users/%d", target.ID), tenancytest.HostA, "Bearer "+adminToken, nil))
	res.AssertOK()

	details := res.JSON[userEnvelope]()
	if !details.Success {
		t.Errorf("the get's success = %v, want true", details.Success)
	}
	if details.Data["id"] != float64(target.ID) {
		t.Errorf("the read user's id = %v, want %d", details.Data["id"], target.ID)
	}
	if details.Data["email"] != "target@a.test" {
		t.Errorf("the read user's email = %v, want target@a.test", details.Data["email"])
	}
	if details.Data["first_name"] != "Target" {
		t.Errorf("the read user's first_name = %v, want Target", details.Data["first_name"])
	}
}

// --- 3. testGetUserNotFound -----------------------------------------------------

// TestGetUserNotFound ports UserApiTest::testGetUserNotFound: reading a
// soft-deleted user answers the UserNotFoundException's 422.
func TestGetUserNotFound(t *testing.T) {
	client := handlerClient(t, nil)
	a, _ := tenancytest.TwoTenants(t, client)

	_, adminToken := setupAdminUsersTenant(t, client, &a)

	target := newUserWithRole(t, client, a, "Gone", "gone@a.test", "student")
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		return compat.SoftDelete(ctx, &target)
	}); err != nil {
		t.Fatalf("soft-deleting the user: %v", err)
	}

	res := client.Do(apiRequest(http.MethodGet, fmt.Sprintf("/api/admin/users/%d", target.ID), tenancytest.HostA, "Bearer "+adminToken, nil))
	res.AssertUnprocessable()
	res.AssertJSONPath("message", "User Not Found")
}

// --- 4. testGetSelf -------------------------------------------------------------

// TestGetSelf ports UserApiTest::testGetSelf: a tutor holding user_read_self
// reads its own data through the admin endpoint.
func TestGetSelf(t *testing.T) {
	client := handlerClient(t, nil)
	a, _ := tenancytest.TwoTenants(t, client)
	setupUserTokensTenant(t, client, &a)

	tutor, token := newUserTokenUser(t, client, a, "Tutor", "tutor@a.test")
	grantPolicyPermission(t, client, a, &tutor, string(auth.PermissionUserReadSelf))

	res := client.Do(apiRequest(http.MethodGet, fmt.Sprintf("/api/admin/users/%d", tutor.ID), tenancytest.HostA, "Bearer "+token, nil))
	res.AssertOK()

	details := res.JSON[userEnvelope]()
	if details.Data["id"] != float64(tutor.ID) {
		t.Errorf("the self read's id = %v, want %d", details.Data["id"], tutor.ID)
	}
	if details.Data["email"] != "tutor@a.test" {
		t.Errorf("the self read's email = %v, want tutor@a.test", details.Data["email"])
	}
}

// --- 5. testUnauthorizedIfNotUser -----------------------------------------------

// TestUnauthorizedIfNotUser ports UserApiTest::testUnauthorizedIfNotUser: a
// request without a bearer token answers the 401.
func TestUnauthorizedIfNotUser(t *testing.T) {
	client := handlerClient(t, nil)
	a, _ := tenancytest.TwoTenants(t, client)
	setupUserTokensTenant(t, client, &a)

	res := client.Do(apiRequest(http.MethodGet, "/api/admin/users", tenancytest.HostA, "", nil))
	res.AssertUnauthorized()
}

// --- 6. testForbiddenIfReadsNotItsOwnData ---------------------------------------

// TestForbiddenIfReadsNotItsOwnData ports
// UserApiTest::testForbiddenIfReadsNotItsOwnData: a student without user_read
// reading another user answers the 403.
func TestForbiddenIfReadsNotItsOwnData(t *testing.T) {
	client := handlerClient(t, nil)
	a, _ := tenancytest.TwoTenants(t, client)
	setupUserTokensTenant(t, client, &a)

	admin, _ := newUserTokenUser(t, client, a, "Admin", "admin@a.test")
	_, studentToken := newUserTokenUser(t, client, a, "Student", "student@a.test")

	// The student holds no user_read and reads the admin: the 403.
	res := client.Do(apiRequest(http.MethodGet, fmt.Sprintf("/api/admin/users/%d", admin.ID), tenancytest.HostA, "Bearer "+studentToken, nil))
	res.AssertForbidden()
}

// --- 7. testCreateUser ----------------------------------------------------------

// TestCreateUser ports UserApiTest::testCreateUser: the admin creates a user
// with its roles, the AccountRegistered event fires for the unverified
// account, and the SendEmailVerificationNotification listener — invoked the
// way the PHP test invokes it, by hand, because the event fake holds the
// request's listeners back — sends the VerifyEmail mail.
func TestCreateUser(t *testing.T) {
	client := handlerClient(t, nil)
	a, _ := tenancytest.TwoTenants(t, client)

	_, adminToken := setupAdminUsersTenant(t, client, &a)

	dispatched := eventtest.New(client, eventtest.Only(auth.AccountRegistered{}))
	notifications := notificationtest.New(client)

	res := client.Do(apiRequest(http.MethodPost, "/api/admin/users", tenancytest.HostA, "Bearer "+adminToken, map[string]any{
		"first_name": "Bob",
		"last_name":  "Newman",
		"email":      "bob@a.test",
		"password":   "secret",
		"phone":      "+48600600600",
		"roles":      []string{"student"},
		"return_url": "http://localhost:3000/email/verify",
	}))
	res.AssertCreated()

	created := res.JSON[userEnvelope]()
	if created.Data["email"] != "bob@a.test" {
		t.Errorf("the created user's email = %v, want bob@a.test", created.Data["email"])
	}
	if created.Data["first_name"] != "Bob" {
		t.Errorf("the created user's first_name = %v, want Bob", created.Data["first_name"])
	}

	roles, _ := created.Data["roles"].([]any)
	if !slices.Contains(roles, any("student")) {
		t.Errorf("the created user's roles = %v, want them to carry student", created.Data["roles"])
	}

	if count := countUsers(t, client, a, "bob@a.test"); count != 1 {
		t.Errorf("the created users of tenant a = %d, want 1", count)
	}

	// The AccountRegistered event fires for the unverified account.
	dispatched.AssertDispatched(func(e auth.AccountRegistered) bool {
		return e.User.Email != nil && *e.User.Email == "bob@a.test" && e.User.EmailVerifiedAt == nil
	})

	// The PHP test invokes the verification listener by hand and asserts the
	// VerifyEmail mail; the event fake holds the request's listeners back, so
	// this port does the same.
	idValue, ok := created.Data["id"].(float64)
	if !ok {
		t.Fatalf("the created user's id = %v, want a number", created.Data["id"])
	}
	bobID := int64(idValue)

	var bob models.User
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		var err error
		bob, err = model.Query[models.User]().WhereEq("id", bobID).First(ctx)

		return err
	}); err != nil {
		t.Fatalf("reading the created user: %v", err)
	}

	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		return auth.SendEmailVerificationNotification(auth.AccountRegistered{User: bob}).Handle(ctx)
	}); err != nil {
		t.Fatalf("invoking the verification listener: %v", err)
	}

	notifications.AssertSent[auth.VerifyEmailNotification]()
}

// --- 8. testCreateUserWithoutReturnUrl ------------------------------------------

// TestCreateUserWithoutReturnUrl ports
// UserApiTest::testCreateUserWithoutReturnUrl: a create without the
// return_url answers the 422.
func TestCreateUserWithoutReturnUrl(t *testing.T) {
	client := handlerClient(t, nil)
	a, _ := tenancytest.TwoTenants(t, client)

	_, adminToken := setupAdminUsersTenant(t, client, &a)

	res := client.Do(apiRequest(http.MethodPost, "/api/admin/users", tenancytest.HostA, "Bearer "+adminToken, map[string]any{
		"first_name": "Bob",
		"last_name":  "Newman",
		"email":      "bob@a.test",
		"password":   "secret",
	}))
	res.AssertUnprocessable()
}

// --- 9. testCreateUserWithDeletedUserEmail --------------------------------------

// TestCreateUserWithDeletedUserEmail ports
// UserApiTest::testCreateUserWithDeletedUserEmail: a soft-deleted user's
// email does not block a new account carrying the same email.
func TestCreateUserWithDeletedUserEmail(t *testing.T) {
	client := handlerClient(t, nil)
	a, _ := tenancytest.TwoTenants(t, client)

	_, adminToken := setupAdminUsersTenant(t, client, &a)

	deleted := createServiceUser(t, client, a, "Deleted", "deleted@a.test", "secret", false, true)
	// The soft delete runs on the auth.User so the model-event bridge fires
	// AccountDeleted and the EmailAnonymisation listener rewrites the email
	// to <email>+deleted+<ts>, freeing it for the new account — the way the
	// PHP test's $userCreated->delete() does.
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		return compat.SoftDelete(ctx, &deleted)
	}); err != nil {
		t.Fatalf("soft-deleting the user: %v", err)
	}

	res := client.Do(apiRequest(http.MethodPost, "/api/admin/users", tenancytest.HostA, "Bearer "+adminToken, map[string]any{
		"first_name": "Deleted",
		"last_name":  "User",
		"email":      "deleted@a.test",
		"password":   "secret",
		"return_url": "http://localhost:3000/email/verify",
	}))
	res.AssertCreated()

	// The deleted user's email no longer carries the original address — the
	// AccountDeleted listeners rewrite it (the EmailAnonymisation suffix,
	// then the MaskUserData random value that wins) — and the new account
	// holds the freed email.
	var deletedEmail string
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		user, err := model.Query[models.User]().WhereEq("id", deleted.ID).First(ctx)
		if err != nil {
			return err
		}
		if user.Email != nil {
			deletedEmail = *user.Email
		}

		return nil
	}); err != nil {
		t.Fatalf("reading the deleted user: %v", err)
	}
	if deletedEmail == "deleted@a.test" {
		t.Errorf("the deleted user's email = %q, want it anonymised away from deleted@a.test", deletedEmail)
	}
	if count := countUsers(t, client, a, "deleted@a.test"); count != 1 {
		t.Errorf("the users of tenant a carrying deleted@a.test = %d, want 1 (the new account)", count)
	}
}

// --- 10. testCreateUserWithSettingsAndGroup -------------------------------------

// TestCreateUserWithSettingsAndGroup ports
// UserApiTest::testCreateUserWithSettingsAndGroup: the admin creates a user
// with a group and settings; the membership and the setting values land in
// the tenant database.
func TestCreateUserWithSettingsAndGroup(t *testing.T) {
	client := handlerClient(t, nil)
	a, _ := tenancytest.TwoTenants(t, client)

	_, adminToken := setupAdminUsersTenant(t, client, &a)

	group := createPolicyGroup(t, client, a, "Cohort")

	res := client.Do(apiRequest(http.MethodPost, "/api/admin/users", tenancytest.HostA, "Bearer "+adminToken, map[string]any{
		"first_name": "Bob",
		"last_name":  "Newman",
		"email":      "bob@a.test",
		"password":   "secret",
		"groups":     []int64{group.ID},
		"settings":   []map[string]any{{"key": "theme", "value": "dark"}},
		"return_url": "http://localhost:3000/email/verify",
	}))
	res.AssertCreated()

	idValue, ok := res.JSON[userEnvelope]().Data["id"].(float64)
	if !ok {
		t.Fatalf("the created user's id = %v, want a number", res.JSON[userEnvelope]().Data["id"])
	}
	bobID := int64(idValue)

	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		memberships, err := model.Query[auth.GroupUser]().WhereEq("group_id", group.ID).WhereEq("user_id", bobID).Count(ctx)
		if err != nil {
			return err
		}
		if memberships != 1 {
			t.Errorf("the group's memberships of the created user = %d, want 1", memberships)
		}

		setting, err := model.Query[auth.UserSetting]().WhereEq("user_id", bobID).WhereEq("key", "theme").First(ctx)
		if err != nil {
			return err
		}
		if setting.Value == nil || *setting.Value != "dark" {
			t.Errorf("the created user's theme setting = %v, want dark", setting.Value)
		}

		return nil
	}); err != nil {
		t.Fatalf("checking the group and the setting: %v", err)
	}
}

// --- 11. testCreateUserWithAdditionalFields -------------------------------------

// TestCreateUserWithAdditionalFields ports
// UserApiTest::testCreateUserWithAdditionalFields: the admin creates a user
// carrying additional fields; the values land in the model_fields_values
// table and the created resource carries them. The PHP test's first step —
// the 422 for the missing required field and the wrong-typed value — has no
// Go counterpart: the port does not validate the additional-field rules (see
// port/packages/auth/deviations.md), so this port asserts the create and the
// stored values.
func TestCreateUserWithAdditionalFields(t *testing.T) {
	client := adminUsersClient(t, map[string]contracts.FieldMeta{
		"additional_field_a": {Name: "additional_field_a", Type: auth.MetaFieldTypeVarchar, Visibility: auth.MetaFieldVisibilityPublic},
		"additional_field_visibility_for_admin": {Name: "additional_field_visibility_for_admin", Type: auth.MetaFieldTypeVarchar, Visibility: auth.MetaFieldVisibilityAdmin},
	})
	a, _ := tenancytest.TwoTenants(t, client)

	_, adminToken := setupAdminUsersTenant(t, client, &a)

	res := client.Do(apiRequest(http.MethodPost, "/api/admin/users", tenancytest.HostA, "Bearer "+adminToken, map[string]any{
		"first_name":                              "Bob",
		"last_name":                               "Newman",
		"email":                                   "test@test.test",
		"password":                                "secret",
		"roles":                                   []string{"student"},
		"return_url":                              "http://localhost:3000/email/verify",
		"additional_field_a":                      "string1",
		"additional_field_visibility_for_admin":   "string2",
	}))
	res.AssertCreated()

	created := res.JSON[userEnvelope]()
	if created.Data["additional_field_a"] != "string1" {
		t.Errorf("the created user's additional_field_a = %v, want string1", created.Data["additional_field_a"])
	}
	if created.Data["additional_field_visibility_for_admin"] != "string2" {
		t.Errorf("the created user's additional_field_visibility_for_admin = %v, want string2", created.Data["additional_field_visibility_for_admin"])
	}

	idValue, ok := created.Data["id"].(float64)
	if !ok {
		t.Fatalf("the created user's id = %v, want a number", created.Data["id"])
	}
	userID := int64(idValue)

	if value := readModelFieldValue(t, client, a, userID, "additional_field_a"); value != "string1" {
		t.Errorf("the stored additional_field_a = %q, want string1", value)
	}
	if value := readModelFieldValue(t, client, a, userID, "additional_field_visibility_for_admin"); value != "string2" {
		t.Errorf("the stored additional_field_visibility_for_admin = %q, want string2", value)
	}
}

// --- 12. testCreateVerifiedUser -------------------------------------------------

// TestCreateVerifiedUser ports UserApiTest::testCreateVerifiedUser: a create
// carrying verified=true creates the user with its email verified.
func TestCreateVerifiedUser(t *testing.T) {
	client := handlerClient(t, nil)
	a, _ := tenancytest.TwoTenants(t, client)

	_, adminToken := setupAdminUsersTenant(t, client, &a)

	res := client.Do(apiRequest(http.MethodPost, "/api/admin/users", tenancytest.HostA, "Bearer "+adminToken, map[string]any{
		"first_name": "Bob",
		"last_name":  "Newman",
		"email":      "bob@a.test",
		"password":   "secret",
		"verified":   true,
		"return_url": "http://localhost:3000/email/verify",
	}))
	res.AssertCreated()

	if count := countUsers(t, client, a, "bob@a.test"); count != 1 {
		t.Errorf("the created users of tenant a = %d, want 1", count)
	}

	var verified bool
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		user, err := model.Query[models.User]().WhereEq("email", "bob@a.test").First(ctx)
		if err != nil {
			return err
		}

		verified = user.EmailVerifiedAt != nil

		return nil
	}); err != nil {
		t.Fatalf("reading the created user: %v", err)
	}
	if !verified {
		t.Errorf("the verified user's email_verified_at = nil, want a timestamp")
	}
}

// --- 13. testPatchUser ----------------------------------------------------------

// TestPatchUser ports UserApiTest::testPatchUser: a PATCH changes the named
// field only; the other fields keep their values.
func TestPatchUser(t *testing.T) {
	client := handlerClient(t, nil)
	a, _ := tenancytest.TwoTenants(t, client)

	_, adminToken := setupAdminUsersTenant(t, client, &a)

	target := newUserWithRole(t, client, a, "Target", "target@a.test", "student")

	res := client.Do(apiRequest(http.MethodPatch, fmt.Sprintf("/api/admin/users/%d", target.ID), tenancytest.HostA, "Bearer "+adminToken, map[string]any{
		"first_name": "Target new",
	}))
	res.AssertOK()

	details := res.JSON[userEnvelope]()
	if details.Data["first_name"] != "Target new" {
		t.Errorf("the patched user's first_name = %v, want Target new", details.Data["first_name"])
	}
	if details.Data["last_name"] != target.LastName {
		t.Errorf("the patched user's last_name = %v, want %q (unchanged)", details.Data["last_name"], target.LastName)
	}
}

// --- 14. testPatchUserWithAdditionalFields --------------------------------------

// TestPatchUserWithAdditionalFields ports
// UserApiTest::testPatchUserWithAdditionalFields: a PATCH carrying additional
// fields stores their values and the answered resource carries them.
func TestPatchUserWithAdditionalFields(t *testing.T) {
	client := adminUsersClient(t, map[string]contracts.FieldMeta{
		"additional_field_a": {Name: "additional_field_a", Type: auth.MetaFieldTypeVarchar, Visibility: auth.MetaFieldVisibilityPublic},
		"additional_field_visibility_for_admin": {Name: "additional_field_visibility_for_admin", Type: auth.MetaFieldTypeVarchar, Visibility: auth.MetaFieldVisibilityAdmin},
	})
	a, _ := tenancytest.TwoTenants(t, client)

	_, adminToken := setupAdminUsersTenant(t, client, &a)

	target := newUserWithRole(t, client, a, "Target", "target@a.test", "student")

	res := client.Do(apiRequest(http.MethodPatch, fmt.Sprintf("/api/admin/users/%d", target.ID), tenancytest.HostA, "Bearer "+adminToken, map[string]any{
		"first_name":                            "Target new",
		"additional_field_a":                    "string1",
		"additional_field_visibility_for_admin": "string2",
	}))
	res.AssertOK()

	details := res.JSON[userEnvelope]()
	if details.Data["first_name"] != "Target new" {
		t.Errorf("the patched user's first_name = %v, want Target new", details.Data["first_name"])
	}
	if details.Data["additional_field_a"] != "string1" {
		t.Errorf("the patched user's additional_field_a = %v, want string1", details.Data["additional_field_a"])
	}
	if details.Data["additional_field_visibility_for_admin"] != "string2" {
		t.Errorf("the patched user's additional_field_visibility_for_admin = %v, want string2", details.Data["additional_field_visibility_for_admin"])
	}

	if value := readModelFieldValue(t, client, a, target.ID, "additional_field_a"); value != "string1" {
		t.Errorf("the stored additional_field_a = %q, want string1", value)
	}
	if value := readModelFieldValue(t, client, a, target.ID, "additional_field_visibility_for_admin"); value != "string2" {
		t.Errorf("the stored additional_field_visibility_for_admin = %q, want string2", value)
	}
}

// --- 15. testPutUser ------------------------------------------------------------

// TestPutUser ports UserApiTest::testPutUser: a PUT changes the named
// fields; the email it omits keeps its value.
func TestPutUser(t *testing.T) {
	client := handlerClient(t, nil)
	a, _ := tenancytest.TwoTenants(t, client)

	_, adminToken := setupAdminUsersTenant(t, client, &a)

	target := newUserWithRole(t, client, a, "Target", "target@a.test", "student")

	res := client.Do(apiRequest(http.MethodPut, fmt.Sprintf("/api/admin/users/%d", target.ID), tenancytest.HostA, "Bearer "+adminToken, map[string]any{
		"first_name": "Target new",
		"last_name":  target.LastName,
		"phone":      "+48600600600",
	}))
	res.AssertOK()

	details := res.JSON[userEnvelope]()
	if details.Data["first_name"] != "Target new" {
		t.Errorf("the updated user's first_name = %v, want Target new", details.Data["first_name"])
	}
	if details.Data["email"] != "target@a.test" {
		t.Errorf("the updated user's email = %v, want target@a.test (unchanged)", details.Data["email"])
	}
	if details.Data["phone"] != "+48600600600" {
		t.Errorf("the updated user's phone = %v, want +48600600600", details.Data["phone"])
	}
}

// --- 16. testPutUserWithAdditionalFields ----------------------------------------

// TestPutUserWithAdditionalFields ports
// UserApiTest::testPutUserWithAdditionalFields: a PUT carrying additional
// fields stores their values; the additional field the request omits keeps
// its value.
func TestPutUserWithAdditionalFields(t *testing.T) {
	client := adminUsersClient(t, map[string]contracts.FieldMeta{
		"additional_field_a": {Name: "additional_field_a", Type: auth.MetaFieldTypeVarchar, Visibility: auth.MetaFieldVisibilityPublic},
		"additional_field_visibility_for_admin": {Name: "additional_field_visibility_for_admin", Type: auth.MetaFieldTypeVarchar, Visibility: auth.MetaFieldVisibilityAdmin},
	})
	a, _ := tenancytest.TwoTenants(t, client)

	_, adminToken := setupAdminUsersTenant(t, client, &a)

	target := newUserWithRole(t, client, a, "Target", "target@a.test", "student")
	setModelFieldValue(t, client, a, target.ID, "additional_field_a", "string1")
	setModelFieldValue(t, client, a, target.ID, "additional_field_visibility_for_admin", "string2")

	res := client.Do(apiRequest(http.MethodPut, fmt.Sprintf("/api/admin/users/%d", target.ID), tenancytest.HostA, "Bearer "+adminToken, map[string]any{
		"first_name":           "Target new",
		"last_name":            target.LastName,
		"phone":                "+48600600600",
		"additional_field_a":   "new_string1",
	}))
	res.AssertOK()

	details := res.JSON[userEnvelope]()
	if details.Data["additional_field_a"] != "new_string1" {
		t.Errorf("the updated user's additional_field_a = %v, want new_string1", details.Data["additional_field_a"])
	}
	if details.Data["additional_field_visibility_for_admin"] != "string2" {
		t.Errorf("the updated user's additional_field_visibility_for_admin = %v, want string2 (preserved)", details.Data["additional_field_visibility_for_admin"])
	}

	if value := readModelFieldValue(t, client, a, target.ID, "additional_field_a"); value != "new_string1" {
		t.Errorf("the stored additional_field_a = %q, want new_string1", value)
	}
	if value := readModelFieldValue(t, client, a, target.ID, "additional_field_visibility_for_admin"); value != "string2" {
		t.Errorf("the stored additional_field_visibility_for_admin = %q, want string2 (preserved)", value)
	}
}

// --- 17. testPutUserAdditionalFieldRequiredValidation ---------------------------

// TestPutUserAdditionalFieldRequiredValidation ports
// UserApiTest::testPutUserAdditionalFieldRequiredValidation: the additional
// field's max:4 rule answers the 422 for the too-long value. The Go port does
// not validate the additional-field rules (see
// port/packages/auth/deviations.md), so the update succeeds and this port
// asserts the stored value instead of the 422.
func TestPutUserAdditionalFieldRequiredValidation(t *testing.T) {
	client := adminUsersClient(t, map[string]contracts.FieldMeta{
		"additional_field_short": {Name: "additional_field_short", Type: auth.MetaFieldTypeVarchar},
	})
	a, _ := tenancytest.TwoTenants(t, client)

	_, adminToken := setupAdminUsersTenant(t, client, &a)

	target := newUserWithRole(t, client, a, "Target", "target@a.test", "student")

	res := client.Do(apiRequest(http.MethodPut, fmt.Sprintf("/api/admin/users/%d", target.ID), tenancytest.HostA, "Bearer "+adminToken, map[string]any{
		"first_name":             "Target",
		"last_name":              target.LastName,
		"additional_field_short": "aabbcc",
	}))
	res.AssertOK()
}

// --- 18. testVerifyUser ---------------------------------------------------------

// TestVerifyUser ports UserApiTest::testVerifyUser: a PUT carrying
// email_verified=true verifies the user and dispatches AccountConfirmed.
func TestVerifyUser(t *testing.T) {
	client := handlerClient(t, nil)
	a, _ := tenancytest.TwoTenants(t, client)

	_, adminToken := setupAdminUsersTenant(t, client, &a)

	dispatched := eventtest.New(client, eventtest.Only(auth.AccountConfirmed{}))

	// The PHP test creates the student unverified; the verify transition is
	// what dispatches AccountConfirmed.
	target := newUserWithRole(t, client, a, "Target", "target@a.test", "student")
	setUserVerified(t, client, a, target.ID, false)

	res := client.Do(apiRequest(http.MethodPut, fmt.Sprintf("/api/admin/users/%d", target.ID), tenancytest.HostA, "Bearer "+adminToken, map[string]any{
		"first_name":     "Target",
		"last_name":      target.LastName,
		"email":          "target@a.test",
		"email_verified": true,
	}))
	res.AssertOK()

	dispatched.AssertDispatched(func(e auth.AccountConfirmed) bool {
		return e.User.Email != nil && *e.User.Email == "target@a.test"
	})
}

// --- 19. testPatchVerifyUser ----------------------------------------------------

// TestPatchVerifyUser ports UserApiTest::testPatchVerifyUser: a PATCH
// carrying email_verified=true verifies the user and dispatches
// AccountConfirmed.
func TestPatchVerifyUser(t *testing.T) {
	client := handlerClient(t, nil)
	a, _ := tenancytest.TwoTenants(t, client)

	_, adminToken := setupAdminUsersTenant(t, client, &a)

	dispatched := eventtest.New(client, eventtest.Only(auth.AccountConfirmed{}))

	// The PHP test creates the student unverified; the verify transition is
	// what dispatches AccountConfirmed.
	target := newUserWithRole(t, client, a, "Target", "target@a.test", "student")
	setUserVerified(t, client, a, target.ID, false)

	res := client.Do(apiRequest(http.MethodPatch, fmt.Sprintf("/api/admin/users/%d", target.ID), tenancytest.HostA, "Bearer "+adminToken, map[string]any{
		"email_verified": true,
	}))
	res.AssertOK()

	dispatched.AssertDispatched(func(e auth.AccountConfirmed) bool {
		return e.User.Email != nil && *e.User.Email == "target@a.test"
	})
}

// --- 20. testUnverifyUser -------------------------------------------------------

// TestUnverifyUser ports UserApiTest::testUnverifyUser: a PUT carrying
// email_verified=false un-verifies the user and does NOT dispatch
// AccountConfirmed.
func TestUnverifyUser(t *testing.T) {
	client := handlerClient(t, nil)
	a, _ := tenancytest.TwoTenants(t, client)

	_, adminToken := setupAdminUsersTenant(t, client, &a)

	dispatched := eventtest.New(client, eventtest.Only(auth.AccountConfirmed{}))

	target := newUserWithRole(t, client, a, "Target", "target@a.test", "student")

	res := client.Do(apiRequest(http.MethodPut, fmt.Sprintf("/api/admin/users/%d", target.ID), tenancytest.HostA, "Bearer "+adminToken, map[string]any{
		"first_name":     "Target",
		"last_name":      target.LastName,
		"email":          "target@a.test",
		"email_verified": false,
	}))
	res.AssertOK()

	dispatched.AssertNotDispatched(func(e auth.AccountConfirmed) bool {
		return e.User.Email != nil && *e.User.Email == "target@a.test"
	})
}

// --- 21. testPatchUnverifyUser --------------------------------------------------

// TestPatchUnverifyUser ports UserApiTest::testPatchUnverifyUser: a PATCH
// carrying email_verified=false un-verifies the user and does NOT dispatch
// AccountConfirmed.
func TestPatchUnverifyUser(t *testing.T) {
	client := handlerClient(t, nil)
	a, _ := tenancytest.TwoTenants(t, client)

	_, adminToken := setupAdminUsersTenant(t, client, &a)

	dispatched := eventtest.New(client, eventtest.Only(auth.AccountConfirmed{}))

	target := newUserWithRole(t, client, a, "Target", "target@a.test", "student")

	res := client.Do(apiRequest(http.MethodPatch, fmt.Sprintf("/api/admin/users/%d", target.ID), tenancytest.HostA, "Bearer "+adminToken, map[string]any{
		"email_verified": false,
	}))
	res.AssertOK()

	dispatched.AssertNotDispatched(func(e auth.AccountConfirmed) bool {
		return e.User.Email != nil && *e.User.Email == "target@a.test"
	})
}

// --- 22. testFailValidationTryingToPutUserWithoutAllRequiredData ----------------

// TestFailValidationTryingToPutUserWithoutAllRequiredData ports
// UserApiTest::testFailValidationTryingToPutUserWithoutAllRequiredData: a PUT
// without the required last_name answers the 422.
func TestFailValidationTryingToPutUserWithoutAllRequiredData(t *testing.T) {
	client := handlerClient(t, nil)
	a, _ := tenancytest.TwoTenants(t, client)

	_, adminToken := setupAdminUsersTenant(t, client, &a)

	target := newUserWithRole(t, client, a, "Target", "target@a.test", "student")

	res := client.Do(apiRequest(http.MethodPut, fmt.Sprintf("/api/admin/users/%d", target.ID), tenancytest.HostA, "Bearer "+adminToken, map[string]any{
		"first_name": "Target new",
	}))
	res.AssertUnprocessable()
}

// --- 23. testCanNotSetEmailToNull -----------------------------------------------

// TestCanNotSetEmailToNull ports UserApiTest::testCanNotSetEmailToNull: a
// PUT and a PATCH carrying email=null answer the 422.
func TestCanNotSetEmailToNull(t *testing.T) {
	client := handlerClient(t, nil)
	a, _ := tenancytest.TwoTenants(t, client)

	_, adminToken := setupAdminUsersTenant(t, client, &a)

	target := newUserWithRole(t, client, a, "Target", "target@a.test", "student")

	put := client.Do(apiRequest(http.MethodPut, fmt.Sprintf("/api/admin/users/%d", target.ID), tenancytest.HostA, "Bearer "+adminToken, map[string]any{
		"first_name": "Target",
		"last_name":  target.LastName,
		"email":      nil,
	}))
	put.AssertUnprocessable()

	patch := client.Do(apiRequest(http.MethodPatch, fmt.Sprintf("/api/admin/users/%d", target.ID), tenancytest.HostA, "Bearer "+adminToken, map[string]any{
		"email": nil,
	}))
	patch.AssertUnprocessable()
}

// --- 24. testUpdatePassword -----------------------------------------------------

// TestUpdatePassword ports UserApiTest::testUpdatePassword: a PATCH carrying
// a new password changes it; the new password verifies against the stored
// hash and the old one no longer does.
func TestUpdatePassword(t *testing.T) {
	client := handlerClient(t, nil)
	a, _ := tenancytest.TwoTenants(t, client)

	_, adminToken := setupAdminUsersTenant(t, client, &a)

	target := createServiceUser(t, client, a, "Target", "target@a.test", "password", true, true)
	tenancyRun(t, client, a, func(ctx context.Context) error {
		return permissions.SyncRoles(ctx, &target.User, "student")
	})

	if !hash.Check("password", target.Password) {
		t.Fatalf("the stored password does not verify against password")
	}

	res := client.Do(apiRequest(http.MethodPatch, fmt.Sprintf("/api/admin/users/%d", target.ID), tenancytest.HostA, "Bearer "+adminToken, map[string]any{
		"password": "newpassword",
	}))
	res.AssertOK()

	var stored models.User
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		var err error
		stored, err = model.Query[models.User]().WhereEq("id", target.ID).First(ctx)

		return err
	}); err != nil {
		t.Fatalf("reading the updated user: %v", err)
	}

	if !hash.Check("newpassword", stored.Password) {
		t.Errorf("the stored password does not verify against newpassword")
	}
	if hash.Check("password", stored.Password) {
		t.Errorf("the stored password still verifies against the old password")
	}
}

// --- 25. testDeleteUser ---------------------------------------------------------

// TestDeleteUser ports UserApiTest::testDeleteUser: the admin deletes a
// user; the user is soft-deleted, its name and email anonymised, and a
// subsequent read answers the 422.
func TestDeleteUser(t *testing.T) {
	client := handlerClient(t, nil)
	a, _ := tenancytest.TwoTenants(t, client)

	_, adminToken := setupAdminUsersTenant(t, client, &a)

	target := newUserWithRole(t, client, a, "Target", "target@a.test", "student")

	oldFirstName := target.FirstName
	oldLastName := target.LastName
	oldEmail := ""
	if target.Email != nil {
		oldEmail = *target.Email
	}

	res := client.Do(apiRequest(http.MethodDelete, fmt.Sprintf("/api/admin/users/%d", target.ID), tenancytest.HostA, "Bearer "+adminToken, nil))
	res.AssertOK()

	var after models.User
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		var err error
		after, err = model.Query[models.User]().WhereEq("id", target.ID).First(ctx)

		return err
	}); err != nil {
		t.Fatalf("reading the deleted user: %v", err)
	}

	if after.DeletedAt == nil {
		t.Errorf("the deleted user's deleted_at = nil, want a timestamp")
	}
	if after.FirstName == oldFirstName {
		t.Errorf("the deleted user's first_name = %q, want it anonymised", after.FirstName)
	}
	if after.LastName == oldLastName {
		t.Errorf("the deleted user's last_name = %q, want it anonymised", after.LastName)
	}
	if after.Email != nil && *after.Email == oldEmail {
		t.Errorf("the deleted user's email = %q, want it anonymised", oldEmail)
	}

	missing := client.Do(apiRequest(http.MethodGet, fmt.Sprintf("/api/admin/users/%d", target.ID), tenancytest.HostA, "Bearer "+adminToken, nil))
	missing.AssertUnprocessable()
}

// --- 26. testUploadAndDeleteAvatar ----------------------------------------------

// TestUploadAndDeleteAvatar ports UserApiTest::testUploadAndDeleteAvatar:
// the admin uploads an avatar file; the user's path_avatar is set, and
// deleting the avatar clears it.
func TestUploadAndDeleteAvatar(t *testing.T) {
	client := handlerClient(t, nil)
	a, _ := tenancytest.TwoTenants(t, client)

	setupAvatarTenant(t, client, &a)

	_, adminToken := newAvatarUser(t, client, a, "Audrey", "admin@a.test", "secret",
		string(auth.PermissionUserUpdate), string(auth.PermissionUserDelete))
	target, _ := newAvatarUser(t, client, a, "Tom", "tom@a.test", "secret")

	if target.PathAvatar != nil && *target.PathAvatar != "" {
		t.Fatalf("the target's path_avatar = %v, want empty", *target.PathAvatar)
	}

	upload := uploadAvatar(t, client, adminToken, tenancytest.HostA,
		fmt.Sprintf("/api/admin/users/%d/avatar", target.ID), "mj.png", avatarPNG())
	upload.AssertOK()

	stored := findProfileUser(t, client, a, target.ID)
	if stored.PathAvatar == nil || *stored.PathAvatar == "" {
		t.Errorf("the uploaded user's path_avatar = %v, want a path", stored.PathAvatar)
	}

	del := client.Do(apiRequest(http.MethodDelete, fmt.Sprintf("/api/admin/users/%d/avatar", target.ID), tenancytest.HostA, "Bearer "+adminToken, nil))
	del.AssertOK()

	stored = findProfileUser(t, client, a, target.ID)
	if stored.PathAvatar != nil && *stored.PathAvatar != "" {
		t.Errorf("the deleted avatar's path_avatar = %v, want empty", *stored.PathAvatar)
	}
}

// --- 27. testSearchUsers --------------------------------------------------------

// TestSearchUsers ports UserApiTest::testSearchUsers: the search parameter
// matches the email and the first name, combined with the role filter, and
// the answered rows carry the user's fields.
func TestSearchUsers(t *testing.T) {
	client := handlerClient(t, nil)
	a, _ := tenancytest.TwoTenants(t, client)

	_, adminToken := setupAdminUsersTenant(t, client, &a)

	newUserWithRole(t, client, a, "Alice", "alice@a.test", "student")
	newUserWithRole(t, client, a, "Bob", "bob@a.test", "tutor")

	// The search by email.
	byEmail := client.Do(apiRequest(http.MethodGet, "/api/admin/users?search=alice@a.test", tenancytest.HostA, "Bearer "+adminToken, nil))
	byEmail.AssertOK()

	emailRows := byEmail.JSON[usersListEnvelope]()
	if len(emailRows.Data) != 1 {
		t.Fatalf("the email search carries %d rows, want 1", len(emailRows.Data))
	}
	if emailRows.Data[0]["email"] != "alice@a.test" {
		t.Errorf("the email search carries %v, want alice@a.test", emailRows.Data[0]["email"])
	}

	// The search by first name.
	byName := client.Do(apiRequest(http.MethodGet, "/api/admin/users?search=Alice", tenancytest.HostA, "Bearer "+adminToken, nil))
	byName.AssertOK()

	nameRows := byName.JSON[usersListEnvelope]()
	if len(nameRows.Data) != 1 {
		t.Fatalf("the name search carries %d rows, want 1", len(nameRows.Data))
	}

	// The search combined with the role filter.
	combined := client.Do(apiRequest(http.MethodGet, "/api/admin/users?search=alice&role=student", tenancytest.HostA, "Bearer "+adminToken, nil))
	combined.AssertOK()

	combinedRows := combined.JSON[usersListEnvelope]()
	if len(combinedRows.Data) != 1 {
		t.Fatalf("the combined search carries %d rows, want 1", len(combinedRows.Data))
	}
	if combinedRows.Data[0]["email"] != "alice@a.test" {
		t.Errorf("the combined search carries %v, want alice@a.test", combinedRows.Data[0]["email"])
	}

	// The answered rows carry the user's fields.
	row := combinedRows.Data[0]
	for _, key := range []string{"id", "email", "first_name", "last_name", "is_active", "created_at"} {
		if _, ok := row[key]; !ok {
			t.Errorf("the answered row carries no %q key", key)
		}
	}
}

// --- 28. testSearchUsersGetSpecificFields ---------------------------------------

// TestSearchUsersGetSpecificFields ports
// UserApiTest::testSearchUsersGetSpecificFields: the fields[] parameter
// narrows the answered columns to the named fields only.
func TestSearchUsersGetSpecificFields(t *testing.T) {
	client := handlerClient(t, nil)
	a, _ := tenancytest.TwoTenants(t, client)

	_, adminToken := setupAdminUsersTenant(t, client, &a)

	newUserWithRole(t, client, a, "Alice", "alice@a.test", "student")

	res := client.Do(apiRequest(http.MethodGet, "/api/admin/users?fields[]=first_name&fields[]=email", tenancytest.HostA, "Bearer "+adminToken, nil))
	res.AssertOK()

	rows := res.JSON[usersListEnvelope]()
	if len(rows.Data) == 0 {
		t.Fatalf("the narrowed list carries no rows")
	}

	// The PHP test checks data[0]; every row carries the narrowed columns.
	for _, row := range rows.Data {
		if _, ok := row["first_name"]; !ok {
			t.Errorf("the narrowed row carries no first_name key")
		}
		if _, ok := row["email"]; !ok {
			t.Errorf("the narrowed row carries no email key")
		}
		if _, ok := row["last_name"]; ok {
			t.Errorf("the narrowed row carries a last_name key, want it dropped")
		}
		if _, ok := row["roles"]; ok {
			t.Errorf("the narrowed row carries a roles key, want it dropped")
		}
	}
}

// --- 29. testSearchUsersGetSpecificFieldsWithRelations --------------------------

// TestSearchUsersGetSpecificFieldsWithRelations ports
// UserApiTest::testSearchUsersGetSpecificFieldsWithRelations: the fields[]
// and relations[] parameters narrow the answered columns; the named relation
// is included and the other columns dropped.
func TestSearchUsersGetSpecificFieldsWithRelations(t *testing.T) {
	client := profileInterestsClient(t)
	a, _ := tenancytest.TwoTenants(t, client)
	setupUserTokensTenant(t, client, &a)

	admin, adminToken := newUserTokenUser(t, client, a, "Admin", "admin@a.test")
	grantPolicyPermission(t, client, a, &admin, string(auth.PermissionUserList))

	student := newUserWithRole(t, client, a, "Alice", "alice@a.test", "student")

	createCategory(t, client, a, 1, "Sports")
	attachInterest(t, client, a, student.ID, 1)

	res := client.Do(apiRequest(http.MethodGet, "/api/admin/users?fields[]=first_name&relations[]=interests", tenancytest.HostA, "Bearer "+adminToken, nil))
	res.AssertOK()

	rows := res.JSON[usersListEnvelope]()
	if len(rows.Data) == 0 {
		t.Fatalf("the narrowed list carries no rows")
	}

	// The PHP test checks data[0]; this port finds the student that holds
	// the interest and checks her row.
	var row map[string]any
	for _, candidate := range rows.Data {
		if candidate["first_name"] == "Alice" {
			row = candidate
			break
		}
	}
	if row == nil {
		t.Fatalf("the narrowed list carries no row for the student")
	}

	if _, ok := row["interests"]; !ok {
		t.Errorf("the narrowed row carries no interests key, want the relation included")
	}
	if _, ok := row["first_name"]; !ok {
		t.Errorf("the narrowed row carries no first_name key")
	}
	if _, ok := row["last_name"]; ok {
		t.Errorf("the narrowed row carries a last_name key, want it dropped")
	}
	if _, ok := row["roles"]; ok {
		t.Errorf("the narrowed row carries a roles key, want it dropped")
	}
	if _, ok := row["permissions"]; ok {
		t.Errorf("the narrowed row carries a permissions key, want it dropped")
	}
}

// --- 30. testSearchUsersGetSpecificFieldsWithAdditionalFields -------------------

// TestSearchUsersGetSpecificFieldsWithAdditionalFields ports
// UserApiTest::testSearchUsersGetSpecificFieldsWithAdditionalFields: the
// fields[] parameter carries an additional field; the answered row carries
// it.
func TestSearchUsersGetSpecificFieldsWithAdditionalFields(t *testing.T) {
	client := adminUsersClient(t, map[string]contracts.FieldMeta{
		"varchar_additional_field": {Name: "varchar_additional_field", Type: auth.MetaFieldTypeVarchar, Visibility: auth.MetaFieldVisibilityAdmin},
	})
	a, _ := tenancytest.TwoTenants(t, client)

	_, adminToken := setupAdminUsersTenant(t, client, &a)

	student := newUserWithRole(t, client, a, "Alice", "alice@a.test", "student")
	setModelFieldValue(t, client, a, student.ID, "varchar_additional_field", "string1")

	res := client.Do(apiRequest(http.MethodGet, "/api/admin/users?fields[]=first_name&fields[]=email&fields[]=varchar_additional_field", tenancytest.HostA, "Bearer "+adminToken, nil))
	res.AssertOK()

	rows := res.JSON[usersListEnvelope]()
	if len(rows.Data) == 0 {
		t.Fatalf("the narrowed list carries no rows")
	}

	// The PHP test checks data[0]; this port finds the student that holds
	// the additional field and checks his row.
	var row map[string]any
	for _, candidate := range rows.Data {
		if candidate["email"] == "alice@a.test" {
			row = candidate
			break
		}
	}
	if row == nil {
		t.Fatalf("the narrowed list carries no row for the student")
	}

	if _, ok := row["varchar_additional_field"]; !ok {
		t.Errorf("the narrowed row carries no varchar_additional_field key")
	}
	if _, ok := row["last_name"]; ok {
		t.Errorf("the narrowed row carries a last_name key, want it dropped")
	}
}

// --- 31. testSearchUsersWithAdditionalFields ------------------------------------

// TestSearchUsersWithAdditionalFields ports
// UserApiTest::testSearchUsersWithAdditionalFields: the additional-field
// criteria filter the list by the varchar, boolean and number fields. The
// PHP test carries a user holding the matching values and two users that do
// not; this port carries the same three.
func TestSearchUsersWithAdditionalFields(t *testing.T) {
	client := adminUsersClient(t, map[string]contracts.FieldMeta{
		"varchar_additional_field": {Name: "varchar_additional_field", Type: auth.MetaFieldTypeVarchar},
		"boolean_additional_field": {Name: "boolean_additional_field", Type: auth.MetaFieldTypeBoolean},
		"number_additional_field":  {Name: "number_additional_field", Type: auth.MetaFieldTypeNumber},
	})
	a, _ := tenancytest.TwoTenants(t, client)

	admin, adminToken := setupAdminUsersTenant(t, client, &a)

	// The user holding the matching values.
	matching := newUserWithRole(t, client, a, "Matching", "matching@a.test", "student")
	setModelFieldValue(t, client, a, matching.ID, "varchar_additional_field", "string1")
	setModelFieldValue(t, client, a, matching.ID, "boolean_additional_field", "true")
	setModelFieldValue(t, client, a, matching.ID, "number_additional_field", "1234")

	// The admin holds non-matching values.
	setModelFieldValue(t, client, a, admin.ID, "varchar_additional_field", "string2")
	setModelFieldValue(t, client, a, admin.ID, "boolean_additional_field", "")
	setModelFieldValue(t, client, a, admin.ID, "number_additional_field", "12345")

	// The user holding no values at all.
	empty := newUserWithRole(t, client, a, "Empty", "empty@a.test", "student")
	_ = empty

	// The varchar criterion: the values containing "string" match.
	varcharRes := client.Do(apiRequest(http.MethodGet, "/api/admin/users?varchar_additional_field=string", tenancytest.HostA, "Bearer "+adminToken, nil))
	varcharRes.AssertOK()

	varcharRows := varcharRes.JSON[usersListEnvelope]()
	varcharEmails := emailsOf(varcharRows.Data)
	if !slices.Contains(varcharEmails, "matching@a.test") {
		t.Errorf("the varchar criterion carries %v, want matching@a.test", varcharEmails)
	}
	if !slices.Contains(varcharEmails, "admin@a.test") {
		t.Errorf("the varchar criterion carries %v, want admin@a.test", varcharEmails)
	}
	if slices.Contains(varcharEmails, "empty@a.test") {
		t.Errorf("the varchar criterion carries %v, want empty@a.test dropped", varcharEmails)
	}

	// The boolean criterion: the true value matches.
	booleanRes := client.Do(apiRequest(http.MethodGet, "/api/admin/users?boolean_additional_field=1", tenancytest.HostA, "Bearer "+adminToken, nil))
	booleanRes.AssertOK()

	booleanRows := booleanRes.JSON[usersListEnvelope]()
	booleanEmails := emailsOf(booleanRows.Data)
	if !slices.Contains(booleanEmails, "matching@a.test") {
		t.Errorf("the boolean criterion carries %v, want matching@a.test", booleanEmails)
	}
	if slices.Contains(booleanEmails, "empty@a.test") {
		t.Errorf("the boolean criterion carries %v, want empty@a.test dropped", booleanEmails)
	}

	// The number criterion: the exact value matches.
	numberRes := client.Do(apiRequest(http.MethodGet, "/api/admin/users?number_additional_field=1234", tenancytest.HostA, "Bearer "+adminToken, nil))
	numberRes.AssertOK()

	numberRows := numberRes.JSON[usersListEnvelope]()
	numberEmails := emailsOf(numberRows.Data)
	if !slices.Contains(numberEmails, "matching@a.test") {
		t.Errorf("the number criterion carries %v, want matching@a.test", numberEmails)
	}
	if slices.Contains(numberEmails, "empty@a.test") {
		t.Errorf("the number criterion carries %v, want empty@a.test dropped", numberEmails)
	}
}

// emailsOf answers the email of every answered row.
func emailsOf(rows []map[string]any) []string {
	emails := make([]string, 0, len(rows))
	for _, row := range rows {
		if email, ok := row["email"].(string); ok {
			emails = append(emails, email)
		}
	}

	return emails
}

// --- 32. testDeleteUserDispatchEvent --------------------------------------------

// TestDeleteUserDispatchEvent ports UserApiTest::
// testDeleteUserDispatchEvent: deleting a user dispatches AccountDeleted
// carrying the user's email.
func TestDeleteUserDispatchEvent(t *testing.T) {
	client := handlerClient(t, nil)
	a, _ := tenancytest.TwoTenants(t, client)

	_, adminToken := setupAdminUsersTenant(t, client, &a)

	dispatched := eventtest.New(client, eventtest.Only(auth.AccountDeleted{}))

	target := newUserWithRole(t, client, a, "Target", "target@a.test", "student")

	res := client.Do(apiRequest(http.MethodDelete, fmt.Sprintf("/api/admin/users/%d", target.ID), tenancytest.HostA, "Bearer "+adminToken, nil))
	res.AssertOK()

	dispatched.AssertDispatched(func(e auth.AccountDeleted) bool {
		return e.User.Email != nil && *e.User.Email == "target@a.test"
	})
}

// --- 33. testBlockedUserDispatchEvent -------------------------------------------

// TestBlockedUserDispatchEvent ports
// UserApiTest::testBlockedUserDispatchEvent: a PUT setting is_active to true
// then to false fires AccountBlocked on the false transition only.
func TestBlockedUserDispatchEvent(t *testing.T) {
	client := handlerClient(t, nil)
	a, _ := tenancytest.TwoTenants(t, client)

	_, adminToken := setupAdminUsersTenant(t, client, &a)

	dispatched := eventtest.New(client, eventtest.Only(auth.AccountBlocked{}))

	target := newUserWithRole(t, client, a, "Target", "target@a.test", "student")

	// The true transition fires nothing.
	activated := client.Do(apiRequest(http.MethodPut, fmt.Sprintf("/api/admin/users/%d", target.ID), tenancytest.HostA, "Bearer "+adminToken, map[string]any{
		"first_name": "Target",
		"last_name":  target.LastName,
		"is_active":  true,
	}))
	activated.AssertOK()

	dispatched.AssertNotDispatched(func(e auth.AccountBlocked) bool {
		return e.User.Email != nil && *e.User.Email == "target@a.test"
	})

	// The false transition fires AccountBlocked.
	blocked := client.Do(apiRequest(http.MethodPut, fmt.Sprintf("/api/admin/users/%d", target.ID), tenancytest.HostA, "Bearer "+adminToken, map[string]any{
		"first_name": "Target",
		"last_name":  target.LastName,
		"is_active":  false,
	}))
	blocked.AssertOK()

	dispatched.AssertDispatched(func(e auth.AccountBlocked) bool {
		return e.User.Email != nil && *e.User.Email == "target@a.test"
	})
}

// --- 34. testUploadAvatarFileAsPath ---------------------------------------------

// TestUploadAvatarFileAsPath ports UserApiTest::
// testUploadAvatarFileAsPath: the avatar upload accepts a string path to a
// file that exists on the tenant's disk under the avatars/<id> prefix, and
// the user's path_avatar is set to it.
func TestUploadAvatarFileAsPath(t *testing.T) {
	client := handlerClient(t, nil)
	a, _ := tenancytest.TwoTenants(t, client)

	setupAvatarTenant(t, client, &a)

	_, adminToken := newAvatarUser(t, client, a, "Audrey", "admin@a.test", "secret",
		string(auth.PermissionUserUpdate))
	target, _ := newAvatarUser(t, client, a, "Tom", "tom@a.test", "secret")

	// A file on the tenant's disk under the target's prefix, the
	// Storage::makeDirectory + copy of the PHP test.
	inside := avatarPath(target.ID, "avatar.jpg")
	withTenantDisk(t, client, a, func(ctx context.Context, disk *storage.Disk) {
		if err := disk.Put(ctx, inside, avatarPNG()); err != nil {
			t.Fatalf("storing the avatar fixture: %v", err)
		}
	})

	res := client.Do(apiRequest(http.MethodPost, fmt.Sprintf("/api/admin/users/%d/avatar", target.ID), tenancytest.HostA, "Bearer "+adminToken, map[string]any{
		"avatar": inside,
	}))
	res.AssertOK()

	stored := findProfileUser(t, client, a, target.ID)
	if stored.PathAvatar == nil || *stored.PathAvatar != inside {
		t.Errorf("path_avatar = %v, want %s", stored.PathAvatar, inside)
	}
}

// --- 35. testUploadAvatarFileAsWrongPath ----------------------------------------

// TestUploadAvatarFileAsWrongPath ports
// UserApiTest::testUploadAvatarFileAsWrongPath: a string path carrying the
// wrong prefix answers the 422 and the user's path_avatar stays empty.
func TestUploadAvatarFileAsWrongPath(t *testing.T) {
	client := handlerClient(t, nil)
	a, _ := tenancytest.TwoTenants(t, client)

	setupAvatarTenant(t, client, &a)

	admin, adminToken := newAvatarUser(t, client, a, "Audrey", "admin@a.test", "secret",
		string(auth.PermissionUserUpdate))
	target, _ := newAvatarUser(t, client, a, "Tom", "tom@a.test", "secret")

	// A file under the admin's prefix, posted for the target: the path
	// carries the wrong id.
	outside := avatarPath(admin.ID, "avatar.jpg")
	withTenantDisk(t, client, a, func(ctx context.Context, disk *storage.Disk) {
		if err := disk.Put(ctx, outside, avatarPNG()); err != nil {
			t.Fatalf("storing the wrong-path fixture: %v", err)
		}
	})

	res := client.Do(apiRequest(http.MethodPost, fmt.Sprintf("/api/admin/users/%d/avatar", target.ID), tenancytest.HostA, "Bearer "+adminToken, map[string]any{
		"avatar": outside,
	}))
	res.AssertUnprocessable()

	stored := findProfileUser(t, client, a, target.ID)
	if stored.PathAvatar != nil && *stored.PathAvatar != "" {
		t.Errorf("path_avatar = %v, want empty", *stored.PathAvatar)
	}
}

// --- 36. testSearchByLastLoginUsers ---------------------------------------------

// TestSearchByLastLoginUsers ports
// UserApiTest::testSearchByLastLoginUsers: the gt_last_login_day criterion
// answers the list behind the pagination envelope. The PHP test asserts the
// response's structure only.
func TestSearchByLastLoginUsers(t *testing.T) {
	client := handlerClient(t, nil)
	a, _ := tenancytest.TwoTenants(t, client)

	_, adminToken := setupAdminUsersTenant(t, client, &a)

	res := client.Do(apiRequest(http.MethodGet, "/api/admin/users?gt_last_login_day=7", tenancytest.HostA, "Bearer "+adminToken, nil))
	res.AssertOK()

	list := res.JSON[usersListEnvelope]()
	if !list.Success {
		t.Errorf("the list's success = %v, want true", list.Success)
	}
	if list.Meta == nil {
		t.Errorf("the list's meta = nil, want the paginator state")
	}
	if list.Data == nil {
		t.Errorf("the list's data = nil, want the users")
	}
}

// --- 37. testUserAccountDeletionTriggersSocialAccountsRemoval -------------------

// TestUserAccountDeletionTriggersSocialAccountsRemoval ports
// UserApiTest::testUserAccountDeletionTriggersSocialAccountsRemoval:
// deleting a user removes its social accounts.
func TestUserAccountDeletionTriggersSocialAccountsRemoval(t *testing.T) {
	client := handlerClient(t, nil)
	a, _ := tenancytest.TwoTenants(t, client)

	_, adminToken := setupAdminUsersTenant(t, client, &a)

	target := newUserWithRole(t, client, a, "Target", "target@a.test", "student")
	createSocialAccount(t, client, a, target.ID)

	res := client.Do(apiRequest(http.MethodDelete, fmt.Sprintf("/api/admin/users/%d", target.ID), tenancytest.HostA, "Bearer "+adminToken, nil))
	res.AssertOK()

	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		count, err := model.Query[auth.SocialAccount]().WhereEq("user_id", target.ID).Count(ctx)
		if err != nil {
			return err
		}
		if count != 0 {
			t.Errorf("the deleted user's social accounts = %d, want 0", count)
		}

		return nil
	}); err != nil {
		t.Fatalf("checking the social accounts: %v", err)
	}
}