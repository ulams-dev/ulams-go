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
// invisible to tenant b — the list is empty and the line's id answers 404
// on b's host. The two tenants run on separate databases the tenancytest
// helper provisions; the handlers carry no tenancy code, the Identify
// middleware binds the database.
func TestAdminTranslationEndpointsAreInvisibleAcrossTenants(t *testing.T) {
	client := tests.New(t)
	a, b := tenancytest.TwoTenants(t, client)

	_, tokenA, _ := setupTenant(t, client, a, "Alice", "alice@a.test",
		translations.PermissionList, translations.PermissionRead)
	_, tokenB, _ := setupTenant(t, client, b, "Bob", "bob@b.test",
		translations.PermissionList, translations.PermissionRead)

	line := createStoredLine(t, client, a, "auth", "failed",
		map[string]string{"en": "These credentials do not match our records"},
		false, time.Now())

	// The line is visible on tenant a...
	listA := client.Do(apiRequest(http.MethodGet, "/api/admin/translations", tenancytest.HostA, tokenA, nil))
	listA.AssertOK()
	listA.AssertJSONPath("data.0.id", line.ID)
	listA.AssertJSONPath("meta.total", 1)

	// ...and invisible on tenant b: the list is empty...
	listB := client.Do(apiRequest(http.MethodGet, "/api/admin/translations", tenancytest.HostB, tokenB, nil))
	listB.AssertOK()
	listB.AssertJSONPath("meta.total", 0)

	// ...and the line's id answers 404 there.
	missing := client.Do(apiRequest(http.MethodGet, "/api/admin/translations/"+strconv.FormatInt(line.ID, 10), tenancytest.HostB, tokenB, nil))
	missing.AssertNotFound()
}
