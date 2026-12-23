package tenancy

// The ulams:tenant:set-env command (api/packages/tenancy/src/Console/
// SetTenantEnvCommand.php): overrides or resets the inheritable platform
// settings of one tenant through TenantLifecycle::applyEnv, then prints the
// override key NAMES only — never the values. It runs on the platform only:
// a tenant context is refused, the PHP TenantContext::isPlatform guard.

import (
	"context"
	"errors"
	"flag"
	"sort"
	"strings"

	laravel "go.laravel.com"
	"go.laravel.com/console"
	"go.laravel.com/db"
	"go.laravel.com/model"
)

// SetTenantEnvCommand is the Go port of SetTenantEnvCommand:
// `ulams:tenant:set-env {slug} {--set=* --unset=*}`.
type SetTenantEnvCommand struct {
	set   stringSliceFlag
	unset stringSliceFlag
}

func (*SetTenantEnvCommand) Name() string { return "ulams:tenant:set-env" }

func (*SetTenantEnvCommand) Description() string {
	return "Override or reset inheritable platform settings (AI key, driver, models) for one tenant"
}

// Arguments declares the slug positional argument, the PHP signature's {slug}.
func (*SetTenantEnvCommand) Arguments() []laravel.Argument {
	return []laravel.Argument{
		{
			Name:        "slug",
			Description: "Slug of the tenant to configure",
			Required:    true,
		},
	}
}

// Flags declares the command's options, the PHP signature's repeatable
// {--set=*} and {--unset=*}.
func (cmd *SetTenantEnvCommand) Flags(flags *flag.FlagSet) {
	flags.Var(&cmd.set, "set", "KEY=value override for this tenant (inheritable settings only, e.g. AI_DRIVER=fake)")
	flags.Var(&cmd.unset, "unset", "KEY to drop, so the tenant inherits the platform value again")
}

// Run applies the overrides. The PHP handle: the platform guard, the tenant
// lookup, the --set parsing (explode on the first "=", key upper-cased and
// trimmed), applyEnv, and the key-names-only output line.
func (cmd *SetTenantEnvCommand) Run(ctx context.Context, c *console.Console) error {
	// The PHP TenantContext::isPlatform guard: the Go counterpart is a
	// context carrying no tenant (the command runs on the platform).
	if _, ok := From(ctx); ok {
		c.Errorf("Run tenant commands on the platform, without --domain.")

		return console.Exit(1)
	}

	if len(c.Args) == 0 {
		c.Errorf("At least one argument is expected.")

		return console.Exit(1)
	}
	slug := c.Args[0]

	tenant, err := model.Query[Tenant]().WhereEq("slug", slug).First(ctx)
	var notFound *db.NotFoundError
	if errors.As(err, &notFound) {
		c.Errorf("Tenant '%s' does not exist.", slug)

		return console.Exit(1)
	}
	if err != nil {
		return err
	}

	// The PHP parsing: explode('=', $pair, 2) padded to two elements with an
	// empty value, the key upper-cased and trimmed.
	set := map[string]string{}
	for _, pair := range cmd.set {
		key, value, _ := strings.Cut(pair, "=")
		set[strings.ToUpper(strings.TrimSpace(key))] = value
	}

	updated, err := ApplyEnv(ctx, &tenant, set, cmd.unset)
	if err != nil {
		c.Error(err.Error())

		return console.Exit(1)
	}

	// Only key names are printed, never values. The PHP array_keys order is
	// the insertion order; the Go map is unordered, so the names are sorted
	// (deviation 61).
	var names []string
	if updated.EnvOverrides != nil {
		for key := range updated.EnvOverrides.Value {
			names = append(names, key)
		}
	}
	sort.Strings(names)
	overrides := "none (inherits the platform)"
	if len(names) > 0 {
		overrides = strings.Join(names, ", ")
	}
	c.Line("  " + updated.Slug + " overrides: " + overrides)

	return nil
}