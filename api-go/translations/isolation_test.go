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
