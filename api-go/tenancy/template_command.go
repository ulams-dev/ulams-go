package tenancy

// The ulams:tenant:template command: create, change or remove a tenant
// template (api/packages/tenancy/src/Console/TemplateCommand.php).
//
// A template is the starting point of new tenants
// (ulams:tenant:create --template); changing or removing it never changes the
// tenants made from it. It runs on the platform only: a tenant context is
// refused, the PHP TenantContext::isPlatform guard.

import (
	"context"
	"flag"
	"sort"
	"strconv"
	"strings"

	laravel "go.laravel.com"
	"go.laravel.com/console"
	"go.laravel.com/crypt"
)

// TemplateCommand is the Go port of TemplateCommand:
// `ulams:tenant:template {slug} {--name --theme --accent --demo --users
// --set=* --delete}`.
type TemplateCommand struct {
	name   string
	theme  string
	accent string
	demo   string
	users  string
	set    stringSliceFlag
	delete bool
}

func (*TemplateCommand) Name() string { return "ulams:tenant:template" }

func (*TemplateCommand) Description() string {
	return "Create, change or remove a tenant template: the starting point of new tenants (ulams:tenant:create --template)."
}

// Arguments declares the slug positional argument, the PHP signature's {slug}.
func (*TemplateCommand) Arguments() []laravel.Argument {
	return []laravel.Argument{
		{
			Name:        "slug",
			Description: "2-39 lowercase letters, digits and hyphens, starting with a letter",
			Required:    true,
		},
	}
}

// Flags declares the command's options, the PHP signature's {--name=} and
// friends. --set is the repeatable {--set=*}.
func (cmd *TemplateCommand) Flags(flags *flag.FlagSet) {
	flags.StringVar(&cmd.name, "name", "", "Display name")
	flags.StringVar(&cmd.theme, "theme", "", "Front theme preset key")
	flags.StringVar(&cmd.accent, "accent", "", "Accent colour, e.g. #C2552D")
	flags.StringVar(&cmd.demo, "demo", "", "Demo mode for tenants made from it: on or off")
	flags.StringVar(&cmd.users, "users", "", "Demo students created with a tenant made from it (0-50)")
	flags.Var(&cmd.set, "set", "KEY=value of an inheritable setting (AI driver, models), may be repeated")
	flags.BoolVar(&cmd.delete, "delete", false, "Remove the template (tenants made from it are untouched)")
}

// Run creates, changes or removes the template. The PHP handle: the platform
// guard, the --delete branch, the --set parsing and the save whose
// invalid-argument error the command prints and exits 1 on.
func (cmd *TemplateCommand) Run(ctx context.Context, c *console.Console) error {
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

	// The PHP --delete branch: TenantTemplates::delete answers whether a row
	// was removed; both answers print on standard output and exit 0.
	if cmd.delete {
		removed, err := DeleteTemplate(ctx, slug)
		if err != nil {
			return err
		}
		if removed {
			c.Line("Removed template " + slug + ".")
		} else {
			c.Line("There is no template " + slug + ".")
		}

		return nil
	}

	// The PHP --set parsing: explode('=', $pair, 2) padded to two entries, so
	// a pair without "=" carries an empty value the service refuses.
	env := map[string]string{}
	for _, pair := range cmd.set {
		parts := strings.SplitN(pair, "=", 2)
		value := ""
		if len(parts) > 1 {
			value = parts[1]
		}
		env[parts[0]] = value
	}

	// The PHP array_filter of the null options: an unset option stays nil and
	// leaves the column alone.
	attributes := TemplateAttributes{
		Name:   optionValue(cmd.name),
		Theme:  optionValue(cmd.theme),
		Accent: optionValue(cmd.accent),
	}
	if cmd.demo != "" {
		demo := cmd.demo == "on"
		attributes.Demo = &demo
	}
	if cmd.users != "" {
		n, convErr := strconv.Atoi(cmd.users)
		if convErr != nil {
			// the PHP (int) cast of a non-numeric string is 0
			n = 0
		}
		attributes.Users = &n
	}
	if len(env) > 0 {
		attributes.Env = env
	}

	template, err := SaveTemplate(ctx, slug, attributes)
	if err != nil {
		c.Error(err.Error())

		return console.Exit(1)
	}

	c.Table(
		[]string{"Slug", "Name", "Theme", "Accent", "Demo", "Users", "Settings"},
		[][]string{{
			template.Slug,
			template.Name,
			dashOrNone(template.Theme),
			dashOrNone(template.Accent),
			onOff(template.Demo),
			strconv.Itoa(int(template.Users)),
			settingKeys(template.EnvOverrides),
		}},
	)

	return nil
}

// dashOrNone answers the value or "-" when it is nil, the PHP `?? '-'`.
func dashOrNone(value *string) string {
	if value == nil {
		return "-"
	}

	return *value
}

// onOff answers "on" or "off", the PHP `$template->demo ? 'on' : 'off'`.
func onOff(demo bool) string {
	if demo {
		return "on"
	}

	return "off"
}

// settingKeys lists the template's setting keys, the PHP
// `implode(', ', array_keys((array) $template->env_overrides)) ?: '-'`. Go
// maps carry no order, so the keys are sorted for a deterministic table
// (deviations.md).
func settingKeys(env *crypt.Encrypted[map[string]string]) string {
	if env == nil || len(env.Value) == 0 {
		return "-"
	}

	keys := make([]string, 0, len(env.Value))
	for key := range env.Value {
		keys = append(keys, key)
	}
	sort.Strings(keys)

	return strings.Join(keys, ", ")
}