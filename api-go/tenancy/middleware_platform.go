package tenancy

import (
	"context"
	"errors"
	"net/http"
	"os"
	"path/filepath"

	"go.laravel.com/config"
	"go.laravel.com/crypt"
	"go.laravel.com/web"
)

// The platform API (ADR 0078) exists only on the platform, and only when
// TENANCY_PLATFORM_API=true. This file holds the EnsurePlatformApi middleware
// that guards every platform route, and the platform tenant the platform API
// authenticates with.
//
// The PHP middleware (Ulams\Tenancy\Http\Middleware\EnsurePlatformApi) answers
// a JSON 404 before authentication unless `ulams_tenancy.platform_api` is true
// and `TenantContext::isPlatform()`, so a tenant host or a default installation
// does not even reveal that the routes are there. The Go counterpart checks the
// same two conditions: the TENANCY_PLATFORM_API setting the package read at
// registration, and the request's host being one the platform answers on
// (Package.isPlatformHost) — the Go port resolves the platform from the
// request's host, where PHP reads the process's tenant_slug.
//
// Authentication: the PHP platform authenticates with the platform's own
// Passport key pair (storage/oauth-private.key and storage/oauth-public.key,
// the files `php artisan passport:keys` writes and the H5P exporter reads the
// platform public key from). The Go passport package verifies a token against
// the tenant its context carries, so the middleware binds a synthesized
// platform tenant — the platform's key pair read from those files — into the
// request's context before passport.Auth runs. The platform is not a row of
// the tenants table (its slug is reserved), and no database pool is bound: the
// platform requests keep the default connection, the platform database.

// EnsurePlatformApi guards the platform API's routes: a request reaches the
// next middleware only when the platform API is enabled
// (TENANCY_PLATFORM_API) and the request arrived at a platform host. Any
// other request gets the same 404 JSON the PHP middleware answers, before
// authentication. An allowed request carries the platform tenant in its
// context, so passport.Auth verifies the bearer token against the platform's
// Passport public key.
type EnsurePlatformApi struct {
	pkg *Package
}

// platformNotFound is the EnsurePlatformApi 404 body, the PHP middleware's
// JsonResponse array in its key order (success before message); a Go map
// would marshal the keys alphabetically instead.
type platformNotFound struct {
	Success bool   `json:"success"`
	Message string `json:"message"`
}

// Handle answers the 404 unless the platform API is on and the request is on a
// platform host; otherwise it binds the platform tenant and continues.
func (m EnsurePlatformApi) Handle(r *web.Request, next web.Next) *web.Response {
	if !m.pkg.config.PlatformAPI || !m.pkg.isPlatformHost(ResolveHost(r)) {
		return web.JSON(platformNotFound{
			Success: false,
			Message: "Not found.",
		}).WithStatus(http.StatusNotFound)
	}

	tenant, err := platformTenant(r)
	if err != nil {
		return web.Fail(err)
	}

	return next(r.WithContext(context.WithValue(r.Context(), contextKey{}, tenant)))
}

// PlatformContext returns a context carrying the platform tenant: the
// synthesized tenant the platform API authenticates with, built from the
// platform's Passport key pair. Code that runs outside a request — a test
// issuing a platform token, say — binds the platform identity with it; the
// queries it makes run on the default connection, the platform database.
func PlatformContext(ctx context.Context) (context.Context, error) {
	tenant, err := platformTenant(ctx)
	if err != nil {
		return ctx, err
	}

	return context.WithValue(ctx, contextKey{}, tenant), nil
}

// platformTenant builds the platform tenant from the platform's Passport key
// pair, the files under the application's storage directory
// (storage/oauth-private.key and storage/oauth-public.key). A missing file
// leaves the key nil — the platform then answers 401 like a PHP installation
// without Passport keys — while any other read error is returned. The keys are
// read on every call: the platform API is low-traffic and throttled, and the
// files are the operator's to rotate.
func platformTenant(ctx context.Context) (Tenant, error) {
	storage := config.From(ctx).App.StoragePath()

	private, err := os.ReadFile(filepath.Join(storage, "oauth-private.key"))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return Tenant{}, err
	}

	public, err := os.ReadFile(filepath.Join(storage, "oauth-public.key"))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return Tenant{}, err
	}

	tenant := Tenant{
		Slug: "platform",
		Name: "Platform",
	}
	if private != nil {
		tenant.PassportPrivateKey = &crypt.Encrypted[string]{Value: string(private)}
	}
	if public != nil {
		tenant.PassportPublicKey = &crypt.Encrypted[string]{Value: string(public)}
	}

	return tenant, nil
}