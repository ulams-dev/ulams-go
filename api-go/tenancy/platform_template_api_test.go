package tenancy_test

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"

	"go.laravel.com/model"
	"go.laravel.com/queuetest"

	"app/tenancy"
	"app/tests"
)

// The rest of the PHP PlatformTemplateApiTest
// (api/packages/tenancy/tests/Feature/PlatformTemplateApiTest.php): the
// coverage the handler tasks' feature tests (platform_templates_test.go,
// platform_tenant_write_test.go) leave open — the template routes' 404 when
// the API is off, their login and permission refusal, the tenant created from
// a template for a purpose and its derivation record, and the quota,
// reference and unknown-template refusals. The helpers of
// platform_tenants_test.go, platform_tenant_write_test.go and
// platform_api_test.go set the platform up.

// TestPlatformTemplateApiEveryRouteIs404WhenTheApiIsOff ports the off half
// of the PHP testEveryNewRouteIs404WhenTheApiIsOffOrOnATenantHost: with the
// platform API off, every template route — and the derived route — answers
// the 404, even for the platform administrator, and an unauthenticated caller
// learns nothing either. The tenant-host half is proved by
// TestPlatformTemplateApiAnswers404OnATenantHost.
func TestPlatformTemplateApiEveryRouteIs404WhenTheApiIsOff(t *testing.T) {
	keys := generatePlatformKeys(t)
	// No TENANCY_PLATFORM_API: the default installation leaves the platform
	// API off.
	client := tests.New(t)

	ctx, cancel := context.WithTimeout(client.Context(), 60*time.Second)
	defer cancel()

	_, token := platformUser(ctx, t, client, keys, true)

	for _, call := range []struct {
		method string
		path   string
	}{
		{http.MethodGet, "/api/platform/templates"},
		{http.MethodPost, "/api/platform/templates"},
		{http.MethodGet, "/api/platform/templates/policy-academy"},
		{http.MethodDelete, "/api/platform/templates/policy-academy"},
		{http.MethodGet, "/api/platform/tenants/acme/derived"},
	} {
		var body any
		if call.method == http.MethodPost {
			body = map[string]any{"slug": "policy-academy"}
		}
		platformSend(t, client, call.method, call.path, platformHost, token, body).
			AssertStatus(http.StatusNotFound).
			AssertExactJSON(map[string]any{
				"success": false,
				"message": "Not found.",
			})
	}

	// Not even a 401: unauthenticated callers learn nothing either.
	platformGet(t, client, "/api/platform/templates", platformHost, "").
		AssertStatus(http.StatusNotFound)
}

// TestPlatformTemplateApiNeedsALoginAndThePlatformAdminPermission ports the
// PHP testNeedsALoginAndThePlatformAdminPermission: a request without a token
// answers the 401, and a user without the platform_admin permission is
// refused the template routes and the derived route alike, with nothing
// stored.
func TestPlatformTemplateApiNeedsALoginAndThePlatformAdminPermission(t *testing.T) {
	keys := generatePlatformKeys(t)
	client := newPlatformClient(t, keys)

	ctx, cancel := context.WithTimeout(client.Context(), 60*time.Second)
	defer cancel()

	// Without a login the 401 comes first.
	platformGet(t, client, "/api/platform/templates", platformHost, "").
		AssertStatus(http.StatusUnauthorized)

	// A user without the permission is refused every platform route.
	_, token := platformUser(ctx, t, client, keys, false)

	platformGet(t, client, "/api/platform/templates", platformHost, token).
		AssertStatus(http.StatusForbidden)

	platformSend(t, client, http.MethodPost, "/api/platform/templates", platformHost, token, map[string]any{
		"slug": "policy-academy",
	}).AssertStatus(http.StatusForbidden)

	platformGet(t, client, "/api/platform/tenants/acme/derived", platformHost, token).
		AssertStatus(http.StatusForbidden)

	if count := countTemplates(ctx, t, client); count != 0 {
		t.Errorf("the platform database holds %d templates, want 0", count)
	}
}

// TestPlatformTenantFromATemplateForAPurposeIsRecorded ports the PHP
// testATenantCanBeCreatedFromATemplateForAPurposeAndIsRecorded: a tenant
// created from a template for a purpose carries the template's name and theme
// under the request's accent, the derivation ledger records parent, purpose,
// reference, template, status and requester, the queued job carries the
// template's user count, the operation's input carries the reference, and the
// derived endpoint lists the child.
func TestPlatformTenantFromATemplateForAPurposeIsRecorded(t *testing.T) {
	keys := generatePlatformKeys(t)
	client := newPlatformClient(t, keys)
	queues := queuetest.New(client)

	ctx, cancel := context.WithTimeout(client.Context(), 60*time.Second)
	defer cancel()

	admin, adminToken := platformUser(ctx, t, client, keys, true)

	createPlatformTenant(ctx, t, client, "acme", "acme.localhost", nil, nil)

	// The template the child starts from.
	created := platformSend(t, client, http.MethodPost, "/api/platform/templates", platformHost, adminToken, map[string]any{
		"slug":  "policy-academy",
		"name":  "Policy academy",
		"theme": "coffee",
		"users": 2,
	})
	created.AssertCreated()

	// The derived tenant: the template seeds it, the request overrides the
	// accent, and the derivation records the purpose and the reference.
	res := platformDo(t, client, http.MethodPost, "/api/platform/tenants", platformHost, adminToken, map[string]any{
		"slug":         "acmesales",
		"template":     "policy-academy",
		"accent":       "#112233",
		"derived_from": "acme",
		"purpose":      "policy_department",
		"reference":    "p1:v1",
	})
	res.AssertStatus(http.StatusAccepted)

	// The tenant row: the template's name and theme, the request's accent.
	tenant, err := model.Query[tenancy.Tenant]().WhereEq("slug", "acmesales").First(ctx)
	if err != nil {
		t.Fatalf("reloading the tenant: %v", err)
	}
	if tenant.Name != "Policy academy" {
		t.Errorf("the tenant name is %q, want %q", tenant.Name, "Policy academy")
	}
	if tenant.Theme == nil || *tenant.Theme != "coffee" {
		t.Errorf("the tenant theme is %v, want coffee", tenant.Theme)
	}
	if tenant.Accent == nil || *tenant.Accent != "#112233" {
		t.Errorf("the tenant accent is %v, want #112233", tenant.Accent)
	}

	// The derivation ledger row.
	derivation, err := model.Query[tenancy.TenantDerivation]().First(ctx)
	if err != nil {
		t.Fatalf("reading the derivation: %v", err)
	}
	if derivation.ParentSlug != "acme" || derivation.Purpose != "policy_department" ||
		derivation.Reference != "p1:v1" || derivation.Status != tenancy.DerivationActive {
		t.Errorf("the derivation is %+v", derivation)
	}
	if derivation.TemplateSlug == nil || *derivation.TemplateSlug != "policy-academy" {
		t.Errorf("the derivation template is %v, want policy-academy", derivation.TemplateSlug)
	}
	if admin.Email == nil || derivation.RequestedBy == nil || *derivation.RequestedBy != *admin.Email {
		t.Errorf("the derivation requested_by is %v, want %v", derivation.RequestedBy, admin.Email)
	}

	// The queued job carries the template's user count.
	body := res.JSON[map[string]any]()
	opID, _ := asMap(t, asMap(t, body["data"], "the envelope data")["operation"], "the operation")["id"].(string)
	queues.AssertPushed(func(job queuetest.Job[tenancy.ProvisionTenantJob]) bool {
		return job.Job.OperationID == opID && job.Job.Users == 2
	})

	// The operation's input carries the reference.
	operation, err := model.Query[tenancy.TenantOperation]().WhereEq("id", opID).First(ctx)
	if err != nil {
		t.Fatalf("reloading the operation: %v", err)
	}
	if operation.Input == nil || operation.Input.V["reference"] != "p1:v1" {
		t.Errorf("the operation input is %+v, want reference p1:v1", operation.Input)
	}

	// The derived endpoint lists the child.
	derived := platformGet(t, client, "/api/platform/tenants/acme/derived", platformHost, adminToken)
	derived.AssertOK()

	derivedBody := derived.JSON[map[string]any]()
	items := asList(t, derivedBody["data"], "the derived items")
	if len(items) != 1 {
		t.Fatalf("the derived endpoint answers %d items, want 1", len(items))
	}
	item := asMap(t, items[0], "the derived item")
	if item["tenant"] != "acmesales" || item["reference"] != "p1:v1" {
		t.Errorf("the derived item is %v", item)
	}
	if admin.Email != nil && item["requested_by"] != *admin.Email {
		t.Errorf("the derived item's requested_by is %v, want %v", item["requested_by"], *admin.Email)
	}
}

// TestPlatformDerivedQuotaReferenceAndUnknownTemplateAreRefused ports the PHP
// testTheQuotaTheReferenceAndAnUnknownTemplateAreRefusedBeforeAnythingIsCreated:
// with the per-parent quota at 1, the second derivation is refused with the
// quota message, a reference another tenant holds is refused, the quota
// refuses again even with an unknown template riding along, an unknown
// template without a derivation is a validation 422, and a derivation without
// its purpose and reference is a validation 422 — with nothing created but
// the first child.
func TestPlatformDerivedQuotaReferenceAndUnknownTemplateAreRefused(t *testing.T) {
	keys := generatePlatformKeys(t)
	client := newPlatformClientWithEnv(t, keys, map[string]string{
		"TENANCY_MAX_DERIVED_PER_PARENT": "1",
	})
	queues := queuetest.New(client)

	ctx, cancel := context.WithTimeout(client.Context(), 60*time.Second)
	defer cancel()

	_, token := platformUser(ctx, t, client, keys, true)

	createPlatformTenant(ctx, t, client, "acme", "acme.localhost", nil, nil)

	derived := func(slug, reference string, extra map[string]any) map[string]any {
		body := map[string]any{
			"slug":         slug,
			"derived_from": "acme",
			"purpose":      "policy_department",
			"reference":    reference,
		}
		for name, value := range extra {
			body[name] = value
		}

		return body
	}

	// The first derivation passes, and its provisioning job is pushed.
	first := platformDo(t, client, http.MethodPost, "/api/platform/tenants", platformHost, token, derived("acmesales", "r1", nil))
	first.AssertStatus(http.StatusAccepted)

	firstBody := first.JSON[map[string]any]()
	firstOpID, _ := asMap(t, asMap(t, firstBody["data"], "the envelope data")["operation"], "the operation")["id"].(string)
	queues.AssertPushed(func(job queuetest.Job[tenancy.ProvisionTenantJob]) bool {
		return job.Job.OperationID == firstOpID
	})

	// The quota refuses the second, with the PHP message.
	second := platformDo(t, client, http.MethodPost, "/api/platform/tenants", platformHost, token, derived("acmetwo", "r2", nil))
	second.AssertStatus(http.StatusConflict)

	secondBody := second.JSON[map[string]any]()
	message, _ := secondBody["message"].(string)
	if !strings.Contains(message, "the limit is 1") {
		t.Errorf("the quota message is %q, want it to carry %q", message, "the limit is 1")
	}

	// The reference another tenant holds is refused.
	third := platformDo(t, client, http.MethodPost, "/api/platform/tenants", platformHost, token, derived("acmeother", "r1", nil))
	third.AssertStatus(http.StatusConflict)

	// The quota refuses again, even with an unknown template riding along.
	fourth := platformDo(t, client, http.MethodPost, "/api/platform/tenants", platformHost, token, derived("acmetri", "r3", map[string]any{"template": "nope"}))
	fourth.AssertStatus(http.StatusConflict)

	// An unknown template without a derivation: the prepare refuses it with
	// the 422.
	fifth := platformDo(t, client, http.MethodPost, "/api/platform/tenants", platformHost, token, map[string]any{
		"slug":     "acmefour",
		"template": "nope",
	})
	fifth.AssertStatus(http.StatusUnprocessableEntity)

	// A derivation without its purpose and reference: the validation refuses
	// it with the 422.
	sixth := platformDo(t, client, http.MethodPost, "/api/platform/tenants", platformHost, token, map[string]any{
		"slug":         "acmefive",
		"derived_from": "acme",
	})
	sixth.AssertStatus(http.StatusUnprocessableEntity)

	// Nothing but the first child was created.
	tenants, err := model.Query[tenancy.Tenant]().OrderBy("slug").Get(ctx)
	if err != nil {
		t.Fatalf("reading the tenants: %v", err)
	}
	if len(tenants) != 2 || tenants[0].Slug != "acme" || tenants[1].Slug != "acmesales" {
		var slugs []string
		for _, tenant := range tenants {
			slugs = append(slugs, tenant.Slug)
		}
		t.Errorf("the platform database holds the tenants %v, want [acme acmesales]", slugs)
	}

	count, err := model.Query[tenancy.TenantDerivation]().Count(ctx)
	if err != nil {
		t.Fatalf("counting the derivations: %v", err)
	}
	if count != 1 {
		t.Errorf("the platform database holds %d derivations, want 1", count)
	}
}

// TestPlatformTenantWithDerivedTenantsIsNotDeletedThroughTheApi ports the PHP
// testATenantWithDerivedTenantsIsNotDeletedThroughTheApi end to end: the
// child is created through the API — not registered by hand — and the parent's
// deletion is then refused with the has_derived_tenants conflict naming the
// child, with no delete operation queued. The conflict body itself is proved
// by TestPlatformTenantDestroyRefusesATenantWithDerivedChildren.
func TestPlatformTenantWithDerivedTenantsIsNotDeletedThroughTheApi(t *testing.T) {
	keys := generatePlatformKeys(t)
	client := newPlatformClient(t, keys)
	// The queue fake records the child's provisioning job instead of running
	// it inline, the way the write tests install it.
	queuetest.New(client)

	ctx, cancel := context.WithTimeout(client.Context(), 60*time.Second)
	defer cancel()

	_, token := platformUser(ctx, t, client, keys, true)

	createPlatformTenant(ctx, t, client, "acme", "acme.localhost", nil, nil)

	// The child, created through the API.
	child := platformDo(t, client, http.MethodPost, "/api/platform/tenants", platformHost, token, map[string]any{
		"slug":         "acmesales",
		"derived_from": "acme",
		"purpose":      "policy_department",
		"reference":    "r1",
	})
	child.AssertStatus(http.StatusAccepted)

	// The parent's deletion is refused with the conflict naming the child.
	refused := platformDo(t, client, http.MethodDelete, "/api/platform/tenants/acme", platformHost, token, map[string]any{
		"confirm": "acme",
	})
	refused.AssertStatus(http.StatusConflict)

	refusedBody := refused.JSON[map[string]any]()
	if refusedBody["code"] != "has_derived_tenants" {
		t.Errorf("the conflict code is %v, want has_derived_tenants", refusedBody["code"])
	}
	derivedSlugs := asList(t, asMap(t, refusedBody["data"], "the conflict data")["derived"], "the derived slugs")
	if len(derivedSlugs) != 1 || derivedSlugs[0] != "acmesales" {
		t.Errorf("the derived slugs are %v, want [acmesales]", derivedSlugs)
	}

	// No delete operation was queued.
	deletes, err := model.Query[tenancy.TenantOperation]().WhereEq("kind", tenancy.KindDelete).Count(ctx)
	if err != nil {
		t.Fatalf("counting the delete operations: %v", err)
	}
	if deletes != 0 {
		t.Errorf("the platform database holds %d delete operations, want 0", deletes)
	}
}

