package tenancy

import (
	"context"
	"net/http"
	"slices"
	"time"

	"go.laravel.com/db"
	"go.laravel.com/model"
	"go.laravel.com/web"

	"app/compat"
)

// The platform tenant API's read endpoints (ADR 0078), the Go counterpart of
// Ulams\Tenancy\Http\Controllers\PlatformTenantController's index, show and
// derived methods. The handlers answer the sendResponse envelope
// ({"success": true, "message": ..., "data": ...}) through compat, with the
// messages the PHP __() calls carry ("Tenants", "Tenant", "Derived tenants";
// no language file holds those keys, so PHP answers the keys themselves).
//
// The tenant JSON is the PHP TenantResource's shape: the tenant's fields
// without the secrets — no database password, app key, Passport keys or
// storage credentials — and of the env overrides only the names of the keys
// (env_override_keys). The port has no resource layer, so the handler shapes
// the response struct.

// tenantURLs is the TenantResource's urls object: the tenant's three origins.
type tenantURLs struct {
	API   string `json:"api"`
	Front string `json:"front"`
	Admin string `json:"admin"`
}

// tenantResponse is one tenant as the platform API shows it, the Go shape of
// the PHP TenantResource. The secret columns (db_password, app_key, the
// Passport keys, the storage credentials, the commerce webhook secret) are not
// fields here, so they never leave the handler.
type tenantResponse struct {
	Slug            string     `json:"slug"`
	Name            string     `json:"name"`
	Theme           *string    `json:"theme"`
	Accent          *string    `json:"accent"`
	Demo            bool       `json:"demo"`
	Status          string     `json:"status"`
	URLs            tenantURLs `json:"urls"`
	Steps           any        `json:"steps"`
	EnvOverrideKeys []string   `json:"env_override_keys"`
	LastError       *string    `json:"last_error"`
	CreatedAt       *string    `json:"created_at"`
	UpdatedAt       *string    `json:"updated_at"`
}

// newTenantResponse shapes one tenant the way the PHP TenantResource does.
func newTenantResponse(ctx context.Context, tenant Tenant) (tenantResponse, error) {
	apiURL, err := tenant.APIURL(ctx)
	if err != nil {
		return tenantResponse{}, err
	}
	frontURL, err := tenant.FrontURL(ctx)
	if err != nil {
		return tenantResponse{}, err
	}
	adminURL, err := tenant.AdminURL(ctx)
	if err != nil {
		return tenantResponse{}, err
	}

	response := tenantResponse{
		Slug:      tenant.Slug,
		Name:      tenant.Name,
		Theme:     tenant.Theme,
		Accent:    tenant.Accent,
		Demo:      tenant.Demo,
		Status:    tenant.Status,
		URLs:      tenantURLs{API: apiURL, Front: frontURL, Admin: adminURL},
		Steps:     map[string]string{},
		LastError: tenant.LastError,
		CreatedAt: iso8601(tenant.CreatedAt),
		UpdatedAt: iso8601(tenant.UpdatedAt),
	}

	// The PHP resource answers (object) ($t->steps ?? []): the steps object,
	// or an empty one when the tenant recorded none.
	if tenant.Steps != nil && tenant.Steps.V != nil {
		response.Steps = tenant.Steps.V
	}

	// The PHP resource answers array_keys of the env overrides, the names of
	// the keys and not their values. A Go map carries no order, so the keys
	// come out sorted (deviations.md).
	response.EnvOverrideKeys = []string{}
	if tenant.EnvOverrides != nil {
		for key := range tenant.EnvOverrides.Value {
			response.EnvOverrideKeys = append(response.EnvOverrideKeys, key)
		}
		slices.Sort(response.EnvOverrideKeys)
	}

	return response, nil
}

// derivedTenantResponse is one entry of the derived endpoint: a tenant created
// from the requested one for a purpose, with the record of who asked. The Go
// shape of the array the PHP derived method maps its active derivations to.
type derivedTenantResponse struct {
	Tenant      string  `json:"tenant"`
	Template    *string `json:"template"`
	Purpose     string  `json:"purpose"`
	Reference   string  `json:"reference"`
	RequestedBy *string `json:"requested_by"`
	CreatedAt   *string `json:"created_at"`
}

// Index lists every tenant, ordered by slug, the PHP
// PlatformTenantController::index. The collection is not paginated: the PHP
// answers the whole collection under the sendResponse envelope.
func Index(r *web.Request) *web.Response {
	tenants, err := model.Query[Tenant]().
		OrderBy("slug").
		Get(r)
	if err != nil {
		return web.Fail(err)
	}

	responses := make([]tenantResponse, 0, len(tenants))
	for _, tenant := range tenants {
		response, err := newTenantResponse(r, tenant)
		if err != nil {
			return web.Fail(err)
		}
		responses = append(responses, response)
	}

	return compat.OK(responses, compat.T(r, "Tenants", nil))
}

// Show answers one tenant, the PHP PlatformTenantController::show. An unknown
// slug answers the 404 the PHP find() throws a NotFoundHttpException for.
func Show(r *web.Request) *web.Response {
	tenant, found, err := findTenantBySlug(r, r.PathValue("slug"))
	if err != nil {
		return web.Fail(err)
	}
	if !found {
		return compat.Error(http.StatusNotFound, "Tenant not found.", nil)
	}

	response, err := newTenantResponse(r, tenant)
	if err != nil {
		return web.Fail(err)
	}

	return compat.OK(response, compat.T(r, "Tenant", nil))
}

// Derived answers the tenants created from the requested one for a purpose —
// the active tenant_derivations rows — with the record of who asked, the PHP
// PlatformTenantController::derived. An unknown slug answers the 404 the PHP
// find() throws.
func Derived(r *web.Request) *web.Response {
	tenant, found, err := findTenantBySlug(r, r.PathValue("slug"))
	if err != nil {
		return web.Fail(err)
	}
	if !found {
		return compat.Error(http.StatusNotFound, "Tenant not found.", nil)
	}

	derivations, err := ActiveDerivationsOf(r, tenant.Slug)
	if err != nil {
		return web.Fail(err)
	}

	items := make([]derivedTenantResponse, 0, len(derivations))
	for _, derivation := range derivations {
		items = append(items, derivedTenantResponse{
			Tenant:      derivation.TenantSlug,
			Template:    derivation.TemplateSlug,
			Purpose:     derivation.Purpose,
			Reference:   derivation.Reference,
			RequestedBy: derivation.RequestedBy,
			CreatedAt:   iso8601(derivation.CreatedAt),
		})
	}

	return compat.OK(items, compat.T(r, "Derived tenants", nil))
}

// findTenantBySlug loads the tenant the slug names, the PHP controller's
// private find(). The second result is false for an unknown slug: the callers
// answer the 404 {"success": false, "message": "Tenant not found."} the PHP
// NotFoundHttpException renders for the request.
func findTenantBySlug(ctx context.Context, slug string) (Tenant, bool, error) {
	tenant, err := model.Query[Tenant]().
		WhereEq("slug", slug).
		First(ctx)
	if err != nil {
		if db.IsNotFound(err) {
			return Tenant{}, false, nil
		}

		return Tenant{}, false, err
	}

	return tenant, true, nil
}

// iso8601 formats t the way the PHP resources' toIso8601String does, or nil
// for the zero time the PHP nullable timestamps answer null for.
func iso8601(t time.Time) *string {
	if t.IsZero() {
		return nil
	}

	formatted := t.Format(time.RFC3339)

	return &formatted
}