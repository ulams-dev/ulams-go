package auth_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"testing"

	"go.laravel.com/db"
	"go.laravel.com/laraveltest"
	"go.laravel.com/model"
	"go.laravel.com/webtest"

	"app/auth"
	"app/models"
	"app/tenancy"
	"app/tenancy/tenancytest"
)

// This file ports the admin user interests handler tests (task 101329):
// the interests list (UserInterestsController@listUserInterests), the
// interests replacement (@updateUserInterests), the single interest add
// (@addUserInterest) and the single interest delete
// (@deleteUserInterest) behind the admin user interests routes. It covers
// the behaviour the PHP UserInterestsApiTest asserts for these routes —
// the user's interests answered as a list of {id, name} objects, the
// interests replaced by the update, one interest added without detaching
// the others, one interest removed — plus the two-tenant isolation test
// every new endpoint gets. The full 1:1 port of
// tests/API/Admin/UserInterestsApiTest.php lands in task 101336.
//
// The categories package is not ported, so the tests fake it through the
// contracts registry (the profileInterestsClient helper carries a
// categories fake confirming the ids 1 and 2) and create the categories
// table the interests relation's eager load reads; the category rows the
// relation reads are created with the ids 1 and 2 the fake confirms.

// userInterestsEnvelope decodes the compat.OK body around the interests
// collection: the list of {id, name} objects the UserInterestCollection
// renders.
type userInterestsEnvelope struct {
	Success bool   `json:"success"`
	Message string `json:"message"`
	Data    []struct {
		ID   int64  `json:"id"`
		Name string `json:"name"`
	} `json:"data"`
}

// interestIDs answers the ids of the answered interests.
func interestIDs(res *webtest.Response) []int64 {
	ids := make([]int64, 0)
	for _, interest := range res.JSON[userInterestsEnvelope]().Data {
		ids = append(ids, interest.ID)
	}

	return ids
}

// createCategory creates one categories row with the given id and name in
// tenant's database. The categories table belongs to the categories
// package, which is not ported; the row carries the id the interests
// relation's eager load reads and the contracts fake confirms.
func createCategory(t *testing.T, client *laraveltest.Client, tenant tenancy.Tenant, id int64, name string) {
	t.Helper()

	if err := tenancy.Run(client.Context(), tenant, func(ctx context.Context) error {
		return model.Create(ctx, &auth.Category{ID: id, Name: name})
	}); err != nil {
		t.Fatalf("creating the category %d: %v", id, err)
	}
}

// attachInterest links the category to the user in tenant's database by
// writing the category_user pivot row directly, the way the PHP test's
// $user->interests()->attach does.
func attachInterest(t *testing.T, client *laraveltest.Client, tenant tenancy.Tenant, userID, categoryID int64) {
	t.Helper()

	if err := tenancy.Run(client.Context(), tenant, func(ctx context.Context) error {
		_, err := db.Exec(ctx, "insert into category_user (user_id, category_id, created_at, updated_at) values (?, ?, now(), now())", userID, categoryID)

		return err
	}); err != nil {
		t.Fatalf("attaching the interest %d: %v", categoryID, err)
	}
}

// setupAdminInterestsTenant prepares tenant for the admin interests tests:
// the Passport key pair, the personal access client and the categories
// table, an admin holding the user_read and user-interest_update
// permissions the UserPolicy's view and updateInterests branches check, a
// student, and the category rows 1 and 2 the contracts fake confirms. It
// answers the admin with its token and the student. The tenant is a
// pointer because setupUserTokensTenant writes the Passport keys onto the
// struct, and the caller issues further tokens for the tenant afterwards.
func setupAdminInterestsTenant(t *testing.T, client *laraveltest.Client, tenant *tenancy.Tenant) (admin models.User, adminToken string, student models.User) {
	t.Helper()

	setupUserTokensTenant(t, client, tenant)

	admin, token := newUserTokenUser(t, client, *tenant, "Admin", "admin@a.test")
	grantPolicyPermission(t, client, *tenant, &admin, string(auth.PermissionUserRead))
	grantPolicyPermission(t, client, *tenant, &admin, string(auth.PermissionUserInterestUpdate))

	student, _ = newUserTokenUser(t, client, *tenant, "Student", "student@a.test")

	createCategory(t, client, *tenant, 1, "Sports")
	createCategory(t, client, *tenant, 2, "Music")

	return admin, token, student
}

// --- GET api/admin/users/{id}/interests -----------------------------------------

// TestAdminUserInterestsList ports UserInterestsController@
// listUserInterests: the admin reads the route user's interests behind the
// success envelope with the "User interests" message, the list of {id,
// name} objects the UserInterestCollection renders; a user without
// user_read is refused and a missing user answers the UserNotFoundException's
// 422.
func TestAdminUserInterestsList(t *testing.T) {
	client := profileInterestsClient(t)
	a, _ := tenancytest.TwoTenants(t, client)

	_, adminToken, student := setupAdminInterestsTenant(t, client, &a)

	attachInterest(t, client, a, student.ID, 1)
	attachInterest(t, client, a, student.ID, 2)

	path := fmt.Sprintf("/api/admin/users/%d/interests", student.ID)

	res := client.Do(apiRequest(http.MethodGet, path, tenancytest.HostA, "Bearer "+adminToken, nil))
	res.AssertOK()
	res.AssertJSONPath("success", true)
	res.AssertJSONPath("message", "User interests")

	ids := interestIDs(res)
	if !containsID(ids, 1) || !containsID(ids, 2) || len(ids) != 2 {
		t.Errorf("the answered interests = %v, want the ids 1 and 2", ids)
	}

	// The permission: a user without user_read is refused.
	_, plainToken := newUserTokenUser(t, client, a, "Plain", "plain@a.test")

	refused := client.Do(apiRequest(http.MethodGet, path, tenancytest.HostA, "Bearer "+plainToken, nil))
	refused.AssertForbidden()

	// The missing user: the PHP UserNotFoundException's 422.
	missing := client.Do(apiRequest(http.MethodGet, "/api/admin/users/999999/interests", tenancytest.HostA, "Bearer "+adminToken, nil))
	missing.AssertUnprocessable()
	missing.AssertJSONPath("message", "User Not Found")
}

// --- PUT api/admin/users/{id}/interests -----------------------------------------

// TestAdminUserInterestsUpdate ports UserInterestsController@
// updateUserInterests: the request's category ids replace the route user's
// interests (the pivot sync) and the user's interests answer behind the
// success envelope with the "User interests" message; an id the categories
// contract does not confirm and a missing list answer the 422, and a user
// without user-interest_update is refused.
func TestAdminUserInterestsUpdate(t *testing.T) {
	client := profileInterestsClient(t)
	a, _ := tenancytest.TwoTenants(t, client)

	_, adminToken, student := setupAdminInterestsTenant(t, client, &a)

	path := fmt.Sprintf("/api/admin/users/%d/interests", student.ID)

	// The update attaches both interests.
	res := client.Do(apiRequest(http.MethodPut, path, tenancytest.HostA, "Bearer "+adminToken, map[string]any{
		"interests": []int64{1, 2},
	}))
	res.AssertOK()
	res.AssertJSONPath("success", true)
	res.AssertJSONPath("message", "User interests")

	ids := interestIDs(res)
	if !containsID(ids, 1) || !containsID(ids, 2) {
		t.Errorf("the answered interests = %v, want the ids 1 and 2", ids)
	}

	stored := readInterestIDs(t, client, a, student.ID)
	if !containsID(stored, 1) || !containsID(stored, 2) || len(stored) != 2 {
		t.Errorf("the user's stored interests = %v, want the ids 1 and 2", stored)
	}

	// The second update replaces them: only the interest it names remains.
	replaced := client.Do(apiRequest(http.MethodPut, path, tenancytest.HostA, "Bearer "+adminToken, map[string]any{
		"interests": []int64{2},
	}))
	replaced.AssertOK()

	stored = readInterestIDs(t, client, a, student.ID)
	if len(stored) != 1 || stored[0] != 2 {
		t.Errorf("the user's stored interests after the replacement = %v, want [2]", stored)
	}

	// An id the categories contract does not confirm fails the rule.
	unknown := client.Do(apiRequest(http.MethodPut, path, tenancytest.HostA, "Bearer "+adminToken, map[string]any{
		"interests": []int64{99},
	}))
	unknown.AssertUnprocessable()

	// A missing list fails the required rule.
	missing := client.Do(apiRequest(http.MethodPut, path, tenancytest.HostA, "Bearer "+adminToken, map[string]any{}))
	missing.AssertUnprocessable()

	// The permission: a user without user-interest_update is refused.
	_, plainToken := newUserTokenUser(t, client, a, "Plain", "plain@a.test")

	refused := client.Do(apiRequest(http.MethodPut, path, tenancytest.HostA, "Bearer "+plainToken, map[string]any{
		"interests": []int64{1},
	}))
	refused.AssertForbidden()
}

// --- POST api/admin/users/{id}/interests ----------------------------------------

// TestAdminUserInterestsAdd ports UserInterestsController@addUserInterest:
// the request's interest id is linked to the route user without detaching
// the others (the pivot syncWithoutDetaching) and the user's interests
// answer behind the success envelope with the "User interests" message; an
// id the categories contract does not confirm answers the 422.
func TestAdminUserInterestsAdd(t *testing.T) {
	client := profileInterestsClient(t)
	a, _ := tenancytest.TwoTenants(t, client)

	_, adminToken, student := setupAdminInterestsTenant(t, client, &a)

	attachInterest(t, client, a, student.ID, 1)

	path := fmt.Sprintf("/api/admin/users/%d/interests", student.ID)

	res := client.Do(apiRequest(http.MethodPost, path, tenancytest.HostA, "Bearer "+adminToken, map[string]any{
		"interest_id": 2,
	}))
	res.AssertOK()
	res.AssertJSONPath("success", true)
	res.AssertJSONPath("message", "User interests")

	ids := interestIDs(res)
	if !containsID(ids, 1) || !containsID(ids, 2) {
		t.Errorf("the answered interests = %v, want the ids 1 and 2", ids)
	}

	stored := readInterestIDs(t, client, a, student.ID)
	if !containsID(stored, 1) || !containsID(stored, 2) || len(stored) != 2 {
		t.Errorf("the user's stored interests = %v, want the ids 1 and 2", stored)
	}

	// An id the categories contract does not confirm fails the rule.
	unknown := client.Do(apiRequest(http.MethodPost, path, tenancytest.HostA, "Bearer "+adminToken, map[string]any{
		"interest_id": 99,
	}))
	unknown.AssertUnprocessable()
}

// --- DELETE api/admin/users/{id}/interests/{interest_id} ------------------------

// TestAdminUserInterestsDelete ports UserInterestsController@
// deleteUserInterest: the route's interest id is unlinked from the route
// user (the pivot detach) and the user's remaining interests answer behind
// the success envelope with the "User interests" message; an id the
// categories contract does not confirm answers the 422.
func TestAdminUserInterestsDelete(t *testing.T) {
	client := profileInterestsClient(t)
	a, _ := tenancytest.TwoTenants(t, client)

	_, adminToken, student := setupAdminInterestsTenant(t, client, &a)

	attachInterest(t, client, a, student.ID, 1)
	attachInterest(t, client, a, student.ID, 2)

	path := fmt.Sprintf("/api/admin/users/%d/interests/2", student.ID)

	res := client.Do(apiRequest(http.MethodDelete, path, tenancytest.HostA, "Bearer "+adminToken, nil))
	res.AssertOK()
	res.AssertJSONPath("success", true)
	res.AssertJSONPath("message", "User interests")

	ids := interestIDs(res)
	if !containsID(ids, 1) || containsID(ids, 2) || len(ids) != 1 {
		t.Errorf("the answered interests = %v, want the id 1 only", ids)
	}

	stored := readInterestIDs(t, client, a, student.ID)
	if len(stored) != 1 || stored[0] != 1 {
		t.Errorf("the user's stored interests after the delete = %v, want [1]", stored)
	}

	// An id the categories contract does not confirm fails the rule.
	unknown := client.Do(apiRequest(http.MethodDelete, fmt.Sprintf("/api/admin/users/%d/interests/99", student.ID), tenancytest.HostA, "Bearer "+adminToken, nil))
	unknown.AssertUnprocessable()
}

// --- tenant isolation ----------------------------------------------------------

// TestAdminUserInterestsAreInvisibleAcrossTenants proves the tenant
// isolation the admin user interests endpoints carry: tenant a's user's
// interests are invisible to tenant b — tenant b's admin reading tenant
// a's user id answers the UserNotFoundException's 422, and tenant b's
// own user answers the empty array the PHP ResourceCollection answers
// for a user without interests.
func TestAdminUserInterestsAreInvisibleAcrossTenants(t *testing.T) {
	client := profileInterestsClient(t)
	a, b := tenancytest.TwoTenants(t, client)

	_, tokenA, studentA := setupAdminInterestsTenant(t, client, &a)

	attachInterest(t, client, a, studentA.ID, 1)
	attachInterest(t, client, a, studentA.ID, 2)

	// Tenant a's admin reads its student's interests.
	onA := client.Do(apiRequest(http.MethodGet, fmt.Sprintf("/api/admin/users/%d/interests", studentA.ID), tenancytest.HostA, "Bearer "+tokenA, nil))
	onA.AssertOK()

	idsA := interestIDs(onA)
	if !containsID(idsA, 1) || !containsID(idsA, 2) {
		t.Errorf("tenant a's answered interests = %v, want the ids 1 and 2", idsA)
	}

	// Tenant b's admin cannot read tenant a's student: tenant b carries
	// only its own admin so far, and tenant a's student — the second
	// user of tenant a — names no row of tenant b's database.
	setupUserTokensTenant(t, client, &b)

	adminB, tokenB := newUserTokenUser(t, client, b, "Admin", "admin@b.test")
	grantPolicyPermission(t, client, b, &adminB, string(auth.PermissionUserRead))

	missing := client.Do(apiRequest(http.MethodGet, fmt.Sprintf("/api/admin/users/%d/interests", studentA.ID), tenancytest.HostB, "Bearer "+tokenB, nil))
	missing.AssertUnprocessable()
	missing.AssertJSONPath("message", "User Not Found")

	// Tenant b's own student answers the empty array: tenant a's
	// interests are invisible.
	studentB, _ := newUserTokenUser(t, client, b, "Student", "student@b.test")

	onB := client.Do(apiRequest(http.MethodGet, fmt.Sprintf("/api/admin/users/%d/interests", studentB.ID), tenancytest.HostB, "Bearer "+tokenB, nil))
	onB.AssertOK()

	raw := onB.JSON[struct {
		Data json.RawMessage `json:"data"`
	}]()
	if string(raw.Data) != "[]" {
		t.Errorf("tenant b's interests = %s, want the empty array", raw.Data)
	}
}