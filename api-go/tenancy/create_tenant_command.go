package tenancy

// The ulams:tenant:create command: the operator-facing end of the
// provisioning pipeline (api/packages/tenancy/src/Console/CreateTenantCommand.php).
//
// It registers the derivation when --derived-from is given, runs
// TenantLifecycle::prepare, TenantProvisioner::provision with a console step
// reporter, the StorageOwnership hand-over, and prints the tenant URLs and the
// demo accounts. It runs on the platform only: a tenant context is refused,
// the PHP TenantContext::isPlatform guard.

import (
	"context"
	"errors"
	"flag"
	"strconv"

	laravel "go.laravel.com"
	"go.laravel.com/console"
	"go.laravel.com/db"
	"go.laravel.com/model"
)

// CreateTenantCommand is the Go port of CreateTenantCommand:
// `ulams:tenant:create {slug} {--name --theme --accent --users --template
// --derived-from --purpose --reference --requested-by --demo --db-password
// --redo=*}`.
type CreateTenantCommand struct {
	name        string
	theme       string
	accent      string
	users       string
	template    string
	derivedFrom string
	purpose     string
	reference   string
	requestedBy string
	demo        string
	dbPassword  string
	redo        stringSliceFlag
}

func (*CreateTenantCommand) Name() string { return "ulams:tenant:create" }

func (*CreateTenantCommand) Description() string {
	return "Provision a tenant (database, bucket, env file, migrations, keys, demo users). Safe to re-run: finished steps are skipped."
}

// Arguments declares the slug positional argument, the PHP signature's {slug}.
func (*CreateTenantCommand) Arguments() []laravel.Argument {
	return []laravel.Argument{
		{
			Name:        "slug",
			Description: "Lowercase letters and digits, used for hosts, database and bucket names",
			Required:    true,
		},
	}
}

// Flags declares the command's options, the PHP signature's {--name=} and
// friends. --redo is the repeatable {--redo=*}.
func (cmd *CreateTenantCommand) Flags(flags *flag.FlagSet) {
	flags.StringVar(&cmd.name, "name", "", "Display name (APP_NAME and the global.companyName setting)")
	flags.StringVar(&cmd.theme, "theme", "", "Front theme preset key, coffee, oncall, nightsky, gravity, poland or ulam")
	flags.StringVar(&cmd.accent, "accent", "", "Accent colour, e.g. #C2552D")
	flags.StringVar(&cmd.users, "users", "", "Number of demo students (default: that of the template, else 5)")
	flags.StringVar(&cmd.template, "template", "", "Slug of a tenant template: its theme, accent, demo flag and settings are the starting point of a new tenant (the options here win)")
	flags.StringVar(&cmd.derivedFrom, "derived-from", "", "Slug of the tenant this one is created for (a department academy); needs --purpose and --reference, counts against its quota and is recorded")
	flags.StringVar(&cmd.purpose, "purpose", "", "What the tenant is for, e.g. policy_department (with --derived-from)")
	flags.StringVar(&cmd.reference, "reference", "", "What it is for, e.g. an id in the parent tenant (with --derived-from); asking again with the same reference finds the same tenant")
	flags.StringVar(&cmd.requestedBy, "requested-by", "", "Who asked, for the record (with --derived-from)")
	flags.StringVar(&cmd.demo, "demo", "", "Demo mode (DEMO_MODE: login without password, hourly reset): on or off")
	flags.StringVar(&cmd.dbPassword, "db-password", "", "Password of a database you created yourself (TENANCY_DATABASE_PROVISIONER=manual), at least 16 characters")
	flags.Var(&cmd.redo, "redo", "Step to run again even if recorded as done: database, bucket, storage_identity, env, migrate, passport_keys, passport_client, permissions or demo")
}

// Run provisions the tenant. The PHP handle: the platform guard, the
// derivation registration, prepare, the users count, the provisioner with the
// console step reporter, the storage hand-over and the URL/demo-account table.
func (cmd *CreateTenantCommand) Run(ctx context.Context, c *console.Console) error {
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

	// The derivation ledger row is written before provisioning starts, so a
	// crash or a retry resumes the same tenant instead of making another. When
	// prepare then refuses the input, a row this run just created is rolled
	// back, the PHP wasRecentlyCreated + delete.
	var derivation *TenantDerivation
	recentlyCreated := false
	if cmd.derivedFrom != "" {
		_, err := model.Query[TenantDerivation]().
			WhereEq("tenant_slug", slug).
			WhereEq("status", DerivationActive).
			First(ctx)
		var notFound *db.NotFoundError
		recentlyCreated = errors.As(err, &notFound)

		created, regErr := RegisterDerivation(ctx, slug, cmd.derivedFrom, cmd.purpose, cmd.reference, optionValue(cmd.template), optionValue(cmd.requestedBy))
		if regErr != nil {
			c.Error(regErr.Error())

			return console.Exit(1)
		}
		derivation = &created
	} else if cmd.purpose != "" || cmd.reference != "" {
		c.Errorf("--purpose and --reference go with --derived-from.")

		return console.Exit(1)
	}

	tenant, err := Prepare(ctx, slug, PrepareOptions{
		Name:       optionValue(cmd.name),
		Theme:      optionValue(cmd.theme),
		Accent:     optionValue(cmd.accent),
		Demo:       optionValue(cmd.demo),
		Template:   optionValue(cmd.template),
		DBPassword: optionValue(cmd.dbPassword),
	}, cmd.redo)
	if err != nil {
		if recentlyCreated && derivation != nil {
			if delErr := model.Delete(ctx, derivation); delErr != nil {
				return delErr
			}
		}
		c.Error(err.Error())

		return console.Exit(1)
	}

	// The demo student count: --users wins, else the template's, else 5, the
	// PHP handle's $users expression.
	users := 5
	if cmd.users != "" {
		n, convErr := strconv.Atoi(cmd.users)
		if convErr != nil {
			// the PHP (int) cast of a non-numeric string is 0
			n = 0
		}
		users = n
	} else if cmd.template != "" {
		tpl, tplErr := model.Query[TenantTemplate]().WhereEq("slug", cmd.template).First(ctx)
		if tplErr == nil {
			users = int(tpl.Users)
		}
	}

	c.Infof("Provisioning tenant %s (%s)", tenant.Slug, tenant.APIHost)

	provErr := Provision(ctx, tenant, users, func(step, state string) {
		switch state {
		case StateSkipped:
			c.Line("  skip  " + step + " (already done)")
		case StateRunning:
			c.Line("  run   " + step)
		}
	})

	// The PHP finally block: the storage hand-over runs after provisioning,
	// whether it succeeded or failed.
	domains := laravel.ServicesOf[DomainRegistry](ctx)
	if storagePath, pathErr := domains.StoragePath(ctx, tenant.APIHost); pathErr == nil {
		_ = HandOverStorage(ctx, storagePath)
	}

	if provErr != nil {
		lastError := ""
		if tenant.LastError != nil {
			lastError = *tenant.LastError
		}
		c.Errorf("Step failed: %s", lastError)
		c.Line("Fix the cause and run the same command again to resume.")

		return console.Exit(1)
	}

	apiURL, err := tenant.APIURL(ctx)
	if err != nil {
		return err
	}
	frontURL, err := tenant.FrontURL(ctx)
	if err != nil {
		return err
	}
	adminURL, err := tenant.AdminURL(ctx)
	if err != nil {
		return err
	}

	demoMode := "off"
	if tenant.Demo {
		demoMode = "on (login without password, reset hourly)"
	}
	domain := EmailDomain(ctx, *tenant)

	c.NewLine()
	c.Table([]string{"", ""}, [][]string{
		{"API", apiURL},
		{"Front", frontURL},
		{"Admin", adminURL},
		{"Demo mode", demoMode},
		{"Admin user", AdminEmail(ctx, *tenant)},
		{"Tutor", "tutor@" + domain},
		{"Students", "student1.." + strconv.Itoa(users) + "@" + domain},
		{"Password", "TENANT_DEMO_PASSWORD (dev only)"},
	})

	return nil
}

// optionValue turns a flag value into the optional pointer PrepareOptions
// carries: an empty flag is nil, the PHP null of an unset option.
func optionValue(value string) *string {
	if value == "" {
		return nil
	}

	return &value
}
