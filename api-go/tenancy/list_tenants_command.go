package tenancy

// The ulams:tenant:list command (api/packages/tenancy/src/Console/
// ListTenantsCommand.php): a table of the provisioned tenants — slug, name,
// theme, demo, status, the three hosts and the provisioning step count — or,
// with --hosts, just the API hosts of the active tenants, one per line.

import (
	"context"
	"flag"
	"strconv"

	"go.laravel.com/console"
	"go.laravel.com/model"
)

// ListTenantsCommand is the Go port of ListTenantsCommand:
// `ulams:tenant:list {--hosts}`.
type ListTenantsCommand struct {
	hosts bool
}

func (*ListTenantsCommand) Name() string { return "ulams:tenant:list" }

func (*ListTenantsCommand) Description() string {
	return "List provisioned tenants"
}

// Flags declares the command's option, the PHP signature's {--hosts}.
func (cmd *ListTenantsCommand) Flags(flags *flag.FlagSet) {
	flags.BoolVar(&cmd.hosts, "hosts", false, "Print only the API hosts of active tenants, one per line")
}

// Run lists the tenants ordered by slug. The PHP handle has no explicit
// platform guard, but the Go port adds one (deviation 62): the tenants table
// exists in every database here (deviation 10), so a tenant-bound run would
// silently list an empty table instead of failing the way the PHP one does on
// a tenant process.
func (cmd *ListTenantsCommand) Run(ctx context.Context, c *console.Console) error {
	if _, ok := From(ctx); ok {
		c.Errorf("Run tenant commands on the platform, without --domain.")

		return console.Exit(1)
	}

	tenants, err := model.Query[Tenant]().OrderBy("slug").Get(ctx)
	if err != nil {
		return err
	}

	if cmd.hosts {
		for _, tenant := range tenants {
			if tenant.Status == StatusActive {
				c.Line(tenant.APIHost)
			}
		}

		return nil
	}

	rows := make([][]string, 0, len(tenants))
	for _, tenant := range tenants {
		theme := ""
		if tenant.Theme != nil {
			theme = *tenant.Theme
		}
		demo := "off"
		if tenant.Demo {
			demo = "on"
		}
		steps := 0
		if tenant.Steps != nil && tenant.Steps.V != nil {
			steps = len(tenant.Steps.V)
		}
		rows = append(rows, []string{
			tenant.Slug,
			tenant.Name,
			theme,
			demo,
			tenant.Status,
			tenant.APIHost,
			tenant.FrontHost,
			tenant.AdminHost,
			strconv.Itoa(steps) + "/" + strconv.Itoa(len(Steps)),
		})
	}

	c.Table([]string{"slug", "name", "theme", "demo", "status", "api", "front", "admin", "steps"}, rows)

	return nil
}