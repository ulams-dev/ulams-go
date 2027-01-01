package translations_test

import (
	"context"
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"

	"go.laravel.com/laraveltest"
	"go.laravel.com/model"

	"app/tenancy"
	"app/tenancy/tenancytest"
	"app/tests"
	"app/translations"
)

// The PHP package's admin translation endpoints are exercised over HTTP the
// way api/packages/translations/tests/Api/LanguageLineListApiTest.php and
// LanguageLineShowApiTest.php do: an authenticated user holding the policy's
// permission reaches the list and the show, a user without it is refused,
// and the search, per_page and order query parameters behave the way the
// PHP tests prove.

// setUpLines stores the two language lines the PHP tests' setUp creates:
// the auth.failed and the validation.attributes.last_name lines, both
// private, and returns them.
func setUpLines(t *testing.T, client *laraveltest.Client, tenant tenancy.Tenant) (translations.LanguageLine, translations.LanguageLine) {
	t.Helper()

	auth := createStoredLine(t, client, tenant, "auth", "failed",
		map[string]string{"en": "These credentials do not match our records", "pl": "Błędny login lub hasło"},
		false, time.Now())
	validation := createStoredLine(t, client, tenant, "validation", "attributes.last_name",
		map[string]string{"en": "last name", "pl": "nazwisko"},
		false, time.Now())

	return auth, validation
}

// TestLanguageLineListRequiresAuthenticationAndPermission proves the route
// guard: a request without a bearer token gets the 401 the API guard
// answers, and a user holding neither translation_list nor
// translation_list_readonly gets the 403 the permission middleware answers.
func TestLanguageLineListRequiresAuthenticationAndPermission(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)
	_, _, tenantA := setupTenant(t, client, a, "Alice", "alice@a.test", translations.PermissionList)
	setUpLines(t, client, a)

	// No token: the passport guard answers 401 on the API route.
	anonymous := client.Do(apiRequest(http.MethodGet, "/api/admin/translations", tenancytest.HostA, "", nil))
	anonymous.AssertUnauthorized()

	// A user without either list permission: 403.
	other := newToken(t, client, tenantA, "Mallory", "mallory@a.test")
	denied := client.Do(apiRequest(http.MethodGet, "/api/admin/translations", tenancytest.HostA, other, nil))
	denied.AssertForbidden()
}

// TestAdminCanListLanguageLines is the port of
// testLanguageLineList: an admin holding translation_list reaches the list
// and the answer carries both language lines under the paginated envelope.
func TestAdminCanListLanguageLines(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)
	_, token, _ := setupTenant(t, client, a, "Alice", "alice@a.test", translations.PermissionList)
	auth, validation := setUpLines(t, client, a)

	list := client.Do(apiRequest(http.MethodGet, "/api/admin/translations", tenancytest.HostA, token, nil))
	list.AssertOK()
	list.AssertJSONPath("success", true)
	list.AssertJSONPath("message", "Language lines retrieved successfully")
	list.AssertJSONFragment(map[string]any{"id": auth.ID})
	list.AssertJSONFragment(map[string]any{"id": validation.ID})
	list.AssertJSONPath("meta.current_page", 1)
	list.AssertJSONPath("meta.total", 2)
}

// TestReadonlyUserCanListLanguageLines is the port of
// testLanguageLineListReadonly: the PHP policy's list check allows
// translation_list or translation_list_readonly, so a user holding only
// translation_list_readonly reaches the list too.
func TestReadonlyUserCanListLanguageLines(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)
	_, token, _ := setupTenant(t, client, a, "Tutor", "tutor@a.test", translations.PermissionListReadonly)
	auth, validation := setUpLines(t, client, a)

	list := client.Do(apiRequest(http.MethodGet, "/api/admin/translations", tenancytest.HostA, token, nil))
	list.AssertOK()
	list.AssertJSONFragment(map[string]any{"id": auth.ID})
	list.AssertJSONFragment(map[string]any{"id": validation.ID})
	list.AssertJSONFragment(map[string]any{"current_page": 1})
}

// TestListAllAnswersTheWholeCollection is the port of testLanguageLineList:
// a per_page of zero or less answers the whole collection without the
// paginator's meta, the way the PHP controller answers a Collection.
func TestListAllAnswersTheWholeCollection(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)
	_, token, _ := setupTenant(t, client, a, "Tutor", "tutor@a.test", translations.PermissionListReadonly)
	auth, validation := setUpLines(t, client, a)

	list := client.Do(apiRequest(http.MethodGet, "/api/admin/translations?per_page=-1", tenancytest.HostA, token, nil))
	list.AssertOK()
	list.AssertJSONPath("success", true)
	list.AssertJSONPath("message", "Language lines retrieved successfully")
	list.AssertJSONFragment(map[string]any{"id": auth.ID})
	list.AssertJSONFragment(map[string]any{"id": validation.ID})
	list.AssertJSONMissingPath("meta")
}

// TestListFiltersByGroupAndKey is the port of testLanguageLineListFilter:
// the group and key query parameters narrow the list with exact matches.
func TestListFiltersByGroupAndKey(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)
	_, token, _ := setupTenant(t, client, a, "Alice", "alice@a.test", translations.PermissionList)
	auth, validation := setUpLines(t, client, a)

	byGroup := client.Do(apiRequest(http.MethodGet, "/api/admin/translations?group=validation", tenancytest.HostA, token, nil))
	byGroup.AssertOK()
	byGroup.AssertJSONFragment(map[string]any{"id": validation.ID})
	byGroup.AssertJSONMissing(map[string]any{"id": auth.ID})

	byKey := client.Do(apiRequest(http.MethodGet, "/api/admin/translations?key=failed", tenancytest.HostA, token, nil))
	byKey.AssertOK()
	byKey.AssertJSONFragment(map[string]any{"id": auth.ID})
	byKey.AssertJSONMissing(map[string]any{"id": validation.ID})
}

// TestListFiltersByPublicField is the port of
// testLanguageLineListFilterByPublicField: the public query parameter
// matches the boolean column exactly — "1" the public lines, "0" the rest.
func TestListFiltersByPublicField(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)
	_, token, _ := setupTenant(t, client, a, "Alice", "alice@a.test", translations.PermissionList)
	setUpLines(t, client, a)

	now := time.Now()
	for i := 0; i < 5; i++ {
		createStoredLine(t, client, a, "group", "public."+strconv.Itoa(i), map[string]string{"en": "public"}, true, now)
	}
	for i := 0; i < 8; i++ {
		createStoredLine(t, client, a, "group", "private."+strconv.Itoa(i), map[string]string{"en": "private"}, false, now)
	}

	public := client.Do(apiRequest(http.MethodGet, "/api/admin/translations?public=1", tenancytest.HostA, token, nil))
	public.AssertOK()
	public.AssertJSONCount("data", 5)

	private := client.Do(apiRequest(http.MethodGet, "/api/admin/translations?public=0", tenancytest.HostA, token, nil))
	private.AssertOK()
	private.AssertJSONCount("data", 10)
}

// TestListOrdersByTheGivenColumn is the port of
// testLanguageLineListOrderByPublicField: the order_by and order query
// parameters order the list — desc answers the newest line first, asc the
// oldest.
func TestListOrdersByTheGivenColumn(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)
	_, token, _ := setupTenant(t, client, a, "Alice", "alice@a.test", translations.PermissionList)

	now := time.Now()
	oldest := createStoredLine(t, client, a, "auth", "oldest", map[string]string{"en": "oldest"}, false, now.Add(-48*time.Hour))
	createStoredLine(t, client, a, "auth", "middle", map[string]string{"en": "middle"}, false, now)
	newest := createStoredLine(t, client, a, "auth", "newest", map[string]string{"en": "newest"}, false, now.Add(48*time.Hour))

	desc := client.Do(apiRequest(http.MethodGet, "/api/admin/translations?order_by=created_at&order=desc", tenancytest.HostA, token, nil))
	desc.AssertOK()
	desc.AssertJSONPath("data.0.id", newest.ID)

	asc := client.Do(apiRequest(http.MethodGet, "/api/admin/translations?order_by=created_at&order=asc", tenancytest.HostA, token, nil))
	asc.AssertOK()
	asc.AssertJSONPath("data.0.id", oldest.ID)
}

// TestLanguageLineShowRequiresAuthenticationAndPermission is the port of
// testLanguageLineShowUnauthorized, extended with the permission check: a
// request without a bearer token gets the 401 the API guard answers, and a
// user holding translation_list but not translation_read gets the 403 the
// permission middleware answers (the PHP ReadLanguageLineRequest would
// answer a 404 for a missing id first — see deviations.md).
func TestLanguageLineShowRequiresAuthenticationAndPermission(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)
	_, _, tenantA := setupTenant(t, client, a, "Alice", "alice@a.test", translations.PermissionRead)
	line, _ := setUpLines(t, client, a)

	path := "/api/admin/translations/" + strconv.FormatInt(line.ID, 10)

	// No token: the passport guard answers 401 on the API route.
	anonymous := client.Do(apiRequest(http.MethodGet, path, tenancytest.HostA, "", nil))
	anonymous.AssertUnauthorized()

	// A user without translation_read: 403.
	other := newToken(t, client, tenantA, "Mallory", "mallory@a.test")
	denied := client.Do(apiRequest(http.MethodGet, path, tenancytest.HostA, other, nil))
	denied.AssertForbidden()
}

// TestAdminCanShowALanguageLine is the port of testLanguageLineShow: an
// admin holding translation_read reaches the show, and the answer carries
// the language line's fields under the envelope (the PHP test compares the
// model's attributes, skipping the timestamps).
func TestAdminCanShowALanguageLine(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)
	_, token, _ := setupTenant(t, client, a, "Alice", "alice@a.test", translations.PermissionRead)
	line, _ := setUpLines(t, client, a)

	show := client.Do(apiRequest(http.MethodGet, "/api/admin/translations/"+strconv.FormatInt(line.ID, 10), tenancytest.HostA, token, nil))
	show.AssertOK()
	show.AssertJSONPath("success", true)
	show.AssertJSONPath("message", "")
	show.AssertJSONPath("data.id", line.ID)
	show.AssertJSONPath("data.group", line.Group)
	show.AssertJSONPath("data.key", line.Key)
	show.AssertJSONPath("data.text.en", line.Text.V["en"])
	show.AssertJSONPath("data.text.pl", line.Text.V["pl"])
	show.AssertJSONPath("data.public", line.Public)

	// A missing id answers the 404 the PHP findOrFail raises.
	missing := client.Do(apiRequest(http.MethodGet, "/api/admin/translations/999999", tenancytest.HostA, token, nil))
	missing.AssertNotFound()
}

// TestLanguageLineCreateRequiresAuthenticationAndPermission is the port of
// testLanguageLineCreateUnauthorized, extended with the permission check: a
// request without a bearer token gets the 401 the API guard answers, and a
// user holding translation_list but not translation_create gets the 403 the
// permission middleware answers.
func TestLanguageLineCreateRequiresAuthenticationAndPermission(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)
	_, _, tenantA := setupTenant(t, client, a, "Alice", "alice@a.test", translations.PermissionList)

	body := map[string]any{
		"group": "validation",
		"key":   "attributes.last_name",
		"text":  map[string]string{"en": "last name"},
	}

	// No token: the passport guard answers 401 on the API route.
	anonymous := client.Do(apiRequest(http.MethodPost, "/api/admin/translations", tenancytest.HostA, "", body))
	anonymous.AssertUnauthorized()

	// A user without translation_create: 403.
	other := newToken(t, client, tenantA, "Mallory", "mallory@a.test")
	denied := client.Do(apiRequest(http.MethodPost, "/api/admin/translations", tenancytest.HostA, other, body))
	denied.AssertForbidden()
}

// TestLanguageLineCreateValidatesItsInput is the port of
// testLanguageLineCreateRequiredValidation: a create without the group, key
// and text answers the 422 the PHP exception handler renders, with the
// errors keyed by field.
func TestLanguageLineCreateValidatesItsInput(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)
	_, token, _ := setupTenant(t, client, a, "Alice", "alice@a.test", translations.PermissionCreate)

	invalid := client.Do(apiRequest(http.MethodPost, "/api/admin/translations", tenancytest.HostA, token, map[string]any{}))
	invalid.AssertUnprocessable()
	invalid.AssertJSONPathWhere("errors.group", func(messages []string) bool {
		return len(messages) > 0
	})
	invalid.AssertJSONPathWhere("errors.key", func(messages []string) bool {
		return len(messages) > 0
	})
	invalid.AssertJSONPathWhere("errors.text", func(messages []string) bool {
		return len(messages) > 0
	})
}

// TestLanguageLineCreateGroupAndKeyMustBeUnique is the port of
// testLanguageLineCreateGroupAndKeyMustBeUnique, extended with the task's
// second half: a duplicate key in the same group is rejected, the same key
// in a different group is accepted.
func TestLanguageLineCreateGroupAndKeyMustBeUnique(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)
	_, token, _ := setupTenant(t, client, a, "Alice", "alice@a.test", translations.PermissionCreate)
	createStoredLine(t, client, a, "validation", "attributes.last_name",
		map[string]string{"en": "last name", "pl": "nazwisko"}, false, time.Now())

	// The same key in the same group: rejected.
	duplicate := client.Do(apiRequest(http.MethodPost, "/api/admin/translations", tenancytest.HostA, token, map[string]any{
		"group": "validation",
		"key":   "attributes.last_name",
		"text":  map[string]string{"en": "LAST NAME"},
	}))
	duplicate.AssertUnprocessable()
	duplicate.AssertJSONPathWhere("errors.key", func(messages []string) bool {
		return len(messages) > 0
	})

	// The same key in a different group: accepted.
	accepted := client.Do(apiRequest(http.MethodPost, "/api/admin/translations", tenancytest.HostA, token, map[string]any{
		"group": "other",
		"key":   "attributes.last_name",
		"text":  map[string]string{"en": "last name"},
	}))
	accepted.AssertCreated()
}

// TestAdminCanCreateALanguageLine is the port of testLanguageLineCreate: an
// admin holding translation_create creates a language line and the answer
// carries the 201 and the created line under the envelope. The request
// carries no public field, so the created line answers the column's false
// default.
func TestAdminCanCreateALanguageLine(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)
	_, token, _ := setupTenant(t, client, a, "Alice", "alice@a.test", translations.PermissionCreate)

	created := client.Do(apiRequest(http.MethodPost, "/api/admin/translations", tenancytest.HostA, token, map[string]any{
		"group": "validation",
		"key":   "attributes.last_name",
		"text":  map[string]string{"en": "last name", "pl": "nazwisko"},
	}))
	created.AssertCreated()
	created.AssertJSONPath("success", true)
	created.AssertJSONPath("message", "Language line saved successfully")
	created.AssertJSONPath("data.group", "validation")
	created.AssertJSONPath("data.key", "attributes.last_name")
	created.AssertJSONPath("data.text.en", "last name")
	created.AssertJSONPath("data.text.pl", "nazwisko")
	created.AssertJSONPath("data.public", false)
}

// TestLanguageLineUpdateRequiresAuthenticationAndPermission is the port of
// testLanguageLineUpdateUnauthorized, extended with the permission check: a
// request without a bearer token gets the 401 the API guard answers, and a
// user holding translation_list but not translation_update gets the 403 the
// permission middleware answers (the PHP UpdateLanguageLineRequest would
// answer a 404 for a missing id first — see deviations.md).
func TestLanguageLineUpdateRequiresAuthenticationAndPermission(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)
	_, _, tenantA := setupTenant(t, client, a, "Alice", "alice@a.test", translations.PermissionList)
	line, _ := setUpLines(t, client, a)

	path := "/api/admin/translations/" + strconv.FormatInt(line.ID, 10)
	body := map[string]any{"text": map[string]string{"en": "LAST NAME"}}

	// No token: the passport guard answers 401 on the API route.
	anonymous := client.Do(apiRequest(http.MethodPut, path, tenancytest.HostA, "", body))
	anonymous.AssertUnauthorized()

	// A user without translation_update: 403.
	other := newToken(t, client, tenantA, "Mallory", "mallory@a.test")
	denied := client.Do(apiRequest(http.MethodPut, path, tenancytest.HostA, other, body))
	denied.AssertForbidden()
}

// TestAdminCanUpdateALanguageLine is the port of testLanguageLineUpdate: an
// admin holding translation_update updates a language line's text with a PUT
// that carries only the text; the other fields keep their values and the
// answer carries the updated line under the envelope.
func TestAdminCanUpdateALanguageLine(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)
	_, token, _ := setupTenant(t, client, a, "Alice", "alice@a.test", translations.PermissionUpdate)
	_, validation := setUpLines(t, client, a)

	updated := client.Do(apiRequest(http.MethodPut,
		"/api/admin/translations/"+strconv.FormatInt(validation.ID, 10),
		tenancytest.HostA, token,
		map[string]any{"text": map[string]string{"en": "LAST NAME", "pl": "NAZWISKO"}}))
	updated.AssertOK()
	updated.AssertJSONPath("success", true)
	updated.AssertJSONPath("message", "Language line updated successfully")
	updated.AssertJSONPath("data.id", validation.ID)
	updated.AssertJSONPath("data.group", validation.Group)
	updated.AssertJSONPath("data.key", validation.Key)
	updated.AssertJSONPath("data.text.en", "LAST NAME")
	updated.AssertJSONPath("data.text.pl", "NAZWISKO")
	updated.AssertJSONPath("data.public", validation.Public)
}

// TestLanguageLineUpdateKeyUniquenessExcludesTheCurrentRow proves the PHP
// UpdateLanguageLineRequest's unique rule excludes the row being updated: a
// key that duplicates another row of the same group is rejected, and a key
// that duplicates the row's own current value is accepted.
func TestLanguageLineUpdateKeyUniquenessExcludesTheCurrentRow(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)
	_, token, _ := setupTenant(t, client, a, "Alice", "alice@a.test", translations.PermissionUpdate)
	_, validation := setUpLines(t, client, a)
	sibling := createStoredLine(t, client, a, "validation", "attributes.first_name",
		map[string]string{"en": "first name"}, false, time.Now())

	// The validation row's key moved onto the sibling row's key, which the
	// sibling of the same group already holds: rejected. The request carries
	// the group the way the PHP rule reads it from the request input.
	taken := client.Do(apiRequest(http.MethodPut,
		"/api/admin/translations/"+strconv.FormatInt(validation.ID, 10),
		tenancytest.HostA, token,
		map[string]any{"group": validation.Group, "key": sibling.Key}))
	taken.AssertUnprocessable()
	taken.AssertJSONPathWhere("errors.key", func(messages []string) bool {
		return len(messages) > 0
	})

	// The validation row keeps its own key: accepted, the exclusion works.
	own := client.Do(apiRequest(http.MethodPut,
		"/api/admin/translations/"+strconv.FormatInt(validation.ID, 10),
		tenancytest.HostA, token,
		map[string]any{"group": validation.Group, "key": validation.Key}))
	own.AssertOK()
	own.AssertJSONPath("data.key", validation.Key)
}

// TestLanguageLineUpdateOfAMissingIdAnswers404 proves the PHP
// UpdateLanguageLineRequest's findOrFail: a PUT for a missing id answers the
// 404.
func TestLanguageLineUpdateOfAMissingIdAnswers404(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)
	_, token, _ := setupTenant(t, client, a, "Alice", "alice@a.test", translations.PermissionUpdate)

	missing := client.Do(apiRequest(http.MethodPut, "/api/admin/translations/999999", tenancytest.HostA, token,
		map[string]any{"text": map[string]string{"en": "LAST NAME"}}))
	missing.AssertNotFound()
}

// TestLanguageLineDeleteRequiresAuthenticationAndPermission is the port of
// testLanguageLineDeleteUnauthorized, extended with the permission check: a
// request without a bearer token gets the 401 the API guard answers, and a
// user holding translation_list but not translation_delete gets the 403 the
// permission middleware answers (the PHP DeleteLanguageLineRequest would
// answer a 404 for a missing id first — see deviations.md).
func TestLanguageLineDeleteRequiresAuthenticationAndPermission(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)
	_, _, tenantA := setupTenant(t, client, a, "Alice", "alice@a.test", translations.PermissionList)
	line, _ := setUpLines(t, client, a)

	path := "/api/admin/translations/" + strconv.FormatInt(line.ID, 10)

	// No token: the passport guard answers 401 on the API route.
	anonymous := client.Do(apiRequest(http.MethodDelete, path, tenancytest.HostA, "", nil))
	anonymous.AssertUnauthorized()

	// A user without translation_delete: 403.
	other := newToken(t, client, tenantA, "Mallory", "mallory@a.test")
	denied := client.Do(apiRequest(http.MethodDelete, path, tenancytest.HostA, other, nil))
	denied.AssertForbidden()
}

// TestAdminCanDeleteALanguageLine is the port of testLanguageLineDelete: an
// admin holding translation_delete deletes a language line and the answer
// carries the success envelope without a data key; the row is gone from the
// database.
func TestAdminCanDeleteALanguageLine(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)
	_, token, _ := setupTenant(t, client, a, "Alice", "alice@a.test", translations.PermissionDelete)
	line, _ := setUpLines(t, client, a)

	deleted := client.Do(apiRequest(http.MethodDelete,
		"/api/admin/translations/"+strconv.FormatInt(line.ID, 10),
		tenancytest.HostA, token, nil))
	deleted.AssertOK()
	deleted.AssertJSONPath("success", true)
	deleted.AssertJSONPath("message", "Language line deleted successfully")
	deleted.AssertJSONMissingPath("data")

	var count int
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		var err error
		count, err = model.Query[translations.LanguageLine]().WhereEq("id", line.ID).Count(ctx)
		return err
	}); err != nil {
		t.Fatalf("counting the language line after the delete: %v", err)
	}
	if count != 0 {
		t.Errorf("the language line is still in the database: %d rows, want 0", count)
	}
}

// TestLanguageLineDeleteOfAMissingIdAnswers404 is the port of
// testLanguageLineNotFound: a delete of an id that no longer exists answers
// the 404 the PHP findOrFail raises.
func TestLanguageLineDeleteOfAMissingIdAnswers404(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)
	_, token, _ := setupTenant(t, client, a, "Alice", "alice@a.test", translations.PermissionDelete)
	line, _ := setUpLines(t, client, a)

	path := "/api/admin/translations/" + strconv.FormatInt(line.ID, 10)

	// Delete the row first...
	first := client.Do(apiRequest(http.MethodDelete, path, tenancytest.HostA, token, nil))
	first.AssertOK()

	// ...then ask for it again: the 404.
	again := client.Do(apiRequest(http.MethodDelete, path, tenancytest.HostA, token, nil))
	again.AssertNotFound()
}

// The PHP package's retrieve and public list endpoints are exercised over
// HTTP the way api/packages/translations/tests/Api/RetrieveTranslationApiTest.php
// and LanguageLinePublicListApiTest.php do.

// retrieveListEnvelope decodes the compat.OK body around the retrieved
// translations.
type retrieveListEnvelope struct {
	Data []translations.Translation `json:"data"`
}

// setUpPrivateLines stores the five private language lines the PHP public
// list test's setUp creates and returns them.
func setUpPrivateLines(t *testing.T, client *laraveltest.Client, tenant tenancy.Tenant) []translations.LanguageLine {
	t.Helper()

	lines := make([]translations.LanguageLine, 0, 5)
	for i := 0; i < 5; i++ {
		lines = append(lines, createStoredLine(t, client, tenant, "auth", "private."+strconv.Itoa(i),
			map[string]string{"en": "private"}, false, time.Now()))
	}

	return lines
}

// TestRetrieveTranslationUnauthorized is the port of
// testRetrieveTranslationUnauthorized: a request without a bearer token gets
// the 401 the API guard answers on the admin retrieve route.
func TestRetrieveTranslationUnauthorized(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)
	setupTenant(t, client, a, "Alice", "alice@a.test")

	anonymous := client.Do(apiRequest(http.MethodPost, "/api/admin/translations/retrieve", tenancytest.HostA, "",
		map[string]any{"key": "auth.failed"}))
	anonymous.AssertUnauthorized()
}

// TestRetrieveTranslationByFullKey is the port of
// testRetrieveTranslationByFullKey: an authenticated user — the route sits in
// the admin group but carries no permission check — retrieves a full
// translation key, and the answer carries one {key, value} whose value is the
// file translation. The namespace prefix is stripped for the lookup and the
// original key is echoed.
func TestRetrieveTranslationByFullKey(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)
	_, token, _ := setupTenant(t, client, a, "Alice", "alice@a.test")

	useTestLang(t, map[string]map[string]string{
		"en": {
			"permissions.translation_list": "List translations",
		},
	})

	key := "translation::permissions.translation_list"
	retrieve := client.Do(apiRequest(http.MethodPost, "/api/admin/translations/retrieve", tenancytest.HostA, token,
		map[string]any{"key": key}))
	retrieve.AssertOK()
	retrieve.AssertJSONPath("success", true)
	retrieve.AssertJSONPath("message", "Retrieve translation successfully")
	retrieve.AssertJSONCount("data", 1)
	retrieve.AssertJSONFragment(map[string]any{"key": key, "value": "List translations"})
}

// TestRetrieveTranslationsByPartialKey is the port of
// testRetrieveTranslationsByPartialKey: a group key resolves to one {key,
// value} per permission leaf, each Key the full leaf key under the original
// key.
func TestRetrieveTranslationsByPartialKey(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)
	_, token, _ := setupTenant(t, client, a, "Alice", "alice@a.test")

	useTestLang(t, map[string]map[string]string{
		"en": {
			"permissions.translation_list":   "List translations",
			"permissions.translation_create": "Create translations",
			"permissions.translation_read":   "Read translations",
		},
	})

	retrieve := client.Do(apiRequest(http.MethodPost, "/api/admin/translations/retrieve", tenancytest.HostA, token,
		map[string]any{"key": "translation::permissions"}))
	retrieve.AssertOK()
	retrieve.AssertJSONCount("data", 3)

	// Every item carries the full leaf key under the original key.
	body := retrieve.JSON[retrieveListEnvelope]()
	for _, item := range body.Data {
		if !strings.HasPrefix(item.Key, "translation::permissions.") {
			t.Errorf("the retrieved item's key %q does not start with the original key", item.Key)
		}
	}

	retrieve.AssertJSONFragment(map[string]any{"key": "translation::permissions.translation_list", "value": "List translations"})
	retrieve.AssertJSONFragment(map[string]any{"key": "translation::permissions.translation_create", "value": "Create translations"})
	retrieve.AssertJSONFragment(map[string]any{"key": "translation::permissions.translation_read", "value": "Read translations"})
}

// TestPublicListReturnsOnlyPublicLines is the port of
// testGetOnlyPublicLanguageTranslationList: the public list answers only the
// public lines, each under the LanguageLineResource shape {id, group, key,
// text} without the public flag and the timestamps.
func TestPublicListReturnsOnlyPublicLines(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)
	setupTenant(t, client, a, "Alice", "alice@a.test")
	private := setUpPrivateLines(t, client, a)

	public := make([]translations.LanguageLine, 0, 10)
	for i := 0; i < 10; i++ {
		public = append(public, createStoredLine(t, client, a, "auth", "public."+strconv.Itoa(i),
			map[string]string{"en": "public"}, true, time.Now()))
	}

	list := client.Do(apiRequest(http.MethodGet, "/api/translations", tenancytest.HostA, "", nil))
	list.AssertOK()
	list.AssertJSONPath("success", true)
	list.AssertJSONPath("message", "Language lines retrieved successfully")
	list.AssertJSONCount("data", 10)

	// The public item shape: id, group, key and text.
	list.AssertJSONStructure(map[string]any{
		"data": map[string]any{"*": []any{"id", "group", "key", "text"}},
	})

	// The public flag and the timestamps are dropped, unlike the admin
	// resource.
	list.AssertJSONMissingPath("data.0.public")
	list.AssertJSONMissingPath("data.0.created_at")
	list.AssertJSONMissingPath("data.0.updated_at")

	// Every public id is present, no private id is.
	for _, line := range public {
		list.AssertJSONFragment(map[string]any{"id": line.ID})
	}
	for _, line := range private {
		list.AssertJSONMissing(map[string]any{"id": line.ID})
	}
}

// TestPublicListEmptyWhenNone is the port of
// testGetEmptyPublicLanguageTranslationList: with only private lines, the
// public list answers an empty data array.
func TestPublicListEmptyWhenNone(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)
	setupTenant(t, client, a, "Alice", "alice@a.test")
	setUpPrivateLines(t, client, a)

	list := client.Do(apiRequest(http.MethodGet, "/api/translations", tenancytest.HostA, "", nil))
	list.AssertOK()
	list.AssertJSONCount("data", 0)
}

// TestPublicListPublicParamCannotWiden is the port of
// testShouldNotFilterByPublic: the criteria always force public = true, so a
// public query parameter cannot widen the list — with only private lines,
// public=false still answers nothing.
func TestPublicListPublicParamCannotWiden(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)
	setupTenant(t, client, a, "Alice", "alice@a.test")
	setUpPrivateLines(t, client, a)

	list := client.Do(apiRequest(http.MethodGet, "/api/translations?public=false", tenancytest.HostA, "", nil))
	list.AssertOK()
	list.AssertJSONCount("data", 0)
}

// TestPublicListFilterByGroup is the port of
// testFilterByGroupPublicLanguageTranslationList: the group[] filter narrows
// the public list to the group's lines.
func TestPublicListFilterByGroup(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)
	setupTenant(t, client, a, "Alice", "alice@a.test")
	setUpPrivateLines(t, client, a)

	line := createStoredLine(t, client, a, "group123", "some.key", map[string]string{"en": "value"}, true, time.Now())

	list := client.Do(apiRequest(http.MethodGet, "/api/translations?group[]=group123", tenancytest.HostA, "", nil))
	list.AssertOK()
	list.AssertJSONCount("data", 1)
	list.AssertJSONPath("data.0.id", line.ID)
	list.AssertJSONPath("data.0.group", "group123")
}

// TestPublicListFilterByKey is the port of
// testFilterByKeyPublicLanguageTranslationList: the key[] filter narrows the
// public list to the key's lines.
func TestPublicListFilterByKey(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)
	setupTenant(t, client, a, "Alice", "alice@a.test")
	setUpPrivateLines(t, client, a)

	line := createStoredLine(t, client, a, "auth", "key123", map[string]string{"en": "value"}, true, time.Now())

	list := client.Do(apiRequest(http.MethodGet, "/api/translations?key[]=key123", tenancytest.HostA, "", nil))
	list.AssertOK()
	list.AssertJSONCount("data", 1)
	list.AssertJSONPath("data.0.id", line.ID)
	list.AssertJSONPath("data.0.key", "key123")
}

// TestPublicListFilterByMultipleKeys is the port of
// testFilterByMultipleKeyPublicLanguageTranslationList: several key[] values
// filter the public list to the union of the keys.
func TestPublicListFilterByMultipleKeys(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)
	setupTenant(t, client, a, "Alice", "alice@a.test")
	setUpPrivateLines(t, client, a)

	k1 := createStoredLine(t, client, a, "auth", "k1", map[string]string{"en": "one"}, true, time.Now())
	k2 := createStoredLine(t, client, a, "auth", "k2", map[string]string{"en": "two"}, true, time.Now())

	list := client.Do(apiRequest(http.MethodGet, "/api/translations?key[]=k1&key[]=k2", tenancytest.HostA, "", nil))
	list.AssertOK()
	list.AssertJSONCount("data", 2)
	list.AssertJSONFragment(map[string]any{"id": k1.ID, "key": "k1"})
	list.AssertJSONFragment(map[string]any{"id": k2.ID, "key": "k2"})
}

// TestPublicListFilterByKeyOnly is the port of
// testFilterByKeyOnlyPublicLanguageTranslationList: the key[] filter answers
// the public line only — the private line stays out.
func TestPublicListFilterByKeyOnly(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)
	setupTenant(t, client, a, "Alice", "alice@a.test")
	setUpPrivateLines(t, client, a)

	k1 := createStoredLine(t, client, a, "auth", "k1", map[string]string{"en": "one"}, true, time.Now())
	k2 := createStoredLine(t, client, a, "auth", "k2", map[string]string{"en": "two"}, false, time.Now())

	list := client.Do(apiRequest(http.MethodGet, "/api/translations?key[]=k1", tenancytest.HostA, "", nil))
	list.AssertOK()
	list.AssertJSONCount("data", 1)
	list.AssertJSONPath("data.0.id", k1.ID)
	list.AssertJSONPath("data.0.key", "k1")
	list.AssertJSONMissing(map[string]any{"id": k2.ID})
}
