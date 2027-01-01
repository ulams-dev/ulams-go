package translations_test

import (
	"net/http"
	"strconv"
	"testing"
	"time"

	"app/tenancy/tenancytest"
	"app/tests"
	"app/translations"
)

// TestAdminTranslationEndpointsAreInvisibleAcrossTenants is the isolation
// test the admin endpoints get: a language line stored on tenant a is
// invisible to tenant b — the list does not carry it, and updating or
// deleting a's line id on b's host answers 404. The two tenants run on
// separate databases the tenancytest helper provisions; the handlers carry
// no tenancy code, the Identify middleware binds the database.
func TestAdminTranslationEndpointsAreInvisibleAcrossTenants(t *testing.T) {
	client := tests.New(t)
	a, b := tenancytest.TwoTenants(t, client)

	_, tokenA, _ := setupTenant(t, client, a, "Alice", "alice@a.test",
		translations.PermissionList, translations.PermissionRead,
		translations.PermissionUpdate, translations.PermissionDelete)
	_, tokenB, _ := setupTenant(t, client, b, "Bob", "bob@b.test",
		translations.PermissionList, translations.PermissionRead,
		translations.PermissionUpdate, translations.PermissionDelete)

	line := createStoredLine(t, client, a, "auth", "failed",
		map[string]string{"en": "These credentials do not match our records"},
		false, time.Now())

	path := "/api/admin/translations/" + strconv.FormatInt(line.ID, 10)

	// The line is visible on tenant a...
	listA := client.Do(apiRequest(http.MethodGet, "/api/admin/translations", tenancytest.HostA, tokenA, nil))
	listA.AssertOK()
	listA.AssertJSONPath("data.0.id", line.ID)
	listA.AssertJSONPath("meta.total", 1)

	// ...and invisible on tenant b: the list does not carry it...
	listB := client.Do(apiRequest(http.MethodGet, "/api/admin/translations", tenancytest.HostB, tokenB, nil))
	listB.AssertOK()
	listB.AssertJSONPath("meta.total", 0)

	// ...the line's id answers 404 on b's host...
	missing := client.Do(apiRequest(http.MethodGet, path, tenancytest.HostB, tokenB, nil))
	missing.AssertNotFound()

	// ...and updating or deleting a's line id on b's host answers 404.
	update := client.Do(apiRequest(http.MethodPut, path, tenancytest.HostB, tokenB,
		map[string]any{"text": map[string]string{"en": "changed"}}))
	update.AssertNotFound()

	del := client.Do(apiRequest(http.MethodDelete, path, tenancytest.HostB, tokenB, nil))
	del.AssertNotFound()
}

// TestPublicTranslationEndpointsAreInvisibleAcrossTenants extends the
// isolation proof to the public list and the retrieve endpoint: a public line
// stored on tenant a is invisible to tenant b — b's public list does not
// carry it — and a key resolved through the database on tenant a is not found
// on tenant b. The two tenants run on separate databases the tenancytest
// helper provisions; the handlers carry no tenancy code, the Identify
// middleware binds the database.
func TestPublicTranslationEndpointsAreInvisibleAcrossTenants(t *testing.T) {
	client := tests.New(t)
	a, b := tenancytest.TwoTenants(t, client)

	_, tokenA, _ := setupTenant(t, client, a, "Alice", "alice@a.test")
	_, tokenB, _ := setupTenant(t, client, b, "Bob", "bob@b.test")

	// The language files hold neither key, so every resolved value comes
	// from the tenant's database alone.
	useTestLang(t, map[string]map[string]string{"en": {}})

	// A public line and a database-only translation on tenant a.
	createStoredLine(t, client, a, "auth", "only_on_a",
		map[string]string{"en": "only on a"}, true, time.Now())
	createStoredLine(t, client, a, "iso", "secret",
		map[string]string{"en": "a secret"}, true, time.Now())

	// The public list on a carries both lines...
	listA := client.Do(apiRequest(http.MethodGet, "/api/translations", tenancytest.HostA, "", nil))
	listA.AssertOK()
	listA.AssertJSONCount("data", 2)

	// ...and b's public list does not.
	listB := client.Do(apiRequest(http.MethodGet, "/api/translations", tenancytest.HostB, "", nil))
	listB.AssertOK()
	listB.AssertJSONCount("data", 0)

	// The retrieve endpoint resolves the database translation on a...
	retrieveA := client.Do(apiRequest(http.MethodPost, "/api/admin/translations/retrieve", tenancytest.HostA, tokenA,
		map[string]any{"key": "iso.secret"}))
	retrieveA.AssertOK()
	retrieveA.AssertJSONCount("data", 1)
	retrieveA.AssertJSONFragment(map[string]any{"key": "iso.secret", "value": "a secret"})

	// ...and not on b: the key resolves to nothing there, so the answer
	// carries the key itself, the way Laravel's __() answers a missing key
	// and TranslationService::retrieve wraps it in one TranslationDto.
	retrieveB := client.Do(apiRequest(http.MethodPost, "/api/admin/translations/retrieve", tenancytest.HostB, tokenB,
		map[string]any{"key": "iso.secret"}))
	retrieveB.AssertOK()
	retrieveB.AssertJSONCount("data", 1)
	retrieveB.AssertJSONFragment(map[string]any{"key": "iso.secret", "value": "iso.secret"})
}
