package tenancy

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"

	"go.laravel.com/crypt"
	"go.laravel.com/db"
	"go.laravel.com/model"
)

// This file holds the Go counterpart of the PHP TenantLifecycle
// (api/packages/tenancy/src/Services/TenantLifecycle.php): what the artisan
// commands and the platform API both do to a tenant — create or resume its
// registry row, change its inheritable settings, remove it with everything it
// owns — in one place, so the two cannot drift apart (ADR 0078).

// DeleteSteps is the deletion steps in the order the operation reports them,
// the PHP TenantLifecycle::DELETE_STEPS.
var DeleteSteps = []string{StepDatabase, StepBucket, StepEnv, "redis"}

var (
	themePattern = regexp.MustCompile(`^[A-Za-z0-9_-]{1,40}$`)
	accentPattern = regexp.MustCompile(`^#[0-9A-Fa-f]{6}$`)
	demoPattern   = regexp.MustCompile(`^(on|off)$`)
)

// PrepareOptions are the changes Prepare applies to the tenant row, the PHP
// prepare's $options array. A nil or empty field leaves the tenant's current
// value alone; an existing tenant keeps what it has.
type PrepareOptions struct {
	// Name is the tenant's display name.
	Name *string
	// Theme is the tenant's theme, matching /^[A-Za-z0-9_-]{1,40}$/.
	Theme *string
	// Accent is the tenant's accent color, matching /^#[0-9A-Fa-f]{6}$/.
	Accent *string
	// Demo is "on" or "off".
	Demo *string
	// DBPassword is an operator-created database password, at least 16
	// characters; it applies until the database step is done.
	DBPassword *string
	// Template is the slug of a tenant template whose theme, accent, demo flag
	// and settings are the starting point of a tenant that does not exist yet.
	Template *string
}

// Prepare creates the registry row for slug — or finds the existing one — and
// applies the given changes, forgetting the steps that must run again, the PHP
// TenantLifecycle::prepare.
//
// A template is the starting point of a tenant that does not exist yet; an
// existing tenant keeps what it has, and the explicit options win over the
// template. Display name and theme live in the env file and the settings
// table, so changing them forgets the env and demo steps; changing only the
// demo flag forgets the env step. The redo steps are validated against Steps
// and forgotten. It answers the invalid-argument error for a bad slug, option
// or step name.
func Prepare(ctx context.Context, slug string, options PrepareOptions, redo []string) (*Tenant, error) {
	if err := AssertValidSlug(slug); err != nil {
		return nil, err
	}

	// The template is the starting point of a tenant that does not exist yet;
	// an existing tenant keeps what it has.
	var template *TenantTemplate
	existing, err := model.Query[Tenant]().WhereEq("slug", slug).First(ctx)
	isNew := true
	if err != nil {
		var notFound *db.NotFoundError
		if !errors.As(err, &notFound) {
			return nil, err
		}
	} else {
		isNew = false
	}

	if optionGiven(options.Template) {
		tpl, err := model.Query[TenantTemplate]().WhereEq("slug", *options.Template).First(ctx)
		if err != nil {
			var notFound *db.NotFoundError
			if !errors.As(err, &notFound) {
				return nil, err
			}

			return nil, fmt.Errorf("Unknown tenant template '%s'.", *options.Template)
		}
		template = &tpl
	}

	// The effective option values: the explicit options win over the template,
	// which only seeds a tenant that does not exist yet.
	name, theme, accent, demo := options.Name, options.Theme, options.Accent, options.Demo
	if template != nil && isNew {
		if !optionGiven(name) && template.Name != "" {
			templateName := template.Name
			name = &templateName
		}
		if !optionGiven(theme) && template.Theme != nil && *template.Theme != "" {
			theme = template.Theme
		}
		if !optionGiven(accent) && template.Accent != nil && *template.Accent != "" {
			accent = template.Accent
		}
		if !optionGiven(demo) && template.Demo {
			on := "on"
			demo = &on
		}
	}

	if optionGiven(theme) && !themePattern.MatchString(*theme) {
		return nil, fmt.Errorf("Invalid --theme value '%s'.", *theme)
	}
	if optionGiven(accent) && !accentPattern.MatchString(*accent) {
		return nil, fmt.Errorf("Invalid --accent value '%s'.", *accent)
	}
	if optionGiven(demo) && !demoPattern.MatchString(*demo) {
		return nil, fmt.Errorf("Invalid --demo value '%s'.", *demo)
	}

	var unknown []string
	for _, step := range redo {
		if !slices.Contains(Steps, step) {
			unknown = append(unknown, step)
		}
	}
	if len(unknown) > 0 {
		return nil, fmt.Errorf("Unknown step(s) in --redo: %s", strings.Join(unknown, ", "))
	}

	// Find or create the registry row.
	var tenant Tenant
	if isNew {
		attrs, err := NewTenantAttributes(ctx, slug)
		if err != nil {
			return nil, err
		}
		steps := db.NewJSON(attrs.Steps)
		tenant = Tenant{
			Slug:        attrs.Slug,
			Name:        attrs.Name,
			APIHost:     attrs.APIHost,
			FrontHost:   attrs.FrontHost,
			AdminHost:   attrs.AdminHost,
			DBName:      attrs.DBName,
			DBUser:      attrs.DBUser,
			DBPassword:  &crypt.Encrypted[string]{Value: attrs.DBPassword},
			AppKey:      &crypt.Encrypted[string]{Value: attrs.AppKey},
			Bucket:      attrs.Bucket,
			RedisPrefix: attrs.RedisPrefix,
			Status:      attrs.Status,
			Steps:       &steps,
		}
	} else {
		tenant = existing
	}

	origName, origTheme, origAccent, origDemo := tenant.Name, tenant.Theme, tenant.Accent, tenant.Demo

	if optionGiven(options.DBPassword) {
		if len(*options.DBPassword) < 16 {
			return nil, errors.New("--db-password must be at least 16 characters.")
		}
		if !tenant.HasCompleted(StepDatabase) {
			tenant.DBPassword = &crypt.Encrypted[string]{Value: *options.DBPassword}
		}
	}

	if optionGiven(name) {
		tenant.Name = *name
	}
	if optionGiven(theme) {
		tenant.Theme = theme
	}
	if optionGiven(accent) {
		tenant.Accent = accent
	}
	if template != nil && isNew && template.EnvOverrides != nil && len(template.EnvOverrides.Value) > 0 {
		tenant.EnvOverrides = template.EnvOverrides
	}
	if optionGiven(demo) {
		tenant.Demo = *demo == "on"
	}

	if !isNew {
		if tenant.Name != origName || !sameStringPtr(tenant.Theme, origTheme) || !sameStringPtr(tenant.Accent, origAccent) {
			// Display name and theme live in the env file and the settings table.
			tenant.Forget(StepEnv, StepDemo)
		} else if tenant.Demo != origDemo {
			// DEMO_MODE lives in the env file only.
			tenant.Forget(StepEnv)
		}
	}
	tenant.Forget(redo...)

	if isNew {
		if err := model.Create(ctx, &tenant); err != nil {
			return nil, err
		}
	} else if err := model.Save(ctx, &tenant); err != nil {
		return nil, err
	}

	return &tenant, nil
}

// ApplyEnv sets and drops tenant-level overrides of the inheritable platform
// settings, then rewrites the tenant's env file, the PHP
// TenantLifecycle::applyEnv. A key outside the allow-list or an empty value is
// the invalid-argument error.
func ApplyEnv(ctx context.Context, tenant *Tenant, set map[string]string, unset []string) (*Tenant, error) {
	allowed := InheritableKeys(ctx)

	overrides := map[string]string{}
	if tenant.EnvOverrides != nil {
		for key, value := range tenant.EnvOverrides.Value {
			overrides[key] = value
		}
	}

	for key, value := range set {
		key = strings.ToUpper(strings.TrimSpace(key))
		if !slices.Contains(allowed, key) || value == "" {
			return nil, fmt.Errorf("Use --set=KEY=value with one of: %s", strings.Join(allowed, ", "))
		}
		overrides[key] = value
	}
	for _, key := range unset {
		delete(overrides, strings.ToUpper(strings.TrimSpace(key)))
	}

	if len(overrides) > 0 {
		tenant.EnvOverrides = &crypt.Encrypted[map[string]string]{Value: overrides}
	} else {
		tenant.EnvOverrides = nil
	}

	if err := model.Save(ctx, tenant); err != nil {
		return nil, err
	}

	if err := SyncRuntime(ctx, tenant, false); err != nil {
		return nil, err
	}

	return tenant, nil
}

// Delete drops the database, role, bucket objects, env file, storage and Redis
// keys, then the row, the PHP TenantLifecycle::delete. The tenants created from
// this one go first, or the delete is refused when withDerived is false, so
// nothing is left orphaned. report, when not nil, receives each step as it
// starts.
func Delete(ctx context.Context, tenant *Tenant, report func(step string), withDerived bool) error {
	if report == nil {
		report = func(string) {}
	}

	// the tenants created from this one go first, or the delete is refused:
	// nothing is left orphaned
	children, err := ActiveDerivationsOf(ctx, tenant.Slug)
	if err != nil {
		return err
	}
	for _, child := range children {
		if !withDerived {
			return fmt.Errorf("'%s' has tenants created from it (%s, ...): delete them first, or delete with the tenants created from it.", tenant.Slug, child.TenantSlug)
		}

		childTenant, err := model.Query[Tenant]().WhereEq("slug", child.TenantSlug).First(ctx)
		if err != nil {
			var notFound *db.NotFoundError
			if !errors.As(err, &notFound) {
				return err
			}
			// the child row is gone already: just mark the derivation deleted
			if err := MarkDerivationDeleted(ctx, child.TenantSlug); err != nil {
				return err
			}

			continue
		}

		if err := Delete(ctx, &childTenant, report, withDerived); err != nil {
			return err
		}
	}

	if err := Deprovision(ctx, tenant, report); err != nil {
		return err
	}

	report("redis")
	if _, err := PurgeRedisKeys(ctx, tenant.RedisPrefix); err != nil {
		return err
	}

	if _, err := model.Query[TenantUpgradeStep]().WhereEq("target", tenant.Slug).Delete(ctx); err != nil {
		return err
	}

	if err := model.Delete(ctx, tenant); err != nil {
		return err
	}

	return MarkDerivationDeleted(ctx, tenant.Slug)
}

// optionGiven reports whether an option was given: a non-nil pointer to a
// non-empty value. An unset or empty option leaves the tenant's current value
// alone, the PHP array_filter of null and empty values.
func optionGiven(value *string) bool {
	return value != nil && *value != ""
}

// sameStringPtr reports whether two optional strings carry the same value.
func sameStringPtr(a, b *string) bool {
	if a == nil || b == nil {
		return a == b
	}

	return *a == *b
}