package core

// The core HTTP layer's handlers: the packages list (CoreController), the
// health check (HealthCheckController), the CSP report collector and its
// admin list (CspReportController). The base controller envelopes are the
// compat package's (UlamsBaseController → compat.OK/Paginated); the
// LivenessController is the framework's /up, answered by the kernel before
// the handler pipeline (port/packages/core/deviations.md).

import (
	"encoding/json"
	"io"
	"maps"
	"net/http"
	"slices"
	"strings"
	"sync"

	"go.laravel.com/pagination"
	"go.laravel.com/validation"
	"go.laravel.com/validation/rule"
	"go.laravel.com/web"

	"app/compat"
	"app/models"
	"app/permissions"
)

// ---------------------------------------------------------------------------
// The packages registry
// ---------------------------------------------------------------------------

// PackageName and PackageVersion are the composer package name and the
// version the vendored packages/versions.json manifest lists for the core
// package (ulams/core, 1.3.15). The packages endpoint lists them; the Go
// binary has no composer, so each ported package registers its own name and
// version in the registry below instead (deviations.md).
const (
	PackageName    = "ulams/core"
	PackageVersion = "1.3.15"
)

// packageVersions is the registry the packages endpoint enumerates: the Go
// counterpart of composer's InstalledVersions listing plus the vendored
// packages/versions.json manifest. Package.Register records the core
// package's own entry; later ported packages add theirs the same way.
var packageVersions = struct {
	sync.RWMutex
	m map[string]string
}{m: map[string]string{}}

// RegisterPackage records a ported package's composer name and version in
// the registry the packages endpoint enumerates.
func RegisterPackage(name, version string) {
	packageVersions.Lock()
	defer packageVersions.Unlock()

	packageVersions.m[name] = version
}

// PackageVersions answers the registered packages' name → version map, the
// shape CoreController::packages builds with array_reduce.
func PackageVersions() map[string]string {
	packageVersions.RLock()
	defer packageVersions.RUnlock()

	return maps.Clone(packageVersions.m)
}

// ---------------------------------------------------------------------------
// CoreController
// ---------------------------------------------------------------------------

// Packages answers GET /api/core/packages, the way CoreController::packages
// does: the registered ulams packages with their versions, in the
// sendResponse envelope. The Go binary has no composer's installed-package
// listing, so the registry the packages register at boot answers instead
// (deviations.md).
func Packages(r *web.Request) *web.Response {
	return compat.OK(PackageVersions(), "")
}

// ---------------------------------------------------------------------------
// HealthCheckController
// ---------------------------------------------------------------------------

// HealthCheck answers GET /api/core/health-check, the way
// HealthCheckController::healthCheck does: the health data in the
// sendResponse envelope. The route is public — the orchestrator probes it
// without credentials.
func HealthCheck(r *web.Request) *web.Response {
	return compat.OK(GetHealthData(r), "")
}

// ---------------------------------------------------------------------------
// CspReportController
// ---------------------------------------------------------------------------

// cspReportMaxBytes is the body size the collector accepts, the PHP
// CspReportController::MAX_BYTES.
const cspReportMaxBytes = 16 * 1024

// cspReportTypes are the content types the collector accepts, the PHP
// CspReportController::TYPES.
var cspReportTypes = []string{"application/csp-report", "application/reports+json", "application/json"}

// CspReportStore answers POST /api/csp-report, the way
// CspReportController::store does: the content type is checked first (415),
// then the body size (413), then the JSON shape (400 — anything that is not
// an array or an object), and the violations are recorded with a 204. The
// answers carry no body, the PHP response('', N) does.
func CspReportStore(r *web.Request) *web.Response {
	contentType := strings.ToLower(strings.TrimSpace(strings.Split(r.Header.Get("Content-Type"), ";")[0]))
	if !slices.Contains(cspReportTypes, contentType) {
		return web.NoContent().WithStatus(http.StatusUnsupportedMediaType)
	}

	body, err := io.ReadAll(r.Body)
	if err != nil {
		return web.Fail(err)
	}
	if len(body) > cspReportMaxBytes {
		return web.NoContent().WithStatus(http.StatusRequestEntityTooLarge)
	}

	// json_decode(..., true) answers null for garbage and a scalar for a
	// JSON scalar; only an array or an object is a payload.
	var payload any
	if err := json.Unmarshal(body, &payload); err != nil {
		return web.NoContent().WithStatus(http.StatusBadRequest)
	}
	switch payload.(type) {
	case map[string]any, []any:
	default:
		return web.NoContent().WithStatus(http.StatusBadRequest)
	}

	if _, err := RecordCspReports(r, payload); err != nil {
		return web.Fail(err)
	}

	return web.NoContent()
}

// CspReportList is the input CspReportListRequest validates into: the list's
// query parameters. The PHP request validates per_page nullable|integer|
// min:1|max:100; the page parameter the paginator reads carries no rule, the
// way Laravel's paginator reads it without validating it.
type CspReportList struct {
	Page    int  `json:"page"`
	PerPage *int `json:"per_page"`
}

// Rules validates the input the way CspReportListRequest::rules does:
// per_page nullable, an integer between 1 and 100. The rules skip a missing
// or null per_page, the PHP nullable rule does; the service then applies its
// default of 25.
func (f *CspReportList) Rules() validation.Rules {
	return validation.For(f,
		rule.Field(&f.PerPage, rule.Min(1), rule.Max(100)),
	)
}

// CspReportIndex answers GET /api/admin/csp-reports, the way
// CspReportController::index does. The PHP FormRequest's authorize() runs
// before its rules: a user without the admin role answers 403 before the
// per_page validation can answer 422, and the handler keeps that order. The
// answer is the paginator meta envelope with the
// __('CSP reports retrieved successfully') message — the key has no
// translation entry, so the key is the message.
func CspReportIndex(r *web.Request) *web.Response {
	user := models.CurrentUser(r)
	isAdmin, err := permissions.HasRole(r, user, string(UserRoleAdmin))
	if err != nil {
		return web.Fail(err)
	}
	if !isAdmin {
		return web.JSON(map[string]string{"error": "This action is unauthorized."}).
			WithStatus(http.StatusForbidden)
	}

	filters, err := r.Query[CspReportList]()
	if err != nil {
		return web.Fail(err)
	}

	paginator, err := ListCspReports(r, filters.PerPage, pagination.Page{Number: filters.Page})
	if err != nil {
		return web.Fail(err)
	}

	return compat.Paginated(r, paginator, compat.T(r, "CSP reports retrieved successfully", nil))
}

// ---------------------------------------------------------------------------
// The Status resource
// ---------------------------------------------------------------------------

// StatusResource is the Go port of Ulams\Core\Http\Resources\Status
// (api/packages/core/src/Http/Resources/Status.php): the {"status": ...}
// envelope a controller answers a boolean with. The PHP resource calls
// withoutWrapping(), so the answer carries no data key; a handler answers it
// with web.JSON(core.StatusResource{Status: value}).
type StatusResource struct {
	Status bool `json:"status"`
}