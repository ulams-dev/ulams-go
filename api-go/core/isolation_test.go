package core_test

// The two-tenant isolation tests the task gives every new endpoint. A
// csp_report stored on tenant a through its collector is invisible to tenant
// b — the admin list is empty there — while it survives on tenant a; and the
// health-check and packages answers are per-tenant: the health check probes
// each tenant's own database and the packages list answers to each tenant's
// own admin. The two tenants run on separate databases the tenancytest helper
// provisions; the handlers carry no tenancy code, the Identify middleware
// binds the database from the host.

import (
	"encoding/json"
	"net/http"
	"testing"

	"app/core"
	"app/tenancy/tenancytest"
	"app/tests"
)

// TestCspReportsAreInvisibleAcrossTenants is the isolation test for the CSP
// report collector and its admin list: a report stored on tenant a is
// invisible to tenant b.
func TestCspReportsAreInvisibleAcrossTenants(t *testing.T) {
	client := tests.New(t)
	a, b := tenancytest.TwoTenants(t, client)

	// Store a report on tenant a through its collector.
	sendCspReport(t, client, tenancytest.HostA, "application/csp-report", legacyReport(nil)).AssertNoContent()

	// Tenant a's admin sees it...
	_, adminA, _ := setupTenant(t, client, a, "AdminA", "admina@a.test", []string{string(core.UserRoleAdmin)})
	listA := client.Do(apiRequest(http.MethodGet, "/api/admin/csp-reports", tenancytest.HostA, adminA, nil))
	listA.AssertOK()
	listA.AssertJSONCount("data", 1)

	// ...and tenant b's admin does not: the list is empty.
	_, adminB, _ := setupTenant(t, client, b, "AdminB", "adminb@b.test", []string{string(core.UserRoleAdmin)})
	listB := client.Do(apiRequest(http.MethodGet, "/api/admin/csp-reports", tenancytest.HostB, adminB, nil))
	listB.AssertOK()
	listB.AssertJSONCount("data", 0)

	// The report survives on tenant a.
	stillThere := client.Do(apiRequest(http.MethodGet, "/api/admin/csp-reports", tenancytest.HostA, adminA, nil))
	stillThere.AssertOK()
	stillThere.AssertJSONCount("data", 1)
}

// TestHealthCheckAndPackagesAnswerPerTenant proves the health-check and the
// packages endpoints answer on each tenant's own host.
func TestHealthCheckAndPackagesAnswerPerTenant(t *testing.T) {
	client := tests.New(t)
	a, b := tenancytest.TwoTenants(t, client)

	// The health check answers on each tenant, probing that tenant's own
	// database.
	for _, host := range []string{tenancytest.HostA, tenancytest.HostB} {
		response := client.Do(apiRequest(http.MethodGet, "/api/core/health-check", host, "", nil))
		response.AssertOK()

		var body healthCheckBody
		if err := json.Unmarshal([]byte(response.Body), &body); err != nil {
			t.Fatalf("decoding the health check on %s: %v", host, err)
		}
		if body.Data.DbStatus != "OK" {
			t.Errorf("db_status on %s = %q, want OK", host, body.Data.DbStatus)
		}
	}

	// The packages list answers to each tenant's own admin.
	_, adminA, _ := setupTenant(t, client, a, "AdminA", "admina@a.test", []string{string(core.UserRoleAdmin)})
	_, adminB, _ := setupTenant(t, client, b, "AdminB", "adminb@b.test", []string{string(core.UserRoleAdmin)})

	for _, tc := range []struct {
		host  string
		token string
	}{
		{tenancytest.HostA, adminA},
		{tenancytest.HostB, adminB},
	} {
		response := client.Do(apiRequest(http.MethodGet, "/api/core/packages", tc.host, tc.token, nil))
		response.AssertOK()

		var body packagesBody
		if err := json.Unmarshal([]byte(response.Body), &body); err != nil {
			t.Fatalf("decoding the packages list on %s: %v", tc.host, err)
		}
		if _, ok := body.Data["ulams/core"]; !ok {
			t.Errorf("the packages list on %s is missing ulams/core: %v", tc.host, body.Data)
		}
	}
}