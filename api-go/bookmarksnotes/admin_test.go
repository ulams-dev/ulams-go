package bookmarksnotes_test

import (
	"net/http"
	"net/url"
	"strconv"
	"testing"

	"app/tenancy/tenancytest"
	"app/tests"
)

// The admin feature tests port the four admin PHPUnit test files of the
// bookmarks_notes package over HTTP:
//
//   - tests/Api/AdminBookmarkCreateApiTest.php (5 test methods + 1 provider)
//   - tests/Api/AdminBookmarkUpdateApiTest.php (7 test methods + 1 provider)
//   - tests/Api/AdminBookmarkDeleteApiTest.php (5 test methods)
//   - tests/Api/AdminBookmarkIndexApiTest.php (4 test methods + 2 providers)
//
// The PHP tests seed the permission seeder and assign the admin role; the Go
// setup helper grants the four admin permissions directly (the task names).
// The admin sets the owner (user_id required), the admin update and delete
// policies do not check ownership, and the admin list carries every bookmark
// of the tenant. The tenants run on separate databases the tenancytest
// helper provisions; the handlers carry no tenancy code, the Identify
// middleware binds the database.

// ---------------------------------------------------------------------------
// AdminBookmarkCreateApiTest
// ---------------------------------------------------------------------------

// TestAdminCreateBookmark ports AdminBookmarkCreateApiTest::testCreateBookmark:
// an admin holding bookmark_create creates a bookmark for another user — the
// submitted user_id names the owner, the answer carries the 201 the PHP
// sendResponseForResource uses for a created resource, the response renders
// the owner (the student), and the row lands in the database with the
// student as owner.
func TestAdminCreateBookmark(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)
	_, adminToken, _ := setupAdmin(t, client, a, "Admin", "admin@a.test")
	student := createUserWithNames(t, client, a, "Student", "student@a.test")

	created := client.Do(apiRequest(http.MethodPost, "/api/admin/bookmarks", tenancytest.HostA, adminToken,
		bookmarkPayload(map[string]any{"user_id": student.ID})))
	created.AssertCreated()
	created.AssertJSONPath("success", true)
	created.AssertJSONPath("message", "Bookmark created successfully")
	created.AssertJSONPath("data.value", "a useful lesson")
	created.AssertJSONPath("data.bookmarkable_id", 7)
	created.AssertJSONPath("data.bookmarkable_type", `Ulams\Example\Models\Example`)
	created.AssertJSONPath("data.user.id", student.ID)
	created.AssertJSONPath("data.user.first_name", "Student")
	created.AssertJSONPath("data.user.last_name", "Lastname")
	created.AssertJSONPath("data.bookmarkable", nil)

	row, err := findBookmark(t, client, a, created.JSON[bookmarkEnvelope]().Data.ID)
	if err != nil {
		t.Fatalf("reading the created bookmark back: %v", err)
	}
	if row.UserID != student.ID {
		t.Errorf("the created row's user_id = %d, want %d (the admin sets the owner)", row.UserID, student.ID)
	}
	if row.Value == nil || *row.Value != "a useful lesson" {
		t.Errorf("the created row's value = %v, want %q", row.Value, "a useful lesson")
	}
}

// TestAdminCreateBookmarkNullableValue ports AdminBookmarkCreateApiTest::
// testCreateBookmarkNullableValue: an admin create carrying a null value
// answers the 201 and stores the row with a null value.
func TestAdminCreateBookmarkNullableValue(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)
	_, adminToken, _ := setupAdmin(t, client, a, "Admin", "admin@a.test")
	student := createUserWithNames(t, client, a, "Student", "student@a.test")

	created := client.Do(apiRequest(http.MethodPost, "/api/admin/bookmarks", tenancytest.HostA, adminToken,
		bookmarkPayload(map[string]any{"value": nil, "user_id": student.ID})))
	created.AssertCreated()
	created.AssertJSONPath("data.value", nil)

	row, err := findBookmark(t, client, a, created.JSON[bookmarkEnvelope]().Data.ID)
	if err != nil {
		t.Fatalf("reading the created bookmark back: %v", err)
	}
	if row.Value != nil {
		t.Errorf("the created row's value = %v, want null", *row.Value)
	}
	if row.UserID != student.ID {
		t.Errorf("the created row's user_id = %d, want %d", row.UserID, student.ID)
	}
}

// TestAdminCreateBookmarkInvalidData ports AdminBookmarkCreateApiTest::
// testCreateBookmarkInvalidData with its data provider: a create carrying a
// non-integer or a null bookmarkable_id, a non-string or a null
// bookmarkable_type, or a null, non-integer or non-existent user_id answers
// the 422 the PHP exception handler renders for a failed validation, with the
// errors keyed by the offending field.
func TestAdminCreateBookmarkInvalidData(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)
	_, adminToken, _ := setupAdmin(t, client, a, "Admin", "admin@a.test")

	cases := []struct {
		key  string
		data map[string]any
	}{
		{"bookmarkable_id", map[string]any{"bookmarkable_id": "String"}},
		{"bookmarkable_id", map[string]any{"bookmarkable_id": nil}},
		{"bookmarkable_type", map[string]any{"bookmarkable_type": 123}},
		{"bookmarkable_type", map[string]any{"bookmarkable_type": nil}},
		{"user_id", map[string]any{"user_id": nil}},
		{"user_id", map[string]any{"user_id": "String"}},
		{"user_id", map[string]any{"user_id": 123}},
	}

	for _, c := range cases {
		invalid := client.Do(apiRequest(http.MethodPost, "/api/admin/bookmarks", tenancytest.HostA, adminToken, bookmarkPayload(c.data)))
		invalid.AssertUnprocessable()
		invalid.AssertJSONPathWhere("errors."+c.key, func(messages []string) bool {
			return len(messages) > 0
		})
	}
}

// TestAdminCreateBookmarkForbidden ports AdminBookmarkCreateApiTest::
// testCreateBookmarkForbidden: a user without the admin permission gets the
// 403 the PHP Gate answers a denied check with — both a student holding only
// the -own permissions and a user holding none.
func TestAdminCreateBookmarkForbidden(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)
	_, studentToken, tenantA := setupTenant(t, client, a, "Alice", "alice@a.test")
	withoutPermission := newToken(t, client, tenantA, "Mallory", "mallory@a.test")

	// A student holding the -own permissions but not bookmark_create: 403.
	studentDenied := client.Do(apiRequest(http.MethodPost, "/api/admin/bookmarks", tenancytest.HostA, studentToken, bookmarkPayload(nil)))
	studentDenied.AssertForbidden()
	studentDenied.AssertExactJSON(map[string]string{"error": "This action is unauthorized."})

	// A user holding no permission: 403.
	anonymousDenied := client.Do(apiRequest(http.MethodPost, "/api/admin/bookmarks", tenancytest.HostA, withoutPermission, bookmarkPayload(nil)))
	anonymousDenied.AssertForbidden()
	anonymousDenied.AssertExactJSON(map[string]string{"error": "This action is unauthorized."})
}

// TestAdminCreateBookmarkUnauthorized ports AdminBookmarkCreateApiTest::
// testCreateBookmarkUnauthorized: a request without a bearer token gets the
// 401 the API guard answers.
func TestAdminCreateBookmarkUnauthorized(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)
	setupAdmin(t, client, a, "Admin", "admin@a.test")

	anonymous := client.Do(apiRequest(http.MethodPost, "/api/admin/bookmarks", tenancytest.HostA, "", bookmarkPayload(nil)))
	anonymous.AssertUnauthorized()
}

// ---------------------------------------------------------------------------
// AdminBookmarkUpdateApiTest
// ---------------------------------------------------------------------------

// TestAdminUpdateBookmark ports AdminBookmarkUpdateApiTest::testUpdateBookmark:
// an admin holding bookmark_update updates a bookmark and sets its owner to
// the submitted user_id; the answer carries the updated bookmark and the row
// changes in the database.
func TestAdminUpdateBookmark(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)
	_, adminToken, _ := setupAdmin(t, client, a, "Admin", "admin@a.test")
	student := createUserWithNames(t, client, a, "Student", "student@a.test")
	other := createUserWithNames(t, client, a, "Other", "other@a.test")
	bookmark := seedBookmark(t, client, a, other, strPtr("an old note"), "topic", 7)

	updated := client.Do(apiRequest(http.MethodPatch, "/api/admin/bookmarks/"+strconv.FormatInt(bookmark.ID, 10), tenancytest.HostA, adminToken,
		bookmarkPayload(map[string]any{"user_id": student.ID})))
	updated.AssertOK()
	updated.AssertJSONPath("success", true)
	updated.AssertJSONPath("message", "Bookmark updated successfully")
	updated.AssertJSONPath("data.value", "a useful lesson")
	updated.AssertJSONPath("data.bookmarkable_id", 7)
	updated.AssertJSONPath("data.user.id", student.ID)

	row, err := findBookmark(t, client, a, bookmark.ID)
	if err != nil {
		t.Fatalf("reading the updated bookmark back: %v", err)
	}
	if row.Value == nil || *row.Value != "a useful lesson" {
		t.Errorf("the updated row's value = %v, want %q", row.Value, "a useful lesson")
	}
	if row.UserID != student.ID {
		t.Errorf("the updated row's user_id = %d, want %d", row.UserID, student.ID)
	}
}

// TestAdminUpdateBookmarkNullableValue ports AdminBookmarkUpdateApiTest::
// testUpdateBookmarkNullableValue: an admin update carrying a null value
// answers 200 and stores the row with a null value.
func TestAdminUpdateBookmarkNullableValue(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)
	_, adminToken, _ := setupAdmin(t, client, a, "Admin", "admin@a.test")
	student := createUserWithNames(t, client, a, "Student", "student@a.test")
	bookmark := seedBookmark(t, client, a, student, strPtr("an old note"), "topic", 7)

	updated := client.Do(apiRequest(http.MethodPatch, "/api/admin/bookmarks/"+strconv.FormatInt(bookmark.ID, 10), tenancytest.HostA, adminToken,
		bookmarkPayload(map[string]any{"value": nil, "user_id": student.ID})))
	updated.AssertOK()
	updated.AssertJSONPath("data.value", nil)

	row, err := findBookmark(t, client, a, bookmark.ID)
	if err != nil {
		t.Fatalf("reading the updated bookmark back: %v", err)
	}
	if row.Value != nil {
		t.Errorf("the updated row's value = %v, want null", *row.Value)
	}
}

// TestAdminUpdateBookmarkReassignsTheOwner ports
// AdminBookmarkUpdateApiTest::testUpdateBookmarkUpdateUser: the admin
// reassigns user_id to another student — the row's owner changes and the
// response renders the new owner.
func TestAdminUpdateBookmarkReassignsTheOwner(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)
	_, adminToken, _ := setupAdmin(t, client, a, "Admin", "admin@a.test")
	student1 := createUserWithNames(t, client, a, "Student1", "student1@a.test")
	student2 := createUserWithNames(t, client, a, "Student2", "student2@a.test")
	bookmark := seedBookmark(t, client, a, student1, strPtr("a note"), "topic", 7)

	updated := client.Do(apiRequest(http.MethodPatch, "/api/admin/bookmarks/"+strconv.FormatInt(bookmark.ID, 10), tenancytest.HostA, adminToken,
		bookmarkPayload(map[string]any{"user_id": student2.ID})))
	updated.AssertOK()
	updated.AssertJSONPath("data.user.id", student2.ID)
	updated.AssertJSONPath("data.user.first_name", "Student2")

	row, err := findBookmark(t, client, a, bookmark.ID)
	if err != nil {
		t.Fatalf("reading the updated bookmark back: %v", err)
	}
	if row.UserID != student2.ID {
		t.Errorf("the updated row's user_id = %d, want %d (the admin reassigns the owner)", row.UserID, student2.ID)
	}
}

// TestAdminUpdateBookmarkInvalidData ports AdminBookmarkUpdateApiTest::
// testUpdateBookmarkInvalidData with its data provider: the same seven
// invalid cases as the admin create answer the 422 with the errors keyed by
// the offending field.
func TestAdminUpdateBookmarkInvalidData(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)
	_, adminToken, _ := setupAdmin(t, client, a, "Admin", "admin@a.test")
	owner := createUserWithNames(t, client, a, "Owner", "owner@a.test")
	bookmark := seedBookmark(t, client, a, owner, strPtr("a note"), "topic", 7)

	cases := []struct {
		key  string
		data map[string]any
	}{
		{"bookmarkable_id", map[string]any{"bookmarkable_id": "String"}},
		{"bookmarkable_id", map[string]any{"bookmarkable_id": nil}},
		{"bookmarkable_type", map[string]any{"bookmarkable_type": 123}},
		{"bookmarkable_type", map[string]any{"bookmarkable_type": nil}},
		{"user_id", map[string]any{"user_id": nil}},
		{"user_id", map[string]any{"user_id": "String"}},
		{"user_id", map[string]any{"user_id": 123}},
	}

	for _, c := range cases {
		invalid := client.Do(apiRequest(http.MethodPatch, "/api/admin/bookmarks/"+strconv.FormatInt(bookmark.ID, 10), tenancytest.HostA, adminToken, bookmarkPayload(c.data)))
		invalid.AssertUnprocessable()
		invalid.AssertJSONPathWhere("errors."+c.key, func(messages []string) bool {
			return len(messages) > 0
		})
	}
}

// TestAdminUpdateBookmarkNotFound ports AdminBookmarkUpdateApiTest::
// testUpdateBookmarkNotFound: an admin update of a missing id answers the 404
// the PHP findOrFail raises inside authorize(), before the policy check.
func TestAdminUpdateBookmarkNotFound(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)
	_, adminToken, _ := setupAdmin(t, client, a, "Admin", "admin@a.test")

	missing := client.Do(apiRequest(http.MethodPatch, "/api/admin/bookmarks/123", tenancytest.HostA, adminToken,
		bookmarkPayload(map[string]any{"user_id": 1})))
	missing.AssertNotFound()
}

// TestAdminUpdateBookmarkForbidden ports AdminBookmarkUpdateApiTest::
// testUpdateBookmarkForbidden: an update by a user without the admin
// permission answers the 403 the PHP Gate answers a denied check with.
func TestAdminUpdateBookmarkForbidden(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)
	_, studentToken, tenantA := setupTenant(t, client, a, "Alice", "alice@a.test")
	withoutPermission := newToken(t, client, tenantA, "Mallory", "mallory@a.test")
	owner := createUserWithNames(t, client, tenantA, "Owner", "owner@a.test")
	bookmark := seedBookmark(t, client, tenantA, owner, strPtr("a note"), "topic", 7)

	path := "/api/admin/bookmarks/" + strconv.FormatInt(bookmark.ID, 10)

	studentDenied := client.Do(apiRequest(http.MethodPatch, path, tenancytest.HostA, studentToken, bookmarkPayload(map[string]any{"user_id": owner.ID})))
	studentDenied.AssertForbidden()
	studentDenied.AssertExactJSON(map[string]string{"error": "This action is unauthorized."})

	anonymousDenied := client.Do(apiRequest(http.MethodPatch, path, tenancytest.HostA, withoutPermission, bookmarkPayload(map[string]any{"user_id": owner.ID})))
	anonymousDenied.AssertForbidden()
	anonymousDenied.AssertExactJSON(map[string]string{"error": "This action is unauthorized."})
}

// TestAdminUpdateBookmarkUnauthorized ports
// AdminBookmarkUpdateApiTest::testUpdateBookmarkUnauthorized: an update
// without a bearer token gets the 401 the API guard answers.
func TestAdminUpdateBookmarkUnauthorized(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)
	_, _, tenantA := setupAdmin(t, client, a, "Admin", "admin@a.test")
	owner := createUserWithNames(t, client, tenantA, "Owner", "owner@a.test")
	bookmark := seedBookmark(t, client, tenantA, owner, strPtr("a note"), "topic", 7)

	anonymous := client.Do(apiRequest(http.MethodPatch, "/api/admin/bookmarks/"+strconv.FormatInt(bookmark.ID, 10), tenancytest.HostA, "", nil))
	anonymous.AssertUnauthorized()
}

// ---------------------------------------------------------------------------
// AdminBookmarkDeleteApiTest
// ---------------------------------------------------------------------------

// TestAdminDeleteBookmark ports AdminBookmarkDeleteApiTest::testDeleteBookmark:
// an admin holding bookmark_delete deletes a bookmark; the answer carries the
// 200 and the message, leaves the data key out for the null it carries, and
// the row is gone from the database.
func TestAdminDeleteBookmark(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)
	_, adminToken, _ := setupAdmin(t, client, a, "Admin", "admin@a.test")
	owner := createUserWithNames(t, client, a, "Owner", "owner@a.test")
	bookmark := seedBookmark(t, client, a, owner, strPtr("a note"), "topic", 7)

	deleted := client.Do(apiRequest(http.MethodDelete, "/api/admin/bookmarks/"+strconv.FormatInt(bookmark.ID, 10), tenancytest.HostA, adminToken, nil))
	deleted.AssertOK()
	deleted.AssertJSONPath("success", true)
	deleted.AssertJSONPath("message", "Bookmark deleted successfully")
	deleted.AssertJSONMissingPath("data")

	row, err := findBookmark(t, client, a, bookmark.ID)
	if err == nil {
		t.Errorf("the deleted bookmark reads back as %v, want the not-found error", row)
	}
}

// TestAdminDeleteBookmarkNotFound ports AdminBookmarkDeleteApiTest::
// testDeleteBookmarkNotFound: an admin delete of a missing id answers the 404
// the PHP findOrFail raises inside authorize(), before the policy check.
func TestAdminDeleteBookmarkNotFound(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)
	_, adminToken, _ := setupAdmin(t, client, a, "Admin", "admin@a.test")

	missing := client.Do(apiRequest(http.MethodDelete, "/api/admin/bookmarks/123", tenancytest.HostA, adminToken, nil))
	missing.AssertNotFound()
}

// TestAdminDeleteBookmarkNotOwner ports AdminBookmarkDeleteApiTest::
// testDeleteBookmarkNotOwner: the admin delete policy does not check
// ownership, so an admin deletes another user's bookmark and the answer is
// the 200.
func TestAdminDeleteBookmarkNotOwner(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)
	_, adminToken, _ := setupAdmin(t, client, a, "Admin", "admin@a.test")
	owner := createUserWithNames(t, client, a, "Owner", "owner@a.test")
	bookmark := seedBookmark(t, client, a, owner, strPtr("Owner's note"), "topic", 7)

	deleted := client.Do(apiRequest(http.MethodDelete, "/api/admin/bookmarks/"+strconv.FormatInt(bookmark.ID, 10), tenancytest.HostA, adminToken, nil))
	deleted.AssertOK()
	deleted.AssertJSONPath("message", "Bookmark deleted successfully")
}

// TestAdminDeleteBookmarkForbidden ports AdminBookmarkDeleteApiTest::
// testDeleteBookmarkForbidden: a delete by a user without the admin
// permission answers the 403 the PHP Gate answers a denied check with.
func TestAdminDeleteBookmarkForbidden(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)
	_, _, tenantA := setupAdmin(t, client, a, "Admin", "admin@a.test")
	owner := createUserWithNames(t, client, tenantA, "Owner", "owner@a.test")
	bookmark := seedBookmark(t, client, tenantA, owner, strPtr("a note"), "topic", 7)

	withoutPermission := newToken(t, client, tenantA, "Mallory", "mallory@a.test")
	denied := client.Do(apiRequest(http.MethodDelete, "/api/admin/bookmarks/"+strconv.FormatInt(bookmark.ID, 10), tenancytest.HostA, withoutPermission, nil))
	denied.AssertForbidden()
	denied.AssertExactJSON(map[string]string{"error": "This action is unauthorized."})
}

// TestAdminDeleteBookmarkUnauthorized ports
// AdminBookmarkDeleteApiTest::testDeleteBookmarkUnauthorized: a delete
// without a bearer token gets the 401 the API guard answers.
func TestAdminDeleteBookmarkUnauthorized(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)
	_, _, tenantA := setupAdmin(t, client, a, "Admin", "admin@a.test")
	owner := createUserWithNames(t, client, tenantA, "Owner", "owner@a.test")
	bookmark := seedBookmark(t, client, tenantA, owner, strPtr("a note"), "topic", 7)

	anonymous := client.Do(apiRequest(http.MethodDelete, "/api/admin/bookmarks/"+strconv.FormatInt(bookmark.ID, 10), tenancytest.HostA, "", nil))
	anonymous.AssertUnauthorized()
}

// ---------------------------------------------------------------------------
// AdminBookmarkIndexApiTest
// ---------------------------------------------------------------------------

// TestAdminIndexBookmarkFilters ports AdminBookmarkIndexApiTest::
// testIndexBookmarkFilters with its data provider: the six filter cases, each
// asserting the answer's count across all users — the admin list carries every
// bookmark of the tenant (ListAllBookmarks), not just the current user's —
// and the bookmark structure the PHP assertJsonStructure names.
func TestAdminIndexBookmarkFilters(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)
	_, adminToken, _ := setupAdmin(t, client, a, "Admin", "admin@a.test")
	user := createUserWithNames(t, client, a, "Alice", "alice@a.test")
	other := createUserWithNames(t, client, a, "Bob", "bob@a.test")

	// The fixtures carry the shape the PHP data provider builds: rows with
	// and without a value, and with the bookmarkable types and ids the
	// filters select on. The admin list spans every user, so the counts
	// include the other user's row.
	seedBookmark(t, client, a, other, strPtr("someone else's"), `Ulams\Random\Models\Random`, 1)
	seedBookmark(t, client, a, user, nil, `Ulams\Random\Models\Random`, 2)
	seedBookmark(t, client, a, user, nil, `Ulams\Random\Models\Random`, 3)
	seedBookmark(t, client, a, user, nil, `Ulams\Random\Models\Random`, 4)
	seedBookmark(t, client, a, user, strPtr("a value"), `Ulams\Random\Models\Random`, 5)
	seedBookmark(t, client, a, user, strPtr("a value"), `Ulams\Random\Models\Random`, 6)
	seedBookmark(t, client, a, user, strPtr("a value"), `Ulams\Courses\Models\Topic`, 123)
	seedBookmark(t, client, a, user, strPtr("a value"), `Ulams\Courses\Models\Topic`, 456)
	seedBookmark(t, client, a, user, strPtr("a value"), `Ulams\Courses\Models\Topic`, 9)
	seedBookmark(t, client, a, user, strPtr("a value"), `Ulams\Courses\Models\Course`, 10)
	seedBookmark(t, client, a, user, strPtr("a value"), `Ulams\Courses\Models\Course`, 11)

	topicType := url.QueryEscape(`Ulams\Courses\Models\Topic`)

	cases := []struct {
		name  string
		query string
		count int
	}{
		{"has_value=0 selects the null values", "?has_value=0", 3},
		{"has_value=1 selects the values", "?has_value=1", 8},
		{"no filter selects every row", "", 11},
		{"bookmarkable_type selects the topic rows", "?bookmarkable_type=" + topicType, 3},
		{"bookmarkable_type with bookmarkable_id selects one row", "?bookmarkable_type=" + topicType + "&bookmarkable_id=123", 1},
		{"bookmarkable_type with bookmarkable_ids selects the id rows", "?bookmarkable_type=" + topicType + "&bookmarkable_ids[]=123&bookmarkable_ids[]=456", 2},
	}

	for _, c := range cases {
		list := client.Do(apiRequest(http.MethodGet, "/api/admin/bookmarks"+c.query, tenancytest.HostA, adminToken, nil))
		list.AssertOK()
		list.AssertJSONPath("success", true)
		list.AssertJSONPath("message", "Bookmarks fetched successfully")
		list.AssertJSONCount("data", c.count)
	}

	// The full bookmark structure the PHP assertJsonStructure names, on a
	// deterministic single-row filter: the topic bookmark with
	// bookmarkable_id 123 — a value, the owner, a null bookmarkable (the
	// courses contract has no provider in this test, so the topic rendering
	// falls back to null) and the class name behind the stored alias.
	structure := client.Do(apiRequest(http.MethodGet, "/api/admin/bookmarks?bookmarkable_type="+topicType+"&bookmarkable_id=123", tenancytest.HostA, adminToken, nil))
	structure.AssertOK()
	structure.AssertJSONPath("data.0.id", 7)
	structure.AssertJSONPath("data.0.value", "a value")
	structure.AssertJSONPath("data.0.user.id", user.ID)
	structure.AssertJSONPath("data.0.user.first_name", "Alice")
	structure.AssertJSONPath("data.0.user.last_name", "Lastname")
	structure.AssertJSONPath("data.0.bookmarkable", nil)
	structure.AssertJSONPath("data.0.bookmarkable_id", 123)
	structure.AssertJSONPath("data.0.bookmarkable_type", `Ulams\Courses\Models\Topic`)
}

// TestAdminIndexBookmarkFilterByUserId ports
// AdminBookmarkIndexApiTest::testIndexBookmarkFilterByUserId: the admin
// holds bookmark_list and not bookmark_list-own, so the user_id query filter
// applies and the answer carries only that student's rows.
func TestAdminIndexBookmarkFilterByUserId(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)
	_, adminToken, _ := setupAdmin(t, client, a, "Admin", "admin@a.test")
	student := createUserWithNames(t, client, a, "Student", "student@a.test")
	other := createUserWithNames(t, client, a, "Other", "other@a.test")

	for i := range 5 {
		seedBookmark(t, client, a, other, strPtr("Other's "+strconv.Itoa(i)), "topic", int64(i+1))
	}
	for i := range 3 {
		seedBookmark(t, client, a, student, strPtr("Student's "+strconv.Itoa(i)), "topic", int64(i+10))
	}

	list := client.Do(apiRequest(http.MethodGet, "/api/admin/bookmarks?user_id="+strconv.FormatInt(student.ID, 10), tenancytest.HostA, adminToken, nil))
	list.AssertOK()
	list.AssertJSONCount("data", 3)
	list.AssertJSONPath("meta.total", 3)
	list.AssertJSONPath("data.0.user.id", student.ID)
	list.AssertJSONPath("data.1.user.id", student.ID)
	list.AssertJSONPath("data.2.user.id", student.ID)
}

// TestAdminIndexBookmarkPagination ports AdminBookmarkIndexApiTest::
// testIndexBookmarkPagination: per_page limits the page and page walks it;
// meta.total carries the whole count across every user.
func TestAdminIndexBookmarkPagination(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)
	_, adminToken, _ := setupAdmin(t, client, a, "Admin", "admin@a.test")
	owner := createUserWithNames(t, client, a, "Owner", "owner@a.test")

	for i := range 35 {
		seedBookmark(t, client, a, owner, strPtr("a note "+strconv.Itoa(i)), "topic", int64(i+1))
	}

	first := client.Do(apiRequest(http.MethodGet, "/api/admin/bookmarks?per_page=10", tenancytest.HostA, adminToken, nil))
	first.AssertOK()
	first.AssertJSONCount("data", 10)
	first.AssertJSONPath("meta.total", 35)

	fourth := client.Do(apiRequest(http.MethodGet, "/api/admin/bookmarks?per_page=10&page=4", tenancytest.HostA, adminToken, nil))
	fourth.AssertOK()
	fourth.AssertJSONCount("data", 5)
	fourth.AssertJSONPath("meta.total", 35)
}

// TestAdminIndexBookmarkOrder ports AdminBookmarkIndexApiTest::
// testIndexBookmarkOrder with its data provider: the order_by and order query
// parameters order the answer, by id and by value, ascending and descending.
func TestAdminIndexBookmarkOrder(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)
	_, adminToken, _ := setupAdmin(t, client, a, "Admin", "admin@a.test")
	owner := createUserWithNames(t, client, a, "Owner", "owner@a.test")

	values := []string{"aaa", "bbb", "ccc"}
	seeded := make([]int64, 0, len(values))
	for _, value := range values {
		seeded = append(seeded, seedBookmark(t, client, a, owner, strPtr(value), `Ulams\Random\Models\Random`, 7).ID)
	}

	// order_by=id ascending answers the ids in ascending order...
	asc := client.Do(apiRequest(http.MethodGet, "/api/admin/bookmarks?order_by=id&order=asc", tenancytest.HostA, adminToken, nil))
	asc.AssertOK()
	asc.AssertJSONPath("data.0.id", seeded[0])
	asc.AssertJSONPath("data.2.id", seeded[2])

	// ...and descending the reverse.
	desc := client.Do(apiRequest(http.MethodGet, "/api/admin/bookmarks?order_by=id&order=desc", tenancytest.HostA, adminToken, nil))
	desc.AssertOK()
	desc.AssertJSONPath("data.0.id", seeded[2])
	desc.AssertJSONPath("data.2.id", seeded[0])

	// order_by=value ascending answers the values in ascending order...
	valueAsc := client.Do(apiRequest(http.MethodGet, "/api/admin/bookmarks?order_by=value&order=asc", tenancytest.HostA, adminToken, nil))
	valueAsc.AssertOK()
	valueAsc.AssertJSONPath("data.0.value", "aaa")
	valueAsc.AssertJSONPath("data.2.value", "ccc")

	// ...and descending the reverse.
	valueDesc := client.Do(apiRequest(http.MethodGet, "/api/admin/bookmarks?order_by=value&order=desc", tenancytest.HostA, adminToken, nil))
	valueDesc.AssertOK()
	valueDesc.AssertJSONPath("data.0.value", "ccc")
	valueDesc.AssertJSONPath("data.2.value", "aaa")
}
