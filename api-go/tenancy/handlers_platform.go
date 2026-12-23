package tenancy

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"go.laravel.com/auth"
	"go.laravel.com/db"
	"go.laravel.com/model"
	"go.laravel.com/validation"
	"go.laravel.com/validation/rule"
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

// iso8601Ptr formats a nullable timestamp the way the PHP resources'
// toIso8601String does, or nil for the null the PHP answers.
func iso8601Ptr(t *time.Time) *string {
	if t == nil {
		return nil
	}

	return iso8601(*t)
}

// The write endpoints of the platform tenant API (ADR 0078), the Go
// counterparts of Ulams\Tenancy\Http\Controllers\PlatformTenantController's
// store, env and destroy methods. Creation and deletion are queued: both
// answer the 202 the PHP sendResponse carries with the queued operation
// (TenantOperationResource's shape) and — for the creation — the prepared
// tenant, and dispatch the durable job (ProvisionTenantJob, DeleteTenantJob)
// onto the long_job connection. The env patch applies allow-listed
// inheritable overrides to the tenant.
//
// The 409 conflict bodies are the raw response()->json bodies the PHP
// controller builds by hand — {"success": false, "message": ..., "code": ...,
// "data": ...} — which the compat.Error envelope does not carry (it has no
// code key), so the handlers build them with web.JSON and a struct that keeps
// the PHP key order (deviations.md).

// operationResponse is one tenant operation as the platform API shows it, the
// Go shape of the PHP TenantOperationResource: the id, kind and status, the
// tenant slug under "tenant", the step list, the error, the requesting user
// and the timestamps as ISO 8601 strings or null.
type operationResponse struct {
	ID          string          `json:"id"`
	Kind        string          `json:"kind"`
	Status      string          `json:"status"`
	Tenant      string          `json:"tenant"`
	Steps       []OperationStep `json:"steps"`
	Error       *string         `json:"error"`
	RequestedBy *int64          `json:"requested_by"`
	CreatedAt   *string         `json:"created_at"`
	StartedAt   *string         `json:"started_at"`
	FinishedAt  *string         `json:"finished_at"`
}

// newOperationResponse shapes one operation the way the PHP
// TenantOperationResource does.
func newOperationResponse(operation TenantOperation) operationResponse {
	return operationResponse{
		ID:          operation.ID,
		Kind:        operation.Kind,
		Status:      operation.Status,
		Tenant:      operation.TenantSlug,
		Steps:       operation.steps(),
		Error:       operation.Error,
		RequestedBy: operation.RequestedBy,
		CreatedAt:   iso8601(operation.CreatedAt),
		StartedAt:   iso8601Ptr(operation.StartedAt),
		FinishedAt:  iso8601Ptr(operation.FinishedAt),
	}
}

// operationConflictData is the data object of the operation_in_progress
// conflict body.
type operationConflictData struct {
	Operation operationResponse `json:"operation"`
}

// operationConflict is the raw 409 body the PHP controller's conflict()
// builds when the tenant already has an operation in flight:
// {"success": false, "message": ..., "code": "operation_in_progress",
// "data": {"operation": ...}}. The struct keeps the PHP key order.
type operationConflict struct {
	Success bool                    `json:"success"`
	Message string                  `json:"message"`
	Code    string                  `json:"code"`
	Data    operationConflictData   `json:"data"`
}

// operationConflictResponse answers the operation_in_progress conflict.
func operationConflictResponse(message string, operation TenantOperation) *web.Response {
	body := operationConflict{
		Success: false,
		Message: message,
		Code:    "operation_in_progress",
	}
	body.Data.Operation = newOperationResponse(operation)

	return web.JSON(body).WithStatus(http.StatusConflict)
}

// derivedConflictData is the data object of the has_derived_tenants conflict
// body: the slugs of the tenants created from the requested one.
type derivedConflictData struct {
	Derived []string `json:"derived"`
}

// derivedConflict is the raw 409 body the PHP destroy builds when the tenant
// has tenants created from it: {"success": false, "message": ...,
// "code": "has_derived_tenants", "data": {"derived": [...]}}.
type derivedConflict struct {
	Success bool                `json:"success"`
	Message string              `json:"message"`
	Code    string              `json:"code"`
	Data    derivedConflictData `json:"data"`
}

// activeOperation answers the tenant's newest in-flight operation (queued or
// running), the PHP controller's private activeOperation(), or nil when the
// tenant has none.
func activeOperation(ctx context.Context, slug string) (*TenantOperation, error) {
	operation, err := model.Query[TenantOperation]().
		WhereEq("tenant_slug", slug).
		WhereIn("status", ActiveStatuses).
		OrderByDesc("created_at").
		First(ctx)
	if err != nil {
		if db.IsNotFound(err) {
			return nil, nil
		}

		return nil, err
	}

	return &operation, nil
}

// CreatePlatformTenant is the input Store validates into, the Go counterpart
// of the PHP CreatePlatformTenantRequest. The nullable fields are pointers: a
// nil field is one the request left out.
type CreatePlatformTenant struct {
	Slug        string  `json:"slug"`
	Name        *string `json:"name"`
	Theme       *string `json:"theme"`
	Accent      *string `json:"accent"`
	Users       *int    `json:"users"`
	Demo        *bool   `json:"demo"`
	Template    *string `json:"template"`
	DerivedFrom *string `json:"derived_from"`
	Purpose     *string `json:"purpose"`
	Reference   *string `json:"reference"`
}

// Rules validates the input, the PHP CreatePlatformTenantRequest::rules: the
// slug must be a valid tenant slug, the display name, theme, accent, user
// count, demo flag, template and the derivation fields carry their patterns,
// and the derivation fields come as a trio (required_with).
func (f *CreatePlatformTenant) Rules() validation.Rules {
	return validation.For(f,
		rule.Field(&f.Slug, rule.Required, rule.String, rule.Func(func(_ context.Context, field validation.Field) error {
			if err := AssertValidSlug(field.String()); err != nil {
				return field.Fail(err.Error())
			}

			return nil
		})),
		rule.Field(&f.Name, rule.Max(100), rule.Regex(`^[^<>]*$`)),
		rule.Field(&f.Theme, rule.Regex(`^[A-Za-z0-9_-]{1,40}$`)),
		rule.Field(&f.Accent, rule.Regex(`^#[0-9A-Fa-f]{6}$`)),
		rule.Field(&f.Users, rule.Integer, rule.Min(0), rule.Max(50)),
		rule.Field(&f.Demo, rule.Boolean),
		rule.Field(&f.Template, rule.Regex(`^[a-z][a-z0-9-]{1,38}$`)),
		rule.Field(&f.DerivedFrom, rule.Regex(`^[a-z][a-z0-9]{1,29}$`), requiredWith("purpose", "reference")),
		rule.Field(&f.Purpose, rule.Regex(`^[a-z][a-z0-9_]{1,31}$`), requiredWith("derived_from")),
		rule.Field(&f.Reference, rule.Max(128), requiredWith("derived_from")),
	)
}

// requiredWithRule fails when any of the named fields of the same struct
// holds a value and this field is empty, the PHP required_with rule. It is
// implicit so it runs even when the request leaves the field out — the case
// the rule exists for; a rule.Func would skip a missing field.
type requiredWithRule struct {
	names []string
}

// Implicit reports that the rule runs even when the field is missing, the
// case required_with exists for.
func (r requiredWithRule) Implicit() bool { return true }

// Validate fails when a named field holds a value and this field is empty.
func (r requiredWithRule) Validate(_ context.Context, field validation.Field) error {
	if !field.Empty() {
		return nil
	}

	for _, name := range r.names {
		if other := field.Other(name); !other.Empty() {
			return field.Fail("The :attribute field is required when " + strings.Join(r.names, " or ") + " is present.")
		}
	}

	return nil
}

// requiredWith builds the required_with rule for the named fields.
func requiredWith(names ...string) validation.Rule {
	return requiredWithRule{names: names}
}

// Store creates a tenant and queues its provisioning, the PHP
// PlatformTenantController::store: the 202 carries the queued operation and
// the prepared tenant, and ProvisionTenantJob runs the steps on the long_job
// connection.
func Store(r *web.Request) *web.Response {
	form, err := r.Validate[CreatePlatformTenant]()
	if err != nil {
		return web.Fail(err)
	}

	slug := form.Slug

	// An operation in flight for the tenant refuses the request.
	busy, err := activeOperation(r, slug)
	if err != nil {
		return web.Fail(err)
	}
	if busy != nil {
		return operationConflictResponse("This tenant already has an operation in progress.", *busy)
	}

	// An active tenant with the slug already exists.
	existing, found, err := findTenantBySlug(r, slug)
	if err != nil {
		return web.Fail(err)
	}
	if found && existing.Status == StatusActive {
		return compat.Error(http.StatusConflict, fmt.Sprintf("Tenant '%s' already exists.", slug), nil)
	}

	userID, err := strconv.ParseInt(auth.ID(r), 10, 64)
	if err != nil {
		return web.Fail(err)
	}

	// The derivation ledger row goes in before provisioning starts, so a
	// crash or a retry resumes the same tenant instead of making another.
	var derivation *TenantDerivation
	derivationIsNew := false
	if form.DerivedFrom != nil && *form.DerivedFrom != "" {
		existed, err := model.Query[TenantDerivation]().
			WhereEq("parent_slug", *form.DerivedFrom).
			WhereEq("purpose", *form.Purpose).
			WhereEq("reference", *form.Reference).
			WhereEq("status", DerivationActive).
			Exists(r)
		if err != nil {
			return web.Fail(err)
		}

		created, err := RegisterDerivation(r, slug, *form.DerivedFrom, *form.Purpose, *form.Reference, form.Template, requestedBy(r, userID))
		if err != nil {
			// The PHP answers the register failure with the 409 the
			// sendError carries: the derivation could not be recorded.
			return compat.Error(http.StatusConflict, err.Error(), nil)
		}
		derivation = &created
		derivationIsNew = !existed
	}

	tenant, err := Prepare(r, slug, PrepareOptions{
		Template: form.Template,
		Name:     form.Name,
		Theme:    form.Theme,
		Accent:   form.Accent,
		Demo:     demoOption(form.Demo),
	}, nil)
	if err != nil {
		// The PHP removes the derivation row this request created when the
		// prepare fails after it (wasRecentlyCreated).
		if derivation != nil && derivationIsNew {
			if err := model.Delete(r, derivation); err != nil {
				return web.Fail(err)
			}
		}

		return compat.Error(http.StatusUnprocessableEntity, err.Error(), nil)
	}

	// The demo user count: the request's, or the template's when it names
	// one, or the PHP default 5.
	users := 5
	if form.Users != nil {
		users = *form.Users
	} else if form.Template != nil && *form.Template != "" {
		template, err := model.Query[TenantTemplate]().
			WhereEq("slug", *form.Template).
			First(r)
		if err != nil {
			var notFound *db.NotFoundError
			if !errors.As(err, &notFound) {
				return web.Fail(err)
			}
			// The PHP value('users') ?? 5 answers 5 for a template the
			// lookup does not find; Prepare already refused unknown
			// templates, so this is the not-found path.
		} else {
			users = int(template.Users)
		}
	}

	// The operation's input: the PHP array_filter keeps every value that is
	// not null, so the optional fields join only when the request sent them.
	input := map[string]any{"users": users}
	if form.Template != nil {
		input["template"] = *form.Template
	}
	if form.DerivedFrom != nil {
		input["derived_from"] = *form.DerivedFrom
	}
	if form.Purpose != nil {
		input["purpose"] = *form.Purpose
	}
	if form.Reference != nil {
		input["reference"] = *form.Reference
	}

	operation, err := StartOperation(r, KindCreate, tenant.Slug, Steps, &userID, input)
	if err != nil {
		return web.Fail(err)
	}

	if _, err := DispatchProvisionTenant(r, operation.ID, users); err != nil {
		return web.Fail(err)
	}

	tenantResponse, err := newTenantResponse(r, *tenant)
	if err != nil {
		return web.Fail(err)
	}

	return compat.OK(map[string]any{
		"operation": newOperationResponse(operation),
		"tenant":    tenantResponse,
	}, compat.T(r, "Tenant creation queued", nil)).WithStatus(http.StatusAccepted)
}

// SetPlatformTenantEnv is the input Env validates into, the Go counterpart of
// the PHP SetPlatformTenantEnvRequest: the "set" map of key-value overrides
// and the "unset" list of keys to drop.
type SetPlatformTenantEnv struct {
	Set   map[string]string `json:"set"`
	Unset []string          `json:"unset"`
}

// Rules validates the input, the PHP SetPlatformTenantEnvRequest: at most 20
// entries per field, every set value a non-empty string of at most 500
// characters, every key — of either field — in the inheritable allow-list,
// and at least one of the two fields non-empty.
func (f *SetPlatformTenantEnv) Rules() validation.Rules {
	return validation.For(f,
		rule.Field(&f.Set, rule.Max(20), setEnvRule{}),
		rule.Field(&f.Unset, rule.Max(20), unsetEnvRule{}),
	)
}

// setEnvRule checks the "set" field: the allow-listed keys, the non-empty
// values of at most 500 characters, and the PHP withValidator's refusal of a
// request that sends neither set nor unset. It is implicit so the both-empty
// refusal runs even when the request leaves "set" out.
type setEnvRule struct{}

// Implicit reports that the rule runs even when the request leaves "set" out,
// the way the PHP withValidator hook does.
func (setEnvRule) Implicit() bool { return true }

// Validate checks the set field's keys, values and the both-empty refusal.
func (setEnvRule) Validate(ctx context.Context, field validation.Field) error {
	allowed := InheritableKeys(ctx)

	set, _ := field.Value.(map[string]string)
	unset, _ := field.Other("unset").Value.([]string)

	if len(set) == 0 && len(unset) == 0 {
		return field.Fail("Send `set` (KEY: value) or `unset` (a list of keys).")
	}

	for key, value := range set {
		if !slices.Contains(allowed, strings.ToUpper(strings.TrimSpace(key))) {
			return field.Fail(allowListMessage(allowed))
		}
		if value == "" {
			return field.Fail("The :attribute field is required.")
		}
		if len([]rune(value)) > 500 {
			return field.Fail("The :attribute field may not be greater than 500 characters.")
		}
	}

	return nil
}

// unsetEnvRule checks the "unset" field: every key in the inheritable
// allow-list, the PHP unset.* key rule.
type unsetEnvRule struct{}

// Validate checks the unset field's keys.
func (unsetEnvRule) Validate(ctx context.Context, field validation.Field) error {
	allowed := InheritableKeys(ctx)

	unset, _ := field.Value.([]string)
	for _, key := range unset {
		if strings.TrimSpace(key) == "" {
			return field.Fail("The :attribute field is required.")
		}
		if !slices.Contains(allowed, strings.ToUpper(strings.TrimSpace(key))) {
			return field.Fail(allowListMessage(allowed))
		}
	}

	return nil
}

// allowListMessage is the PHP refusal for a key outside the allow-list.
func allowListMessage(allowed []string) string {
	return "Only these settings can be set per tenant: " + strings.Join(allowed, ", ") + "."
}

// Env applies the tenant-level overrides of the inheritable platform
// settings, the PHP PlatformTenantController::env: the 200 carries the
// refreshed tenant.
func Env(r *web.Request) *web.Response {
	form, err := r.Validate[SetPlatformTenantEnv]()
	if err != nil {
		return web.Fail(err)
	}

	tenant, found, err := findTenantBySlug(r, r.PathValue("slug"))
	if err != nil {
		return web.Fail(err)
	}
	if !found {
		return compat.Error(http.StatusNotFound, "Tenant not found.", nil)
	}

	updated, err := ApplyEnv(r, &tenant, form.Set, form.Unset)
	if err != nil {
		// The PHP answers the applyEnv refusal with the 422 the sendError
		// carries. The validation above refuses the same keys, so this is
		// the safety net.
		return compat.Error(http.StatusUnprocessableEntity, err.Error(), nil)
	}

	// The PHP refreshes the tenant after the applyEnv.
	fresh, err := model.Find[Tenant](r, updated.ID)
	if err != nil {
		return web.Fail(err)
	}

	response, err := newTenantResponse(r, fresh)
	if err != nil {
		return web.Fail(err)
	}

	return compat.OK(response, compat.T(r, "Tenant settings updated", nil))
}

// DeletePlatformTenant is the input Destroy validates into, the Go
// counterpart of the PHP DeletePlatformTenantRequest: the confirm field must
// equal the tenant slug.
type DeletePlatformTenant struct {
	Confirm string `json:"confirm"`
}

// Rules validates the input, the PHP DeletePlatformTenantRequest::rules: the
// confirm field is required and must equal the route's slug, with the PHP's
// custom message.
func (f *DeletePlatformTenant) Rules(r *web.Request) (validation.Rules, error) {
	return validation.For(f,
		rule.Field(&f.Confirm, rule.Required, rule.String,
			rule.Message(rule.In(r.PathValue("slug")), "Send the tenant slug in `confirm` to delete it. This removes its database, files and settings for good.")),
	), nil
}

// Destroy queues the tenant's deletion, the PHP
// PlatformTenantController::destroy: the 202 carries the queued operation and
// DeleteTenantJob runs the lifecycle on the long_job connection. A tenant
// with tenants created from it refuses the deletion with the 409 the PHP
// builds by hand.
func Destroy(r *web.Request) *web.Response {
	if _, err := r.Validate[DeletePlatformTenant](); err != nil {
		return web.Fail(err)
	}

	tenant, found, err := findTenantBySlug(r, r.PathValue("slug"))
	if err != nil {
		return web.Fail(err)
	}
	if !found {
		return compat.Error(http.StatusNotFound, "Tenant not found.", nil)
	}

	busy, err := activeOperation(r, tenant.Slug)
	if err != nil {
		return web.Fail(err)
	}
	if busy != nil {
		return operationConflictResponse("This tenant already has an operation in progress.", *busy)
	}

	children, err := ActiveDerivationsOf(r, tenant.Slug)
	if err != nil {
		return web.Fail(err)
	}
	if len(children) > 0 {
		derived := make([]string, 0, len(children))
		for _, child := range children {
			derived = append(derived, child.TenantSlug)
		}

		body := derivedConflict{
			Success: false,
			Message: fmt.Sprintf("Tenant '%s' has tenants created from it; delete them first.", tenant.Slug),
			Code:    "has_derived_tenants",
		}
		body.Data.Derived = derived

		return web.JSON(body).WithStatus(http.StatusConflict)
	}

	userID, err := strconv.ParseInt(auth.ID(r), 10, 64)
	if err != nil {
		return web.Fail(err)
	}

	operation, err := StartOperation(r, KindDelete, tenant.Slug, DeleteSteps, &userID, nil)
	if err != nil {
		return web.Fail(err)
	}

	if _, err := DispatchDeleteTenant(r, operation.ID); err != nil {
		return web.Fail(err)
	}

	return compat.OK(map[string]any{
		"operation": newOperationResponse(operation),
	}, compat.T(r, "Tenant deletion queued", nil)).WithStatus(http.StatusAccepted)
}

// requestedBy answers the record of who asked for a derivation: the user's
// email when it carries one, the user id otherwise, the PHP
// $request->user()->email ?? $request->user()->getKey(). The tenancy package
// cannot import the models package (the models package imports tenancy), so
// the email is read from the users table the request's connection carries.
func requestedBy(ctx context.Context, userID int64) *string {
	var row struct {
		Email *string `db:"email"`
	}

	if err := db.Table("users").
		WhereEq("id", userID).
		FirstInto(ctx, &row); err == nil && row.Email != nil {
		by := *row.Email

		return &by
	}

	by := strconv.FormatInt(userID, 10)

	return &by
}

// demoOption turns the request's demo flag into the "on"/"off" the PHP
// prepare takes, or nil when the request left it out.
func demoOption(demo *bool) *string {
	if demo == nil {
		return nil
	}

	if *demo {
		on := "on"

		return &on
	}

	off := "off"

	return &off
}