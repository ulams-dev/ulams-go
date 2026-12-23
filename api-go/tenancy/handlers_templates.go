package tenancy

import (
	"context"
	"net/http"
	"slices"
	"strings"

	"go.laravel.com/model"
	"go.laravel.com/validation"
	"go.laravel.com/validation/rule"
	"go.laravel.com/web"

	"app/compat"
)

// The platform template API (ADR 0141, amendment), the Go counterpart of
// Ulams\Tenancy\Http\Controllers\PlatformTemplateController: the starting
// points of new tenants, managed by platform administrators. The handlers
// answer the sendResponse envelope ({"success": true, "message": ...,
// "data": ...}) through compat, with the messages the PHP __() calls carry
// ("Tenant templates", "Tenant template", "Tenant template created/updated/
// removed"; no language file holds those keys, so PHP answers the keys
// themselves).
//
// The template JSON is the PHP TenantTemplateResource's shape: the template's
// public fields and, of the settings, only the names of the keys — the
// encrypted env_overrides column never leaves the handler (the model's
// json:"-" tag and the response struct both hide it).

// templateResponse is one tenant template as the platform API shows it, the
// Go shape of the PHP TenantTemplateResource. The env_overrides column is
// not a field here, so the encrypted settings never leave the handler; only
// the names of their keys do.
type templateResponse struct {
	Slug            string   `json:"slug"`
	Name            string   `json:"name"`
	Theme           *string  `json:"theme"`
	Accent          *string  `json:"accent"`
	Demo            bool     `json:"demo"`
	Users           int      `json:"users"`
	EnvOverrideKeys []string `json:"env_override_keys"`
	CreatedAt       *string  `json:"created_at"`
	UpdatedAt       *string  `json:"updated_at"`
}

// newTemplateResponse shapes one template the way the PHP
// TenantTemplateResource does. The PHP resource answers array_keys of the
// env overrides, the insertion order of the stored array; a Go map carries
// no order, so the keys come out sorted (deviations.md).
func newTemplateResponse(template TenantTemplate) templateResponse {
	keys := []string{}
	if template.EnvOverrides != nil {
		for key := range template.EnvOverrides.Value {
			keys = append(keys, key)
		}
		slices.Sort(keys)
	}

	return templateResponse{
		Slug:            template.Slug,
		Name:            template.Name,
		Theme:           template.Theme,
		Accent:          template.Accent,
		Demo:            template.Demo,
		Users:           int(template.Users),
		EnvOverrideKeys: keys,
		CreatedAt:       iso8601(template.CreatedAt),
		UpdatedAt:       iso8601(template.UpdatedAt),
	}
}

// TemplatesIndex lists every template, ordered by slug, the PHP
// PlatformTemplateController::index. The collection is not paginated: the
// PHP answers the whole collection under the sendResponse envelope.
func TemplatesIndex(r *web.Request) *web.Response {
	templates, err := model.Query[TenantTemplate]().
		OrderBy("slug").
		Get(r)
	if err != nil {
		return web.Fail(err)
	}

	responses := make([]templateResponse, 0, len(templates))
	for _, template := range templates {
		responses = append(responses, newTemplateResponse(template))
	}

	return compat.OK(responses, compat.T(r, "Tenant templates", nil))
}

// TemplatesShow answers one template, the PHP
// PlatformTemplateController::show. An unknown slug answers the 404 the PHP
// find() throws a NotFoundHttpException for.
func TemplatesShow(r *web.Request) *web.Response {
	template, err := FindTemplate(r, r.PathValue("slug"))
	if err != nil {
		return web.Fail(err)
	}
	if template == nil {
		return compat.Error(http.StatusNotFound, "Tenant template not found.", nil)
	}

	return compat.OK(newTemplateResponse(*template), compat.T(r, "Tenant template", nil))
}

// SavePlatformTemplate is the input Store validates into, the Go counterpart
// of the PHP SavePlatformTemplateRequest. The nullable fields are pointers:
// a nil field is one the request left out.
type SavePlatformTemplate struct {
	Slug   string            `json:"slug"`
	Name   *string           `json:"name"`
	Theme  *string           `json:"theme"`
	Accent *string           `json:"accent"`
	Demo   *bool             `json:"demo"`
	Users  *int              `json:"users"`
	Env    map[string]string `json:"env"`
}

// Rules validates the input, the PHP SavePlatformTemplateRequest::rules: the
// slug must match the template slug pattern, the display name, theme, accent,
// demo flag and user count carry their patterns and bounds, and the settings
// are allow-listed KEY=value pairs with non-empty values.
func (f *SavePlatformTemplate) Rules() validation.Rules {
	return validation.For(f,
		rule.Field(&f.Slug, rule.Required, rule.String, rule.Regex(TemplateSlugPattern.String())),
		rule.Field(&f.Name, rule.Max(100), rule.Regex(`^[^<>]*$`)),
		rule.Field(&f.Theme, rule.Regex(`^[A-Za-z0-9_-]{1,40}$`)),
		rule.Field(&f.Accent, rule.Regex(`^#[0-9A-Fa-f]{6}$`)),
		rule.Field(&f.Demo, rule.Boolean),
		rule.Field(&f.Users, rule.Integer, rule.Min(0), rule.Max(50)),
		rule.Field(&f.Env, templateEnvRule{}),
	)
}

// templateEnvRule checks the "env" field the way the PHP FormRequest's
// closure does: every key, upper-cased, must be in the inheritable
// allow-list and every value must be a non-empty string. It is not implicit,
// so a request that leaves the field out passes, the PHP nullable rule.
type templateEnvRule struct{}

// Validate checks the env field's keys and values.
func (templateEnvRule) Validate(ctx context.Context, field validation.Field) error {
	allowed := InheritableKeys(ctx)

	env, _ := field.Value.(map[string]string)
	for key, value := range env {
		if !slices.Contains(allowed, strings.ToUpper(strings.TrimSpace(key))) || value == "" {
			return field.Fail("Template settings are KEY=value with one of: " + strings.Join(allowed, ", "))
		}
	}

	return nil
}

// TemplatesStore creates a template or changes the given fields of an
// existing one, the PHP PlatformTemplateController::store: the 201 carries
// the created template ("Tenant template created"), the 200 the changed one
// ("Tenant template updated"). A value the service refuses answers the 422
// the PHP sendError carries.
func TemplatesStore(r *web.Request) *web.Response {
	form, err := r.Validate[SavePlatformTemplate]()
	if err != nil {
		return web.Fail(err)
	}

	// The PHP checks whether the template exists before the save to pick the
	// message and the status code.
	existing, err := FindTemplate(r, form.Slug)
	if err != nil {
		return web.Fail(err)
	}

	template, err := SaveTemplate(r, form.Slug, TemplateAttributes{
		Name:   form.Name,
		Theme:  form.Theme,
		Accent: form.Accent,
		Demo:   form.Demo,
		Users:  form.Users,
		Env:    form.Env,
	})
	if err != nil {
		// The PHP controller catches the InvalidArgumentException the
		// service throws for an invalid value and answers the 422 the
		// sendError carries. The validation above refuses the same
		// values, so this is the safety net.
		return compat.Error(http.StatusUnprocessableEntity, err.Error(), nil)
	}

	if existing == nil {
		return compat.OK(newTemplateResponse(template), compat.T(r, "Tenant template created", nil)).
			WithStatus(compat.StatusCreated)
	}

	return compat.OK(newTemplateResponse(template), compat.T(r, "Tenant template updated", nil))
}

// TemplatesDestroy removes a template, the PHP
// PlatformTemplateController::destroy: the 200 carries the removed slug and
// the tenants made from it are untouched. An unknown slug answers the 404
// the PHP find() throws.
func TemplatesDestroy(r *web.Request) *web.Response {
	slug := r.PathValue("slug")

	template, err := FindTemplate(r, slug)
	if err != nil {
		return web.Fail(err)
	}
	if template == nil {
		return compat.Error(http.StatusNotFound, "Tenant template not found.", nil)
	}

	if _, err := DeleteTemplate(r, slug); err != nil {
		return web.Fail(err)
	}

	return compat.OK(map[string]string{"slug": slug}, compat.T(r, "Tenant template removed", nil))
}