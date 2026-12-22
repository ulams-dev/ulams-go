package tenancy

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	"go.laravel.com/db"
	"go.laravel.com/model"
)

// This file holds the Go counterpart of the PHP TenantTemplates service
// (api/packages/tenancy/src/Services/TenantTemplates.php): creates, changes
// and removes tenant templates (platform administrators only; see the
// platform API and the commands). Go has no service classes, so the PHP
// methods are package-level functions, the way naming.go ports TenantNaming.

// TemplateSlugPattern matches a valid tenant template slug: 2-39 characters,
// a lowercase letter first, then lowercase letters, digits and hyphens. The
// PHP TenantTemplates::SLUG_PATTERN is '/^[a-z][a-z0-9-]{1,38}$/'; the Go
// pattern drops the PHP delimiters. Unlike the tenant SlugPattern it allows
// hyphens, because a template names a school shape, not a host label.
var TemplateSlugPattern = regexp.MustCompile(`^[a-z][a-z0-9-]{1,38}$`)

// The value patterns the PHP TenantTemplates::save validates the theme and
// the accent with.
var (
	templateThemePattern  = regexp.MustCompile(`^[A-Za-z0-9_-]{1,40}$`)
	templateAccentPattern = regexp.MustCompile(`^#[0-9A-Fa-f]{6}$`)
)

// TemplateAttributes is the attribute set SaveTemplate writes, the PHP
// TenantTemplates::save's $attributes array. A nil field leaves the column
// alone; Theme and Accent are only written when they are neither nil nor
// empty, the PHP array_key_exists + null + '' checks. Env is nil when the
// request carries no settings; an empty map clears the column, the PHP
// `$this->env(...) ?: null`.
type TemplateAttributes struct {
	Name   *string
	Theme  *string
	Accent *string
	Demo   *bool
	Users  *int
	Env    map[string]string
}

// FindTemplate answers the template with the given slug, or nil when no
// template carries it, the PHP TenantTemplates::find's ?TenantTemplate.
func FindTemplate(ctx context.Context, slug string) (*TenantTemplate, error) {
	template, err := model.Query[TenantTemplate]().
		WhereEq("slug", slug).
		First(ctx)
	if err != nil {
		var notFound *db.NotFoundError
		if errors.As(err, &notFound) {
			return nil, nil
		}

		return nil, err
	}

	return &template, nil
}

// SaveTemplate creates the template or changes the given fields of it, the
// PHP TenantTemplates::save. A new template starts from the humanised slug
// as its name; the callers validate the slug against TemplateSlugPattern
// before they reach the platform API, and the service validates it again,
// the way the PHP does. It answers an error carrying the PHP message on an
// invalid slug or value.
func SaveTemplate(ctx context.Context, slug string, attributes TemplateAttributes) (TenantTemplate, error) {
	if !TemplateSlugPattern.MatchString(slug) {
		return TenantTemplate{}, fmt.Errorf("invalid template slug '%s': use 2-39 lowercase letters, digits and hyphens, starting with a letter.", slug)
	}

	values, err := templateValues(ctx, attributes)
	if err != nil {
		return TenantTemplate{}, err
	}

	template, err := FindTemplate(ctx, slug)
	if err != nil {
		return TenantTemplate{}, err
	}

	if template == nil {
		created := TenantTemplate{Slug: slug, Name: humaniseTemplateSlug(slug)}
		if err := model.Create(ctx, &created); err != nil {
			return TenantTemplate{}, err
		}
		if len(values) > 0 {
			if err := model.Update(ctx, &created, values); err != nil {
				return TenantTemplate{}, err
			}
		}

		return created, nil
	}

	if err := model.Update(ctx, template, values); err != nil {
		return TenantTemplate{}, err
	}

	return *template, nil
}

// DeleteTemplate removes the template and answers whether a row was removed;
// the tenants made from it are untouched, the PHP TenantTemplates::delete.
func DeleteTemplate(ctx context.Context, slug string) (bool, error) {
	deleted, err := model.Query[TenantTemplate]().
		WhereEq("slug", slug).
		Delete(ctx)
	if err != nil {
		return false, err
	}

	return deleted > 0, nil
}

// templateValues validates the attributes into the column values the PHP
// fill() would receive, keeping the PHP messages and checks: the name is
// trimmed and 1 to 100 characters without < or >, the theme matches
// templateThemePattern, the accent is a #RRGGBB colour stored upper-cased,
// the demo flag and the 0-to-50 users count pass through, and the settings
// are filtered to the allow-listed inheritable keys.
func templateValues(ctx context.Context, attributes TemplateAttributes) (db.Values, error) {
	values := db.Values{}

	if attributes.Name != nil {
		name := strings.TrimSpace(*attributes.Name)
		if name == "" || utf8.RuneCountInString(name) > 100 || strings.ContainsAny(name, "<>") {
			return nil, errors.New("the template name is 1 to 100 characters without < or >.")
		}
		values["name"] = name
	}
	if attributes.Theme != nil && *attributes.Theme != "" {
		if !templateThemePattern.MatchString(*attributes.Theme) {
			return nil, fmt.Errorf("invalid theme '%s'.", *attributes.Theme)
		}
		values["theme"] = *attributes.Theme
	}
	if attributes.Accent != nil && *attributes.Accent != "" {
		if !templateAccentPattern.MatchString(*attributes.Accent) {
			return nil, fmt.Errorf("invalid accent '%s': use a colour like #C2552D.", *attributes.Accent)
		}
		values["accent"] = strings.ToUpper(*attributes.Accent)
	}
	if attributes.Demo != nil {
		values["demo"] = *attributes.Demo
	}
	if attributes.Users != nil {
		if *attributes.Users < 0 || *attributes.Users > 50 {
			return nil, errors.New("demo users are 0 to 50.")
		}
		values["users"] = int16(*attributes.Users)
	}
	if attributes.Env != nil {
		env, err := templateEnv(ctx, attributes.Env)
		if err != nil {
			return nil, err
		}
		// the PHP `$this->env(...) ?: null`: an empty map stores NULL
		if len(env) > 0 {
			values["env_overrides"] = env
		} else {
			values["env_overrides"] = nil
		}
	}

	return values, nil
}

// templateEnv filters the settings to the allow-listed inheritable keys, the
// PHP TenantTemplates::env: the keys are trimmed and upper-cased, and every
// key must be allow-listed with a non-empty value.
func templateEnv(ctx context.Context, env map[string]string) (map[string]string, error) {
	allowed := InheritableKeys(ctx)

	out := map[string]string{}
	for key, value := range env {
		key = strings.ToUpper(strings.TrimSpace(key))
		if !slices.Contains(allowed, key) || value == "" {
			return nil, fmt.Errorf("template settings are KEY=value with one of: %s", strings.Join(allowed, ", "))
		}
		out[key] = value
	}

	return out, nil
}

// humaniseTemplateSlug builds the default template name of a slug: the
// hyphens as spaces with the first letter upper-cased, the PHP
// ucfirst(str_replace('-', ' ', $slug)). The slug pattern guarantees at
// least two characters, so the first slice is safe.
func humaniseTemplateSlug(slug string) string {
	spaced := strings.ReplaceAll(slug, "-", " ")

	return strings.ToUpper(spaced[:1]) + spaced[1:]
}