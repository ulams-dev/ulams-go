package tenancy

// The ulams:tenant:delete command: the operator-facing end of the deletion
// lifecycle (api/packages/tenancy/src/Console/DeleteTenantCommand.php).
//
// It requires --force, loads the tenant by slug and runs TenantLifecycle::delete
// with a console step reporter and the --with-derived flag. It runs on the
// platform only: a tenant context is refused, the PHP TenantContext::isPlatform
// guard.

import (
	"context"
	"errors"
	"flag"

	laravel "go.laravel.com"
	"go.laravel.com/console"
	"go.laravel.com/db"
	"go.laravel.com/model"
)

// DeleteTenantCommand is the Go port of DeleteTenantCommand:
// `ulams:tenant:delete {slug} {--force --with-derived}`.
type DeleteTenantCommand struct {
	force       bool
	withDerived bool
}

func (*DeleteTenantCommand) Name() string { return "ulams:tenant:delete" }

func (*DeleteTenantCommand) Description() string {
	return "Delete a tenant and all its data"
}

// Arguments declares the slug positional argument, the PHP signature's {slug}.
func (*DeleteTenantCommand) Arguments() []laravel.Argument {
	return []laravel.Argument{
		{
			Name:        "slug",
			Description: "Slug of the tenant to delete",
			Required:    true,
		},
	}
}

// Flags declares the command's options, the PHP signature's {--force} and
// {--with-derived}.
func (cmd *DeleteTenantCommand) Flags(flags *flag.FlagSet) {
	flags.BoolVar(&cmd.force, "force", false, "Required. Drops the database, role, bucket objects, env file and storage")
	flags.BoolVar(&cmd.withDerived, "with-derived", false, "Also delete the tenants created from this one (a tenant that has some is not deleted without it)")
}

// Run deletes the tenant. The PHP handle: the platform guard, the tenant
// lookup, the --force requirement, the lifecycle with the console step
// reporter and the success line.
func (cmd *DeleteTenantCommand) Run(ctx context.Context, c *console.Console) error {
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

	if !cmd.force {
		c.Errorf("This permanently deletes all data of '%s'. Re-run with --force.", tenant.Slug)

		return console.Exit(1)
	}

	// The PHP report callback prints each step as it starts, the redis step
	// as "remove redis keys"; the colour tags are dropped, deviation 57's
	// plain-text pattern.
	report := func(step string) {
		line := "  remove " + step
		if step == "redis" {
			line += " keys"
		}
		c.Line(line)
	}

	if err := Delete(ctx, &tenant, report, cmd.withDerived); err != nil {
		c.Error(err.Error())

		return console.Exit(1)
	}

	c.Infof("Deleted tenant %s.", tenant.Slug)

	return nil
}