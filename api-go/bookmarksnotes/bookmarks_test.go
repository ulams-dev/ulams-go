package bookmarksnotes_test

import (
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"testing"

	"go.laravel.com/db"

	"app/contracts"
	"app/tenancy/tenancytest"
	"app/tests"
)

// The feature tests port the four learner PHPUnit test files of the
// bookmarks_notes package over HTTP:
//
//   - tests/Api/BookmarkCreateApiTest.php (6 test methods)
//   - tests/Api/BookmarkUpdateApiTest.php (8 test methods)
//   - tests/Api/BookmarkDeleteApiTest.php (5 test methods)
//   - tests/Api/BookmarkIndexApiTest.php (5 test methods)
//
// The PHP tests seed the permission seeder and assign the student role; the
// Go setup helpers grant the four -own permissions directly (the task
// names). The tenants run on separate databases the tenancytest helper
// provisions; the handlers carry no tenancy code, the Identify middleware
// binds the database.

// ---------------------------------------------------------------------------
// BookmarkCreateApiTest
// ---------------------------------------------------------------------------

// TestCreateBookmark ports BookmarkCreateApiTest::testCreateBookmark: a
// student holding bookmark_create-own creates a bookmark, the answer
// carries the 201 the PHP sendResponseForResource uses for a created
// resource and the bookmark under data, and the row lands in the database
// with the current user as owner.
func TestCreateBookmark(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)
	user, token, _ := setupTenant(t, client, a, "Alice", "alice@a.test")

	created := client.Do(apiRequest(http.MethodPost, "/api/bookmarks", tenancytest.HostA, token, bookmarkPayload(nil)))
	created.AssertCreated()
	created.AssertJSONPath("success", true)
	created.AssertJSONPath("message", "Bookmark created successfully")
	created.AssertJSONPath("data.value", "a useful lesson")
	created.AssertJSONPath("data.bookmarkable_id", 7)
	created.AssertJSONPath("data.bookmarkable_type", `Ulams\Example\Models\Example`)
	created.AssertJSONPath("data.user.id", user.ID)
	created.AssertJSONPath("data.user.first_name", "Alice")
	created.AssertJSONPath("data.user.last_name", "Lastname")
	created.AssertJSONPath("data.bookmarkable", nil)

	row, err := findBookmark(t, client, a, created.JSON[bookmarkEnvelope]().Data.ID)
	if err != nil {
		t.Fatalf("reading the created bookmark back: %v", err)
	}
	if row.Value == nil || *row.Value != "a useful lesson" {
		t.Errorf("the created row's value = %v, want %q", row.Value, "a useful lesson")
	}
	if row.UserID != user.ID {
		t.Errorf("the created row's user_id = %d, want %d", row.UserID, user.ID)
	}
	if row.BookmarkableID != 7 {
		t.Errorf("the created row's bookmarkable_id = %d, want 7", row.BookmarkableID)
	}
	if row.BookmarkableType != `Ulams\Example\Models\Example` {
		t.Errorf("the created row's bookmarkable_type = %q", row.BookmarkableType)
	}
}

// TestCreateBookmarkNullableValue ports BookmarkCreateApiTest::
// testCreateBookmarkNullableValue: a create carrying a null value answers
// the 201 and stores the row with a null value — the value column is
// nullable, a plain bookmark rather than a note.
func TestCreateBookmarkNullableValue(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)
	user, token, _ := setupTenant(t, client, a, "Alice", "alice@a.test")

	created := client.Do(apiRequest(http.MethodPost, "/api/bookmarks", tenancytest.HostA, token,
		bookmarkPayload(map[string]any{"value": nil})))
	created.AssertCreated()
	created.AssertJSONPath("data.value", nil)

	row, err := findBookmark(t, client, a, created.JSON[bookmarkEnvelope]().Data.ID)
	if err != nil {
		t.Fatalf("reading the created bookmark back: %v", err)
	}
	if row.Value != nil {
		t.Errorf("the created row's value = %v, want null", *row.Value)
	}
	if row.UserID != user.ID {
		t.Errorf("the created row's user_id = %d, want %d", row.UserID, user.ID)
	}
}

// TestCreateBookmarkIgnoresTheSubmittedUserId ports BookmarkCreateApiTest::
// testCreateBookmarkExceptUserId: the submitted user_id is ignored — the
// DTO defaults the owner to the authenticated user, so the row carries the
// current user's id, not the submitted one.
func TestCreateBookmarkIgnoresTheSubmittedUserId(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)
	user, token, _ := setupTenant(t, client, a, "Alice", "alice@a.test")

	created := client.Do(apiRequest(http.MethodPost, "/api/bookmarks", tenancytest.HostA, token,
		bookmarkPayload(map[string]any{"user_id": 123})))
	created.AssertCreated()

	row, err := findBookmark(t, client, a, created.JSON[bookmarkEnvelope]().Data.ID)
	if err != nil {
		t.Fatalf("reading the created bookmark back: %v", err)
	}
	if row.UserID != user.ID {
		t.Errorf("the created row's user_id = %d, want %d (the submitted user_id must be ignored)", row.UserID, user.ID)
	}
}

// TestCreateBookmarkInvalidData ports BookmarkCreateApiTest::
// testCreateBookmarkInvalidData with its data provider: a create carrying
// a non-integer or a null bookmarkable_id, or a non-string or a null
// bookmarkable_type, answers the 422 the PHP exception handler renders for
// a failed validation, with the errors keyed by the offending field.
func TestCreateBookmarkInvalidData(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)
	_, token, _ := setupTenant(t, client, a, "Alice", "alice@a.test")

	cases := []struct {
		key  string
		data map[string]any
	}{
		{"bookmarkable_id", map[string]any{"bookmarkable_id": "String"}},
		{"bookmarkable_id", map[string]any{"bookmarkable_id": nil}},
		{"bookmarkable_type", map[string]any{"bookmarkable_type": 123}},
		{"bookmarkable_type", map[string]any{"bookmarkable_type": nil}},
	}

	for _, c := range cases {
		invalid := client.Do(apiRequest(http.MethodPost, "/api/bookmarks", tenancytest.HostA, token, bookmarkPayload(c.data)))
		invalid.AssertUnprocessable()
		invalid.AssertJSONPathWhere("errors."+c.key, func(messages []string) bool {
			return len(messages) > 0
		})
	}
}

// TestCreateBookmarkForbidden ports BookmarkCreateApiTest::
// testCreateBookmarkForbidden: a user without the permission gets the 403
// the PHP Gate answers a denied check with.
func TestCreateBookmarkForbidden(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)
	_, _, tenantA := setupTenant(t, client, a, "Alice", "alice@a.test")

	other := newToken(t, client, tenantA, "Mallory", "mallory@a.test")
	denied := client.Do(apiRequest(http.MethodPost, "/api/bookmarks", tenancytest.HostA, other, bookmarkPayload(nil)))
	denied.AssertForbidden()
	denied.AssertExactJSON(map[string]string{"error": "This action is unauthorized."})
}

// TestCreateBookmarkUnauthorized ports BookmarkCreateApiTest::
// testCreateBookmarkUnauthorized: a request without a bearer token gets
// the 401 the API guard answers.
func TestCreateBookmarkUnauthorized(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)
	setupTenant(t, client, a, "Alice", "alice@a.test")

	anonymous := client.Do(apiRequest(http.MethodPost, "/api/bookmarks", tenancytest.HostA, "", bookmarkPayload(nil)))
	anonymous.AssertUnauthorized()
}

// ---------------------------------------------------------------------------
// BookmarkUpdateApiTest
// ---------------------------------------------------------------------------

// TestUpdateBookmark ports BookmarkUpdateApiTest::testUpdateBookmark: a
// student updates their own bookmark, the answer carries the updated
// bookmark and the row changes in the database.
func TestUpdateBookmark(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)
	user, token, _ := setupTenant(t, client, a, "Alice", "alice@a.test")
	bookmark := seedBookmark(t, client, a, user, strPtr("an old note"), "topic", 7)

	updated := client.Do(apiRequest(http.MethodPatch, "/api/bookmarks/"+strconv.FormatInt(bookmark.ID, 10), tenancytest.HostA, token, bookmarkPayload(nil)))
	updated.AssertOK()
	updated.AssertJSONPath("success", true)
	updated.AssertJSONPath("message", "Bookmark updated successfully")
	updated.AssertJSONPath("data.value", "a useful lesson")
	updated.AssertJSONPath("data.bookmarkable_id", 7)
	updated.AssertJSONPath("data.bookmarkable_type", `Ulams\Example\Models\Example`)
	updated.AssertJSONPath("data.user.id", user.ID)

	row, err := findBookmark(t, client, a, bookmark.ID)
	if err != nil {
		t.Fatalf("reading the updated bookmark back: %v", err)
	}
	if row.Value == nil || *row.Value != "a useful lesson" {
		t.Errorf("the updated row's value = %v, want %q", row.Value, "a useful lesson")
	}
	if row.UserID != user.ID {
		t.Errorf("the updated row's user_id = %d, want %d", row.UserID, user.ID)
	}
	if row.BookmarkableID != 7 {
		t.Errorf("the updated row's bookmarkable_id = %d, want 7", row.BookmarkableID)
	}
	if row.BookmarkableType != `Ulams\Example\Models\Example` {
		t.Errorf("the updated row's bookmarkable_type = %q", row.BookmarkableType)
	}
}

// TestUpdateBookmarkNullableValue ports BookmarkUpdateApiTest::
// testUpdateBookmarkNullableValue: an update carrying a null value
// answers 200 and stores the row with a null value.
func TestUpdateBookmarkNullableValue(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)
	user, token, _ := setupTenant(t, client, a, "Alice", "alice@a.test")
	bookmark := seedBookmark(t, client, a, user, strPtr("an old note"), "topic", 7)

	updated := client.Do(apiRequest(http.MethodPatch, "/api/bookmarks/"+strconv.FormatInt(bookmark.ID, 10), tenancytest.HostA, token,
		bookmarkPayload(map[string]any{"value": nil})))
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

// TestUpdateBookmarkResetsTheOwner ports BookmarkUpdateApiTest::
// testUpdateBookmarkExceptUser: the update resets user_id to the current
// user — the DTO defaults it to auth()->id() and the request does not
// validate user_id, so the submitted one does not leak into the row.
func TestUpdateBookmarkResetsTheOwner(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)
	user, token, _ := setupTenant(t, client, a, "Alice", "alice@a.test")
	bookmark := seedBookmark(t, client, a, user, strPtr("a note"), "topic", 7)

	updated := client.Do(apiRequest(http.MethodPatch, "/api/bookmarks/"+strconv.FormatInt(bookmark.ID, 10), tenancytest.HostA, token,
		bookmarkPayload(map[string]any{"user_id": 123})))
	updated.AssertOK()

	row, err := findBookmark(t, client, a, bookmark.ID)
	if err != nil {
		t.Fatalf("reading the updated bookmark back: %v", err)
	}
	if row.UserID != user.ID {
		t.Errorf("the updated row's user_id = %d, want %d (the submitted user_id must not leak)", row.UserID, user.ID)
	}
}

// TestUpdateBookmarkInvalidData ports BookmarkUpdateApiTest::
// testUpdateBookmarkInvalidData with its data provider: the same four
// invalid cases as the create answer the 422 with the errors keyed by the
// offending field.
func TestUpdateBookmarkInvalidData(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)
	user, token, _ := setupTenant(t, client, a, "Alice", "alice@a.test")
	bookmark := seedBookmark(t, client, a, user, strPtr("a note"), "topic", 7)

	cases := []struct {
		key  string
		data map[string]any
	}{
		{"bookmarkable_id", map[string]any{"bookmarkable_id": "String"}},
		{"bookmarkable_id", map[string]any{"bookmarkable_id": nil}},
		{"bookmarkable_type", map[string]any{"bookmarkable_type": 123}},
		{"bookmarkable_type", map[string]any{"bookmarkable_type": nil}},
	}

	for _, c := range cases {
		invalid := client.Do(apiRequest(http.MethodPatch, "/api/bookmarks/"+strconv.FormatInt(bookmark.ID, 10), tenancytest.HostA, token, bookmarkPayload(c.data)))
		invalid.AssertUnprocessable()
		invalid.AssertJSONPathWhere("errors."+c.key, func(messages []string) bool {
			return len(messages) > 0
		})
	}
}

// TestUpdateBookmarkNotFound ports BookmarkUpdateApiTest::
// testUpdateBookmarkNotFound: an update of a missing id answers the 404
// the PHP findOrFail raises inside authorize(), before the policy check.
func TestUpdateBookmarkNotFound(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)
	_, token, _ := setupTenant(t, client, a, "Alice", "alice@a.test")

	missing := client.Do(apiRequest(http.MethodPatch, "/api/bookmarks/123", tenancytest.HostA, token, nil))
	missing.AssertNotFound()
}

// TestUpdateBookmarkNotOwner ports BookmarkUpdateApiTest::
// testUpdateBookmarkNotOwner: an update of another student's bookmark
// answers the 403 the PHP policy's isOwner check answers.
func TestUpdateBookmarkNotOwner(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)
	_, token, _ := setupTenant(t, client, a, "Alice", "alice@a.test")
	other := createUserWithNames(t, client, a, "Bob", "bob@a.test")
	bookmark := seedBookmark(t, client, a, other, strPtr("Bob's note"), "topic", 7)

	denied := client.Do(apiRequest(http.MethodPatch, "/api/bookmarks/"+strconv.FormatInt(bookmark.ID, 10), tenancytest.HostA, token, bookmarkPayload(nil)))
	denied.AssertForbidden()
	denied.AssertExactJSON(map[string]string{"error": "This action is unauthorized."})
}

// TestUpdateBookmarkForbidden ports BookmarkUpdateApiTest::
// testUpdateBookmarkForbidden: an update by a user without the permission
// answers the 403 the PHP Gate answers a denied check with.
func TestUpdateBookmarkForbidden(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)
	_, _, tenantA := setupTenant(t, client, a, "Alice", "alice@a.test")
	other := createUserWithNames(t, client, tenantA, "Bob", "bob@a.test")
	bookmark := seedBookmark(t, client, tenantA, other, strPtr("a note"), "topic", 7)

	withoutPermission := newToken(t, client, tenantA, "Mallory", "mallory@a.test")
	denied := client.Do(apiRequest(http.MethodPatch, "/api/bookmarks/"+strconv.FormatInt(bookmark.ID, 10), tenancytest.HostA, withoutPermission, bookmarkPayload(nil)))
	denied.AssertForbidden()
	denied.AssertExactJSON(map[string]string{"error": "This action is unauthorized."})
}

// TestUpdateBookmarkUnauthorized ports BookmarkUpdateApiTest::
// testUpdateBookmarkUnauthorized: an update without a bearer token gets
// the 401 the API guard answers.
func TestUpdateBookmarkUnauthorized(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)
	_, _, tenantA := setupTenant(t, client, a, "Alice", "alice@a.test")
	other := createUserWithNames(t, client, tenantA, "Bob", "bob@a.test")
	bookmark := seedBookmark(t, client, tenantA, other, strPtr("a note"), "topic", 7)

	anonymous := client.Do(apiRequest(http.MethodPatch, "/api/bookmarks/"+strconv.FormatInt(bookmark.ID, 10), tenancytest.HostA, "", nil))
	anonymous.AssertUnauthorized()
}

// ---------------------------------------------------------------------------
// BookmarkDeleteApiTest
// ---------------------------------------------------------------------------

// TestDeleteBookmark ports BookmarkDeleteApiTest::testDeleteBookmark: a
// student deletes their own bookmark; the answer carries the 200 and the
// message, leaves the data key out for the null it carries, and the row is
// gone from the database.
func TestDeleteBookmark(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)
	user, token, _ := setupTenant(t, client, a, "Alice", "alice@a.test")
	bookmark := seedBookmark(t, client, a, user, strPtr("a note"), "topic", 7)

	deleted := client.Do(apiRequest(http.MethodDelete, "/api/bookmarks/"+strconv.FormatInt(bookmark.ID, 10), tenancytest.HostA, token, nil))
	deleted.AssertOK()
	deleted.AssertJSONPath("success", true)
	deleted.AssertJSONPath("message", "Bookmark deleted successfully")
	deleted.AssertJSONMissingPath("data")

	_, err := findBookmark(t, client, a, bookmark.ID)
	var notFound *db.NotFoundError
	if !errors.As(err, &notFound) {
		t.Errorf("the deleted bookmark reads back as %v, want the not-found error", err)
	}
}

// TestDeleteBookmarkNotFound ports BookmarkDeleteApiTest::
// testDeleteBookmarkNotFound: a delete of a missing id answers the 404
// the PHP findOrFail raises inside authorize(), before the policy check.
func TestDeleteBookmarkNotFound(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)
	_, token, _ := setupTenant(t, client, a, "Alice", "alice@a.test")

	missing := client.Do(apiRequest(http.MethodDelete, "/api/bookmarks/123", tenancytest.HostA, token, nil))
	missing.AssertNotFound()
}

// TestDeleteBookmarkNotOwner ports BookmarkDeleteApiTest::
// testDeleteBookmarkNotOwner: a delete of another student's bookmark
// answers the 403 the PHP policy's isOwner check answers.
func TestDeleteBookmarkNotOwner(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)
	_, token, _ := setupTenant(t, client, a, "Alice", "alice@a.test")
	other := createUserWithNames(t, client, a, "Bob", "bob@a.test")
	bookmark := seedBookmark(t, client, a, other, strPtr("Bob's note"), "topic", 7)

	denied := client.Do(apiRequest(http.MethodDelete, "/api/bookmarks/"+strconv.FormatInt(bookmark.ID, 10), tenancytest.HostA, token, nil))
	denied.AssertForbidden()
	denied.AssertExactJSON(map[string]string{"error": "This action is unauthorized."})
}

// TestDeleteBookmarkForbidden ports BookmarkDeleteApiTest::
// testDeleteBookmarkForbidden: a delete by a user without the permission
// answers the 403 the PHP Gate answers a denied check with.
func TestDeleteBookmarkForbidden(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)
	_, _, tenantA := setupTenant(t, client, a, "Alice", "alice@a.test")
	other := createUserWithNames(t, client, tenantA, "Bob", "bob@a.test")
	bookmark := seedBookmark(t, client, tenantA, other, strPtr("a note"), "topic", 7)

	withoutPermission := newToken(t, client, tenantA, "Mallory", "mallory@a.test")
	denied := client.Do(apiRequest(http.MethodDelete, "/api/bookmarks/"+strconv.FormatInt(bookmark.ID, 10), tenancytest.HostA, withoutPermission, nil))
	denied.AssertForbidden()
	denied.AssertExactJSON(map[string]string{"error": "This action is unauthorized."})
}

// TestDeleteBookmarkUnauthorized ports BookmarkDeleteApiTest::
// testDeleteBookmarkUnauthorized: a delete without a bearer token gets
// the 401 the API guard answers.
func TestDeleteBookmarkUnauthorized(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)
	_, _, tenantA := setupTenant(t, client, a, "Alice", "alice@a.test")
	other := createUserWithNames(t, client, tenantA, "Bob", "bob@a.test")
	bookmark := seedBookmark(t, client, tenantA, other, strPtr("a note"), "topic", 7)

	anonymous := client.Do(apiRequest(http.MethodDelete, "/api/bookmarks/"+strconv.FormatInt(bookmark.ID, 10), tenancytest.HostA, "", nil))
	anonymous.AssertUnauthorized()
}

// ---------------------------------------------------------------------------
// BookmarkIndexApiTest
// ---------------------------------------------------------------------------

// TestIndexBookmarkFilters ports BookmarkIndexApiTest::
// testIndexBookmarkFilters with its data provider: the filter cases, each
// asserting the answer's count, and the bookmark structure the PHP
// assertJsonStructure names — id, value, user.{id, first_name, last_name},
// bookmarkable, bookmarkable_id and bookmarkable_type.
func TestIndexBookmarkFilters(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)
	user, token, _ := setupTenant(t, client, a, "Alice", "alice@a.test")
	other := createUserWithNames(t, client, a, "Bob", "bob@a.test")

	// The fixtures carry the shape the PHP data provider builds: rows of
	// the current user and of another user, with and without a value, and
	// with the bookmarkable types and ids the filters select on. The
	// bookmarkable_type of rows 7-9 is the Topic class name, which the
	// service canonicalises to the topic alias on write; the filter
	// canonicalises the same way, so it matches them.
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
		{"has_value=1 selects the values", "?has_value=1", 7},
		{"no filter selects the user's rows", "", 10},
		{"bookmarkable_type selects the topic rows", "?bookmarkable_type=" + topicType, 3},
		{"bookmarkable_type with bookmarkable_id selects one row", "?bookmarkable_type=" + topicType + "&bookmarkable_id=123", 1},
		{"bookmarkable_type with bookmarkable_ids selects the id rows", "?bookmarkable_type=" + topicType + "&bookmarkable_ids[]=123&bookmarkable_ids[]=456", 2},
	}

	for _, c := range cases {
		list := client.Do(apiRequest(http.MethodGet, "/api/bookmarks"+c.query, tenancytest.HostA, token, nil))
		list.AssertOK()
		list.AssertJSONPath("success", true)
		list.AssertJSONPath("message", "Bookmarks fetched successfully")
		list.AssertJSONCount("data", c.count)

		// Every returned row belongs to the current user (the list is
		// scoped by ListUserBookmarks), so the user part of the structure
		// holds for every case.
		list.AssertJSONPath("data.0.user.id", user.ID)
		list.AssertJSONPath("data.0.user.first_name", "Alice")
		list.AssertJSONPath("data.0.user.last_name", "Lastname")
	}

	// The full bookmark structure the PHP assertJsonStructure names, on a
	// deterministic item: the unfiltered list ordered by id ascending
	// answers the row with id 2 first — a null value, a random
	// bookmarkable_type and a null bookmarkable (the courses contract has
	// no provider in this test, so the topic rendering falls back to null).
	structure := client.Do(apiRequest(http.MethodGet, "/api/bookmarks?order_by=id&order=asc", tenancytest.HostA, token, nil))
	structure.AssertOK()
	structure.AssertJSONPath("data.0.id", 2)
	structure.AssertJSONPath("data.0.value", nil)
	structure.AssertJSONPath("data.0.user.id", user.ID)
	structure.AssertJSONPath("data.0.user.first_name", "Alice")
	structure.AssertJSONPath("data.0.user.last_name", "Lastname")
	structure.AssertJSONPath("data.0.bookmarkable", nil)
	structure.AssertJSONPath("data.0.bookmarkable_id", 2)
	structure.AssertJSONPath("data.0.bookmarkable_type", `Ulams\Random\Models\Random`)
}

// TestIndexBookmarkIgnoresTheUserIdFilter ports BookmarkIndexApiTest::
// testIndexBookmarkFiltersSkipUserIdFilter: the user_id query filter is
// ignored for students — their list is already scoped by ListUserBookmarks,
// so the answer carries only the current user's rows.
func TestIndexBookmarkIgnoresTheUserIdFilter(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)
	user, token, _ := setupTenant(t, client, a, "Alice", "alice@a.test")
	other := createUserWithNames(t, client, a, "Bob", "bob@a.test")

	for i := range 5 {
		seedBookmark(t, client, a, user, strPtr("Alice's "+strconv.Itoa(i)), "topic", int64(i+1))
	}
	for i := range 3 {
		seedBookmark(t, client, a, other, strPtr("Bob's "+strconv.Itoa(i)), "topic", int64(i+10))
	}

	list := client.Do(apiRequest(http.MethodGet, "/api/bookmarks?user_id="+strconv.FormatInt(other.ID, 10), tenancytest.HostA, token, nil))
	list.AssertOK()
	list.AssertJSONCount("data", 5)
	list.AssertJSONPath("meta.total", 5)
}

// TestIndexBookmarkRendersATopic ports BookmarkIndexApiTest::
// testIndexBookmarkTopic: a topic bookmark renders the nested topic object
// — id, title, type, lesson_id and course_id — through the courses
// contract. The courses package is not ported yet, so the test supplies the
// fake the way port/CONTRACTS.md describes.
func TestIndexBookmarkRendersATopic(t *testing.T) {
	topicID := int64(42)
	lessonID := int64(7)
	courseID := int64(9)

	client := tests.New(t, withFakeCourses(map[int64]contracts.TopicRef{
		topicID: {
			ID:            topicID,
			Title:         "A topic",
			TopicableType: "h5p",
			LessonID:      &lessonID,
			CourseID:      &courseID,
			CourseTitle:   "A course",
		},
	}))
	a, _ := tenancytest.TwoTenants(t, client)
	user, token, _ := setupTenant(t, client, a, "Alice", "alice@a.test")
	seedBookmark(t, client, a, user, strPtr("a topic bookmark"), `Ulams\Courses\Models\Topic`, topicID)

	list := client.Do(apiRequest(http.MethodGet, "/api/bookmarks", tenancytest.HostA, token, nil))
	list.AssertOK()
	list.AssertJSONCount("data", 1)

	// The nested topic object the PHP TopicResource renders: the type is
	// the topic's topicable_type, the lesson and course ids come from the
	// topic's lesson and its course.
	list.AssertJSONPath("data.0.bookmarkable.id", topicID)
	list.AssertJSONPath("data.0.bookmarkable.title", "A topic")
	list.AssertJSONPath("data.0.bookmarkable.type", "h5p")
	list.AssertJSONPath("data.0.bookmarkable.lesson_id", lessonID)
	list.AssertJSONPath("data.0.bookmarkable.course_id", courseID)
	list.AssertJSONPath("data.0.bookmarkable.course_title", "A course")

	// The bookmarkable_type shows the class name behind the stored alias,
	// the way the PHP MorphType cast resolves it on read.
	list.AssertJSONPath("data.0.bookmarkable_type", `Ulams\Courses\Models\Topic`)
	list.AssertJSONPath("data.0.user.id", user.ID)
}

// TestIndexBookmarkPagination ports BookmarkIndexApiTest::
// testIndexBookmarkPagination: per_page limits the page and page walks it;
// meta.total carries the whole count.
func TestIndexBookmarkPagination(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)
	user, token, _ := setupTenant(t, client, a, "Alice", "alice@a.test")
	other := createUserWithNames(t, client, a, "Bob", "bob@a.test")

	for i := range 10 {
		seedBookmark(t, client, a, other, strPtr("Bob's "+strconv.Itoa(i)), "topic", int64(i+1))
	}
	for i := range 25 {
		seedBookmark(t, client, a, user, strPtr("Alice's "+strconv.Itoa(i)), "topic", int64(i+100))
	}

	first := client.Do(apiRequest(http.MethodGet, "/api/bookmarks?per_page=10", tenancytest.HostA, token, nil))
	first.AssertOK()
	first.AssertJSONCount("data", 10)
	first.AssertJSONPath("meta.total", 25)

	third := client.Do(apiRequest(http.MethodGet, "/api/bookmarks?per_page=10&page=3", tenancytest.HostA, token, nil))
	third.AssertOK()
	third.AssertJSONCount("data", 5)
	third.AssertJSONPath("meta.total", 25)
}

// TestIndexBookmarkOrder ports BookmarkIndexApiTest::testIndexBookmarkOrder
// with its data provider: the order_by and order query parameters order the
// answer, by id and by value, ascending and descending.
func TestIndexBookmarkOrder(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)
	user, token, _ := setupTenant(t, client, a, "Alice", "alice@a.test")

	values := []string{"aaa", "bbb", "ccc"}
	seeded := make([]int64, 0, len(values))
	for _, value := range values {
		seeded = append(seeded, seedBookmark(t, client, a, user, strPtr(value), `Ulams\Random\Models\Random`, 7).ID)
	}

	// order_by=id ascending answers the ids in ascending order...
	asc := client.Do(apiRequest(http.MethodGet, "/api/bookmarks?order_by=id&order=asc", tenancytest.HostA, token, nil))
	asc.AssertOK()
	asc.AssertJSONPath("data.0.id", seeded[0])
	asc.AssertJSONPath("data.2.id", seeded[2])

	// ...and descending the reverse.
	desc := client.Do(apiRequest(http.MethodGet, "/api/bookmarks?order_by=id&order=desc", tenancytest.HostA, token, nil))
	desc.AssertOK()
	desc.AssertJSONPath("data.0.id", seeded[2])
	desc.AssertJSONPath("data.2.id", seeded[0])

	// order_by=value ascending answers the values in ascending order...
	valueAsc := client.Do(apiRequest(http.MethodGet, "/api/bookmarks?order_by=value&order=asc", tenancytest.HostA, token, nil))
	valueAsc.AssertOK()
	valueAsc.AssertJSONPath("data.0.value", "aaa")
	valueAsc.AssertJSONPath("data.2.value", "ccc")

	// ...and descending the reverse.
	valueDesc := client.Do(apiRequest(http.MethodGet, "/api/bookmarks?order_by=value&order=desc", tenancytest.HostA, token, nil))
	valueDesc.AssertOK()
	valueDesc.AssertJSONPath("data.0.value", "ccc")
	valueDesc.AssertJSONPath("data.2.value", "aaa")
}