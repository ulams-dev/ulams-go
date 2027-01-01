package translations_test

import (
	"net/http"
	"strconv"
	"testing"
	"time"

	"go.laravel.com/laraveltest"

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
